package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/openclaw/discrawl/internal/config"
	"github.com/openclaw/discrawl/internal/store"
)

func TestLiteralSearchAndChannelFlags(t *testing.T) {
	cfg, path := writeTestConfig(t, t.TempDir())
	s := seedCLIStore(t, cfg.DBPath)
	require.NoError(t, s.UpsertChannel(t.Context(), store.ChannelRecord{
		ID: "c2", GuildID: "g1", Kind: "text", Name: "--json", RawJSON: "{}",
	}))
	require.NoError(t, s.Close())

	var out bytes.Buffer
	for _, prefix := range []string{"-", "--"} {
		out.Reset()
		require.NoError(t, Run(t.Context(), []string{"--config", path, "search", prefix + "limit", "1", "--", "-automatic"}, &out, &bytes.Buffer{}))
		require.Contains(t, out.String(), "automatic updates work")
		out.Reset()
		require.NoError(t, Run(t.Context(), []string{"--config", path, "channels", "resolve", prefix + "json", "--", "--json"}, &out, &bytes.Buffer{}))
		require.Contains(t, out.String(), "c2")
	}
	for _, literal := range []string{"--dm", "--channel", "--help"} {
		out.Reset()
		require.NoError(t, Run(t.Context(), []string{"--config", path, "search", "--", literal}, &out, &bytes.Buffer{}))
		require.Empty(t, out.String())
	}
	require.Equal(t, 2, ExitCode(Run(t.Context(), []string{"--config", path, "search", "--limit", "-1", "work"}, &out, &bytes.Buffer{})))
}

func TestDirectMessageSearchBounds(t *testing.T) {
	cfg, path := writeTestConfig(t, t.TempDir())
	s := seedCLIStore(t, cfg.DBPath)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	var batch []store.MessageMutation
	for i := 54; i >= 0; i-- {
		batch = append(batch, store.MessageMutation{Record: store.MessageRecord{
			ID: fmt.Sprintf("dm%02d", i), ChannelID: "c2", ChannelName: "Alice", GuildID: store.DirectMessageGuildID,
			CreatedAt: start.Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
			Content:   "work", NormalizedContent: "work", RawJSON: "{}",
		}})
	}
	require.NoError(t, s.UpsertMessages(t.Context(), batch))
	require.NoError(t, s.Close())

	search := func(flags ...string) []string {
		t.Helper()
		var out bytes.Buffer
		args := append([]string{"--config", path, "--json", "dms", "--search", "work"}, flags...)
		require.NoError(t, Run(t.Context(), args, &out, &bytes.Buffer{}))
		var rows []store.SearchResult
		require.NoError(t, json.Unmarshal(out.Bytes(), &rows))
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.MessageID
		}
		return ids
	}
	require.Len(t, search(), 50)
	require.Empty(t, search("--before", "2026-03-01T00:00:00Z"))
	require.Equal(t, []string{"dm51"}, search("--since", "2026-03-01T00:51:00Z", "--before", "2026-03-01T00:52:00Z", "--limit", "1"))
	require.Equal(t, []string{"dm53", "dm54"}, search("--last", "2"))
	require.Len(t, search("--all"), 55)
	require.Len(t, search("--last", "0"), 55)
	require.Len(t, search("--limit", "0"), 55)
	require.Len(t, search("--with", "Alice", "--all"), 55)
	require.Equal(t, []string{"dm54"}, search("--with", "Alice", "--last", "1"))
	require.Empty(t, search("--with", "Bob", "--all"))
}

func TestDMOptionsSkipUnavailableShare(t *testing.T) {
	dir := t.TempDir()
	cfg, path := writeTestConfig(t, dir)
	cfg.Share.Remote = filepath.Join(dir, "missing.git")
	cfg.Share.RepoPath = filepath.Join(dir, "share")
	cfg.Share.AutoUpdate = true
	require.NoError(t, config.Write(path, cfg))
	require.NoError(t, seedCLIStore(t, cfg.DBPath).Close())
	for _, args := range [][]string{
		{"search", "-dm", "work"},
		{"search", "work", "-dm=true"},
		{"search", "--dm", "--author", "-dm=false", "work"},
		{"search", "--author", "--", "--dm", "work"},
		{"messages", "--dm", "--author", "-dm=false"},
		{"attachments", "--dm", "--filename", "-dm=false"},
		{"messages", "-dm", "--last", "1"},
		{"attachments", "-dm", "--all"},
	} {
		require.NoError(t, Run(t.Context(), append([]string{"--config", path}, args...), &bytes.Buffer{}, &bytes.Buffer{}), args)
	}
	require.NoDirExists(t, cfg.Share.RepoPath)
}
