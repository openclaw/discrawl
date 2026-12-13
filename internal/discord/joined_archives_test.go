package discord

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/require"
)

func archivePermissionFixture(mux *http.ServeMux, permissions func() int64) {
	mux.HandleFunc("/api/v10/users/@me", writeJSON(map[string]any{"id": "bot"}))
	mux.HandleFunc("/api/v10/channels/c1", writeJSON(map[string]any{"id": "c1", "guild_id": "g1", "type": 0}))
	mux.HandleFunc("/api/v10/guilds/g1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(map[string]any{"id": "g1", "owner_id": "owner", "roles": []map[string]any{{"id": "g1", "permissions": strconv.FormatInt(permissions(), 10)}}})(w, r)
	})
	mux.HandleFunc("/api/v10/guilds/g1/members/bot", writeJSON(map[string]any{"user": map[string]any{"id": "bot"}, "roles": []string{}}))
}

func TestJoinedPrivateArchivesUseSnowflakePagesAndRecheckPermissions(t *testing.T) {
	permissions := int64(discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory)
	mux := http.NewServeMux()
	archivePermissionFixture(mux, func() int64 { return permissions })
	var cursors []string
	moderatorCalls := 0
	mux.HandleFunc("/api/v10/channels/c1/threads/archived/private", func(w http.ResponseWriter, r *http.Request) {
		moderatorCalls++
		writeJSON(map[string]any{"threads": []any{}, "has_more": false})(w, r)
	})
	mux.HandleFunc("/api/v10/channels/c1/users/@me/threads/archived/private", func(w http.ResponseWriter, r *http.Request) {
		before := r.URL.Query().Get("before")
		cursors = append(cursors, before)
		if limit := r.URL.Query().Get("limit"); limit != "100" {
			t.Errorf("limit = %q, want 100", limit)
		}
		id, more := "200", true
		if before == "200" {
			id, more = "100", false
		}
		writeJSON(map[string]any{"threads": []any{archivedThreadJSON(id, time.Unix(0, 0))}, "has_more": more})(w, r)
	})
	client := newRESTTestClient(t, mux)
	// The timestamp cursor cannot exclude an old thread joined or archived later.
	for range 2 {
		threads, err := client.ThreadsArchived(context.Background(), "c1", true, time.Now())
		require.NoError(t, err)
		require.Len(t, threads, 2)
		require.Equal(t, "100", threads[1].ID)
	}
	require.Equal(t, []string{"", "200", "", "200"}, cursors)
	require.Zero(t, moderatorCalls)
	permissions |= discordgo.PermissionManageThreads
	_, err := client.ThreadsArchived(context.Background(), "c1", true, time.Time{})
	require.NoError(t, err)
	require.Equal(t, 1, moderatorCalls)
}

func TestJoinedPrivateArchivesRejectNonAdvancingPage(t *testing.T) {
	mux := http.NewServeMux()
	archivePermissionFixture(mux, func() int64 { return discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory })
	mux.HandleFunc("/api/v10/channels/c1/users/@me/threads/archived/private", writeJSON(map[string]any{"threads": []any{archivedThreadJSON("200", time.Unix(0, 0))}, "has_more": true}))
	client := newRESTTestClient(t, mux)
	threads, err := client.ThreadsArchived(context.Background(), "c1", true, time.Time{})
	require.ErrorContains(t, err, "cursor did not advance")
	require.Nil(t, threads)
}
