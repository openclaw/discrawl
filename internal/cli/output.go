package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/openclaw/discrawl/internal/discorddesktop"
	"github.com/openclaw/discrawl/internal/headlinemetrics"
	"github.com/openclaw/discrawl/internal/media"
	"github.com/openclaw/discrawl/internal/report"
	"github.com/openclaw/discrawl/internal/share"
	"github.com/openclaw/discrawl/internal/store"
	"github.com/openclaw/discrawl/internal/syncer"
)

func (r *runtime) print(value any) error {
	if r.json {
		enc := json.NewEncoder(r.stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(value)
	}
	if r.plain {
		if err := printPlain(r.stdout, value); err == nil {
			return nil
		}
	}
	if err := printHuman(r.stdout, value); err == nil {
		return nil
	}
	enc := json.NewEncoder(r.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func printPlain(w io.Writer, value any) error {
	switch v := value.(type) {
	case []store.SearchResult:
		for _, row := range v {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", row.GuildID, row.ChannelID, row.AuthorID, row.Content)
		}
		return nil
	case []store.MemberRow:
		for _, row := range v {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", row.GuildID, row.UserID, row.Username)
		}
		return nil
	case store.MemberProfile:
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", v.Member.GuildID, v.Member.UserID, v.Member.Username)
		return nil
	case []store.ChannelRow:
		for _, row := range v {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", row.GuildID, row.ID, row.Kind, row.Name)
		}
		return nil
	case []store.MessageRow:
		for _, row := range v {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", formatTime(row.CreatedAt), row.GuildID, row.ChannelID, row.AuthorID, row.MessageID, row.Content)
		}
		return nil
	case []store.DirectMessageConversationRow:
		for _, row := range v {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%s\t%s\n", row.ChannelID, row.Name, row.MessageCount, row.AuthorCount, formatTime(row.FirstMessageAt), formatTime(row.LastMessageAt))
		}
		return nil
	case []store.MentionRow:
		for _, row := range v {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", formatTime(row.CreatedAt), row.GuildID, row.ChannelID, row.AuthorID, row.TargetType, row.TargetID, row.Content)
		}
		return nil
	case report.Digest:
		for _, row := range v.Channels {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%d\t%d\n", row.ChannelID, row.ChannelName, row.Kind, row.GuildID, row.Messages, row.Replies, row.ActiveAuthors)
		}
		return nil
	case report.Quiet:
		for _, row := range v.Channels {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\n", row.ChannelID, row.ChannelName, row.Kind, row.GuildID, row.LastMessage, row.DaysSilent)
		}
		return nil
	case report.Trends:
		for _, row := range v.Rows {
			for _, week := range row.Weekly {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\n", row.GuildID, row.ChannelID, row.ChannelName, row.Kind, formatTime(week.WeekStart), week.Messages)
			}
		}
		return nil
	default:
		return errors.New("no plain printer")
	}
}

func printUsage(w io.Writer) error {
	return printKongUsage(w)
}

func printCommandUsage(w io.Writer, args []string) error {
	if len(args) == 0 || len(args) > 2 {
		return usageErr(errors.New("usage: discrawl help <command> [subcommand]"))
	}
	topic := canonicalHelpTopic(strings.Join(args, " "))
	text, ok := commandUsage[topic]
	if ok {
		_, _ = fmt.Fprint(w, text)
		return nil
	}
	return usageErr(fmt.Errorf("unknown help topic %q", topic))
}

var commandUsage = map[string]string{
	"maintenance":               maintenanceUsage,
	"maintenance compact-feed":  maintenanceUsage,
	"acquire":                   acquireUsage,
	"delivery":                  deliveryUsage,
	"delivery prepare-seed":     deliveryUsage,
	"delivery prepare-retained": deliveryUsage,
	"delivery init":             deliveryUsage,
	"delivery capture":          deliveryUsage,
	"delivery drain":            deliveryUsage,
	"delivery cycle":            deliveryUsage,
	"metrics":                   headlinemetrics.Usage,
	"metrics collect":           headlinemetrics.Usage,
	"metrics import":            headlinemetrics.Usage,
	"metrics status":            headlinemetrics.Usage,
	"lexical":                   "Usage: discrawl lexical rebuild\n\nRebuild configured language indexes locally, without contacting Discord.\n",
	"lexical rebuild":           "Usage: discrawl lexical rebuild\n\nRun after enabling languages or replacing helpers, dictionaries, or Kiwi models.\n",
	"metadata": `Usage: discrawl metadata [--json]

Print the archive control manifest.
`,
	"version": "Usage: discrawl version\n\nPrint the Discrawl version.\n",
	"init": `Usage: discrawl init [--guild ID] [--db PATH] [--with-embeddings]

Discover accessible guilds and initialize configuration.
`,
	"sync": `Usage: discrawl sync [--full] [--all] [--all-channels] [--since RFC3339] [--channels IDS] [--include-stored-threads] [--concurrency N] [--source SOURCE] [--with-embeddings] [--with-media] [--skip-members|--with-members] [--latest-only] [--guild ID|--guilds IDS] [--update MODE|--no-update]

Sync Discord or desktop-cache data into the local archive.
With --source discord --channels, --include-stored-threads also selects stored
direct threads of selected text, announcement, and forum roots.
Configure Discord collection scope with sync.include_category_ids,
sync.exclude_channel_ids, and sync.exclude_channel_kinds; exclusions win.
`,
	"tail": `Usage: discrawl tail [--repair-every DURATION] [--repair-on-start] [--with-embeddings] [--embed-live] [--guild ID|--guilds IDS] [--replay-failures-only [--replay-limit N]]

Continuously archive new Discord messages.
Use --with-embeddings to queue live, replayed, and repair messages for embedding.
Use --embed-live to also process embeddings continuously without pausing capture.
Use --repair-on-start to catch up missed history as soon as the Gateway is connected.
The sync.include_category_ids, sync.exclude_channel_ids, and
sync.exclude_channel_kinds settings apply to live events and repair syncs.
`,
	"wiretap": `Usage:
  discrawl wiretap [flags]

Flags:
  --path PATH                  Discord Desktop cache path.
  --max-file-bytes N           Maximum cache file size to inspect.
  --full-cache                 Scan the full cache instead of recent files only.
  --dry-run                    Inspect cache data without writing archive rows.
  --watch-every DURATION       Repeat imports at this interval (minimum 1s).
  --stats                      Include archive coverage and watch deltas.
  --json                       Write JSON output.
`,
	"tui": `Usage: discrawl tui [--channel ID] [--author ID] [--limit N] [--include-empty] [--dm] [--guild ID|--guilds IDS] [--json]

Explore the archive in an interactive terminal UI.
`,
	"digest": `Usage: discrawl digest [--since DURATION] [--guild ID] [--channel ID_OR_NAME] [--top-n N]

Summarize recent archive activity.
`,
	"analytics": `Usage: discrawl analytics <quiet|trends> [flags]

Analyze inactive channels or week-over-week message trends.
`,
	"analytics quiet": `Usage: discrawl analytics quiet [--since DURATION] [--guild ID]

List channels with no activity in the lookback window.
`,
	"analytics trends": `Usage: discrawl analytics trends [--weeks N] [--guild ID] [--channel ID_OR_NAME]

Report week-over-week message counts per channel.
`,
	"dms": `Usage: discrawl dms [--with ID_OR_NAME] [--search TEXT] [--hours N|--days N|--since RFC3339] [--before RFC3339] [--limit N|--last N|--all] [--list] [--include-empty]

List local Discord Desktop conversations or messages.
`,
	"mentions": `Usage: discrawl mentions [--channel ID_OR_NAME] [--author ID_OR_NAME] [--target ID_OR_NAME] [--type user|role] [--days N|--since RFC3339] [--before RFC3339] [--limit N] [--guild ID|--guilds IDS]

List archived mentions matching at least one filter.
`,
	"embed": `Usage: discrawl embed [--limit N] [--batch-size N] [--rebuild]

Generate embeddings for queued archive messages.
`,
	"members": `Usage: discrawl members <list|show|search> [args]

List, inspect, or search archived Discord members.
`,
	"members list": `Usage: discrawl members list

List archived Discord members.
`,
	"members show": `Usage: discrawl members show [--messages N] ID_OR_QUERY

Show one member profile and recent messages.
`,
	"members search": `Usage: discrawl members search QUERY

Search archived Discord members.
`,
	"status": `Usage: discrawl status [--json]

Show archive status and freshness.
`,
	"report": `Usage: discrawl report [--published] [--readme PATH] [--field-notes]

Generate the archive activity report.
--field-notes requires --published and --readme; writes aggregate Markdown/JSON
notes under reports/ beside the README, with a separate README notes block.
Local reports include direct messages by default. --published excludes direct
messages, but still includes private guild content. --published rejects configured
share filters.
`,
	"doctor": `Usage: discrawl doctor [--json]

Check configuration, storage, credentials, and optional services.
`,
	"subscribe": `Usage: discrawl subscribe [--repo PATH] [--branch NAME] [--stale-after DURATION] [--no-auto-update] [--no-import] [--exact] [--force] [--with-embeddings] [--no-media] REMOTE

Configure and optionally import a read-only snapshot subscription.
`,
	"update": `Usage: discrawl update [--repo PATH] [--remote URL] [--branch NAME] [--force] [--ref REF] [--no-fetch] [--with-embeddings] [--no-media]

Update the configured snapshot subscription. Historical --ref imports require --force.
Use --no-fetch to import an externally refreshed checkout while holding its owner's lock; it cannot be combined with --ref.
`,
	"whoami": "Usage: discrawl whoami\n\nShow the configured remote identity.\n",
	"failures": `Usage:
  discrawl failures [--all] [--source SOURCE] [--guild ID] [--channel ID] [--limit N] [--json]

Lists unresolved local sync, import, media, embedding, and write failures by default. Use --all to include resolved rows retained for 90 days.
`,
	"coverage": `Usage:
  discrawl coverage [--guild ID] [--json]

Reports archive coverage across every guild by default, including named versus synthetic channels, message bounds, history-complete markers, and persisted wiretap skip counts.
`,
	"diagnostics": `Usage:
  discrawl diagnostics [--json]

Reports read-only SQLite integrity, WAL, freshness, and Discrawl sync-lock state.
`,
	"check-update": `Usage:
  discrawl check-update [--json] [--force]

Checks GitHub Releases for a newer discrawl build.
`,
	"search": `Usage:
  discrawl search [flags] <query>

Flags:
  --mode fts|semantic|hybrid  Search mode.
  --channel ID_OR_NAME        Filter by channel id or name.
  --author ID_OR_NAME         Filter by author id or name.
  --limit N                   Maximum results. Default: 20.
  --include-empty             Include empty/attachment-only messages.
  --dm                        Search local desktop DM cache.
  --guild ID                  Restrict to one guild id.
  --guilds ID,ID              Restrict to guild ids.
`,
	"attachments": `Usage:
  discrawl attachments [flags]
  discrawl attachments fetch [flags]

Flags:
  --channel ID_OR_NAME        Filter by channel id or name.
  --author ID_OR_NAME         Filter by author id or name.
  --message ID                Filter by message id.
  --filename TEXT             Filter by filename.
  --type TEXT                 Filter by content type.
  --hours N                   Attachments from the last N hours.
  --days N                    Attachments from the last N days.
  --since RFC3339             Attachments at or after timestamp.
  --before RFC3339            Attachments before timestamp.
  --limit N                   Maximum rows. Default: 200.
  --all                       Return all matching rows.
  --missing                   Only attachments without cached media.
  --dm                        Read local desktop DM cache.
  --guild ID                  Restrict to one guild id.
  --guilds ID,ID              Restrict to guild ids.

Fetch flags:
  --force                     Re-download already cached attachments.
  --max-bytes N               Per-attachment download cap.
`,
	"messages": `Usage:
  discrawl messages [flags]

Flags:
  --channel ID_OR_NAME        Filter by channel id or name.
  --author ID_OR_NAME         Filter by author id or name.
  --hours N                   Messages from the last N hours.
  --days N                    Messages from the last N days.
  --since RFC3339             Messages at or after timestamp.
  --before RFC3339            Messages before timestamp.
  --limit N                   Maximum rows. Default: 200.
  --last N                    Most recent N rows.
  --all                       Return all matching rows.
  --sync                      Refresh channel before reading; omit while tail is running.
  --include-empty             Include empty/attachment-only messages.
  --dm                        Read local desktop DM cache.
  --guild ID                  Restrict to one guild id.
  --guilds ID,ID              Restrict to guild ids.
`,
	"channels": `Usage:
  discrawl channels list
  discrawl channels show CHANNEL_ID
  discrawl channels resolve [--guild ID | --guilds ID,ID] [--json] ID_OR_NAME

Resolution prefers an exact channel id, then an exact name, then a unique partial name. Ambiguous names fail with candidate guild/channel ids.
`,
	"channels resolve": `Usage: discrawl channels resolve [--guild ID|--guilds IDS] [--json] ID_OR_NAME

Resolve a channel id or name with actionable ambiguity candidates.
`,
	"channels list": `Usage: discrawl channels list

List archived Discord channels.
`,
	"channels show": `Usage: discrawl channels show CHANNEL_ID

Show one archived Discord channel.
`,
	"sql": `Usage:
  discrawl sql [--unsafe --confirm] <query>
  discrawl sql [--unsafe --confirm] -

Flags:
  --unsafe                    Allow write queries.
  --confirm                   Required with --unsafe.

Read-only SQL is allowed by default. Use "-" or no query to read SQL from stdin.
`,
	"remote": `Usage:
  discrawl remote status
  discrawl remote archives
  discrawl remote login --endpoint URL
  discrawl remote login --endpoint URL --github-token-env GITHUB_TOKEN
  discrawl remote whoami

Reads the configured Cloudflare-backed remote archive without opening the local SQLite database.
`,
	"remote status": `Usage: discrawl remote status

Show the configured remote archive status.
`,
	"remote archives": `Usage: discrawl remote archives

List archives visible to the configured remote identity.
`,
	"remote login": `Usage: discrawl remote login [--endpoint URL] [--github-token-env ENV] [--no-browser] [--timeout DURATION] [--poll-interval DURATION] [--json]

Authenticate to a remote archive with GitHub device flow or an explicit token environment variable.
`,
	"remote whoami": `Usage: discrawl remote whoami

Show the configured remote identity.
`,
	"cloud": `Usage:
  discrawl cloud publish [--remote URL] [--archive ARCHIVE] [--token-env ENV]

Publishes the local non-DM SQLite archive into a Cloudflare-backed remote archive, using configured remote targets when flags are omitted.
`,
	"cloud publish": `Usage: discrawl cloud publish [--remote URL] [--archive ID] [--token-env ENV] [--sqlite-only | --export-only PATH] [--json]

Publish the local non-DM archive to a Cloudflare-backed remote, using configured targets when flags are omitted.
Use --export-only PATH to create the filtered SQLite snapshot without network access.
`,
	"publish": `Usage:
  discrawl publish [flags]
  discrawl publish --check [--public-only] [--include-channels IDS] [--exclude-channels IDS] [--json]

Use --check for a read-only, no-network scope preflight. Other publish flags write the configured snapshot repository.
`,
	"subscribe-cloud": `Usage:
  discrawl subscribe-cloud --endpoint URL --archive ARCHIVE [--token-env ENV]

Writes a read-only cloud archive config. This does not create or import a local SQLite database.
`,
}

func channelDisplayName(channelID, channelName string, metadataPresent bool) string {
	if !metadataPresent {
		return fmt.Sprintf("channel:%s (metadata missing)", channelID)
	}
	if strings.TrimSpace(channelName) != "" {
		return channelName
	}
	return "channel:" + channelID
}

func printRows(w io.Writer, cols []string, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, strings.Join(cols, "\t"))
	for _, row := range rows {
		_, _ = fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	return tw.Flush()
}

func printHuman(w io.Writer, value any) error {
	switch v := value.(type) {
	case syncRunStats:
		if _, err := fmt.Fprintf(w, "source=%s\n", v.Source); err != nil {
			return err
		}
		if v.Discord != nil {
			if _, err := fmt.Fprintf(w, "discord_guilds=%d\ndiscord_channels=%d\ndiscord_threads=%d\ndiscord_members=%d\ndiscord_messages=%d\n",
				v.Discord.Guilds, v.Discord.Channels, v.Discord.Threads, v.Discord.Members, v.Discord.Messages); err != nil {
				return err
			}
		}
		if v.Wiretap != nil {
			if _, err := fmt.Fprintf(w, "wiretap_visited=%d\nwiretap_files=%d\nwiretap_unchanged=%d\nwiretap_fast_skipped=%d\nwiretap_messages=%d\nwiretap_dm_messages=%d\nwiretap_dm_channels=%d\nwiretap_guild_messages=%d\nwiretap_skipped_messages=%d\nwiretap_skipped_channels=%d\nwiretap_checkpoints=%d\n",
				v.Wiretap.FilesVisited, v.Wiretap.FilesScanned, v.Wiretap.FilesUnchanged, v.Wiretap.CacheFilesFastSkipped, v.Wiretap.Messages, v.Wiretap.DMMessages, v.Wiretap.DMChannels, v.Wiretap.GuildMessages, v.Wiretap.SkippedMessages, v.Wiretap.SkippedChannels, v.Wiretap.Checkpoints); err != nil {
				return err
			}
		}
		if v.Media != nil {
			if _, err := fmt.Fprintf(w, "media_attachments=%d\nmedia_fetched=%d\nmedia_reused=%d\nmedia_skipped=%d\nmedia_failed=%d\nmedia_bytes=%d\n",
				v.Media.Attachments, v.Media.Fetched, v.Media.Reused, v.Media.Skipped, v.Media.Failed, v.Media.Bytes); err != nil {
				return err
			}
		}
		return nil
	case syncer.SyncStats:
		_, err := fmt.Fprintf(w, "guilds=%d channels=%d threads=%d members=%d messages=%d\n", v.Guilds, v.Channels, v.Threads, v.Members, v.Messages)
		return err
	case syncer.TailMessageReplayStats:
		_, err := fmt.Fprintf(
			w,
			"candidates=%d\nrecovered=%d\ndeferred=%d\npolicy_deferred=%d\n",
			v.Candidates,
			v.Recovered,
			v.Deferred,
			v.PolicyDeferred,
		)
		return err
	case discorddesktop.Stats:
		_, err := fmt.Fprintf(w, "path=%s\nvisited=%d\nfiles=%d\nskipped=%d\nunchanged=%d\nfast_skipped=%d\nobjects=%d\nguilds=%d\nchannels=%d\nmessages=%d\ndm_messages=%d\ndm_channels=%d\nguild_messages=%d\nskipped_messages=%d\nskipped_channels=%d\ncheckpoints=%d\nfull_cache=%t\ndry_run=%t\n",
			v.Path, v.FilesVisited, v.FilesScanned, v.FilesSkipped, v.FilesUnchanged, v.CacheFilesFastSkipped, v.JSONObjects, v.Guilds, v.Channels, v.Messages, v.DMMessages, v.DMChannels, v.GuildMessages, v.SkippedMessages, v.SkippedChannels, v.Checkpoints, v.FullCache, v.DryRun)
		return err
	case store.CoverageReport:
		return printCoverageHuman(w, v)
	case store.FailureReport:
		if _, err := fmt.Fprintf(w, "unresolved=%d\nreturned=%d\n", v.UnresolvedCount, len(v.Failures)); err != nil {
			return err
		}
		for _, row := range v.Failures {
			status := "unresolved"
			if !row.ResolvedAt.IsZero() {
				status = "resolved"
			}
			if _, err := fmt.Fprintf(
				w, "\n%s source=%s operation=%s guild=%s channel=%s message=%s %s=%s retries=%d last=%s\n%s: %s\n",
				status, row.Source, row.Operation, row.GuildID, row.ChannelID, row.MessageID,
				row.RelatedKind, row.RelatedID, row.RetryCount, formatTime(row.LastSeenAt),
				row.ErrorClass, row.ErrorMessage,
			); err != nil {
				return err
			}
		}
		return nil
	case wiretapProgress:
		if _, err := fmt.Fprintf(w, "import_messages=%d\nimport_channels=%d\nimport_skipped_messages=%d\nimport_skipped_channels=%d\n", v.Import.Messages, v.Import.Channels, v.Import.SkippedMessages, v.Import.SkippedChannels); err != nil {
			return err
		}
		if v.Delta != nil {
			if _, err := fmt.Fprintf(w, "delta_messages=%d\ndelta_channels=%d\ndelta_named_channels=%d\ndelta_synthetic_channels=%d\n", v.Delta.Messages, v.Delta.Channels, v.Delta.NamedChannels, v.Delta.SyntheticChannels); err != nil {
				return err
			}
		}
		return printCoverageHuman(w, v.Coverage)
	case store.Status:
		_, err := fmt.Fprintf(w, "db=%s\nguilds=%d\nchannels=%d\nthreads=%d\nmessages=%d\nmembers=%d\nembedding_backlog=%d\nlast_sync=%s\nlast_tail_event=%s\nunresolved_failures=%d\noldest_failure_at=%s\nattachment_text_failures=%d\n",
			v.DBPath, v.GuildCount, v.ChannelCount, v.ThreadCount, v.MessageCount, v.MemberCount, v.EmbeddingBacklog,
			formatTime(v.LastSyncAt), formatTime(v.LastTailEventAt), v.UnresolvedFailures, formatTime(v.OldestFailureAt), v.AttachmentTextFailures)
		return err
	case diagnosticsReport:
		_, err := fmt.Fprintf(w, "status=%s\ndb=%s\ndb_exists=%t\ndb_bytes=%d\njournal_mode=%s\nschema_version=%d\nwal=%s\nwal_exists=%t\nwal_bytes=%d\nintegrity=%s\nsync_lock=%s\nsync_lock_held=%t\nsync_lock_state=%s\ncatalog_state=%s\ncatalog_orphaned_messages=%d\ncatalog_orphaned_channel_ids=%d\nsafe_for_read_only_inspection=%t\n",
			v.Status, v.Database.Path, v.Database.Exists, v.Database.Bytes, v.Database.JournalMode,
			v.Database.SchemaVersion,
			v.Database.WAL.Path, v.Database.WAL.Exists, v.Database.WAL.Bytes, v.Database.Integrity,
			v.SyncLock.Path, v.SyncLock.Held, v.SyncLock.State, v.Catalog.State, v.Catalog.OrphanedMessageCount, v.Catalog.OrphanedChannelCount,
			v.SafeForReadOnlyInspection)
		if err != nil {
			return err
		}
		if v.SyncLock.Owner != nil {
			_, err = fmt.Fprintf(w, "writer_pid=%d\nwriter_alive=%t\nwriter_operation=%s\nwriter_phase=%s\nwriter_started_at=%s\nwriter_updated_at=%s\n",
				v.SyncLock.Owner.PID, v.SyncLock.Owner.Alive, v.SyncLock.Owner.Operation,
				v.SyncLock.Owner.Phase, v.SyncLock.Owner.StartedAt, v.SyncLock.Owner.UpdatedAt)
		}
		if err == nil && v.Freshness.LastSyncAt != "" {
			_, err = fmt.Fprintf(w, "last_sync_at=%s\n", v.Freshness.LastSyncAt)
		}
		if err == nil && v.Freshness.LastTailEventAt != "" {
			_, err = fmt.Fprintf(w, "last_tail_event_at=%s\n", v.Freshness.LastTailEventAt)
		}
		for _, warning := range v.Warnings {
			if err == nil {
				_, err = fmt.Fprintf(w, "warning=%s\n", warning)
			}
		}
		return err
	case share.PublishScopePreflight:
		_, err := fmt.Fprintf(w, "ready=%t\npublic_only=%t\nchannels_candidate=%d\nchannels_allowed=%d\nchannels_excluded=%d\nmessages_candidate=%d\nmessages_allowed=%d\nmessages_excluded=%d\nempty=%t\n",
			v.Ready, v.PublicOnly,
			v.Channels.Candidate, v.Channels.Allowed, v.Channels.Excluded,
			v.Messages.Candidate, v.Messages.Allowed, v.Messages.Excluded,
			v.Empty)
		if err != nil {
			return err
		}
		if v.EmptyReason != "" {
			_, err = fmt.Fprintf(w, "empty_reason=%s\n", v.EmptyReason)
		}
		if err == nil && v.RepairCommand != "" {
			_, err = fmt.Fprintf(w, "repair_command=%s\n", v.RepairCommand)
		}
		return err
	case channelResolution:
		if _, err := fmt.Fprintf(w, "status=%s\nquery=%s\n", v.Status, v.Query); err != nil {
			return err
		}
		if v.Match != "" {
			if _, err := fmt.Fprintf(w, "match=%s\n", v.Match); err != nil {
				return err
			}
		}
		if v.Selected != nil {
			_, err := fmt.Fprintf(w, "channel_id=%s\nguild_id=%s\nname=%s\nkind=%s\n", v.Selected.ChannelID, v.Selected.GuildID, v.Selected.Name, v.Selected.Kind)
			return err
		}
		for _, candidate := range v.Candidates {
			if _, err := fmt.Fprintf(w, "candidate=%s guild=%s name=%s kind=%s\n", candidate.ChannelID, candidate.GuildID, candidate.Name, candidate.Kind); err != nil {
				return err
			}
		}
		return nil
	case store.EmbeddingDrainStats:
		_, err := fmt.Fprintf(w, "processed=%d\nsucceeded=%d\nfailed=%d\nskipped=%d\nremaining_backlog=%d\nprovider=%s\nmodel=%s\ninput_version=%s\n",
			v.Processed, v.Succeeded, v.Failed, v.Skipped, v.RemainingBacklog, v.Provider, v.Model, v.InputVersion)
		if err != nil {
			return err
		}
		if v.Requeued > 0 {
			if _, err := fmt.Fprintf(w, "requeued=%d\n", v.Requeued); err != nil {
				return err
			}
		}
		if v.RateLimited {
			_, err = fmt.Fprintln(w, "rate_limited=true")
		}
		return err
	case []store.SearchResult:
		for _, row := range v {
			if _, err := fmt.Fprintf(w, "[%s/%s] %s %s\n%s\n\n", row.GuildID, channelDisplayName(row.ChannelID, row.ChannelName, row.ChannelMetadataPresent), row.AuthorName, formatTime(row.CreatedAt), row.Content); err != nil {
				return err
			}
		}
		return nil
	case []store.MessageRow:
		for _, row := range v {
			if _, err := fmt.Fprintf(w, "[%s/%s] %s %s\n%s\n\n", row.GuildID, channelDisplayName(row.ChannelID, row.ChannelName, row.ChannelMetadataPresent), row.AuthorName, formatTime(row.CreatedAt), row.Content); err != nil {
				return err
			}
		}
		return nil
	case []store.AttachmentRow:
		for _, row := range v {
			if _, err := fmt.Fprintf(w, "[%s/%s] %s %s\n%s type=%s size=%d status=%s media=%s url=%s\n\n",
				row.GuildID, row.ChannelName, row.AuthorName, formatTime(row.CreatedAt), row.Filename,
				row.ContentType, row.Size, firstNonEmpty(row.FetchStatus, "metadata"), row.MediaPath, firstNonEmpty(row.URL, row.ProxyURL)); err != nil {
				return err
			}
		}
		return nil
	case media.FetchStats:
		_, err := fmt.Fprintf(w, "attachments=%d\nfetched=%d\nreused=%d\nskipped=%d\nfailed=%d\nbytes=%d\n",
			v.Attachments, v.Fetched, v.Reused, v.Skipped, v.Failed, v.Bytes)
		return err
	case []store.DirectMessageConversationRow:
		tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "CHANNEL\tNAME\tMESSAGES\tAUTHORS\tFIRST\tLAST")
		for _, row := range v {
			_, _ = fmt.Fprintf(
				tw, "%s\t%s\t%d\t%d\t%s\t%s\n",
				row.ChannelID,
				row.Name,
				row.MessageCount,
				row.AuthorCount,
				formatTime(row.FirstMessageAt),
				formatTime(row.LastMessageAt),
			)
		}
		return tw.Flush()
	case []store.MentionRow:
		for _, row := range v {
			if _, err := fmt.Fprintf(w, "[%s/%s] %s -> %s:%s %s\n%s\n\n", row.GuildID, row.ChannelName, row.AuthorName, row.TargetType, firstNonEmpty(row.TargetName, row.TargetID), formatTime(row.CreatedAt), row.Content); err != nil {
				return err
			}
		}
		return nil
	case []store.MemberRow:
		tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "GUILD\tUSER\tNAME\tDISPLAY\tPROFILE")
		for _, row := range v {
			_, _ = fmt.Fprintf(
				tw, "%s\t%s\t%s\t%s\t%s\n",
				row.GuildID,
				row.UserID,
				row.Username,
				firstNonEmpty(row.DisplayName, row.Nick, row.GlobalName),
				memberProfileSummary(row),
			)
		}
		return tw.Flush()
	case store.MemberProfile:
		if _, err := fmt.Fprintf(
			w, "guild=%s\nuser=%s\nusername=%s\ndisplay=%s\njoined=%s\nbot=%t\n",
			v.Member.GuildID,
			v.Member.UserID,
			v.Member.Username,
			firstNonEmpty(v.Member.DisplayName, v.Member.Nick, v.Member.GlobalName),
			formatTime(v.Member.JoinedAt),
			v.Member.Bot,
		); err != nil {
			return err
		}
		if v.Member.XHandle != "" {
			if _, err := fmt.Fprintf(w, "x=%s\n", v.Member.XHandle); err != nil {
				return err
			}
		}
		if v.Member.GitHubLogin != "" {
			if _, err := fmt.Fprintf(w, "github=%s\n", v.Member.GitHubLogin); err != nil {
				return err
			}
		}
		if v.Member.Website != "" {
			if _, err := fmt.Fprintf(w, "website=%s\n", v.Member.Website); err != nil {
				return err
			}
		}
		if v.Member.Pronouns != "" {
			if _, err := fmt.Fprintf(w, "pronouns=%s\n", v.Member.Pronouns); err != nil {
				return err
			}
		}
		if v.Member.Location != "" {
			if _, err := fmt.Fprintf(w, "location=%s\n", v.Member.Location); err != nil {
				return err
			}
		}
		if v.Member.Bio != "" {
			if _, err := fmt.Fprintf(w, "bio=%s\n", v.Member.Bio); err != nil {
				return err
			}
		}
		if len(v.Member.URLs) > 0 {
			if _, err := fmt.Fprintf(w, "urls=%s\n", strings.Join(v.Member.URLs, ", ")); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(
			w, "message_count=%d\nfirst_message=%s\nlast_message=%s\n",
			v.MessageCount,
			formatTime(v.FirstMessageAt),
			formatTime(v.LastMessageAt),
		); err != nil {
			return err
		}
		if len(v.RecentMessages) == 0 {
			return nil
		}
		if _, err := fmt.Fprintln(w, "\nRecent messages:"); err != nil {
			return err
		}
		for _, row := range v.RecentMessages {
			if _, err := fmt.Fprintf(w, "[%s] %s\n%s\n\n", row.ChannelName, formatTime(row.CreatedAt), row.Content); err != nil {
				return err
			}
		}
		return nil
	case []store.ChannelRow:
		tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "GUILD\tCHANNEL\tKIND\tNAME")
		for _, row := range v {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", row.GuildID, row.ID, row.Kind, row.Name)
		}
		return tw.Flush()
	case report.Digest:
		for _, channel := range v.Channels {
			if _, err := fmt.Fprintf(w, "%s (%s)\n", channel.ChannelName, firstNonEmpty(channel.Kind, "unknown")); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "  messages=%d replies=%d authors=%d\n", channel.Messages, channel.Replies, channel.ActiveAuthors); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "  top posters  %s\n", formatRankedCounts(channel.TopPosters)); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "  top mentions %s\n\n", formatRankedCounts(channel.TopMentions)); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "Window: %s to %s (%s)\n", formatTime(v.Since), formatTime(v.Until), v.WindowLabel); err != nil {
			return err
		}
		_, err := fmt.Fprintf(w, "Totals: messages=%d replies=%d channels=%d authors=%d\n", v.Totals.Messages, v.Totals.Replies, v.Totals.Channels, v.Totals.ActiveAuthors)
		return err
	case report.Quiet:
		tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "CHANNEL\tKIND\tLAST MESSAGE\tDAYS SILENT")
		for _, row := range v.Channels {
			_, _ = fmt.Fprintf(
				tw, "%s\t%s\t%s\t%s\n",
				row.ChannelName,
				firstNonEmpty(row.Kind, "unknown"),
				firstNonEmpty(row.LastMessage, "never"),
				formatDaysSilent(row.DaysSilent),
			)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "\nWindow: %s to %s (%s)\n", formatTime(v.Since), formatTime(v.Until), formatWindowDuration(v.Until.Sub(v.Since))); err != nil {
			return err
		}
		_, err := fmt.Fprintf(w, "Totals: channels=%d\n", v.Totals.Channels)
		return err
	case report.Trends:
		tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
		header := []string{"CHANNEL", "KIND", "TOTAL"}
		weekStarts := make([]time.Time, 0, v.Weeks)
		if len(v.Rows) > 0 {
			for _, week := range v.Rows[0].Weekly {
				weekStarts = append(weekStarts, week.WeekStart)
			}
		} else {
			for i := range v.Weeks {
				weekStarts = append(weekStarts, v.Since.AddDate(0, 0, 7*i))
			}
		}
		for _, start := range weekStarts {
			header = append(header, start.Format(time.DateOnly))
		}
		_, _ = fmt.Fprintln(tw, strings.Join(header, "\t"))
		for _, row := range v.Rows {
			cols := []string{row.ChannelName, firstNonEmpty(row.Kind, "unknown"), strconv.Itoa(trendsRowTotal(row.Weekly))}
			for _, week := range row.Weekly {
				cols = append(cols, strconv.Itoa(week.Messages))
			}
			_, _ = fmt.Fprintln(tw, strings.Join(cols, "\t"))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		_, err := fmt.Fprintf(w, "\nWindow: %s to %s (%d weeks)\n", formatTime(v.Since), formatTime(v.Until), v.Weeks)
		return err
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if _, err := fmt.Fprintf(w, "%s=%v\n", key, v[key]); err != nil {
				return err
			}
		}
		return nil
	default:
		return errors.New("no human printer")
	}
}

func printCoverageHuman(w io.Writer, report store.CoverageReport) error {
	if _, err := fmt.Fprintf(
		w, "guilds=%d\nchannels=%d\nmessage_channels=%d\nnamed_channels=%d\nsynthetic_channels=%d\nmessages=%d\nhistory_complete_channels=%d\nknown_failures=%d\nunscoped_known_failures=%d\nlast_bot_sync=%s\nlast_wiretap_import=%s\nwiretap_skipped_messages=%d\nwiretap_skipped_channels=%d\n",
		report.Totals.GuildCount,
		report.Totals.ChannelCount,
		report.Totals.MessageChannelCount,
		report.Totals.NamedChannelCount,
		report.Totals.SyntheticChannelCount,
		report.Totals.MessageCount,
		report.Totals.HistoryCompleteChannelCount,
		report.Totals.KnownFailureCount,
		report.Totals.UnscopedKnownFailureCount,
		formatTime(report.LastBotSyncAt),
		formatTime(report.Wiretap.LastImportAt),
		report.Wiretap.SkippedMessages,
		report.Wiretap.SkippedChannels,
	); err != nil {
		return err
	}
	for _, guild := range report.Guilds {
		if _, err := fmt.Fprintf(
			w, "\n%s (%s): messages=%d channels=%d named=%d synthetic=%d known_failures=%d first=%s last=%s\n",
			guild.Name, guild.ID, guild.MessageCount, guild.ChannelCount,
			guild.NamedChannelCount, guild.SyntheticChannelCount, guild.KnownFailureCount,
			formatTime(guild.EarliestMessageAt), formatTime(guild.LatestMessageAt),
		); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(w, 2, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "CHANNEL\tID\tKIND\tSOURCE\tMESSAGES\tFAILURES\tFIRST\tLAST\tHISTORY")
		for _, channel := range guild.Channels {
			source := "named"
			if channel.Synthetic {
				source = "synthetic"
			}
			history := "unknown"
			if channel.HistoryComplete != nil && *channel.HistoryComplete {
				history = "complete"
			}
			_, _ = fmt.Fprintf(
				tw, "%s\t%s\t%s\t%s\t%d\t%d\t%s\t%s\t%s\n",
				channel.Name, channel.ID, channel.Kind, source, channel.MessageCount, channel.KnownFailureCount,
				formatTime(channel.EarliestMessageAt), formatTime(channel.LatestMessageAt), history,
			)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	return nil
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func memberProfileSummary(row store.MemberRow) string {
	parts := []string{}
	if row.XHandle != "" {
		parts = append(parts, "x:"+row.XHandle)
	}
	if row.GitHubLogin != "" {
		parts = append(parts, "gh:"+row.GitHubLogin)
	}
	if row.Website != "" {
		parts = append(parts, row.Website)
	}
	if row.Bio != "" {
		parts = append(parts, trimForTable(row.Bio))
	}
	return strings.Join(parts, " | ")
}

func trimForTable(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 40 {
		return value
	}
	return value[:37] + "..."
}

func formatRankedCounts(rows []report.RankedCount) string {
	if len(rows) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(rows))
	for _, row := range rows {
		parts = append(parts, fmt.Sprintf("%s (%d)", firstNonEmpty(row.Name, "unknown"), row.Count))
	}
	return strings.Join(parts, ", ")
}

func formatDaysSilent(days int) string {
	if days < 0 {
		return "-"
	}
	return strconv.Itoa(days)
}

func formatWindowDuration(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	if d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return d.String()
}

func trendsRowTotal(weekly []report.WeeklyCount) int {
	total := 0
	for _, row := range weekly {
		total += row.Messages
	}
	return total
}
