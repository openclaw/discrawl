package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// A Desktop cache import writes sparse channel records (id, guild, kind,
// name). It must not erase thread metadata that bot sync stored.
func TestCachedChannelKeepsStoredThreadMetadata(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()

	require.NoError(t, s.UpsertChannel(ctx, ChannelRecord{
		ID: "t1", GuildID: "g1", ParentID: "f1", ThreadParentID: "f1", Kind: "thread_public", Name: "release-thread",
		Topic: "release notes", Position: 4, IsNSFW: true, IsArchived: true, IsLocked: true, ArchiveTimestamp: "2026-05-01T00:00:00Z",
		RawJSON: `{"id":"t1","name":"release-thread","type":11,"parent_id":"f1","applied_tags":["777"],"thread_metadata":{"archived":true,"locked":true,"archive_timestamp":"2026-05-01T00:00:00.000Z"}}`,
	}))
	require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{
		ID: "t1", GuildID: "g1", Kind: "thread_public", Name: "old-name",
		RawJSON: `{"id":"t1","guild_id":"g1","name":"old-name","type":11,"source":"discord_desktop"}`,
	}))

	rows, err := s.Channels(ctx, "g1")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	row := rows[0]
	require.Equal(t, "release-thread", row.Name)
	require.Equal(t, "f1", row.ParentID)
	require.Equal(t, "f1", row.ThreadParentID)
	require.Equal(t, "release notes", row.Topic)
	require.True(t, row.IsArchived)
	require.True(t, row.IsLocked)
	require.True(t, row.IsNSFW)
	require.Equal(t, 4, row.Position)
	require.False(t, row.ArchiveTimestamp.IsZero())
	_, raw, err := s.ReadOnlyQuery(ctx, "select json_extract(raw_json, '$.applied_tags[0]'), json_extract(raw_json, '$.thread_metadata.archived') from channels where id = 't1'")
	require.NoError(t, err)
	require.Equal(t, []string{"777", "1"}, raw[0])
	require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{
		ID: "t1", GuildID: "g1", Kind: "thread_private", IsPrivateThread: true, Name: "stale",
		RawJSON: `{"source":"discord_desktop","type":12}`,
	}))
	require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{
		ID: "t1", GuildID: "other", Kind: "thread_public", RawJSON: `{"source":"discord_desktop"}`,
	}))
	row, found, err := s.ChannelByID(ctx, "t1")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "g1", row.GuildID)
	require.Equal(t, "thread_public", row.Kind)
	require.False(t, row.IsPrivateThread)

	// A later authoritative observation can still clear those values.
	require.NoError(t, s.UpsertChannel(ctx, ChannelRecord{
		ID: "t1", GuildID: "g1", ParentID: "f1", ThreadParentID: "f1", Kind: "thread_public", Name: "release-thread",
		RawJSON: `{"id":"t1","type":11,"parent_id":"f1","thread_metadata":{"archived":false,"locked":false}}`,
	}))
	rows, err = s.Channels(ctx, "g1")
	require.NoError(t, err)
	require.False(t, rows[0].IsArchived)
	require.False(t, rows[0].IsLocked)
	require.False(t, rows[0].IsNSFW)
	require.Zero(t, rows[0].Position)
}

func TestCachedDMCorrectionIsAtomic(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	channel := ChannelRecord{ID: "c", GuildID: "g", Name: "old", Kind: "text", RawJSON: `{"source":"discord_desktop"}`}
	require.NoError(t, s.UpsertCachedChannel(ctx, channel))
	require.NoError(t, s.UpsertMessage(ctx, MessageRecord{ID: "12345", GuildID: "g", ChannelID: "c", CreatedAt: "2026-04-23T18:20:43Z", Content: "hello", NormalizedContent: "hello", RawJSON: `{"source":"discord_desktop"}`}))
	guild, err := s.CachedChannelGuild(ctx, "c")
	require.NoError(t, err)
	require.Empty(t, guild)
	decision, err := s.CachedDMRoute(ctx, "c")
	require.NoError(t, err)
	require.Equal(t, DMRouteStatus{Allowed: true, Repair: true}, decision)
	channel.GuildID, channel.Kind, channel.Name = DirectMessageGuildID, "dm", "chat"
	_, err = s.DB().ExecContext(ctx, `create trigger reject_move before update of guild_id on channels begin select raise(abort,'stop move'); end`)
	require.NoError(t, err)
	require.ErrorContains(t, s.UpsertCachedChannel(ctx, channel), "stop move")
	check := func(want string) {
		t.Helper()
		for _, table := range []string{"channels", "messages", "message_fts"} {
			var got string
			require.NoError(t, s.DB().QueryRowContext(ctx, "select guild_id from "+table).Scan(&got))
			require.Equal(t, want, got, table)
		}
	}
	check("g")
	_, err = s.DB().ExecContext(ctx, "drop trigger reject_move")
	require.NoError(t, err)
	require.NoError(t, s.UpsertCachedChannel(ctx, channel))
	check(DirectMessageGuildID)
	decision, err = s.CachedDMRoute(ctx, "c")
	require.NoError(t, err)
	require.Equal(t, DMRouteStatus{Allowed: true}, decision)
}

func TestCachedDMRouteChecksRetainedEvents(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	for _, kind := range []string{"wiretap", "MESSAGE_CREATE"} {
		_, err := s.DB().ExecContext(ctx, `insert into message_events(guild_id,channel_id,message_id,event_type,event_at,payload_json) values('g',?,'12345',?,'2026-12-11T00:00:00Z','{}')`, kind, kind)
		require.NoError(t, err)
		decision, err := s.CachedDMRoute(ctx, kind)
		require.NoError(t, err)
		desktop := kind == "wiretap"
		require.Equal(t, DMRouteStatus{Allowed: desktop, Repair: desktop}, decision)
		require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{ID: kind, GuildID: DirectMessageGuildID, Kind: "dm", RawJSON: `{"source":"discord_desktop"}`}))
		var scope string
		require.NoError(t, s.DB().QueryRowContext(ctx, "select guild_id from message_events where channel_id=?", kind).Scan(&scope))
		if desktop {
			require.Equal(t, DirectMessageGuildID, scope)
		} else {
			require.Equal(t, "g", scope)
			// Older imports could replace the catalog without moving provider events.
			require.NoError(t, s.UpsertChannel(ctx, ChannelRecord{ID: kind, GuildID: DirectMessageGuildID, Kind: "dm", RawJSON: `{"source":"discord_desktop"}`}))
			decision, err = s.CachedDMRoute(ctx, kind)
			require.NoError(t, err)
			require.False(t, decision.Repair)
			require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{ID: kind, GuildID: DirectMessageGuildID, Kind: "dm", RawJSON: `{"source":"discord_desktop"}`}))
			require.NoError(t, s.DB().QueryRowContext(ctx, "select guild_id from message_events where channel_id=?", kind).Scan(&scope))
			require.Equal(t, "g", scope)
		}
	}
}

func TestCachedThreadParentMustMatchGuild(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	require.NoError(t, s.UpsertGuild(ctx, GuildRecord{ID: "g", Name: "Provider", Icon: "logo", RawJSON: "{}"}))
	require.NoError(t, s.UpsertCachedGuild(ctx, GuildRecord{ID: "g", Name: "placeholder", RawJSON: "{}"}))
	_, rows, err := s.ReadOnlyQuery(ctx, "select name,icon from guilds where id='g'")
	require.NoError(t, err)
	require.Equal(t, []string{"Provider", "logo"}, rows[0])
	child := ChannelRecord{ID: "12345", GuildID: "g", Kind: "thread_public", ParentID: "p", ThreadParentID: "p", RawJSON: `{"source":"discord_desktop","type":11,"parent_id":"p"}`}
	require.NoError(t, s.UpsertCachedChannel(ctx, child))
	require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{ID: "p", GuildID: "other", Kind: "text", RawJSON: `{"source":"discord_desktop","type":0}`}))
	row, found, err := s.ChannelByID(ctx, child.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, row.ParentID)
	require.Empty(t, row.ThreadParentID)
	require.NoError(t, s.UpsertMessage(ctx, MessageRecord{ID: child.ID, GuildID: "other", ChannelID: "p", CreatedAt: "2026-04-23T18:20:43Z", Content: "starter", RawJSON: "{}"}))
	guild, parent, err := CachedThreadStarter(ctx, s.DB(), child.ID)
	require.NoError(t, err)
	require.Equal(t, "other", guild)
	require.Equal(t, "p", parent)
	require.NoError(t, s.UpsertCachedChannel(ctx, child))
	row, found, err = s.ChannelByID(ctx, child.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, row.ParentID)
}

func TestCachedRenamePreservesCanonicalMessageGuild(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	channel := ChannelRecord{ID: "c", GuildID: "current", Kind: "text", Name: "old", RawJSON: `{"source":"discord_desktop"}`}
	require.NoError(t, s.UpsertCachedChannel(ctx, channel))
	require.NoError(t, s.UpsertMessage(ctx, MessageRecord{ID: "12345", GuildID: "prior", ChannelID: "c", ChannelName: "old", Content: "text", NormalizedContent: "text", CreatedAt: "2026-04-23T18:20:43Z", RawJSON: "{}"}))
	channel.Name = "renamed"
	require.NoError(t, s.UpsertCachedChannel(ctx, channel))
	var guild, name string
	require.NoError(t, s.DB().QueryRowContext(ctx, "select guild_id,channel_name from message_fts where rowid=12345").Scan(&guild, &name))
	require.Equal(t, "prior", guild)
	require.Equal(t, "renamed", name)
}

func TestLateParentOnlyDetachesDesktopAncestry(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	for _, id := range []string{"cached", "provider"} {
		ch := ChannelRecord{ID: id, GuildID: "g", Kind: "thread_public", Name: "topic", RawJSON: `{"type":11,"name":"topic"}`}
		require.NoError(t, s.UpsertChannel(ctx, ch))
		ch.ParentID, ch.ThreadParentID = "p", "p"
		ch.RawJSON = `{"source":"discord_desktop","type":11,"parent_id":"p"}`
		require.NoError(t, s.UpsertCachedChannel(ctx, ch))
		row, ok, err := s.ChannelByID(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "p", row.ParentID)
		if id == "provider" {
			ch.RawJSON = `{"type":11,"name":"topic","parent_id":"p"}`
			require.NoError(t, s.UpsertChannel(ctx, ch))
		}
	}
	require.NoError(t, s.UpsertChannel(ctx, ChannelRecord{ID: "p", GuildID: "other", Kind: "text", Name: "another", RawJSON: "{}"}))
	for id, want := range map[string]string{"cached": "", "provider": "p"} {
		row, ok, err := s.ChannelByID(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, want, row.ParentID)
		require.Equal(t, want, row.ThreadParentID)
		var parent string
		require.NoError(t, s.DB().QueryRowContext(ctx, `select coalesce(json_extract(raw_json,'$.parent_id'),'') from channels where id=?`, id).Scan(&parent))
		require.Equal(t, want, parent)
	}
}

func TestCachedRefreshRetainsProviderParentWithStaleGuild(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{ID: "p", GuildID: "stale", Kind: "text", RawJSON: `{"source":"discord_desktop"}`}))
	require.NoError(t, s.UpsertChannel(ctx, ChannelRecord{ID: "t", GuildID: "owner", ParentID: "p", ThreadParentID: "p", Kind: "thread_public", RawJSON: `{"parent_id":"p","type":11}`}))
	require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{ID: "t", GuildID: "owner", Kind: "thread_public", RawJSON: `{"source":"discord_desktop"}`}))
	row, ok, err := s.ChannelByID(ctx, "t")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "p", row.ParentID)
	require.Equal(t, "p", row.ThreadParentID)
}

func TestDesktopCannotRestoreClearedCategory(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()
	ch := ChannelRecord{ID: "c", GuildID: "g", Kind: "text", Name: "notes", RawJSON: `{"id":"c","type":0,"parent_id":null}`}
	require.NoError(t, s.UpsertChannel(ctx, ch))
	ch.ParentID = "old"
	ch.RawJSON = `{"id":"c","type":0,"parent_id":"old","source":"discord_desktop"}`
	require.NoError(t, s.UpsertCachedChannel(ctx, ch))
	row, found, err := s.ChannelByID(ctx, "c")
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, row.ParentID)
}

// A channel known only from the Desktop cache keeps refreshing from it.
func TestCachedChannelRefreshesDesktopOwnedPayload(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	s := openTestStore(t, ctx)
	defer func() { _ = s.Close() }()

	for _, name := range []string{"old-name", "new-name"} {
		require.NoError(t, s.UpsertCachedChannel(ctx, ChannelRecord{
			ID: "c1", GuildID: "g1", Kind: "text", Name: name,
			RawJSON: `{"id":"c1","guild_id":"g1","name":"` + name + `","type":0,"source":"discord_desktop"}`,
		}))
	}
	_, rows, err := s.ReadOnlyQuery(ctx, "select name, json_extract(raw_json, '$.name'), json_extract(raw_json, '$.source') from channels where id = 'c1'")
	require.NoError(t, err)
	require.Equal(t, []string{"new-name", "new-name", "discord_desktop"}, rows[0])
}
