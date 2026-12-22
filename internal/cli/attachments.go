package cli

import (
	"errors"
	"flag"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/openclaw/discrawl/internal/config"
	"github.com/openclaw/discrawl/internal/media"
	"github.com/openclaw/discrawl/internal/store"
)

func (r *runtime) runAttachments(args []string) error {
	if len(args) > 0 && args[0] == "fetch" {
		return r.runAttachmentsFetch(args[1:])
	}
	opts, err := r.parseAttachmentListFlags(flag.NewFlagSet("attachments", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	dm := slices.Equal(opts.GuildIDs, []string{store.DirectMessageGuildID})
	return r.withLocalStoreRead(!dm, func() error {
		missingOnly, limit := opts.MissingOnly, opts.Limit
		if missingOnly {
			opts.MissingOnly = false
			opts.Limit = 0
		}
		rows, err := r.store.ListAttachments(r.ctx, opts)
		if err != nil {
			return err
		}
		if missingOnly {
			cacheDir, err := config.ExpandPath(r.cfg.CacheDir)
			if err != nil {
				return configErr(err)
			}
			rows = filterMissingAttachmentMedia(cacheDir, rows)
			if limit > 0 && len(rows) > limit {
				rows = rows[:limit]
			}
		}
		return r.print(rows)
	})
}

func (r *runtime) runAttachmentsFetch(args []string) error {
	fs := flag.NewFlagSet("attachments fetch", flag.ContinueOnError)
	force := fs.Bool("force", false, "")
	maxBytes := fs.Int64("max-bytes", 0, "")
	opts, err := r.parseAttachmentListFlags(fs, args)
	if err != nil {
		return err
	}
	dm := slices.Equal(opts.GuildIDs, []string{store.DirectMessageGuildID})
	return r.withLocalStoreLocked(!dm, func() error {
		if !flagPassed(fs, "max-bytes") {
			*maxBytes = r.cfg.Sync.MaxAttachmentBytes
		}
		if *maxBytes <= 0 {
			return usageErr(errors.New("--max-bytes must be positive"))
		}
		cacheDir, err := config.ExpandPath(r.cfg.CacheDir)
		if err != nil {
			return configErr(err)
		}
		stats, err := media.Fetch(r.ctx, r.store, media.FetchOptions{
			CacheDir:     cacheDir,
			List:         opts,
			MaxBytes:     *maxBytes,
			Force:        *force,
			StatusUpdate: true,
			Now:          r.now,
		})
		if err != nil {
			return err
		}
		return r.print(stats)
	})
}

func filterMissingAttachmentMedia(cacheDir string, rows []store.AttachmentRow) []store.AttachmentRow {
	out := rows[:0]
	for _, row := range rows {
		if row.MediaPath == "" {
			out = append(out, row)
			continue
		}
		path, err := media.LocalPath(cacheDir, row.MediaPath)
		if err != nil {
			out = append(out, row)
			continue
		}
		if _, err := os.Stat(path); err != nil {
			out = append(out, row)
		}
	}
	return out
}

func (r *runtime) parseAttachmentListFlags(fs *flag.FlagSet, args []string) (store.AttachmentListOptions, error) {
	fs.SetOutput(io.Discard)
	channel := fs.String("channel", "", "")
	author := fs.String("author", "", "")
	messageID := fs.String("message", "", "")
	filename := fs.String("filename", "", "")
	contentType := fs.String("type", "", "")
	hours := fs.Int("hours", 0, "")
	days := fs.Int("days", 0, "")
	since := fs.String("since", "", "")
	before := fs.String("before", "", "")
	limit := fs.Int("limit", defaultMessageLimit, "")
	all := fs.Bool("all", false, "")
	missing := fs.Bool("missing", false, "")
	dm := fs.Bool("dm", false, "")
	guildsFlag := fs.String("guilds", "", "")
	guildFlag := fs.String("guild", "", "")
	if err := fs.Parse(args); err != nil {
		return store.AttachmentListOptions{}, usageErr(err)
	}
	if fs.NArg() != 0 {
		return store.AttachmentListOptions{}, usageErr(errors.New(fs.Name() + " takes flags only"))
	}
	if *hours < 0 || *days < 0 || *limit < 0 {
		return store.AttachmentListOptions{}, usageErr(errors.New("--hours, --days, and --limit must be >= 0"))
	}
	if countNonZero(*hours > 0, *days > 0, strings.TrimSpace(*since) != "") > 1 {
		return store.AttachmentListOptions{}, usageErr(errors.New("use only one of --hours, --days, or --since"))
	}
	sinceTime, beforeTime, err := r.parseMessageWindow(*hours, *days, *since, *before)
	if err != nil {
		return store.AttachmentListOptions{}, err
	}
	guildIDs, err := directMessageGuildScope(*dm, *guildFlag, *guildsFlag)
	if err != nil {
		return store.AttachmentListOptions{}, usageErr(err)
	}
	if *all {
		*limit = 0
	}
	return store.AttachmentListOptions{
		GuildIDs:    guildIDs,
		Channel:     *channel,
		Author:      *author,
		MessageID:   *messageID,
		Filename:    *filename,
		ContentType: *contentType,
		Since:       sinceTime,
		Before:      beforeTime,
		MissingOnly: *missing,
		Limit:       *limit,
	}, nil
}
