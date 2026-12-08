//go:build darwin || linux

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDirectHistoricalCorpusHasOneCurrentIndexAndLiveAuthorization(t *testing.T) {
	s := liveStore(t)
	ctx := t.Context()
	_, err := s.db.ExecContext(ctx, `insert into guilds(id,name,raw_json,updated_at) values('g','guild','{}','2026-01-01');
 insert into channels(id,guild_id,kind,name,raw_json,updated_at,collection_scope,scope_policy) values('c','g','text','fixture','{}','2026-01-01','allowed','p')`)
	require.NoError(t, err)
	original := "snow 雪 with an update"
	require.NoError(t, s.UpsertMessageWithOptions(ctx, MessageRecord{ID: "102", GuildID: "g", ChannelID: "c", Content: original, NormalizedContent: original, RawJSON: "{}", CreatedAt: time.Now().UTC().Format(time.RFC3339)}, WriteOptions{}))
	index := filepath.Join(t.TempDir(), "vectors.sqlite")
	db, err := sql.Open("sqlite", index)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`create table embedding_history_meta(name text primary key,value text);create table embedding_history_values(basis,input_sha256,model,dimensions,embedding_blob,vector_sha256,input);
 create table embedding_history_bindings(kind,basis,input_sha256,message_id,guild_id,channel_id,native_key,observed_at,source_sha256,record_sha256); create table embedding_history_changes(seq integer primary key)`)
	require.NoError(t, err)
	info, err := os.Stat(s.path)
	require.NoError(t, err)
	stat := info.Sys().(*syscall.Stat_t)
	ident, err := json.Marshal([]any{stat.Dev, stat.Ino, "text-embedding-3-large", 3072, 12000})
	require.NoError(t, err)
	for k, v := range map[string]string{"contract": "discrawl.embedding-history.v1", "identity": string(ident), "collection_policy": "p", "feed_id": "12345678-1234-1234-1234-123456789abc", "availability": "available"} {
		_, err = db.Exec("insert into embedding_history_meta values(?,?)", k, v)
		require.NoError(t, err)
	}
	var at string
	require.NoError(t, s.db.QueryRow("select updated_at from messages where id='102'").Scan(&at))
	v := make([]float32, 3072)
	v[0] = 1
	b, err := EncodeEmbeddingVector(v)
	require.NoError(t, err)
	h := textSHA256(original)
	_, err = db.Exec("insert into embedding_history_values values(?,?,'text-embedding-3-large',3072,?,?,null)", EmbeddingInputVersion, h, b, blobSHA256(b))
	require.NoError(t, err)
	_, err = db.Exec(`insert into embedding_history_bindings values('messages',?,?,'102','g','c','["102"]',?,?,?)`, EmbeddingInputVersion, h, at, h, h)
	require.NoError(t, err)
	opts := SemanticSearchOptions{NativeIndex: index, ScopePolicy: "p", MaxInputChars: 12000, Model: "text-embedding-3-large", Provider: "openai", Dimensions: 3072, QueryVector: v, Channel: "c", GuildIDs: []string{"g"}}
	check := func(want int) {
		hits, err := s.SearchMessagesSemantic(ctx, opts)
		require.NoError(t, err)
		require.Len(t, hits, want)
	}
	check(1)
	var canonical int
	require.NoError(t, s.db.QueryRow("select count(*) from message_embeddings").Scan(&canonical))
	require.Zero(t, canonical)
	_, err = s.db.Exec("update channels set scope_policy='obsolete' where id='c'")
	require.NoError(t, err)
	check(0)
	_, err = s.db.Exec("update channels set scope_policy='p' where id='c'")
	require.NoError(t, err)
	check(1)
	_, err = db.Exec("update embedding_history_values set vector_sha256='wrong'")
	require.NoError(t, err)
	check(0)
	_, err = db.Exec("update embedding_history_values set vector_sha256=?", blobSHA256(b))
	require.NoError(t, err)
	_, err = s.db.Exec("update messages set normalized_content='changed' where id='102'")
	require.NoError(t, err)
	check(0)
	_, err = db.Exec("update embedding_history_meta set value='source_replaced' where name='availability'")
	require.NoError(t, err)
	_, err = s.SearchMessagesSemantic(context.Background(), opts)
	require.Error(t, err)
}
