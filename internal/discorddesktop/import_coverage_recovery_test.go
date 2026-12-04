package discorddesktop

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/openclaw/discrawl/internal/store"
)

func TestFullCachePublishesPartialResolutionCoverage(t *testing.T) {
	ctx, st, dir := replayStore(t)
	second := `{"id":"333333333333333347","channel_id":"` + replayUnknownChannel + `","content":"still pending","timestamp":"2026-04-23T18:20:44Z","author":{"id":"222222222222222232","username":"alice"}}`
	replayCacheEntry(t, dir, "Cache/Cache_Data/entry_0", replayPayload(t, replayChannel, "resolved later", "")+"\n"+second)
	opts := Options{Path: dir, FullCache: true}
	stats, err := Import(ctx, st, opts)
	require.NoError(t, err)
	require.Equal(t, 2, stats.SkippedMessages)
	require.NoError(t, st.UpsertChannel(ctx, store.ChannelRecord{ID: replayChannel, GuildID: replayGuild, Kind: "text", Name: "resolved", RawJSON: `{}`}))
	stats, err = Import(ctx, st, opts)
	require.NoError(t, err)
	require.Equal(t, 1, stats.Messages)
	require.Equal(t, 1, stats.SkippedMessages)
	assertSkippedCoverage := func() {
		t.Helper()
		body, err := st.GetSyncState(ctx, "wiretap:last_stats:v1")
		require.NoError(t, err)
		var saved store.WiretapImportStats
		require.NoError(t, json.Unmarshal([]byte(body), &saved))
		require.Equal(t, 1, saved.SkippedMessages)
		require.Equal(t, 1, saved.SkippedChannels)
	}
	assertSkippedCoverage()
	var before int64
	require.NoError(t, st.DB().QueryRowContext(ctx, `select max(seq) from change_log`).Scan(&before))
	_, err = Import(ctx, st, opts)
	require.NoError(t, err)
	assertSkippedCoverage()
	var after int64
	require.NoError(t, st.DB().QueryRowContext(ctx, `select max(seq) from change_log`).Scan(&after))
	require.Equal(t, before, after, "an unchanged partially resolved file must not emit another receipt")
}

func TestPartialCheckpointRecoversUnresolvedCoverage(t *testing.T) {
	ctx, st, dir := replayStore(t)
	known := "https://discord.com/channels/" + replayGuild + "/" + replayChannel + "\n"
	second := `{"id":"333333333333333347","channel_id":"` + replayUnknownChannel + `","content":"still pending","timestamp":"2026-04-23T18:20:44Z","author":{"id":"222222222222222232","username":"alice"}}`
	replayCacheEntry(t, dir, "Cache/Cache_Data/entry_0", known+replayPayload(t, replayChannel, "retained", "")+"\n"+second)
	_, err := st.DB().ExecContext(ctx, `create trigger deny_coverage before insert on sync_state when new.scope='wiretap:last_import' begin select raise(abort, 'coverage interrupted'); end`)
	require.NoError(t, err)
	opts := Options{Path: dir}
	_, err = Import(ctx, st, opts)
	require.ErrorContains(t, err, "coverage interrupted")
	_, err = st.DB().ExecContext(ctx, `drop trigger deny_coverage`)
	require.NoError(t, err)
	stats, err := Import(ctx, st, opts)
	require.NoError(t, err)
	require.Zero(t, stats.Checkpoints, "recovery must reuse the existing partial checkpoint")
	require.Equal(t, 1, stats.SkippedMessages)
	body, err := st.GetSyncState(ctx, "wiretap:last_stats:v1")
	require.NoError(t, err)
	var saved store.WiretapImportStats
	require.NoError(t, json.Unmarshal([]byte(body), &saved))
	require.Equal(t, 1, saved.SkippedMessages)
	require.Equal(t, 1, saved.SkippedChannels)
}
