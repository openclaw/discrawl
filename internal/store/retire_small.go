package store

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RetireSmallCurrent runs inside the ordinary tail's existing source-owner
// lease. Its two-phase receipt precedes every deletion. Only the obsolete
// current-vector family is retired; historical vector records are immutable.
func (s *Store) RetireSmallCurrent(ctx context.Context, opts SemanticSearchOptions, receiptPath string) error {
	if opts.NativeIndex == "" || receiptPath == "" {
		return errors.New("native index and independent retirement receipt required")
	}
	// Reject replacement and aliases before creating or changing any artifacts.
	for _, source := range []string{s.path, opts.NativeIndex} {
		a, err := os.Stat(source)
		if err != nil {
			return err
		}
		if b, err := os.Stat(receiptPath); err == nil && os.SameFile(a, b) {
			return errors.New("retirement receipt aliases an active source")
		}
	}
	probe, finish, err := s.openNativeVectorIndex(ctx, opts)
	if err != nil {
		return err
	}
	var ident, feed string
	err = probe.QueryRowContext(ctx, `select (select value from discrawl_vectors.embedding_history_meta where name='identity'),(select value from discrawl_vectors.embedding_history_meta where name='feed_id')`).Scan(&ident, &feed)
	finish()
	if err != nil {
		return err
	}
	bind, _ := json.Marshal([]string{ident, feed})
	ledger, err := openRetirementLedger(ctx, receiptPath, string(bind))
	if err != nil {
		return err
	}
	defer ledger.Close()
	// A new run revisits only surviving small keys if a previous scan ended
	// with held owners. A restore or scope change must not strand an old row.
	if _, err = ledger.ExecContext(ctx, "update meta set value='0' where name='after' and exists(select 1 from meta where name='completed_at')"); err != nil {
		return err
	}
	for ctx.Err() == nil {
		var after int64
		if err = ledger.QueryRowContext(ctx, "select value from meta where name='after'").Scan(&after); err != nil {
			return err
		}
		proof, closeProof, err := s.nativeVectorTransaction(ctx, opts, true)
		if err != nil {
			return err
		}
		batch, err := smallRetirementPage(ctx, proof, after, opts)
		if err != nil {
			closeProof()
			return err
		}
		if len(batch) == 0 {
			closeProof()
			var remaining int64
			if err = s.db.QueryRowContext(ctx, "select count(*) from message_embeddings where provider='openai' and model='text-embedding-3-small'").Scan(&remaining); err != nil {
				return err
			}
			status := "complete"
			if remaining > 0 {
				status = "retained_source_evidence"
			}
			exactHeld := false
			if remaining > 0 {
				exactHeld, err = sameHeldKeys(ctx, s.db, ledger)
				if err != nil {
					return err
				}
			}
			if remaining > 0 && !exactHeld {
				if _, err = ledger.ExecContext(ctx, "update meta set value='0' where name='after'"); err != nil {
					return err
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Minute):
				}
				continue
			}
			_, err = ledger.ExecContext(ctx, "insert into meta values('completed_at',?),('status',?),('remaining',?) on conflict(name) do update set value=excluded.value", time.Now().UTC().Format(time.RFC3339Nano), status, remaining)
			return err
		}
		err = commitSmallRetirement(ctx, proof, ledger, batch)
		closeProof()
		if err != nil {
			return err
		}
		// Release the source connection and writer between batches.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return ctx.Err()
}

const retirementSchema = `create table if not exists meta(name text primary key,value text not null);
 create table if not exists retired(source_row integer primary key,message_id text not null,provider text not null,model text not null,basis text not null,dimensions integer not null,embedded_at text not null,guild_id text not null,channel_id text not null,source_sha blob not null,current_cap_input_sha blob not null,original_vector_sha blob not null,large_vector_sha text,reason text not null,origin_witness text not null);
 create table if not exists recovery_packs(pack_id integer primary key,codec text not null,raw_length integer not null,payload blob not null);
 create table if not exists recovery_entries(source_row integer primary key,pack_id integer not null,offset integer not null,length integer not null);
 create table if not exists held(source_row integer primary key,message_id text not null,reason text not null,basis text not null,embedded_at text not null,dimensions integer not null,vector_sha blob not null);
 insert or ignore into meta values('format','discrawl.small-retirement.v1'),('after','0')`

func openRetirementLedger(ctx context.Context, path, binding string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		tmp, err := os.CreateTemp(filepath.Dir(path), ".discrawl-custody-*")
		if err != nil {
			return nil, err
		}
		name := tmp.Name()
		defer os.Remove(name)
		if err = tmp.Close(); err != nil {
			return nil, err
		}
		setup, err := sql.Open("sqlite", name)
		if err != nil {
			return nil, err
		}
		setup.SetMaxOpenConns(1)
		// A complete, source-bound database is published atomically with no
		// overwrite. A crash before Link leaves the designated path untouched.
		if _, err = setup.ExecContext(ctx, "pragma synchronous=FULL"); err == nil {
			_, err = setup.ExecContext(ctx, retirementSchema)
		}
		if err == nil {
			_, err = setup.ExecContext(ctx, "insert into meta values('source',?)", binding)
		}
		closeErr := setup.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if err = os.Link(name, path); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		dir, err := os.Open(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		err = dir.Sync()
		_ = dir.Close()
		if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	stat, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 {
		return nil, errors.New("invalid retirement ledger permissions")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var format, source string
	if err = db.QueryRowContext(ctx, "select (select value from meta where name='format'),(select value from meta where name='source')").Scan(&format, &source); err != nil || format != "discrawl.small-retirement.v1" || source != binding {
		_ = db.Close()
		return nil, errors.New("retirement receipt does not match source")
	}
	if _, err = db.ExecContext(ctx, "pragma journal_mode=WAL; pragma synchronous=FULL; pragma busy_timeout=5000"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func sameHeldKeys(ctx context.Context, db, ledger *sql.DB) (bool, error) {
	rows, err := db.QueryContext(ctx, "select rowid,message_id,input_version,embedded_at,dimensions,embedding_blob from message_embeddings where provider='openai' and model='text-embedding-3-small'")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var row int64
		var id, basis, at string
		var dims int
		var blob []byte
		if err = rows.Scan(&row, &id, &basis, &at, &dims, &blob); err != nil {
			return false, err
		}
		var present bool
		digest := sha256.Sum256(blob)
		if err = ledger.QueryRowContext(ctx, "select exists(select 1 from held where source_row=? and message_id=? and basis=? and embedded_at=? and dimensions=? and vector_sha=? and reason<>'large_replacement_not_verified')", row, id, basis, at, dims, digest[:]).Scan(&present); err != nil {
			return false, err
		}
		if !present {
			return false, nil
		}
	}
	return true, rows.Err()
}

type smallRetirement struct {
	row                                                                   int64
	id, provider, model, basis, at, guild, channel, source, large, reason string
	dim                                                                   int
	origin                                                                string
	recovery                                                              bool
	old                                                                   []byte
	sourceSHA, inputSHA, oldSHA                                           [32]byte
	held                                                                  bool
}

func smallRetirementPage(ctx context.Context, tx *sql.Tx, after int64, opts SemanticSearchOptions) ([]smallRetirement, error) {
	rows, err := tx.QueryContext(ctx, `select e.rowid,e.message_id,e.provider,e.model,e.input_version,e.dimensions,e.embedded_at,e.embedding_blob,
 coalesce(m.guild_id,''),coalesce(m.channel_id,''),coalesce(m.normalized_content,''),coalesce(m.updated_at,''),m.id is not null and m.deleted_at is null and m.guild_id!='@me' and `+embeddingAllowedChannel+`,
 m.id is not null and (m.deleted_at is not null or m.guild_id='@me' or exists(select 1 from guilds gg where gg.id=m.guild_id and gg.deleted_at is not null) or exists(select 1 from channels cc where cc.id=m.channel_id and cc.guild_id=m.guild_id and (cc.deleted_at is not null or cc.collection_scope='excluded' and cc.scope_policy=?))),
 coalesce(b.source_sha256,''),coalesce(b.input_sha256,''),coalesce(b.observed_at,''),coalesce(v.vector_sha256,''),v.embedding_blob,
 coalesce(j.state='done' and j.provider=e.provider and j.model=e.model and j.input_version=e.input_version and j.updated_at=e.embedded_at,0),
 h.message_id is not null and h.dimensions=e.dimensions and h.guild_id=m.guild_id and h.channel_id=m.channel_id and h.embedding_blob=e.embedding_blob,
 coalesce(h.normalized_content,''),coalesce((select max(cursor) from sync_state where scope in ('share:last_import_at','share:last_merge_at')),'')
 from message_embeddings e not indexed left join messages m on m.id=e.message_id
 left join embedding_jobs j on j.message_id=e.message_id
 left join message_embedding_history h on (h.message_id,h.provider,h.model,h.input_version,h.embedded_at)=(e.message_id,e.provider,e.model,e.input_version,e.embedded_at)
 left join discrawl_vectors.embedding_history_bindings b on b.kind='messages' and b.native_key=json_array(m.id) and b.message_id=m.id and b.guild_id=m.guild_id and b.channel_id=m.channel_id and b.basis=e.input_version
 left join discrawl_vectors.embedding_history_values v on v.basis=b.basis and v.input_sha256=b.input_sha256 and v.model=? and v.dimensions=?
 where e.rowid>? and e.provider='openai' and e.model='text-embedding-3-small' order by e.rowid limit 256`, opts.ScopePolicy, opts.ScopePolicy, opts.Model, opts.Dimensions, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []smallRetirement
	for rows.Next() {
		var r smallRetirement
		var currentAt, sourceSHA, inputSHA, seenAt string
		var eligible, withheld, certifiedJob, exactPrior bool
		var priorText, lastImport string
		var blob []byte
		if err = rows.Scan(&r.row, &r.id, &r.provider, &r.model, &r.basis, &r.dim, &r.at, &r.old, &r.guild, &r.channel, &r.source, &currentAt, &eligible, &withheld, &sourceSHA, &inputSHA, &seenAt, &r.large, &blob, &certifiedJob, &exactPrior, &priorText, &lastImport); err != nil {
			return nil, err
		}
		origin := r.source
		embedded, stampErr := time.Parse(time.RFC3339Nano, r.at)
		parentAt, parentErr := time.Parse(time.RFC3339Nano, currentAt)
		imported, importErr := time.Parse(time.RFC3339Nano, lastImport)
		switch {
		case exactPrior && strings.TrimSpace(priorText) != "":
			origin = priorText
			r.origin = "exact_immutable_history_record"
		case certifiedJob && stampErr == nil && parentErr == nil && !embedded.Before(parentAt) && (lastImport == "" || importErr == nil && embedded.After(imported)):
			r.origin = "native_job_and_retained_source_at_write"
		default:
			// V2 lacked input attestations. Do not call a newer parent the
			// original model input. Preserve the exact old artifact losslessly.
			origin = ""
			r.recovery = true
			r.origin = "recoverable_prior_bytes_unattested_input"
		}
		if origin != "" {
			r.sourceSHA = sha256.Sum256([]byte(origin))
			r.inputSHA = sha256.Sum256([]byte(capRunes(origin, opts.MaxInputChars)))
		}
		r.oldSHA = sha256.Sum256(r.old)
		switch {
		case r.guild == "" || r.channel == "" || strings.TrimSpace(r.source) == "" || r.basis != EmbeddingInputVersion || r.dim <= 0 || r.dim > 3072 || len(r.old) != r.dim*4:
			r.held = true
			r.reason = "original_input_or_identity_unverified"
		case !eligible && withheld:
			r.large = ""
			r.reason = "retained_original_outside_active_scope"
		case !eligible:
			r.held = true
			r.reason = "current_admission_unverified"
		case currentAt != seenAt || sourceSHA != textSHA256(r.source) || inputSHA != textSHA256(capRunes(r.source, opts.MaxInputChars)) || !verifiedRetirementVector(blob, opts.Dimensions, r.large):
			r.held = true
			r.reason = "large_replacement_not_verified"
		default:
			r.reason = "exact_large_replacement"
		}
		batch = append(batch, r)
	}
	return batch, rows.Err()
}

func verifiedRetirementVector(blob []byte, dims int, expected string) bool {
	if len(blob) != dims*4 || blobSHA256(blob) != expected {
		return false
	}
	v, err := DecodeEmbeddingVector(blob)
	return err == nil && finiteSearchVector(v)
}

func commitSmallRetirement(ctx context.Context, tx *sql.Tx, ledger *sql.DB, batch []smallRetirement) error {
	custody, err := ledger.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(custody)
	var raw bytes.Buffer
	type cold struct {
		row          int64
		offset, size int
	}
	var recovery []cold
	for _, r := range batch {
		if r.held {
			if _, err = custody.ExecContext(ctx, "insert or replace into held values(?,?,?,?,?,?,?)", r.row, r.id, r.reason, r.basis, r.at, r.dim, r.oldSHA[:]); err != nil {
				return err
			}
			continue
		}
		if _, err = custody.ExecContext(ctx, "delete from held where source_row=?", r.row); err != nil {
			return err
		}
		// Replaying a prepared receipt checks its stable identity and original hash.
		result, err := custody.ExecContext(ctx, `insert into retired values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) on conflict(source_row) do nothing`, r.row, r.id, r.provider, r.model, r.basis, r.dim, r.at, r.guild, r.channel, r.sourceSHA[:], r.inputSHA[:], r.oldSHA[:], r.large, r.reason, r.origin)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 && r.recovery {
			recovery = append(recovery, cold{r.row, raw.Len(), len(r.old)})
			_, _ = raw.Write(r.old)
		}
		if n == 0 {
			var original, source, input []byte
			var id, provider, model, basis, at, guild, channel string
			var dim int
			err = custody.QueryRowContext(ctx, "select message_id,provider,model,basis,dimensions,embedded_at,guild_id,channel_id,original_vector_sha,source_sha,current_cap_input_sha from retired where source_row=?", r.row).Scan(&id, &provider, &model, &basis, &dim, &at, &guild, &channel, &original, &source, &input)
			if err != nil || id != r.id || provider != r.provider || model != r.model || basis != r.basis || dim != r.dim || at != r.at || guild != r.guild || channel != r.channel || !bytes.Equal(original, r.oldSHA[:]) || !bytes.Equal(source, r.sourceSHA[:]) || !bytes.Equal(input, r.inputSHA[:]) {
				return fmt.Errorf("retirement custody conflict at %d", r.row)
			}
		}
	}
	if len(recovery) > 0 {
		var packed bytes.Buffer
		z, err := flate.NewWriter(&packed, flate.BestSpeed)
		if err != nil {
			return err
		}
		if _, err = z.Write(raw.Bytes()); err != nil {
			return err
		}
		if err = z.Close(); err != nil {
			return err
		}
		reader := flate.NewReader(bytes.NewReader(packed.Bytes()))
		restored, err := io.ReadAll(io.LimitReader(reader, int64(raw.Len())+1))
		_ = reader.Close()
		if err != nil || !bytes.Equal(restored, raw.Bytes()) {
			return errors.New("small recovery pack verification failed")
		}
		res, err := custody.ExecContext(ctx, "insert into recovery_packs(codec,raw_length,payload) values('deflate',?,?)", raw.Len(), packed.Bytes())
		if err != nil {
			return err
		}
		pack, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for _, r := range recovery {
			if _, err = custody.ExecContext(ctx, "insert into recovery_entries values(?,?,?,?)", r.row, pack, r.offset, r.size); err != nil {
				return err
			}
		}
	}
	if err = custody.Commit(); err != nil {
		return err
	}
	// Read the committed pack back from the ledger, including a receipt
	// surviving a previous interrupted run, before deleting each old copy.
	recovered := map[int64][]byte{}
	for _, r := range batch {
		if r.held || !r.recovery {
			continue
		}
		var pack int64
		var offset, length int
		if err = ledger.QueryRowContext(ctx, "select pack_id,offset,length from recovery_entries where source_row=?", r.row).Scan(&pack, &offset, &length); err != nil {
			return err
		}
		raw, ok := recovered[pack]
		if !ok {
			var packed []byte
			var expected int
			if err = ledger.QueryRowContext(ctx, "select payload,raw_length from recovery_packs where pack_id=? and codec='deflate'", pack).Scan(&packed, &expected); err != nil {
				return err
			}
			if expected <= 0 || expected > 256*3072*4 {
				return errors.New("invalid small recovery pack size")
			}
			reader := flate.NewReader(bytes.NewReader(packed))
			raw, err = io.ReadAll(io.LimitReader(reader, int64(expected)+1))
			_ = reader.Close()
			if err != nil || len(raw) != expected {
				return errors.New("small recovery pack readback failed")
			}
			recovered[pack] = raw
		}
		if offset < 0 || length != len(r.old) || length > len(raw) || offset > len(raw)-length || !bytes.Equal(raw[offset:offset+length], r.old) {
			return errors.New("old vector differs from committed recovery pack")
		}
	}
	for _, r := range batch {
		if r.held {
			continue
		}
		result, err := tx.ExecContext(ctx, `delete from message_embeddings where rowid=? and message_id=? and provider=? and model=? and input_version=? and embedded_at=? and dimensions=? and embedding_blob=? and exists(select 1 from messages m where m.id=message_embeddings.message_id and m.guild_id=? and m.channel_id=? and m.normalized_content=?)`, r.row, r.id, r.provider, r.model, r.basis, r.at, r.dim, r.old, r.guild, r.channel, r.source)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			_, err = tx.ExecContext(ctx, `delete from embedding_jobs where message_id=? and state='done' and provider=? and model=? and input_version=?`, r.id, r.provider, r.model, r.basis)
			if err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = ledger.ExecContext(ctx, "update meta set value=? where name='after'", batch[len(batch)-1].row)
	return err
}

// CompactRetiredSmall uses SQLite's own in-place VACUUM. It preserves the
// primary archive inode and all original evidence. No replacement archive or
// independently writable clone is installed. A WAL checkpoint may need to
// wait for readers; each retry releases the owner connection between checks.
func (s *Store) CompactRetiredSmall(ctx context.Context, receiptPath string) error {
	receiptInfo, err := os.Lstat(receiptPath)
	if err != nil {
		return err
	}
	if !receiptInfo.Mode().IsRegular() || receiptInfo.Mode().Perm()&0077 != 0 {
		return errors.New("invalid existing compact receipt")
	}
	fileInfo, err := os.Stat(s.path)
	if err != nil {
		return err
	}
	if os.SameFile(fileInfo, receiptInfo) {
		return errors.New("compact receipt aliases source")
	}
	// mode=rw forbids creating a missing receipt between the file probe and open.
	uri := url.URL{Scheme: "file", Path: receiptPath, RawQuery: "mode=rw"}
	ledger, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer ledger.Close()
	ledger.SetMaxOpenConns(1)
	var format, sourceBinding string
	var binding []string
	var parts []json.RawMessage
	var dev, inode uint64
	err = ledger.QueryRowContext(ctx, "select (select value from meta where name='format'),(select value from meta where name='source')").Scan(&format, &sourceBinding)
	if err != nil || format != "discrawl.small-retirement.v1" || json.Unmarshal([]byte(sourceBinding), &binding) != nil || len(binding) != 2 || json.Unmarshal([]byte(binding[0]), &parts) != nil || len(parts) != 5 || json.Unmarshal(parts[0], &dev) != nil || json.Unmarshal(parts[1], &inode) != nil || !sameNativeFile(fileInfo, dev, inode) {
		return errors.New("compaction source differs from custody receipt")
	}
	var status string
	if err = ledger.QueryRowContext(ctx, "select value from meta where name='status'").Scan(&status); err != nil {
		return err
	}
	if status != "complete" && status != "retained_source_evidence" {
		return errors.New("small retirement has not qualified")
	}
	var stage string
	err = ledger.QueryRowContext(ctx, "select value from meta where name='compact_stage'").Scan(&stage)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var retired int64
	if err = ledger.QueryRowContext(ctx, "select count(*) from retired").Scan(&retired); err != nil {
		return err
	}
	if stage == "complete" {
		var previous int64
		if err = ledger.QueryRowContext(ctx, "select value from meta where name='compact_retired_count'").Scan(&previous); err != nil {
			return err
		}
		if retired == previous {
			return nil
		}
		tx, err := ledger.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer rollback(tx)
		suffix := fmt.Sprintf("/%d", previous)
		if _, err = tx.ExecContext(ctx, "insert or ignore into meta select name||?, value from meta where name in ('compact_before','compact_after','compact_stage','compact_retired_count')", suffix); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "delete from meta where name in ('compact_before','compact_after','compact_stage','compact_retired_count')"); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		stage = ""
	}
	set := func(name, value string) error {
		_, err := ledger.ExecContext(ctx, "insert into meta values(?,?) on conflict(name) do update set value=excluded.value", name, value)
		return err
	}
	allocation := func() ([]byte, error) {
		allocated, free, err := nativeFileUsage(s.path)
		if err != nil {
			return nil, err
		}
		var pages, pageSize, freelist int64
		if err = s.db.QueryRowContext(ctx, `select (select page_count from pragma_page_count),(select page_size from pragma_page_size),(select freelist_count from pragma_freelist_count)`).Scan(&pages, &pageSize, &freelist); err != nil {
			return nil, err
		}
		st, err := os.Stat(s.path)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"at": time.Now().UTC().Format(time.RFC3339Nano), "allocated": allocated, "file_bytes": st.Size(), "free_on_volume": free, "page_size": pageSize, "page_count": pages, "freelist": freelist})
	}
	if stage != "checkpoint" {
		before, err := allocation()
		if err != nil {
			return err
		}
		st, err := os.Stat(s.path)
		if err != nil {
			return err
		}
		_, available, err := nativeFileUsage(s.path)
		if err != nil {
			return err
		}
		if available < st.Size()*2 {
			return errors.New("insufficient temporary space for sqlite vacuum")
		}
		if _, err = ledger.ExecContext(ctx, "insert or ignore into meta values('compact_before',?)", string(before)); err != nil {
			return err
		}
		if err = set("compact_stage", "vacuum"); err != nil {
			return err
		}
		var freePages int64
		if err = s.db.QueryRowContext(ctx, "pragma freelist_count").Scan(&freePages); err != nil {
			return err
		}
		alreadyVacuumed := false
		if stage == "vacuum" {
			var first string
			var old struct {
				Pages int64 `json:"page_count"`
				Free  int64 `json:"freelist"`
			}
			var current int64
			if err = ledger.QueryRowContext(ctx, "select value from meta where name='compact_before'").Scan(&first); err != nil {
				return err
			}
			if err = json.Unmarshal([]byte(first), &old); err != nil {
				return err
			}
			if err = s.db.QueryRowContext(ctx, "pragma page_count").Scan(&current); err != nil {
				return err
			}
			alreadyVacuumed = current < old.Pages && freePages < old.Free
		}
		if freePages > 0 && !alreadyVacuumed {
			// Leave this connection's normal temp_store setting intact after compaction.
			conn, err := s.db.Conn(ctx)
			if err != nil {
				return err
			}
			var previous int
			err = conn.QueryRowContext(ctx, "pragma temp_store").Scan(&previous)
			if err == nil {
				_, err = conn.ExecContext(ctx, "pragma temp_store=FILE")
			}
			if err == nil {
				_, err = conn.ExecContext(ctx, "vacuum")
			}
			_, restoreErr := conn.ExecContext(context.Background(), fmt.Sprintf("pragma temp_store=%d", previous))
			_ = conn.Close()
			if err != nil {
				return err
			}
			if restoreErr != nil {
				return restoreErr
			}
		}
		if now, err := os.Stat(s.path); err != nil || !os.SameFile(now, st) {
			return errors.New("vacuum changed archive identity")
		}
		if err = set("compact_stage", "checkpoint"); err != nil {
			return err
		}
	}
	for ctx.Err() == nil {
		var busy, remaining, checkpointed int64
		if err = s.db.QueryRowContext(ctx, "pragma wal_checkpoint(truncate)").Scan(&busy, &remaining, &checkpointed); err != nil {
			return err
		}
		if busy == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(4 * time.Second):
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	after, err := allocation()
	if err != nil {
		return err
	}
	if err = set("compact_after", string(after)); err != nil {
		return err
	}
	if err = set("compact_retired_count", fmt.Sprint(retired)); err != nil {
		return err
	}
	return set("compact_stage", "complete")
}
