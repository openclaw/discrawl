package discorddesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/openclaw/discrawl/internal/store"
)

type threadParentHint struct {
	parentID string
	guildID  string
	name     string
}

type snapshot struct {
	guilds          map[string]store.GuildRecord
	channels        map[string]store.ChannelRecord
	pendingChannels map[string]store.ChannelRecord
	messages        map[string]store.MessageMutation
	routes          map[string]string
	userLabels      map[string]userLabel
	threadParents   map[string]threadParentHint
}

type scanTotals struct {
	guilds          map[string]struct{}
	channels        map[string]struct{}
	messages        map[string]struct{}
	dmMessages      map[string]struct{}
	guildMessages   map[string]struct{}
	dmChannels      map[string]struct{}
	skippedMessages map[string]struct{}
	skippedChannels map[string]struct{}
}

type unresolvedMessages map[string]string

const (
	wiretapFileIndexScope   = "wiretap:file_index:v4"
	wiretapFileIndexScopeV3 = "wiretap:file_index:v3"
	wiretapFileIndexScopeV2 = "wiretap:file_index:v2"
	wiretapFileIndexScopeV1 = "wiretap:file_index:v1"
)

const (
	fileStatusImported   = "imported"
	fileStatusSkipped    = "skipped"
	pendingChannelPrefix = "channel:"
)

func newScanTotals() scanTotals {
	return scanTotals{
		guilds:          map[string]struct{}{},
		channels:        map[string]struct{}{},
		messages:        map[string]struct{}{},
		dmMessages:      map[string]struct{}{},
		guildMessages:   map[string]struct{}{},
		dmChannels:      map[string]struct{}{},
		skippedMessages: map[string]struct{}{},
		skippedChannels: map[string]struct{}{},
	}
}

func finalizeSnapshot(snap snapshot, channelLookup map[string]store.ChannelRecord, totals scanTotals, stats *Stats, recordSkipped bool) unresolvedMessages {
	reconcileThreads(snap, channelLookup)
	reconcileMessages(snap, channelLookup)
	reconcileThreads(snap, channelLookup)
	inferDirectMessageNames(snap)
	reconcileMessages(snap, channelLookup)
	unresolved := unresolvedMessages{}
	for id, msg := range snap.messages {
		guildID := msg.Record.GuildID
		if guildID == "" {
			unresolved[id] = msg.Record.ChannelID
			if recordSkipped {
				totals.skippedMessages[id] = struct{}{}
				totals.skippedChannels[msg.Record.ChannelID] = struct{}{}
			}
			delete(snap.messages, id)
			continue
		}
		if _, ok := snap.guilds[guildID]; !ok {
			snap.guilds[guildID] = syntheticGuild(guildID, guildName(guildID))
		}
		if _, ok := snap.channels[msg.Record.ChannelID]; !ok {
			if channel, ok := channelLookup[msg.Record.ChannelID]; ok && channel.GuildID != "" {
				snap.channels[msg.Record.ChannelID] = channel
			} else {
				snap.channels[msg.Record.ChannelID] = syntheticChannel(msg.Record.ChannelID, guildID, msg.Record.ChannelName)
			}
		}
		snap.messages[id] = msg
	}
	for _, msg := range snap.messages {
		totals.messages[msg.Record.ID] = struct{}{}
		switch msg.Record.GuildID {
		case DirectMessageGuildID:
			totals.dmMessages[msg.Record.ID] = struct{}{}
			totals.dmChannels[msg.Record.ChannelID] = struct{}{}
		default:
			totals.guildMessages[msg.Record.ID] = struct{}{}
		}
	}
	for id, channel := range snap.channels {
		channelLookup[id] = mergeChannelRecord(channelLookup[id], channel)
		totals.channels[id] = struct{}{}
	}
	for id := range snap.guilds {
		totals.guilds[id] = struct{}{}
	}
	refreshTotalsStats(totals, stats)
	return unresolved
}

func refreshTotalsStats(totals scanTotals, stats *Stats) {
	stats.DMChannels = len(totals.dmChannels)
	stats.SkippedChannels = len(totals.skippedChannels)
	stats.Guilds = len(totals.guilds)
	stats.Channels = len(totals.channels)
	stats.Messages = len(totals.messages)
	stats.DMMessages = len(totals.dmMessages)
	stats.GuildMessages = len(totals.guildMessages)
	stats.SkippedMessages = len(totals.skippedMessages)
}

// recordPolicySkipped moves messages dropped by collection policy at write
// time from the imported totals to the skipped totals, so import statistics
// and persisted coverage report what was actually written.
func recordPolicySkipped(skipped unresolvedMessages, totals scanTotals, stats *Stats) {
	if len(skipped) == 0 {
		return
	}
	for messageID, channelID := range skipped {
		delete(totals.messages, messageID)
		delete(totals.dmMessages, messageID)
		delete(totals.guildMessages, messageID)
		totals.skippedMessages[messageID] = struct{}{}
		totals.skippedChannels[channelID] = struct{}{}
	}
	refreshTotalsStats(totals, stats)
}

func mergeUnresolved(dst, src unresolvedMessages) {
	maps.Copy(dst, src)
}

func recordUnresolved(unresolved unresolvedMessages, totals scanTotals, stats *Stats) {
	for messageID, channelID := range unresolved {
		totals.skippedMessages[messageID] = struct{}{}
		totals.skippedChannels[channelID] = struct{}{}
	}
	stats.SkippedChannels = len(totals.skippedChannels)
	stats.SkippedMessages = len(totals.skippedMessages)
}

func commitSnapshot(ctx context.Context, st *store.Store, opts Options, state scanState, candidates []fileCandidate, snap snapshot, pending map[string][]string, unresolved unresolvedMessages, totals scanTotals, stats *Stats) error {
	if opts.DryRun {
		return nil
	}
	if snapshotHasChanges(snap) {
		skipped, err := writeSnapshot(ctx, st, snap, false)
		if err != nil {
			return err
		}
		recordPolicySkipped(skipped, totals, stats)
	}
	// Save only after all writes for these candidates succeeded. An
	// interrupted write is retried, with duplicate cache receipts suppressed.
	indexChanged := false
	for _, candidate := range candidates {
		fingerprint := importedFingerprint(candidate.fingerprint)
		if ids := pending[candidate.relKey]; len(ids) != 0 {
			fingerprint = skippedFingerprint(candidate.fingerprint)
			fingerprint.PendingIDs = strings.Join(ids, ",")
		}
		previous, ok := state.current[candidate.relKey]
		if !ok {
			previous = state.previous[candidate.relKey]
		}
		indexChanged = indexChanged || previous != fingerprint
		state.current[candidate.relKey] = fingerprint
	}
	if !indexChanged {
		return nil
	}
	// A crash can leave this checkpoint as the only coverage receipt. Include
	// pending messages now, before the final retry records the run's totals.
	checkpointStats := *stats
	skippedMessages := maps.Clone(totals.skippedMessages)
	skippedChannels := maps.Clone(totals.skippedChannels)
	for id, channelID := range unresolved {
		if _, imported := totals.messages[id]; !imported {
			skippedMessages[id] = struct{}{}
			skippedChannels[channelID] = struct{}{}
		}
	}
	checkpointStats.SkippedMessages = len(skippedMessages)
	checkpointStats.SkippedChannels = len(skippedChannels)
	if err := saveFileIndex(ctx, st, state.current, checkpointStats); err != nil {
		return err
	}
	clear(state.saved)
	maps.Copy(state.saved, state.current)
	stats.Checkpoints++
	return nil
}

func newSnapshot() snapshot {
	return snapshot{
		guilds:          map[string]store.GuildRecord{},
		channels:        map[string]store.ChannelRecord{},
		pendingChannels: map[string]store.ChannelRecord{},
		messages:        map[string]store.MessageMutation{},
		routes:          map[string]string{},
		userLabels:      map[string]userLabel{},
		threadParents:   map[string]threadParentHint{},
	}
}

func newSnapshotWithContext(base snapshot) snapshot {
	snap := newSnapshot()
	maps.Copy(snap.routes, base.routes)
	maps.Copy(snap.userLabels, base.userLabels)
	maps.Copy(snap.pendingChannels, base.pendingChannels)
	maps.Copy(snap.threadParents, base.threadParents)
	return snap
}

func mergeSnapshotContext(base snapshot, next snapshot) {
	for channelID, guildID := range next.routes {
		collectChannelRoute(base, channelID, guildID)
	}
	maps.Copy(base.userLabels, next.userLabels)
	for id, ch := range next.channels {
		base.channels[id] = mergeChannelRecord(base.channels[id], ch)
		delete(base.pendingChannels, id)
		delete(base.threadParents, id)
	}
	for id, ch := range next.pendingChannels {
		if _, resolved := base.channels[id]; resolved {
			continue
		}
		base.pendingChannels[id] = mergeChannelRecord(base.pendingChannels[id], ch)
	}
	for threadID, hint := range next.threadParents {
		recordThreadParentHint(base, threadID, hint)
	}
}

func copyChannelLookup(in map[string]store.ChannelRecord) map[string]store.ChannelRecord {
	out := make(map[string]store.ChannelRecord, len(in))
	maps.Copy(out, in)
	return out
}

func writeSnapshot(ctx context.Context, st *store.Store, snap snapshot, prune bool) (unresolvedMessages, error) {
	if prune {
		if err := st.DeleteGuildData(ctx, "@unknown"); err != nil {
			return nil, err
		}
	}
	guilds := mapValues(snap.guilds)
	sort.Slice(guilds, func(i, j int) bool { return guilds[i].ID < guilds[j].ID })
	for _, guild := range guilds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := st.UpsertCachedGuild(ctx, guild); err != nil {
			return nil, recordImportFailure(ctx, st, store.FailureRef{
				Operation: "import_guild",
				Source:    "wiretap",
				GuildID:   guild.ID,
			}, err)
		}
		if err := resolveImportFailures(ctx, st, store.FailureRef{
			Operation: "import_guild",
			Source:    "wiretap",
			GuildID:   guild.ID,
		}); err != nil {
			return nil, err
		}
	}
	channels := mapValues(snap.channels)
	sort.Slice(channels, func(i, j int) bool { return channels[i].ID < channels[j].ID })
	for _, channel := range channels {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := st.UpsertCachedChannel(ctx, channel); err != nil {
			return nil, recordImportFailure(ctx, st, store.FailureRef{
				Operation: "import_channel",
				Source:    "wiretap",
				GuildID:   channel.GuildID,
				ChannelID: channel.ID,
			}, err)
		}
		if err := resolveImportFailures(ctx, st, store.FailureRef{
			Operation: "import_channel",
			Source:    "wiretap",
			GuildID:   channel.GuildID,
			ChannelID: channel.ID,
		}); err != nil {
			return nil, err
		}
	}
	messages, skipped, err := admittedCachedMessages(ctx, st, mapValues(snap.messages))
	if err != nil {
		return nil, err
	}
	sort.Slice(messages, func(i, j int) bool { return messages[i].Record.ID < messages[j].Record.ID })
	if err := st.UpsertMessages(ctx, messages); err != nil {
		return nil, recordImportFailure(ctx, st, store.FailureRef{
			Operation: "import_messages",
			Source:    "wiretap",
		}, err)
	}
	messageIDs := make([]string, 0, len(messages))
	for _, message := range messages {
		messageIDs = append(messageIDs, message.Record.ID)
	}
	if err := resolveImportFailureIdentity(ctx, st, store.FailureRef{
		Operation: "import_messages",
		Source:    "wiretap",
	}); err != nil {
		return nil, err
	}
	if err := resolveImportMessageFailures(ctx, st, messageIDs); err != nil {
		return nil, err
	}
	if prune {
		if err := st.DeleteOrphanChannels(ctx, DirectMessageGuildID); err != nil {
			return nil, err
		}
	}
	return skipped, nil
}

// admittedCachedMessages drops cached messages whose channel or an ancestor
// carries a recorded deletion. That is a collection-policy outcome rather than
// an import failure, so one tombstoned channel cannot block the whole import.
func admittedCachedMessages(ctx context.Context, st *store.Store, messages []store.MessageMutation) ([]store.MessageMutation, unresolvedMessages, error) {
	admitted := map[string]bool{}
	skipped := unresolvedMessages{}
	out := messages[:0]
	for _, message := range messages {
		channelID := message.Record.ChannelID
		allowed, known := admitted[channelID]
		if !known {
			var err error
			if allowed, err = st.ChannelCollectionAdmitted(ctx, channelID, ""); err != nil {
				return nil, nil, err
			}
			admitted[channelID] = allowed
		}
		if allowed {
			out = append(out, message)
		} else {
			skipped[message.Record.ID] = channelID
		}
	}
	return out, skipped, nil
}

func recordImportFailure(ctx context.Context, st *store.Store, ref store.FailureRef, failure error) error {
	ledgerCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := st.RecordFailure(ledgerCtx, ref, failure); err != nil {
		return fmt.Errorf("%w (record failure ledger: %w)", failure, err)
	}
	return failure
}

func resolveImportFailures(ctx context.Context, st *store.Store, ref store.FailureRef) error {
	ledgerCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return st.ResolveFailures(ledgerCtx, ref)
}

func resolveImportFailureIdentity(ctx context.Context, st *store.Store, ref store.FailureRef) error {
	ledgerCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return st.ResolveFailureIdentity(ledgerCtx, ref)
}

func resolveImportMessageFailures(ctx context.Context, st *store.Store, messageIDs []string) error {
	ledgerCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return st.ResolveMessageFailures(ledgerCtx, store.FailureRef{
		Operation: "import_messages",
		Source:    "wiretap",
	}, messageIDs)
}

func reconcileMessages(snap snapshot, channelLookup map[string]store.ChannelRecord) {
	for id, msg := range snap.messages {
		channel, ok := channelLookup[msg.Record.ChannelID]
		if !ok {
			if guildID := snap.routes[msg.Record.ChannelID]; guildID != "" {
				msg.Record.GuildID = guildID
				if guildID == DirectMessageGuildID {
					channel = syntheticChannel(msg.Record.ChannelID, guildID, "")
					snap.channels[msg.Record.ChannelID] = channel
					channelLookup[msg.Record.ChannelID] = channel
					ok = true
				}
			}
		}
		if !ok {
			if msg.Record.GuildID != "" {
				for i := range msg.Attachments {
					msg.Attachments[i].GuildID = msg.Record.GuildID
				}
				for i := range msg.Mentions {
					msg.Mentions[i].GuildID = msg.Record.GuildID
				}
				msg.Record.RawJSON = withRawGuildID(msg.Record.RawJSON, msg.Record.GuildID)
				msg.PayloadJSON = withRawGuildID(msg.PayloadJSON, msg.Record.GuildID)
			}
			snap.messages[id] = msg
			continue
		}
		if channel.GuildID != "" {
			msg.Record.GuildID = channel.GuildID
			for i := range msg.Attachments {
				msg.Attachments[i].GuildID = channel.GuildID
			}
			for i := range msg.Mentions {
				msg.Mentions[i].GuildID = channel.GuildID
			}
		}
		if channel.Name != "" {
			msg.Record.ChannelName = channel.Name
		}
		msg.Record.RawJSON = withRawGuildID(msg.Record.RawJSON, msg.Record.GuildID)
		msg.PayloadJSON = withRawGuildID(msg.PayloadJSON, msg.Record.GuildID)
		snap.messages[id] = msg
	}
}

func resolvePendingChannels(snap snapshot, channelLookup map[string]store.ChannelRecord) {
	for progress := true; progress; {
		progress = false
		for id, pending := range snap.pendingChannels {
			guildID := firstNonEmpty(
				snap.channels[id].GuildID,
				channelLookup[id].GuildID,
				snap.routes[id],
				snap.channels[pending.ParentID].GuildID,
				channelLookup[pending.ParentID].GuildID,
				snap.routes[pending.ParentID],
			)
			if guildID == "" || guildID == DirectMessageGuildID {
				continue
			}
			pending.GuildID = guildID
			pending.RawJSON = withRawGuildID(pending.RawJSON, guildID)
			merged := mergeChannelRecord(channelLookup[id], pending)
			merged = mergeChannelRecord(snap.channels[id], merged)
			snap.channels[id] = merged
			channelLookup[id] = merged
			collectChannelRoute(snap, id, guildID)
			delete(snap.pendingChannels, id)
			progress = true
		}
	}
}

func reconcileThreads(snap snapshot, channelLookup map[string]store.ChannelRecord) {
	for _, msg := range snap.messages {
		if msg.Record.GuildID != "" && msg.Record.GuildID != DirectMessageGuildID && channelLookup[msg.Record.ChannelID].GuildID == "" {
			collectChannelRoute(snap, msg.Record.ChannelID, msg.Record.GuildID)
		}
	}
	resolvePendingChannels(snap, channelLookup)
	for _, msg := range snap.messages {
		if msg.Record.ChannelID == "" || msg.Record.ChannelID == msg.Record.ID {
			continue
		}
		if ch, ok := snap.channels[msg.Record.ID]; ok && isThreadKind(ch.Kind) && (ch.ParentID == "" || ch.ThreadParentID == "") {
			recordThreadParentHint(snap, msg.Record.ID, threadParentHint{
				parentID: msg.Record.ChannelID,
				guildID:  firstNonEmpty(msg.Record.GuildID, ch.GuildID),
			})
		} else if ch, ok := channelLookup[msg.Record.ID]; ok && isThreadKind(ch.Kind) && (ch.ParentID == "" || ch.ThreadParentID == "") {
			recordThreadParentHint(snap, msg.Record.ID, threadParentHint{
				parentID: msg.Record.ChannelID,
				guildID:  firstNonEmpty(msg.Record.GuildID, ch.GuildID),
			})
		} else if ch, ok := snap.pendingChannels[msg.Record.ID]; ok && isThreadKind(ch.Kind) && (ch.ParentID == "" || ch.ThreadParentID == "") {
			recordThreadParentHint(snap, msg.Record.ID, threadParentHint{
				parentID: msg.Record.ChannelID,
				guildID:  msg.Record.GuildID,
			})
		}
	}
	for threadID, hint := range snap.threadParents {
		guildID := firstNonEmpty(
			hint.guildID,
			snap.channels[threadID].GuildID,
			channelLookup[threadID].GuildID,
			snap.routes[threadID],
			snap.channels[hint.parentID].GuildID,
			channelLookup[hint.parentID].GuildID,
			snap.routes[hint.parentID],
		)
		if guildID == "" || guildID == DirectMessageGuildID {
			continue
		}
		collectChannelRoute(snap, threadID, guildID)
		_, inSnap := snap.channels[threadID]
		_, inPending := snap.pendingChannels[threadID]
		existing := mergeChannelRecord(channelLookup[threadID], snap.pendingChannels[threadID])
		existing = mergeChannelRecord(existing, snap.channels[threadID])
		updated := applyThreadHint(existing, threadID, guildID, hint)
		delete(snap.pendingChannels, threadID)
		delete(snap.threadParents, threadID)
		if inSnap || inPending || updated != existing {
			snap.channels[threadID] = updated
			channelLookup[threadID] = updated
		}
	}
	resolvePendingChannels(snap, channelLookup)
}

func withRawGuildID(rawJSON, guildID string) string {
	return withRawField(rawJSON, "guild_id", guildID)
}

func withRawField(rawJSON, key, value string) string {
	if rawJSON == "" || value == "" {
		return rawJSON
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &raw); err != nil {
		return rawJSON
	}
	raw[key] = value
	body, err := json.Marshal(raw)
	if err != nil {
		return rawJSON
	}
	return string(body)
}
