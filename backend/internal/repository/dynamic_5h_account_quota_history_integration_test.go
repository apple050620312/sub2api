//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDynamic5hAccountQuotaHistoryRoundTrip(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := &dynamic5hPolicyRepository{db: integrationDB}
	accountID := time.Now().UnixNano() % 1_000_000_000
	now := time.Now().UTC().Truncate(time.Minute)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM dynamic_5h_account_quota_history WHERE account_id=$1`, accountID)
	})
	five, seven := 40.0, 12.5
	reset := now.Add(2 * time.Hour)
	require.NoError(t, repo.InsertDynamic5hAccountQuotaSamples(ctx, []service.Dynamic5hAccountQuotaSample{
		{AccountID: accountID, SampledAt: now.Add(-40 * time.Minute), FiveHourUsedPercent: &five, SevenDayUsedPercent: &seven, FiveHourResetAt: &reset},
		{AccountID: accountID, SampledAt: now.Add(-20 * time.Minute)},
		{AccountID: accountID, SampledAt: now.Add(-20 * time.Minute), FiveHourUsedPercent: &five}, // 同一分钟只保留第一笔
	}))

	baselines, err := repo.ListDynamic5hAccountQuotaBaselines(ctx, now.Add(-45*time.Minute), now.Add(-10*time.Minute))
	require.NoError(t, err)
	var mine []service.Dynamic5hAccountQuotaSample
	for _, sample := range baselines {
		if sample.AccountID == accountID {
			mine = append(mine, sample)
		}
	}
	require.Len(t, mine, 1, "one baseline per account")
	require.True(t, mine[0].SampledAt.Equal(now.Add(-40*time.Minute)), "the earliest sample in range")
	require.Equal(t, 40.0, *mine[0].FiveHourUsedPercent)
	require.Equal(t, 12.5, *mine[0].SevenDayUsedPercent)
	require.True(t, mine[0].FiveHourResetAt.Equal(reset))
	require.Nil(t, mine[0].SevenDayResetAt)

	baselines, err = repo.ListDynamic5hAccountQuotaBaselines(ctx, now.Add(-30*time.Minute), now.Add(-10*time.Minute))
	require.NoError(t, err)
	for _, sample := range baselines {
		if sample.AccountID == accountID {
			require.Nil(t, sample.FiveHourUsedPercent, "the duplicate minute did not overwrite the first sample")
		}
	}

	_, err = repo.PruneDynamic5hAccountQuotaHistory(ctx, now.Add(-30*time.Minute))
	require.NoError(t, err)
	var remaining int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM dynamic_5h_account_quota_history WHERE account_id=$1`, accountID).Scan(&remaining))
	require.Equal(t, 1, remaining)

	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + uuid.NewString(), Name: "cost"})
	account := mustCreateAccount(t, client, &service.Account{Name: "cost-" + uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM usage_logs WHERE user_id=$1", user.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id=$1", key.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", user.ID)
	})
	usageRepo := NewUsageLogRepository(client, integrationDB)
	for _, spending := range []struct {
		offset time.Duration
		amount float64
	}{{-90 * time.Minute, 100}, {-30 * time.Minute, 2.5}, {-5 * time.Minute, 1.5}} {
		_, err := usageRepo.Create(ctx, &service.UsageLog{UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, RequestID: uuid.NewString(), Model: "cost", TotalCost: 999, ActualCost: spending.amount, CreatedAt: now.Add(spending.offset)})
		require.NoError(t, err)
	}
	cost, err := repo.SumDynamic5hAccountCost(ctx, []int64{account.ID}, now.Add(-time.Hour), now)
	require.NoError(t, err)
	require.InDelta(t, 4.0, cost, 1e-9)
}
