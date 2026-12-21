package discorddesktop

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"github.com/openclaw/discrawl/internal/store"
)

type fileFingerprint struct {
	Size       int64  `json:"size"`
	ModUnixNS  int64  `json:"mod_unix_ns"`
	PendingIDs string `json:"pending_ids,omitempty"`
	Routes     string `json:"routes,omitempty"`
	Status     string `json:"status,omitempty"`
}

// Retain only the IDs needed for classification. A completed file can
// supply the only route for messages that appear in a later import.
func (f fileFingerprint) restoreRoutes(snap snapshot) {
	if f.Routes == "" {
		return
	}
	var routes map[string]channelRoute
	if json.Unmarshal([]byte(f.Routes), &routes) != nil {
		return
	}
	for id, route := range routes {
		if looksSnowflake(id) && (route.Scope == DirectMessageGuildID || route.Scope == "" || looksSnowflake(route.Scope)) {
			mergeRoute(snap.routes, id, route)
		}
	}
}

type scanState struct {
	previous map[string]fileFingerprint
	current  map[string]fileFingerprint
	channels map[string]store.ChannelRecord
	saved    map[string]fileFingerprint
}

func (s scanState) checkpoint(key string) fileFingerprint {
	if current, ok := s.current[key]; ok {
		return current
	}
	return s.previous[key]
}

func loadScanState(ctx context.Context, st *store.Store, opts Options) (scanState, error) {
	state := scanState{
		previous: map[string]fileFingerprint{},
		current:  map[string]fileFingerprint{},
		channels: map[string]store.ChannelRecord{},
	}
	if st == nil || opts.DryRun {
		return state, nil
	}
	raw, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	if err != nil {
		return state, err
	}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &state.previous); err != nil {
			state.previous = map[string]fileFingerprint{}
		}
	} else {
		migrated, err := loadLegacyFileIndex(ctx, st)
		if err != nil {
			return state, err
		}
		state.previous = migrated
	}
	state.saved = maps.Clone(state.previous)
	channels, err := st.Channels(ctx, "")
	if err != nil {
		return state, err
	}
	for _, channel := range channels {
		state.channels[channel.ID] = lookupChannel(channel)
	}
	return state, nil
}

func lookupChannel(channel store.ChannelRow) store.ChannelRecord {
	return store.ChannelRecord{
		ID:              channel.ID,
		GuildID:         channel.GuildID,
		ParentID:        channel.ParentID,
		Kind:            channel.Kind,
		Name:            channel.Name,
		IsPrivateThread: channel.IsPrivateThread,
		ThreadParentID:  channel.ThreadParentID,
	}
}

func loadLegacyFileIndex(ctx context.Context, st *store.Store) (map[string]fileFingerprint, error) {
	for _, scope := range []string{wiretapFileIndexScopeV3, wiretapFileIndexScopeV2, wiretapFileIndexScopeV1} {
		raw, err := st.GetSyncState(ctx, scope)
		if err != nil {
			return nil, err
		}
		legacy := map[string]fileFingerprint{}
		if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &legacy) != nil {
			continue
		}
		for relKey, fingerprint := range legacy {
			if !isImportedFingerprint(fingerprint) && fingerprint.PendingIDs == "" {
				continue
			}
			// An unchanged pending message list can still hide newly readable metadata.
			fingerprint.Status = fileStatusRecheck
			legacy[relKey] = fingerprint
		}
		return legacy, nil
	}
	return map[string]fileFingerprint{}, nil
}

func saveFileIndex(ctx context.Context, st *store.Store, index map[string]fileFingerprint, stats Stats) error {
	body, err := json.Marshal(index)
	if err != nil {
		return err
	}
	if stats.FinishedAt.IsZero() {
		stats.FinishedAt = time.Now().UTC()
	}
	return st.StageWiretapCheckpoint(ctx, wiretapFileIndexScope, string(body), coverageStats(stats))
}

func sameFileFingerprint(a, b fileFingerprint) bool {
	return a.Size == b.Size && a.ModUnixNS == b.ModUnixNS
}

func (s *snapshot) startFile(prior, current fileFingerprint) {
	unchanged := sameFileFingerprint(prior, current)
	s.recheck = unchanged && (prior.Status == fileStatusRecheck || prior.PendingIDs == "")
	s.retryIDs = nil
	if unchanged && !s.recheck {
		s.retryIDs = make(map[string]bool)
		for id := range strings.SplitSeq(prior.PendingIDs, ",") {
			s.retryIDs[id] = true
		}
	}
}

func isImportedFingerprint(fingerprint fileFingerprint) bool {
	return fingerprint.Status == "" || fingerprint.Status == fileStatusImported
}

func importedFingerprint(fingerprint fileFingerprint) fileFingerprint {
	fingerprint.Status = fileStatusImported
	fingerprint.PendingIDs = ""
	return fingerprint
}

func skippedFingerprint(fingerprint fileFingerprint) fileFingerprint {
	fingerprint.Status = fileStatusSkipped
	fingerprint.PendingIDs = ""
	return fingerprint
}

func snapshotHasChanges(snap snapshot) bool {
	return len(snap.guilds) > 0 || len(snap.channels) > 0 || len(snap.messages) > 0
}
