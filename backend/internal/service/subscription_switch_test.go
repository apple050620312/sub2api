//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type switchAPIKeyRepoStub struct {
	APIKeyRepository
	calls [][3]int64
	moved int64
}

func (r *switchAPIKeyRepoStub) UpdateGroupIDByUserAndGroup(_ context.Context, userID, oldGroupID, newGroupID int64) (int64, error) {
	r.calls = append(r.calls, [3]int64{userID, oldGroupID, newGroupID})
	return r.moved, nil
}

type switchAuthCacheStub struct{ users []int64 }

func (s *switchAuthCacheStub) InvalidateAuthCacheByKey(context.Context, string) {}
func (s *switchAuthCacheStub) InvalidateAuthCacheByUserID(_ context.Context, userID int64) {
	s.users = append(s.users, userID)
}
func (s *switchAuthCacheStub) InvalidateAuthCacheByGroupID(context.Context, int64) {}

func (s *platformSubRepoStub) UpdateGroupID(_ context.Context, subscriptionID, groupID int64) error {
	sub := s.byID[subscriptionID]
	if sub == nil {
		return ErrSubscriptionNotFound
	}
	delete(s.byUserGroup, s.key(sub.UserID, sub.GroupID))
	sub.GroupID = groupID
	s.byUserGroup[s.key(sub.UserID, groupID)] = sub
	return nil
}

func (s *platformSubRepoStub) ListPlatformConflicts(context.Context) ([]SubscriptionPlatformConflict, error) {
	return nil, nil
}

type switchFixture struct {
	svc    *SubscriptionSwitchService
	repo   *platformSubRepoStub
	keys   *switchAPIKeyRepoStub
	auth   *switchAuthCacheStub
	audits []SubscriptionSwitchAudit
}

func newSwitchFixture(t *testing.T) *switchFixture {
	t.Helper()
	subs, repo := newPlatformGuardFixture()
	repo.groups[4] = &Group{ID: 4, Name: "Basic", Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard}
	f := &switchFixture{repo: repo, keys: &switchAPIKeyRepoStub{moved: 2}, auth: &switchAuthCacheStub{}}
	f.svc = NewSubscriptionSwitchService(subs, &platformGroupRepoStub{groups: repo.groups}, repo, f.keys, f.auth)
	f.svc.audit = func(_ context.Context, entry SubscriptionSwitchAudit) error {
		f.audits = append(f.audits, entry)
		return nil
	}
	return f
}

func TestSwitch_KeepsUsageWindowsAndExpiry(t *testing.T) {
	f := newSwitchFixture(t)
	now := time.Now()
	daily, weekly, monthly := now.Add(-2*time.Hour), now.Add(-48*time.Hour), now.Add(-240*time.Hour)
	expires := now.AddDate(0, 0, 12)
	f.repo.seed(&UserSubscription{
		ID: 10, UserID: 7, GroupID: 1, Status: SubscriptionStatusActive, StartsAt: now.AddDate(0, 0, -18), ExpiresAt: expires,
		DailyUsageUSD: 3, WeeklyUsageUSD: 9, MonthlyUsageUSD: 20,
		DailyWindowStart: &daily, WeeklyWindowStart: &weekly, MonthlyWindowStart: &monthly,
	})

	result, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 2, ActorUserID: 1, Notes: "upgrade"})
	require.NoError(t, err)
	got := f.repo.byID[10]
	require.Equal(t, int64(2), got.GroupID)
	require.Equal(t, 3.0, got.DailyUsageUSD)
	require.Equal(t, 9.0, got.WeeklyUsageUSD)
	require.Equal(t, 20.0, got.MonthlyUsageUSD)
	require.Equal(t, daily, *got.DailyWindowStart)
	require.Equal(t, weekly, *got.WeeklyWindowStart)
	require.Equal(t, monthly, *got.MonthlyWindowStart)
	require.Equal(t, expires, got.ExpiresAt)
	require.Equal(t, SubscriptionStatusActive, got.Status)
	require.Equal(t, int64(1), result.FromGroupID)
	require.Len(t, f.audits, 1)
	require.Equal(t, SubscriptionSwitchAudit{ActorUserID: 1, SubscriptionID: 10, UserID: 7, FromGroupID: 1, ToGroupID: 2, MovedAPIKeys: 2, Notes: "upgrade"}, f.audits[0])
}

func TestSwitch_MovesAPIKeys(t *testing.T) {
	f := newSwitchFixture(t)
	seedPlatformSub(f.repo, 10, 7, 1, SubscriptionStatusActive)

	result, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 2})
	require.NoError(t, err)
	require.Equal(t, [][3]int64{{7, 1, 2}}, f.keys.calls)
	require.Equal(t, int64(2), result.MovedAPIKeys)
}

func TestSwitch_RejectsCrossPlatform(t *testing.T) {
	f := newSwitchFixture(t)
	seedPlatformSub(f.repo, 10, 7, 1, SubscriptionStatusActive)
	_, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 3})
	require.True(t, errors.Is(err, ErrSubscriptionSwitchPlatformMismatch), "got %v", err)
	require.Empty(t, f.keys.calls)
}

func TestSwitch_RejectsSameGroup(t *testing.T) {
	f := newSwitchFixture(t)
	seedPlatformSub(f.repo, 10, 7, 1, SubscriptionStatusActive)
	_, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 1})
	require.True(t, errors.Is(err, ErrSubscriptionSwitchSameGroup), "got %v", err)
}

func TestSwitch_RejectsNonSubscriptionGroup(t *testing.T) {
	f := newSwitchFixture(t)
	seedPlatformSub(f.repo, 10, 7, 1, SubscriptionStatusActive)
	_, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 4})
	require.True(t, errors.Is(err, ErrGroupNotSubscriptionType), "got %v", err)
}

func TestSwitch_RejectsTargetGroupAlreadyHeld(t *testing.T) {
	f := newSwitchFixture(t)
	seedPlatformSub(f.repo, 10, 7, 1, SubscriptionStatusActive)
	seedPlatformSub(f.repo, 11, 7, 2, SubscriptionStatusActive)
	_, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 2})
	require.True(t, errors.Is(err, ErrSubscriptionAlreadyExists), "got %v", err)
}

func TestSwitch_AllowsUsageAboveTargetLimit(t *testing.T) {
	f := newSwitchFixture(t)
	limit := 10.0
	f.repo.groups[2].DailyLimitUSD = &limit
	now := time.Now()
	f.repo.seed(&UserSubscription{ID: 10, UserID: 7, GroupID: 1, Status: SubscriptionStatusActive, StartsAt: now.Add(-time.Hour), ExpiresAt: now.AddDate(0, 0, 3), DailyUsageUSD: 50, DailyWindowStart: &now})

	result, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 2})
	require.NoError(t, err)
	require.Error(t, f.svc.subscriptions.CheckUsageLimits(context.Background(), result.Subscription, f.repo.groups[2], 0))
}

func TestSwitch_InvalidatesAuthCache(t *testing.T) {
	f := newSwitchFixture(t)
	seedPlatformSub(f.repo, 10, 7, 1, SubscriptionStatusActive)
	_, err := f.svc.Switch(context.Background(), SubscriptionSwitchInput{SubscriptionID: 10, TargetGroupID: 2})
	require.NoError(t, err)
	require.Equal(t, []int64{7}, f.auth.users)
}
