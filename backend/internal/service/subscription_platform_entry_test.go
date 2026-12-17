//go:build unit

package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func TestBulkAssign_PlatformConflictIsPerUserFailure(t *testing.T) {
	svc, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)

	result, err := svc.BulkAssignSubscription(context.Background(), &BulkAssignSubscriptionInput{UserIDs: []int64{7, 8}, GroupID: 2, ValidityDays: 30})
	require.NoError(t, err)
	require.Equal(t, 1, result.SuccessCount)
	require.Equal(t, 1, result.FailedCount)
	require.Equal(t, "failed", result.Statuses[7])
	require.Equal(t, "created", result.Statuses[8])
	require.Len(t, result.Errors, 1)
	require.True(t, strings.Contains(result.Errors[0], "SUBSCRIPTION_PLATFORM_CONFLICT"), result.Errors[0])
}

func TestRedeemSubscriptionCode_PlatformConflictIsReturned(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	subs, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)
	groupID := int64(2)
	redeemRepo := &paymentOrderLifecycleRedeemRepo{codesByCode: map[string]*RedeemCode{
		"SUB-CONFLICT": {ID: 1, Code: "SUB-CONFLICT", Type: RedeemTypeSubscription, Status: StatusUnused, GroupID: &groupID, ValidityDays: 30},
	}}
	userRepo := &mockUserRepo{getByIDUser: &User{ID: 7}}
	redeem := NewRedeemService(redeemRepo, userRepo, subs, &paymentFulfillmentRedeemCacheStub{}, nil, client, nil, nil)

	_, err := redeem.Redeem(ctx, 7, "SUB-CONFLICT")
	require.True(t, errors.Is(err, ErrSubscriptionPlatformConflict), "got %v", err)
	require.Equal(t, 0, repo.createCalls)
}

func TestValidateSubOrder_RejectsPlatformConflict(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	subs, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)
	repo.groups[2].Status = payment.EntityStatusActive
	plan, err := client.SubscriptionPlan.Create().SetGroupID(2).SetName("Pro").SetPrice(10).Save(ctx)
	require.NoError(t, err)

	svc := &PaymentService{
		configService:   &PaymentConfigService{entClient: client},
		groupRepo:       &platformGroupRepoStub{groups: repo.groups},
		subscriptionSvc: subs,
	}
	_, err = svc.validateSubOrder(ctx, CreateOrderRequest{UserID: 7, PlanID: plan.ID})
	require.True(t, errors.Is(err, ErrSubscriptionPlatformConflict), "got %v", err)

	_, err = svc.validateSubOrder(ctx, CreateOrderRequest{UserID: 8, PlanID: plan.ID})
	require.NoError(t, err)
}

func TestPickOnePerPlatform(t *testing.T) {
	groups := map[int64]*Group{
		3:  {ID: 3, Platform: PlatformAnthropic},
		7:  {ID: 7, Platform: PlatformOpenAI},
		10: {ID: 10, Platform: PlatformOpenAI},
	}
	selected := map[int64]OnboardingSubscriptionRule{
		3: {GroupID: 3}, 7: {GroupID: 7}, 10: {GroupID: 10},
	}

	got := pickOnePerPlatform(1, selected, groups, nil)
	require.Len(t, got, 2)
	require.Contains(t, got, int64(7))
	require.Contains(t, got, int64(3))

	got = pickOnePerPlatform(1, selected, groups, []UserSubscription{{GroupID: 10}})
	require.Len(t, got, 2)
	require.Contains(t, got, int64(10))
	require.Contains(t, got, int64(3))
}
