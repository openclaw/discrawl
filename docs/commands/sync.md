# `sync`

Refreshes SQLite from one or both archive sources.

By default, `sync` runs both live/local sources and does **not** import the Git snapshot first:

- Discord bot-token sync for bot-visible guild data
- local Discord Desktop cache import for classifiable cached messages and proven DMs

Use [`update`](update.html) when you want to pull/import the shared Git snapshot. Routine imports upsert changed shards without deleting local cache rows. If you intentionally want a sync run to import the snapshot before live deltas, pass `--update=auto` for the configured stale update mode (merge by default) or `--update=force` for an exact replacement. `--no-update` is accepted as an explicit no-op alias for the default.

Discrawl checks each update mode and the requested sync scope before importing.
The single-dash spelling `-update=force` now has the same effect as
`--update=force`. Both can remove local rows that are absent from the snapshot.
Omit the flag to skip the import.

Run one explicit `--full` pass when you want a complete historical guild archive. Use plain `sync` afterward for frequent latest-message and desktop-cache refreshes.

## Usage

```bash
discrawl sync
discrawl sync --update=auto
discrawl sync --update=force
discrawl sync --no-update
discrawl sync --full
discrawl sync --full --all
discrawl sync --guild 123456789012345678
discrawl sync --guilds 123,456 --concurrency 8
discrawl sync --source both      # default: bot API + desktop cache
discrawl sync --source discord   # bot API only; aliases: key, bot, api
discrawl sync --source wiretap   # desktop cache only; aliases: desktop, cache
discrawl sync --guild 123456789012345678 --all-channels
discrawl sync --channels 111,222 --since 2026-03-01T00:00:00Z
discrawl sync --with-embeddings
discrawl sync --with-media
```

## Sources

| Source | Reads from | Stores |
| --- | --- | --- |
| `both` | Discord bot API and local Discord Desktop cache | bot-visible guild data plus classifiable cached desktop messages |
| `discord` / `key` | Discord bot API | guilds, channels, threads, members, and messages the bot can access |
| `wiretap` | local Discord Desktop cache files | classifiable cached messages; proven DMs are stored under `@me` |

## Bot sync modes

| Command | Use when | Behavior |
| --- | --- | --- |
| `discrawl sync` | routine refresh | skips member refreshes, discovers active and newly archived threads, fully indexes new threads, fetches one newest page for other cursorless channels, and otherwise fetches only new messages |
| `discrawl sync --update=auto` | hybrid Git/live refresh | applies the configured stale snapshot update mode first, then runs the routine live refresh |
| `discrawl sync --update=force` | intentional exact reconciliation | replaces public snapshot tables first, then runs the routine live refresh |
| `discrawl sync --all-channels` | repair pass | broad incremental sweep across every stored channel/thread, including archived threads |
| `discrawl sync --full` | historical backfill | crawls older history until channels are complete |

## Flags

- `--source <both|discord|wiretap>` - which archive sources to read
- `--update <auto|force|never>` - apply the configured stale snapshot update mode, force an exact replacement, or skip snapshot import before live deltas
- `--full` - historical backfill (slow on large guilds)
- `--all-channels` - broader incremental sweep across every stored channel/thread
- `--latest-only` - explicit latest-only run (also the default for untargeted `sync`)
- `--all` - ignore `default_guild_id` and fan out across every discovered guild
- `--guild <id>` / `--guilds <id,id>` - target specific guilds
- `--channels <id,id>` - target specific channels (forum and media channel ids expand to their threads)
- `--include-stored-threads` - with `--source discord --channels`, also target stored direct threads of the selected text, announcement, and forum channels; does not discover new threads or change ordinary channel selection
- `--since <RFC3339>` - limit initial history and `--full` backfill to messages at or after this timestamp
- `--concurrency <n>` - override worker count (default auto-sized: floor 8, cap 32)
- `--skip-members` - refresh guild/channel/message data without crawling members
- `--with-members` - refresh guild members even during the default latest-only sync; fail if the member crawl cannot complete
- `--with-embeddings` - also enqueue changed messages into `embedding_jobs`
- `--with-media` - after sync, download missing attachment media into `cache_dir/media`

## Notes

- `--latest-only` is the default for untargeted `sync`. Use `--all-channels` to opt out without doing a full historical crawl.
- `--with-media` records expired or removed Discord CDN URLs as failed fetches with the HTTP status, commonly `404`.
- `--with-media` updates the local cache only; run `publish --push` afterward to include cached non-DM media in the Git backup as gzip-compressed files.
- `--since` does not mark older history as complete, so a later `sync --full` without `--since` can continue the backfill.
- Untargeted `--full --since` runs discover the normal channel catalog even when stored channels have incomplete older history; only unwindowed `--full` runs resume that backlog before discovery.
- `--full --since <RFC3339>` reads from each channel's current head to that boundary and verifies current history permissions before and after the scan. Successful scans record their `[since, until)` coverage even when no messages exist in that window. The `channel:<id>:history_window:v1:<since>` sync-state record binds the guild, channel, native type, UTC bounds, completion time, and terminal pagination boundary. Distinct lower bounds retain separate records; routine latest-only syncs do not extend them. These records do not mark older history complete.
- Voice and stage text chats use the same history path as text channels. Verifying their history requires `VIEW_CHANNEL`, `READ_MESSAGE_HISTORY`, and `CONNECT`.
- Targeted bot syncs (`--source discord --channels <ids>`) refresh Desktop-imported channel placeholders and their parent metadata from Discord before crawling messages. Unavailable metadata or missing parent or permission evidence fails the sync visibly; ordinary cached channels keep their existing behavior. Ancestor metadata refreshes do not crawl ancestor messages or reset history and archive cursors. This is still a message sync: `--since` limits initial history and backfill, not fetching new messages after an existing cursor.
- Long runs emit periodic progress logs to stderr.
- Heartbeat logs (`message sync waiting`) name the oldest active channel and per-channel page activity if in-flight channels stop completing for a while.
- Every run ends with a `message sync finished` summary.
- Each channel crawl has a bounded runtime budget; pathological channels are deferred and retried next sync.
- Guild and archived-thread pagination reports a cursor error if Discord repeats a page instead of continuing indefinitely.
- Full message pages with missing or repeated cursors stop the channel crawl with an error and preserve its last usable backfill checkpoint.
- Retryable failures and unavailable-channel markers are tracked per channel; stale unavailable markers are cleared after a later successful crawl.
- A channel that fails with missing access carries an unavailable marker, and routine syncs pass over it while the marker is inside its seven-day window. The next routine sync after the marker reaches seven days retries the channel. To retry sooner: `sync --guild <id> --full` attempts every channel in the guild immediately, marked ones included, and `sync --channels <id>` retries a single channel immediately. `doctor` reports `unavailable_markers_active` (inside the window, so currently passed over) and `unavailable_markers_expired` (due for another attempt).
- Full sync retries marked channels even when their older history is complete. When only unavailable channels remain in the cached backlog, it also discovers new channels; the retry and discovery phases do not request the same channel twice.
- Marker cleanup is best-effort, so one missing local sync-state row cannot crash the run.
- Member refresh is best-effort and gives up after five minutes without a caller-supplied deadline. Routine latest-only syncs skip it unless `--with-members` is set.
- Routine refreshes keep a per-parent archived-thread cursor, so they discover threads archived between runs without rescanning the historical thread catalog. Public and moderator-visible private archives use timestamp cursors. Without Manage Threads, joined private archives use complete ID-paginated scans because creation IDs do not indicate when a thread was archived or joined.
- When the archive is already complete, `sync --full` reuses backlog markers and the same incremental thread discovery instead of revisiting every stored archived thread.
- Completed channels with no stored messages are verified with a full crawl when Discord still reports a last message. Routine sync skips channels verified empty; `--full` rechecks them. A `--since` window does not initiate this recovery.
- Interrupted recovery resumes from its own saved page checkpoint on the next unwindowed sync, including after cancellation or process termination. Messages ingested in the meantime do not mark the older history complete.
- Failed recovery leaves partial history resumable. After cancellation, restoring a still-empty channel's completion marker uses the existing five-second failure-cleanup budget.

## Scheduled PostgreSQL acquisition

`operations/discrawl-acquire@.service` and `.timer` are inactive Linux templates
for the existing `discrawl acquire` command. They do not install themselves,
prepare a source or enable a timer. Before activation, qualify the PostgreSQL
source/binding, acquisition stream, channel permissions and completed channel
horizon. Establish the first window separately with an explicit `--since`;
the recurring command never guesses a starting boundary or resets progress.

Each instance uses the existing `discrawl` account and
`/var/lib/discrawl/<instance>` working directory. The persistent
`acquisition.lock` serializes that source's invocations; manual acquisition must
use the same lock. Do not configure multiple instances for the same source with
different locks. A source with several channels needs an explicitly reviewed
channel schedule; this template acquires exactly one channel, without discovery
or implicit thread expansion.

The root-owned mode-0600 `/etc/discrawl/acquire-<instance>.env` supplies:

- `DISCRAWL_ORIGIN`: the qualified API origin (HTTPS except loopback fixtures).
- `DISCRAWL_SOURCE`: the canonical registered source ID.
- `DISCRAWL_GUILD_ID` and `DISCRAWL_CHANNEL_ID`: the admitted guild/channel.
- `DISCRAWL_PUBLISHER_TOKEN`: the source-scoped API publisher credential.

Keep `DISCORD_BOT_TOKEN` in a separate root-owned mode-0600
`/etc/discrawl/provider-<instance>.env`. No reader token, personal GitHub token,
local archive config or delivery credential is required. Systemd reads both
files before changing to the service account. The command opens no local SQLite
archive or outbox and does not load the normal Discrawl config.

The service runs at most 20 provider pages within a 90-second command deadline,
inside a 120-second service timeout, with 30 seconds for termination, 512 MiB
memory and one CPU. It resumes API-owned run identity, page cursor and original
window after interruption. Missing initial progress or API/provider failure
stops visibly; there is no SQLite fallback or immediate restart loop. The timer
starts two minutes after boot, then five minutes after completion, with up to
15 seconds of jitter. Validate the exact units with `systemd-analyze verify`
and qualify their resource limits and completed API horizon before activation.

This remains message-creation acquisition: it does not collect old-message
edits, deletion events, attachment downloads, channel discovery or complete
thread history. Keep those coverage gaps explicit. Retire the old SQLite
acquisition and delivery schedule for a source only after its replacement is
qualified; preserve retained evidence and recovery paths.

## Legacy SQLite latest-only acquisition on Linux

`operations/discrawl-latest@.service` and `.timer` are inactive templates for an
already-qualified native SQLite source. The selected-history
`operations/discrawl-selected@.service` and `.timer` are also legacy SQLite
templates. All remain inactive source templates, preserved for existing local
and recovery contracts; they are not PostgreSQL acquisition. They do not create
a source, enroll a bot, change permissions, import a snapshot, or enable delivery. Deployment and
credential custody need explicit operator admission before enabling an instance.

For instance `community`, use the existing `discrawl` account and qualified
`/var/lib/discrawl/community/acquisition.toml`. Keep its database, cache, log and
share paths inside that source directory. Admit `sync.source = "discord"`,
`sync.full_history = false`, `sync.concurrency = 1`, disabled attachment text,
media and embeddings, and disabled share auto-update. Keep the existing guild
and channel policy. Set `discord.token_source = "env"` and
`discord.token_env = "DISCORD_BOT_TOKEN"`; no desktop or user-token fallback.

Install the matching Discrawl binary at `/usr/local/bin/discrawl` and this
revision's `scripts/private_discord_checkpoint.py` at
`/usr/local/libexec/discrawl/private_discord_checkpoint.py`, both root-owned and
not writable by the service account. Python 3.11 or newer is required. Put only
the approved bot credential and configured guild ID in root-owned mode-0600
`/etc/discrawl/acquisition-community.env` as `DISCORD_BOT_TOKEN` and
`DISCRAWL_GUILD_ID`. The latter must identify the already-admitted guild; it is
passed as one argument, never evaluated as shell text. No publisher, reader,
GitHub or fleet credential belongs in this file. A pre-start check rejects an
empty normalized bot token before the native environment resolver could try
its keyring fallback; it also requires a nonempty numeric guild ID.

The service runs the native supervisor's `run --timeout 1200 --phase latest`
with `sync --source discord --guild <configured-id> --no-update --latest-only
--skip-members --with-media=false --concurrency 1`. It uses a nonblocking
`acquisition.lock`; direct operator acquisitions must use the same lock and
must not unlink it. `flock --no-fork` makes the supervisor the service's main
process, so a stop reaches its owned-child termination and reaping path.
The native deadline is 20 minutes, with a 21-minute unit ceiling and 20-second
stop grace. The journal receives bounded supervisor records, not raw native
stdout, stderr or credentials. Lock contention exits 75 visibly.

The timer waits five minutes after completion, plus up to 15 seconds of jitter;
it cannot overlap its own running service. Its boot trigger can run immediately
when enabled on an already-running host. Acquisition retains the native
`.discrawl-sync.lock` writer boundary. Delivery keeps its separate outbox lock
and reads one coherent native snapshot, so it need not block the entire crawl.
Do not replace these owners with a shared cross-service lock.

Validate the installed units with native `systemd-analyze verify`, then qualify
one actual timer invocation and its next due time. Preserve partial progress on
failure; inspect the native terminal record before intervening. Routine sync
honors existing unavailable markers and their normal seven-day retry policy;
do not clear markers or substitute `--full` to make a run pass. A successful
latest-only run does not prove historical or full-day report completeness.
Native latest-only behavior still fills incomplete thread history when needed;
the template does not replace those existing per-thread recovery rules.
Rollback disables only this acquisition timer and settles its own service;
retain source data, locks, markers and the independently managed delivery timer.

## Re-fetching Components V2 messages archived with empty text

Discrawl versions before Components V2 support stored messages sent with the `IS_COMPONENTS_V2` flag (`32768`), such as app-posted GitHub cards, without their component tree or text. This affects both bot sync and Desktop cache imports. Those rows cannot be rebuilt locally, and routine runs don't re-read them: `sync`, `--all-channels`, `--full` and `--channels` only request messages after each channel's stored cursor, and `wiretap` skips cache files that haven't changed. Repair them with the fixed binary:

### Prepare

0. Back up the archive. `sqlite3 .backup` takes a consistent copy even while a writer is running:

   ```bash
   DB="$(discrawl status | sed -n 's/^db=//p')"
   sqlite3 "$DB" ".backup '$DB.before-components-v2'"
   ```

   To roll back later, stop every `sync`/`tail`, then run `cp "$DB.before-components-v2" "$DB" && rm -f "$DB-wal" "$DB-shm"`.

1. Stop every `sync`, `tail` and scheduled sync that writes to this archive.

### Bot-synced rows

2. List the affected channels, their broken-row counts and oldest broken message ids, and save the channel ids:

   ```bash
   BROKEN="deleted_at is null and json_extract(raw_json, '\$.flags') & 32768 and json_type(raw_json, '\$.components') is null"
   sqlite3 -header "$DB" "select channel_id, count(*) as broken, min(cast(id as integer)) as oldest_id from messages where $BROKEN group by channel_id"
   CHANNELS="$(sqlite3 "$DB" "select group_concat(distinct channel_id) from messages where $BROKEN")"
   ```

3. Rewind each affected channel's `latest_message_id` cursor to just before its oldest broken message:

   ```bash
   sqlite3 "$DB" "
     update sync_state
        set cursor = (select cast(min(cast(id as integer)) - 1 as text) from messages
                       where $BROKEN and sync_state.scope = 'channel:' || channel_id || ':latest_message_id')
      where scope in (select distinct 'channel:' || channel_id || ':latest_message_id' from messages where $BROKEN)"
   ```

4. Re-fetch those channels. The crawl moves forward from the rewound cursor and rewrites every message it receives, including `raw_json`, `normalized_content` and the search indexes. When it finishes, the cursor is back at the channel head:

   ```bash
   discrawl sync --source discord --channels "$CHANNELS"
   ```

5. Verify. The broken-row count should be `0`, and a search for the text of a known card should find it:

   ```bash
   sqlite3 "$DB" "select count(*) from messages where $BROKEN"
   discrawl search "<text from a known card>"
   ```

   Any rows that remain are messages Discord no longer returns, for example because they were deleted. List them with the step 2 query.

### Desktop-imported rows

Desktop imports keep a sanitized `raw_json` without flags or components, so broken Desktop rows can't be counted exactly. The closest check is Desktop rows that have no text and no attachments. It also matches messages that are genuinely empty, such as sticker-only messages.

6. Count the candidates:

   ```bash
   DESKTOP="deleted_at is null and json_extract(raw_json, '\$.source') = 'discord_desktop' and trim(coalesce(normalized_content, '')) = '' and has_attachments = 0"
   sqlite3 "$DB" "select count(*) from messages where $DESKTOP"
   ```

7. Clear the Desktop file index so the next import rescans every cache file instead of skipping unchanged ones, then re-import:

   ```bash
   sqlite3 "$DB" "delete from sync_state where scope like 'wiretap:file_index:%'"
   discrawl wiretap
   ```

8. Verify. The candidate count should drop by the number of recovered messages, and a search for the text of a known card should find it:

   ```bash
   sqlite3 "$DB" "select count(*) from messages where $DESKTOP"
   discrawl search "<text from a known card>"
   ```

This only recovers messages that Discord Desktop still has cached. If a remaining candidate is in a guild channel the bot can read, repeat steps 2-5 with `BROKEN="$DESKTOP and guild_id <> '@me'"`. Keep only those channels in `CHANNELS`, because a targeted sync fails on channels the bot cannot read. The rewind and `--channels` sync then fetch those messages through the bot.

### Publish

9. Publish the repaired archive:

   ```bash
   discrawl publish --push
   ```

## See also

- [Sync sources](../guides/sync-sources.html)
- [`tail`](tail.html)
- [`update`](update.html)
