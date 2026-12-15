//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUserUsageRankingMatchesAdminUsageStats(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	repo := newUsageLogRepositoryWithSQL(client, tx)

	first := mustCreateUser(t, client, &service.User{Email: "ranking-first@example.com", Username: "排行甲"})
	second := mustCreateUser(t, client, &service.User{Email: "ranking-second@example.com", Username: "排行乙"})
	firstKey := mustCreateApiKey(t, client, &service.APIKey{UserID: first.ID, Key: "sk-ranking-first"})
	secondKey := mustCreateApiKey(t, client, &service.APIKey{UserID: second.ID, Key: "sk-ranking-second"})
	account := mustCreateAccount(t, client, &service.Account{Name: "ranking-account"})

	// These dates are the same values sent by the admin's last-seven-days preset.
	const userTZ = "Asia/Taipei"
	start, err := timezone.ParseInUserLocation("2006-01-02", "2098-12-11", userTZ)
	require.NoError(t, err)
	end, err := timezone.ParseInUserLocation("2006-01-02", "2098-12-17", userTZ)
	require.NoError(t, err)
	end = end.AddDate(0, 0, 1)
	now := time.Date(2098, 12, 17, 12, 0, 0, 0, start.Location())

	insert := func(userID, keyID int64, at time.Time, actual, standard float64) {
		t.Helper()
		_, err := repo.Create(ctx, &service.UsageLog{
			UserID: userID, APIKeyID: keyID, AccountID: account.ID,
			RequestID: uuid.NewString(), Model: "ranking-test", InputTokens: 1,
			ActualCost: actual, TotalCost: standard, CreatedAt: at,
		})
		require.NoError(t, err)
	}
	insert(first.ID, firstKey.ID, start.Add(-time.Second), 100, 100)
	insert(first.ID, firstKey.ID, start, 1.23456789, 100)
	insert(first.ID, firstKey.ID, now, 2.34567891, 100)
	insert(first.ID, firstKey.ID, end.Add(-time.Second), 3.45, 100)
	insert(first.ID, firstKey.ID, end, 100, 100)
	insert(second.ID, secondKey.ID, now, 5, 1)

	ranking, err := service.NewUsageService(repo, nil, nil, nil).GetUserUsageRanking(ctx, now, 1)
	require.NoError(t, err)
	byUsername := make(map[string]float64, len(ranking.Items))
	for _, item := range ranking.Items {
		byUsername[item.Username] = item.ActualCost
	}
	for _, tc := range []struct {
		user *service.User
		want float64
	}{
		{user: first, want: 7.0302468},
		{user: second, want: 5},
	} {
		stats, err := repo.GetStatsWithFilters(ctx, usagestats.UsageLogFilters{
			UserID: tc.user.ID, StartTime: &start, EndTime: &end,
		})
		require.NoError(t, err)
		actual, ok := byUsername[tc.user.Username]
		require.True(t, ok)
		require.InDelta(t, tc.want, stats.TotalActualCost, 1e-8)
		require.InDelta(t, stats.TotalActualCost, actual, 1e-8)
	}
}
