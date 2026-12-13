package discorddesktop

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/openclaw/discrawl/internal/store"
)

func gzipBytes(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write([]byte(body))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func writeSimpleCacheEntry(t *testing.T, dir, name, url, body string) {
	t.Helper()
	cacheDir := filepath.Join(dir, "Cache", "Cache_Data")
	require.NoError(t, os.MkdirAll(cacheDir, 0o755))
	var payload bytes.Buffer
	payload.Write([]byte{0x30, 0x5c, 0x72, 0xa7, 0, 0, 0, 0})
	payload.WriteString("1/0/")
	payload.WriteString(url)
	payload.Write(gzipBytes(t, body))
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, name), payload.Bytes(), 0o600))
}

func TestImportPreservesThreadAncestryAndMetadata(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"aa000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[{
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
		}]`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"aa000002_0",
		"https://discord.com/api/v9/channels/1580838752727728139/messages?limit=14",
		`[{
			"id":"1580878019659300949",
			"channel_id":"1580838752727728139",
			"type":0,
			"content":"reply inside thread",
			"timestamp":"2026-12-11T09:24:51.180000+00:00",
			"author":{"id":"637198570566451201","username":"bob"}
		}]`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"aa000003_0",
		"https://discord.com/api/v9/channels/1580999999999999999",
		`{
			"id":"1580999999999999999",
			"type":12,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"private-review"
		}`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 2, stats.Messages)

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}

	pub, ok := byID["1580838752727728139"]
	require.True(t, ok)
	require.Equal(t, "thread_public", pub.Kind)
	require.Equal(t, "1554737166196678656", pub.ParentID)
	require.Equal(t, "1554737166196678656", pub.ThreadParentID)
	require.True(t, pub.IsArchived)
	require.True(t, pub.IsLocked)
	require.False(t, pub.IsPrivateThread)
	require.Equal(t, time.Date(2026, 12, 12, 1, 2, 3, 0, time.UTC), pub.ArchiveTimestamp)

	priv, ok := byID["1580999999999999999"]
	require.True(t, ok)
	require.Equal(t, "thread_private", priv.Kind)
	require.Equal(t, "1554737166196678656", priv.ParentID)
	require.Equal(t, "1554737166196678656", priv.ThreadParentID)
	require.True(t, priv.IsPrivateThread)
}

func TestImportScansThreadSearchAndChannelMetaCacheRoutes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"bb000001_0",
		"https://discord.com/api/v9/channels/1485392832154832906/threads/search?archived=false",
		`{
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
		}`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"bb000002_0",
		"https://discord.com/api/v9/channels/1485392832154832906",
		`{
			"id":"1485392832154832906",
			"type":15,
			"guild_id":"1512354544628011068",
			"parent_id":"1512354545685233827",
			"name":"ideas-forum"
		}`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"bb000003_0",
		"https://discord.com/api/v9/guilds/1512354544628011068/messages/search?content=roadmap",
		`{
			"messages":[[{
				"id":"1581000000000000002",
				"channel_id":"1581000000000000001",
				"type":0,
				"content":"roadmap follow-up from search cache",
				"timestamp":"2026-12-12T03:00:00Z",
				"author":{"id":"637198570566451201","username":"bob"}
			}]]
		}`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 2, stats.Messages)
	require.Zero(t, stats.SkippedMessages)

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}

	require.Equal(t, "ideas-forum", byID["1485392832154832906"].Name)
	require.Equal(t, "forum", byID["1485392832154832906"].Kind)
	require.Equal(t, "1512354545685233827", byID["1485392832154832906"].ParentID)
	require.Empty(t, byID["1485392832154832906"].ThreadParentID)

	require.Equal(t, "forum-topic", byID["1581000000000000001"].Name)
	require.Equal(t, "1485392832154832906", byID["1581000000000000001"].ParentID)
	require.Equal(t, "1485392832154832906", byID["1581000000000000001"].ThreadParentID)
}

func TestImportInfersThreadParentFromThreadCreatedAndStarterMessages(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"cc000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[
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
		]`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"cc000002_0",
		"https://discord.com/api/v9/channels/1581154982059712543/messages?limit=14",
		`[{
			"id":"1581156000000000001",
			"channel_id":"1581154982059712543",
			"type":0,
			"content":"reply resolved via type 18 thread_created reference",
			"timestamp":"2026-12-12T03:55:00Z",
			"author":{"id":"637198570566451201","username":"bob"}
		}]`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 3, stats.Messages)
	require.Zero(t, stats.SkippedMessages)

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}

	viaType18, ok := byID["1581154982059712543"]
	require.True(t, ok)
	require.Equal(t, "thread_public", viaType18.Kind)
	require.Equal(t, "benefit-review", viaType18.Name)
	require.Equal(t, "1554737166196678656", viaType18.ParentID)
	require.Equal(t, "1554737166196678656", viaType18.ThreadParentID)

	viaStarter, ok := byID["1581154982059712540"]
	require.True(t, ok)
	require.Equal(t, "1554737166196678656", viaStarter.ParentID)
	require.Equal(t, "1554737166196678656", viaStarter.ThreadParentID)
}

func TestImportPreservesRicherChannelRecordAcrossDuplicateObjects(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"dd000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[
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
		]`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}

	thread := byID["1581200000000000001"]
	require.Equal(t, "full-thread-name", thread.Name)
	require.Equal(t, "1554737166196678656", thread.ParentID)
	require.Equal(t, "1554737166196678656", thread.ThreadParentID)
}

func TestImportBackfillsMissingThreadParentWithoutClobberingBotSync(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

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

	writeSimpleCacheEntry(
		t,
		dir,
		"ee000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[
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
		]`,
	)

	_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}

	require.Equal(t, "1554737166196678656", byID["1581300000000000001"].ParentID)
	require.Equal(t, "1554737166196678656", byID["1581300000000000001"].ThreadParentID)
	require.Equal(t, "1554737166196678999", byID["1581300000000000002"].ParentID)
	require.Equal(t, "1554737166196678999", byID["1581300000000000002"].ThreadParentID)
}
