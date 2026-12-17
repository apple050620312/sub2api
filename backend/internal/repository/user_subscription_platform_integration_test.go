//go:build integration

package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type platformFixture struct {
	userID       int64
	groupA       int64
	groupB       int64
	subs         service.UserSubscriptionRepository
	subscription *service.SubscriptionService
}

func newPlatformFixture(t *testing.T) platformFixture {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	suffix := time.Now().UnixNano()

	u, err := client.User.Create().
		SetEmail(fmt.Sprintf("platform-%d@example.com", suffix)).
		SetPasswordHash("x").SetStatus(service.StatusActive).SetRole(service.RoleUser).
		Save(ctx)
	require.NoError(t, err)
	mkGroup := func(name string) int64 {
		g, err := client.Group.Create().
			SetName(fmt.Sprintf("%s-%d", name, suffix)).
			SetPlatform(service.PlatformOpenAI).
			SetSubscriptionType(service.SubscriptionTypeSubscription).
			SetStatus(service.StatusActive).
			Save(ctx)
		require.NoError(t, err)
		return g.ID
	}
	a, b := mkGroup("platform-a"), mkGroup("platform-b")
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM user_subscriptions WHERE user_id = $1", u.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM groups WHERE id IN ($1, $2)", a, b)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM users WHERE id = $1", u.ID)
	})

	subs := NewUserSubscriptionRepository(client)
	svc := service.NewSubscriptionService(NewGroupRepository(client, integrationDB), subs, nil, client, nil)
	return platformFixture{userID: u.ID, groupA: a, groupB: b, subs: subs, subscription: svc}
}

func TestUserSubscriptionRepo_PlatformLockSerializesConcurrentAssign(t *testing.T) {
	f := newPlatformFixture(t)
	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, groupID := range []int64{f.groupA, f.groupB} {
		wg.Add(1)
		go func(i int, groupID int64) {
			defer wg.Done()
			<-start
			_, errs[i] = f.subscription.AssignSubscription(context.Background(), &service.AssignSubscriptionInput{
				UserID: f.userID, GroupID: groupID, ValidityDays: 30,
			})
		}(i, groupID)
	}
	close(start)
	wg.Wait()

	succeeded, conflicted := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, service.ErrSubscriptionPlatformConflict):
			conflicted++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, succeeded)
	require.Equal(t, 1, conflicted)

	rows, err := f.subs.ListByUserAndPlatform(context.Background(), f.userID, service.PlatformOpenAI)
	require.NoError(t, err)
	require.Len(t, rows, 1)
}

func TestUserSubscriptionRepo_ListByUserAndPlatformSkipsDeleted(t *testing.T) {
	f := newPlatformFixture(t)
	ctx := context.Background()
	sub, err := f.subscription.AssignSubscription(ctx, &service.AssignSubscriptionInput{UserID: f.userID, GroupID: f.groupA, ValidityDays: 30})
	require.NoError(t, err)
	require.NoError(t, f.subscription.RevokeSubscription(ctx, sub.ID))

	rows, err := f.subs.ListByUserAndPlatform(ctx, f.userID, service.PlatformOpenAI)
	require.NoError(t, err)
	require.Empty(t, rows)

	_, err = f.subscription.AssignSubscription(ctx, &service.AssignSubscriptionInput{UserID: f.userID, GroupID: f.groupB, ValidityDays: 30})
	require.NoError(t, err)
}

func TestSubscriptionSwitch_TargetHasSoftDeletedRow(t *testing.T) {
	f := newPlatformFixture(t)
	ctx := context.Background()
	client := testEntClient(t)

	old, err := f.subscription.AssignSubscription(ctx, &service.AssignSubscriptionInput{UserID: f.userID, GroupID: f.groupB, ValidityDays: 30})
	require.NoError(t, err)
	require.NoError(t, f.subscription.RevokeSubscription(ctx, old.ID))
	sub, err := f.subscription.AssignSubscription(ctx, &service.AssignSubscriptionInput{UserID: f.userID, GroupID: f.groupA, ValidityDays: 30})
	require.NoError(t, err)

	key, err := client.APIKey.Create().SetUserID(f.userID).SetGroupID(f.groupA).
		SetKey(fmt.Sprintf("sk-switch-%d", time.Now().UnixNano())).SetName("switch").SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM api_keys WHERE id = $1", key.ID)
	})

	switcher := service.NewSubscriptionSwitchService(f.subscription, NewGroupRepository(client, integrationDB), f.subs, NewAPIKeyRepository(client, integrationDB), nil)
	result, err := switcher.Switch(ctx, service.SubscriptionSwitchInput{SubscriptionID: sub.ID, TargetGroupID: f.groupB, ActorUserID: 1, Notes: "it"})
	require.NoError(t, err)
	require.Equal(t, f.groupB, result.Subscription.GroupID)
	require.Equal(t, int64(1), result.MovedAPIKeys)

	var keyGroup int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT group_id FROM api_keys WHERE id = $1", key.ID).Scan(&keyGroup))
	require.Equal(t, f.groupB, keyGroup)
	var audits int
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM audit_logs WHERE action = 'subscription.switch_group' AND extra->>'subscription_id' = $1::text", sub.ID).Scan(&audits))
	require.Equal(t, 1, audits)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM audit_logs WHERE action = 'subscription.switch_group' AND extra->>'subscription_id' = $1::text", sub.ID)
	})
}

func TestListPlatformConflicts_FindsDuplicates(t *testing.T) {
	f := newPlatformFixture(t)
	ctx := context.Background()
	client := testEntClient(t)
	now := time.Now()
	for _, groupID := range []int64{f.groupA, f.groupB} {
		_, err := client.UserSubscription.Create().SetUserID(f.userID).SetGroupID(groupID).
			SetStartsAt(now).SetExpiresAt(now.AddDate(0, 0, 30)).SetStatus(service.SubscriptionStatusActive).
			SetAssignedAt(now).Save(ctx)
		require.NoError(t, err)
	}

	conflicts, err := f.subs.ListPlatformConflicts(ctx)
	require.NoError(t, err)
	var found *service.SubscriptionPlatformConflict
	for i := range conflicts {
		if conflicts[i].UserID == f.userID {
			found = &conflicts[i]
		}
	}
	require.NotNil(t, found)
	require.Equal(t, service.PlatformOpenAI, found.Platform)
	require.Len(t, found.Subscriptions, 2)
	require.NotEmpty(t, found.UserEmail)
}
