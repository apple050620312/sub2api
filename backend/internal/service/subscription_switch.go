package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrSubscriptionSwitchSameGroup        = infraerrors.BadRequest("SUBSCRIPTION_SWITCH_SAME_GROUP", "subscription is already in the target group")
	ErrSubscriptionSwitchPlatformMismatch = infraerrors.BadRequest("SUBSCRIPTION_SWITCH_PLATFORM_MISMATCH", "target group is on a different platform")
)

const subscriptionSwitchAuditAction = "subscription.switch_group"

// SubscriptionSwitchInput moves one subscription to another group on the same platform.
type SubscriptionSwitchInput struct {
	SubscriptionID int64
	TargetGroupID  int64
	ActorUserID    int64
	Notes          string
}

type SubscriptionSwitchResult struct {
	Subscription *UserSubscription
	FromGroupID  int64
	MovedAPIKeys int64
}

// SubscriptionSwitchAudit is the audit record written with each switch.
type SubscriptionSwitchAudit struct {
	ActorUserID    int64
	SubscriptionID int64
	UserID         int64
	FromGroupID    int64
	ToGroupID      int64
	MovedAPIKeys   int64
	Notes          string
}

// SubscriptionPlatformConflict lists a user's non-deleted subscriptions that
// share one platform (data created before the one-per-platform rule).
type SubscriptionPlatformConflict struct {
	UserID        int64              `json:"user_id"`
	UserEmail     string             `json:"user_email"`
	Platform      string             `json:"platform"`
	Subscriptions []UserSubscription `json:"subscriptions"`
}

// SubscriptionSwitchService lets admins change a subscription's group while the
// usage counters, windows, expiry and the user's API keys carry over.
type SubscriptionSwitchService struct {
	subscriptions *SubscriptionService
	groups        GroupRepository
	userSubs      UserSubscriptionRepository
	apiKeys       APIKeyRepository
	authCache     APIKeyAuthCacheInvalidator
	audit         func(context.Context, SubscriptionSwitchAudit) error
}

func NewSubscriptionSwitchService(subs *SubscriptionService, groups GroupRepository, userSubs UserSubscriptionRepository, apiKeys APIKeyRepository, authCache APIKeyAuthCacheInvalidator) *SubscriptionSwitchService {
	return &SubscriptionSwitchService{
		subscriptions: subs,
		groups:        groups,
		userSubs:      userSubs,
		apiKeys:       apiKeys,
		authCache:     authCache,
		audit:         insertSubscriptionSwitchAudit,
	}
}

func (s *SubscriptionSwitchService) Switch(ctx context.Context, in SubscriptionSwitchInput) (*SubscriptionSwitchResult, error) {
	var result SubscriptionSwitchResult
	err := s.subscriptions.withSubscriptionUpdateTx(ctx, func(txCtx context.Context) error {
		current, err := s.userSubs.GetByID(txCtx, in.SubscriptionID)
		if err != nil {
			return err
		}
		from, err := s.groups.GetByID(txCtx, current.GroupID)
		if err != nil {
			return fmt.Errorf("load current group: %w", err)
		}
		if err := s.userSubs.LockUserPlatform(txCtx, current.UserID, from.Platform); err != nil {
			return fmt.Errorf("lock subscription platform: %w", err)
		}
		sub, err := s.userSubs.GetByIDForUpdate(txCtx, in.SubscriptionID)
		if err != nil {
			return err
		}
		if sub.GroupID == in.TargetGroupID {
			return ErrSubscriptionSwitchSameGroup
		}
		target, err := s.groups.GetByID(txCtx, in.TargetGroupID)
		if err != nil {
			return fmt.Errorf("load target group: %w", err)
		}
		if !target.IsSubscriptionType() {
			return ErrGroupNotSubscriptionType
		}
		if target.Platform != from.Platform {
			return ErrSubscriptionSwitchPlatformMismatch
		}
		held, err := s.userSubs.ListByUserAndPlatform(txCtx, sub.UserID, target.Platform)
		if err != nil {
			return fmt.Errorf("list subscriptions on platform: %w", err)
		}
		for _, other := range held {
			if other.ID != sub.ID && other.GroupID == target.ID {
				return ErrSubscriptionAlreadyExists
			}
		}

		if err := s.userSubs.UpdateGroupID(txCtx, sub.ID, target.ID); err != nil {
			return fmt.Errorf("switch subscription group: %w", err)
		}
		moved, err := s.apiKeys.UpdateGroupIDByUserAndGroup(txCtx, sub.UserID, sub.GroupID, target.ID)
		if err != nil {
			return fmt.Errorf("move api keys: %w", err)
		}
		if err := s.audit(txCtx, SubscriptionSwitchAudit{
			ActorUserID: in.ActorUserID, SubscriptionID: sub.ID, UserID: sub.UserID,
			FromGroupID: sub.GroupID, ToGroupID: target.ID, MovedAPIKeys: moved, Notes: in.Notes,
		}); err != nil {
			return fmt.Errorf("write switch audit: %w", err)
		}
		result.FromGroupID = sub.GroupID
		result.MovedAPIKeys = moved
		return nil
	})
	if err != nil {
		return nil, err
	}

	sub, err := s.userSubs.GetByID(ctx, in.SubscriptionID)
	if err != nil {
		return nil, err
	}
	result.Subscription = sub
	invalidate := func(cacheCtx context.Context) {
		for _, groupID := range []int64{result.FromGroupID, sub.GroupID} {
			if err := s.subscriptions.invalidateSubscriptionCaches(sub.UserID, groupID); err != nil {
				slog.Warn("subscription_switch_cache_invalidation_failed", "subscription_id", sub.ID, "group_id", groupID, "error", err)
			}
		}
		if s.authCache != nil {
			s.authCache.InvalidateAuthCacheByUserID(cacheCtx, sub.UserID)
		}
	}
	// Inside a caller's transaction, invalidating now could reload the
	// pre-commit rows into cache; wait for the commit instead.
	if tx := dbent.TxFromContext(ctx); tx != nil {
		tx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				invalidate(context.WithoutCancel(commitCtx))
				return nil
			})
		})
	} else {
		invalidate(ctx)
	}
	return &result, nil
}

func (s *SubscriptionSwitchService) ListPlatformConflicts(ctx context.Context) ([]SubscriptionPlatformConflict, error) {
	return s.userSubs.ListPlatformConflicts(ctx)
}

func insertSubscriptionSwitchAudit(ctx context.Context, entry SubscriptionSwitchAudit) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return errors.New("transaction required")
	}
	var actor any
	role := "system"
	if entry.ActorUserID > 0 {
		actor, role = entry.ActorUserID, "admin"
	}
	_, err := tx.Client().ExecContext(ctx, `
		INSERT INTO audit_logs (actor_user_id, actor_role, action, extra)
		VALUES ($1, $9, $2, jsonb_build_object(
			'subscription_id', $3::bigint, 'user_id', $4::bigint, 'from_group_id', $5::bigint,
			'to_group_id', $6::bigint, 'moved_api_keys', $7::bigint, 'notes', $8::text))
	`, actor, subscriptionSwitchAuditAction, entry.SubscriptionID, entry.UserID, entry.FromGroupID, entry.ToGroupID, entry.MovedAPIKeys, entry.Notes, role)
	return err
}
