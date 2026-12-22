package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const receiptBatchSize = 2000

// PruneReceipts previews by default. A failed apply reports only committed deletes.
func PruneReceipts(ctx context.Context, path string, apply bool) (int64, error) {
	var s *Store
	var err error
	if apply {
		base, openErr := openBaseStore(ctx, path)
		if openErr != nil {
			return 0, openErr
		}
		s, err = existingStore(ctx, path, base, nil)
	} else {
		s, err = OpenReadOnly(ctx, path)
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = s.Close() }()
	current, err := changeFeedCurrent(ctx, s.db)
	if err != nil {
		return 0, err
	}
	if !current {
		return 0, errors.New("receipt pruning requires a current archive change feed")
	}
	var head, after, total int64
	if err := s.db.QueryRowContext(ctx, `select coalesce(max(check_id),0) from entity_check_history`).Scan(&head); err != nil {
		return 0, err
	}
	pending := make(map[string]int64)
	for after < head {
		next, count, err := s.pruneReceiptBatch(ctx, after, head, pending, apply)
		if err != nil {
			return total, NormalizeContextError(ctx, err)
		}
		total += count
		after = next
	}
	return total, nil
}

func (s *Store) pruneReceiptBatch(ctx context.Context, after, head int64, pending map[string]int64, apply bool) (int64, int64, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !apply})
	if err != nil {
		return 0, 0, err
	}
	defer rollback(tx)
	previous := "null"
	if apply {
		if _, err = tx.ExecContext(ctx, `create table if not exists receipt_prune_pending (
			row_key text primary key, check_id integer not null
		) without rowid;
		create table if not exists receipt_prune_scan (
			singleton integer primary key check(singleton=1), through_id integer not null
		)`); err != nil {
			return 0, 0, err
		}
		if err = tx.QueryRowContext(ctx, `select coalesce((select through_id from receipt_prune_scan where singleton=1),0)`).Scan(&after); err != nil {
			return 0, 0, err
		}
		previous = "(select p.check_id from receipt_prune_pending p where p.row_key=h.row_key)"
		pending = make(map[string]int64)
	}
	rows, err := tx.QueryContext(ctx, `select check_id, row_key, outcome='unchanged',
		table_name='messages' and check_kind='observed', `+previous+`
		from entity_check_history h where check_id>? and check_id<=?
		order by check_id limit ?`, after, head, receiptBatchSize)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = rows.Close() }()
	var ids []any
	var seen int
	for rows.Next() {
		var key string
		var unchanged, message bool
		var saved sql.NullInt64
		if err := rows.Scan(&after, &key, &unchanged, &message, &saved); err != nil {
			return 0, 0, err
		}
		seen++
		if !message {
			continue
		}
		// The next receipt proves the previous one was not the last. Zero
		// marks a first or non-repeat check, which must survive every rerun.
		prior, known := pending[key]
		if !known && saved.Valid {
			prior, known = saved.Int64, true
		}
		if prior != 0 {
			ids = append(ids, prior)
		}
		if known && unchanged {
			pending[key] = after
		} else {
			pending[key] = 0
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if seen < receiptBatchSize {
		after = head
	}
	count, err := pruneReceiptIDs(ctx, tx, ids, apply)
	if err != nil || !apply {
		return after, count, err
	}
	if after == head {
		_, err = tx.ExecContext(ctx, `drop table receipt_prune_scan; drop table receipt_prune_pending`)
	} else {
		values, marshalErr := json.Marshal(pending)
		if marshalErr != nil {
			return 0, 0, marshalErr
		}
		if _, err = tx.ExecContext(ctx, `insert or replace into receipt_prune_pending(row_key,check_id)
			select key,value from json_each(?)`, string(values)); err == nil {
			_, err = tx.ExecContext(ctx, `insert or replace into receipt_prune_scan(singleton,through_id) values(1,?)`, after)
		}
	}
	if err != nil {
		return 0, 0, err
	}
	return after, count, tx.Commit()
}

func pruneReceiptIDs(ctx context.Context, tx *sql.Tx, ids []any, apply bool) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	const eligible = ` from entity_check_history
		where table_name='messages' and check_kind='observed' and outcome='unchanged'
		and not exists (
			select 1 from entity_checks c where c.table_name='messages' and c.check_kind='observed'
			and c.row_key=entity_check_history.row_key and c.checked_at=entity_check_history.checked_at
		)
		and check_id not in (
			select json_extract(json_extract(compacted_entry,'$[2]'),'$[0]') from change_feed_meta
				where json_extract(compacted_entry,'$[0]')='entity_check_history'
			union all
			select json_extract(row_key,'$[0]') from change_log
				where seq in (select generation_seq from change_feed_tables) and table_name='entity_check_history'
		) and check_id in (`
	filter := eligible + placeholders(len(ids)) + ")"
	if !apply {
		var count int64
		err := tx.QueryRowContext(ctx, "select count(*)"+filter, ids...).Scan(&count)
		return count, err
	}
	current, err := changeFeedTableCurrent(ctx, tx, "entity_check_history")
	if err != nil {
		return 0, err
	}
	if !current {
		return 0, errors.New("receipt change feed is no longer current")
	}
	result, err := tx.ExecContext(ctx, "delete"+filter, ids...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
