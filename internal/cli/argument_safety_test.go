package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openclaw/discrawl/internal/config"
	"github.com/openclaw/discrawl/internal/share"
	"github.com/openclaw/discrawl/internal/store"
	"github.com/stretchr/testify/require"
)

func TestBlankSnapshotArguments(t *testing.T) {
	for _, flag := range []string{"--include-channels", "--exclude-channels", "--ref"} {
		t.Run(flag, func(t *testing.T) {
			ctx, dir := t.Context(), t.TempDir()
			cfg, path := writeTestConfig(t, dir)
			cfg.Share.Remote = filepath.Join(dir, "synthetic.git")
			cfg.Share.RepoPath = filepath.Join(dir, "share")
			runGit(t, dir, "init", "--bare", cfg.Share.Remote)
			if flag == "--exclude-channels" {
				cfg.Share.Filter.ExcludeChannelIDs = []string{"c2"}
			} else {
				cfg.Share.Filter.IncludeChannelIDs = []string{"c1"}
			}
			require.NoError(t, config.Write(path, cfg))
			s := seedCLIStore(t, cfg.DBPath)
			require.NoError(t, s.UpsertChannel(ctx, store.ChannelRecord{ID: "c2", GuildID: "g1", Kind: "text", Name: "excluded", RawJSON: "{}"}))
			require.NoError(t, s.UpsertMessage(ctx, store.MessageRecord{
				ID: "local-only", GuildID: "g1", ChannelID: "c2", AuthorID: "u2",
				CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Content: "excluded", RawJSON: "{}",
			}))
			require.NoError(t, s.Close())
			args := []string{"--config", path, "publish", "--no-media", "--no-commit"}
			require.NoError(t, Run(ctx, args, io.Discard, io.Discard))
			before, err := share.ReadManifest(cfg.Share.RepoPath)
			require.NoError(t, err)
			var shard string
			for _, table := range before.Tables {
				if table.Name == "messages" {
					require.Equal(t, 1, table.Rows)
					require.Len(t, table.FileManifests, 1)
					shard = filepath.Join(cfg.Share.RepoPath, table.FileManifests[0].Path)
				}
			}
			contents, err := os.ReadFile(shard)
			require.NoError(t, err)
			if flag == "--ref" {
				args = []string{"--config", path, "update", "--force", "--no-fetch"}
			}
			db, err := os.ReadFile(cfg.DBPath)
			require.NoError(t, err)
			var out bytes.Buffer
			err = Run(ctx, append(args, flag, ""), &out, io.Discard)
			require.Equal(t, 2, ExitCode(err), "%v", err)
			require.ErrorContains(t, err, flag)
			after, err := share.ReadManifest(cfg.Share.RepoPath)
			require.NoError(t, err)
			require.Equal(t, before, after)
			got, err := os.ReadFile(shard)
			require.NoError(t, err)
			require.Equal(t, contents, got)
			s, err = store.OpenReadOnly(ctx, cfg.DBPath)
			require.NoError(t, err)
			_, rows, err := s.ReadOnlyQuery(ctx, "SELECT id FROM messages WHERE id = 'local-only'")
			require.NoError(t, err)
			require.NoError(t, s.Close())
			require.Len(t, rows, 1)
			data, err := os.ReadFile(cfg.DBPath)
			require.NoError(t, err)
			require.True(t, bytes.Equal(db, data))
			require.Empty(t, out.String())
		})
	}
}

func TestBlankQuerySelectors(t *testing.T) {
	ctx := t.Context()
	cfg, path := writeTestConfig(t, t.TempDir())
	s := seedCLIStore(t, cfg.DBPath)
	require.NoError(t, s.UpsertMember(ctx, store.MemberRecord{GuildID: "g1", UserID: "u1", Username: "fixture", RoleIDsJSON: "[]", RawJSON: "{}"}))
	require.NoError(t, addCLIAttachment(ctx, s, ""))
	require.NoError(t, s.Close())
	before, err := os.ReadFile(cfg.DBPath)
	require.NoError(t, err)
	for _, args := range [][]string{
		{"messages", "--since", "2026-12-01T00:00:00Z", "--channel", ""},
		{"messages", "--channel", "c1", "--before", ""},
		{"attachments", "--message", ""},
		{"attachments", "fetch", "--channel", ""},
		{"members", "show", ""},
	} {
		var out bytes.Buffer
		err := Run(ctx, append([]string{"--json", "--config", path}, args...), &out, io.Discard)
		require.Equal(t, 2, ExitCode(err), "%q: %v", args, err)
		require.Empty(t, out.String())
	}
	var out bytes.Buffer
	require.NoError(t, Run(ctx, []string{"--config", path, "--json", "tui", "--channel", "--help"}, &out, io.Discard))
	require.Contains(t, out.String(), "Usage: discrawl tui")
	require.NotContains(t, out.String(), "automatic updates work")
	after, err := os.ReadFile(cfg.DBPath)
	require.NoError(t, err)
	require.True(t, bytes.Equal(before, after))
}

func TestArgumentOrderCannotStartImport(t *testing.T) {
	dir := t.TempDir()
	cfg, path := writeTestConfig(t, dir)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, args := range [][]string{
		{"subscribe", "--force", filepath.Join(dir, "synthetic.git"), "--no-import"},
		{"sync", "--no-update", "--update=force", "--"},
		{"sync", "--update=nevr", "--update=force"},
		{"sync", "-update=force", "--all", "--guild", "g1"},
		{"sync", "--update=force", "--since", "invalid"},
		{"sync", "--update=force", "--skip-members", "--with-members"},
		{"publish", "unexpected", "--check"},
		{"tail", "unexpected", "--replay-failures-only"},
		{"sql", "--unsafe", "--confirm", "-", "--unsafe=false"},
		{"sql", "--unsafe", "--confirm", "SELECT 1", "--confirm=false"},
		{"sql", "-", "extra"},
		{"sql", "-unsafe", "SELECT 1"},
		{"sql", "--confirm", "SELECT 1"},
	} {
		err = Run(t.Context(), append([]string{"--config", path}, args...), io.Discard, io.Discard)
		require.Equal(t, 2, ExitCode(err), "%q: %v", args, err)
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, before, after)
		require.NoFileExists(t, cfg.DBPath)
	}
}
