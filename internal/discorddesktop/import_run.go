package discorddesktop

import (
	"context"
	"os"
	"sort"
	"strings"

	"github.com/openclaw/discrawl/internal/store"
)

type importRun struct {
	ctx               context.Context
	st                *store.Store
	opts              Options
	state             scanState
	rootFS            *os.Root
	channelLookup     map[string]store.ChannelRecord
	totals            scanTotals
	stats             *Stats
	base              snapshot
	pending           []fileCandidate
	pendingUnresolved unresolvedMessages
	pendingLookupSize int
	pendingRouteSize  int
}

func newImportRun(ctx context.Context, st *store.Store, opts Options, state scanState, rootFS *os.Root, stats *Stats) *importRun {
	return &importRun{
		ctx:               ctx,
		st:                st,
		opts:              opts,
		state:             state,
		rootFS:            rootFS,
		channelLookup:     copyChannelLookup(state.channels),
		totals:            newScanTotals(),
		stats:             stats,
		base:              newSnapshot(),
		pendingUnresolved: unresolvedMessages{},
		pendingLookupSize: -1,
		pendingRouteSize:  -1,
	}
}

func (r *importRun) scanCacheBatches(candidates []fileCandidate) error {
	for start := 0; start < len(candidates); start += checkpointEveryFiles {
		end := min(start+checkpointEveryFiles, len(candidates))
		batch := newSnapshotWithContext(r.base)
		batch.moreBatches = end < len(candidates)
		if err := r.scanBatch(candidates[start:end], batch, false); err != nil {
			return err
		}
		mergeSnapshotContext(r.base, batch)
	}
	return nil
}

func (r *importRun) scanBatch(candidates []fileCandidate, snap snapshot, retry bool) error {
	files, err := r.scanCandidates(candidates, snap)
	if err != nil {
		return err
	}
	if err := resolveStoredScope(r.ctx, r.st, snap, r.channelLookup); err != nil {
		return err
	}
	unresolved := finalizeSnapshot(snap, r.channelLookup, r.totals, r.stats, retry)
	pendingKeys := make(map[string][]string)
	pendingMessages := make(map[string]bool)
	for id := range unresolved {
		for _, source := range files.messageSources[id] {
			pendingKeys[source.key] = append(pendingKeys[source.key], id)
			pendingMessages[source.key] = true
		}
	}
	for id := range snap.pendingChannels {
		for _, key := range files.channelSources[id] {
			pendingKeys[key] = append(pendingKeys[key], pendingChannelPrefix+id)
		}
	}
	if !retry && len(pendingKeys) > 0 {
		if r.pendingLookupSize < 0 {
			r.pendingLookupSize = len(r.channelLookup)
			r.pendingRouteSize = len(snap.routes)
		}
		for _, file := range files.files {
			if len(pendingKeys[file.relKey]) != 0 {
				r.pending = append(r.pending, file)
			}
		}
		mergeUnresolved(r.pendingUnresolved, unresolved)
	}
	// An unchanged partial file with the same pending IDs has no new
	// messages to write. Keep parsing it for context and late resolution.
	progress := r.opts.DryRun
	for _, file := range files.files {
		ids := pendingKeys[file.relKey]
		sort.Strings(ids)
		prior := r.state.checkpoint(file.relKey)
		if prior.Status == fileStatusRecheck || prior.PendingIDs == "" || !sameFileFingerprint(prior, file.fingerprint) || prior.PendingIDs != strings.Join(ids, ",") {
			progress = true
		}
	}
	if !progress {
		snap = snap.retrySnapshot(r.state.channels)
	}
	snap.selectEvents(files.messageSources, pendingMessages)
	return commitSnapshot(r.ctx, r.st, r.opts, r.state, files.files, snap, pendingKeys, r.pendingUnresolved, r.totals, r.stats)
}

func (r *importRun) retryPending(scopeChanged bool) error {
	if len(r.pending) == 0 {
		return nil
	}
	if !scopeChanged && !r.pendingCanResolve() {
		recordUnresolved(r.pendingUnresolved, r.totals, r.stats)
		return nil
	}
	retry := newSnapshotWithContext(r.base)
	return r.scanBatch(r.pending, retry, true)
}

func (r *importRun) pendingCanResolve() bool {
	for _, ch := range r.base.pendingChannels {
		if r.base.routes[ch.ParentID].Scope != "" {
			return true
		}
	}
	for _, channelID := range r.pendingUnresolved {
		if r.base.routes[channelID].Scope == DirectMessageGuildID {
			return true
		}
	}
	return len(r.channelLookup) > r.pendingLookupSize || len(r.base.routes) > r.pendingRouteSize
}
