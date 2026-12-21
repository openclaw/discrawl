package syncer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	discordclient "github.com/openclaw/discrawl/internal/discord"
	"github.com/openclaw/discrawl/internal/store"
)

const syncMessagesFailureOperation = "sync_messages"

const (
	tailMessageFailureOperation     = "tail_message"
	tailMessageFailureRelatedKind   = "message_event"
	tailMessageFailureLedgerTimeout = 250 * time.Millisecond
	durableNone                     = "none"
	durableLedger                   = "ledger"
	durableFallback                 = "fallback"
)

func (s *Syncer) recordChannelFailure(ctx context.Context, guildID, channelID string, failure error) error {
	if s == nil || s.store == nil || failure == nil {
		return nil
	}
	ledgerCtx, cancel := failureLedgerContext(ctx)
	defer cancel()
	ref := store.FailureRef{
		Operation: syncMessagesFailureOperation,
		Source:    "discord",
		GuildID:   guildID,
		ChannelID: channelID,
	}
	if errors.Is(failure, store.ErrCollectionScope) {
		return s.store.ResolveFailureWithReason(ledgerCtx, ref, "excluded_by_collection_policy")
	}
	// Record first so the failure history keeps every observation, then
	// settle a corroborated Unknown Channel answer as a provider outcome.
	if err := s.store.RecordFailure(ledgerCtx, ref, failure); err != nil {
		return err
	}
	if unavailableReason(failure) != "unknown_channel" || ctx == nil || ctx.Err() != nil {
		return nil
	}
	return s.settleUnknownChannelFailure(ctx, guildID, channelID, func(reason string) error {
		resolveCtx, cancelResolve := failureLedgerContext(ctx)
		defer cancelResolve()
		return s.store.ResolveFailureWithReason(resolveCtx, ref, reason)
	})
}

func (s *Syncer) resolveChannelFailures(ctx context.Context, guildID, channelID string) error {
	if s == nil || s.store == nil {
		return nil
	}
	ledgerCtx, cancel := failureLedgerContext(ctx)
	defer cancel()
	return s.store.ResolveFailures(ledgerCtx, store.FailureRef{
		Operation: syncMessagesFailureOperation,
		Source:    "discord",
		GuildID:   guildID,
		ChannelID: channelID,
	})
}

func failureLedgerContext(ctx context.Context) (context.Context, context.CancelFunc) {
	base := context.Background()
	if ctx != nil {
		base = context.WithoutCancel(ctx)
	}
	return context.WithTimeout(base, 5*time.Second)
}

func withFailureRecordError(failure, recordErr error) error {
	if recordErr == nil {
		return failure
	}
	return fmt.Errorf("%w (record failure ledger: %w)", failure, recordErr)
}

func (t *tailHandler) RecordTailFailure(failure discordclient.TailFailure) error {
	eventKind, messageEvent := store.NormalizeTailMessageEventKind(failure.EventType)
	if !messageEvent {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(failure.EventType)), "MESSAGE_") {
			return errors.New("record tail message failure: unsupported event type")
		}
		if t == nil || t.store == nil {
			return errors.New("metadata failure store unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), tailMessageFailureLedgerTimeout)
		defer cancel()
		cause := "metadata event handler failed"
		if failure.Code != "" {
			cause += " (" + failure.Code + ")"
		}
		ref := store.FailureRef{Operation: "tail_metadata", Source: "discord", GuildID: failure.GuildID, ChannelID: failure.ChannelID, RelatedKind: "gateway_event", RelatedID: failure.EventType + ":" + failure.UserID}
		if failure.EventType == "GUILD_MEMBER_REMOVE" {
			// Removal replay compares the member against this event's time.
			return t.store.RecordEventFailure(ctx, ref, errors.New(cause), failure.ReceivedAt)
		}
		return t.store.RecordFailure(ctx, ref, errors.New(cause))
	}
	failureKind, description, ok := store.TailMessageFailureDetails(failure.Kind)
	if !ok {
		return errors.New("record tail message failure: unsupported failure kind")
	}
	durableFailure := errors.New(description)
	if failure.Code != "" {
		durableFailure = fmt.Errorf("%w (%s)", durableFailure, failure.Code)
	}
	if failure.MessageID == "" {
		return errors.New("record tail message failure: missing message id")
	}
	if t == nil || t.store == nil {
		return errors.New("record tail message failure: missing store")
	}

	ref := tailMessageFailureIdentity(failure.GuildID, failure.ChannelID, failure.MessageID, eventKind)
	fallback := store.TailMessageFailureFallback{
		EventKind:   eventKind,
		FailureKind: failureKind,
		GuildID:     failure.GuildID,
		ChannelID:   failure.ChannelID,
		MessageID:   failure.MessageID,
	}

	var (
		diagnostics     store.FailurePersistenceDiagnostics
		ledgerElapsed   time.Duration
		fallbackElapsed time.Duration
	)
	durablePath := durableNone
	if !failure.ForceFallback {
		ledgerStartedAt := time.Now()
		timeout := t.failureLedgerTimeout
		if timeout <= 0 {
			timeout = tailMessageFailureLedgerTimeout
		}
		ledgerCtx, cancel := context.WithTimeout(context.Background(), timeout)
		var ledgerErr error
		diagnostics, ledgerErr = t.store.RecordFailureWithMessageScopeTimed(ledgerCtx, ref, durableFailure)
		cancel()
		ledgerElapsed = time.Since(ledgerStartedAt)
		if ledgerErr == nil {
			durablePath = durableLedger
		}
	}
	if durablePath == durableNone {
		fallbackStartedAt := time.Now()
		if err := t.store.PersistTailMessageFailureFallback(fallback); err == nil {
			durablePath = durableFallback
		}
		fallbackElapsed = time.Since(fallbackStartedAt)
	}
	t.logTailFailureDurability(failure, fallback, durablePath, diagnostics, ledgerElapsed, fallbackElapsed)
	if durablePath == durableNone {
		return errors.New("record tail message failure: no durable path succeeded")
	}
	return nil
}

func (t *tailHandler) logTailFailureDurability(
	failure discordclient.TailFailure,
	identity store.TailMessageFailureFallback,
	durablePath string,
	diagnostics store.FailurePersistenceDiagnostics,
	ledgerElapsed, fallbackElapsed time.Duration,
) {
	if t.logger == nil {
		return
	}
	t.logger.LogAttrs(
		context.Background(),
		slog.LevelWarn,
		"tail message failure durability",
		slog.String("event_type", identity.EventKind),
		slog.String("failure_kind", identity.FailureKind),
		slog.String("guild_id", failure.GuildID),
		slog.String("channel_id", failure.ChannelID),
		slog.String("message_id", failure.MessageID),
		slog.String("handler_stage", safeTailFailureStage(failure.HandlerStage)),
		slog.Duration("handler_stage_elapsed", failure.HandlerStageElapsed),
		slog.Duration("handler_elapsed", failure.HandlerElapsed),
		slog.String("join_outcome", safeTailFailureJoinOutcome(failure.JoinOutcome)),
		slog.Duration("join_elapsed", failure.JoinElapsed),
		slog.Bool("forced_fallback", failure.ForceFallback),
		slog.Bool("ledger_attempted", !failure.ForceFallback),
		slog.Bool("ledger_persisted", durablePath == durableLedger),
		slog.Duration("sql_pool_wait", diagnostics.PoolWait),
		slog.Duration("db_elapsed", diagnostics.DBElapsed),
		slog.Duration("ledger_elapsed", ledgerElapsed),
		slog.Time("ledger_deadline", diagnostics.ContextDeadline),
		slog.Int("sqlite_code", diagnostics.SQLiteCode),
		slog.Int("sqlite_category", diagnostics.SQLiteCategory),
		slog.Bool("fallback_attempted", durablePath != durableLedger),
		slog.Bool("fallback_persisted", durablePath == durableFallback),
		slog.Duration("fallback_elapsed", fallbackElapsed),
		slog.String("durable_path", durablePath),
	)
}

func safeTailFailureStage(stage discordclient.TailFailureStage) string {
	switch stage {
	case discordclient.TailFailureStageHandler,
		discordclient.TailFailureStageMessageUpdateRefetch,
		discordclient.TailFailureStageMessageBuild,
		discordclient.TailFailureStageCanonicalWrite,
		discordclient.TailFailureStageEventAppend,
		discordclient.TailFailureStageStateUpdate,
		discordclient.TailFailureStageCursorAdvance,
		discordclient.TailFailureStageCanonicalDelete,
		discordclient.TailFailureStageFailureResolution:
		return string(stage)
	default:
		return string(discordclient.TailFailureStageUnknown)
	}
}

func safeTailFailureJoinOutcome(outcome discordclient.TailFailureJoinOutcome) string {
	switch outcome {
	case discordclient.TailFailureJoinNotRequired,
		discordclient.TailFailureJoinJoined,
		discordclient.TailFailureJoinTimedOut:
		return string(outcome)
	default:
		return string(discordclient.TailFailureJoinNotRequired)
	}
}

func tailMessageFailureIdentity(guildID, channelID, messageID, eventKind string) store.FailureRef {
	return store.FailureRef{
		Operation:   tailMessageFailureOperation,
		Source:      "discord",
		GuildID:     guildID,
		ChannelID:   channelID,
		MessageID:   messageID,
		RelatedKind: tailMessageFailureRelatedKind,
		RelatedID:   eventKind,
	}
}

func (t *tailHandler) resolveMessageFailure(ctx context.Context, guildID, channelID, messageID, eventKind string) error {
	if t == nil || t.store == nil {
		return nil
	}
	discordclient.UpdateTailFailureStage(ctx, discordclient.TailFailureStageFailureResolution)
	eventKind, ok := store.NormalizeTailMessageEventKind(eventKind)
	if !ok {
		return errors.New("resolve tail message failure: unsupported event type")
	}
	ledgerCtx, cancel := failureLedgerContext(ctx)
	defer cancel()
	return t.store.ResolveFailureIdentity(
		ledgerCtx,
		tailMessageFailureIdentity(guildID, channelID, messageID, eventKind),
	)
}

func (s *Syncer) resolveTailMessageCreateFailuresForMessages(ctx context.Context, messages []*discordgo.Message, fallbackGuildID string) error {
	if s == nil || s.store == nil || len(messages) == 0 {
		return nil
	}
	type scope struct {
		guildID   string
		channelID string
	}
	messageIDs := map[scope][]string{}
	for _, message := range messages {
		if message == nil || message.ID == "" || message.ChannelID == "" {
			continue
		}
		guildID := message.GuildID
		if guildID == "" {
			guildID = fallbackGuildID
		}
		messageIDs[scope{guildID: guildID, channelID: message.ChannelID}] = append(
			messageIDs[scope{guildID: guildID, channelID: message.ChannelID}],
			message.ID,
		)
	}
	if len(messageIDs) == 0 {
		return nil
	}
	ledgerCtx, cancel := failureLedgerContext(ctx)
	defer cancel()
	for key, ids := range messageIDs {
		if err := s.store.ResolveMessageFailures(ledgerCtx, store.FailureRef{
			Operation:   tailMessageFailureOperation,
			Source:      "discord",
			GuildID:     key.guildID,
			ChannelID:   key.channelID,
			RelatedKind: tailMessageFailureRelatedKind,
			RelatedID:   "create",
		}, ids); err != nil {
			return err
		}
	}
	return nil
}

func tailMessageFailureRef(failure store.Failure) store.FailureRef {
	return store.FailureRef{
		Operation:   failure.Operation,
		Source:      failure.Source,
		GuildID:     failure.GuildID,
		ChannelID:   failure.ChannelID,
		MessageID:   failure.MessageID,
		RelatedKind: failure.RelatedKind,
		RelatedID:   failure.RelatedID,
	}
}

func validateTailMessageReplay(failure store.Failure, message *discordgo.Message) error {
	switch {
	case message == nil:
		return errors.New("exact message fetch returned no message")
	case message.ID == "":
		return errors.New("exact message fetch returned an empty message id")
	case message.ID != failure.MessageID:
		return errors.New("exact message fetch returned a different message id")
	case message.ChannelID == "":
		return errors.New("exact message fetch returned an empty channel id")
	case message.ChannelID != failure.ChannelID:
		return errors.New("exact message fetch returned a different channel id")
	case message.GuildID != "" && failure.GuildID != "" && message.GuildID != failure.GuildID:
		return errors.New("exact message fetch returned a different guild id")
	default:
		return nil
	}
}
