package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/openclaw/discrawl/internal/config"
	"github.com/openclaw/discrawl/internal/store"
	"github.com/stretchr/testify/require"
)

func TestChannelJSONResolvesRetainedForumTags(t *testing.T) {
	t.Setenv("DISCRAWL_NO_AUTO_UPDATE", "1")
	ctx := context.Background()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DBPath = filepath.Join(dir, "archive.db")
	cfgPath := filepath.Join(dir, "config.toml")
	require.NoError(t, config.Write(cfgPath, cfg))
	s, err := store.Open(ctx, cfg.DBPath)
	require.NoError(t, err)
	require.NoError(t, s.UpsertGuild(ctx, store.GuildRecord{ID: "g1", Name: "Fixture", RawJSON: "{}"}))
	require.NoError(t, s.UpsertChannel(ctx, store.ChannelRecord{ID: "f1", GuildID: "g1", Kind: "forum", Name: "support", RawJSON: `{"available_tags":[{"id":"1","name":"bug"},{"id":"2","name":"macOS"}]}`}))
	require.NoError(t, s.UpsertChannel(ctx, store.ChannelRecord{ID: "t1", GuildID: "g1", ParentID: "f1", ThreadParentID: "f1", Kind: "thread_public", Name: "post", RawJSON: `{"applied_tags":["2","1","3"]}`}))
	require.NoError(t, s.Close())
	for _, args := range [][]string{{"list"}, {"show", "t1"}} {
		var out bytes.Buffer
		cmd := append([]string{"--config", cfgPath, "--json", "channels"}, args...)
		require.NoError(t, Run(ctx, cmd, &out, &bytes.Buffer{}))
		var rows []struct {
			ID   string   `json:"id"`
			Tags []string `json:"tags"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &rows))
		found := false
		for _, row := range rows {
			if row.ID == "t1" {
				found = true
				require.Equal(t, []string{"macOS", "bug", "3"}, row.Tags)
			}
		}
		require.True(t, found)
	}
}
