package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWiretapCheckpointStageIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	const scope = "wiretap:file_index:v3"
	old := WiretapImportStats{Messages: 1, FinishedAt: time.Now().UTC()}
	require.NoError(t, s.StageWiretapCheckpoint(ctx, scope, "old index", old))
	previous, err := s.GetSyncState(ctx, wiretapPendingStatsScope)
	require.NoError(t, err)
	_, err = s.DB().ExecContext(ctx, fmt.Sprintf(`create trigger deny_stage before insert on sync_state when new.scope='%s' begin select raise(abort, 'stage refused'); end`, wiretapPendingStatsScope))
	require.NoError(t, err)
	require.ErrorContains(t, s.StageWiretapCheckpoint(ctx, scope, "new index", WiretapImportStats{Messages: 2}), "stage refused")
	index, err := s.GetSyncState(ctx, scope)
	require.NoError(t, err)
	require.Equal(t, "old index", index, "a failed receipt write must roll back the associated file index")
	pending, err := s.GetSyncState(ctx, wiretapPendingStatsScope)
	require.NoError(t, err)
	require.Equal(t, previous, pending)
}

func TestWiretapCheckpointPublicationIsAtomicAndRetryable(t *testing.T) {
	for _, phase := range []string{"last_import", "last_stats", "remove_pending"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			s := openTestStore(t, ctx)
			defer func() { _ = s.Close() }()
			old := WiretapImportStats{Messages: 1, FinishedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
			require.NoError(t, s.PublishWiretapCheckpoint(ctx, &old))
			oldImport, err := s.GetSyncState(ctx, "wiretap:last_import")
			require.NoError(t, err)
			oldStats, err := s.GetSyncState(ctx, wiretapStatsScope)
			require.NoError(t, err)
			next := WiretapImportStats{Messages: 2, SkippedMessages: 1, FinishedAt: old.FinishedAt.Add(time.Hour)}
			require.NoError(t, s.StageWiretapCheckpoint(ctx, "wiretap:file_index:v3", "next index", next))
			staged, err := s.GetSyncState(ctx, wiretapPendingStatsScope)
			require.NoError(t, err)
			trigger := `create trigger deny_publish before insert on sync_state when new.scope='wiretap:last_import' begin select raise(abort, 'publish refused'); end`
			if phase == "last_stats" {
				trigger = fmt.Sprintf(`create trigger deny_publish before insert on sync_state when new.scope='%s' begin select raise(abort, 'publish refused'); end`, wiretapStatsScope)
			} else if phase == "remove_pending" {
				trigger = fmt.Sprintf(`create trigger deny_publish before delete on sync_state when old.scope='%s' begin select raise(abort, 'publish refused'); end`, wiretapPendingStatsScope)
			}
			_, err = s.DB().ExecContext(ctx, trigger)
			require.NoError(t, err)
			require.ErrorContains(t, s.PublishWiretapCheckpoint(ctx, nil), "publish refused")
			for scope, expected := range map[string]string{"wiretap:last_import": oldImport, wiretapStatsScope: oldStats, wiretapPendingStatsScope: staged} {
				actual, err := s.GetSyncState(ctx, scope)
				require.NoError(t, err)
				require.Equal(t, expected, actual, scope)
			}
			_, err = s.DB().ExecContext(ctx, `drop trigger deny_publish`)
			require.NoError(t, err)
			require.NoError(t, s.PublishWiretapCheckpoint(ctx, nil))
			body, err := s.GetSyncState(ctx, wiretapStatsScope)
			require.NoError(t, err)
			var recovered WiretapImportStats
			require.NoError(t, json.Unmarshal([]byte(body), &recovered))
			require.Equal(t, next, recovered)
			pending, err := s.GetSyncState(ctx, wiretapPendingStatsScope)
			require.NoError(t, err)
			require.Empty(t, pending)
		})
	}
}

func TestWiretapCheckpointRejectsUnusableRecoveryState(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	require.NoError(t, s.SetSyncState(ctx, "wiretap:last_import", "existing receipt"))
	require.NoError(t, s.SetSyncState(ctx, wiretapPendingStatsScope, "{"))
	require.ErrorContains(t, s.PublishWiretapCheckpoint(ctx, nil), "decode pending wiretap")
	pending, err := s.GetSyncState(ctx, wiretapPendingStatsScope)
	require.NoError(t, err)
	require.Equal(t, "{", pending, "a corrupt stage must remain available for diagnosis")
	previous, err := s.GetSyncState(ctx, "wiretap:last_import")
	require.NoError(t, err)
	require.Equal(t, "existing receipt", previous)
	_, err = s.DB().ExecContext(ctx, `alter table sync_state rename to unavailable_sync_state`)
	require.NoError(t, err)
	require.Error(t, s.PublishWiretapCheckpoint(ctx, nil))
	_, err = s.DB().ExecContext(ctx, `alter table unavailable_sync_state rename to sync_state`)
	require.NoError(t, err)
	invalid := WiretapImportStats{FinishedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}
	require.Error(t, s.StageWiretapCheckpoint(ctx, "wiretap:file_index:v3", "invalid", invalid))
	require.Error(t, s.PublishWiretapCheckpoint(ctx, &invalid))
	index, err := s.GetSyncState(ctx, "wiretap:file_index:v3")
	require.NoError(t, err)
	require.Empty(t, index)
	require.NoError(t, s.Close())
	require.Error(t, s.StageWiretapCheckpoint(ctx, "wiretap:file_index:v3", "closed", WiretapImportStats{}))
	require.Error(t, s.PublishWiretapCheckpoint(ctx, nil))
}
