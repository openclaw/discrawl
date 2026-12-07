package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/openclaw/crawlkit/embed"
)

// Native collection scope determines which stored messages may be sent for
// new model work. Downstream reader tiers still check their own grants.
const embeddingAllowedChannel = ` exists(select 1 from channels ac
 join guilds ag on ag.id=ac.guild_id where ac.id=m.channel_id and ac.guild_id=m.guild_id
 and ac.collection_scope='allowed' and ac.scope_policy=? and length(ac.scope_policy)>0 and ac.deleted_at is null and ag.deleted_at is null) `

func scopeForEmbedding() string {
	return " and (?=0 or " + embeddingAllowedChannel + ")"
}

// Rows written before source-input attestation remain readable under their original
// identities. An external snapshot cannot attest to the bytes sent to a provider.
func (s *Store) ensureEmbeddingBindings(ctx context.Context) error {
	var present int
	if err := s.db.QueryRowContext(ctx, "select count(*) from pragma_table_info('message_embeddings') where name in ('input_sha256','source_sha256','input_chars','vector_sha256')").Scan(&present); err != nil {
		return err
	}
	if present == 4 {
		_, err := s.db.ExecContext(ctx, `create index if not exists idx_message_embeddings_input on message_embeddings(provider,model,input_version,dimensions,input_sha256) where input_sha256<>''`)
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	for _, column := range []struct{ name, decl string }{{"input_sha256", "text not null default ''"}, {"source_sha256", "text not null default ''"}, {"input_chars", "integer not null default 0"}, {"vector_sha256", "text not null default ''"}} {
		var exists bool
		if err = tx.QueryRowContext(ctx, "select exists(select 1 from pragma_table_info('message_embeddings') where name=?)", column.name).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err = tx.ExecContext(ctx, "alter table message_embeddings add column "+column.name+" "+column.decl); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `create index if not exists idx_message_embeddings_input on message_embeddings(provider,model,input_version,dimensions,input_sha256) where input_sha256<>''`); err != nil {
		return err
	}
	return tx.Commit()
}

func textSHA256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func blobSHA256(blob []byte) string {
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:])
}
func finiteSearchVector(v []float32) bool {
	nonzero := false
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
		nonzero = nonzero || x != 0
	}
	return nonzero
}

func usableBoundVector(blob []byte, digest string, dimensions int) bool {
	if dimensions <= 0 || len(blob) != dimensions*4 || blobSHA256(blob) != digest {
		return false
	}
	v, err := DecodeEmbeddingVector(blob)
	return err == nil && finiteSearchVector(v)
}

func validateConfiguredEmbeddingBatch(batch embed.EmbeddingBatch, count int, opts EmbeddingDrainOptions) (int, error) {
	if batch.Model != "" && batch.Model != opts.Model {
		return 0, errors.New("embedding response model mismatch")
	}
	dimensions, err := validateEmbeddingBatch(batch, count)
	if err != nil {
		return 0, err
	}
	if opts.Dimensions > 0 && dimensions != opts.Dimensions {
		return 0, errors.New("embedding response dimensions mismatch")
	}
	for _, v := range batch.Vectors {
		if !finiteSearchVector(v) {
			return 0, errors.New("embedding provider returned a nonfinite or zero vector")
		}
	}
	return dimensions, nil
}

// The current reader binds the vector to a native message in the same WAL snapshot.
// source_sha256 identifies the full normalized source, input_sha256 the actual
// Unicode-scalar-capped provider input. Guild/channel scope comes from the parent.
func writeNativeEmbedding(ctx context.Context, tx *sql.Tx, opts EmbeddingDrainOptions, id, source string, dimensions int, blob []byte, at string) error {
	_, err := tx.ExecContext(ctx, `insert into message_embeddings(message_id,provider,model,input_version,dimensions,embedding_blob,embedded_at,input_sha256,source_sha256,input_chars,vector_sha256)
 values(?,?,?,?,?,?,?,?,?,?,?) on conflict(message_id,provider,model,input_version) do update set dimensions=excluded.dimensions,embedding_blob=excluded.embedding_blob,embedded_at=excluded.embedded_at,input_sha256=excluded.input_sha256,source_sha256=excluded.source_sha256,input_chars=excluded.input_chars,vector_sha256=excluded.vector_sha256`,
		id, opts.Provider, opts.Model, opts.InputVersion, dimensions, blob, at, textSHA256(capRunes(source, opts.MaxInputChars)), textSHA256(source), opts.MaxInputChars, blobSHA256(blob))
	return err
}

// seedEmbeddingPage advances one native message-key page and enqueues only
// missing or incompatible inputs. The cursor and jobs commit together. Live
// arrivals and edits continue to enter the ordinary priority queue.
func (q *embeddingWorkQueue) seedEmbeddingPage(ctx context.Context, tx *sql.Tx, limit int, now string) error {
	if !q.opts.ReconcileArchive {
		return nil
	}
	var ready bool
	if err := tx.QueryRowContext(ctx, `select exists(select 1 from embedding_jobs
 where state='pending' and priority=0 and available_at<=? and lease_until<=? and exists(select 1 from messages m where m.id=embedding_jobs.message_id and m.guild_id!='@me' and m.deleted_at is null) limit 1 offset ?)`, now, now, limit-1).Scan(&ready); err != nil || ready {
		return err
	}
	identity, err := json.Marshal([]any{q.opts.Provider, q.opts.Model, q.opts.InputVersion, q.opts.Dimensions, q.opts.MaxInputChars, q.opts.ScopePolicy})
	if err != nil {
		return err
	}
	scope := "worker:embedding-reconcile:" + string(identity)
	var cursor struct {
		After    string `json:"after"`
		Done     bool   `json:"done"`
		Through  int64  `json:"through"`
		Messages string `json:"messages_generation"`
		Vectors  string `json:"vectors_generation"`
		Channels string `json:"channels_generation"`
		Guilds   string `json:"guilds_generation"`
	}
	var head, floor int64
	var messagesGeneration, vectorsGeneration, channelsGeneration, guildsGeneration string
	if err = tx.QueryRowContext(ctx, "select max(coalesce((select max(seq) from change_log),0),compacted_through),compacted_through,(select generation_id from change_feed_tables where table_name='messages'),(select generation_id from change_feed_tables where table_name='message_embeddings'),(select generation_id from change_feed_tables where table_name='channels'),(select generation_id from change_feed_tables where table_name='guilds') from change_feed_meta where singleton=1").Scan(&head, &floor, &messagesGeneration, &vectorsGeneration, &channelsGeneration, &guildsGeneration); err != nil {
		return err
	}
	var raw string
	err = tx.QueryRowContext(ctx, "select cursor from sync_state where scope=?", scope).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &cursor); err != nil {
			return err
		}
		if cursor.Messages != messagesGeneration || cursor.Vectors != vectorsGeneration || cursor.Channels != channelsGeneration || cursor.Guilds != guildsGeneration {
			cursor.After = ""
			cursor.Done = false
			cursor.Through = head
		}
		if cursor.Done && cursor.Through == head {
			var pending bool
			if err = tx.QueryRowContext(ctx, "select exists(select 1 from sync_state where scope glob ?)", "worker:embedding-sweep:"+textSHA256(string(identity))+":*").Scan(&pending); err != nil || !pending {
				return err
			}
		}
	} else {
		cursor.Through = head
	}
	cursor.Messages = messagesGeneration
	cursor.Vectors = vectorsGeneration
	cursor.Channels = channelsGeneration
	cursor.Guilds = guildsGeneration
	if cursor.Through < floor || cursor.Through > head {
		cursor.After = ""
		cursor.Done = false
		cursor.Through = head
	}
	const pageSize = 256
	ids := map[string]bool{}
	if !cursor.Done {
		rows, err := tx.QueryContext(ctx, "select id from messages where id>? order by id limit ?", cursor.After, pageSize)
		if err != nil {
			return err
		}
		for rows.Next() {
			if err = rows.Scan(&cursor.After); err != nil {
				_ = rows.Close()
				return err
			}
			ids[cursor.After] = true
		}
		if err = rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		cursor.Done = len(ids) < pageSize
	}
	changes := map[string]bool{}
	if cursor.Through < head {
		rows, err := tx.QueryContext(ctx, `select seq,table_name,case when table_name in ('messages','message_embeddings','channels','guilds') then json_extract(row_key,'$[0]') else '' end from change_log where seq>? order by seq limit ?`, cursor.Through, pageSize)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, table string
			if err = rows.Scan(&cursor.Through, &table, &id); err != nil {
				_ = rows.Close()
				return err
			}
			if table == "channels" || table == "guilds" {
				changes[table+":"+id] = true
			} else if id != "" {
				ids[id] = true
			}
		}
		if err = rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
	}
	scopePrefix := "worker:embedding-sweep:" + textSHA256(string(identity)) + ":"
	for change := range changes {
		table, id, _ := strings.Cut(change, ":")
		var allowed bool
		if table == "channels" {
			err = tx.QueryRowContext(ctx, `select exists(select 1 from channels c join guilds g on g.id=c.guild_id where c.id=? and c.collection_scope='allowed' and c.scope_policy=? and c.deleted_at is null and g.deleted_at is null)`, id, q.opts.ScopePolicy).Scan(&allowed)
		} else {
			err = tx.QueryRowContext(ctx, "select exists(select 1 from guilds where id=? and deleted_at is null)", id).Scan(&allowed)
		}
		if err != nil {
			return err
		}
		value := "withheld"
		if allowed {
			value = "allowed"
		}
		seen := "worker:embedding-admission:" + textSHA256(string(identity)) + ":" + change
		result, err := tx.ExecContext(ctx, `insert into sync_state(scope,cursor,updated_at) values(?,?,?) on conflict(scope) do update set cursor=excluded.cursor,updated_at=excluded.updated_at where cursor<>excluded.cursor`, seen, value, now)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected > 0 {
			if _, err = tx.ExecContext(ctx, `insert into sync_state(scope,cursor,updated_at) values(?,'0',?) on conflict(scope) do update set cursor='0',updated_at=excluded.updated_at`, scopePrefix+change, now); err != nil {
				return err
			}
		}
	}
	var pending string
	var pos int64
	err = tx.QueryRowContext(ctx, "select scope,cursor from sync_state where scope glob ? order by scope limit 1", scopePrefix+"*").Scan(&pending, &pos)
	if err == nil {
		table, id, _ := strings.Cut(strings.TrimPrefix(pending, scopePrefix), ":")
		col := "channel_id"
		if table == "guilds" {
			col = "guild_id"
		}
		rows, err := tx.QueryContext(ctx, "select rowid,id from messages where "+col+"=? and rowid>? order by rowid limit ?", id, pos, pageSize)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var mid string
			if err = rows.Scan(&pos, &mid); err != nil {
				_ = rows.Close()
				return err
			}
			ids[mid] = true
			count++
		}
		if err = rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		if count < pageSize {
			_, err = tx.ExecContext(ctx, "delete from sync_state where scope=?", pending)
		} else {
			_, err = tx.ExecContext(ctx, "update sync_state set cursor=?,updated_at=? where scope=?", pos, now, pending)
		}
		if err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for id := range ids {
		var src string
		var ih, sh, vh sql.NullString
		var dim, cap sql.NullInt64
		var blob []byte
		err = tx.QueryRowContext(ctx, `select m.normalized_content,e.input_sha256,e.source_sha256,e.vector_sha256,e.dimensions,e.input_chars,e.embedding_blob from messages m
      left join message_embeddings e on e.message_id=m.id and e.provider=? and e.model=? and e.input_version=?
      where m.id=? and m.guild_id!='@me' and m.deleted_at is null`+scopeForEmbedding(), q.opts.Provider, q.opts.Model, q.opts.InputVersion, id, true, q.opts.ScopePolicy).Scan(&src, &ih, &sh, &vh, &dim, &cap, &blob)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err = tx.ExecContext(ctx, "delete from message_embeddings where message_id=? and provider=? and model=? and input_version=?", id, q.opts.Provider, q.opts.Model, q.opts.InputVersion); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(src) == "" {
			continue
		}
		if cap.Int64 == int64(q.opts.MaxInputChars) && (q.opts.Dimensions == 0 || dim.Int64 == int64(q.opts.Dimensions)) && dim.Int64*4 == int64(len(blob)) && sh.String == textSHA256(src) && ih.String == textSHA256(capRunes(src, q.opts.MaxInputChars)) && vh.String == blobSHA256(blob) {
			continue
		}
		_, err = tx.ExecContext(ctx, `insert into embedding_jobs(message_id,state,provider,model,input_version,updated_at,enqueued_at)
      values(?,'pending',?,?,?,?,?) on conflict(message_id) do update set state='pending',attempts=0,last_error='',locked_at=null,lease_token='',lease_until='',available_at='',priority=0,
      provider=excluded.provider,model=excluded.model,input_version=excluded.input_version,updated_at=excluded.updated_at,enqueued_at=excluded.enqueued_at
      where embedding_jobs.state!='pending'`, id, q.opts.Provider, q.opts.Model, q.opts.InputVersion, now, now)
		if err != nil {
			return err
		}
	}
	buf, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `insert into sync_state(scope,cursor,updated_at) values(?,?,?) on conflict(scope) do update set cursor=excluded.cursor,updated_at=excluded.updated_at`, scope, string(buf), now)
	return err
}

// A change outside a vector's actual provider input needs a new source binding
// while retaining the same model output and original provider timestamp.
func rebindCurrentEmbeddings(ctx context.Context, tx *sql.Tx, id, text string) error {
	rows, err := tx.QueryContext(ctx, `select provider,model,input_version,input_chars,input_sha256,source_sha256,vector_sha256,embedding_blob from message_embeddings where message_id=?`, id)
	if err != nil {
		return err
	}
	type owner struct {
		provider, model, basis string
		keep, update           bool
	}
	var owners []owner
	sourceHash := textSHA256(text)
	for rows.Next() {
		var r owner
		var cap int
		var inputHash, oldSource, vectorHash string
		var blob []byte
		if err = rows.Scan(&r.provider, &r.model, &r.basis, &cap, &inputHash, &oldSource, &vectorHash, &blob); err != nil {
			_ = rows.Close()
			return err
		}
		r.keep = cap > 0 && textSHA256(capRunes(text, cap)) == inputHash && vectorHash == blobSHA256(blob)
		r.update = r.keep && oldSource != sourceHash
		owners = append(owners, r)
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, r := range owners {
		if !r.keep {
			_, err = tx.ExecContext(ctx, "delete from message_embeddings where message_id=? and provider=? and model=? and input_version=?", id, r.provider, r.model, r.basis)
		} else if r.update {
			_, err = tx.ExecContext(ctx, "update message_embeddings set source_sha256=? where message_id=? and provider=? and model=? and input_version=?", sourceHash, id, r.provider, r.model, r.basis)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
