package discorddesktop

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/openclaw/discrawl/internal/store"
)

func threadChannels(t *testing.T, ctx context.Context, st *store.Store) map[string]store.ChannelRow {
	t.Helper()
	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := make(map[string]store.ChannelRow, len(channels))
	for _, ch := range channels {
		byID[ch.ID] = ch
	}
	return byID
}

func simpleCacheHeader(key string) []byte {
	header := make([]byte, 24+len(key))
	binary.LittleEndian.PutUint64(header, 0xfcfb6d1ba7725c30)
	binary.LittleEndian.PutUint32(header[8:], 5)
	binary.LittleEndian.PutUint32(header[12:], uint32(len(key)))
	// A binary hash may include JSON delimiters and gzip magic.
	copy(header[16:], []byte{'{', '"', '[', 0x1f})
	copy(header[24:], key)
	return header
}

func TestCacheEntryKeyBoundaries(t *testing.T) {
	const resource = "https://discord.com/api/v9/guilds/999999999999999996/messages/search?q=launch"
	header := simpleCacheHeader("1/0/_dk_https://discord.com https://discord.com " + resource)
	route, body, simple := cacheEntryParts(append(header, "{}"...))
	require.True(t, simple)
	require.Equal(t, resource, string(route))
	require.Equal(t, "{}", string(body))
	for _, prefix := range [][]byte{header[:16], header[:len(header)-1]} {
		route, _, _ := cacheEntryParts(prefix)
		require.Empty(t, route)
	}
}

func writeSimpleCacheEntry(t *testing.T, dir, name, url, body string) {
	t.Helper()
	var payload bytes.Buffer
	payload.Write(simpleCacheHeader("1/0/https://discord.com/api/v9/" + url))
	zw := gzip.NewWriter(&payload)
	_, err := zw.Write([]byte(body))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	replayCacheEntry(t, dir, filepath.Join("Cache", "Cache_Data", name), payload.String())
}

func TestImportUpgradesSyntheticTextChannelToThread(t *testing.T) {
	ctx, st, dir := replayStore(t)
	const id = "1581700000000000001"
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(id, replayGuild, "")))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{
		ID: replayMessage, ChannelID: id, GuildID: replayGuild, ChannelName: "channel-000001",
		Content: "indexed", NormalizedContent: "indexed", CreatedAt: "2026-04-23T18:20:43Z", RawJSON: "{}",
	}))
	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/"+id,
		`{"id":"1581700000000000001","guild_id":"999999999999999996","name":"untyped"}`)
	_, firstErr := Import(ctx, st, Options{Path: dir})
	require.NoError(t, firstErr)
	writeSimpleCacheEntry(t, dir, "aa000000_0", "channels/"+id,
		`{"id":"1581700000000000001","guild_id":"999999999999999996","parent_id":"111111111111111121","type":12,"name":"review"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	rows, err := st.Channels(ctx, replayGuild)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "thread_private", rows[0].Kind)
	require.True(t, rows[0].IsPrivateThread)
	require.Equal(t, replayChannel, rows[0].ThreadParentID)
	hits, err := st.SearchMessages(ctx, store.SearchOptions{Channel: "review", Query: "indexed", Limit: 1})
	require.NoError(t, err)
	require.Len(t, hits, 1)
}

func TestImportThreadMetadataOnPartialUpgrade(t *testing.T) {
	for _, full := range []bool{false, true} {
		ctx, st, dir := replayStore(t)
		const key = "Cache/Cache_Data/aa000001_0"
		writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/111111111111111121/messages", `[
			{"id":"1581700000000000001","guild_id":"999999999999999996","parent_id":"111111111111111121","type":11,"name":"upgrade"},
			{"id":"333333333333333346","channel_id":"111111111111111122","content":"still pending"}]`)
		info, err := os.Stat(filepath.Join(dir, key))
		require.NoError(t, err)
		old := bytesf(`{"Cache/Cache_Data/aa000001_0":{"size":%d,"mod_unix_ns":%d,"status":"skipped","pending_ids":"333333333333333346"}}`, info.Size(), info.ModTime().UnixNano())
		require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, string(old)))
		opts := Options{Path: dir, FullCache: full}
		first, err := Import(ctx, st, opts)
		require.NoError(t, err)
		require.Equal(t, 1, first.SkippedMessages)
		require.Positive(t, first.Checkpoints)
		rows, err := st.Channels(ctx, replayGuild)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, replayChannel, rows[0].ThreadParentID)
		second, err := Import(ctx, st, opts)
		require.NoError(t, err)
		require.Zero(t, second.Checkpoints)
		requireMessageCount(t, ctx, st, "message_events", 0)
	}
}

func TestImportKeepsNavigationScopeAfterEviction(t *testing.T) {
	ctx, st, dir := replayStore(t)
	routing := replayCacheEntry(t, dir, "navigation.log", "https://discord.com/channels/"+replayGuild+"/"+replayChannel)
	first := replayCacheEntry(t, dir, "page.json", replayPayload(t, replayChannel, "first", ""))
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.NoError(t, os.Remove(routing))
	require.NoError(t, os.Remove(first))
	replayCacheEntry(t, dir, "later.json", `{"id":"333333333333333347","channel_id":"111111111111111121","content":"second"}`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.GuildMessages)
	requireMessageCount(t, ctx, st, "messages", 2)
}

func TestImportGuildSearchWithoutChannelDetails(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertGuild(ctx, store.GuildRecord{
		ID: replayGuild, Name: "Studio", Icon: "icon", RawJSON: `{"name":"Studio","icon":"icon"}`,
	}))
	writeSimpleCacheEntry(t, dir, "aa000001_0", "guilds/999999999999999996/messages/search?content=test",
		`{"messages":[[{"id":"333333333333333346","channel_id":"111111111111111121","content":"test"}]]}`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.GuildMessages)
	rows, err := st.Channels(ctx, replayGuild)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, replayChannel, rows[0].ID)
	var name, icon string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select name, coalesce(icon,'') from guilds where id=?", replayGuild).Scan(&name, &icon))
	require.Equal(t, "Studio", name)
	require.Equal(t, "icon", icon)
	require.NoError(t, os.Remove(filepath.Join(dir, "Cache", "Cache_Data", "aa000001_0")))
	writeSimpleCacheEntry(t, dir, "later_0", "channels/"+replayChannel+"/messages", `[{"id":"333333333333333347","channel_id":"111111111111111121","content":"later"}]`)
	stats, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.GuildMessages)
}

func TestImportLateThreadCreationHint(t *testing.T) {
	ctx, st, dir := replayStore(t)
	const id = "1581700000000000001"
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(id, replayGuild, "")))
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID: replayUnknownChannel, GuildID: replayGuild, Kind: "text", Name: "bot",
		RawJSON: `{"id":"111111111111111122","type":0,"name":"bot"}`,
	}))
	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/111111111111111121/messages", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"created","type":18,"message_reference":{"channel_id":"1581700000000000001"}},
		{"id":"333333333333333347","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"ignored","type":18,"message_reference":{"channel_id":"111111111111111122"}}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, found, err := st.ChannelByID(ctx, id)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, replayChannel, row.ThreadParentID)
	row, found, err = st.ChannelByID(ctx, replayUnknownChannel)
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, row.ParentID)
	require.Empty(t, row.ThreadParentID)
	writeSimpleCacheEntry(t, dir, "bb000001_0", "channels/"+id+"/messages", `[{"id":"333333333333333348","channel_id":"1581700000000000001","content":"reply"}]`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.FilesUnchanged)
	require.Equal(t, 1, stats.GuildMessages)
}

func TestImportScopedThreadWinsOverPendingCopy(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		checkScopedThreadCopy(t, reverse)
	}
}

func checkScopedThreadCopy(t *testing.T, reverse bool) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	const url = "channels/1581700000000000001"
	first, second := "aa000001_0", "aa000002_0"
	if reverse {
		first, second = second, first
	}
	writeSimpleCacheEntry(t, dir, first, url,
		`{"id":"1581700000000000001","parent_id":"111111111111111121","type":11,"name":"earlier"}`)
	writeSimpleCacheEntry(t, dir, second, url,
		`{"id":"1581700000000000001","guild_id":"999999999999999996","type":12,"name":"explicit"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	rows, err := st.Channels(ctx, replayGuild)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "explicit", rows[0].Name)
	require.Equal(t, "thread_private", rows[0].Kind)
	require.Equal(t, replayChannel, rows[0].ThreadParentID)
}

func TestImportRechecksCompletedV3FullCacheWithoutRoute(t *testing.T) {
	ctx, st, dir := replayStore(t)
	const key = "Cache/Cache_Data/entry_0"
	path := replayCacheEntry(t, dir, key, `{"id":"1581700000000000001","guild_id":"999999999999999996","parent_id":"111111111111111121","type":11,"name":"upgrade"}`)
	info, err := os.Stat(path)
	require.NoError(t, err)
	old := bytesf(`{"%s":{"size":%d,"mod_unix_ns":%d,"status":"imported"}}`, key, info.Size(), info.ModTime().UnixNano())
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, string(old)))
	// The context batch commits v4 before the route-less cache entry is read.
	replayCacheEntry(t, dir, "context.json", `{"id":"111111111111111121","type":0,"guild_id":"999999999999999996","name":"parent"}`)
	_, err = st.DB().ExecContext(ctx, `create trigger interrupt_upgrade before insert on channels when new.id='1581700000000000001' begin select raise(abort,'upgrade interrupted'); end`)
	require.NoError(t, err)
	_, err = Import(ctx, st, Options{Path: dir})
	require.ErrorContains(t, err, "upgrade interrupted")
	index, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	require.NoError(t, err)
	require.Contains(t, index, `"status":"recheck"`)
	_, err = st.DB().ExecContext(ctx, "drop trigger interrupt_upgrade")
	require.NoError(t, err)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.FilesScanned)
	require.Equal(t, 1, stats.FilesUnchanged)
	row, found, err := st.ChannelByID(ctx, "1581700000000000001")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, replayChannel, row.ThreadParentID)
}

func TestImportRecheckRetainsAttachmentText(t *testing.T) {
	ctx, st, dir := replayStore(t)
	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/111111111111111121/messages", `[{
		"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"attached",
		"attachments":[{"id":"123456789111111111","filename":"note.txt","size":4}]}]`)
	opts := Options{Path: dir}
	_, err := Import(ctx, st, opts)
	require.NoError(t, err)
	_, err = st.DB().ExecContext(ctx, "update message_attachments set text_content='note', text_status='ok'")
	require.NoError(t, err)
	_, err = st.DB().ExecContext(ctx, "update messages set normalized_content='richer projection'")
	require.NoError(t, err)
	old, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	require.NoError(t, err)
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, old))
	require.NoError(t, st.DeleteSyncState(ctx, wiretapFileIndexScope))
	_, err = Import(ctx, st, opts)
	require.NoError(t, err)
	var text, status string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select text_content, text_status from message_attachments").Scan(&text, &status))
	require.Equal(t, "note", text)
	require.Equal(t, "ok", status)
	require.NoError(t, st.DB().QueryRowContext(ctx, "select normalized_content from messages").Scan(&text))
	require.Equal(t, "richer projection", text)
}

func TestFullCachePublishesEarlierDeferredRevision(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "general", RawJSON: "{}"}))
	replayCacheEntry(t, dir, "first.json", replayPayload(t, replayChannel, "older", "")+"\n"+`{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 0)
	replayCacheEntry(t, dir, "second.json", replayPayload(t, replayChannel, "new", "2026-06-01T00:00:00Z"))
	_, err = Import(ctx, st, Options{Path: dir, FullCache: true})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 2)
}

func TestFullCachePublishesDeferredEventsOnce(t *testing.T) {
	ctx, st, dir := replayStore(t)
	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/111111111111111121/messages", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"ready"},
		{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 0)
	for range 2 {
		_, err = Import(ctx, st, Options{Path: dir, FullCache: true})
		require.NoError(t, err)
		requireMessageCount(t, ctx, st, "message_events", 1)
	}
	for _, full := range []bool{false, true, false} {
		stats, err := Import(ctx, st, Options{Path: dir, FullCache: full})
		require.NoError(t, err)
		require.Zero(t, stats.Checkpoints)
	}
}

func TestThreadHintAfterSyntheticChannelInPriorBatch(t *testing.T) {
	ch := syntheticChannel(replayUnknownChannel, replayGuild, "")
	got := applyThreadHint(ch, ch.ID, replayGuild, threadParentHint{parentID: replayChannel, name: "later"})
	require.Equal(t, replayChannel, got.ThreadParentID)
	pending := store.ChannelRecord{ID: ch.ID, Name: "explicit", Kind: "thread_private", RawJSON: `{"name":"explicit","type":12}`}
	require.Equal(t, "explicit", fillPendingParent(ch, pending).Name)
}

func TestImportSamePassRetryDoesNotUndoPin(t *testing.T) {
	ctx, st, dir := replayStore(t)
	replayCacheEntry(t, dir, "first.json", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"first"},
		{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}]`)
	writeSimpleCacheEntry(t, dir, "later_0", "channels/111111111111111121/messages", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"first","pinned":true},
		{"id":"111111111111111122","guild_id":"999999999999999996","type":0,"name":"late"}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var pinned bool
	require.NoError(t, st.DB().QueryRowContext(ctx, "select pinned from messages where id=?", replayMessage).Scan(&pinned))
	require.True(t, pinned)
	requireMessageCount(t, ctx, st, "message_events", 2)
}

func TestMergeContextRetainsDisputedRoute(t *testing.T) {
	base := newSnapshot()
	collectChannelRoute(base, replayChannel, replayGuild)
	batch := newSnapshotWithContext(base)
	collectChannelRoute(batch, replayChannel, "999999999999999997")
	mergeSnapshotContext(base, batch)
	collectChannelRoute(base, replayChannel, replayGuild)
	require.Empty(t, base.routes[replayChannel])
}

func TestImportCorrectedDMEventUsesFinalScope(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	replayCacheEntry(t, dir, "a.json", replayPayload(t, replayChannel, "local", ""))
	replayCacheEntry(t, dir, "b.json", `{"id":"111111111111111121","type":1,"recipients":[]}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 1)
}

func TestImportRejectsDMAfterContextAddedGuild(t *testing.T) {
	ctx, st, dir := replayStore(t)
	replayCacheEntry(t, dir, "a.json", `{"id":"111111111111111121","type":0,"name":"guild","guild_id":"999999999999999996"}`)
	writeSimpleCacheEntry(t, dir, "dm_0", "channels/"+replayChannel, `{"id":"111111111111111121","type":1,"recipients":[]}`)
	replayCacheEntry(t, dir, "Cache/Cache_Data/page_0", replayPayload(t, replayChannel, "recover", ""))
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "messages", 0)
	require.NoError(t, os.Remove(filepath.Join(dir, "Cache", "Cache_Data", "dm_0")))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "messages", 1)
}

func TestImportRetriesAfterStaleDMRouteDisappears(t *testing.T) {
	for _, hint := range []string{"https://discord.com/channels/@me/" + replayChannel + "\n", `{"id":"111111111111111121","type":1,"recipients":[]}`} {
		for _, full := range []bool{false, true} {
			checkDisputedPage(t, full, hint)
		}
	}
}

func checkDisputedPage(t *testing.T, full bool, hint string) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "provider", RawJSON: "{}"}))
	stale := replayCacheEntry(t, dir, "route.log", hint)
	replayCacheEntry(t, dir, "Cache/Cache_Data/entry_0", replayPayload(t, replayChannel, "recover", ""))
	opts := Options{Path: dir, FullCache: full}
	_, err := Import(ctx, st, opts)
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "messages", 0)
	require.NoError(t, os.Remove(stale))
	_, err = Import(ctx, st, opts)
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "messages", 1)
}

func TestExplicitDMWinsOverStaleGuildRoute(t *testing.T) {
	ctx, st, dir := replayStore(t)
	replayCacheEntry(t, dir, "details.json", `{"id":"111111111111111121","type":1,"recipients":[{"id":"222222222222222232","username":"alice"}]}`)
	replayCacheEntry(t, dir, "old.log", "https://discord.com/channels/"+replayGuild+"/"+replayChannel)
	replayCacheEntry(t, dir, "Cache/Cache_Data/entry_0", replayPayload(t, replayChannel, "local", ""))
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.DMMessages)
	var guild string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select guild_id from messages where id=?", replayMessage).Scan(&guild))
	require.Equal(t, DirectMessageGuildID, guild)
	_, err = st.DB().ExecContext(ctx, "update message_events set guild_id=? where channel_id=?", replayGuild, replayChannel)
	require.NoError(t, err)
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.NoError(t, st.DB().QueryRowContext(ctx, "select guild_id from message_events where message_id=?", replayMessage).Scan(&guild))
	require.Equal(t, DirectMessageGuildID, guild)
}

func TestImportKeepsCorroboratedGuildAgainstNavigation(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "provider", RawJSON: "{}"}))
	replayCacheEntry(t, dir, "nav.log", "https://discord.com/channels/@me/"+replayChannel+"\n"+`{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"guild"}`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.GuildMessages)
	requireMessageCount(t, ctx, st, "messages", 1)
}

func TestImportDisputedDMDoesNotBlockOtherChannels(t *testing.T) {
	for _, raw := range []string{"{}", `{"source":"discord_desktop","kind":"text","type":0}`, `{"source":"discord_desktop","kind":"text"}`} {
		checkDisputedScope(t, raw)
	}
}

func checkDisputedScope(t *testing.T, raw string) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "provider", RawJSON: raw}))
	replayCacheEntry(t, dir, "routes.log", "https://discord.com/channels/@me/"+replayChannel+"\n"+`[
		{"id":"333333333333333346","channel_id":"111111111111111121","content":"disputed"},
		{"id":"333333333333333347","channel_id":"111111111111111122","guild_id":"999999999999999996","content":"independent"}]`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 1)
	var content string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages").Scan(&content))
	require.Equal(t, "independent", content)
	channel, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, replayGuild, channel.GuildID)
}

func TestImportPrefersNewEditOverLaterV3Copy(t *testing.T) {
	for _, full := range []bool{false, true} {
		ctx, st, dir := replayStore(t)
		const route = "channels/111111111111111121/messages"
		require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "notes", RawJSON: "{}"}))
		writeSimpleCacheEntry(t, dir, "zz000001_0", route, replayPayload(t, replayChannel, "before", ""))
		opts := Options{Path: dir, FullCache: full}
		_, err := Import(ctx, st, opts)
		require.NoError(t, err)
		old, err := st.GetSyncState(ctx, wiretapFileIndexScope)
		require.NoError(t, err)
		require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, old))
		require.NoError(t, st.DeleteSyncState(ctx, wiretapFileIndexScope))
		writeSimpleCacheEntry(t, dir, "aa000001_0", route, replayPayload(t, replayChannel, "after", "2026-06-01T00:00:00Z"))
		_, err = Import(ctx, st, opts)
		require.NoError(t, err)
		var content string
		require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages where id=?", replayMessage).Scan(&content))
		require.Equal(t, "after", content)
	}
}

func TestImportCombinesUntypedScopeAndPrivateThread(t *testing.T) {
	ctx, st, dir := replayStore(t)
	const id = "1581700000000000001"
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(id, replayGuild, "")))
	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/"+id,
		`{"id":"1581700000000000001","parent_id":"111111111111111121","type":12,"name":"older"}`)
	writeSimpleCacheEntry(t, dir, "aa000002_0", "channels/"+id,
		`{"id":"1581700000000000001","guild_id":"999999999999999996","name":"scoped"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, found, err := st.ChannelByID(ctx, id)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "thread_private", row.Kind)
	require.True(t, row.IsPrivateThread)
	require.Equal(t, replayChannel, row.ThreadParentID)
	require.Equal(t, "scoped", row.Name)
}

func TestImportIgnoresMessageBodyRouteLinks(t *testing.T) {
	for _, compressed := range []bool{true, false} {
		ctx, st, dir := replayStore(t)
		const msg = `{"id":"333333333333333346","channel_id":"111111111111111121","content":"https://discord.com/channels/999999999999999996/111111111111111121"}`
		const route = "channels/111111111111111121/messages"
		if compressed {
			writeSimpleCacheEntry(t, dir, "aa000001_0", route, msg)
		} else {
			replayCacheEntry(t, dir, "Cache/Cache_Data/aa000001_0", "https://discord.com/api/v9/"+route+"\n"+msg)
		}
		stats, err := Import(ctx, st, Options{Path: dir})
		require.NoError(t, err)
		require.Equal(t, 1, stats.SkippedMessages)
		requireMessageCount(t, ctx, st, "messages", 0)
	}
}

func TestGuildlessStarterCannotConfirmLegacyThread(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayMessage, replayGuild, "")))
	replayCacheEntry(t, dir, "page.json", `[
	{"id":"333333333333333346","type":12,"name":"topic"},
	{"id":"333333333333333346","channel_id":"111111111111111121","content":"starter"},
	{"id":"333333333333333347","channel_id":"333333333333333346","content":"reply"}]`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 2, stats.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 0)
	replayCacheEntry(t, dir, "parent.json", `{"id":"111111111111111121","guild_id":"999999999999999996","name":"parent","type":0}`)
	stats, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 2, stats.GuildMessages)
}

func TestImportGuildlessThreadNeedsIndependentStarterScope(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, GuildID: replayGuild, ChannelID: replayChannel, CreatedAt: "2026-04-23T18:20:43Z", Content: "starter", RawJSON: "{}"}))
	replayCacheEntry(t, dir, "thread.json", `{"id":"333333333333333346","type":11,"name":"pending"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	_, ok, err := st.ChannelByID(ctx, replayMessage)
	require.NoError(t, err)
	require.False(t, ok)
	replayCacheEntry(t, dir, "parent.json", `{"id":"111111111111111121","type":0,"guild_id":"999999999999999996","name":"confirmed"}`)
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, ok, err := st.ChannelByID(ctx, replayMessage)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, replayChannel, row.ParentID)
}

func TestImportLateThreadMetadataUsesStoredStarterInSameGuild(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel("333333333333333348", replayGuild, "")))
	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/111111111111111121/messages", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"starter"},
		{"id":"333333333333333348","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"guildless thread starter"},
		{"id":"333333333333333347","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"other"}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	writeSimpleCacheEntry(t, dir, "bb000001_0", "guilds/999999999999999996/threads/active", `{"threads":[
		{"id":"333333333333333346","type":11,"guild_id":"999999999999999996","name":"first"},
		{"id":"333333333333333348","type":12,"name":"no guild"},
		{"id":"333333333333333349","type":11,"name":"late","parent_id":"111111111111111121"},
		{"id":"333333333333333347","type":11,"guild_id":"999999999999999997","name":"other"}]}`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.FilesUnchanged)
	for id, want := range map[string]string{replayMessage: replayChannel, "333333333333333347": "", "333333333333333348": replayChannel, "333333333333333349": replayChannel} {
		row, ok, err := st.ChannelByID(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, want, row.ParentID)
		require.Equal(t, want, row.ThreadParentID)
	}
}

func TestImportExplicitThreadTypeWithKnownGuild(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/"+replayChannel, `[
		{"id":"111111111111111121","type":12,"name":"private","parent_id":"111111111111111122"},
		{"id":"111111111111111122","type":0,"guild_id":"999999999999999996","name":"parent"},
		{"id":"333333333333333346","channel_id":"111111111111111121","content":"reply"}]`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.GuildMessages)
	row, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "thread_private", row.Kind)
	require.True(t, row.IsPrivateThread)
}

func TestImportThreadKeepsStoredGuildWhenParentDisagrees(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID: replayChannel, GuildID: replayGuild, Kind: "thread_public", Name: "topic", RawJSON: `{"type":11,"name":"topic"}`,
	}))
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayUnknownChannel, "999999999999999997", "")))
	replayCacheEntry(t, dir, "thread.json", `[
		{"id":"111111111111111121","type":11,"parent_id":"111111111111111122"},
		{"id":"333333333333333346","channel_id":"111111111111111121","content":"reply"}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, replayGuild, row.GuildID)
	require.Empty(t, row.ThreadParentID)
	var guild string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select guild_id from messages where id=?", replayMessage).Scan(&guild))
	require.Equal(t, replayGuild, guild)
}

func TestStaleDMNavigationCannotMoveGuildlessThread(t *testing.T) {
	for _, full := range []bool{true, false} {
		ctx, st, dir := replayStore(t)
		require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
		require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, GuildID: replayGuild, ChannelID: replayChannel, CreatedAt: "2026-04-23T18:20:43Z", Content: "reply", RawJSON: `{"source":"discord_desktop"}`}))
		old := replayCacheEntry(t, dir, "old.log", "https://discord.com/channels/@me/"+replayChannel)
		replayCacheEntry(t, dir, "thread.json", `[
		{"id":"111111111111111122","guild_id":"999999999999999996","type":0,"name":"parent"},
		{"id":"111111111111111121","type":12,"parent_id":"111111111111111122","name":"topic"}]`)
		for i := range 3 {
			if i == 2 {
				require.NoError(t, os.Remove(old))
			}
			_, err := Import(ctx, st, Options{Path: dir, FullCache: full})
			require.NoError(t, err)
			row, ok, err := st.ChannelByID(ctx, replayChannel)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, replayGuild, row.GuildID)
			if i == 2 {
				require.True(t, row.IsPrivateThread)
			}
		}
	}
}

func TestThreadCannotAdoptUnverifiedGuildOverKnownParent(t *testing.T) {
	for _, full := range []bool{true, false} {
		ctx, st, dir := replayStore(t)
		require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
		if full {
			replayCacheEntry(t, dir, "route.log", "https://discord.com/channels/999999999999999997/"+replayChannel)
		}
		replayCacheEntry(t, dir, "thread.json", `[
		{"id":"111111111111111122","guild_id":"999999999999999997","type":0,"name":"parent"},
		{"id":"111111111111111121","type":12,"parent_id":"111111111111111122","name":"topic"},
		{"id":"333333333333333346","channel_id":"111111111111111121","content":"disputed"}]`)
		for range 2 {
			stats, err := Import(ctx, st, Options{Path: dir, FullCache: full})
			require.NoError(t, err)
			require.Equal(t, 1, stats.SkippedMessages)
			requireMessageCount(t, ctx, st, "messages", 0)
			row, ok, err := st.ChannelByID(ctx, replayChannel)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "text", row.Kind)
		}
	}
}

func TestConflictingParentDoesNotDiscardThreadType(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	replayCacheEntry(t, dir, "navigation.log", "https://discord.com/channels/"+replayGuild+"/"+replayChannel)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayUnknownChannel, "999999999999999997", "")))
	replayCacheEntry(t, dir, "thread.json", `{"id":"111111111111111121","type":12,"parent_id":"111111111111111122","name":"topic"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, row.ParentID)
	require.True(t, row.IsPrivateThread)
	require.Equal(t, "thread_private", row.Kind)
}

func TestExplicitThreadGuildAfterInferredParent(t *testing.T) {
	for _, separate := range []bool{false, true} {
		ctx, st, dir := replayStore(t)
		require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayUnknownChannel, "999999999999999997", "")))
		replayCacheEntry(t, dir, "thread.json", `{"id":"111111111111111121","type":12,"parent_id":"111111111111111122","name":"topic"}`)
		if separate {
			_, err := Import(ctx, st, Options{Path: dir})
			require.NoError(t, err)
		}
		writeSimpleCacheEntry(t, dir, "details_0", "channels/"+replayChannel, `[
			{"id":"111111111111111121","type":12,"guild_id":"999999999999999996","name":"verified"},
			{"id":"333333333333333346","guild_id":"999999999999999996","channel_id":"111111111111111121","content":"reply"}]`)
		_, err := Import(ctx, st, Options{Path: dir})
		require.NoError(t, err)
		row, ok, err := st.ChannelByID(ctx, replayChannel)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, replayGuild, row.GuildID)
		require.Empty(t, row.ParentID)
		requireMessageCount(t, ctx, st, "messages", 1)
	}
}

func TestImportRejectsCrossGuildParentFromLaterBatch(t *testing.T) {
	ctx, st, dir := replayStore(t)
	replayCacheEntry(t, dir, "thread.json", `{"id":"111111111111111121","guild_id":"999999999999999996","type":11,"parent_id":"111111111111111122","name":"topic"}`)
	writeSimpleCacheEntry(t, dir, "parent_0", "channels/"+replayUnknownChannel, `{"id":"111111111111111122","guild_id":"999999999999999997","name":"unrelated","type":0}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, row.ParentID)
	require.Empty(t, row.ThreadParentID)
}

func TestImportRejectsCrossGuildParentsRegardlessOfFileOrder(t *testing.T) {
	const thread = `{"id":"111111111111111121","type":11,"parent_id":"111111111111111122"}`
	const scope = `[
		{"id":"111111111111111122","type":0,"guild_id":"999999999999999997","name":"unrelated"},
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"reply"}]`
	for _, files := range [][2]string{{thread, scope}, {scope, thread}} {
		ctx, st, dir := replayStore(t)
		replayCacheEntry(t, dir, "a.json", files[0])
		replayCacheEntry(t, dir, "b.json", files[1])
		_, err := Import(ctx, st, Options{Path: dir})
		require.NoError(t, err)
		row, ok, err := st.ChannelByID(ctx, replayChannel)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, replayGuild, row.GuildID)
		require.Empty(t, row.ParentID)
		require.Empty(t, row.ThreadParentID)
	}
}

func TestImportDefersDifferentPayloadAtSameRevision(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "general", RawJSON: "{}"}))
	replayCacheEntry(t, dir, "a.json", replayPayload(t, replayChannel, "ready", ""))
	replayCacheEntry(t, dir, "b.json", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","content":"ready","author":{"id":"222222222222222232","username":"changed"}},
		{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 1)
	var payload string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select payload_json from message_events").Scan(&payload))
	require.NotContains(t, payload, "changed")
}

func TestImportEventEligibilityFollowsSelectedEdit(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "notes", RawJSON: "{}"}))
	replayCacheEntry(t, dir, "a.json", replayPayload(t, replayChannel, "old", ""))
	replayCacheEntry(t, dir, "b.json", replayPayload(t, replayChannel, "new", "2026-06-01T00:00:00Z")+"\n"+
		`{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var content string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages where id=?", replayMessage).Scan(&content))
	require.Equal(t, "new", content)
	requireMessageCount(t, ctx, st, "message_events", 1)
	var payload string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select payload_json from message_events").Scan(&payload))
	require.NotContains(t, payload, "2026-06-01")
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayUnknownChannel, GuildID: replayGuild, Kind: "text", Name: "late", RawJSON: "{}"}))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 3)
}

func TestImportUsesProviderNameForSearch(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "current",
		RawJSON: `{"id":"111111111111111121","type":0,"name":"current"}`,
	}))
	replayCacheEntry(t, dir, "a.json", `{"id":"111111111111111121","guild_id":"999999999999999996","type":0,"name":"stale"}`)
	replayCacheEntry(t, dir, "b.json", replayPayload(t, replayChannel, "ready", ""))
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var name string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select channel_name from message_fts where message_id=?", replayMessage).Scan(&name))
	require.Equal(t, "current", name)
}

func TestFullCacheImportsPageDuringDMRepair(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	replayCacheEntry(t, dir, "navigation.log", "https://discord.com/channels/@me/"+replayChannel)
	replayCacheEntry(t, dir, "page.json", replayPayload(t, replayChannel, "incoming", ""))
	stats, err := Import(ctx, st, Options{Path: dir, FullCache: true})
	require.NoError(t, err)
	require.Equal(t, 1, stats.DMMessages)
	requireMessageCount(t, ctx, st, "messages", 1)
	requireMessageCount(t, ctx, st, "message_events", 1)
}

func TestImportPlaceholderNeedsEvidenceForNewPages(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	replayCacheEntry(t, dir, "page.json", replayPayload(t, replayChannel, "unscoped", ""))
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 0)
	replayCacheEntry(t, dir, "details.json", `{"id":"111111111111111121","type":1,"recipients":[]}`)
	stats, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.DMMessages)
}

func TestImportKeepsOrphanProviderRowsInGuild(t *testing.T) {
	for _, full := range []bool{false, true} {
		ctx, st, dir := replayStore(t)
		require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: "333333333333333347", GuildID: replayGuild, ChannelID: replayChannel, CreatedAt: "2026-04-23T18:20:43Z", Content: "provider", RawJSON: `{"id":"333333333333333347","guild_id":"999999999999999996"}`}))
		replayCacheEntry(t, dir, "navigation.log", "https://discord.com/channels/@me/"+replayChannel)
		replayCacheEntry(t, dir, "page.json", replayPayload(t, replayChannel, "disputed", ""))
		stats, err := Import(ctx, st, Options{Path: dir, FullCache: full})
		require.NoError(t, err)
		var guild string
		require.NoError(t, st.DB().QueryRowContext(ctx, "select guild_id from messages where id='333333333333333347'").Scan(&guild))
		require.Equal(t, replayGuild, guild)
		require.Equal(t, 1, stats.SkippedMessages)
		requireMessageCount(t, ctx, st, "messages", 1)
	}
}

func TestImportRecheckKeepsProvenDMOutOfGuildRows(t *testing.T) {
	for _, evidence := range []string{"channel", "icon", "orphan", "alreadyDM", "oldEvent"} {
		t.Run(evidence, func(t *testing.T) { checkProvenDM(t, evidence) })
	}
}

func checkProvenDM(t *testing.T, evidence string) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	oldRoute := replayCacheEntry(t, dir, "old.log", "https://discord.com/channels/"+replayGuild+"/"+replayChannel)
	replayCacheEntry(t, dir, "Cache/Cache_Data/entry_0", `https://discord.com/api/v9/channels/111111111111111121/messages?limit=50
	{"id":"333333333333333346","channel_id":"111111111111111121","content":"private",
		"attachments":[{"id":"123456789111111111","filename":"note.txt"}],"mentions":[{"id":"222222222222222222","username":"bob"}]}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	old, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	require.NoError(t, err)
	require.NoError(t, os.Remove(oldRoute))
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, old))
	require.NoError(t, st.DeleteSyncState(ctx, wiretapFileIndexScope))
	if evidence == "orphan" {
		_, err = st.DB().ExecContext(ctx, "delete from channels where id=?", replayChannel)
		require.NoError(t, err)
	}
	if evidence == "alreadyDM" || evidence == "oldEvent" {
		_, err = st.DB().ExecContext(ctx, "update channels set guild_id='@me',kind='dm' where id=?", replayChannel)
		require.NoError(t, err)
		if evidence == "oldEvent" {
			_, err = st.DB().ExecContext(ctx, "update messages set guild_id='@me'")
			require.NoError(t, err)
		}
	}
	if evidence == "icon" {
		key := "1/0/https://cdn.discordapp.com/channel-icons/" + replayChannel + "/0123456789abcdef0123456789abcdef.png?size=32"
		replayCacheEntry(t, dir, "Cache/Cache_Data/icon_0", string(simpleCacheHeader(key))+"\n\x89PNG")
	} else {
		replayCacheEntry(t, dir, "dm.json", `{"id":"111111111111111121","type":1,"recipients":[{"id":"222222222222222222","username":"bob"}]}`)
	}
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	for _, table := range []string{"channels", "messages", "message_events", "message_attachments", "mention_events", "message_fts"} {
		var count, shared int
		require.NoError(t, st.DB().QueryRowContext(ctx, "select count(*),count(case when guild_id != '@me' then 1 end) from "+table).Scan(&count, &shared))
		require.Positive(t, count, table)
		require.Zero(t, shared, table)
	}
	requireMessageCount(t, ctx, st, "message_events", 1)
	if evidence == "icon" {
		replayCacheEntry(t, dir, "group.json", `{"id":"111111111111111121","type":3,"name":"Friends","recipients":[]}`)
		_, err = Import(ctx, st, Options{Path: dir})
		require.NoError(t, err)
		row, ok, err := st.ChannelByID(ctx, replayChannel)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "group_dm", row.Kind)
	}
}

func TestImportRepairsRetainedHistoryAlone(t *testing.T) {
	ctx, st, dir := replayStore(t)
	_, err := st.DB().ExecContext(ctx, `insert into attachment_text_history values('a','m',?,?,'hash','text',null,'2026-05-01')`, replayGuild, replayChannel)
	require.NoError(t, err)
	replayCacheEntry(t, dir, "route.log", "https://discord.com/channels/@me/"+replayChannel)
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var guild string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select guild_id from attachment_text_history where attachment_id='a'").Scan(&guild))
	require.Equal(t, DirectMessageGuildID, guild)
}

func TestImportRepairsEventWithoutMessage(t *testing.T) {
	ctx, st, dir := replayStore(t)
	_, err := st.DB().ExecContext(ctx, `insert into message_events(guild_id,channel_id,message_id,event_type,event_at,payload_json) values(?,?,?,'wiretap','2026-12-11T00:00:00Z','{}')`, replayGuild, replayChannel, replayMessage)
	require.NoError(t, err)
	replayCacheEntry(t, dir, "route.log", "https://discord.com/channels/@me/"+replayChannel)
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var guild string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select guild_id from message_events where message_id=?", replayMessage).Scan(&guild))
	require.Equal(t, DirectMessageGuildID, guild)
}

func TestImportIdleCorrectionPreservesNewDMName(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, GuildID: replayGuild, ChannelID: replayChannel, CreatedAt: "2026-04-23T18:20:43Z", Content: "hello", RawJSON: `{"source":"discord_desktop"}`}))
	writeSimpleCacheEntry(t, dir, "pending_0", "channels/111111111111111122/messages", `[{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	replayCacheEntry(t, dir, "details.json", `{"id":"111111111111111121","type":3,"name":"Team chat","recipients":[]}`)
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, DirectMessageGuildID, row.GuildID)
	require.Equal(t, "Team chat", row.Name)
}

func TestImportIdleRouteCorrectsLateGuildCopy(t *testing.T) {
	key := "1/0/https://cdn.discordapp.com/channel-icons/" + replayChannel + "/0123456789abcdef0123456789abcdef.png"
	for file, data := range map[string]string{
		"Cache/Cache_Data/icon_0":  string(simpleCacheHeader(key)) + "\n\x89PNG",
		"Cache/Cache_Data/route_0": string(simpleCacheHeader("1/0/https://discord.com/channels/@me/" + replayChannel)),
		"logs/renderer_js.log":     "[Routing/Utils] transitionTo - Transitioning to /channels/@me/" + replayChannel,
		"profile.json":             `{"selectedChannelIds":{"null":"111111111111111121"}}`,
	} {
		t.Run(file, func(t *testing.T) {
			for _, full := range []bool{false, true} {
				checkIdleRoute(t, file, data, full)
			}
		})
	}
}

func TestImportIdleRouteRepairsMissingChannel(t *testing.T) {
	for _, full := range []bool{true, false} {
		checkIdleRoute(t, "details.json", `{"id":"111111111111111121","type":1,"recipients":[]}`, full)
		checkIdleRoute(t, "orphan.log", "https://discord.com/channels/@me/"+replayChannel, full)
		checkIdleRoute(t, "split.log", "https://discord.com/channels/@me/"+replayChannel, full)
	}
}

func TestImportFinishesFileForDeletedChannel(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "deleted", RawJSON: "{}"}))
	require.NoError(t, st.MarkChannelDeleted(ctx, replayGuild, replayChannel, "discord-gateway"))
	replayCacheEntry(t, dir, "page.json", replayPayload(t, replayChannel, "tombstone", ""))
	for i := range 2 {
		stats, err := Import(ctx, st, Options{Path: dir})
		require.NoError(t, err)
		require.Equal(t, i, stats.FilesUnchanged)
		requireMessageCount(t, ctx, st, "messages", 0)
	}
}

func checkIdleRoute(t *testing.T, file, data string, full bool) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	opts := Options{Path: dir, FullCache: full}
	replayCacheEntry(t, dir, file, data)
	if file == "details.json" {
		replayCacheEntry(t, dir, "old.log", "https://discord.com/channels/"+replayGuild+"/"+replayChannel)
	}
	_, err := Import(ctx, st, opts)
	require.NoError(t, err)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, GuildID: replayGuild, ChannelID: replayChannel, CreatedAt: "2026-04-23T18:20:43Z", Content: "late", RawJSON: `{"source":"discord_desktop"}`}))
	if file == "orphan.log" {
		_, err = st.DB().ExecContext(ctx, "delete from channels where id=?", replayChannel)
		require.NoError(t, err)
	}
	if file == "split.log" {
		_, err = st.DB().ExecContext(ctx, "update channels set guild_id='@me',kind='group_dm',name='Saved name' where id=?", replayChannel)
		require.NoError(t, err)
		require.NoError(t, os.Remove(filepath.Join(dir, file)))
	}
	stats, err := Import(ctx, st, opts)
	require.NoError(t, err)
	if file != "split.log" {
		require.Zero(t, stats.Checkpoints)
	}
	var guild string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select guild_id from messages where id=?", replayMessage).Scan(&guild))
	require.Equal(t, DirectMessageGuildID, guild)
	if file == "split.log" {
		row, ok, err := st.ChannelByID(ctx, replayChannel)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "Saved name", row.Name)
		require.Equal(t, "group_dm", row.Kind)
	}
}

func TestImportPendingV3DoesNotRepeatDeferredReceipt(t *testing.T) {
	ctx, st, dir := replayStore(t)
	replayCacheEntry(t, dir, "a.json", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"accepted"},
		{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}]`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	legacy, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	require.NoError(t, err)
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, legacy))
	require.NoError(t, st.DeleteSyncState(ctx, wiretapFileIndexScope))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, GuildID: replayGuild, ChannelID: replayChannel, Content: "bot", NormalizedContent: "bot", CreatedAt: "2026-04-23T18:20:43Z", RawJSON: "{}"}))
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "renamed", RawJSON: `{"name":"renamed"}`}))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var observations int
	require.NoError(t, st.DB().QueryRowContext(ctx, "select count(*) from entity_observations where table_name='messages' and row_key=json_array(?) and observed_at <> 'legacy'", replayMessage).Scan(&observations))
	require.Equal(t, 2, observations)
	requireMessageCount(t, ctx, st, "message_events", 0)
}

func TestImportFastSkippedV3KeepsBotProjection(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "provider", RawJSON: "{}"}))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, ChannelID: replayChannel, GuildID: replayGuild, Content: "canonical", NormalizedContent: "canonical", CreatedAt: "2026-04-23T18:20:43Z", RawJSON: "{}"}))
	writeSimpleCacheEntry(t, dir, "entry_0", "guilds/"+replayGuild+"/messages/search?q=test", `{"messages":[[{"id":"333333333333333346","channel_id":"111111111111111121","content":"cached"}]]}`)
	info, err := os.Stat(filepath.Join(dir, "Cache", "Cache_Data", "entry_0"))
	require.NoError(t, err)
	old := bytesf(`{"Cache/Cache_Data/entry_0":{"size":%d,"mod_unix_ns":%d,"status":"skipped"}}`, info.Size(), info.ModTime().UnixNano())
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, string(old)))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var content string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages where id=?", replayMessage).Scan(&content))
	require.Equal(t, "canonical", content)
	requireMessageCount(t, ctx, st, "message_events", 1)
}

func TestImportPendingV3KeepsSameRevisionBotMessage(t *testing.T) {
	ctx, st, dir := replayStore(t)
	replayCacheEntry(t, dir, "Cache/Cache_Data/entry_0", replayPayload(t, replayChannel, "cached", ""))
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	old, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	require.NoError(t, err)
	require.Contains(t, old, replayMessage)
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, old))
	require.NoError(t, st.DeleteSyncState(ctx, wiretapFileIndexScope))
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "notes", RawJSON: "{}"}))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, GuildID: replayGuild, ChannelID: replayChannel, CreatedAt: "2026-04-23T18:20:43Z", Content: "bot projection", NormalizedContent: "bot projection", RawJSON: "{}"}))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var content string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages where id=?", replayMessage).Scan(&content))
	require.Equal(t, "bot projection", content)
	requireMessageCount(t, ctx, st, "message_events", 1)
	var observations int
	require.NoError(t, st.DB().QueryRowContext(ctx, "select count(*) from entity_observations where table_name='messages' and row_key=json_array(?)", replayMessage).Scan(&observations))
	require.Equal(t, 2, observations)
}

func TestImportRetriesExplicitGuildMismatch(t *testing.T) {
	for _, full := range []bool{true, false} {
		ctx, st, dir := replayStore(t)
		channel := store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Name: "guild", Kind: "text", RawJSON: "{}"}
		require.NoError(t, st.UpsertChannel(ctx, channel))
		replayCacheEntry(t, dir, "data.json", `{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999997","content":"explicit"}`)
		opts := Options{Path: dir, FullCache: full}
		_, err := Import(ctx, st, opts)
		require.NoError(t, err)
		requireMessageCount(t, ctx, st, "messages", 0)
		channel.GuildID = "999999999999999997"
		require.NoError(t, st.UpsertChannel(ctx, channel))
		_, err = Import(ctx, st, opts)
		require.NoError(t, err)
		requireMessageCount(t, ctx, st, "messages", 1)
	}
}

func TestImportDisputedSyntheticGuildSkipsNewMessages(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	replayCacheEntry(t, dir, "details.json", `[
		{"id":"111111111111111121","guild_id":"999999999999999997","name":"actual","type":0},
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999997","content":"explicit"},
		{"id":"333333333333333347","channel_id":"111111111111111121","content":"no scope"}]`)
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 2, stats.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 0)
}

func TestImportCurrentGuildMetadataOverridesNavigation(t *testing.T) {
	for _, separate := range []bool{false, true} {
		checkGuildMetadata(t, separate, true)
		checkGuildMetadata(t, separate, false)
	}
}

func checkGuildMetadata(t *testing.T, separate, existing bool) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	if existing {
		require.NoError(t, st.UpsertCachedChannel(ctx, syntheticChannel(replayChannel, replayGuild, "")))
	}
	const metadata = `{"id":"111111111111111121","guild_id":"999999999999999996","name":"general","type":0}`
	const navigation = "https://discord.com/channels/@me/" + replayChannel + "\n"
	if separate {
		replayCacheEntry(t, dir, "navigation.log", navigation)
		writeSimpleCacheEntry(t, dir, "entry_0", "channels/"+replayChannel, metadata)
	} else {
		replayCacheEntry(t, dir, "current.json", navigation+metadata)
	}
	replayCacheEntry(t, dir, "reply.json", replayPayload(t, replayChannel, "disputed", ""))
	stats, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Equal(t, 1, stats.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 0)
	channel, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, replayGuild, channel.GuildID)
	require.Equal(t, "general", channel.Name)
}

func TestMatchingEventDoesNotHideDifferentReplayEvidence(t *testing.T) {
	ctx, st, _ := replayStore(t)
	msg := store.MessageMutation{
		Record:    store.MessageRecord{ID: replayMessage, ChannelID: replayChannel, GuildID: replayGuild, Content: "same", CreatedAt: "2026-04-23T18:20:43Z", RawJSON: "{}"},
		EventType: "wiretap", PayloadJSON: `{"id":"333333333333333346"}`,
		Options: store.WriteOptions{AppendEvent: true, DeduplicateEvent: true, DeduplicateObservation: true},
	}
	require.NoError(t, st.UpsertMessages(ctx, []store.MessageMutation{msg}))
	msg.Record.Pinned = true
	msg.Options.PreserveExisting = true
	for range 2 {
		require.NoError(t, st.UpsertMessages(ctx, []store.MessageMutation{msg}))
	}
	var count int
	require.NoError(t, st.DB().QueryRowContext(ctx, "select count(*) from entity_observations where table_name='messages' and observed_at <> 'legacy'").Scan(&count))
	require.Equal(t, 2, count)
	requireMessageCount(t, ctx, st, "message_events", 1)
}

func TestImportPendingV3EditUpdatesOlderArchiveMessage(t *testing.T) {
	for _, status := range []string{"skipped", "imported", "partial"} {
		t.Run(status, func(t *testing.T) {
			checkV3Edit(t, status)
		})
	}
}

func checkV3Edit(t *testing.T, status string) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "notes", RawJSON: "{}"}))
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{ID: replayMessage, GuildID: replayGuild, ChannelID: replayChannel, CreatedAt: "2026-04-23T18:20:43Z", Content: "old", NormalizedContent: "old", RawJSON: "{}"}))
	payload := replayPayload(t, replayChannel, "new", "2026-06-01T00:00:00Z")
	pending := replayMessage
	if status == "partial" {
		status = "skipped"
		pending = "333333333333333347"
		payload += "\n" + `{"id":"333333333333333347","channel_id":"111111111111111122","content":"still pending"}`
	}
	path := replayCacheEntry(t, dir, "Cache/Cache_Data/entry_0", payload)
	info, err := os.Stat(path)
	require.NoError(t, err)
	if status == "imported" {
		pending = ""
		replayCacheEntry(t, dir, "Cache/Cache_Data/entry_1", replayPayload(t, replayChannel, "intermediate", "2026-05-10T00:00:00Z"))
	}
	index := bytesf(`{"Cache/Cache_Data/entry_0":{"size":%d,"mod_unix_ns":%d,"status":"%s","pending_ids":"%s"}}`, info.Size(), info.ModTime().UnixNano(), status, pending)
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, string(index)))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var content string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages where id=?", replayMessage).Scan(&content))
	require.Equal(t, "new", content)
	if pending != "" && pending != replayMessage {
		requireMessageCount(t, ctx, st, "message_events", 0)
	}
}

func TestImportPreservesThreadAncestryAndMetadata(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "aa000001_0", "channels/1554737166196678656/messages?limit=28", `[{
			"id":"1580838752727728139",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"starter post",
			"timestamp":"2026-12-11T06:48:49.214000+00:00",
			"author":{"id":"1023754109045702747","username":"alice"},
			"thread":{
				"id":"1580838752727728139",
				"type":11,
				"guild_id":"1512354544628011068",
				"parent_id":"1554737166196678656",
				"name":"conference-slides",
				"thread_metadata":{
					"archived":true,
					"locked":true,
					"archive_timestamp":"2026-12-12T01:02:03Z"
				}
			}
		}]`)
	writeSimpleCacheEntry(t, dir, "aa000002_0", "channels/1580838752727728139/messages?limit=14", `[{
			"id":"1580878019659300949",
			"channel_id":"1580838752727728139",
			"type":0,
			"content":"reply inside thread",
			"timestamp":"2026-12-11T09:24:51.180000+00:00",
			"author":{"id":"637198570566451201","username":"bob"}
		}]`)
	writeSimpleCacheEntry(t, dir, "aa000003_0", "channels/1580999999999999999", `{
			"id":"1580999999999999999",
			"type":12,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"private-review"
		}`)

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 2, stats.Messages)

	byID := threadChannels(t, ctx, st)

	pub, ok := byID["1580838752727728139"]
	require.True(t, ok)
	require.Equal(t, "thread_public", pub.Kind)
	require.Equal(t, "1554737166196678656", pub.ParentID)
	require.Equal(t, "1554737166196678656", pub.ThreadParentID)
	require.False(t, pub.IsArchived)
	require.False(t, pub.IsLocked)
	require.False(t, pub.IsPrivateThread)
	require.True(t, pub.ArchiveTimestamp.IsZero())

	priv, ok := byID["1580999999999999999"]
	require.True(t, ok)
	require.Equal(t, "thread_private", priv.Kind)
	require.Equal(t, "1554737166196678656", priv.ParentID)
	require.Equal(t, "1554737166196678656", priv.ThreadParentID)
	require.True(t, priv.IsPrivateThread)
}

func TestImportScansThreadSearchAndChannelMetaCacheRoutes(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "bb000001_0", "channels/1485392832154832906/threads/search?archived=false", `{
			"threads":[{
				"id":"1581000000000000001",
				"type":11,
				"guild_id":"1512354544628011068",
				"parent_id":"1485392832154832906",
				"name":"forum-topic"
			}],
			"first_messages":[{
				"id":"1581000000000000001",
				"channel_id":"1581000000000000001",
				"type":0,
				"content":"first forum post body",
				"timestamp":"2026-12-12T02:00:00Z",
				"author":{"id":"1023754109045702747","username":"alice"}
			}]
		}`)
	writeSimpleCacheEntry(t, dir, "bb000002_0", "channels/1485392832154832906", `{
			"id":"1485392832154832906",
			"type":15,
			"guild_id":"1512354544628011068",
			"parent_id":"1512354545685233827",
			"name":"ideas-forum"
		}`)
	writeSimpleCacheEntry(t, dir, "bb000003_0", "guilds/1512354544628011068/messages/search?content=roadmap", `{
			"messages":[[{
				"id":"1581000000000000002",
				"channel_id":"1581000000000000001",
				"type":0,
				"content":"roadmap follow-up from search cache",
				"timestamp":"2026-12-12T03:00:00Z",
				"author":{"id":"637198570566451201","username":"bob"}
			}]]
		}`)

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 2, stats.Messages)
	require.Zero(t, stats.SkippedMessages)

	byID := threadChannels(t, ctx, st)

	require.Equal(t, "ideas-forum", byID["1485392832154832906"].Name)
	require.Equal(t, "forum", byID["1485392832154832906"].Kind)
	require.Equal(t, "1512354545685233827", byID["1485392832154832906"].ParentID)
	require.Empty(t, byID["1485392832154832906"].ThreadParentID)

	require.Equal(t, "forum-topic", byID["1581000000000000001"].Name)
	require.Equal(t, "1485392832154832906", byID["1581000000000000001"].ParentID)
	require.Equal(t, "1485392832154832906", byID["1581000000000000001"].ThreadParentID)
}

func TestImportInfersThreadParentFromThreadCreatedAndStarterMessages(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "cc000001_0", "channels/1554737166196678656/messages?limit=28", `[
			{
				"id":"1581155921638330399",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":18,
				"content":"benefit-review",
				"timestamp":"2026-12-12T03:49:08Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"message_reference":{
					"type":0,
					"channel_id":"1581154982059712543",
					"guild_id":"1512354544628011068"
				}
			},
			{
				"id":"1581154982059712540",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"starter without parent_id on thread object",
				"timestamp":"2026-12-12T03:40:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581154982059712540",
					"type":11,
					"guild_id":"1512354544628011068",
					"name":"starter-thread"
				}
			}
		]`)
	writeSimpleCacheEntry(t, dir, "cc000002_0", "channels/1581154982059712543/messages?limit=14", `[{
			"id":"1581156000000000001",
			"channel_id":"1581154982059712543",
			"type":0,
			"content":"reply resolved via type 18 thread_created reference",
			"timestamp":"2026-12-12T03:55:00Z",
			"author":{"id":"637198570566451201","username":"bob"}
		}]`)

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 3, stats.Messages)
	require.Zero(t, stats.SkippedMessages)

	byID := threadChannels(t, ctx, st)

	viaType18, ok := byID["1581154982059712543"]
	require.True(t, ok)
	require.Equal(t, "unknown", viaType18.Kind)
	require.Equal(t, "benefit-review", viaType18.Name)
	require.Equal(t, "1554737166196678656", viaType18.ParentID)
	require.Equal(t, "1554737166196678656", viaType18.ThreadParentID)

	viaStarter, ok := byID["1581154982059712540"]
	require.True(t, ok)
	require.Equal(t, "1554737166196678656", viaStarter.ParentID)
	require.Equal(t, "1554737166196678656", viaStarter.ThreadParentID)
}

func TestImportPreservesRicherChannelRecordAcrossDuplicateObjects(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "dd000001_0", "channels/1554737166196678656/messages?limit=28", `[
			{
				"id":"1581200000000000001",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"first",
				"timestamp":"2026-12-12T04:00:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581200000000000001",
					"type":11,
					"guild_id":"1512354544628011068",
					"parent_id":"1554737166196678656",
					"name":"full-thread-name"
				}
			},
			{
				"id":"1581200000000000002",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"second",
				"timestamp":"2026-12-12T04:01:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581200000000000001",
					"type":11,
					"guild_id":"1512354544628011068"
				}
			}
		]`)

	_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	byID := threadChannels(t, ctx, st)

	thread := byID["1581200000000000001"]
	require.Equal(t, "full-thread-name", thread.Name)
	require.Equal(t, "1554737166196678656", thread.ParentID)
	require.Equal(t, "1554737166196678656", thread.ThreadParentID)
}

func TestImportBackfillsMissingThreadParentWithoutClobberingBotSync(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	require.NoError(t, st.UpsertCachedChannel(ctx, store.ChannelRecord{
		ID:      "1581300000000000001",
		GuildID: "1512354544628011068",
		Kind:    "thread_public",
		Name:    "legacy-wiretap-thread",
		RawJSON: `{"id":"1581300000000000001","guild_id":"1512354544628011068","kind":"thread_public","name":"legacy-wiretap-thread","source":"discord_desktop","type":11}`,
	}))
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:             "1581300000000000002",
		GuildID:        "1512354544628011068",
		ParentID:       "1554737166196678999",
		ThreadParentID: "1554737166196678999",
		Kind:           "thread_public",
		Name:           "bot-synced-thread",
		RawJSON:        `{"id":"1581300000000000002","guild_id":"1512354544628011068","parent_id":"1554737166196678999","name":"bot-synced-thread","type":11}`,
	}))

	writeSimpleCacheEntry(t, dir, "ee000001_0", "channels/1554737166196678656/messages?limit=28", `[
			{
				"id":"1581300000000000001",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"starter",
				"timestamp":"2026-12-12T05:00:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581300000000000001",
					"type":11,
					"guild_id":"1512354544628011068",
					"parent_id":"1554737166196678656",
					"name":"legacy-wiretap-thread"
				}
			},
			{
				"id":"1581300000000000002",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"starter-two",
				"timestamp":"2026-12-12T05:01:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581300000000000002",
					"type":11,
					"guild_id":"1512354544628011068",
					"parent_id":"1554737166196678656",
					"name":"bot-synced-thread"
				}
			}
		]`)

	_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	byID := threadChannels(t, ctx, st)

	require.Equal(t, "1554737166196678656", byID["1581300000000000001"].ParentID)
	require.Equal(t, "1554737166196678656", byID["1581300000000000001"].ThreadParentID)
	require.Equal(t, "1554737166196678999", byID["1581300000000000002"].ParentID)
	require.Equal(t, "1554737166196678999", byID["1581300000000000002"].ThreadParentID)
}

func TestImportHintsDoNotOverwriteExplicitThreadMetadata(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "ff000001_0", "channels/1554737166196678656/messages?limit=28", `[
			{
				"id":"1581400000000000001",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"starter for private thread",
				"timestamp":"2026-12-12T06:00:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581400000000000001",
					"type":12,
					"guild_id":"1512354544628011068",
					"name":"renamed-private-thread"
				}
			},
			{
				"id":"1581400000000000002",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":18,
				"content":"original-creation-name",
				"timestamp":"2026-12-12T06:00:01Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"message_reference":{
					"type":0,
					"channel_id":"1581400000000000001",
					"guild_id":"1512354544628011068"
				}
			},
			{
				"id":"1581400000000000003",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"starter for announcement thread",
				"timestamp":"2026-12-12T06:01:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581400000000000003",
					"type":10,
					"guild_id":"1512354544628011068",
					"name":"announcement-thread"
				}
			}
		]`)

	_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	byID := threadChannels(t, ctx, st)

	priv := byID["1581400000000000001"]
	require.Equal(t, "thread_private", priv.Kind)
	require.Equal(t, "renamed-private-thread", priv.Name)
	require.True(t, priv.IsPrivateThread)
	require.Equal(t, "1554737166196678656", priv.ParentID)
	require.Equal(t, "1554737166196678656", priv.ThreadParentID)

	ann := byID["1581400000000000003"]
	require.Equal(t, "thread_announcement", ann.Kind)
	require.Equal(t, "announcement-thread", ann.Name)
	require.Equal(t, "1554737166196678656", ann.ParentID)
	require.Equal(t, "1554737166196678656", ann.ThreadParentID)
}

func TestImportResolvesGuildlessThreadMetadataRegardlessOfFileOrder(t *testing.T) {
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	t.Run("same run reverse order", func(t *testing.T) {
		ctx, st, dir := replayStore(t)
		writeSimpleCacheEntry(t, dir, "00000001_0", "channels/1581500000000000001", `{
				"id":"1581500000000000001",
				"type":12,
				"parent_id":"1554737166196678656",
				"name":"guildless-thread-first"
			}`)
		writeSimpleCacheEntry(t, dir, "zzzzzzzz_0", "channels/1554737166196678656", `{
				"id":"1554737166196678656",
				"type":0,
				"guild_id":"1512354544628011068",
				"name":"parent-channel-later"
			}`)

		_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
		require.NoError(t, err)

		byID := threadChannels(t, ctx, st)

		thread, ok := byID["1581500000000000001"]
		require.True(t, ok)
		require.Equal(t, "thread_private", thread.Kind)
		require.Equal(t, "guildless-thread-first", thread.Name)
		require.Equal(t, "1554737166196678656", thread.ParentID)
		require.Equal(t, "1554737166196678656", thread.ThreadParentID)
	})

	t.Run("across separate imports when parent arrives later", func(t *testing.T) {
		ctx, st, dir := replayStore(t)
		writeSimpleCacheEntry(t, dir, "00000001_0", "channels/1581500000000000002", `{
				"id":"1581500000000000002",
				"type":11,
				"parent_id":"1554737166196678656",
				"name":"arrives-before-parent-run"
			}`)

		_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
		require.NoError(t, err)

		writeSimpleCacheEntry(t, dir, "00000002_0", "channels/1554737166196678656", `{
				"id":"1554737166196678656",
				"type":0,
				"guild_id":"1512354544628011068",
				"name":"parent-arrives-run-2"
			}`)

		_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
		require.NoError(t, err)

		byID := threadChannels(t, ctx, st)

		thread, ok := byID["1581500000000000002"]
		require.True(t, ok)
		require.Equal(t, "thread_public", thread.Kind)
		require.Equal(t, "arrives-before-parent-run", thread.Name)
		require.Equal(t, "1554737166196678656", thread.ParentID)
		require.Equal(t, "1554737166196678656", thread.ThreadParentID)
	})
}

func TestImportKeepsPartialStoredThreadAncestryConsistent(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:       "1581600000000000001",
		GuildID:  "1512354544628011068",
		ParentID: "1554737166196678999",
		Kind:     "thread_public",
		Name:     "only-parent-id-set",
		RawJSON:  `{"id":"1581600000000000001","guild_id":"1512354544628011068","parent_id":"1554737166196678999","name":"only-parent-id-set","type":11}`,
	}))
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:             "1581600000000000002",
		GuildID:        "1512354544628011068",
		ThreadParentID: "1554737166196678998",
		Kind:           "thread_public",
		Name:           "only-thread-parent-id-set",
		RawJSON:        `{"id":"1581600000000000002","guild_id":"1512354544628011068","name":"only-thread-parent-id-set","type":11}`,
	}))

	writeSimpleCacheEntry(t, dir, "gg000001_0", "channels/1554737166196678656/messages?limit=28", `[
			{
				"id":"1581600000000000001",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"stale cached parent",
				"timestamp":"2026-12-12T07:00:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581600000000000001",
					"type":11,
					"guild_id":"1512354544628011068",
					"parent_id":"1554737166196678656",
					"name":"only-parent-id-set"
				}
			},
			{
				"id":"1581600000000000002",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"stale cached parent 2",
				"timestamp":"2026-12-12T07:01:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1581600000000000002",
					"type":11,
					"guild_id":"1512354544628011068",
					"parent_id":"1554737166196678656",
					"name":"only-thread-parent-id-set"
				}
			}
		]`)

	_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	byID := threadChannels(t, ctx, st)

	require.Equal(t, "1554737166196678999", byID["1581600000000000001"].ParentID)
	require.Equal(t, "1554737166196678999", byID["1581600000000000001"].ThreadParentID)
	require.Equal(t, "1554737166196678998", byID["1581600000000000002"].ParentID)
	require.Equal(t, "1554737166196678998", byID["1581600000000000002"].ThreadParentID)
}

func TestImportUpgradesV3CheckpointAndBackfillsUnchangedCacheEntries(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "hh000001_0", "channels/1554737166196678656/messages?limit=28", `[{
			"id":"1581700000000000001",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"existing cached starter",
			"timestamp":"2026-12-12T08:00:00Z",
			"author":{"id":"1023754109045702747","username":"alice"},
			"thread":{
				"id":"1581700000000000001",
				"type":11,
				"guild_id":"1512354544628011068",
				"parent_id":"1554737166196678656",
				"name":"v023-desktop-thread"
			}
		}]`)

	cachePath := filepath.Join(dir, "Cache", "Cache_Data", "hh000001_0")
	info, err := os.Stat(cachePath)
	require.NoError(t, err)

	require.NoError(t, st.UpsertCachedChannel(ctx, store.ChannelRecord{
		ID:      "1581700000000000001",
		GuildID: "1512354544628011068",
		Kind:    "thread_public",
		Name:    "v023-desktop-thread",
		RawJSON: `{"id":"1581700000000000001","guild_id":"1512354544628011068","kind":"thread_public","name":"v023-desktop-thread","source":"discord_desktop","type":11}`,
	}))
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:             "1581700000000000002",
		GuildID:        "1512354544628011068",
		ParentID:       "1554737166196678999",
		ThreadParentID: "1554737166196678999",
		Kind:           "thread_public",
		Name:           "v023-bot-thread",
		RawJSON:        `{"id":"1581700000000000002","guild_id":"1512354544628011068","parent_id":"1554737166196678999","name":"v023-bot-thread","type":11}`,
	}))
	v3Index := bytesf(`{"Cache/Cache_Data/hh000001_0":{"size":%d,"mod_unix_ns":%d,"status":"imported"}}`, info.Size(), info.ModTime().UnixNano())
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, string(v3Index)))

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 1, stats.FilesScanned)

	byID := threadChannels(t, ctx, st)

	require.Equal(t, "1554737166196678656", byID["1581700000000000001"].ParentID)
	require.Equal(t, "1554737166196678656", byID["1581700000000000001"].ThreadParentID)
	require.Equal(t, "1554737166196678999", byID["1581700000000000002"].ParentID)
	require.Equal(t, "1554737166196678999", byID["1581700000000000002"].ThreadParentID)

	second, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)
	require.Zero(t, second.FilesScanned)
	require.Equal(t, 1, second.FilesUnchanged)
}

func TestImportDoesNotMutateBotThreadMutableStatus(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:             "1581800000000000001",
		GuildID:        "1512354544628011068",
		ParentID:       "1554737166196678656",
		ThreadParentID: "1554737166196678656",
		Kind:           "thread_public",
		Name:           "active-bot-thread",
		RawJSON:        `{"id":"1581800000000000001","guild_id":"1512354544628011068","parent_id":"1554737166196678656","name":"active-bot-thread","type":11,"thread_metadata":{"archived":false,"locked":false}}`,
	}))
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:               "1581800000000000002",
		GuildID:          "1512354544628011068",
		ParentID:         "1554737166196678656",
		ThreadParentID:   "1554737166196678656",
		Kind:             "thread_public",
		Name:             "archived-bot-thread",
		IsArchived:       true,
		IsLocked:         true,
		ArchiveTimestamp: "2026-12-10T00:00:00Z",
		RawJSON:          `{"id":"1581800000000000002","guild_id":"1512354544628011068","parent_id":"1554737166196678656","name":"archived-bot-thread","type":11,"thread_metadata":{"archived":true,"locked":true,"archive_timestamp":"2026-12-10T00:00:00.000Z"}}`,
	}))

	writeSimpleCacheEntry(t, dir, "ii000001_0", "channels/1581800000000000001", `{
			"id":"1581800000000000001",
			"type":11,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"active-bot-thread",
			"thread_metadata":{"archived":true,"locked":true,"archive_timestamp":"2026-12-11T00:00:00Z"}
		}`)
	writeSimpleCacheEntry(t, dir, "ii000002_0", "channels/1581800000000000002", `{
			"id":"1581800000000000002",
			"type":11,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"archived-bot-thread"
		}`)

	_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	byID := threadChannels(t, ctx, st)

	active := byID["1581800000000000001"]
	require.False(t, active.IsArchived)
	require.False(t, active.IsLocked)
	require.True(t, active.ArchiveTimestamp.IsZero())

	archived := byID["1581800000000000002"]
	require.True(t, archived.IsArchived)
	require.True(t, archived.IsLocked)
	require.Equal(t, time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), archived.ArchiveTimestamp)
}

func TestImportExplicitThreadKindReplacesProvisionalHintKind(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "jj000001_0", "channels/1554737166196678656/messages?limit=28", `[
			{
				"id":"1581900000000000011",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":18,
				"content":"initial-private-name",
				"timestamp":"2026-12-12T09:00:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"message_reference":{"type":0,"channel_id":"1581900000000000001","guild_id":"1512354544628011068"}
			},
			{
				"id":"1581900000000000012",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":18,
				"content":"initial-announcement-name",
				"timestamp":"2026-12-12T09:00:01Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"message_reference":{"type":0,"channel_id":"1581900000000000002","guild_id":"1512354544628011068"}
			}
		]`)

	_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	byID := threadChannels(t, ctx, st)
	require.Equal(t, "unknown", byID["1581900000000000001"].Kind)
	require.False(t, byID["1581900000000000001"].IsPrivateThread)
	require.Equal(t, "1554737166196678656", byID["1581900000000000001"].ThreadParentID)
	require.Equal(t, "unknown", byID["1581900000000000002"].Kind)

	writeSimpleCacheEntry(t, dir, "jj000002_0", "channels/1581900000000000001", `{
			"id":"1581900000000000001",
			"type":12,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"renamed-private"
		}`)
	writeSimpleCacheEntry(t, dir, "jj000003_0", "channels/1581900000000000002", `{
			"id":"1581900000000000002",
			"type":10,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"renamed-announcement"
		}`)

	_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)

	byID = threadChannels(t, ctx, st)
	require.Equal(t, "thread_private", byID["1581900000000000001"].Kind)
	require.True(t, byID["1581900000000000001"].IsPrivateThread)
	require.Equal(t, "renamed-private", byID["1581900000000000001"].Name)
	require.Equal(t, "1554737166196678656", byID["1581900000000000001"].ParentID)
	require.Equal(t, "1554737166196678656", byID["1581900000000000001"].ThreadParentID)

	require.Equal(t, "thread_announcement", byID["1581900000000000002"].Kind)
	require.False(t, byID["1581900000000000002"].IsPrivateThread)
	require.Equal(t, "renamed-announcement", byID["1581900000000000002"].Name)
}

func TestImportMetadataOnlyRetryDoesNotBlockMessageEvents(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "kk000001_0", "channels/1554737166196678656/messages?limit=28", `[{
			"id":"1582000000000000001",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"classifiable message alongside guildless thread",
			"timestamp":"2026-12-12T10:00:00Z",
			"author":{"id":"1023754109045702747","username":"alice"},
			"thread":{
				"id":"1582000000000000099",
				"type":12,
				"parent_id":"1554737166196678900",
				"name":"unresolved-guildless-thread"
			}
		}]`)

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 1, stats.Messages)
	require.Zero(t, stats.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 1)
	requireMessageCount(t, ctx, st, "message_events", 1)

	marks := func() [3]int64 {
		var m [3]int64
		require.NoError(t, st.DB().QueryRowContext(ctx, `select
			coalesce((select seq from sqlite_sequence where name='entity_observations'),0),
			coalesce((select seq from sqlite_sequence where name='entity_check_history'),0),
			coalesce((select seq from sqlite_sequence where name='change_log'),0)`).Scan(&m[0], &m[1], &m[2]))
		return m
	}
	afterFirst := marks()

	second, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)
	require.Equal(t, 1, second.FilesScanned)
	require.Zero(t, second.Checkpoints)
	require.Equal(t, afterFirst, marks())
	requireMessageCount(t, ctx, st, "message_events", 1)

	writeSimpleCacheEntry(t, dir, "kk000002_0", "channels/1554737166196678900", `{
			"id":"1554737166196678900",
			"type":0,
			"guild_id":"1512354544628011068",
			"name":"later-parent"
		}`)

	third, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(2 * time.Minute) }})
	require.NoError(t, err)
	require.Positive(t, third.Checkpoints)
	requireMessageCount(t, ctx, st, "message_events", 1)

	byID := threadChannels(t, ctx, st)
	resolved, ok := byID["1582000000000000099"]
	require.True(t, ok)
	require.Equal(t, "thread_private", resolved.Kind)
	require.Equal(t, "1554737166196678900", resolved.ParentID)
	require.Equal(t, "1554737166196678900", resolved.ThreadParentID)

	fourth, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(3 * time.Minute) }})
	require.NoError(t, err)
	require.Zero(t, fourth.FilesScanned)
	require.Equal(t, 2, fourth.FilesUnchanged)
	requireMessageCount(t, ctx, st, "message_events", 1)
}

func TestImportUpgradePreservesV3PendingRouteLessCacheFile(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	cacheDir := filepath.Join(dir, "Cache", "Cache_Data")
	require.NoError(t, os.MkdirAll(cacheDir, 0o755))
	rel := "Cache/Cache_Data/ll000001_0"
	cachePath := filepath.Join(dir, rel)
	require.NoError(t, os.WriteFile(cachePath, []byte(`{
		"id":"1582100000000000001",
		"channel_id":"1554737166196678901",
		"type":0,
		"content":"routeless pending message from v023 full-cache",
		"timestamp":"2026-12-12T11:00:00Z",
		"author":{"id":"1023754109045702747","username":"alice"}
	}`), 0o600))
	info, err := os.Stat(cachePath)
	require.NoError(t, err)

	v3Index := bytesf(`{"%s":{"size":%d,"mod_unix_ns":%d,"status":"skipped","pending_ids":"1582100000000000001"}}`, rel, info.Size(), info.ModTime().UnixNano())
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, string(v3Index)))

	stillPending, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 1, stillPending.FilesScanned)
	require.Zero(t, stillPending.CacheFilesFastSkipped)
	require.Equal(t, 1, stillPending.SkippedMessages)
	// Even without message progress, persist the completed v3 metadata recheck.
	require.Equal(t, 1, stillPending.Checkpoints)
	again, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	require.Zero(t, again.Checkpoints)
	requireMessageCount(t, ctx, st, "message_events", 0)

	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:      "1554737166196678901",
		GuildID: "1512354544628011068",
		Kind:    "text",
		Name:    "known-after-upgrade",
		RawJSON: `{"id":"1554737166196678901","guild_id":"1512354544628011068","type":0,"name":"known-after-upgrade"}`,
	}))

	resolved, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)
	require.Equal(t, 1, resolved.FilesScanned)
	require.Zero(t, resolved.CacheFilesFastSkipped)
	require.Equal(t, 1, resolved.Messages)
	require.Zero(t, resolved.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 1)
	requireMessageCount(t, ctx, st, "message_events", 1)

	v4Raw, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	require.NoError(t, err)
	require.Contains(t, v4Raw, `"status":"imported"`)
	require.NotContains(t, v4Raw, `"pending_ids"`)

	idle, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(2 * time.Minute) }})
	require.NoError(t, err)
	require.Zero(t, idle.FilesScanned)
	require.Equal(t, 1, idle.FilesUnchanged)
	requireMessageCount(t, ctx, st, "message_events", 1)
}

func TestImportDoesNotRewriteResolvedHintsInLaterCacheBatches(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "mm0000_0", "channels/1554737166196678656/messages?limit=28", `[{
			"id":"1582200000000000001",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":18,
			"content":"batch-one-hint-thread",
			"timestamp":"2026-12-12T12:00:00Z",
			"author":{"id":"1023754109045702747","username":"alice"},
			"message_reference":{"type":0,"channel_id":"1582200000000000099","guild_id":"1512354544628011068"}
		}]`)
	for i := 1; i < checkpointEveryFiles; i++ {
		writeSimpleCacheEntry(t, dir, string(bytesf("mm%04d_0", i)), "channels/1554737166196678656/messages?limit=28", `[]`)
	}
	writeSimpleCacheEntry(t, dir, string(bytesf("mm%04d_0", checkpointEveryFiles)), "channels/1554737166196678656/messages?limit=28", `[{
			"id":"1582200000000000002",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"batch-two-message",
			"timestamp":"2026-12-12T12:05:00Z",
			"author":{"id":"1023754109045702747","username":"alice"}
		}]`)

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 2, stats.Checkpoints)
	require.Equal(t, 2, stats.Messages)

	var observations int
	require.NoError(t, st.DB().QueryRowContext(ctx,
		`select count(*) from entity_observations where table_name = 'channels' and row_key = json_array('1582200000000000099')`).Scan(&observations))
	require.Equal(t, 1, observations)
}

func TestImportMixedPendingMessageAndPendingChannel(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "nn000001_0", "channels/1554737166196678656/messages?limit=28", `[
			{
				"id":"1582300000000000001",
				"channel_id":"1554737166196678656",
				"guild_id":"1512354544628011068",
				"type":0,
				"content":"known message in mixed file",
				"timestamp":"2026-12-12T13:00:00Z",
				"author":{"id":"1023754109045702747","username":"alice"},
				"thread":{
					"id":"1582300000000000099",
					"type":12,
					"parent_id":"1554737166196678902",
					"name":"still-pending-thread"
				}
			},
			{
				"id":"1582300000000000002",
				"channel_id":"1554737166196678903",
				"type":0,
				"content":"initially unresolved message",
				"timestamp":"2026-12-12T13:01:00Z",
				"author":{"id":"1023754109045702747","username":"alice"}
			}
		]`)

	first, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 1, first.Messages)
	require.Equal(t, 1, first.SkippedMessages)
	requireMessageCount(t, ctx, st, "message_events", 0)

	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:      "1554737166196678903",
		GuildID: "1512354544628011068",
		Kind:    "text",
		Name:    "resolved-msg-channel",
		RawJSON: `{"id":"1554737166196678903","guild_id":"1512354544628011068","type":0,"name":"resolved-msg-channel"}`,
	}))

	second, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)
	require.Equal(t, 2, second.Messages)
	require.Zero(t, second.SkippedMessages)
	requireMessageCount(t, ctx, st, "messages", 2)
	requireMessageCount(t, ctx, st, "message_events", 2)

	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{
		ID:      "1554737166196678902",
		GuildID: "1512354544628011068",
		Kind:    "text",
		Name:    "resolved-thread-parent",
		RawJSON: `{"id":"1554737166196678902","guild_id":"1512354544628011068","type":0,"name":"resolved-thread-parent"}`,
	}))

	third, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(2 * time.Minute) }})
	require.NoError(t, err)
	require.Positive(t, third.Checkpoints)
	requireMessageCount(t, ctx, st, "message_events", 2)

	byID := threadChannels(t, ctx, st)
	require.Equal(t, "1554737166196678902", byID["1582300000000000099"].ThreadParentID)

	fourth, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(3 * time.Minute) }})
	require.NoError(t, err)
	require.Zero(t, fourth.FilesScanned)
	require.Equal(t, 1, fourth.FilesUnchanged)
	requireMessageCount(t, ctx, st, "message_events", 2)
}

func TestImportPreservesDesktopChannelRawJSONAndResolvesViaMessageGuildID(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "oo000001_0", "channels/1582400000000000001", `{
			"id":"1582400000000000001",
			"type":12,
			"parent_id":"1554737166196678904",
			"name":"guildless-resolved-by-message"
		}`)
	writeSimpleCacheEntry(t, dir, "oo000002_0", "channels/1582400000000000001/messages?limit=28", `[{
			"id":"1582400000000000011",
			"channel_id":"1582400000000000001",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"message carrying guild_id directly",
			"timestamp":"2026-12-12T14:00:00Z",
			"author":{"id":"1023754109045702747","username":"alice"}
		}]`)

	_, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	byID := threadChannels(t, ctx, st)
	ch := byID["1582400000000000001"]
	require.Equal(t, "thread_private", ch.Kind)
	require.True(t, ch.IsPrivateThread)
	require.Equal(t, "1554737166196678904", ch.ParentID)
	require.Equal(t, "1554737166196678904", ch.ThreadParentID)

	writeSimpleCacheEntry(t, dir, "oo000003_0", "channels/1582400000000000001/messages?limit=28", `[{
			"id":"1582400000000000012",
			"channel_id":"1582400000000000001",
			"type":0,
			"content":"followup reply after channel already stored",
			"timestamp":"2026-12-12T14:01:00Z",
			"author":{"id":"1023754109045702747","username":"alice"}
		}]`)

	_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)

	var rawJSON string
	require.NoError(t, st.DB().QueryRowContext(ctx, `select raw_json from channels where id = '1582400000000000001'`).Scan(&rawJSON))
	require.Contains(t, rawJSON, `"source":"discord_desktop"`)
	require.Contains(t, rawJSON, `"parent_id":"1554737166196678904"`)
}

func TestPartialFileRestoresNewestMissingMessage(t *testing.T) {
	ctx, st, dir := replayStore(t)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "general", RawJSON: "{}"}))
	replayCacheEntry(t, dir, "partial.json", replayPayload(t, replayChannel, "latest", "2026-05-11T00:00:00Z")+"\n"+`{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	_, err = st.DB().ExecContext(ctx, "delete from messages where id=?", replayMessage)
	require.NoError(t, err)
	replayCacheEntry(t, dir, "fresh.json", replayPayload(t, replayChannel, "older", ""))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	var content string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages where id=?", replayMessage).Scan(&content))
	require.Equal(t, "latest", content)
}

func TestPartialFileRecoversRemovedChannel(t *testing.T) {
	ctx, st, dir := replayStore(t)
	opts := Options{Path: dir, FullCache: true}
	replayCacheEntry(t, dir, "a.json", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"first"},
		{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}]`)
	_, err := Import(ctx, st, opts)
	require.NoError(t, err)
	_, err = st.DB().ExecContext(ctx, "delete from messages; delete from channels")
	require.NoError(t, err)
	_, err = Import(ctx, st, opts)
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "messages", 1)
	requireMessageCount(t, ctx, st, "channels", 1)
}

func TestRecheckGuildlessCopyPreservesNewerName(t *testing.T) {
	ctx, st, dir := replayStore(t)
	replayCacheEntry(t, dir, "old.json", `{"id":"111111111111111121","type":11,"name":"old"}`)
	_, err := Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	legacy, err := st.GetSyncState(ctx, wiretapFileIndexScope)
	require.NoError(t, err)
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, legacy))
	require.NoError(t, st.DeleteSyncState(ctx, wiretapFileIndexScope))
	require.NoError(t, st.UpsertCachedChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Name: "current", Kind: "thread_public", RawJSON: `{"source":"discord_desktop","type":11,"name":"current"}`}))
	_, err = Import(ctx, st, Options{Path: dir})
	require.NoError(t, err)
	row, ok, err := st.ChannelByID(ctx, replayChannel)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "current", row.Name)
}

func TestPartialFileCannotRevertRenamedChannel(t *testing.T) {
	for _, full := range []bool{false, true} {
		ctx, st, dir := replayStore(t)
		opts := Options{Path: dir, FullCache: full}
		replayCacheEntry(t, dir, "a.json", `[
			{"id":"111111111111111121","guild_id":"999999999999999996","type":0,"name":"old"},
			{"id":"111111111111111122","type":11,"parent_id":"111111111111111123","name":"pending"}]`)
		_, err := Import(ctx, st, opts)
		require.NoError(t, err)
		replayCacheEntry(t, dir, "b.json", `{"id":"111111111111111121","guild_id":"999999999999999996","type":0,"name":"new"}`)
		_, err = Import(ctx, st, opts)
		require.NoError(t, err)
		replayCacheEntry(t, dir, "c.json", `{"id":"111111111111111124","guild_id":"999999999999999996","type":0,"name":"other"}`)
		_, err = Import(ctx, st, opts)
		require.NoError(t, err)
		row, ok, err := st.ChannelByID(ctx, replayChannel)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "new", row.Name)
		legacy, err := st.GetSyncState(ctx, wiretapFileIndexScope)
		require.NoError(t, err)
		require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, legacy))
		require.NoError(t, st.DeleteSyncState(ctx, wiretapFileIndexScope))
		require.NoError(t, os.Remove(filepath.Join(dir, "b.json")))
		_, err = Import(ctx, st, opts)
		require.NoError(t, err)
		row, ok, err = st.ChannelByID(ctx, replayChannel)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "new", row.Name)
	}
}

func TestFullCacheRetriesPreviouslyExcludedMessage(t *testing.T) {
	for _, existing := range []bool{false, true} {
		checkReadmittedMessage(t, existing)
	}
}

func checkReadmittedMessage(t *testing.T, existing bool) {
	t.Helper()
	ctx, st, dir := replayStore(t)
	channel := store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Name: "general", Kind: "text", RawJSON: "{}"}
	require.NoError(t, st.UpsertChannel(ctx, channel))
	if existing {
		require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{
			ID: replayMessage, ChannelID: replayChannel, GuildID: replayGuild, CreatedAt: "2026-04-23T18:20:43Z",
			Content: "prior", NormalizedContent: "prior", RawJSON: "{}",
		}))
	}
	require.NoError(t, st.MarkChannelDeleted(ctx, replayGuild, replayChannel, "discord-gateway"))
	replayCacheEntry(t, dir, "a.json", `[
		{"id":"333333333333333346","channel_id":"111111111111111121","guild_id":"999999999999999996","content":"restored edit","edited_timestamp":"2026-05-01T00:00:00Z"},
		{"id":"333333333333333347","channel_id":"111111111111111122","content":"pending"}]`)
	opts := Options{Path: dir, FullCache: true}
	_, err := Import(ctx, st, opts)
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 0)
	require.NoError(t, st.UpsertChannel(ctx, channel))
	stats, err := Import(ctx, st, opts)
	require.NoError(t, err)
	require.Zero(t, stats.Checkpoints)
	requireMessageCount(t, ctx, st, "messages", 1)
	var text string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select content from messages where id=?", replayMessage).Scan(&text))
	require.Equal(t, "restored edit", text)
	requireMessageCount(t, ctx, st, "message_events", 1)
}

func TestFullCacheUnchangedPendingChannelRetryDoesNotAdvanceFeed(t *testing.T) {
	ctx, st, dir := replayStore(t)
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(t, dir, "pp000001_0", "channels/1554737166196678656/messages?limit=28", `[{
			"id":"1582500000000000001",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"full-cache message with pending thread",
			"timestamp":"2026-12-12T15:00:00Z",
			"author":{"id":"1023754109045702747","username":"alice"},
			"thread":{
				"id":"1582500000000000099",
				"type":12,
				"parent_id":"1554737166196678905",
				"name":"pending-full-cache-thread"
			}
		}]`)

	_, err := Import(ctx, st, Options{Path: dir, FullCache: true, Now: func() time.Time { return now }})
	require.NoError(t, err)
	requireMessageCount(t, ctx, st, "message_events", 1)

	marks := func() [3]int64 {
		var m [3]int64
		require.NoError(t, st.DB().QueryRowContext(ctx, `select
			coalesce((select seq from sqlite_sequence where name='entity_observations'),0),
			coalesce((select seq from sqlite_sequence where name='entity_check_history'),0),
			coalesce((select seq from sqlite_sequence where name='change_log'),0)`).Scan(&m[0], &m[1], &m[2]))
		return m
	}
	afterFirst := marks()

	second, err := Import(ctx, st, Options{Path: dir, FullCache: true, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)
	require.Zero(t, second.Checkpoints)
	require.Equal(t, afterFirst, marks())
	require.NoError(t, st.UpsertMessage(ctx, store.MessageRecord{
		ID: "1582500000000000001", ChannelID: "1554737166196678656", GuildID: "1512354544628011068", Content: "richer projection", NormalizedContent: "richer projection", CreatedAt: "2026-12-12T15:00:00Z", RawJSON: "{}",
	}))
	count := func() int {
		var n int
		require.NoError(t, st.DB().QueryRowContext(ctx, "select count(*) from entity_observations where table_name='messages'").Scan(&n))
		return n
	}
	before := count()
	replayCacheEntry(t, dir, "new.json", `{"id":"111111111111111121","guild_id":"999999999999999996","name":"new","type":0}`)
	_, err = Import(ctx, st, Options{Path: dir, FullCache: true})
	require.NoError(t, err)
	require.Equal(t, before, count())
	var content string
	require.NoError(t, st.DB().QueryRowContext(ctx, "select normalized_content from messages where id='1582500000000000001'").Scan(&content))
	require.Equal(t, "richer projection", content)
}
