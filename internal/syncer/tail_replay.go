package syncer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/openclaw/discrawl/internal/store"
)

const (
	TailMessageReplayLimit   = 25
	tailMessageReplayTimeout = 30 * time.Second
)

var (
	errTailMessageReplayPolicyDeferred  = errors.New("tail message replay policy deferred")
	errTailMessageReplayIncomplete      = errors.New("tail message replay identity is incomplete")
	errTailMessageReplayClientMissing   = errors.New("tail message replay client is unavailable")
	errTailMessageReplayFetch           = errors.New("tail message replay exact fetch failed")
	errTailMessageReplayIdentity        = errors.New("tail message replay identity validation failed")
	errTailMessageReplayMutation        = errors.New("tail message replay mutation build failed")
	errTailMessageReplayUpsert          = errors.New("tail message replay canonical upsert failed")
	errTailMessageReplayCursor          = errors.New("tail message replay cursor advance failed")
	errTailMessageReplayDeleteCanonical = errors.New("tail message replay canonical delete failed")
)

type TailMessageReplayStats struct {
	OutOfScope     int `json:"out_of_scope"`
	Unavailable    int `json:"unavailable"`
	Candidates     int `json:"candidates"`
	Recovered      int `json:"recovered"`
	Deferred       int `json:"deferred"`
	PolicyDeferred int `json:"policy_deferred"`
}

type tailMessageReplayStats = TailMessageReplayStats

func (s *Syncer) ReplayTailMessageFailures(ctx context.Context, guildIDs []string, limit int) (TailMessageReplayStats, error) {
	if limit <= 0 || limit > TailMessageReplayLimit {
		return TailMessageReplayStats{}, fmt.Errorf(
			"tail message replay limit must be between 1 and %d",
			TailMessageReplayLimit,
		)
	}
	return s.replayTailMessageFailures(ctx, guildIDs, limit)
}

func (s *Syncer) replayTailMessageFailures(ctx context.Context, guildIDs []string, limit int) (tailMessageReplayStats, error) {
	return s.replayTailMessages(ctx, guildIDs, limit, true)
}

// replayTailMessages recovers individual failed messages. advanceCursor is
// false for automatic tail repair: an exact recovery proves one message, not
// the history before it, so it must not move the channel's history frontier.
func (s *Syncer) replayTailMessages(ctx context.Context, guildIDs []string, limit int, advanceCursor bool) (tailMessageReplayStats, error) {
	ctx = withAttachmentScopeGuard(ctx, s.attachmentScopeGuard())
	stats := tailMessageReplayStats{}
	if s == nil || s.store == nil {
		return stats, nil
	}
	if err := s.importTailMessageFailureFallbacks(ctx); err != nil {
		return stats, err
	}
	candidates, err := s.store.ListFailureReplayCandidatesMatchingRelatedIDs(
		ctx,
		store.FailureRef{
			Operation:   tailMessageFailureOperation,
			Source:      "discord",
			RelatedKind: tailMessageFailureRelatedKind,
		},
		guildIDs,
		[]string{"create", "update", "delete"},
		limit,
	)
	if err != nil {
		return stats, err
	}
	stats.Candidates = len(candidates)
	resolver := &tailHandler{store: s.store, client: s.client, guilds: makeGuildSet(guildIDs), exclusions: s.channelExclusions}
	if s.channelExclusions.configured() {
		if err := resolver.seedChannelExclusions(ctx); err != nil {
			return stats, err
		}
	}
	for _, failure := range candidates {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		ref := tailMessageFailureRef(failure)
		eventKind, eventAware := tailMessageReplayEventKind(failure)
		if !eventAware {
			if err := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayPolicyDeferred); err != nil {
				return stats, err
			}
			stats.PolicyDeferred++
			continue
		}
		if failure.GuildID == "" || failure.ChannelID == "" || failure.MessageID == "" {
			if err := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayIncomplete); err != nil {
				return stats, err
			}
			stats.Deferred++
			continue
		}
		if eventKind == "delete" {
			if err := s.replayTailMessageDelete(ctx, failure); err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return stats, ctxErr
				}
				if recordErr := s.recordTailMessageReplayFailure(
					ctx,
					ref,
					errTailMessageReplayDeleteCanonical,
				); recordErr != nil {
					return stats, recordErr
				}
				stats.Deferred++
				continue
			}
			stats.Recovered++
			continue
		}
		if s.channelExclusions.configured() {
			allowed, err := resolver.allowMessageChannel(ctx, failure.GuildID, failure.ChannelID)
			if err != nil {
				if recordErr := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayPolicyDeferred); recordErr != nil {
					return stats, recordErr
				}
				stats.PolicyDeferred++
				continue
			}
			if !allowed {
				if err := s.store.ResolveFailureGeneration(ctx, failure, "excluded_by_collection_policy"); err != nil {
					return stats, err
				}
				stats.OutOfScope++
				continue
			}
		} else if err := s.requirePersistedScope(ctx, failure.ChannelID); err != nil {
			// A known channel or ancestor tombstone ends collection before
			// the replay fetch, even without configured exclusions.
			if !errors.Is(err, store.ErrCollectionScope) {
				return stats, err
			}
			if err := s.resolveReplayExclusion(ctx, failure, &stats); err != nil {
				return stats, err
			}
			continue
		}
		if s.client == nil {
			if err := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayClientMissing); err != nil {
				return stats, err
			}
			stats.Deferred++
			continue
		}
		fetchCtx, cancel := context.WithTimeout(ctx, tailMessageReplayTimeout)
		started := time.Now()
		message, fetchErr := s.client.ChannelMessage(fetchCtx, failure.ChannelID, failure.MessageID)
		cancel()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stats, ctxErr
		}
		if fetchErr != nil {
			var rest *discordgo.RESTError
			if errors.As(fetchErr, &rest) && rest.Response != nil && rest.Response.StatusCode == http.StatusNotFound && rest.Message != nil && (rest.Message.Code == 10003 || rest.Message.Code == 10008) {
				if err := s.store.ResolveFailureGeneration(ctx, failure, "provider_unavailable_404"); err != nil {
					return stats, err
				}
				stats.Unavailable++
				continue
			}
			if err := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayFetch); err != nil {
				return stats, err
			}
			stats.Deferred++
			continue
		}
		if err := validateTailMessageReplay(failure, message); err != nil {
			if recordErr := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayIdentity); recordErr != nil {
				return stats, recordErr
			}
			stats.Deferred++
			continue
		}
		if message.GuildID == "" {
			message.GuildID = failure.GuildID
		}
		mutation, err := buildMessageMutation(ctx, message, "", failure.GuildID, s.tailEmbeddings, s.attachmentTextEnabled)
		if errors.Is(err, store.ErrCollectionScope) {
			if err := s.resolveReplayExclusion(ctx, failure, &stats); err != nil {
				return stats, err
			}
			continue
		}
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return stats, ctxErr
			}
			if recordErr := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayMutation); recordErr != nil {
				return stats, recordErr
			}
			stats.Deferred++
			continue
		}
		mutation.Options.ScopePolicy = resolver.scopePolicy()
		mutation.Options.PreserveNewer = true
		mutation.Options.ObservationStartedAt = started
		mutation.Options.AppendEvent = true
		mutation.Options.DeduplicateEvent = true
		mutation.EventType = "snapshot"
		if err := s.store.UpsertMessages(ctx, []store.MessageMutation{mutation}); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return stats, ctxErr
			}
			// Scope can change between building and the transactional guard.
			if errors.Is(err, store.ErrCollectionScope) {
				if err := s.resolveReplayExclusion(ctx, failure, &stats); err != nil {
					return stats, err
				}
				continue
			}
			if recordErr := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayUpsert); recordErr != nil {
				return stats, recordErr
			}
			stats.Deferred++
			continue
		}
		// Automatic repair keeps the history frontier for ordinary REST repair.
		if err := s.advanceReplayCursor(ctx, failure, advanceCursor); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return stats, ctxErr
			}
			if recordErr := s.recordTailMessageReplayFailure(ctx, ref, errTailMessageReplayCursor); recordErr != nil {
				return stats, recordErr
			}
			stats.Deferred++
			continue
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stats, ctxErr
		}
		if err := s.resolveTailMessageReplay(ctx, failure); err != nil {
			return stats, err
		}
		stats.Recovered++
	}
	if stats.Candidates > 0 && s.logger != nil {
		s.logger.Info(
			"tail message replay completed",
			"candidates", stats.Candidates,
			"recovered", stats.Recovered,
			"deferred", stats.Deferred,
			"policy_deferred", stats.PolicyDeferred,
		)
	}
	return stats, nil
}

func tailMessageReplayEventKind(failure store.Failure) (string, bool) {
	if failure.RelatedKind != tailMessageFailureRelatedKind {
		return "", false
	}
	return store.NormalizeTailMessageEventKind(failure.RelatedID)
}

func (s *Syncer) resolveReplayExclusion(ctx context.Context, failure store.Failure, stats *tailMessageReplayStats) error {
	if err := s.store.ResolveFailureGeneration(ctx, failure, "excluded_by_collection_policy"); err != nil {
		return err
	}
	stats.OutOfScope++
	return nil
}

func (s *Syncer) advanceReplayCursor(ctx context.Context, failure store.Failure, advance bool) error {
	if !advance {
		return nil
	}
	return s.store.AdvanceChannelLatestMessageID(ctx, failure.ChannelID, failure.MessageID)
}

func (s *Syncer) replayTailMessageDelete(ctx context.Context, failure store.Failure) error {
	if err := s.store.MarkMessageDeletedWithoutEvent(
		ctx,
		failure.GuildID,
		failure.ChannelID,
		failure.MessageID,
	); err != nil {
		return err
	}
	return s.resolveTailMessageReplay(ctx, failure)
}

func (s *Syncer) recordTailMessageReplayFailure(ctx context.Context, ref store.FailureRef, failure error) error {
	ledgerCtx, cancel := failureLedgerContext(ctx)
	defer cancel()
	return s.store.RecordFailure(ledgerCtx, ref, failure)
}

// resolveTailMessageReplay resolves only the failure generation this replay
// read; a newer failure for the same message recorded meanwhile stays pending.
func (s *Syncer) resolveTailMessageReplay(ctx context.Context, failure store.Failure) error {
	ledgerCtx, cancel := failureLedgerContext(ctx)
	defer cancel()
	return s.store.ResolveFailureGeneration(ledgerCtx, failure, "exact_message_reconciled")
}
