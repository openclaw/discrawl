# Embeddings

Embeddings are optional. FTS is the default search path and the primary verification target. Embeddings enrich recall in background batches; they do not block the hot sync path.

## Quick path

```bash
export OPENAI_API_KEY="..."
discrawl init --with-embeddings
discrawl sync --with-embeddings
discrawl tail --with-embeddings
discrawl embed --limit 1000
discrawl search --mode semantic "launch checklist"
discrawl search --mode hybrid "launch checklist"
```

## Two-phase pipeline

1. **Queue** - `sync --with-embeddings` writes `embedding_jobs` rows for changed archive messages. `tail --with-embeddings` queues live events, replayed failures, and periodic repair messages. The embedding provider is **not** called in this phase.
2. **Drain** - `discrawl embed` claims pending jobs with a short lock so overlapping runs do not process the same batch. It calls the configured provider, writes vectors to `message_embeddings` with provider, model, input version, dimensions, and binary vector data.

Behavior during drain:

- rate limits requeue the batch and stop that drain run cleanly
- provider or validation failures retry up to three attempts before marking the job failed
- messages with no normalized text are marked done and any stale vector for that message is removed

## Identity (provider, model, input version)

Stored on each job and vector. If you change provider or model:

- pending jobs are retargeted to the new identity
- prior attempts are reset
- existing vectors for another identity remain in SQLite but are not used for semantic search

Use `--rebuild` when you want to regenerate vectors for the existing archive after a config change:

```bash
discrawl embed --rebuild --limit 1000
```

For OpenAI `text-embedding-3-small`, `dimensions` can project vectors to a smaller size. Leave it unset for the provider default, or use a positive value such as `512` to reduce local vector storage. Run `embed --rebuild` after changing it.

## One native current and historical index

With `native_index` set to the private Discrawl sidecar path, current messages and historical records share the same stored large-model values. The ordinary Gateway tail and repair continue collecting native records. The separate source-owned producer performs all embedding work; the canonical archive keeps its existing schema, cursor and inode. The sidecar option uses `text-embedding-3-large` at 3,072 dimensions through ClawRouter’s native OpenAI endpoint for both stored content and semantic/hybrid queries. Keyword search continues to operate from the original archive.

The native semantic reader attaches the sidecar read-only, verifies the bound archive and collection policy, and ranks only current matching message revisions. Source text, capped provider input, vector bytes, guild/channel, current collection admission and message update timestamp are verified in the same read transaction as result hydration. The original small-model index cannot satisfy this selection. Full-guild exact queries scan the eligible large vectors on disk; a caller can cancel the query.

## Historical message vectors

The native historical producer lives in `scripts/embedding-history.py`. It opens the active archive read-only, verifies the running collector’s configured collection-policy identity and prepares private input batches through `discrawl embed history-batch`. The source-owned subprocess receives message text through stdin. Its model and output are fixed to the ClawRouter large 3,072-dimensional route. A durable SQLite sidecar stores original input hashes, vector digests and independent references for archived vectors and message events.

Message events use `event_authored_content_v1` only when their original payload supplies the message and channel identity and nonempty authored content. Delete records, missing text and unbound events carry an explicit gap. Archived vector revisions use their original normalized message and native composite key. Every eligible historical record must still belong to its live, permitted native parent, guild and channel. A binding in the sidecar describes source collection admission. Reader/public visibility must be checked separately against the original record, current parent and reader’s authorized channel scope.

The producer keeps deduplicated values per basis/input and a monotonically increasing binding/value change ledger. The source cursor, generation witnesses and historical scans advance in bounded pages. A replaced source file has a distinct identity. A snapshot replacement or a lost journal interval requires revalidation, and owner/channel changes schedule admission checks for existing bindings. Consumers must compare `record_sha256`, source and input hashes and the actual vector bytes, then intersect the original native record with its current authorizations. The producer also checks a bounded page of previously completed event records and links every 30 seconds. This detects event-only corrections and removals below the observed frontier. A changed source file or unverified policy withholds the managed projection. A rejected provider batch is split so a single invalid input can be recorded without stopping unrelated work. Use `--warm-current` for the coordinated current and historical projection. Both retain links to one physical value per model, basis and input digest. The native job observes old source inputs from durable original rows and follows new keys concurrently.

## Retiring a replaced current index

After accepting the complete large corpus and selecting the sidecar in all serving routes, the native tail owner can run `--retire-small-receipt /private/retirement.sqlite`. The receipt must be distinct from both live databases. The tail keeps its normal Gateway and repair jobs and retires current small rows in short transactions. It first commits each original owner, model, dimensions, timestamp, full retained-source and prior vector digests, plus the verified large digest or current policy withdrawal. It then removes only the identical current small row and its obsolete finished job. A process restart rechecks an interrupted group. An exact immutable historical record or a matching native done-job whose source revision predates its output can establish the original input. For an old un-attested row whose parent changed later, the ledger preserves the original float bytes in a verified packed recovery block before retiring the active row. These blocks have no serving or ranking route. The receipt’s `current_cap_input_sha` describes the proven source under the current input limit; v2 did not record a historical per-request cap. Missing owners or unrecoverable original identities are held explicitly. The published historical audit rows keep their original BLOBs, IDs, scope and normalized inputs.

SQLite pages released by this process remain in the canonical database freelist until compaction. Add `--compact-retired-small` in the coordinated maintenance window to run SQLite’s in-place VACUUM on the existing native writer after custody completes. It checks temporary disk headroom, verifies the source inode, waits for readers to release the WAL and records before/after filesystem allocation in the custody ledger. Gateway transport remains active while SQLite serializes the rebuild. The source receipt and filesystem allocation distinguish freed pages from physical storage returned to the host.

## Credentials

By default, credentials come from `api_key_env`; no OS keyring is queried.
Credential-free local providers keep working with an empty `api_key_env`.
To use an existing OS keyring item instead, configure:

```toml
[search.embeddings]
api_key_source = "keyring"
api_key_keyring_service = "discrawl/embeddings"
api_key_keyring_account = "api-key"
```

Keep your other embedding settings. The service and account identify an existing
item; the API key itself is never written to the configuration or exported to the
environment. Keyring selection is explicit and does not fall back to an
environment variable. `api_key_source = "env"` restores the default behavior.

`tail --embed-live` keeps capturing while a credential is missing, empty, or
locked. Native background work reports `embedding_provider_configuration` and
retries initialization after one minute. A pending keyring prompt does not block
worker cancellation, and only one lookup is outstanding. Once initialized, the
provider retains its credential until the process restarts.

## Local provider example

```toml
[search.embeddings]
enabled = true
provider = "ollama"
model = "nomic-embed-text"
```

With local providers, message and query embedding both happen on the same machine. With remote providers, message text is sent during `discrawl embed`, and search query text is sent during `--mode semantic` or `--mode hybrid` calls.

## Git snapshot interaction

By default, `publish` does not export embeddings. Use `--with-embeddings`:

```bash
discrawl publish --with-embeddings --push
discrawl subscribe --with-embeddings https://github.com/example/discord-archive.git
discrawl update --with-embeddings
```

The snapshot stores vectors under `embeddings/<provider>/<model>/<input_version>/...` and records that identity in `manifest.json`. Only vectors for exported non-DM messages are included, so publish filters also filter embeddings. Import only restores matching embedding manifests, so an Ollama/nomic subscriber does not accidentally import OpenAI/text-embedding vectors. `embedding_jobs` is never exported; subscribers that want fresh local vectors run `discrawl embed --rebuild`. Publishing without `--with-embeddings` omits embedding manifests instead of carrying forward an older bundle.

## See also

- [Search modes](search-modes.html)
- [`embed`](../commands/embed.html)
- [Configuration](../configuration.html)

## Optional local inference measurement

Set `CLAW_INFERENCE_STATSD=127.0.0.1:18125` in the embedding process environment
to send best-effort DogStatsD metadata to a local collector. An unset, malformed,
or non-loopback destination disables measurement. This applies only to direct
OpenAI embeddings at the standard public endpoint; local and compatible
providers keep their existing behavior. Collection, model settings, credentials,
quotas and schedules are independent of measurement.

Each actual HTTP attempt emits `claw.inference.requests`, `duration` (milliseconds)
and `last_event` (Unix seconds). Tags are `service:discrawl`, `workload:discrawl`,
`operation:embedding_document` or `embedding_query`, `provider:openai`, bounded
returned `model` (configured model if absent), `tier`, and `outcome`. Outcomes distinguish success, HTTP
error, transport/body-read error and invalid response. Duration covers transport
through the existing body reads, excluding queue wait and database publication.
Retries count separately; skipped inputs and vector reuse do not count.

Known numeric `usage.prompt_tokens` emits `input_tokens` and `usage_known`;
`usage.prompt_tokens_details.cached_tokens` emits `cached_tokens` when valid.
Missing, malformed or out-of-range usage stays unknown; reported zero is retained.
No output/reasoning/cache-write zeros are invented for embedding responses.
Usage may remain known when a decoded response fails vector validation.
The standard `text-embedding-3-small` default tier is estimated at USD 0.02 per
million input tokens (OpenAI pricing checked 2026-10-12), emitted as `cost_usd`
and `cost_known`. A different returned model or explicit unpriced tier leaves
cost unknown. An omitted tier defaults to `default` only for this public
embeddings endpoint, whose request does not select a service tier. This fallback
does not apply to custom endpoints or Responses/classifier requests. These lossy
measurements are standard list-price estimates, not billing receipts or proof
of collection coverage.

The observer retains only bounded metadata while the existing decoder reads;
it does not buffer vectors, read ahead, change response limits or log payloads,
identifiers, credentials or error bodies. It sends at most one 4096-byte local
UDP datagram per attempt with a 2 ms write deadline and no retries, persistence,
background tasks or shutdown flush. An unavailable receiver does not change the
provider result. Native query embeddings are measured only when that command is
explicitly used; ordinary shared archive research remains with Clawmmunity.

## Continuous embedding during capture

`discrawl tail --embed-live` opts into crawlkit's background worker runtime and
also queues new messages, edits, replay and repair work. Embeddings must already
be enabled in the configuration. Ordinary `tail --with-embeddings` still only
queues work; `embed` remains the bounded one-shot drain.

Two workers honor the configured batch size up to a maximum of 64 inputs, with a 250 ms batching window
and one-second fallback polling. The worker deadline includes the configured
provider request timeout plus 30 seconds for preparation and result handling. Fresh Gateway content takes priority over sync
catch-up, with capacity reserved for catch-up. Healthy-provider freshness targets
are measured from the source transaction to the committed vector; ten seconds
is a target under normal load, not a promise during provider outages or overload.

The tail process retains its normal exclusive writer ownership. Background
workers share it in-process, make provider calls outside database transactions,
and prepare content on a separate read connection. Do not schedule another
`embed` command against a running tail. No stop/embed/restart cycle is needed in
live mode.

Queue revisions and expiring random claim tokens fence results, retries and
release. Edits invalidate queued claims and stale vectors; deletes cannot be
resurrected by a late provider response. Completion also checks the current source
text and eligibility. Interrupted work is recovered by the next exclusive tail
owner. Model/provider changes continue to use the existing rebuild contract.

Provider outages, missing credentials and throttling leave capture running.
Transient provider failures pause processing and retry; rate-limit Retry-After
values are respected. Invalid input/results remain visible as failed jobs.
`status --json` adds `background_work`, including lifecycle, pending/in-flight
counts, oldest pending input, last success and safe error codes. Worker status
is local-only and is never included in published snapshots.

This feature upgrades the local schema from 5 to 6 without regenerating existing
vectors. Back up before upgrading. To roll back the feature, keep the
schema-compatible binary, omit `--embed-live`, and return to serialized one-shot
embedding. Older binaries cannot open schema 6; do not overwrite newly captured
data with a pre-upgrade database merely to disable the worker.
