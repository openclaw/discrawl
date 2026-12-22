package store

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPruneReceiptsPreservesBoundariesAndFeedAnchors(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "archive.db")
	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	_, err = s.DB().ExecContext(ctx, `
	insert into entity_check_history(table_name,row_key,check_kind,checked_at,outcome) values
	('messages','["a"]','observed','1','unchanged'),
	('messages','["a"]','observed','2','unchanged'),
	('messages','["a"]','observed','3','unchanged'),
	('messages','["b"]','observed','4','changed'),
	('messages','["a"]','observed','5','unchanged'),
	('messages','["b"]','observed','6','unchanged'),
	('messages','["a"]','observed','7','changed'),
	('messages','["a"]','observed','8','unchanged'),
	('messages','["a"]','observation_started','9','requested'),
	('messages','["b"]','observed','10','unchanged'),
	('members','["a"]','observed','11','unchanged'),
	('messages','["b"]','observed','12','failed');
	update change_feed_meta set compacted_through=(select seq from change_log where table_name='entity_check_history' and row_key='[2]'),
	compacted_entry=(select `+changeEntryDigestSQL+` from change_log where table_name='entity_check_history' and row_key='[2]');
	delete from change_log where seq<=(select compacted_through from change_feed_meta);
	update change_feed_tables set generation_seq=(select seq from change_log where table_name='entity_check_history' and row_key='[3]') where table_name='messages'`)
	require.NoError(t, err)
	for _, apply := range []bool{false, true} {
		n, err := PruneReceipts(ctx, path, apply)
		require.NoError(t, err)
		require.EqualValues(t, 3, n)
	}
	var ids, deleted string
	require.NoError(t, s.DB().QueryRowContext(ctx, `select group_concat(check_id order by check_id) from entity_check_history`).Scan(&ids))
	require.Equal(t, "1,2,3,4,7,8,9,11,12", ids)
	require.NoError(t, s.DB().QueryRowContext(ctx, `select group_concat(row_key order by seq) from change_log where table_name='entity_check_history' and op='d'`).Scan(&deleted))
	require.Equal(t, "[5],[6],[10]", deleted)
	_, err = s.DB().ExecContext(ctx, `drop trigger change_feed_entity_check_history_ad`)
	require.NoError(t, err)
	_, err = PruneReceipts(ctx, path, true)
	require.ErrorContains(t, err, "current archive change feed")
}

func TestPruneReceiptsResumesAfterFailedBatch(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "archive.db")
	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	_, err = s.DB().ExecContext(ctx, `with recursive seq(n) as (values(1) union all select n+1 from seq where n<?)
	insert into entity_check_history(table_name,row_key,check_kind,checked_at,outcome)
	select 'messages','["a"]','observed',n,'unchanged' from seq`, receiptBatchSize+5)
	require.NoError(t, err)
	_, err = s.DB().ExecContext(ctx, `create trigger interrupt_prune before delete on entity_check_history
	when old.check_id=(select max(check_id)-1 from entity_check_history) begin select raise(abort,'interrupted'); end`)
	require.NoError(t, err)
	n, err := PruneReceipts(ctx, path, true)
	require.ErrorContains(t, err, "interrupted")
	require.EqualValues(t, receiptBatchSize-2, n)
	var through, pending int64
	require.NoError(t, s.DB().QueryRowContext(ctx, `select through_id,check_id from receipt_prune_scan,receipt_prune_pending where row_key='["a"]'`).Scan(&through, &pending))
	require.EqualValues(t, receiptBatchSize, through)
	require.Equal(t, through, pending)
	n, err = PruneReceipts(ctx, path, false)
	require.NoError(t, err)
	require.EqualValues(t, 5, n)
	_, err = s.DB().ExecContext(ctx, `drop trigger interrupt_prune`)
	require.NoError(t, err)
	for _, want := range []int64{5, 0} {
		n, err = PruneReceipts(ctx, path, true)
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
	var tables int
	require.NoError(t, s.DB().QueryRowContext(ctx, `select count(*) from sqlite_schema where name in ('receipt_prune_pending','receipt_prune_scan')`).Scan(&tables))
	require.Zero(t, tables)
}

func TestPruneReceiptsKeepsLatestCheckAcrossClockRollback(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "archive.db")
	s, err := Open(ctx, path)
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	tx, err := s.DB().BeginTx(ctx, nil)
	require.NoError(t, err)
	defer rollback(tx)
	for _, stamp := range []string{"10:00", "12:00", "10:30", "11:00"} {
		require.NoError(t, recordCheckTx(ctx, tx, "messages", checkObserved, stamp, stamp, "unchanged", "1"))
	}
	require.NoError(t, tx.Commit())
	for _, apply := range []bool{false, true} {
		n, err := PruneReceipts(ctx, path, apply)
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
	}
	var times string
	require.NoError(t, s.DB().QueryRowContext(ctx, `select group_concat(checked_at order by check_id) from entity_check_history`).Scan(&times))
	require.Equal(t, "10:00,12:00,11:00", times)
}
