package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/openclaw/discrawl/internal/share"
)

type shareUpdateMode string

const (
	shareUpdateConfigured shareUpdateMode = "configured"
	shareUpdateAuto       shareUpdateMode = "auto"
	shareUpdateNever      shareUpdateMode = "never"
	shareUpdateForce      shareUpdateMode = "force"
)

func boolShareUpdateMode(enabled bool) shareUpdateMode {
	if enabled {
		return shareUpdateConfigured
	}
	return shareUpdateNever
}

func (m shareUpdateMode) String() string { return string(m) }

// Validate each occurrence, even if a wrapper appends another --update.
func (m *shareUpdateMode) Set(raw string) error {
	mode := shareUpdateMode(strings.ToLower(strings.TrimSpace(raw)))
	switch mode {
	case shareUpdateNever, shareUpdateAuto, shareUpdateForce:
		*m = mode
		return nil
	default:
		return fmt.Errorf("invalid --update %q; use auto, never, or force", raw)
	}
}

func (r *runtime) shareProgress(progress share.ImportProgress) {
	if progress.Phase == "" {
		return
	}
	phase := "share " + progress.Phase
	if progress.Table != "" {
		phase += " " + progress.Table
	}
	if progress.File != "" {
		phase += " " + progress.File
	}
	r.setSyncLockPhase(phase)
	attrs := []any{"phase", progress.Phase}
	if progress.Table != "" {
		attrs = append(attrs, "table", progress.Table)
	}
	if progress.Rows != 0 {
		attrs = append(attrs, "rows", progress.Rows)
	}
	if progress.TotalRows != 0 {
		attrs = append(attrs, "total_rows", progress.TotalRows)
	}
	if progress.File != "" {
		attrs = append(attrs, "file", progress.File, "file_index", progress.FileIndex, "file_count", progress.FileCount)
	}
	r.logger.Info("share import progress", attrs...)
}

func (r *runtime) nowUTC() time.Time {
	if r.now != nil {
		return r.now().UTC()
	}
	return time.Now().UTC()
}
