//go:build darwin || linux

package store

import (
	"bytes"
	"compress/flate"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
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
	// The same source owner retires only replaceable small current outputs.
	// An unbound original and the historical audit family remain byte-exact.
	small := make([]float32, 512)
	small[0] = 1
	sb, err := EncodeEmbeddingVector(small)
	require.NoError(t, err)
	_, err = s.db.Exec("insert into message_embeddings(message_id,provider,model,input_version,dimensions,embedding_blob,embedded_at) values('102','openai','text-embedding-3-small',?,512,?,'2026-01-01'),('999','openai','text-embedding-3-small',?,512,?,'2026-01-01')", EmbeddingInputVersion, sb, EmbeddingInputVersion, sb)
	require.NoError(t, err)
	_, err = s.db.Exec("insert into message_embedding_history(message_id,provider,model,input_version,guild_id,channel_id,dimensions,embedding_blob,embedded_at,normalized_content,retained_at) values('102','openai','text-embedding-3-small',?,'g','c',512,?,'2026-01-01',?,'2026-01-02')", EmbeddingInputVersion, sb, original)
	require.NoError(t, err)
	_, err = s.db.Exec(`insert into channels(id,guild_id,kind,name,raw_json,updated_at,collection_scope,scope_policy) values('withheld','g','text','off','{}','2026-01-01','excluded','p')`)
	require.NoError(t, err)
	require.NoError(t, s.UpsertMessageWithOptions(ctx, MessageRecord{ID: "105", GuildID: "g", ChannelID: "withheld", Content: "retained newer parent", NormalizedContent: "retained newer parent", RawJSON: "{}", CreatedAt: time.Now().UTC().Format(time.RFC3339)}, WriteOptions{}))
	_, err = s.db.Exec("insert into message_embeddings(message_id,provider,model,input_version,dimensions,embedding_blob,embedded_at) values('105','openai','text-embedding-3-small',?,512,?,'2026-01-01')", EmbeddingInputVersion, sb)
	require.NoError(t, err)
	receipt := filepath.Join(t.TempDir(), "retirement.sqlite")
	opts.InputVersion = EmbeddingInputVersion
	unavailable := opts
	unavailable.NativeIndex = filepath.Join(t.TempDir(), "missing")
	require.Error(t, s.RetireSmallCurrent(ctx, unavailable, receipt))
	_, statErr := os.Stat(receipt)
	require.True(t, os.IsNotExist(statErr))
	require.NoError(t, s.RetireSmallCurrent(ctx, opts, receipt))
	l, err := sql.Open("sqlite", receipt)
	require.NoError(t, err)
	defer l.Close()
	var id, reason, state string
	var priorDigest []byte
	require.NoError(t, l.QueryRow("select message_id,original_vector_sha,reason from retired where message_id='102'").Scan(&id, &priorDigest, &reason))
	require.Equal(t, "102", id)
	require.Equal(t, "exact_large_replacement", reason)
	require.Equal(t, blobSHA256(sb), fmt.Sprintf("%x", priorDigest))
	require.NoError(t, l.QueryRow("select value from meta where name='status'").Scan(&state))
	require.Equal(t, "retained_source_evidence", state)
	pre, err := os.Stat(s.path)
	require.NoError(t, err)
	require.NoError(t, s.CompactRetiredSmall(ctx, receipt))
	after, err := os.Stat(s.path)
	require.NoError(t, err)
	require.True(t, os.SameFile(pre, after))
	require.NoError(t, l.QueryRow("select value from meta where name='compact_stage'").Scan(&state))
	require.Equal(t, "complete", state)
	other := liveStore(t)
	require.Error(t, other.CompactRetiredSmall(ctx, receipt))
	absent := filepath.Join(t.TempDir(), "missing-receipt")
	require.Error(t, s.CompactRetiredSmall(ctx, absent))
	_, statErr = os.Stat(absent)
	require.True(t, os.IsNotExist(statErr))

	require.NoError(t, l.QueryRow("select message_id,reason from held").Scan(&id, &reason))
	require.Equal(t, "999", id)
	var packed []byte
	var offset, length int
	err = l.QueryRow(`select p.payload,e.offset,e.length from retired r join recovery_entries e using(source_row) join recovery_packs p using(pack_id) where r.message_id='105' and r.origin_witness='recoverable_prior_bytes_unattested_input'`).Scan(&packed, &offset, &length)
	require.NoError(t, err)
	z := flate.NewReader(bytes.NewReader(packed))
	plain, err := io.ReadAll(z)
	_ = z.Close()
	require.NoError(t, err)
	require.Equal(t, sb, plain[offset:offset+length])
	// A stale retryable receipt for a source row already removed cannot
	// keep an unrelated, genuinely held surviving row in a retry loop.
	_, err = l.Exec("insert into held values(8765,'vanished','large_replacement_not_verified','basis','old',1,X'00')")
	require.NoError(t, err)
	terminal, err := sameHeldKeys(ctx, s.db, l)
	require.NoError(t, err)
	require.True(t, terminal)
	var saved []byte
	require.NoError(t, s.db.QueryRow("select embedding_blob from message_embedding_history where message_id='102'").Scan(&saved))
	require.Equal(t, sb, saved)
	require.NoError(t, s.db.QueryRow("select count(*) from message_embeddings where message_id='102'").Scan(&canonical))
	require.Zero(t, canonical)
	_, err = l.Exec("update meta set value='0' where name='after'")
	require.NoError(t, err)
	require.NoError(t, s.RetireSmallCurrent(ctx, opts, receipt))
	check(1)
	require.NoError(t, s.UpsertMessageWithOptions(ctx, MessageRecord{ID: "999", GuildID: "g", ChannelID: "withheld", Content: "restored input", NormalizedContent: "restored input", RawJSON: "{}", CreatedAt: time.Now().UTC().Format(time.RFC3339)}, WriteOptions{}))
	require.NoError(t, s.RetireSmallCurrent(ctx, opts, receipt))
	require.NoError(t, l.QueryRow("select value from meta where name='status'").Scan(&state))
	require.Equal(t, "complete", state)
	require.NoError(t, s.CompactRetiredSmall(ctx, receipt))
	var rounds int
	require.NoError(t, l.QueryRow("select count(*) from meta where name glob 'compact_after/*'").Scan(&rounds))
	require.Equal(t, 1, rounds)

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
