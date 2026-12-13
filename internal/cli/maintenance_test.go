package cli

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/openclaw/discrawl/internal/store"
	"github.com/stretchr/testify/require"
)

func TestMaintenanceCompactsWithoutConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.db")
	st, err := store.Open(t.Context(), path)
	require.NoError(t, err)
	_, err = st.DB().ExecContext(t.Context(), `insert into change_log(table_name,op,row_key,recorded_at_ms) values('messages','i','["1"]',?),('messages','i','["2"]',?),('messages','i','["3"]',?)`, time.Now().Add(-8*24*time.Hour).UnixMilli(), time.Now().UnixMilli(), time.Now().Add(-9*24*time.Hour).UnixMilli())
	require.NoError(t, err)
	require.NoError(t, st.Close())
	for _, apply := range []bool{false, true, false} {
		args := []string{"--config", filepath.Join(t.TempDir(), "missing.toml"), "maintenance", "compact-feed", "--db", path}
		if apply {
			args = append(args, "--apply")
		}
		var out bytes.Buffer
		require.NoError(t, Run(t.Context(), args, &out, &bytes.Buffer{}))
		require.Contains(t, out.String(), `"retention_seconds":604800`)
		st, err = store.OpenReadOnly(t.Context(), path)
		require.NoError(t, err)
		var entries int
		require.NoError(t, st.DB().QueryRowContext(t.Context(), `select count(*) from change_log`).Scan(&entries))
		if apply || entries == 2 {
			require.Equal(t, 2, entries)
		} else {
			require.Equal(t, 3, entries)
			require.Contains(t, out.String(), `"entries":1`)
		}
		require.NoError(t, st.Close())
	}
}

func TestMaintenanceRejectsInvalidInput(t *testing.T) {
	for _, args := range [][]string{
		{"wrong"},
		{"compact-feed"},
		{"compact-feed", "--db", "relative.db"},
		{"compact-feed", "--db", filepath.Join(t.TempDir(), "missing.db"), "--apply"},
		{"compact-feed", "--db", t.TempDir()},
		{"compact-feed", "--timeout", "0s"},
		{"compact-feed", "extra"},
		{"compact-feed", "--unknown"},
	} {
		require.Error(t, Run(t.Context(), append([]string{"maintenance"}, args...), &bytes.Buffer{}, &bytes.Buffer{}))
	}
	for _, args := range [][]string{{"maintenance"}, {"help", "maintenance"}, {"maintenance", "compact-feed", "--help"}} {
		var out bytes.Buffer
		require.NoError(t, Run(t.Context(), args, &out, &bytes.Buffer{}))
		require.Contains(t, out.String(), "seven-day")
	}
}
