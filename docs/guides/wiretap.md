# Desktop wiretap

Use [`wiretap`](../commands/wiretap.html) to search messages already cached by
Discord Desktop. A bot cannot read your personal DMs. Wiretap reads local files
without extracting a user token or contacting Discord. Messages that Desktop
never cached or has evicted are unavailable.

## Check what is available

```sh
discrawl wiretap --dry-run
discrawl wiretap
discrawl dms --list
discrawl dms --search "launch checklist"
discrawl coverage --json
```

The preview leaves the database untouched. The import writes classifiable
messages to the same SQLite tables as bot sync. [Coverage](../commands/coverage.html)
reports how many channels and messages the last pass skipped. If a conversation
is missing, check the Desktop profile path and whether the cache contains enough
channel information to identify it. Unresolved messages can be retried when
more metadata appears.

By default, the importer reads local `.ldb`, `.log`, `.json` and `.txt` files
and scans Chromium cache entries with relevant routes. Use `--full-cache` for a
slower pass over other cache entries. See the [command reference](../commands/wiretap.html)
for size limits, profile paths and watch options.

## What stays local

Discrawl groups confirmed direct messages under `@me`.
[Git snapshots](git-snapshots.html) exclude these conversations, events,
attachments, mentions, message vectors and local Wiretap checkpoints.
Importing a shared guild snapshot preserves your local DMs. The SQLite
database itself contains the private messages, so keep its backups private.

For a Desktop-only archive, [preview change-feed compaction](../commands/maintenance.html)
periodically. This retains the message history and receipt records.
