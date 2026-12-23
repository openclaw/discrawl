# Command reference

Start with [`wiretap`](wiretap.md) to search the Discord Desktop cache or [`init`](init.md) to set up a bot. Run `discrawl help <command>` for the flags supported by your installed version.

Omit optional flags to keep their defaults. A missing, empty or whitespace-only
value or target exits with status 2 before Discrawl opens the configuration or
archive. A value can start with a dash, as in `--author "- first item"`.
A registered flag or a token resembling a long option such as `--jsn`
signals a missing value. Use `--author=--help` to pass a literal
flag name. Put literal positional arguments after `--`, as in
`discrawl search -- "--help"`.

Before `--`, `-h` and `--help` show the most specific command's help even after
a positional argument or a flag waiting for a value. For example,
`discrawl members show --messages --help` prints the same help as
`discrawl help members show`.

Text output shows control characters in names and messages as codes such as `\u001b`. Names stay on one line, while message bodies keep tabs and line breaks. SQL values keep their layout too. Use `--json` for the original values.

## Collect messages

- [`init`](init.md) discovers guilds and writes the bot configuration.
- [`sync`](sync.md) imports messages and backfills history.
- [`tail`](tail.md) listens for live updates and repairs gaps.
- [`wiretap`](wiretap.md) imports cached guild messages and direct messages locally.

## Find conversations

- [`search`](search.md) finds messages by text or meaning.
- [`messages`](messages.md) lists messages by channel, author or time range.
- [`dms`](dms.md) lists and searches local direct messages.
- [`tui`](tui.md) opens the interactive terminal browser.
- [`channels`](channels.md) lists channels and resolves names to IDs.
- [`members`](members.md) searches archived member profiles.
- [`mentions`](mentions.md) finds mentions of users and roles.
- [`attachments`](attachments.md) lists attachments and fetches media.

## Inspect and analyze

- [`sql`](sql.md) queries the local SQLite database.
- [`digest`](digest.md) summarizes activity over a time window.
- [`analytics`](analytics.md) compares activity and trends.
- [`report`](report.md) generates a Markdown activity report.
- [`metrics`](metrics.md) tracks public server size and presence separately.

## Share or read an archive

- [`publish`](publish.md) checks the export scope and builds Git snapshots.
- [`subscribe`](subscribe.md) imports a snapshot without a bot token.
- [`update`](update.md) refreshes a subscribed snapshot.
- [`subscribe-cloud`](subscribe-cloud.md) configures a read-only remote archive.
- [`remote`](remote.md) inspects the configured remote archive.
- [`delivery`](delivery.md) stages and delivers native changes to an archive service.

## Maintain the archive

- [`status`](status.md) shows database size, counts and freshness.
- [`doctor`](doctor.md) checks setup and connectivity.
- [`diagnostics`](diagnostics.md) checks SQLite health and writer state.
- [`coverage`](coverage.md) shows what each source has captured.
- [`failures`](failures.md) lists recorded failures.
- [`maintenance`](maintenance.md) previews feed compaction and receipt pruning.
- [`lexical`](lexical.md) rebuilds language indexes.
- [`embed`](embed.md) generates vectors for semantic search.
