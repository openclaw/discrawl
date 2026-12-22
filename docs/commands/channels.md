# `channels`

Browse the offline channel directory.

## Usage

```bash
discrawl channels list
discrawl channels show 123456789012345678
discrawl channels resolve help --json
discrawl channels resolve help --guild 123456789012345678 --json
discrawl channels resolve --json -- --announcements
```

## Subcommands

- `list` - dump every channel and thread in the local archive
- `show <id>` - show metadata for one channel/thread
- `resolve <id|name|#name>` - resolve one stable channel id; optionally restrict with `--guild` or `--guilds`

## Notes

- threads are stored as channels because that matches the Discord model
- archived threads are part of the sync surface and appear here too
- resolution prefers an exact id, then an exact case-insensitive name, then a unique partial name
- ambiguous names fail and report every candidate guild/channel id; retry with the numeric id
- numeric channel ids are the safest stable input for repeated scripts and agent workflows
- for names starting with a dash, put all options before `--` and the channel name after it

## See also

- [`members`](members.html)
- [Data layout](../guides/data-storage.html)

JSON output from `channels list` and `channels show <id>` includes an optional
`tags` array for forum and media posts. Names resolve from the parent channel's
currently archived tag definitions, in applied order. Unknown or removed tags
retain their IDs. Run sync to refresh names after a rename. Tags do not change
message text or provide a `search --tag` filter.
