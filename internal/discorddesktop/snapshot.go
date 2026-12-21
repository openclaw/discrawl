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
	unverified      map[string]bool
	messages        map[string]store.MessageMutation
	routes          map[string]channelRoute
	fileRoutes      map[string]channelRoute
	retryIDs        map[string]bool
	recheck         bool
	moreBatches     bool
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

// An archive replacement can remove messages and their channel while leaving
// the cache checkpoint intact. Retry admission without rewriting known metadata.
func (s snapshot) retrySnapshot(known map[string]store.ChannelRecord) snapshot {
	retry := newSnapshot()
	retry.messages, retry.routes = s.messages, s.routes
	for id, ch := range s.channels {
		if _, exists := known[id]; !exists {
			retry.channels[id] = ch
			if guild, ok := s.guilds[ch.GuildID]; ok {
				retry.guilds[ch.GuildID] = guild
			}
		}
	}
	return retry
}

func (s snapshot) mergeFileMessages(file snapshot, sources map[string][]messageSource, key string) {
	for id, msg := range file.messages {
		msg.Options.PreserveExisting = file.recheck || file.retryIDs != nil
		s.keepMessage(msg)
		sources[id] = append(sources[id], messageSource{key, msg.PayloadJSON, msg.Record.ChannelID, msg.Record.GuildID})
	}
}

// A pending file can hold the newest edit while an older observation from
// another file is ready to publish. Only publish sources for the accepted scope.
func (s snapshot) selectEvents(sources map[string][]messageSource, deferred map[string]bool) {
	for id, message := range s.messages {
		for _, source := range sources[id] {
			if !deferred[source.key] && source.channelID == message.Record.ChannelID && (source.guildID == "" || source.guildID == message.Record.GuildID) {
				message.EventPayloads = append(message.EventPayloads, withRawGuildID(source.payload, message.Record.GuildID))
			}
		}
		message.Options.AppendEvent = len(message.EventPayloads) > 0
		s.messages[id] = message
	}
}

// Cache file order is unrelated to Discord edit order. At the same revision,
// prefer a fresh observation over a metadata-only upgrade scan.
func (s snapshot) keepMessage(next store.MessageMutation) {
	id := next.Record.ID
	if prev, ok := s.messages[id]; ok {
		order := parseDiscordTime(next.Record.EditedAt).Compare(parseDiscordTime(prev.Record.EditedAt))
		if order < 0 || (order == 0 && next.Options.PreserveExisting && !prev.Options.PreserveExisting) {
			return
		}
	}
	s.messages[id] = next
}

const (
	wiretapFileIndexScope   = "wiretap:file_index:v4"
	wiretapFileIndexScopeV3 = "wiretap:file_index:v3"
	wiretapFileIndexScopeV2 = "wiretap:file_index:v2"
	wiretapFileIndexScopeV1 = "wiretap:file_index:v1"
)

const (
	fileStatusImported    = "imported"
	fileStatusSkipped     = "skipped"
	fileStatusRecheck     = "recheck"
	fileStatusFullPending = "full_pending"
	pendingChannelPrefix  = "channel:"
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

func resolveStoredScope(ctx context.Context, st *store.Store, snap snapshot, lookup map[string]store.ChannelRecord) error {
	for id, ch := range snap.pendingChannels {
		// Explicit thread metadata rules out a navigation-only DM inference.
		if route := snap.routes[id]; store.IsThreadKind(ch.Kind) && route.Scope == DirectMessageGuildID && !route.ConfirmedDM {
			snap.routes[id] = channelRoute{}
		}
	}
	if st == nil {
		return nil
	}
	// Old message-only imports could assign both the starter and its
	// placeholder channel to the guild of a link in the message body.
	confirmGuild := func(id string) error {
		known := lookup[id].GuildID
		if known == "" || known == DirectMessageGuildID || snap.routes[id].Scope == known || snap.unverified[id] {
			return nil
		}
		guild, err := st.CachedChannelGuild(ctx, id)
		if guild == "" {
			snap.unverified[id] = true
		} else if _, routed := snap.routes[id]; !routed {
			collectChannelRoute(snap, id, guild)
		}
		return err
	}
	for id, hint := range snap.threadParents {
		if err := confirmGuild(id); err != nil {
			return err
		}
		if err := confirmGuild(hint.parentID); err != nil {
			return err
		}
	}
	for id, ch := range snap.pendingChannels {
		if err := confirmGuild(id); err != nil {
			return err
		}
		if err := confirmGuild(ch.ParentID); err != nil {
			return err
		}
		if !store.IsThreadKind(ch.Kind) || (channelGuild(snap, lookup, id) != "" && !snap.unverified[id]) {
			continue
		}
		if starter, ok := snap.messages[id]; ok {
			if err := confirmGuild(starter.Record.ChannelID); err != nil {
				return err
			}
		}
		guild, parent, err := store.CachedThreadStarter(ctx, st.DB(), id)
		if err != nil {
			return err
		}
		if err := confirmGuild(parent); err != nil {
			return err
		}
		if guild != "" && snap.routes[parent].Scope == guild && (ch.ParentID == "" || ch.ParentID == parent) &&
			(lookup[id].GuildID == "" || lookup[id].GuildID == guild) {
			collectChannelRoute(snap, id, guild)
			if snap.routes[id].Scope == guild {
				delete(snap.unverified, id)
				recordThreadParentHint(snap, id, threadParentHint{parentID: parent, guildID: guild})
			}
		}
	}
	dms := map[string]bool{}
	for id, ch := range snap.channels {
		if ch.GuildID == DirectMessageGuildID {
			dms[id] = true
		}
	}
	for _, msg := range snap.messages {
		id := msg.Record.ChannelID
		if err := confirmGuild(id); err != nil {
			return err
		}
		if lookup[id].GuildID == DirectMessageGuildID || (snap.routes[id].Scope == DirectMessageGuildID && lookup[id].ID == "") {
			dms[id] = true
		}
	}
	// Do not checkpoint a page under a scope that the writer will reject.
	for id := range dms {
		dm, err := st.CachedDMRoute(ctx, id)
		if err != nil {
			return err
		}
		if dm.Allowed {
			continue
		}
		delete(snap.channels, id)
		previous, known, err := st.ChannelByID(ctx, id)
		if err != nil {
			return err
		}
		if known && previous.GuildID != DirectMessageGuildID {
			lookup[id] = lookupChannel(previous)
		} else {
			delete(lookup, id)
			snap.unverified[id] = true
		}
	}
	return nil
}

// A DM icon or navigation entry may outlive the cached conversation.
func applyDMRoutes(ctx context.Context, st *store.Store, snap snapshot, channelLookup map[string]store.ChannelRecord) error {
	if st == nil {
		return nil
	}
	misplaced, err := st.MisplacedDMChannels(ctx)
	if err != nil {
		return err
	}
	candidates := make(map[string]bool, len(misplaced))
	for _, id := range misplaced {
		candidates[id] = true
	}
	for id, route := range snap.routes {
		if route.Scope == DirectMessageGuildID && channelLookup[id].GuildID != DirectMessageGuildID {
			candidates[id] = true
		}
	}
	for id := range candidates {
		if snap.channels[id].GuildID == DirectMessageGuildID {
			continue
		}
		decision, err := st.CachedDMRoute(ctx, id)
		if err != nil {
			return err
		}
		if !decision.Repair {
			continue
		}
		dm := channelLookup[id]
		if dm.GuildID != DirectMessageGuildID {
			dm = syntheticChannel(id, DirectMessageGuildID, "")
		}
		snap.channels[id], channelLookup[id] = dm, dm
		delete(snap.unverified, id)
		snap.guilds[DirectMessageGuildID] = syntheticGuild(DirectMessageGuildID, DirectMessageGuildName)
	}
	return nil
}

// Checkpoint progress and scope corrections are independent. A snapshot
// import can restore an old guild-scoped copy after the icon was indexed.
func writeRouteCorrections(ctx context.Context, st *store.Store, routes map[string]channelRoute, known map[string]store.ChannelRecord, dryRun bool) (bool, error) {
	corrections := newSnapshot()
	corrections.routes = routes
	if err := applyDMRoutes(ctx, st, corrections, known); err != nil {
		return false, err
	}
	changed := len(corrections.channels) > 0
	if !changed || dryRun {
		return changed, nil
	}
	_, err := writeSnapshot(ctx, st, corrections, false)
	return changed, err
}

func finalizeSnapshot(snap snapshot, channelLookup map[string]store.ChannelRecord, totals scanTotals, stats *Stats, recordSkipped bool) unresolvedMessages {
	reconcileThreads(snap, channelLookup)
	reconcileMessages(snap, channelLookup)
	reconcileThreads(snap, channelLookup)
	inferDirectMessageNames(snap)
	reconcileMessages(snap, channelLookup)
	for id, ch := range snap.channels {
		parent := firstNonEmpty(ch.ParentID, ch.ThreadParentID)
		if parent != "" && !compatibleParent(ch.GuildID, channelGuild(snap, channelLookup, parent)) {
			ch.ParentID, ch.ThreadParentID = "", ""
			ch.RawJSON = withRawField(ch.RawJSON, "parent_id", "")
			snap.channels[id], channelLookup[id] = ch, ch
		}
	}
	unresolved := unresolvedMessages{}
	for id, msg := range snap.messages {
		guildID := msg.Record.GuildID
		knownGuild := channelLookup[msg.Record.ChannelID].GuildID
		if guildID == "" || (knownGuild != "" && knownGuild != guildID) {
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
			id := msg.Record.ChannelID
			channel := channelLookup[id]
			if channel.GuildID == "" {
				channel = syntheticChannel(id, guildID, msg.Record.ChannelName)
			}
			// Remember verified scope after eviction. Navigation alone still
			// permits correction by later DM metadata.
			if route := snap.routes[id]; route.Scope == guildID && channel.Kind == "text" && (channel.RawJSON == "" || store.SyntheticDesktopText(channel.RawJSON)) {
				switch {
				case route.VerifiedGuild:
					channel.RawJSON = channelRawJSON(nil, id, guildID, channel.Name, channel.Kind)
				case route.Navigation:
					raw := syntheticChannel(id, guildID, channel.Name).RawJSON
					channel.RawJSON = withRawField(raw, "route_guild_id", guildID)
				}
			}
			snap.channels[id] = channel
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
		previous := state.checkpoint(candidate.relKey)
		fingerprint := importedFingerprint(candidate.fingerprint)
		if ids := pending[candidate.relKey]; len(ids) != 0 {
			fingerprint = skippedFingerprint(candidate.fingerprint)
			fingerprint.PendingIDs = strings.Join(ids, ",")
			// An idle incremental pass does not undo full-cache publication.
			if previous.Status == fileStatusFullPending && sameFileFingerprint(previous, fingerprint) && previous.PendingIDs == fingerprint.PendingIDs {
				fingerprint.Status = fileStatusFullPending
			}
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
		unverified:      map[string]bool{},
		messages:        map[string]store.MessageMutation{},
		routes:          map[string]channelRoute{},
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
	for channelID, route := range next.routes {
		// An empty route marks a conflict that later batches must retain.
		mergeRoute(base.routes, channelID, route)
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

// Skip disputed scopes and tombstoned ancestry without blocking other channels.
func admittedCachedMessages(ctx context.Context, st *store.Store, messages []store.MessageMutation) ([]store.MessageMutation, unresolvedMessages, error) {
	type channelState struct {
		allowed bool
		name    string
		guild   string
	}
	admitted := map[string]channelState{}
	skipped := unresolvedMessages{}
	out := messages[:0]
	for _, message := range messages {
		channelID := message.Record.ChannelID
		channel, known := admitted[channelID]
		if !known {
			var err error
			if channel.allowed, err = st.ChannelCollectionAdmitted(ctx, channelID, ""); err != nil {
				return nil, nil, err
			}
			if channel.allowed {
				// FTS must use the name accepted by the store after metadata merging.
				row, _, err := st.ChannelByID(ctx, channelID)
				if err != nil {
					return nil, nil, err
				}
				channel.name, channel.guild = row.Name, row.GuildID
			}
			admitted[channelID] = channel
		}
		if channel.allowed && channel.guild == message.Record.GuildID {
			message.Record.ChannelName = firstNonEmpty(channel.name, message.Record.ChannelName)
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
		route, routed := snap.routes[msg.Record.ChannelID]
		if snap.unverified[msg.Record.ChannelID] || (!ok && snap.moreBatches && route.Scope == DirectMessageGuildID) {
			msg.Record.GuildID = ""
			snap.messages[id] = msg
			continue
		}
		corroborated := ok && msg.Record.GuildID != "" && msg.Record.GuildID == channel.GuildID
		if !corroborated && routed && channel.GuildID != DirectMessageGuildID && (route.Scope == "" || (ok && route.Scope != channel.GuildID)) {
			msg.Record.GuildID = ""
			snap.messages[id] = msg
			continue
		}
		if ok && msg.Record.GuildID != "" && channel.GuildID != "" && msg.Record.GuildID != channel.GuildID && channel.GuildID != DirectMessageGuildID {
			// Keep the explicit scope so admission rejects the mismatch.
			continue
		}
		if !ok {
			if guildID := route.Scope; guildID != "" {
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

func channelGuild(snap snapshot, lookup map[string]store.ChannelRecord, id string) string {
	return firstNonEmpty(snap.channels[id].GuildID, lookup[id].GuildID, snap.routes[id].Scope)
}

func compatibleParent(guild, parentGuild string) bool {
	return parentGuild == "" || (parentGuild == guild && guild != DirectMessageGuildID)
}

func resolvePendingChannels(snap snapshot, channelLookup map[string]store.ChannelRecord) {
	for progress := true; progress; {
		progress = false
		for id, pending := range snap.pendingChannels {
			parentGuild := channelGuild(snap, channelLookup, pending.ParentID)
			guildID := channelGuild(snap, channelLookup, id)
			// A legacy placeholder and a guildless type cannot corroborate
			// each other. Wait for a matching parent or a scoped observation.
			if _, disputed := snap.routes[id]; snap.unverified[id] && (disputed || guildID == "" || snap.routes[pending.ParentID].Scope != guildID) {
				continue
			}
			if guildID == "" && !snap.moreBatches {
				guildID = snap.routes[pending.ParentID].Scope
			}
			if !compatibleParent(guildID, parentGuild) {
				pending.ParentID, pending.ThreadParentID = "", ""
				pending.RawJSON = withRawField(pending.RawJSON, "parent_id", "")
			}
			if guildID == "" || guildID == DirectMessageGuildID {
				continue
			}
			pending.GuildID = guildID
			pending.RawJSON = withRawGuildID(pending.RawJSON, guildID)
			merged := mergeChannelRecord(channelLookup[id], pending)
			if scoped, ok := snap.channels[id]; ok {
				merged = fillPendingParent(scoped, pending)
			} else if scoped := channelLookup[id]; scoped.RawJSON != "" {
				merged = fillPendingParent(scoped, pending)
			}
			snap.channels[id] = merged
			channelLookup[id] = merged
			collectChannelRoute(snap, id, guildID)
			delete(snap.unverified, id)
			delete(snap.pendingChannels, id)
			progress = true
		}
	}
}

func reconcileThreads(snap snapshot, channelLookup map[string]store.ChannelRecord) {
	resolvePendingChannels(snap, channelLookup)
	for _, msg := range snap.messages {
		if msg.Record.ChannelID == "" || msg.Record.ChannelID == msg.Record.ID {
			continue
		}
		// A thread created from a message shares its starter's snowflake.
		for _, ch := range [...]store.ChannelRecord{snap.channels[msg.Record.ID], channelLookup[msg.Record.ID], snap.pendingChannels[msg.Record.ID]} {
			if !store.IsThreadKind(ch.Kind) || (ch.ParentID != "" && ch.ThreadParentID != "") {
				continue
			}
			recordThreadParentHint(snap, msg.Record.ID, threadParentHint{
				parentID: msg.Record.ChannelID,
				guildID:  firstNonEmpty(ch.GuildID, snap.routes[msg.Record.ChannelID].Scope),
			})
			break
		}
	}
	for threadID, hint := range snap.threadParents {
		parentGuild := channelGuild(snap, channelLookup, hint.parentID)
		guildID := firstNonEmpty(hint.guildID, snap.routes[hint.parentID].Scope)
		if snap.unverified[threadID] {
			if _, disputed := snap.routes[threadID]; disputed || guildID == "" || guildID != channelLookup[threadID].GuildID {
				continue
			}
		} else {
			guildID = firstNonEmpty(hint.guildID, channelGuild(snap, channelLookup, threadID), guildID)
		}
		if !compatibleParent(guildID, parentGuild) {
			delete(snap.threadParents, threadID)
			continue
		}
		if guildID == "" || guildID == DirectMessageGuildID {
			continue
		}
		collectChannelRoute(snap, threadID, guildID)
		_, inSnap := snap.channels[threadID]
		_, inPending := snap.pendingChannels[threadID]
		existing := mergeChannelRecord(channelLookup[threadID], snap.pendingChannels[threadID])
		existing = mergeChannelRecord(existing, snap.channels[threadID])
		updated := applyThreadHint(existing, threadID, guildID, hint)
		if updated.GuildID == guildID && updated.ThreadParentID == hint.parentID {
			delete(snap.unverified, threadID)
		}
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
	if rawJSON == "" || (value == "" && key != "parent_id") {
		return rawJSON
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &raw); err != nil {
		return rawJSON
	}
	if value == "" {
		delete(raw, key)
	} else {
		raw[key] = value
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return rawJSON
	}
	return string(body)
}
