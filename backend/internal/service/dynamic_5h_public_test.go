//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type dynamic5hPublicAccountRepository struct {
	AccountRepository
	accounts []Account
	err      error
}

func (r *dynamic5hPublicAccountRepository) ListAllWithFilters(context.Context, string, string, string, string, int64, string) ([]Account, error) {
	return r.accounts, r.err
}

func (r *dynamic5hPublicAccountRepository) ListActive(context.Context) ([]Account, error) {
	return r.accounts, r.err
}

func TestDynamic5hPublicPoolDoesNotExposePrivateAccountData(t *testing.T) {
	svc, ctx := newDynamic5hTestService(t, time.Now().UTC())
	storeDynamic5hTestStatus(svc, ctx, Dynamic5hPressureNormal, 0)
	now := time.Now().UTC()
	svc.accountRepo = &dynamic5hPublicAccountRepository{accounts: []Account{
		{ID: 1, Name: "公开账号", Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"email": "private@example.com", "access_token": "secret-token"}, Extra: map[string]any{"email": "private@example.com", "codex_5h_used_percent": 40, "codex_7d_used_percent": 20, "codex_5h_reset_at": now.Add(2 * time.Hour).Format(time.RFC3339), "codex_7d_reset_at": now.Add(2 * 24 * time.Hour).Format(time.RFC3339), "codex_usage_updated_at": now.Format(time.RFC3339)}},
		{ID: 2, Name: "第二账号", Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Extra: map[string]any{"codex_5h_used_percent": 60, "codex_7d_used_percent": 40, "codex_5h_reset_at": now.Add(3 * time.Hour).Format(time.RFC3339), "codex_7d_reset_at": now.Add(3 * 24 * time.Hour).Format(time.RFC3339), "codex_usage_updated_at": now.Format(time.RFC3339)}},
		{ID: 3, Name: "不支持账号 owner@example.com", Platform: "unsupported", Status: StatusActive, Schedulable: true},
	}}
	status, err := svc.PublicUserStatus(ctx, 7)
	require.NoError(t, err)
	require.NotNil(t, status.Pool)
	require.Equal(t, 50.0, *status.Pool.FiveHourUsedPercent)
	require.Equal(t, 30.0, *status.Pool.SevenDayUsedPercent)
	require.Equal(t, 2, status.Pool.FiveHourSampleCount)
	require.Equal(t, 2, status.Pool.SevenDaySampleCount)
	encoded, err := json.Marshal(status)
	require.NoError(t, err)
	for _, private := range []string{"private@example.com", "owner@example.com", "secret-token", "credentials", "extra", "pool_capacity", "audit_logs", "actor_email"} {
		require.NotContains(t, string(encoded), private)
	}
	// 個別帳號不回傳給一般使用者：名稱、狀態都不出現在回應中。
	require.Empty(t, status.Pool.Accounts)
	for _, name := range []string{"公开账号", "第二账号", "不支持账号", "unsupported_platform"} {
		require.NotContains(t, string(encoded), name)
	}
	require.Equal(t, 2, status.Pool.UsableAccountCount)
	require.NotContains(t, string(encoded), "account_id")
}

func TestDynamic5hPublicPoolReportsAccountReadFailure(t *testing.T) {
	svc, ctx := newDynamic5hTestService(t, time.Now().UTC())
	svc.accountRepo = &dynamic5hPublicAccountRepository{err: errors.New("database unavailable")}
	_, err := svc.PublicUserStatus(ctx, 7)
	require.Error(t, err)
}

func TestDynamic5hPublicPoolUsageUsesQuotaEligibleAccountsForFiveHourAverage(t *testing.T) {
	now := time.Date(2026, 10, 22, 8, 0, 0, 0, time.UTC)
	valid := func(used5h, used7d float64) Account {
		return Account{
			Platform:    PlatformOpenAI,
			Status:      StatusActive,
			Schedulable: true,
			Extra: map[string]any{
				"codex_5h_used_percent": used5h,
				"codex_7d_used_percent": used7d,
				"codex_5h_reset_at":     now.Add(2 * time.Hour).Format(time.RFC3339),
				"codex_7d_reset_at":     now.Add(2 * 24 * time.Hour).Format(time.RFC3339),
			},
		}
	}

	rateLimited := valid(90, 30)
	rateLimited.RateLimitResetAt = timePtr(now.Add(time.Hour))
	window, pressureEligible := dynamic5hPressureWindowForAccount(&rateLimited, now)
	require.True(t, pressureEligible, "限流中的账号仍计入压力值，在解除时加回额度")
	require.Equal(t, now.Add(time.Hour), window.blockedUntil, "限流期间没有可用量")
	exhausted := valid(80, 100)
	unschedulable := valid(70, 40)
	unschedulable.Schedulable = false

	fiveHour, fiveHourCount, sevenDay, sevenDayCount := dynamic5hPublicPoolUsage(
		[]Account{valid(20, 30), rateLimited, exhausted, unschedulable},
		now,
	)
	require.NotNil(t, fiveHour)
	require.NotNil(t, sevenDay)
	// 號池總覽只排除帳號本身不可用（未參與調度）；限流中與 7d 用滿等重置的帳號
	// 都算可用，以實際用量計入。
	// exhausted 帳號 7 天已用滿：5 小時以用滿（100%）計算。
	require.InDelta(t, (20.0+90.0+100.0)/3, *fiveHour, 1e-9)
	require.InDelta(t, (30.0+30.0+100.0)/3, *sevenDay, 1e-9)
	require.Equal(t, 3, fiveHourCount)
	require.Equal(t, 3, sevenDayCount)
}

func TestDynamic5hPublicPoolUsageMatchesPressureEligibility(t *testing.T) {
	now := time.Date(2026, 10, 22, 8, 0, 0, 0, time.UTC)
	account := func(used float64) Account {
		return Account{
			Platform:    PlatformOpenAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			Extra: map[string]any{
				"codex_5h_used_percent": used,
				"codex_5h_reset_at":     now.Add(2 * time.Hour).Format(time.RFC3339),
			},
		}
	}

	quotaExhausted := account(90)
	quotaExhausted.Type = AccountTypeAPIKey
	quotaExhausted.Extra["quota_limit"] = 1.0
	quotaExhausted.Extra["quota_used"] = 1.0

	fiveHour, fiveHourCount, _, _ := dynamic5hPublicPoolUsage(
		[]Account{account(20), quotaExhausted},
		now,
	)
	require.NotNil(t, fiveHour)
	require.Equal(t, 20.0, *fiveHour)
	require.Equal(t, 1, fiveHourCount)
}

func TestDynamic5hPublicPoolUsageIgnoresNonFiniteSnapshot(t *testing.T) {
	now := time.Date(2026, 10, 22, 8, 0, 0, 0, time.UTC)
	valid := Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
		Extra: map[string]any{
			"codex_5h_used_percent": 20.0,
			"codex_5h_reset_at":     now.Add(2 * time.Hour).Format(time.RFC3339),
		},
	}
	invalid := valid
	invalid.Extra = map[string]any{
		"codex_5h_used_percent": math.NaN(),
		"codex_5h_reset_at":     now.Add(2 * time.Hour).Format(time.RFC3339),
	}

	fiveHour, fiveHourCount, _, _ := dynamic5hPublicPoolUsage([]Account{valid, invalid}, now)
	require.NotNil(t, fiveHour)
	require.Equal(t, 20.0, *fiveHour)
	require.Equal(t, 1, fiveHourCount)
}

func TestDynamic5hAuditDoesNotExposeHistoricalReasons(t *testing.T) {
	var audit Dynamic5hAuditLog
	require.NoError(t, json.Unmarshal([]byte(`{"reason":"private historical reason","action":"policy_update"}`), &audit))
	encoded, err := json.Marshal(audit)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "reason")
}

func TestDynamic5hPublicPoolSummaryRecoveryForecast(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	account := func(used5h, used7d float64, reset5h, reset7d time.Duration) Account {
		return Account{
			Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
			Extra: map[string]any{
				"codex_5h_used_percent": used5h,
				"codex_7d_used_percent": used7d,
				"codex_5h_reset_at":     now.Add(reset5h).Format(time.RFC3339),
				"codex_7d_reset_at":     now.Add(reset7d).Format(time.RFC3339),
			},
		}
	}
	disabled := account(100, 100, time.Hour, 24*time.Hour)
	disabled.Status = StatusDisabled
	accounts := []Account{
		account(100, 100, 30*time.Minute, 2*24*time.Hour), // 用滿等重置：仍計入
		account(60, 40, 2*time.Hour, 3*24*time.Hour),
		account(0, 0, 4*time.Hour, 5*24*time.Hour), // 空閒：沒有回升事件
		account(20, 10, 30*time.Minute, 2*24*time.Hour),
		disabled, // 帳號不可用：不計入
	}
	summary := dynamic5hPublicPoolSummaryFor(accounts, now)
	require.Equal(t, 4, summary.usable)
	require.Equal(t, 4, summary.fiveHour.count)
	require.InDelta(t, 45.0, *summary.fiveHour.used, 1e-9) // (100+60+0+20)/4

	steps := summary.fiveHour.recovery
	// 第一個帳號 7 天也用滿：它的 5 小時要等 7 天重置（2 天後）才恢復，不在 30 分鐘後。
	require.Len(t, steps, 3, "空閒帳號不產生事件")
	require.Equal(t, now.Add(30*time.Minute), steps[0].At)
	require.Equal(t, 1, steps[0].Accounts)
	require.InDelta(t, 5.0, steps[0].GainedPercent, 1e-9)     // 20/4
	require.InDelta(t, 60.0, steps[0].AvailablePercent, 1e-9) // 55 + 5
	require.Equal(t, now.Add(2*time.Hour), steps[1].At)
	require.InDelta(t, 75.0, steps[1].AvailablePercent, 1e-9)
	require.Equal(t, now.Add(2*24*time.Hour), steps[2].At)
	require.InDelta(t, 100.0, steps[2].AvailablePercent, 1e-9)

	require.InDelta(t, 37.5, *summary.sevenDay.used, 1e-9) // (100+40+0+10)/4
	require.Len(t, summary.sevenDay.recovery, 2)
	require.InDelta(t, 100.0, summary.sevenDay.recovery[1].AvailablePercent, 1e-9)
}

func TestDynamic5hPublicPoolSummaryResetPassedCountsAsIdle(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	acc := Account{
		Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
		Extra: map[string]any{
			"codex_5h_used_percent": 100.0,
			"codex_7d_used_percent": 100.0,
			"codex_5h_reset_at":     now.Add(-time.Minute).Format(time.RFC3339),
			"codex_7d_reset_at":     now.Add(-time.Minute).Format(time.RFC3339),
		},
	}
	summary := dynamic5hPublicPoolSummaryFor([]Account{acc}, now)
	require.Equal(t, 0.0, *summary.fiveHour.used)
	require.Equal(t, 0.0, *summary.sevenDay.used)
	require.Empty(t, summary.fiveHour.recovery)
	require.Empty(t, summary.sevenDay.recovery)
}

func TestDynamic5hPublicPoolSummaryListsEveryPendingRecovery(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	var accounts []Account
	for i := 0; i < 10; i++ {
		accounts = append(accounts, Account{
			Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
			Extra: map[string]any{
				"codex_5h_used_percent": 50.0,
				"codex_5h_reset_at":     now.Add(time.Duration(i+1) * 10 * time.Minute).Format(time.RFC3339),
			},
		})
	}
	summary := dynamic5hPublicPoolSummaryFor(accounts, now)
	require.Len(t, summary.fiveHour.recovery, 10, "every account still waiting to recover is listed")
	require.Equal(t, 100.0, summary.fiveHour.recovery[9].AvailablePercent)
}

// dynamic5hPublicPoolUsage 是測試用的平均值摘要包裝。
func dynamic5hPublicPoolUsage(accounts []Account, now time.Time) (fiveHour *float64, fiveHourCount int, sevenDay *float64, sevenDayCount int) {
	summary := dynamic5hPublicPoolSummaryFor(accounts, now)
	return summary.fiveHour.used, summary.fiveHour.count, summary.sevenDay.used, summary.sevenDay.count
}

func TestDynamic5hPublicPoolSummaryResetCredits(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	base := func(extra map[string]any) Account {
		return Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Extra: extra}
	}
	parentID := int64(1)
	withDetails := base(map[string]any{"codex_reset_credit_snapshot": map[string]any{
		"available_count": 3,
		"credits": []any{
			map[string]any{"expires_at": now.Add(48 * time.Hour).Format(time.RFC3339)},
			map[string]any{"expires_at": now.Add(-time.Hour).Format(time.RFC3339)}, // 已過期：不計
			map[string]any{"expires_at": now.Add(24 * time.Hour).Format(time.RFC3339)},
		},
	}})
	countOnly := base(map[string]any{"codex_reset_credit_snapshot": map[string]any{"available_count": 2}})
	noSnapshot := base(map[string]any{})
	disabled := base(map[string]any{"codex_reset_credit_snapshot": map[string]any{"available_count": 5}})
	disabled.Status = StatusDisabled
	shadow := base(map[string]any{"codex_reset_credit_snapshot": map[string]any{"available_count": 7}})
	shadow.ParentAccountID = &parentID

	summary := dynamic5hPublicPoolSummaryFor([]Account{withDetails, countOnly, noSnapshot, disabled, shadow}, now)
	require.Equal(t, 4, summary.resetCredits.count, "2 張未過期 + 2 張；停用與影子帳號不計")
	require.Equal(t, 2, summary.resetCredits.accounts)
	require.NotNil(t, summary.resetCredits.nextExpireAt)
	require.Equal(t, now.Add(24*time.Hour), *summary.resetCredits.nextExpireAt)
}

// 7 天用滿的帳號即使 5 小時是空的也不能用：5 小時以用滿計算，並在 7 天重置時才恢復。
func TestDynamic5hPublicPoolSummarySevenDayExhaustedBlocksFiveHour(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	account := func(used5h, used7d float64, reset5h, reset7d time.Duration) Account {
		return Account{
			Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
			Extra: map[string]any{
				"codex_5h_used_percent": used5h,
				"codex_7d_used_percent": used7d,
				"codex_5h_reset_at":     now.Add(reset5h).Format(time.RFC3339),
				"codex_7d_reset_at":     now.Add(reset7d).Format(time.RFC3339),
			},
		}
	}
	summary := dynamic5hPublicPoolSummaryFor([]Account{
		account(0, 100, 3*time.Hour, 2*24*time.Hour), // 5 小時空、7 天滿：不能用
		account(20, 50, time.Hour, 3*24*time.Hour),
	}, now)
	require.InDelta(t, 60.0, *summary.fiveHour.used, 1e-9, "(100+20)/2")
	steps := summary.fiveHour.recovery
	require.Len(t, steps, 2)
	require.Equal(t, now.Add(time.Hour), steps[0].At, "一般帳號在 5 小時重置時恢復")
	require.Equal(t, now.Add(2*24*time.Hour), steps[1].At, "7 天用滿的帳號要等 7 天重置才恢復 5 小時可用量")
	require.InDelta(t, 100.0, steps[1].AvailablePercent, 1e-9)

	// 7 天已到重置時間：恢復正常，5 小時照實際用量計算。
	recovered := dynamic5hPublicPoolSummaryFor([]Account{account(0, 100, 3*time.Hour, -time.Minute)}, now)
	require.InDelta(t, 0.0, *recovered.fiveHour.used, 1e-9)
}

func TestDynamic5hPublicPoolSummaryResetCreditCardList(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	acc := func(snapshot map[string]any) Account {
		return Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
			Name: "private-name", Extra: map[string]any{"codex_reset_credit_snapshot": snapshot}}
	}
	summary := dynamic5hPublicPoolSummaryFor([]Account{
		acc(map[string]any{"available_count": 2, "credits": []any{
			map[string]any{"expires_at": now.Add(15 * 24 * time.Hour).Format(time.RFC3339)},
			map[string]any{"expires_at": now.Add(20 * time.Hour).Format(time.RFC3339)},
		}}),
		acc(map[string]any{"available_count": 1}), // 只有張數、無明細
		acc(map[string]any{"available_count": 1, "credits": []any{
			map[string]any{"expires_at": now.Add(-time.Hour).Format(time.RFC3339)}, // 過期
		}}),
	}, now)
	cards := summary.resetCredits.cards
	require.Len(t, cards, 3)
	require.Equal(t, now.Add(20*time.Hour), *cards[0].ExpiresAt, "依到期時間排序")
	require.Equal(t, now.Add(15*24*time.Hour), *cards[1].ExpiresAt)
	require.Nil(t, cards[2].ExpiresAt, "沒有明細的卡排最後")
	require.Equal(t, 3, summary.resetCredits.count)
	require.Equal(t, 3, summary.resetCredits.accounts)
}
