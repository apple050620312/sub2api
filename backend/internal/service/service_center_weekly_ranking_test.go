//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type weeklyRankingSubRepo struct {
	userSubRepoNoop
	subs     []UserSubscription
	statuses []string
	pages    []int
}

func (r *weeklyRankingSubRepo) List(_ context.Context, params pagination.PaginationParams, _, _ *int64, status, _, _, _ string) ([]UserSubscription, *pagination.PaginationResult, error) {
	r.statuses = append(r.statuses, status)
	r.pages = append(r.pages, params.Page)
	start := (params.Page - 1) * params.PageSize
	end := min(start+params.PageSize, len(r.subs))
	page := append([]UserSubscription(nil), r.subs[start:end]...)
	pages := (len(r.subs) + params.PageSize - 1) / params.PageSize
	return page, &pagination.PaginationResult{Total: int64(len(r.subs)), Page: params.Page, PageSize: params.PageSize, Pages: pages}, nil
}

func weeklyRankingSub(id int64, username, group string, usage float64, weekStart time.Time, status string) UserSubscription {
	limit := 50.0
	start := weekStart
	return UserSubscription{
		ID: id, UserID: id, Status: status, ExpiresAt: time.Now().Add(24 * time.Hour),
		WeeklyUsageUSD: usage, WeeklyWindowStart: &start,
		User:  &User{ID: id, Username: username, Email: username + "-mail@example.com"},
		Group: &Group{ID: id, Name: group, WeeklyLimitUSD: &limit},
	}
}

func TestServiceCenterWeeklyUsageRankingFollowsAdminSubscriptions(t *testing.T) {
	now := time.Now()
	repo := &weeklyRankingSubRepo{subs: []UserSubscription{
		weeklyRankingSub(1, "alice", "OpenAI (1x)", 10, now.Add(-24*time.Hour), SubscriptionStatusActive),
		weeklyRankingSub(2, "bob@example.com", "OpenAI (2x)", 30, now.Add(-time.Hour), SubscriptionStatusActive),
		weeklyRankingSub(3, "carol", "OpenAI (1x)", 99, now.Add(-8*24*time.Hour), SubscriptionStatusActive),
		weeklyRankingSub(4, "dave", "OpenAI (1x)", 80, now.Add(-time.Hour), SubscriptionStatusExpired),
	}}
	svc := &ServiceCenterService{subscriptions: NewSubscriptionService(nil, repo, nil, nil, nil)}

	ranking, err := svc.WeeklyUsageRanking(context.Background(), 1)
	require.NoError(t, err)
	require.False(t, ranking.HasMore)
	require.Len(t, ranking.Items, 3, "only active subscriptions are ranked")
	require.Equal(t, WeeklyUsageRankingItem{Rank: 1, Username: "", GroupName: "OpenAI (2x)", WeeklyUsageUSD: 30, WeeklyLimitUSD: ptrFloat(50)}, ranking.Items[0], "an email-like username stays anonymous")
	require.Equal(t, WeeklyUsageRankingItem{Rank: 2, Username: "alice", GroupName: "OpenAI (1x)", WeeklyUsageUSD: 10, WeeklyLimitUSD: ptrFloat(50)}, ranking.Items[1])
	require.Equal(t, "carol", ranking.Items[2].Username)
	require.Zero(t, ranking.Items[2].WeeklyUsageUSD, "an expired weekly window shows zero, as on the admin page")
	for _, status := range repo.statuses {
		require.Equal(t, SubscriptionStatusActive, status)
	}
}

func TestServiceCenterWeeklyUsageRankingPaginates(t *testing.T) {
	now := time.Now()
	subs := make([]UserSubscription, 0, WeeklyUsageRankingPageSize+5)
	for i := range WeeklyUsageRankingPageSize + 5 {
		subs = append(subs, weeklyRankingSub(int64(i+1), "user", "g", float64(i), now.Add(-time.Hour), SubscriptionStatusActive))
	}
	svc := &ServiceCenterService{subscriptions: NewSubscriptionService(nil, &weeklyRankingSubRepo{subs: subs}, nil, nil, nil)}

	first, err := svc.WeeklyUsageRanking(context.Background(), 1)
	require.NoError(t, err)
	require.True(t, first.HasMore)
	require.Len(t, first.Items, WeeklyUsageRankingPageSize)
	require.Equal(t, float64(WeeklyUsageRankingPageSize+4), first.Items[0].WeeklyUsageUSD)

	second, err := svc.WeeklyUsageRanking(context.Background(), 2)
	require.NoError(t, err)
	require.False(t, second.HasMore)
	require.Len(t, second.Items, 5)
	require.Equal(t, WeeklyUsageRankingPageSize+1, second.Items[0].Rank)

	_, err = svc.WeeklyUsageRanking(context.Background(), 0)
	require.Error(t, err)
}
