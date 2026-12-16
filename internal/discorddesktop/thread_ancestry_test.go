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

func TestImportHintsDoNotOverwriteExplicitThreadMetadata(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"ff000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[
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
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	t.Run("same run reverse order", func(t *testing.T) {
		dir := t.TempDir()
		writeSimpleCacheEntry(
			t,
			dir,
			"00000001_0",
			"https://discord.com/api/v9/channels/1581500000000000001",
			`{
				"id":"1581500000000000001",
				"type":12,
				"parent_id":"1554737166196678656",
				"name":"guildless-thread-first"
			}`,
		)
		writeSimpleCacheEntry(
			t,
			dir,
			"zzzzzzzz_0",
			"https://discord.com/api/v9/channels/1554737166196678656",
			`{
				"id":"1554737166196678656",
				"type":0,
				"guild_id":"1512354544628011068",
				"name":"parent-channel-later"
			}`,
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

		thread, ok := byID["1581500000000000001"]
		require.True(t, ok)
		require.Equal(t, "thread_private", thread.Kind)
		require.Equal(t, "guildless-thread-first", thread.Name)
		require.Equal(t, "1554737166196678656", thread.ParentID)
		require.Equal(t, "1554737166196678656", thread.ThreadParentID)
	})

	t.Run("across separate imports when parent arrives later", func(t *testing.T) {
		dir := t.TempDir()
		writeSimpleCacheEntry(
			t,
			dir,
			"00000001_0",
			"https://discord.com/api/v9/channels/1581500000000000002",
			`{
				"id":"1581500000000000002",
				"type":11,
				"parent_id":"1554737166196678656",
				"name":"arrives-before-parent-run"
			}`,
		)

		st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
		require.NoError(t, err)
		defer func() { _ = st.Close() }()

		_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
		require.NoError(t, err)

		writeSimpleCacheEntry(
			t,
			dir,
			"00000002_0",
			"https://discord.com/api/v9/channels/1554737166196678656",
			`{
				"id":"1554737166196678656",
				"type":0,
				"guild_id":"1512354544628011068",
				"name":"parent-arrives-run-2"
			}`,
		)

		_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
		require.NoError(t, err)

		channels, err := st.Channels(ctx, "1512354544628011068")
		require.NoError(t, err)
		byID := map[string]store.ChannelRow{}
		for _, ch := range channels {
			byID[ch.ID] = ch
		}

		thread, ok := byID["1581500000000000002"]
		require.True(t, ok)
		require.Equal(t, "thread_public", thread.Kind)
		require.Equal(t, "arrives-before-parent-run", thread.Name)
		require.Equal(t, "1554737166196678656", thread.ParentID)
		require.Equal(t, "1554737166196678656", thread.ThreadParentID)
	})
}

func TestImportKeepsPartialStoredThreadAncestryConsistent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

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

	writeSimpleCacheEntry(
		t,
		dir,
		"gg000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[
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

	require.Equal(t, "1554737166196678999", byID["1581600000000000001"].ParentID)
	require.Equal(t, "1554737166196678999", byID["1581600000000000001"].ThreadParentID)
	require.Equal(t, "1554737166196678998", byID["1581600000000000002"].ParentID)
	require.Equal(t, "1554737166196678998", byID["1581600000000000002"].ThreadParentID)
}

func TestImportUpgradesV3CheckpointAndBackfillsUnchangedCacheEntries(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"hh000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[{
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
		}]`,
	)

	cachePath := filepath.Join(dir, "Cache", "Cache_Data", "hh000001_0")
	info, err := os.Stat(cachePath)
	require.NoError(t, err)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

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

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}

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
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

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

	writeSimpleCacheEntry(
		t,
		dir,
		"ii000001_0",
		"https://discord.com/api/v9/channels/1581800000000000001",
		`{
			"id":"1581800000000000001",
			"type":11,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"active-bot-thread",
			"thread_metadata":{"archived":true,"locked":true,"archive_timestamp":"2026-12-11T00:00:00Z"}
		}`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"ii000002_0",
		"https://discord.com/api/v9/channels/1581800000000000002",
		`{
			"id":"1581800000000000002",
			"type":11,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"archived-bot-thread"
		}`,
	)

	_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}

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
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"jj000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[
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
	require.Equal(t, "unknown", byID["1581900000000000001"].Kind)
	require.False(t, byID["1581900000000000001"].IsPrivateThread)
	require.Equal(t, "1554737166196678656", byID["1581900000000000001"].ThreadParentID)
	require.Equal(t, "unknown", byID["1581900000000000002"].Kind)

	writeSimpleCacheEntry(
		t,
		dir,
		"jj000002_0",
		"https://discord.com/api/v9/channels/1581900000000000001",
		`{
			"id":"1581900000000000001",
			"type":12,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"renamed-private"
		}`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"jj000003_0",
		"https://discord.com/api/v9/channels/1581900000000000002",
		`{
			"id":"1581900000000000002",
			"type":10,
			"guild_id":"1512354544628011068",
			"parent_id":"1554737166196678656",
			"name":"renamed-announcement"
		}`,
	)

	_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)

	channels, err = st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID = map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}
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
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"kk000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[{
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
		}]`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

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

	writeSimpleCacheEntry(
		t,
		dir,
		"kk000002_0",
		"https://discord.com/api/v9/channels/1554737166196678900",
		`{
			"id":"1554737166196678900",
			"type":0,
			"guild_id":"1512354544628011068",
			"name":"later-parent"
		}`,
	)

	third, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(2 * time.Minute) }})
	require.NoError(t, err)
	require.Positive(t, third.Checkpoints)
	requireMessageCount(t, ctx, st, "message_events", 1)

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}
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
	ctx := context.Background()
	dir := t.TempDir()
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

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	v3Index := bytesf(`{"%s":{"size":%d,"mod_unix_ns":%d,"status":"skipped","pending_ids":"1582100000000000001"}}`, rel, info.Size(), info.ModTime().UnixNano())
	require.NoError(t, st.SetSyncState(ctx, wiretapFileIndexScopeV3, string(v3Index)))

	stillPending, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 1, stillPending.FilesScanned)
	require.Zero(t, stillPending.CacheFilesFastSkipped)
	require.Equal(t, 1, stillPending.SkippedMessages)
	require.Zero(t, stillPending.Checkpoints)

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
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"mm0000_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[{
			"id":"1582200000000000001",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":18,
			"content":"batch-one-hint-thread",
			"timestamp":"2026-12-12T12:00:00Z",
			"author":{"id":"1023754109045702747","username":"alice"},
			"message_reference":{"type":0,"channel_id":"1582200000000000099","guild_id":"1512354544628011068"}
		}]`,
	)
	for i := 1; i < checkpointEveryFiles; i++ {
		writeSimpleCacheEntry(
			t,
			dir,
			string(bytesf("mm%04d_0", i)),
			"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
			`[]`,
		)
	}
	writeSimpleCacheEntry(
		t,
		dir,
		string(bytesf("mm%04d_0", checkpointEveryFiles)),
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[{
			"id":"1582200000000000002",
			"channel_id":"1554737166196678656",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"batch-two-message",
			"timestamp":"2026-12-12T12:05:00Z",
			"author":{"id":"1023754109045702747","username":"alice"}
		}]`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	stats, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now }})
	require.NoError(t, err)
	require.Equal(t, 2, stats.Checkpoints)
	require.Equal(t, 2, stats.Messages)

	var observations int
	require.NoError(t, st.DB().QueryRowContext(ctx,
		`select count(*) from entity_observations where table_name = 'channels' and row_key = json_array('1582200000000000099')`,
	).Scan(&observations))
	require.Equal(t, 1, observations)

	base := newSnapshot()
	lookup := map[string]store.ChannelRecord{}
	totals := newScanTotals()
	var batchStats Stats
	batch1 := newSnapshotWithContext(base)
	recordThreadParentHint(batch1, "1582200000000000099", threadParentHint{
		parentID: "1554737166196678656",
		guildID:  "1512354544628011068",
		name:     "batch-one-hint-thread",
	})
	finalizeSnapshot(batch1, lookup, totals, &batchStats, false)
	require.Contains(t, batch1.channels, "1582200000000000099")
	require.Empty(t, batch1.threadParents)
	mergeSnapshotContext(base, batch1)
	require.Empty(t, base.threadParents)

	batch2 := newSnapshotWithContext(base)
	finalizeSnapshot(batch2, lookup, totals, &batchStats, false)
	require.NotContains(t, batch2.channels, "1582200000000000099")
}

func TestImportMixedPendingMessageAndPendingChannel(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"nn000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[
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
		]`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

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

	channels, err := st.Channels(ctx, "1512354544628011068")
	require.NoError(t, err)
	byID := map[string]store.ChannelRow{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}
	require.Equal(t, "1554737166196678902", byID["1582300000000000099"].ThreadParentID)

	fourth, err := Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(3 * time.Minute) }})
	require.NoError(t, err)
	require.Zero(t, fourth.FilesScanned)
	require.Equal(t, 1, fourth.FilesUnchanged)
	requireMessageCount(t, ctx, st, "message_events", 2)
}

func TestImportPreservesDesktopChannelRawJSONAndResolvesViaMessageGuildID(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"oo000001_0",
		"https://discord.com/api/v9/channels/1582400000000000001",
		`{
			"id":"1582400000000000001",
			"type":12,
			"parent_id":"1554737166196678904",
			"name":"guildless-resolved-by-message"
		}`,
	)
	writeSimpleCacheEntry(
		t,
		dir,
		"oo000002_0",
		"https://discord.com/api/v9/channels/1582400000000000001/messages?limit=28",
		`[{
			"id":"1582400000000000011",
			"channel_id":"1582400000000000001",
			"guild_id":"1512354544628011068",
			"type":0,
			"content":"message carrying guild_id directly",
			"timestamp":"2026-12-12T14:00:00Z",
			"author":{"id":"1023754109045702747","username":"alice"}
		}]`,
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
	ch := byID["1582400000000000001"]
	require.Equal(t, "thread_private", ch.Kind)
	require.True(t, ch.IsPrivateThread)
	require.Equal(t, "1554737166196678904", ch.ParentID)
	require.Equal(t, "1554737166196678904", ch.ThreadParentID)

	writeSimpleCacheEntry(
		t,
		dir,
		"oo000003_0",
		"https://discord.com/api/v9/channels/1582400000000000001/messages?limit=28",
		`[{
			"id":"1582400000000000012",
			"channel_id":"1582400000000000001",
			"type":0,
			"content":"followup reply after channel already stored",
			"timestamp":"2026-12-12T14:01:00Z",
			"author":{"id":"1023754109045702747","username":"alice"}
		}]`,
	)

	_, err = Import(ctx, st, Options{Path: dir, Now: func() time.Time { return now.Add(time.Minute) }})
	require.NoError(t, err)

	var rawJSON string
	require.NoError(t, st.DB().QueryRowContext(ctx, `select raw_json from channels where id = '1582400000000000001'`).Scan(&rawJSON))
	require.Contains(t, rawJSON, `"source":"discord_desktop"`)
	require.Contains(t, rawJSON, `"parent_id":"1554737166196678904"`)
}

func TestFullCacheUnchangedPendingChannelRetryDoesNotAdvanceFeed(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	writeSimpleCacheEntry(
		t,
		dir,
		"pp000001_0",
		"https://discord.com/api/v9/channels/1554737166196678656/messages?limit=28",
		`[{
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
		}]`,
	)

	st, err := store.Open(ctx, filepath.Join(dir, "discrawl.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	_, err = Import(ctx, st, Options{Path: dir, FullCache: true, Now: func() time.Time { return now }})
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
}
