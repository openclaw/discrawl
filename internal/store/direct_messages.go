package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/openclaw/discrawl/internal/store/storedb"
)

const DirectMessageGuildID = "@me"

// An event can survive a snapshot replacement that removed its message.
const misplacedDMRowsSQL = `exists(
	select 1 from messages where channel_id=c.id and guild_id<>?1
	union all select 1 from message_events where channel_id=c.id and guild_id<>?1
	union all select 1 from message_attachments where channel_id=c.id and guild_id<>?1
	union all select 1 from mention_events where channel_id=c.id and guild_id<>?1
	union all select 1 from message_embedding_history where channel_id=c.id and guild_id<>?1
	union all select 1 from attachment_text_history where channel_id=c.id and guild_id<>?1
)`

// Check the catalog in one query, even when Discord has evicted the cached routes.
func (s *Store) MisplacedDMChannels(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `select c.id from channels c where c.guild_id=?1 and c.deleted_at is null and `+misplacedDMRowsSQL, DirectMessageGuildID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func inferredDesktopChannel(payload string) bool {
	raw, ok := decodeRawObject(payload)
	return ok && raw["source"] == "discord_desktop" && raw["kind"] == nil && raw["type"] == nil
}

// Snapshot replacement can leave provider messages without their catalog
// row. A cached navigation hint cannot reclassify those messages.
func hasProviderMessages(ctx context.Context, db storedb.DBTX, id string) (bool, error) {
	var found bool
	err := db.QueryRowContext(ctx, `select exists(
		select 1 from messages where channel_id=?1 and guild_id<>?2
			and case when json_valid(raw_json) then json_extract(raw_json,'$.source') end is not 'discord_desktop'
		union all select 1 from message_events where channel_id=?1 and guild_id<>?2 and event_type<>'wiretap'
	)`, id, DirectMessageGuildID).Scan(&found)
	return found, err
}

type DMRouteStatus struct {
	Allowed bool
	Repair  bool
}

func (s *Store) CachedDMRoute(ctx context.Context, id string) (DMRouteStatus, error) {
	var guild, raw string
	var deleted bool
	err := s.db.QueryRowContext(ctx, "select guild_id,raw_json,deleted_at is not null from channels where id=?", id).Scan(&guild, &raw, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return cachedDMRoute(ctx, s.db, id, "", "", false)
	}
	if err != nil || deleted {
		return DMRouteStatus{}, err
	}
	return cachedDMRoute(ctx, s.db, id, guild, raw, true)
}

// Use the same ownership check before checkpointing a page and inside
// the transaction that changes the channel and its projections.
func cachedDMRoute(ctx context.Context, db storedb.DBTX, id, guild, raw string, exists bool) (DMRouteStatus, error) {
	if exists && guild != DirectMessageGuildID && !inferredDesktopChannel(raw) {
		return DMRouteStatus{}, nil
	}
	if provider, err := hasProviderMessages(ctx, db, id); err != nil || provider {
		return DMRouteStatus{}, err
	}
	if exists && guild != DirectMessageGuildID {
		return DMRouteStatus{Allowed: true, Repair: true}, nil
	}
	var misplaced bool
	err := db.QueryRowContext(ctx, "select "+misplacedDMRowsSQL+" from (select ?2 as id) c", DirectMessageGuildID, id).Scan(&misplaced)
	return DMRouteStatus{Allowed: true, Repair: misplaced}, err
}

// Old imports could infer guild membership from a link in message content.
// Correct the channel and all its export and search scopes atomically. Keep
// provider payloads, message revisions and extracted content intact.
func moveChannelToDirectMessages(ctx context.Context, tx *sql.Tx, channelID string) error {
	for _, table := range []string{"messages", "message_events", "message_attachments", "mention_events", "message_embedding_history", "attachment_text_history"} {
		if _, err := tx.ExecContext(ctx, "update "+table+" set guild_id=? where channel_id=? and guild_id<>?", DirectMessageGuildID, channelID, DirectMessageGuildID); err != nil {
			return err
		}
	}
	return nil
}

type DirectMessageConversationOptions struct {
	With  string
	Limit int
}

type DirectMessageConversationRow struct {
	ChannelID      string    `json:"channel_id"`
	Name           string    `json:"name"`
	MessageCount   int       `json:"message_count"`
	AuthorCount    int       `json:"author_count"`
	FirstMessageAt time.Time `json:"first_message_at,omitzero"`
	LastMessageAt  time.Time `json:"last_message_at,omitzero"`
}

func (s *Store) DirectMessageConversations(ctx context.Context, opts DirectMessageConversationOptions) ([]DirectMessageConversationRow, error) {
	args := []any{DirectMessageGuildID}
	clauses := []string{"c.guild_id = ?"}
	if with := strings.TrimSpace(opts.With); with != "" {
		clauses = append(clauses, `(
			c.id = ? or c.name = ? or c.name like ? or exists (
				select 1
				from messages mx
				where mx.guild_id = ?
				  and mx.channel_id = c.id
				  and (
					mx.author_id = ?
					or coalesce(json_extract(mx.raw_json, '$.author.username'), '') = ?
					or coalesce(json_extract(mx.raw_json, '$.author.global_name'), '') = ?
					or coalesce(json_extract(mx.raw_json, '$.author.username'), '') like ?
					or coalesce(json_extract(mx.raw_json, '$.author.global_name'), '') like ?
				  )
			)
		)`)
		like := "%" + with + "%"
		args = append(args, with, with, like, DirectMessageGuildID, with, with, with, like, like)
	}

	query := `
		select
			c.id,
			c.name,
			count(m.id),
			count(distinct m.author_id),
			coalesce(min(m.created_at), ''),
			coalesce(max(m.created_at), '')
		from channels c
		left join messages m on m.guild_id = c.guild_id and m.channel_id = c.id
		where ` + strings.Join(clauses, " and ") + `
		group by c.id, c.name
		order by coalesce(max(m.created_at), '') desc, c.name
	`
	if opts.Limit > 0 {
		query += ` limit ?`
		args = append(args, opts.Limit)
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []DirectMessageConversationRow{}
	for rows.Next() {
		var row DirectMessageConversationRow
		var first string
		var last string
		if err := rows.Scan(&row.ChannelID, &row.Name, &row.MessageCount, &row.AuthorCount, &first, &last); err != nil {
			return nil, err
		}
		row.FirstMessageAt = parseTime(first)
		row.LastMessageAt = parseTime(last)
		out = append(out, row)
	}
	return out, rows.Err()
}
