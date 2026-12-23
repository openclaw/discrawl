package cli

import (
	"errors"
	"flag"
	"io"

	"github.com/openclaw/discrawl/internal/report"
	"github.com/openclaw/discrawl/internal/share"
)

func (r *runtime) runReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	readmePath := fs.String("readme", "", "")
	published := fs.Bool("published", false, "")
	fieldNotes := fs.Bool("field-notes", false, "")
	if err := r.parseFlags(fs, args); err != nil {
		return usageErr(err)
	}
	if *fieldNotes && (!*published || *readmePath == "") {
		return usageErr(errors.New("report --field-notes requires --published and --readme"))
	}
	filter := share.FilterOptions{
		PublicOnly:        r.cfg.Share.Filter.PublicOnly,
		IncludeChannelIDs: r.cfg.Share.Filter.IncludeChannelIDs,
		ExcludeChannelIDs: r.cfg.Share.Filter.ExcludeChannelIDs,
	}
	if *published && filter.Active() {
		return usageErr(errors.New("report --published is not supported with share filters; filtered report stats would otherwise leak the full archive"))
	}
	activity, err := report.Build(r.ctx, r.store, report.Options{Published: *published})
	if err != nil {
		return err
	}
	if *readmePath == "" {
		for _, rows := range [][]report.RankedCount{activity.TopChannels, activity.TopAuthors} {
			for i := range rows {
				rows[i].Name = escapeLine(rows[i].Name)
			}
		}
	}
	section, err := report.RenderMarkdown(activity)
	if err != nil {
		return err
	}
	if *readmePath != "" {
		if *fieldNotes {
			err = report.WriteReadmeWithFieldNotes(*readmePath, section, activity)
		} else {
			err = report.WriteReadme(*readmePath, section)
		}
		if err != nil {
			return err
		}
		return r.print(map[string]any{
			"readme":            *readmePath,
			"generated_at":      activity.GeneratedAt,
			"latest_message_at": activity.LatestMessageAt,
		})
	}
	_, err = io.WriteString(r.stdout, escapeText(section))
	return err
}
