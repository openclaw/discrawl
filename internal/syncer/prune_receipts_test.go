package syncer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/require"

	"github.com/openclaw/discrawl/internal/store"
)

func TestPruneReceiptsSearchTailAndRestore(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.db")
	s, err := store.Open(ctx, path)
	require.NoError(t, err)
	handler := &tailHandler{store: s}
	msg := discordgo.Message{ID: "9", GuildID: "g1", ChannelID: "c1", Timestamp: time.Unix(1700000000, 0).UTC(), Author: &discordgo.User{ID: "u1", Username: "fixture"}}
	for _, content := range []string{"orchard", "orchard", "orchard", "apple", "orchard", "orchard"} {
		msg.Content = content
		require.NoError(t, handler.OnMessageCreate(ctx, &msg))
	}
	require.NoError(t, s.Close())
	type observation struct {
		Before, After []store.SearchResult
		Cursors       []string
		Raw, Legacy   int
	}
	observe := func(st *store.Store, resume bool) observation {
		t.Helper()
		var got observation
		require.NoError(t, st.DB().QueryRowContext(ctx, `select sum(observed_at<>'legacy'),sum(observed_at='legacy') from entity_observations where table_name='messages'`).Scan(&got.Raw, &got.Legacy))
		opts := store.SearchOptions{Query: "orchard", Limit: 10}
		got.Before, err = st.SearchMessages(ctx, opts)
		require.NoError(t, err)
		require.Len(t, got.Before, 1)
		tail := &tailHandler{store: st}
		for _, id := range []string{"", "8", "10"} {
			if id != "" {
				if !resume {
					break
				}
				next := msg
				next.ID = id
				require.NoError(t, tail.OnMessageCreate(ctx, &next))
			}
			for _, key := range []string{"channel:c1:latest_message_id", "tail:last_event"} {
				cursor, readErr := st.GetSyncState(ctx, key)
				require.NoError(t, readErr)
				got.Cursors = append(got.Cursors, cursor)
			}
		}
		if resume {
			got.After, err = st.SearchMessages(ctx, opts)
			require.NoError(t, err)
			require.Len(t, got.After, 3)
		}
		return got
	}
	var live, restored observation
	for _, stage := range []string{"before", "after"} {
		if stage == "after" {
			n, pruneErr := store.PruneReceipts(ctx, path, true)
			require.NoError(t, pruneErr)
			require.EqualValues(t, 2, n)
		}
		s, err = store.Open(ctx, path)
		require.NoError(t, err)
		snapshot := observe(s, false)
		backup := filepath.Join(dir, stage+".backup")
		_, err = s.DB().ExecContext(ctx, `vacuum into ?`, backup)
		require.NoError(t, err)
		require.NoError(t, s.Close())
		body, readErr := os.ReadFile(backup)
		require.NoError(t, readErr)
		copyPath := filepath.Join(dir, stage+".db")
		require.NoError(t, os.WriteFile(copyPath, body, 0o600))
		copyStore, openErr := store.Open(ctx, copyPath)
		require.NoError(t, openErr)
		require.Equal(t, snapshot, observe(copyStore, false))
		resumed := observe(copyStore, true)
		require.NoError(t, copyStore.Close())
		if stage == "before" {
			live, restored = snapshot, resumed
			require.Equal(t, 6, live.Raw)
			require.Equal(t, 1, live.Legacy)
			require.Equal(t, []string{"9", "9", "9", "8", "10", "10"}, restored.Cursors)
		} else {
			require.Equal(t, live, snapshot)
			require.Equal(t, restored, resumed)
		}
	}
}
