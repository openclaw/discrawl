package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/openclaw/discrawl/internal/store"
)

const maintenanceUsage = `Usage:
  discrawl maintenance compact-feed --db PATH [--apply] [--timeout 5m]

Preview the number of change-feed entries eligible for compaction. --apply
compacts the feed using its fixed seven-day retention window. PATH must name
an existing local archive. No credentials, configuration, collection or updates
are loaded. Receipt and evidence rows are retained. Output is always JSON.
`

func runMaintenance(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		_, err := io.WriteString(stdout, maintenanceUsage)
		return err
	}
	if args[0] != "compact-feed" {
		return usageErr(errors.New("maintenance requires compact-feed"))
	}
	fs := flag.NewFlagSet("maintenance compact-feed", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("db", "", "")
	apply := fs.Bool("apply", false, "")
	timeout := fs.Duration("timeout", 5*time.Minute, "")
	if err := fs.Parse(args[1:]); err != nil {
		return usageErr(err)
	}
	if fs.NArg() != 0 || !filepath.IsAbs(*path) || *timeout <= 0 {
		return usageErr(errors.New("maintenance requires an absolute --db path and positive timeout"))
	}
	info, err := os.Stat(*path)
	if err != nil || !info.Mode().IsRegular() {
		return usageErr(errors.New("maintenance --db must name an existing regular archive file"))
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	var st *store.Store
	if *apply {
		st, err = store.Open(ctx, *path)
	} else {
		st, err = store.OpenReadOnly(ctx, *path)
	}
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	now := time.Now()
	var count int64
	if *apply {
		count, err = st.CompactChangeFeed(ctx, now, store.ChangeFeedRetention)
	} else {
		count, err = st.CountCompactableChangeFeed(ctx, now)
	}
	result := struct {
		DryRun           bool  `json:"dry_run"`
		Entries          int64 `json:"entries"`
		RetentionSeconds int64 `json:"retention_seconds"`
	}{!*apply, count, int64(store.ChangeFeedRetention.Seconds())}
	// Compaction uses bounded transactions: a timeout may follow committed work.
	if writeErr := json.NewEncoder(stdout).Encode(result); writeErr != nil {
		return writeErr
	}
	return err
}
