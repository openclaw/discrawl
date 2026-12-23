# `wiretap`

Imports classifiable Discord Desktop message payloads into the same local SQLite archive.

This is the path for searchable DMs because bot tokens cannot read personal direct messages.

`wiretap` is also available through `discrawl sync --source wiretap` and is included in the default `discrawl sync --source both` path.

## Usage

```bash
discrawl wiretap
discrawl wiretap --path "$HOME/Library/Application Support/discord"
discrawl wiretap --dry-run
discrawl wiretap --full-cache
discrawl wiretap --watch-every 2m
discrawl wiretap --watch-every 10s --stats --json
```

## Flags

- `--path <dir>` - override the desktop data directory (default: platform-specific Discord cache path)
- `--dry-run` - report what would be imported without creating an archive, importing data, or creating runtime directories
- `--full-cache` - exhaustive Chromium HTTP cache import for historical guild-cache archaeology (slower)
- `--watch-every <duration>` - keep importing on a periodic loop
- `--stats` - attach a full archive coverage snapshot; watched samples after the first include deltas
- `--max-file-bytes <n>` - skip unusually large files (default 64 MiB)

## Notes

- cancellation during database initialization or import is reported as cancellation, with the SQLite cause retained for diagnostics

- stores classifiable cache messages in the same `guilds`, `channels`, and `messages` tables used by bot sync
- reads cached thread lists, guild searches and channel details. Thread creation and starter messages can fill in missing parents. Cached data preserves known parents, bot-synced archive and lock state, and extracted text for unchanged attachments.
- stores proven DMs under the synthetic guild id `@me`
- uses recipient or last-message fields to recognize cached DM objects. A name and numeric type alone do not identify a conversation.
- moves messages and search entries into `@me` when Desktop identifies an inferred guild channel as a DM. Conflicts with explicit guild metadata skip the disputed messages. Copies already shared elsewhere are unaffected.
- `@me` rows stay local-only: never exported to `publish` / Git snapshot import / embedding snapshots
- preserves existing local `@me` rows when importing a Git snapshot
- skips messages whose channel cannot be classified from cached metadata, Discord navigation or cache keys, or group DM icons. Links in message bodies do not establish channel ownership. Unclassified rows count toward `skipped_messages`.
- retries unresolved payloads when channel metadata becomes available, including JSON inputs and `--full-cache`; older file checkpoints are rechecked once after upgrade
- in `--full-cache`, only files containing unresolved messages or pending channel metadata remain retryable; unchanged completed files keep their checkpoints
- switching to `--full-cache` publishes deferred events for resolved messages even when other messages in the same file remain unclassified
- unchanged partial files do not append duplicate observation receipts; late message resolution updates coverage, and interrupted checkpoint publication preserves unresolved counts
- preserves newer edited messages and deletion markers, and avoids duplicate events when the same cached payload is imported again
- imports what Discord Desktop has cached locally, not complete live DM history
- scans local `.ldb`, `.log`, `.json`, and `.txt` artifacts for Discord message JSON, plus route-bearing Chromium HTTP cache entries by default
- does not extract, store, or print Discord auth tokens
- persists only compact aggregate import counters for [`coverage`](coverage.html); raw cache paths and payloads are not added to coverage state
- with `--dry-run --stats`, reads coverage from an existing archive without migrating it; reports empty coverage if no archive exists, including in watch mode. Existing archives use normal SQLite read-only access, which may create WAL/SHM sidecar files.

## Recover older multiline imports

Imports made before the whitespace fix may have joined words across newlines or
tabs. Upgrading fixes newly imported text; unchanged cache files are normally
skipped. The active file index is `wiretap:file_index:v4`; when it is absent,
`wiretap` falls back to the newest legacy entry (`wiretap:file_index:v3`, `v2`,
or `v1`) to recheck files once while keeping pending IDs and avoiding
first-import cleanup. The recheck preserves existing messages and their
search indexes. It can record a checkpoint even if the same messages are
still pending. The first writable open indexes channels in `message_events`,
`message_embedding_history` and `attachment_text_history` so DM repairs
can find retained rows whose messages are gone. Allow extra time and disk
space for these indexes on large archives.

To repair an affected local archive, stop its writers, take a consistent backup,
and [clear the Desktop file indexes](sync.html#desktop-imported-rows),
including legacy entries. This requests a fresh import and runs the initial
cleanup of unclassified rows. Run `discrawl wiretap --full-cache`, then
verify the affected search terms. This re-reads available cache files; it cannot
recover content that Discord has already evicted.

## Default desktop paths

- macOS: `~/Library/Application Support/discord`
- Linux: `~/.config/discord`

## See also

- [Wiretap guide](../guides/wiretap.html)
- [`coverage`](coverage.html)
- [`dms`](dms.html)
- [`sync`](sync.html)
