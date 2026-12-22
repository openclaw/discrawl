package cli

import (
	"bytes"
	"io"
	"testing"

	"github.com/openclaw/discrawl/internal/store"
	"github.com/stretchr/testify/require"
)

func TestDashLeadingSelectors(t *testing.T) {
	cfg, path := writeTestConfig(t, t.TempDir())
	s := seedCLIStore(t, cfg.DBPath)
	require.NoError(t, s.UpsertMember(t.Context(), store.MemberRecord{
		GuildID: "g1", UserID: "u1", Username: "-first", DisplayName: "- first item", RoleIDsJSON: "[]", RawJSON: "{}",
	}))
	require.NoError(t, s.UpsertMember(t.Context(), store.MemberRecord{
		GuildID: "g1", UserID: "u2", Username: "unrelated", RoleIDsJSON: "[]", RawJSON: "{}",
	}))
	require.NoError(t, s.Close())

	for _, args := range [][]string{
		{"messages", "--author", "- first item"},
		{"messages", "--author", "-first"},
		{"members", "search", "- first item"},
		{"members", "search", "-first"},
		{"members", "search", "- first", "item"},
	} {
		var out bytes.Buffer
		err := Run(t.Context(), append([]string{"--config", path, "--json"}, args...), &out, io.Discard)
		require.NoError(t, err, "%q", args)
		require.Contains(t, out.String(), "u1", "%q", args)
		require.NotContains(t, out.String(), "unrelated")
	}
	var out bytes.Buffer
	require.NoError(t, Run(t.Context(), []string{"--config", path, "sql", "SELECT", "-1.5"}, &out, io.Discard))
	require.Contains(t, out.String(), "-1.5")
}
