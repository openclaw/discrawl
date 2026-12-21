# `maintenance compact-feed`

Use this command for archives that run without [`tail`](tail.html), which
compacts the change feed hourly. It needs an absolute path to an existing
SQLite archive. It bypasses the usual configuration and credential lookup.

## Preview and apply

Set `DB` to the absolute path of the archive. Preview opens the database
read-only. Take a consistent backup before applying changes.

```sh
discrawl maintenance compact-feed --db "$DB"
discrawl maintenance compact-feed --db "$DB" --apply
```

Both commands print JSON. `dry_run` distinguishes the preview from a write.
`entries` counts eligible entries in the preview and removed entries on apply.
Concurrent writers can change that count between runs. `retention_seconds` is
fixed at 604800 (seven days).

Apply opens the database for writing, including any pending schema migrations.
It commits in batches. If the five-minute deadline expires, check the exit
status and preview again to see what remains. Use `--timeout 10m` to allow
more time.

Compaction keeps evidence, observations and check-history receipts. It frees
pages for reuse within SQLite. See [change-feed retention](../guides/change-feed.html#retention-and-compaction)
for cursor recovery and reclaiming disk space.
