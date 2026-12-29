# Changelog

## Unreleased

## 0.25.3 - 2026-12-29

**Snapshot merges use less memory when checking cached attachments.** Discrawl also checks recipient and last-message fields when identifying cached conversations and keeps terminal labels on one line.

- Reduce memory use when verifying cached attachments during a snapshot merge.

- Text output: show control characters in names and messages as codes and keep labels on one line.
- Use recipient and last-message fields when identifying direct messages in the Desktop cache.
- Document how to run and install Discrawl with Nix on macOS and Linux. Thanks @Azd325 (#506).

## 0.25.2 - 2026-12-22

**Highlights:** Empty `--include-channels` or `--exclude-channels` values could publish channels excluded by your configuration. An empty `--ref` on `update --force` could delete local-only messages. Both operations now stop before opening the archive.

Check scripts that pass these options from variables. In v0.7.1 through v0.25.1, a blank filter cleared the corresponding configured list. If a variable could have been empty, check each affected published snapshot for unexpected channels. From the root of a clean checkout of that snapshot, list guild IDs, channel IDs and names without importing or changing anything.

```sh
gzip -dc tables/channels/*.jsonl.gz | jq -r '[.guild_id, .id, .name] | @tsv'
```

If you find excluded channels, restrict repository access promptly, correct the filters and review affected branches, tags and history with the repository owner. Notify subscribers who may have copies. Republishing alone leaves earlier commits and imported messages in place.

In v0.11.4 through v0.25.1, `update --force --ref ""` selected the current snapshot and removed local-only guild messages absent from it. Direct messages were preserved.

Omit optional channel flags to keep configured filters. If a script requires an override, stop when the variable is blank and pass at least one channel ID. For a historical restore, require a nonblank tag or commit. Omit `--ref` only when you intend to use the current snapshot. To preserve local-only messages, use merge mode without `--force`. Blank arguments now exit with status 2.

- Reject missing and blank CLI values before opening the archive. Blank channel filters could publish excluded conversations, and a blank ref on a forced update could delete local messages. Help takes precedence, and values such as `--author "- first item"` still work.
- Show example search results in the README banner and match the site’s light and dark themes.

## 0.25.1 - 2026-12-22

**Highlights:** Direct message searches now stay within the requested time range and return every match when you ask for all results.

- Honor time filters, `--last`, `--all` and uncapped `--limit 0` in `dms --search`, including multilingual and fallback searches.
- Accept dash-prefixed queries and channel names after `--` in `search` and `channels resolve`. Reject negative search limits.
- Skip Git snapshot refresh for local `-dm` searches, messages and attachments, just as for `--dm`.
- Restore the Guides and Commands links on discrawl.sh and keep wide tables readable on phones.

## 0.25.0 - 2026-12-21

**Highlights:** Preview and prune repeated message checks on demand. A CodeQL security update fixes token redaction in CI debug artifacts.

- Preview and explicitly prune repeat unchanged message checks in resumable batches while retaining changes, first and latest checks, and raw observations. Thanks @Azd325.
  `discrawl maintenance prune-receipts` previews by default. Pruning is manual. Stop writers and take a consistent SQLite backup before using `--apply`. To reclaim disk space, stop readers and writers, verify the backup, and run `VACUUM` separately with up to twice the database size in free space.
- Use CodeQL Action 4.39.7 for the upstream fix to token redaction in debug artifacts.

## 0.24.0 - 2026-12-21

**Highlights:** Recover missing Discord threads from the Desktop cache, correct misclassified DMs, and fix HTTP and JSON security vulnerabilities.

- Recover thread parents and private-thread flags from cached Discord Desktop data during `wiretap` and retain extracted attachment text during the upgrade scan. Thanks @vkehfdl1.
- Ignore message-body links when identifying cached conversations and correct inferred guild assignments when Desktop confirms a DM. Retain existing guild names and icons during import.
- Fix reachable HTTP and JSON vulnerabilities with Go 1.27.5 and x/net 0.64.0; retain the Go 1.27.0 minimum, WebSocket security pin, and SQLite compatibility versions.
- Read Windows Credential Manager entries written as UTF-16, including credentials stored by Windows tools. Thanks @dependabot.
- Reduce memory allocations when exporting snapshots with many cached attachments. Each file still has its own gzip stream and checksum.
- Load recent unresolved failures in index order while keeping open failures first when including resolved entries.
- Refresh compatible terminal, provider SDK, JSON, telemetry, and system dependencies.
- Give routine Go module and GitHub Actions updates a seven-day Dependabot cooldown.

## 0.23.0 - 2026-12-09

**Highlights:** Add token-free change-feed maintenance, expose retained forum tags, and recover more private-thread and group DM history.

- Add token-free change-feed maintenance with read-only preview counts and the existing seven-day cursor window; retain receipt history. Thanks @Azd325.

- Show archived forum and media post tags in channel list/show JSON, resolving current names and retaining unknown IDs. Thanks @saariuslystoned.
- Discover joined private archived threads without Manage Threads, page them by thread ID, and recheck permissions before selecting the archive endpoint. Thanks @saariuslystoned.
- Import cached group DM messages instead of skipping them: a cached group DM icon URL now proves the channel belongs to direct messages.
- Update SQLite to 1.64.0, crawlkit to 0.19.0, the optional Chinese tokenizer to gse 1.3.3, and setup-node to 7.2.0.

## 0.22.0 - 2026-12-05

**Highlights:** Add resumable PostgreSQL acquisition and scoped retained snapshots, fix repeated Desktop cache receipts, and address vulnerable WebSocket masking randomness.

- Add `acquire` for bounded Discord message-creation windows with PostgreSQL API
  checkpoints, restart recovery and retained message enrichment. It opens no
  local archive or outbox; old-message edits still require a refresh owner.

- Add `delivery prepare-retained` for immutable, file-hash-bound snapshots of
  explicitly selected guilds from older archives without a native journal.
  Preserve full current rows without exporting unrelated DMs or inventing freshness.

- Stop unchanged Discord Desktop cache scans from appending duplicate receipts; preserve pending-message retries and recover accurate coverage after interrupted imports. Thanks @TheAngryPit.

- Fix vulnerable WebSocket masking randomness (GO-2026-6278), update SQLite and the Japanese IPA dictionary, and refresh CodeQL and TruffleHog action pins.

- Read PostgreSQL API message rows in cloud listing and search instead of
  incorrectly displaying an empty archive for columnar responses.

- Reject local-only commands in cloud mode before opening SQLite or updating
  Git shares. Cloud `doctor` now checks the remote archive.

- Add inactive five-minute PostgreSQL acquisition service templates with separate
  publisher/bot credentials, API-owned progress and no SQLite fallback.

- Add an inactive selected-history service and two-hour timer using the report
  owner's fixed channel manifest, UTC-yesterday window and native completion
  receipts without changing GitHub Actions acquisition or delivery.

- Update crawlkit to v0.18.0 and refresh compatible Go dependencies and analyzers while retaining the Go 1.27.0 minimum and Go 1.27.4 toolchain.

## 0.21.0 - 2026-11-15

**Highlights:** Preserve more Discord content and exact search filters, add resumable native delivery, and fix Go standard-library security issues.

- Preserve complete guild and archived-thread pagination, sync media-channel posts, and index forwarded snapshot text. Thanks @saariuslystoned.

- Keep channel-ID filters exact and author filters limited to authors across search modes, including users without display names. Thanks @saariuslystoned.

- Preserve bot-synced thread metadata during Desktop imports, retain role mentions, and index poll and embed fields from the cache. Thanks @saariuslystoned.

- Include retained direct forum threads in `sync --include-stored-threads` when live catalog discovery cannot list them, preserving individual history permission checks and bounded coverage receipts.

- Add `delivery cycle` and inactive Linux timer templates for five-minute
  delivery. Resume pending bytes before capturing new changes, stop visibly on
  failure, and reuse the qualified outbox without starting upstream acquisition.

- Add `delivery prepare-seed` to create a private whole-guild report snapshot,
  sorted ownership stream and matching native baseline in one read transaction.
  Existing collectors continue running; no remote binding or schedule is enabled.

- Add explicit `delivery init`, `capture`, and `drain` commands for qualified
  native report changes. Resume persisted batches after failure without loading
  collector configuration, migrating the source, or enabling a schedule.

- Add inactive Linux service and five-minute timer templates for bounded
  latest-only Discord acquisition, reusing native supervision and source locks
  without requesting a full-history rebuild or changing delivery schedules.

- Reconcile channel checkpoint scope changes using complete native evidence
  and bounded outbox ownership ranges. Withdraw absent or excluded checkpoints
  without rescanning messages; retain the hold for unresolved guild dependencies.

- Capture complete, bounded checkpoint dependencies for changed channels in
  the native read snapshot, including checkpoints retained after channel deletion.
  This prepares reconciliation without scanning messages or enabling delivery.

- Add bounded delivery of the pending native change capture through the shared
  HTTP client. Failed sends or receipt writes stop without advancing the source
  baseline; the next invocation replays persisted bytes. No delivery job is enabled.

- Add a private SQLite delivery outbox that verifies the qualified seed's owned
  keys, persists exact bounded change batches, and applies ownership/cursor
  updates only with the final receipt. Interrupted delivery reuses stored bytes;
  no sender or schedule is enabled.

- Add private service projection for native report changes, with whole-guild
  scope, baseline-bound ownership and same-snapshot checkpoint evidence. Scope
  exits retract previously delivered rows; catalog changes that affect dependent
  rows require reconciliation before advancing. Reuse Crawlkit's shared change
  protocol without enabling a delivery job.

- Add bounded, read-only native report capture from the existing change feed,
  preserving typed values and removals at one snapshot head. This local API
  validates source identity and cursor continuity; delivery and source-scope
  admission remain separate.

- Add change-feed contract 3 for `sync_state`, so coverage proofs and checkpoint
  edits/deletions can reach backend readers incrementally. Existing contract
  table lists and generations remain unchanged; older checkpoint history still
  requires a consistent baseline.

- Use Go 1.27.4 for the standard-library fix for GO-2026-6859; retain the Go 1.27.0 minimum.

- Refresh provider SDKs, search helpers, and Go analysis dependencies; update SQLite/libc together and align optional helper builds with Go 1.27.4 while retaining their Go minimums and the crypto security pin.

- Match CI's buildable-package security scan in `make lint`, excluding standalone fixtures and nested modules.

## 0.20.0 - 2026-11-06

**Highlights:** Capture change-aware archive history and preserve literal SQLite paths.

- Update CrawlKit to v0.17.4 to preserve literal SQLite paths when opening archives, taking snapshots, and checking freshness; reject ambiguous Windows paths.

- Keep snapshot CI build caches separate from faster checks and refresh them when the release configuration or workflow changes.

- Refresh Kong, SQLite, analyzer dependencies, Node and GoReleaser; retain the Go 1.27.0 minimum and Go 1.27.3 toolchain.

- Share Linux CI setup and Go caches across Japanese, Chinese, and Korean helper tests while retaining native macOS Kiwi validation.

- Give the race-and-coverage CI job its own Go cache so faster dependency and lint jobs cannot reserve its immutable cache entry before race builds finish.

- Run CodeQL daily on main instead of on every main push, preserving pull-request and manual analysis and preventing their cancellation by scheduled runs.

- Add an operator helper for cloning only the current committed snapshot, keeping local publication stages from accumulating archive history.

- Add `update --no-fetch` for externally refreshed snapshot caches and refuse Git mutations on owner-marked checkouts, preventing ordinary or automatic updates from rebuilding their Git history.

- Add a read-only hosted history diagnostic for an exact published private checkpoint, with authenticated restore, bounded anonymous channel and failure-ledger evidence, and no collection or publication changes.

- Keep scheduled report-history acquisition independent of unrelated guild-wide message failures, while retaining daily guild discovery and required member refresh with visible failure and unchanged checkpoint verification.


- Skip unchanged guild, channel, member, message and attachment content writes. Preserve every check in append-only history and use a latest-check overlay for freshness guards.
- Compare canonical Gateway/REST content while retaining exact incoming records and legacy raw bytes in content-addressed evidence. Preserve unknown fields, original array shapes, timestamp precision, signed URLs and whitespace.
- Record numeric guild/channel counters, including zero, in value-change histories. Keep relationship identifiers as content.
- Keep mention IDs stable and attachment rows in place, retaining removed legacy mention IDs in immutable history.
- Serve change feed contract 2 beside unchanged contract 1, adding content, metrics, checks and exact native-input evidence; snapshot replacement suspends only replaced-table triggers.

## 0.19.0 - 2026-10-28

**Highlights:** Let readers copy only changed relationship and history rows, and restore opt-in cloud publication.

- Add a durable source change feed for `message_attachments`, `mention_events`, `message_embedding_history` and `attachment_text_history`: same-transaction trigger entries with a gap-safe sequence, per-table generations for history the log cannot express, 7-day prefix compaction during `tail`, and `change_feed` in `status --json`. Readers can copy only changed rows; existing tables and readers are unchanged.
- Refresh the OpenAI and Google SDKs, gRPC, network helpers, and security analysis tooling while preserving the Go minimum and SQLite compatibility pins.
- Restore opt-in D1/R2 publication after verified native checkpoint and Git publication, preserving serialized acquisition, inventory adoption guards, resumable uploads and visible cloud failures.

## 0.18.0 - 2026-10-26

**Highlights:** Inspect local archive health without a config, preserve multilingual Desktop text, and resume interrupted checkpoint publication.

- Let `doctor` report local archive and Desktop cache health without a config, inspecting existing databases read-only and explaining schema recovery. Thanks @goutamadwant and @vkehfdl1.
- Preserve whitespace word boundaries in Discord Desktop cache imports so multiline text remains searchable, including Hangul and CJK. Existing archives need a backup-first cache re-import as documented in `wiretap`. Thanks @vkehfdl1.
- Update CrawlKit to v0.17.3 so SQLite lock waits honor context deadlines, with SQLite 3.54.1.
- Reconcile retained checkpoint publication before scheduled acquisition, preserving original capture provenance and GitHub-assigned scheduled actors while resuming interrupted promotion or archive delivery without duplicate writes.
- Retain bounded, public-safe native failure diagnostics in checkpoint workflow logs, identifying the acquisition phase and typed error codes without exposing private output or changing checkpoint authority.
- Update the paired CodeQL actions to 4.39.1 and the analysis bundle to 2.27.3. Thanks @dependabot.

## 0.17.0 - 2026-10-23

**Highlights:** Keep live Discord archives complete, protect public snapshots from excluded channels, and accept protected credential files for unattended services.

- Reconcile bounded exact-message and metadata failures during ordinary repair, expose failures and resumable text-repair progress in status, and preserve vectors when text is unchanged.
- Capture supported bulk message deletions, channel/thread tombstones, role changes and thread-list metadata; include voice/stage text in scoped REST repair.
- Open every archive and metrics writer connection with FULL synchronization and macOS full-fsync checkpoints, including pool replacements, while keeping read-only connections unchanged.
- Retain channel scope metadata independently of content, fail closed on unknown ancestry, and protect public snapshots from excluded ancestors; resolve allowed new channels without a restart.
- Honor channel and ancestor tombstones before page, exact-message and attachment requests even without configured exclusions, resolve every scope rejection as a policy outcome, and count only actionable attachment failures in status. Desktop cache imports no longer clear channel tombstones, and text repair keeps author and channel names in multilingual lexical indexes.
- Preserve attributed embed fields and whitespace boundaries in derived text; add durable attachment extraction status and retain successful text through transient failures.
- Settle channel message failures answered Unknown Channel only after an exact channel lookup corroborates them, as a provider outcome that keeps history and the retry marker; ordinary repair also settles earlier failures superseded by a recorded deletion or exclusion. Public-only snapshots withhold channels with an unavailable marker until a successful crawl re-admits them, and routine syncs no longer panic when only marked channels remain.
- Apply Gateway `GUILD_CREATE` and `THREAD_LIST_SYNC` channel catalogs in one transaction, so large guilds no longer exceed the tail handler deadline at startup under FULL synchronization or leave a partially applied catalog.
- Reconcile full guild members inside the running tail owner with separately bounded pagination waits, without treating cached authors as complete enumeration.
- Keep native Components V2 text as attributed parts and fence recovery pages so a strictly newer edit or deletion is never replaced by a delayed page.
- Accept protected owner-only credential files for the bot token and embedding key in unattended services, with no symlinks, writable ancestors or granting ACLs, and no Keychain fallback once selected.
- Add opt-in measurement of native OpenAI embedding attempts and usage.
- Fix `sync --full --since` repeatedly resuming incomplete stored history and never syncing the guild's other channels; windowed full syncs now scan the normal channel catalog. Thanks @rszrszrsz.
- Refresh Crawlkit, provider SDKs, telemetry, and the paired SQLite/libc runtime while retaining the Go minimum; let Crabbox hydrate the Go toolchain without an unsupported explicit cache option.

## 0.16.0 - 2026-10-20

- Give private checkpoint upload, full authenticated SQLite verification, and promotion independent step budgets, preserving every custody check and the promotion reserve when verification is slow.

- Security: Build source, CI, releases, Docker, and optional language helpers with Go 1.27.3 to fix the reachable certificate-validation advisory GO-2026-6809, retaining existing Go language minimums.

- Refresh the Anthropic SDK, Google API and RPC clients, and Go telemetry dependencies while retaining the Go minimum and SQLite/libc compatibility pins.

- Refresh the OpenAI SDK, YAML parser, and Go telemetry dependencies while preserving the Go minimum and SQLite/libc compatibility pins.

- Add a manual, selected-stream historical backfill mode with an explicit UTC-midnight bound less than 31 days old, retaining the ordinary 48-hour window and shared acquisition deadline.

- Move native and Kiwi macOS CI to Xcode 27, preserve the macOS 13 deployment target, and verify Intel release binaries explicitly through Rosetta.

- Include bounded numeric rate-limit response headers in checkpoint API errors without exposing private output or retrying failed requests.

- Use faster gzip compression for private checkpoints, trading larger transfers for less packing CPU while preserving full authenticated database validation.

- Avoid redundant checkpoint packing reads by hashing the existing byte streams, and separate transfer and restore verification timings while retaining full authenticated disk and SQLite checks.

- Schedule private acquisition every two hours outside the daily member-refresh slot, preserving one serialized publisher and the existing phase budgets.
- Pin the reviewed private acquisition policy and keep member refresh within the existing shared acquisition deadline.
- Let targeted Discord syncs opt into stored direct threads of selected text and announcement roots, so recurring bounded acquisition covers newly discovered threads without changing ordinary channel selection.
- Bound checkpoint saves by one shared deadline, report safe phase timings, and remove a redundant integrity scan while preserving authenticated full-state verification.
- Recover an unpublished publisher checkpoint from retained verified state, preserving native provenance and publishing its private archive once through a guarded parent-bound update without collecting again.

- Finalize an interrupted initial checkpoint from its existing private assets after two complete verified restores, preserving original provenance and holding uncertain publication outcomes for inspection.

- Add manual, privately scoped report-history acquisition after the normal guild refresh, sharing one time budget and preserving failed progress in private checkpoints; hold recurring and cloud publication until separately qualified.
- Identify private checkpoint API failures without exposing private output, and inspect a retained failed migration through a bounded read-only diagnostic.

- Preserve complete native Discord crawl state in verified private checkpoints, with atomic restore, bounded retention, and an explicit migration from the retired workflow cache transport.

- Export current history-permission denials alongside retained window receipts, fail the sync if that status cannot be saved, and clear the unavailable marker after a successful full or targeted retry.

- Include voice and stage text chats in message sync, history backfills, and coverage reports; preserve stage channel types when resuming and require CONNECT when verifying their history access.
- Record permission-verified coverage for explicit bounded full-history scans, including empty windows, without completing older history or extending coverage from routine refreshes.

## 0.15.8 - 2026-10-16

**Highlights:** Recover cloud logins automatically after confirmed GitHub rate limits.

- Retry confirmed GitHub cloud-login rate limits after their cooldown, with bounded waits and distinct credential diagnostics.
- Update Crawlkit to v0.17.0 and refresh provider, network, telemetry, and Go analysis dependencies while retaining Go 1.27.0 and the matching SQLite/libc runtime; expose an explicit release-pipeline dry run for build verification without publishing.

## 0.15.7 - 2026-10-11

**Highlights:** Fix nine reachable Go standard-library vulnerabilities and the gRPC xDS denial-of-service advisory.

- Build with Go 1.27.2 to fix nine reachable standard-library vulnerabilities, including in Docker and optional language helpers, while retaining the existing minimum Go versions; refresh Go system, text, cryptography, terminal ANSI, and character-width dependencies, and run analyzers with the compatible module-pinned export reader.
- Update transitive gRPC to v1.83.2 to fix the xDS server denial-of-service advisory (GHSA-2v4p-qf9q-27wj).
- Refresh setup-node to v7.1.0 and TruffleHog to v3.99.0 across CI and existing publication workflows. Thanks @dependabot.
- Update CodeQL initialization and analysis together to v4.38.2 and group future updates to avoid incompatible action versions; refresh TruffleHog to v3.97.9. Thanks @dependabot.
- Use one shared autoreview installation from `openclaw/agent-skills`; repository entrypoints now receive upstream fixes without copied helpers or test suites.

## 0.15.6 - 2026-09-30

**Highlights:** Search Discord Components V2 cards and run exact semantic searches up to 3.7× faster.

- Keep Discord Components V2 messages, such as app-posted GitHub cards, searchable: bot sync keeps their component tree in `raw_json` and indexes its text, link buttons and media descriptions for search and snapshots, and Desktop imports index the same text. Messages archived before this fix keep empty text until they are re-read; the `sync` command docs describe backup-first recovery for bot-synced and Desktop-imported rows.
- Speed up exact semantic search 3.7× (10,000 × 1,536-dimensional embeddings: 506 ms → 137 ms, allocations 15.5M → 140k) by updating Crawlkit to v0.16.6 and skipping a redundant norm pass per candidate.
- Select the actual latest metrics observation at nanosecond precision, including imported timestamps with different offsets, without rewriting retained history.
- Stop cloud adoption when inventory pagination repeats a cursor, and release unread HTTP error responses before reporting publication failures.
- Distinguish cloud login and publisher authorization failures with bounded diagnostics that preserve private response details.
- Refresh SQLite to v1.60.1 with its required libc v1.77.1, go-strftime to v1.1.0, and golangci-lint to v2.14.0, retaining the Go 1.27.0 minimum.
- Update the TruffleHog secret-scanning action to v3.97.8. Thanks @dependabot.

## 0.15.5 - 2026-09-20

- Add explicit public Discord invite-count collection, scoped history import, and read-only status in a separate metrics database, preserving partial observations and existing archives. Thanks @hannesrudolph.
- Keep empty DM date-window hints consistent with the suggested follow-up command, excluding uncatalogued conversations only when removing the final date filter. Thanks @rnavarro.
- Refresh SQLite to v1.59.0 with its matching libc v1.75.7, go-humanize to v1.1.0, and terminfo to v1.2.0; retain the Go 1.27.0 minimum and current published Crawlkit v0.16.4.
- Update the optional Korean helper's native Kiwi library and model to 0.24.0, preserving the separate helper process and documented lexical-index rebuild procedure.
- Refresh CodeQL, GoReleaser, and pinned Go container images; align the Docker source smoke with Go 1.27.1.

## 0.15.4 - 2026-09-20

- Update Crawlkit to v0.16.4 so normal snapshot updates accept equivalent attachment schemas with reordered columns, preserving locally retained history without requiring forced replacement.

## 0.15.3 - 2026-09-19

- Hydrate Desktop-imported channels and their ancestors during targeted bot syncs so publication can use authoritative types, parents, and permissions without resetting stored history or weakening privacy filters.

## 0.15.2 - 2026-09-19

- Exclude private-thread crawl cursors from public-only snapshots while preserving public-thread cursors, full backups, and local sync state.
- Fix large message listings and TUI reply/mention hydration failing with SQLite's parameter limit, preserving all requested rows and display names.
- Add opt-in D1/R2 publication to the existing backup workflow, using one filtered export with resumable uploads and guarded archive adoption. Thanks @obviyus.
- Recover missing source members and messages through manual Discord reconciliation before adopting an existing hosted archive, preserving permission checks and existing source records. Thanks @obviyus.
- Update Crawlkit to v0.16.3, retaining the existing Go minimum and SQLite runtime pairing.

## 0.15.1 - 2026-09-13

- Explain empty `search`, `messages`, and `dms` results with stderr diagnostics for restrictive filters and missing local data, while preserving stdout, JSON output, and exit codes. Thanks @rnavarro.
- Avoid repeated requests to unavailable Discord channels for seven days during routine sync, while full and targeted syncs retry immediately, unavailable-only backlogs keep discovering channels, and doctor reports marker health using the same timestamp policy. Thanks @rnavarro.
- Preserve cancellation for interrupted SQLite work and closed transactions, while retaining the underlying diagnostic.
- Keep the generated documentation identity stable when building from a renamed checkout.
- Update CrawlKit to v0.16.2 and the optional Chinese tokenizer to gse v1.1.0 with cedar v0.50.0, retaining the Go minimum and SQLite runtime pairing.

## 0.15.0 - 2026-09-11

**Highlights:** Keep embeddings current during continuous capture, recover restart gaps on demand, and inspect live archive freshness.

- Add opt-in `tail --embed-live` to keep embeddings current during Discord capture, with coordinated queue ownership, provider batch and timeout settings, and background-worker health in status output. Thanks @hannesrudolph.
- Add opt-in `tail --repair-on-start` to recover restart gaps immediately after Gateway connection, using the existing serialized repair and writer ownership. Thanks @hannesrudolph.
- Exclude nested channels and threads beneath excluded categories during catalog discovery and live capture. Thanks @hannesrudolph.
- Include the last captured Gateway event time as optional `last_tail_event_at` in local `status --json`, separately from the last completed sync. Thanks @hannesrudolph.
- Speed per-channel changed-message queries with an additive update-cursor index; document synchronous first-writable-open costs and backup-first evaluation before broader rollout. Thanks @hannesrudolph and @vincentkoc.
- Allow explicit OS keyring credentials for embeddings, with safe initialization retries during capture and unchanged environment-based defaults. Thanks @hannesrudolph.
- Generate deterministic, aggregate-only Discord field notes alongside daily published activity reports, with paired Markdown/JSON artifacts, separate markers preserving legacy narrative notes, explicit timestamp and coverage limits, and filtered-publication cleanup. Thanks @vincentkoc.
- Use CrawlKit v0.16.1 to bound live-embedding shutdown when cancellation interrupts retry or completion persistence and cleanup storage is unavailable. Thanks @hannesrudolph.
- Refresh terminal-width, Go system, text and cryptography dependencies, Go analysis tools, and CodeQL while retaining the existing Go minimum and SQLite runtime pairing.

## 0.14.1 - 2026-09-09

- Accept the application's legacy migrated attachment column order in the backup-first repair helper while retaining exact schema and repair safeguards.
- Add a manually gated, backup-first maintenance workflow for narrowly scoped attachment text repair, with strict snapshot validation before installing a new Actions database cache.
- Keep extracted attachment text within its byte limit without splitting valid UTF-8 characters, and identify invalid admitted attachment columns in contents-free export errors without changing stored data or weakening snapshot validation.
- Limit disposable Discord backup clones to current main and required descendants, without fetching tagged history.
- Provide checked-out source and workflow run identity to Discord archive publications.
- Update CrawlKit to v0.15.0 while retaining the existing Go minimum and preferred toolchain.
- Preserve stable published shard paths for released subscribers, roll back handled pre-manifest installation failures, and report post-manifest cleanup failures without committing or pushing a partial result.
- Add optional manifest-bound `producer.json` receipts for explicitly identified publishers, preserving unrelated files and checking the binding before publication push retries. Receipts are unsigned publisher assertions, not authenticated provenance.
- Keep publication Git arguments bounded with literal NUL-delimited paths and one path-only commit, preserving unrelated staged work.
- Report incomplete selected channel or category permissions in publication preflight, including inherited thread permissions, without changing public-only export selection.
- Accept exact manifest-owned table generation paths alongside legacy snapshot shards without broadening publication cleanup or Git staging.
- Remove previously published embedding and media files when omitted, and commit only exact archive outputs and explicitly generated reports while preserving unrelated staged work.

- Exclude deleted messages from cloud row publication and SQLite bundles, using the existing replacement protocol and matching live-row counts.
- Preserve cached channel permissions during targeted sync and exclude unobserved permissions from public-only snapshots.
- Exclude nested unselected guild metadata from filtered snapshots while retaining local raw observations.
- Keep local Wiretap DMs out of embedding enqueue, rebuild and provider requests, including jobs queued by older versions.
- Keep inferred Git fingerprints separate from snapshot integrity metadata when importing legacy snapshots, including historical restores, while preserving incremental merge checkpoints.
- Exclude local-only direct messages from published README activity reports and add `report --published` for standalone shared reports, while preserving full local reports and filtered-publication safeguards.
- Remove prior manifest-declared embedding files when export is disabled or its model changes, preserving undeclared embedding/media siblings, unrelated staged work, and local vectors.
- Validate imported embedding rows against their manifest identity and vector dimensions; reject malformed or non-finite vectors transactionally and skip missing, deleted, and local-only message targets while preserving existing DM vectors.

## 0.14.0 - 2026-09-07

**Highlights:** Search Korean, Japanese, Chinese, and Arabic word forms with optional local language analyzers.

- Add opt-in multilingual lexical indexes with independent relevance ranking, safe analyzer-change rebuilds, and `discrawl lexical rebuild`; keep the default binary free of helper dictionaries and preserve existing search behavior when languages are disabled. Thanks @vkehfdl1.
- Reject unsafe snapshot shard paths with CrawlKit v0.14.9 while preserving the SQLite-required libc runtime.

## 0.13.4 - 2026-09-05

**Highlights:** Recover missing channel history and cached messages, and keep routine sync discovering new channels and archived threads.

- Verify supposedly complete channels with no stored messages, recover their full history, and preserve retryability across bounded cancellation cleanup or process interruption. Thanks @rnavarro.
- Recover unresolved Desktop cache entries across upgrades and input modes without overwriting newer edits, duplicating events, or rescanning completed full-cache files. Thanks @Nicolas0315.
- Discover newly archived threads during incremental sync with per-endpoint cursors and resume incomplete thread histories without rescanning the full archive. Thanks @obviyus.
- Bootstrap newly discovered channels with one newest message page during routine latest-only sync, preserving a backfill cursor for later full-history recovery. Thanks @obviyus.
- Keep Wiretap dry runs from creating archives or runtime directories; optional coverage reads an existing archive without migrations.
- Stop guild and archived-thread pagination with a cursor error when Discord repeats a page instead of hanging sync. Thanks @SebTardif.
- Reject repeated or missing message-page cursors without losing the last usable backfill checkpoint. Thanks @SebTardif.
- Bound release-check HTTP requests to 30 seconds with Crawlkit v0.14.8 so an unresponsive server cannot hang update checks indefinitely.
- Require Go 1.27.0 and prefer Go 1.27.1 for builds; refresh SQLite to v1.58.0, crypto and terminal dependencies, and container, analyzer, security-scan, and docs-build tooling.

## v0.13.3 - 2026-08-17

### Fixes

- Add persistent exact snapshot updates for dedicated Git-only readers so rows omitted by a newer filtered snapshot are removed without changing the merge-by-default behavior of richer local archives.
- Skip Discord members with a missing user object during pagination and record conversion so public sync no longer panics on a nil `User`. Thanks @SebTardif.
## v0.13.2 - 2026-08-14

### Maintenance

- Require Go 1.26.6 and refresh the pinned Go container images for the latest standard-library security fixes.
## 0.13.1 - 2026-08-09

**Highlight:** `tail --verbose` now tells you *why* a message was not archived.

### Fixes

- Trace live Discord message receipt, handling, scope filtering, and archive completion in verbose tail logs. Each event reports `gateway_received`, `handler_started`, `ignored` with a reason, or `archived`, so an out-of-scope message is no longer indistinguishable from one the Gateway never delivered. `archived` is emitted only after the canonical write, event append and cursor update all succeed. Traces carry event type, stage and IDs only — never message content or author metadata.

### Maintenance

- Update Crawlkit to v0.14.6, Kong to v1.16.1, the modernc SQLite stack to v1.56.0, and refresh Go analysis tooling.

## 0.13.0 - 2026-08-03

### Changes

- Surface stored message-to-channel catalog integrity in diagnostics, annotate output whose channel metadata is missing, and warn when zero-row SQL results may hide orphaned messages. Thanks @htydev.

### Maintenance

- Update Crawlkit to v0.14.5 and go-colorful to v1.4.1.

### Documentation

- Rewrite the README as a concise front door to installation, archive sources, search, and the existing documentation site.

## 0.12.0 - 2026-08-02

### Changes

- Queue live tail, failure replay, and repair messages for embedding behind explicit `tail --with-embeddings` opt-in, and support OpenAI projection dimensions (#159, based on #154 — thanks @hannesrudolph).

### Maintenance

- Update Crawlkit to v0.14.4, Alpine to 3.24, and refresh the SQLite, libc, terminal width, and terminal detection dependency stack.
- Update CodeQL Action to v4.37.4 and actions/stale to v11 while preserving the existing security-scan and stale-item policies.
- Let the unified release workflow own version tags and organization-managed signing, notarization, publication, and Homebrew delivery.

## 0.11.10 - 2026-07-27

### Maintenance

- Move official releases to the shared signed, notarized, independently verified GitHub Actions pipeline while preserving archive names, contents, checksums, and Homebrew delivery.

## 0.11.9 - 2026-07-26

### Changes

- Scope Discord history and live tail collection with category allowlists and channel id/kind exclusions, capture new and updated threads immediately, and support wall-clock repair offsets. Thanks @hannesrudolph.
- Resolve requested channels directly before archived-thread catalog discovery so targeted sync handles multi-guild ownership with one lookup per channel and rejects DMs. Thanks @robinbraemer.

## 0.11.8 - 2026-07-20

### Highlights

- Preserve member and guild history across syncs and Git-share merges with source-attributed tombstones, explicit restore semantics, and revision-aware reconciliation.
- Keep large archives responsive and attachment retrieval secure with bounded coverage aggregation and strict Discord CDN redirect validation.

### Fixes

- Prevent global coverage reports from timing out on large archives by aggregating messages in one sequential scan and allowing a longer bounded deadline.
- Preserve guild and member history with source-attributed tombstones, explicit restore semantics, omission-safe member refreshes, and revision-aware Git-share merges.
- Keep attachment fetches compatible with three allowed Discord CDN redirects and injected HTTP transports while preserving final-response host validation.
- Reject malformed tombstone timestamps before routine incremental snapshot imports mutate the archive.

### Maintenance

- Update `golang.org/x/crypto` to v0.54.0 and `modernc.org/libc` to v1.74.3, while confirming Crawlkit v0.14.3 remains current.

## 0.11.7 - 2026-07-17

### Highlights

- Ship official macOS binaries notarized by Apple, with hardened runtime, trusted timestamps, stable Foundation identity requirements, and online ticket verification.
- Keep incomplete macOS artifacts out of releases by preserving GoReleaser outputs until signing, notarization, and every post-notarization check succeeds.

### Maintenance

- Require the private runtime notary profile for official releases and verify notarization tickets again from published macOS archives.
- Update Crawlkit to v0.14.3 and its compatible SQLite and terminal-detection stack.

## 0.11.6 - 2026-07-17

### Highlights

- Keep live Discord tails recoverable across handler timeouts and process restarts with a private durable spool and exact create, update, and delete replay. Thanks @hannesrudolph.
- Make CLI discovery and setup smoother with descriptive root and nested help, side-effect-free `-h`, and actionable missing-configuration guidance. Thanks @0xdevalias.
- Harden archive boundaries by blocking attachment redirects off Discord CDN hosts and rejecting malformed tombstone timestamps before import mutations. Thanks @GrantTheAssistant.
- Report accurate versions for source-installed binaries.

### Changes

- Add bounded tail failure replay through `discrawl tail --replay-failures-only` and `--replay-limit`, with privacy-safe diagnostics. Thanks @hannesrudolph.
- Improve root, command, and nested command help with descriptions and side-effect-free `-h` handling. Thanks @0xdevalias.

### Fixes

- Keep Discord Gateway tails fail-closed while durably spooling and replaying timed-out message creates, updates, and deletes. Thanks @hannesrudolph.
- Reject attachment redirects whose final URL leaves Discord's allowlisted CDN hosts. Thanks @GrantTheAssistant.
- Reject malformed message tombstone timestamps before either SQLite snapshot import path mutates the archive. Thanks @GrantTheAssistant.
- Show setup guidance instead of a raw missing-file error when configuration-dependent commands cannot find `config.toml`. Thanks @0xdevalias.
- Report module build metadata for source-installed binaries instead of a stale hard-coded release version.

### Maintenance

- Update Crawlkit to v0.14.2 and Kong to v1.16.0, alongside current `x/sys`, `x/text`, and TruffleHog releases.
- Harden GoReleaser macOS archive verification before signed publication.
- Sync canonical AutoReview tooling and strengthen repository secret scanning. Thanks @vincentkoc.

## 0.11.5 - 2026-07-09

### Maintenance

- Add Developer ID signing and release verification for official macOS binaries under OpenClaw Foundation Team ID `FWJYW4S8P8`, while keeping local and cross-platform snapshot builds credential-free.
- Update CrawlKit to v0.13.4 and Go to 1.26.5, including the standard-library `crypto/tls` security fixes.

## 0.11.4 - 2026-07-02

### Changes

- Add read-only `publish --check` scope preflight with fail-closed metadata readiness, source hints, predicted channel/message counts, and concrete repair guidance.
- Add shared channel resolution for `channels`, `search`, `messages`, and message sync with stable id precedence and actionable ambiguity candidates.
- Add read-only `diagnostics` output for SQLite integrity, WAL size, archive freshness, and authoritative Discrawl writer-lock ownership.
- Add read-only archive coverage reporting with per-guild/channel bounds, named-versus-synthetic channel counts, persisted wiretap skip counters, and watch-mode deltas via `wiretap --stats`.
- Preserve fetched attachment media metadata when duplicate attachment snapshots refresh the singleton attachment row. Thanks @agent-eli.
- Add a local-only failure ledger with row-level write context, retry/resolution tracking, JSON queries, and known-failure coverage counts.
- Add a local-first maintainer archive workflow guide covering health, coverage, wiretap, stable queries, and privacy-safe publish preflight. Thanks @joshka.

### Fixes

- Prevent routine Git snapshot updates from clearing locally crawled cache rows: changed shards now merge monotonically, while removed shards, schema changes, historical restores, and exact reconciliation require explicit `--force`; upgrade Crawlkit to v0.13.2.

### Maintenance

- Refresh stable Go modules and CI/release tooling, including SQLite, `go-toml`, Go analyzers, GitHub Actions, GoReleaser, and TruffleHog.

## 0.11.3 - 2026-06-23

### Fixes

- Drain large Cloudflare D1 table resets and split memory-bound ingest batches so `discrawl cloud publish` can refresh large Discord archives.

## 0.11.2 - 2026-06-23

### Fixes

- Keep repeated Discord attachment snapshots from aborting scheduled archive syncs when the same attachment id appears again.

## 0.11.1 - 2026-06-19

### Changes

- Add immutable Git snapshot tags and non-mutating historical restores with `publish --tag` and `update --ref`.
- Restore the missing v0.10.0 release history for the first Cloudflare remote archive release. Thanks @joshka.
- Expose the release changelog directly in the documentation site navigation. Thanks @joshka.

### Fixes

- Preserve private share-repository permissions and unpublished local branches while moving Git history, ref, and FTS query mechanics onto CrawlKit; refresh Go dependencies.
- Refresh Discord member roles daily for published archives, and make `sync --with-members` bypass cached freshness when a refresh is required. Thanks @hannesrudolph.
- Keep incremental share imports compatible with crawlkit's safe changed-tail replacement plan instead of falling back to a full archive rebuild.
- Accept absolute Windows SQLite paths through the shared crawlkit store opener.

## 0.11.0 - 2026-06-11

### Changes

- Add optional `turbovec` semantic-search scoring via `[search.embeddings].vector_backend`, while keeping exact cosine as the default backend. Thanks @vincentkoc.
- Added the Homebrew install command to the `discrawl.sh` landing hero and agent docs index, with a one-row desktop layout and copy button.
- Update `crawlkit` through v0.12.0.
- Mirror the non-DM local SQLite archive into the Worker-backed R2 object store
  during `discrawl cloud publish`, alongside the D1 row ingest used for live
  queries.
- Compress the sanitized SQLite mirror as a gzip chunk bundle with an explicit
  privacy/count manifest before uploading to R2.

### Fixes

- Kept resumed `sync --full` backfills from moving channel latest-message checkpoints backward, avoiding duplicate head recrawls on large interrupted channels. Thanks @hannesrudolph.
- Made `messages --sync` fail fast with an omit-`--sync` hint when a live `tail` process owns the sync lock, while plain `messages` reads continue without waiting. Thanks @jeanmonet.

## 0.10.0 - 2026-05-27

### Changes

- Add read-only Cloudflare remote archive mode with `[remote]` config, `subscribe-cloud`, GitHub-backed `remote login`, `remote status`, `remote archives`, and cloud-mode `status --json` without creating a local SQLite database.
- Route cloud-mode `search` and filtered `messages` reads to Worker named queries so subscribers can inspect live D1 data without local SQLite.
- Add `discrawl cloud publish` to export non-DM local SQLite rows to the Cloudflare remote archive without changing Git snapshot publishing.

## 0.9.1 - 2026-05-18

### Changes

- Add cached release checks with `discrawl check-update` and passive terminal notices when a newer Discrawl release is available.

### Fixes

## 0.9.0 - 2026-05-17

### Changes

- Media-enabled `discrawl publish` now migrates shared attachment media to gzip-compressed files while still importing older raw-media snapshots.
- Semantic search now scores lightweight embedding rows first and hydrates full message details only for the winning results.

### Fixes

- Bounded gzip media restore and hash verification so malformed shared snapshots cannot decompress unbounded data.
- Cancelled concurrent message-sync workers when a peer hits a fatal channel error.
- Rejected inaccessible explicit guild targets during `init --guild` and `sync --guild/--guilds` instead of silently treating them as successful empty syncs.
- Hardened embedding snapshot imports against unsafe manifest paths, symlink escapes, and unbounded gzip input.
- Limited FTS search fallback to missing or unsupported FTS infrastructure errors so unrelated query failures are reported.
- Re-sniffed previously skipped wiretap cache files instead of treating unchanged skipped fingerprints as permanently unchanged.

## 0.8.0 - 2026-05-15

### Changes

- Added attachment media caching with `discrawl attachments`, `attachments fetch`, `sync --with-media`, and Git snapshot backup/restore for cached non-DM media files.
- Documented media backup flow, including CDN fetch failures, local cache behavior, and Git snapshot publishing.
- Docker: add a local image with `/data` persistence and CI smoke coverage.
- Moved stable store SQL for sync state, messages, attachments, embedding jobs, members, and status reads/writes to sqlc-generated typed wrappers while leaving dynamic FTS, semantic search, report, share, and user SQL handwritten.

### Fixes

- Kept large Git snapshot imports and FTS rebuilds from exhausting memory on small hosts by using file-backed SQLite temp storage and a bounded import cache. (#65) Thanks @hxy91819.

## 0.7.2 - 2026-05-11

### Changes

### Fixes

- Kept Git snapshot imports incremental when metadata, attachment, mention, or event tables changed alongside the message tail, avoiding full archive replays for routine updates.

## 0.7.1 - 2026-05-11

### Changes

- `discrawl publish` can now narrow Git snapshots with `--public-only`, `--include-channels`, and `--exclude-channels`, while the local archive can still sync from the full bot-visible dataset.
- New installs now use OS-native config/runtime paths via crawlkit, while
  existing `~/.discrawl` installs keep working until users deliberately migrate.
- Moved top-level CLI parsing onto Kong while preserving Discrawl's existing command dispatch and archive lock policy.

### Maintenance

- Moved Discrawl's platform path policy back into crawlkit so config, data,
  cache, log, and share directory defaults stay shared across crawler apps.

### Fixes

- `help search`, `search --help`, `messages --help`, and `sql --help` now print focused command help without opening config, stores, or triggering Git snapshot auto-update.
- `discrawl sync` now warns once for newly discovered Discord Missing Access / Unknown Channel skips, then keeps repeat unavailable-channel skips out of normal logs while preserving summary counts.

## 0.7.0 - 2026-05-08

### Changes

- Added `discrawl tui`, a terminal archive browser for stored guild messages and local `@me` wiretap DMs using the shared crawlkit pane browser.
- Added crawlkit-backed `metadata --json`, `status --json`, and `doctor --json` control surfaces for launchers, automation, and CI checks.
- Published the generated documentation site at `discrawl.sh`, including command pages, install/setup docs, configuration, security notes, guides, a contact page, and social cards.
- Moved the Go module and release metadata to `github.com/openclaw/discrawl`.

### Fixes

- Kept documented command-local search flags working after the query, such as `discrawl search "term" --limit 5`. Thanks @PrinceOfEgypt.
- Made the terminal browser more useful and accurate: default guild scoping, newest-message startup, compact panes, selected-message detail panes, count-header sorting, local/remote status labels, right-click actions, Discord message URLs, row labels, direct-message pane labels, mention rendering, inline mention resolution, attachment details, and reply-context hydration without broad thread scans.
- Kept read-only commands such as `search`, `messages`, and safe `sql` usable while `tail` or another writer holds the sync lock. Thanks @PrinceOfEgypt.
- Kept `tui --help`, status, and terminal-browser reads safe for fresh or missing local databases without triggering Git snapshot auto-update.
- Kept local-only snapshot rows filtered during shared archive imports and forwarded snapshot import progress through the crawlkit import path.
- Made stale Git snapshot imports plan shard deltas from crawlkit file fingerprints or Git object identity, so routine shared-archive refreshes import changed message tail shards instead of rebuilding every table and FTS index.
- Included progress percentages in message-sync logs.
- Fixed GoReleaser version stamping after the module path move.

### Documentation

- Documented the crawlkit-backed config/status/control, snapshot, mirror, sync-state, output, and shared TUI surfaces now used on `main`.
- Clarified that Discord bot sync, desktop wiretap parsing, DM privacy filters, schema ownership, FTS/ranking, embeddings, and analytics remain app-owned.
- Aligned terminal-browser docs with the gitcrawl-style shared TUI model: channel/person/thread groups, message rows, detail/thread panes, sorting, mouse selection, right-click actions, and local/remote status chrome.
- Refreshed the repo-local `discrawl` agent skill for local Discord archive, freshness, query, boundary, TUI, verification, and read-only SQL workflows.

### Maintenance

- Migrated runtime paths, SQLite opening, archive mirror/export/import helpers, output/status wiring, and TUI plumbing onto the shared `crawlkit` infrastructure.
- Moved reusable embedding providers and vector helpers onto `crawlkit` while keeping Discrawl-owned storage, FTS, queueing, and privacy filters local.
- Updated crawlkit through `v0.4.1`, switched imports to `github.com/openclaw/crawlkit`, and added CI smoke coverage for the crawlkit control surface and merge behavior.
- Added CodeQL, verified secret scanning, protected automation owners, stale issue automation, `.editorconfig`, and `.gitattributes`.
- Added release workflow automation that dispatches the Homebrew tap formula update after GoReleaser publishes a tag.

## 0.6.6 - 2026-05-05

### Fixes

- `wiretap` now uses a fast default path for Discord Chromium cache imports: it scans cheap context files plus route-bearing HTTP cache entries, checkpoints file progress in batches, and leaves exhaustive historical cache archaeology behind `--full-cache` / `desktop.full_cache`.

## 0.6.5 - 2026-05-03

### Fixes

- Scheduled Discord backup publishing now skips redundant pre-sync snapshot imports when the workflow DB cache is warm, keeping fresh Git snapshots from getting delayed by a full archive reimport.
- `discrawl sync` now keeps Git snapshot refreshes explicit by default; use `--update=auto` or `--update=force` when you want a sync run to pull/import the shared snapshot before live Discord or desktop-cache deltas.
- Snapshot imports now emit phase/table/file progress and keep the sync lock file updated with the active phase, making long update/import runs diagnosable instead of looking hung.
- Recent-message scans are backed by a plain `messages(created_at, id)` index so archive freshness and short-window analysis queries avoid full-table scans.

## 0.6.4 - 2026-05-03

### Fixes

- `discrawl` now handles SIGINT/SIGTERM by canceling active sync/import contexts so large SQLite and FTS writes can roll back and close cleanly instead of being terminated mid-transaction.

### Maintenance

- Refreshed dependency and CI tooling pins, including GoReleaser, `go-toml`, golangci-lint, and gosec.
- Tightened CI compatibility with the latest linters and made signal-cancellation and sync fixture tests deterministic under the race detector.

## 0.6.3 - 2026-05-01

### Fixes

- Added OS keyring fallback for Discord bot-token resolution, keeping env as the first source and documenting the default keyring item. (#17)
- Clarified and locked down FTS query normalization so operator-like search terms such as `AND`, `OR`, `NOT`, `NEAR`, and `*` stay parameterized and quoted before SQLite `MATCH`. Thanks @mvanhorn.

### Maintenance

- Tightened Go linting with additional golangci-lint checks for compiler directives, host/port formatting, predeclared identifiers, missing command contexts, and related code-quality regressions.
- Updated test subprocess helpers to use test-scoped contexts and cleaned up assertions so the stricter CI suite stays green.

## 0.6.2 - 2026-05-01

### Changes

- Added `discrawl digest` for per-channel activity summaries with messages, replies, active authors, top posters, and top mentions. Thanks @mvanhorn.
- Added `discrawl analytics quiet` and `discrawl analytics trends` for finding silent top-level channels and week-over-week channel volume. Thanks @mvanhorn.

### Fixes

- `discrawl digest` now reports reply counts as `replies` instead of mislabeling reply roots as Discord threads.
- `discrawl sync` now serializes concurrent runs with a local lock, preventing two refreshes from writing the archive at the same time.
- Git snapshot imports now keep SQLite crash recovery enabled and share the same archive lock as sync, update, tail, wiretap, embed, and auto-update reads so interrupted imports are less likely to corrupt the live database.
- Git snapshot imports now recover from corrupt local FTS tables by dropping and rebuilding search indexes, and repair missing guild IDs from channel metadata so shared archive reports stay fresh.
- Channel-history sync now falls back to the channel guild when Discord omits `message.guild_id`, keeping messages, attachments, mentions, and FTS rows correctly scoped.

## 0.6.1 - 2026-04-28

### Fixes

- Repeated `sync --source wiretap` runs now skip unchanged Discord Desktop cache files and report unchanged file counts, making steady-state local-cache refreshes much faster.
- `sync --full --skip-members` now also skips member crawls when resuming incomplete stored channels, so backfills do not unexpectedly refresh the full guild member list.

### Maintenance

- Refactored sync-mode handling so routine latest syncs, `--all-channels`, `--full`, and member-refresh decisions share clearer internal paths with regression coverage.
- Refreshed Go module dependencies and CI tool/action pins, including staticcheck, gofumpt, gosec, govulncheck, gitleaks, setup-node, and GoReleaser.
- Hardened report README writes and Discord Desktop cache reads with root-scoped filesystem access to satisfy the latest gosec checks.

## 0.6.0 - 2026-04-24

### Changes

- `dms` now lists local wiretap DM conversations and can read or search one DM thread with `--with`, `--last`, and `--search`, so common DM queries no longer require raw SQL.
- `search --dm` and `messages --dm` now target the local-only `@me` archive directly and skip Git snapshot auto-update, since DMs are never imported from the shared mirror.
- Go module dependencies and lint rules were refreshed for the current Go toolchain, including stricter JSON marshal checks and modern simplification rules.

### Fixes

- Wiretap now infers fallback DM channel names from cached Discord user/profile data, so channels discovered only from route/message cache entries resolve to names like `Vincent K` instead of `channel-*`.
- Wiretap message output now preserves sanitized author labels in stored metadata, improving `dms` and `messages` output without storing raw desktop cache payloads.

### Tests

- Added regression coverage for DM channel-name inference from cached profile data when Discord Desktop cache lacks explicit channel recipient metadata.
- Added coverage for local DM conversation listing/filtering, DM cleanup paths, share import/export helpers, CLI DM windows, and Discord Desktop import helper edge cases.
- CI now runs uncached test and race suites, checks `go mod tidy`, and performs a snapshot GoReleaser build before release tags.

## 0.5.1 - 2026-04-24

### Fixes

- Git snapshot export/import now keeps wiretap DMs strictly local: `@me` rows, wiretap sync state, and DM vectors are excluded from published snapshots while existing local DM rows are preserved on import.
- Publishing without `--with-embeddings` now omits old embedding manifests instead of carrying forward a stale vector bundle.

## 0.5.0 - 2026-04-24

### Changes

- `sync --source both|discord|wiretap` controls bot-token sync versus local Discord Desktop cache import; the default is `both`.
- `wiretap` imports classifiable cached Discord Desktop message payloads into the local archive, including proven DMs under synthetic guild id `@me`, without using user tokens.
- `sync` now defaults to the fast latest-message refresh path for untargeted runs; use `--all-channels` for the broad stored-channel repair sweep or `--full` for historical backfill.

## 0.4.1 - 2026-04-22

### Fixes

- existing archives that already report schema version 2 now self-heal missing embedding tables and columns before 0.4.x sync/update commands continue.

## 0.4.0 - 2026-04-22

### Changes

- semantic message search now ranks across the full compatible local vector set instead of only the newest candidate window. (#36) Thanks @GaosCode.
- hybrid message search now fuses FTS with local semantic vectors while avoiding embedding-provider calls when no local vectors exist. (#37) Thanks @GaosCode.
- local embedding providers now support OpenAI-compatible endpoints, Ollama, and llama.cpp, and `doctor` can probe the configured provider before you queue vectors
- `embed` now drains the queued embedding backlog in bounded batches, requeues safely on provider throttling, and drops stale stored vectors when messages no longer have embeddable content
- Git snapshot publishing can now opt in to backing up generated embedding vectors with `--with-embeddings` while still keeping embedding queue state local.
- Git-backed snapshot imports are now much faster on large archives by using import-only SQLite pragmas and bulk-load FTS5 settings during search index rebuilds
- `messages` and `mentions` now use composite read-path indexes so larger archives spend less time sorting/filtering common guild, channel, and author queries

### Fixes

- normalized message text is now sanitized before it reaches SQLite and FTS5, repairing malformed UTF-8 and stripping invisible/control-character noise that can poison search content
- Git-backed snapshots now keep embedding queue state and generated vectors local to each archive, so subscribers no longer inherit misleading embedding backlog metadata. (#38) Thanks @GaosCode.

### Docs

- docs now cover semantic and hybrid search setup, embedding privacy, Git snapshot behavior, and local vector rebuilds. (#39) Thanks @GaosCode.

### Tests

- Git embedding snapshot export/import now has CLI, share-package, and Docker E2E coverage.
- total Go test coverage now reaches the 85% line.

## 0.3.0 - 2026-04-21

- `sync --all` now bypasses `default_guild_id` so one run can fan out across every discovered guild without clearing the single-guild default first
- `sync --full` no longer aborts when forum thread discovery hits Discord `403 Missing Access`; inaccessible channels are skipped and marked unavailable while accessible channels continue syncing
- startup now validates and stamps SQLite schema version via `PRAGMA user_version`, and fails fast if the local DB schema is newer than the running binary
- git-backed archive sharing can now export/import compressed JSONL snapshots with manifests, subscribe to a Git repo as the data source, and run in git-only mode without Discord credentials
- `messages`, `search`, and reports can automatically refresh stale git-backed data, preferring the Git snapshot before falling back to live Discord when both sources are configured
- the Discord backup publisher workflow now syncs latest messages, publishes the archive to a private GitHub repo, serializes concurrent runs, validates required secrets, and skips the member crawl for faster updates
- the backup report workflow now updates README activity stats from the backup action and keeps those queries bounded with process timeouts
- `sync --latest-only` adds a lightweight refresh path for checking recent Discord messages without doing a full historical crawl
- repository imports now skip expensive rebuilds when the snapshot manifest is already current, and GitHub Actions persist the warmed SQLite database across runs
- the Docker git-source smoke test now verifies that a fresh install can subscribe to a repository-only archive and query messages, SQL, and reports
- CI now uses Go 1.26.2, `actions/setup-go` 6.4.0, cache actions 5.0.5, Node 24 for report generation, and refreshed SQLite dependencies

## 0.2.0 - 2026-03-26

- much faster `sync --full` behavior on large archives: incomplete backfills are auto-batched, active-thread discovery is more precise, and steady-state refreshes avoid re-scanning every archived thread once history is already complete
- `sync --since` now reliably honors the cutoff during bootstrap and full-history backfill, while still allowing a later `sync --full` without `--since` to continue older history
- full-sync progress is more resilient: slow member crawls no longer hold message sync hostage, and stale unavailable-channel markers are cleared so recovered channels can sync again
- offline member-profile search is now much richer: `members search` matches archived profile fields in addition to names
- `members show` now accepts either Discord IDs or queries and can include recent messages plus message stats for the resolved member
- archived profile extraction now surfaces stored fields like `bio`, `pronouns`, `location`, `website`, `x`, `github`, and discovered URLs when present
- `messages --sync` can do a blocking pre-query refresh for the matching channel or guild scope before reading the local archive
- `messages --hours` adds recent-hour slices without manual RFC3339 timestamps
- `messages --last` returns the newest matching rows while still printing them oldest-to-newest

## 0.1.0 - 2026-03-08

- initial public release of `discrawl`
- multi-guild Discord crawler with single-guild default UX
- local SQLite archive with FTS5 search
- commands: `init`, `sync`, `tail`, `search`, `messages`, `mentions`, `sql`, `members`, `channels`, `status`, `doctor`
- env-based bot token discovery
- resumable full-history sync, live gateway tailing, repair sync loop, targeted channel sync
- attachment-text indexing for small text-like uploads
- structured user and role mention indexing/querying
- empty-message filtering based on real searchable/displayable content instead of raw body only
- CI with lint, tests, secret scanning, and coverage enforcement
- release plumbing via GoReleaser, GitHub Actions, and Homebrew tap packaging
- sync correctness fixes for empty channels, inaccessible channels, unknown channels, and large-channel resume behavior
- SQLite/FTS performance fixes for backfill throughput and lower write amplification
