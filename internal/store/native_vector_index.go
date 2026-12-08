package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
)

const embeddingAllowedChannel = `exists(select 1 from channels ac join guilds ag on ag.id=ac.guild_id
 where ac.id=m.channel_id and ac.guild_id=m.guild_id and ac.collection_scope='allowed' and ac.scope_policy=? and length(ac.scope_policy)>0 and ac.deleted_at is null and ag.deleted_at is null)`

func textSHA256(s string) string { return blobSHA256([]byte(s)) }
func blobSHA256(blob []byte) string {
	digest := sha256.Sum256(blob)
	return hex.EncodeToString(digest[:])
}
func finiteSearchVector(values []float32) bool {
	nonzero := false
	for _, value := range values {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return false
		}
		nonzero = nonzero || value != 0
	}
	return nonzero
}

// Keep the native source, permission witnesses, vector selection and hydrated
// records within one attached SQLite read transaction. The primary archive is
// unchanged. Opening the sidecar read-only never creates a missing store.
func (s *Store) openNativeVectorIndex(ctx context.Context, opts SemanticSearchOptions) (*sql.Tx, func(), error) {
	return s.nativeVectorTransaction(ctx, opts, false)
}

func (s *Store) nativeVectorTransaction(ctx context.Context, opts SemanticSearchOptions, writable bool) (*sql.Tx, func(), error) {
	if opts.Provider != "openai" || opts.Model != "text-embedding-3-large" || opts.Dimensions != 3072 || opts.InputVersion != EmbeddingInputVersion || opts.MaxInputChars <= 0 {
		return nil, nil, errors.New("native vector index model mismatch")
	}
	path, err := filepath.Abs(opts.NativeIndex)
	if err != nil {
		return nil, nil, err
	}
	source, err := os.Stat(s.path)
	if err != nil {
		return nil, nil, err
	}
	index, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !index.Mode().IsRegular() || os.SameFile(index, source) {
		return nil, nil, errors.New("invalid native vector index path")
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	if _, err = conn.ExecContext(ctx, "attach database ? as discrawl_vectors", uri.String()); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	closeIndex := func() {
		_, _ = conn.ExecContext(context.Background(), "detach database discrawl_vectors")
		_ = conn.Close()
	}
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: !writable})
	if err != nil {
		closeIndex()
		return nil, nil, err
	}
	finish := func() { rollback(tx); closeIndex() }
	if writable {
		// Establish the canonical source writer lock before observing either
		// publication. The no-match predicate changes no row or source cursor.
		if _, err = tx.ExecContext(ctx, "update main.sync_state set cursor=cursor where 0"); err != nil {
			finish()
			return nil, nil, err
		}
	}
	var contract, identity, policy, feed, availability string
	if err = tx.QueryRowContext(ctx, `select max(case name when 'contract' then value end),max(case name when 'identity' then value end),max(case name when 'collection_policy' then value end),max(case name when 'feed_id' then value end),coalesce(max(case name when 'availability' then value end),'unknown') from discrawl_vectors.embedding_history_meta where name in ('contract','identity','collection_policy','feed_id','availability')`).Scan(&contract, &identity, &policy, &feed, &availability); err != nil {
		finish()
		return nil, nil, err
	}
	var parts []json.RawMessage
	var providerModel string
	var dims, cap int
	var dev, inode uint64
	if availability != "available" || contract != "discrawl.embedding-history.v1" || len(feed) != 36 || policy != opts.ScopePolicy || json.Unmarshal([]byte(identity), &parts) != nil || len(parts) != 5 || json.Unmarshal(parts[0], &dev) != nil || json.Unmarshal(parts[1], &inode) != nil || json.Unmarshal(parts[2], &providerModel) != nil || json.Unmarshal(parts[3], &dims) != nil || json.Unmarshal(parts[4], &cap) != nil || providerModel != opts.Model || dims != opts.Dimensions || cap != opts.MaxInputChars || !sameNativeFile(source, dev, inode) {
		finish()
		return nil, nil, fmt.Errorf("native vector index source binding mismatch")
	}
	return tx, finish, nil
}

func (s *Store) NativeVectorStatus(ctx context.Context, opts SemanticSearchOptions) (map[string]any, error) {
	tx, finish, err := s.openNativeVectorIndex(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer finish()
	var pending, seq int64
	if err = tx.QueryRowContext(ctx, "select (select count(*) from discrawl_vectors.embedding_history_values where input is not null),(select coalesce(max(seq),0) from discrawl_vectors.embedding_history_changes)").Scan(&pending, &seq); err != nil {
		return nil, err
	}
	return map[string]any{"available": true, "model": opts.Model, "dimensions": opts.Dimensions, "source_sequence": seq, "pending": pending}, nil
}
