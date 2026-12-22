# Archive maintenance

## Prune repeated message checks

Use `maintenance prune-receipts` to review how many repeated message checks
you can remove. Nothing schedules pruning. Set `DB` to the absolute path of
an existing archive with its change feed installed. Stop writers and take a
consistent SQLite backup before applying.

```sh
discrawl maintenance prune-receipts --db "$DB"
discrawl maintenance prune-receipts --db "$DB" --apply
```

The default opens the archive read-only. JSON `receipts` counts eligible
checks when `dry_run` is true and committed deletions on apply. Each batch
reads up to 2,000 checks. Apply saves its position and one pending check per
message inside the archive in the same transaction as the deletes. After a
timeout or interruption rerun with `--apply` to resume. These progress tables
are removed on completion. A preview always recounts from the start.
Use `--timeout 10m` to extend the five-minute deadline. A nonzero exit means
the count may be partial. Preview memory and apply scratch space scale with distinct message IDs.

Only intermediate `observed` checks for messages with outcome `unchanged`
are eligible. The first and last checks in `check_id` order per message,
all changes, other outcomes and kinds, raw observations, evidence and latest
check state survive. We also retain checks matching the latest check time
even if a clock adjustment changed their order. Feed floor and generation anchors stay intact. Tail
cursors and coverage checkpoints use message IDs. Each delete adds a feed
entry so incremental readers can follow it. The feed can grow during pruning.

### Backups and disk space

Earlier backups keep the original receipts. New full backups contain only
retained checks. Incremental consumers see the deletes, so keep the earlier
backup if you need those check times. Git snapshots omit check history.
Restoring an earlier backup also rolls back newer writes and cursors. Keep
matching checkpoints and reconcile readers against the restored archive.

SQLite reuses free pages. To shrink the file, stop readers and writers,
verify your backup and run SQLite `VACUUM` separately. Allow up to twice
the database size in free disk space for the rebuild. It can rewrite most
pages, making the next incremental backup large. Neither command runs it.

## `maintenance compact-feed`

Use this command for archives that run without [`tail`](tail.html), which
compacts the change feed hourly. It needs an absolute path to an existing
SQLite archive. It bypasses the usual configuration and credential lookup.

### Preview and apply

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
