//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type dynamic5hAccountHistoryTestRepository struct {
	baselines map[time.Duration][]Dynamic5hAccountQuotaSample // 以 now-from 区分 30 分钟与 60 分钟查询
	now       time.Time
	cost      float64
	inserted  []Dynamic5hAccountQuotaSample
	pruned    time.Time
}

func (r *dynamic5hAccountHistoryTestRepository) InsertDynamic5hAccountQuotaSamples(_ context.Context, samples []Dynamic5hAccountQuotaSample) error {
	r.inserted = append(r.inserted, samples...)
	return nil
}

func (r *dynamic5hAccountHistoryTestRepository) ListDynamic5hAccountQuotaBaselines(_ context.Context, from, _ time.Time) ([]Dynamic5hAccountQuotaSample, error) {
	return r.baselines[r.now.Sub(from)], nil
}

func (r *dynamic5hAccountHistoryTestRepository) PruneDynamic5hAccountQuotaHistory(_ context.Context, before time.Time) (int64, error) {
	r.pruned = before
	return 0, nil
}

func (r *dynamic5hAccountHistoryTestRepository) SumDynamic5hAccountCost(context.Context, []int64, time.Time, time.Time) (float64, error) {
	return r.cost, nil
}

func dynamic5hTestSample(accountID int64, at time.Time, used float64, reset time.Time) Dynamic5hAccountQuotaSample {
	return Dynamic5hAccountQuotaSample{AccountID: accountID, SampledAt: at, FiveHourUsedPercent: &used, FiveHourResetAt: &reset}
}

func dynamic5hTestAccount(id int64, now time.Time, used5h float64, reset5h time.Duration) Account {
	return Account{
		ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Extra: map[string]any{
			"codex_5h_used_percent": used5h, "codex_5h_reset_at": now.Add(reset5h).Format(time.RFC3339),
			"codex_7d_used_percent": 10.0, "codex_7d_reset_at": now.Add(72 * time.Hour).Format(time.RFC3339),
		},
	}
}

func TestDynamic5hWindowConsumption(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	reset := now.Add(3 * time.Hour)
	base := dynamic5hTestSample(1, now.Add(-30*time.Minute), 40, reset)

	consumed, ok := dynamic5hWindowConsumption(base, dynamic5hAccountWindow{used: 0.55, resetAt: reset.Add(30 * time.Second)})
	require.True(t, ok)
	require.InDelta(t, 0.15, consumed, 1e-9, "same window: the increase is the consumption")

	consumed, _ = dynamic5hWindowConsumption(base, dynamic5hAccountWindow{used: 0.35, resetAt: reset})
	require.Zero(t, consumed, "rounding noise never counts as negative consumption")

	consumed, _ = dynamic5hWindowConsumption(base, dynamic5hAccountWindow{used: 0.2, resetAt: now.Add(5 * time.Hour)})
	require.InDelta(t, 0.2, consumed, 1e-9, "a new window counts what it has used since the reset")

	idle := dynamic5hTestSample(1, now.Add(-30*time.Minute), 90, now.Add(-time.Hour))
	used, _, ok := dynamic5hSampleWindow(idle)
	require.True(t, ok)
	require.Zero(t, used, "a window already past its reset was idle at sampling time")

	_, ok = dynamic5hWindowConsumption(Dynamic5hAccountQuotaSample{AccountID: 1, SampledAt: now}, dynamic5hAccountWindow{used: 0.5, resetAt: reset})
	require.False(t, ok, "samples without 5h data are not baselines")
}

func TestDynamic5hMeasuredBurnReplacesEarlyWindowEstimate(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	// 窗口刚开始 6 分钟就用了 30%：推估值为 3 窗口／小时，实测只有 0.2 窗口／小时。
	windows := []dynamic5hAccountWindow{{accountID: 1, used: 0.3, resetAt: now.Add(dynamic5hWindow - 6*time.Minute)}}
	estimated, _, estimatedBurn, _ := calculateDynamic5hPressureWithRates(windows, now, nil)
	measured, _, measuredBurn, _ := calculateDynamic5hPressureWithRates(windows, now, map[int64]float64{1: 0.2})
	require.InDelta(t, 3.0, estimatedBurn, 1e-9)
	require.InDelta(t, 0.2, measuredBurn, 1e-9)
	require.Less(t, measured, estimated)
	require.InDelta(t, 1.0/0.72, measured, 1e-9, "demand 0.2×5h over 0.7 remaining + 0.02 usable recovery")
	require.Greater(t, estimated, 1.0)
}

func TestDynamic5hMeasuredBurnNeedsHalfTheUsableAccounts(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	repo := &dynamic5hAccountHistoryTestRepository{now: now, baselines: map[time.Duration][]Dynamic5hAccountQuotaSample{
		dynamic5hBurnLookback: {dynamic5hTestSample(1, now.Add(-30*time.Minute), 20, now.Add(2*time.Hour))},
	}}
	svc.accountHistoryRepo = repo
	windows := []dynamic5hAccountWindow{
		{accountID: 1, used: 0.5, resetAt: now.Add(2 * time.Hour)},
		{accountID: 2, used: 0.5, resetAt: now.Add(2 * time.Hour)},
		{accountID: 3, used: 0.5, resetAt: now.Add(2 * time.Hour)},
	}
	require.Nil(t, svc.dynamic5hMeasuredBurnRates(ctx, windows, now), "one of three accounts is not enough coverage")

	repo.baselines[dynamic5hBurnLookback] = append(repo.baselines[dynamic5hBurnLookback], dynamic5hTestSample(2, now.Add(-30*time.Minute), 50, now.Add(2*time.Hour)))
	rates := svc.dynamic5hMeasuredBurnRates(ctx, windows, now)
	require.Len(t, rates, 2)
	require.InDelta(t, 0.6, rates[1], 1e-9, "30% in 30 minutes")
	require.Zero(t, rates[2])
}

func TestDynamic5hPoolSaturated(t *testing.T) {
	require.False(t, dynamic5hPoolSaturated(0, 0, 0, 0))
	require.False(t, dynamic5hPoolSaturated(2, 2, 4, 9))
	require.True(t, dynamic5hPoolSaturated(3, 2, 1, 9), "several users find no account while accounts are blocked")
	require.False(t, dynamic5hPoolSaturated(50, 1, 1, 9), "one user alone cannot force peak for everyone")
	require.False(t, dynamic5hPoolSaturated(50, 5, 0, 9), "failures without any blocked account are not pool exhaustion")
	require.True(t, dynamic5hPoolSaturated(0, 0, 5, 9), "at least half the accounts blocked")
	require.False(t, dynamic5hPoolSaturated(0, 0, 1, 1), "a single-account pool needs real failures")
}

func TestDynamic5hExhaustionLogKeepsTenMinutes(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	log := &dynamic5hExhaustionLog{}
	log.note(now.Add(-11*time.Minute), 1)
	log.note(now.Add(-9*time.Minute), 2)
	log.note(now.Add(-time.Minute), 2)
	log.note(now.Add(-time.Minute), 0)
	events, users := log.count(now)
	require.Equal(t, 3, events)
	require.Equal(t, 1, users, "unknown users and repeats do not add distinct users")
	for i := 0; i < dynamic5hExhaustionMaxEvents+10; i++ {
		log.note(now, 3)
	}
	events, users = log.count(now)
	require.Equal(t, 3+dynamic5hExhaustionMinEvents, events, "one user keeps at most a few events")
	require.Equal(t, 2, users, "a flood from one user does not evict other users")
}

func TestDynamic5hRefreshSaturationKeepsPeak(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	limited := dynamic5hTestAccount(3, now, 100, time.Hour)
	limitedUntil := now.Add(time.Hour)
	limited.RateLimitResetAt = &limitedUntil
	svc.accountRepo = &dynamic5hPublicAccountRepository{accounts: []Account{dynamic5hTestAccount(1, now, 5, 4*time.Hour), dynamic5hTestAccount(2, now, 5, 4*time.Hour), limited}}
	status, err := svc.Refresh(ctx)
	require.NoError(t, err)
	require.Equal(t, Dynamic5hPressureNormal, status.State)
	require.False(t, status.Saturated)

	for i := 0; i < dynamic5hExhaustionMinEvents; i++ {
		svc.exhaustion.note(now.Add(-time.Minute), int64(i+1))
	}
	status, err = svc.Refresh(ctx)
	require.NoError(t, err)
	require.True(t, status.Saturated)
	require.Equal(t, dynamic5hExhaustionMinEvents, status.ExhaustionEvents)
	require.Equal(t, Dynamic5hPressurePeak, status.State, "low pressure cannot end peak while requests find no account")
}

func TestDynamic5hRefreshReusesLimitRatioOnlyBriefly(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	svc.accountRepo = &dynamic5hPublicAccountRepository{accounts: []Account{dynamic5hTestAccount(1, now, 5, 4*time.Hour)}}
	svc.quotaRepo = &subscription5hTestRepository{err: errors.New("db down")}
	recent := now.Add(-time.Minute)
	svc.storeStatus(ctx, Dynamic5hPressureStatus{Enabled: true, DataAvailable: true, State: Dynamic5hPressureNormal, EvaluatedAt: recent, LimitRatio: 0.4, ReserveUsageShare: 0.12, LimitRatioAt: &recent})
	status, err := svc.Refresh(ctx)
	require.NoError(t, err)
	require.Equal(t, 0.4, status.LimitRatio, "a recent ratio survives a failed read")
	require.Equal(t, 0.12, status.ReserveUsageShare, "the average share is reused with the ratio")

	stale := now.Add(-dynamic5hLimitRatioMaxAge - time.Minute)
	svc.storeStatus(ctx, Dynamic5hPressureStatus{Enabled: true, DataAvailable: true, State: Dynamic5hPressureNormal, EvaluatedAt: recent, LimitRatio: 0.9, LimitRatioAt: &stale})
	status, err = svc.Refresh(ctx)
	require.NoError(t, err)
	require.Zero(t, status.LimitRatio, "a stale ratio falls back to the fixed 15%")
	require.Zero(t, status.ReserveUsageShare)
	require.Nil(t, status.LimitRatioAt)
}

func TestDynamic5hUSDPerUnitFromMeasuredCost(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	windows := []dynamic5hAccountWindow{{accountID: 1, used: 0.6, resetAt: now.Add(2 * time.Hour)}}
	require.Equal(t, dynamic5hDefaultUSDPerUnit, svc.dynamic5hUSDPerUnit(ctx, windows, now), "no history uses the default")

	repo := &dynamic5hAccountHistoryTestRepository{now: now, cost: 4, baselines: map[time.Duration][]Dynamic5hAccountQuotaSample{
		dynamic5hCostLookback: {dynamic5hTestSample(1, now.Add(-time.Hour), 10, now.Add(2*time.Hour))},
	}}
	svc.accountHistoryRepo = repo
	require.InDelta(t, 8.0, svc.dynamic5hUSDPerUnit(ctx, windows, now), 1e-9, "$4 billed for half a window")

	repo.baselines[dynamic5hCostLookback] = []Dynamic5hAccountQuotaSample{dynamic5hTestSample(1, now.Add(-time.Hour), 55, now.Add(2*time.Hour))}
	require.InDelta(t, 8.0, svc.dynamic5hUSDPerUnit(ctx, windows, now), 1e-9, "too little consumption keeps the last measurement")
}

func TestDynamic5hPoolUnitsPerWindowCountsUsableTime(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	windows := []dynamic5hAccountWindow{
		{used: 0.4, resetAt: now.Add(time.Hour)},                                         // 整个 5 小时都可用：1 个窗口
		{used: 1, resetAt: now.Add(2 * time.Hour), blockedUntil: now.Add(2 * time.Hour)}, // 2 小时后解除：3/5 个窗口
		{used: 1, resetAt: now.Add(time.Hour), blockedUntil: now.Add(72 * time.Hour)},    // 7 天用满：不计
	}
	require.InDelta(t, 1.6, dynamic5hPoolUnitsPerWindow(windows, now), 1e-9)
}

func TestDynamic5hReserveActiveWhenPoolNearlyEmpty(t *testing.T) {
	require.False(t, dynamic5hReserveActive(Dynamic5hPressureNormal, 0, 9), "only in peak")
	require.True(t, dynamic5hReserveActive(Dynamic5hPressurePeak, 0.8, 9), "less than 10% of the pool left")
	require.False(t, dynamic5hReserveActive(Dynamic5hPressurePeak, 1.0, 9))
	require.False(t, dynamic5hReserveActive(Dynamic5hPressurePeak, 0, 0), "no pool data")
}

func TestDynamic5hLimitRatioSharesCapacityByWeeklyLimit(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	svc.quotaRepo = &subscription5hTestRepository{quotas: map[int64]Subscription5hQuota{
		1: {WeeklyLimitUSD: 50, UsageUSD: 10},
		2: {WeeklyLimitUSD: 100, UsageUSD: 20},
		3: {WeeklyLimitUSD: 150},               // 最近 5 小时没有用量：不占份额
		4: {WeeklyLimitUSD: 150, UsageUSD: 90}, // 豁免
	}}
	svc.policyRepo = &dynamic5hSnapshotRepository{policies: map[int64]Dynamic5hUserPolicy{4: {Exempt: true}}}
	ratio, share, ok := svc.dynamic5hLimitRatio(ctx, 30, now)
	require.True(t, ok)
	require.InDelta(t, 0.2, share, 1e-9, "active users used $30 of $150 weekly in the last 5h")
	// 号池每 5 小时可提供 $30，依周额度分给活跃用户。最近 5 小时已用的部分
	// 会在窗口恢复时回到号池，不能再加进容量，否则上限会被重复放大。
	require.InDelta(t, 0.2, ratio, 1e-9, "$30 per window / $150 weekly")
	require.InDelta(t, 10.0, subscription5hLimitUSD(50, ratio), 1e-9)
	require.InDelta(t, 20.0, subscription5hLimitUSD(100, ratio), 1e-9)
	ratio, _, _ = svc.dynamic5hLimitRatio(ctx, 10_000, now)
	require.Equal(t, 1.0, ratio, "the ratio never exceeds the weekly limit")

	svc.quotaRepo = &subscription5hTestRepository{quotas: map[int64]Subscription5hQuota{1: {WeeklyLimitUSD: 50}}}
	ratio, share, ok = svc.dynamic5hLimitRatio(ctx, 30, now)
	require.True(t, ok)
	require.Zero(t, ratio, "no active user keeps the fixed ratio")
	require.Zero(t, share)

	svc.quotaRepo = &subscription5hTestRepository{quotas: map[int64]Subscription5hQuota{1: {WeeklyLimitUSD: 50, UsageUSD: 5}}, err: errors.New("db down")}
	_, _, ok = svc.dynamic5hLimitRatio(ctx, 30, now)
	require.False(t, ok, "read failures keep the previous ratio instead of falling back to 15%")
}

func TestSubscription5hLimitUSD(t *testing.T) {
	require.InDelta(t, 15.0, subscription5hLimitUSD(100, 0), 1e-9, "no adaptive ratio keeps 15%")
	require.InDelta(t, 2.5, subscription5hLimitUSD(50, 0.05), 1e-9)
	require.Equal(t, subscription5hFloorUSD, subscription5hLimitUSD(50, 0.001), "light users keep a small floor")
	require.Equal(t, 0.5, subscription5hLimitUSD(0.5, 0.001), "the floor never exceeds the weekly limit")
	require.Zero(t, subscription5hLimitUSD(0, 0.5))
}

func TestDynamic5hSubscriptionUsesAdaptiveLimitInPeak(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	svc.quotaRepo = &subscription5hTestRepository{quotas: map[int64]Subscription5hQuota{7: {WeeklyLimitUSD: 50, UsageUSD: 4}}}
	svc.storeStatus(ctx, Dynamic5hPressureStatus{Enabled: true, DataAvailable: true, State: Dynamic5hPressurePeak, PeakActive: true, EvaluatedAt: now, LimitRatio: 0.06})
	status, err := svc.subscriptionQuotaUserStatus(ctx, 7)
	require.NoError(t, err)
	require.InDelta(t, 3.0, status.LimitUSD, 1e-9)
	require.True(t, status.CurrentlyLimited, "$4 used against a $3 adaptive limit")
	require.Error(t, svc.CheckUser(ctx, 7))
}

func TestDynamic5hReserveKeepsPoolForLightUsers(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	// 活跃用户最近 5 小时平均用掉周额度的 10%。比例看自己的周额度：贡献较多账号、
	// 周额度较高的用户，同样的金额占比较低。
	svc.quotaRepo = &subscription5hTestRepository{quotas: map[int64]Subscription5hQuota{
		7:  {WeeklyLimitUSD: 50, UsageUSD: 6},   // 12%：高于平均，仍在个人上限内也先暂停
		8:  {WeeklyLimitUSD: 50, UsageUSD: 4},   // 8%：低于平均
		9:  {WeeklyLimitUSD: 150, UsageUSD: 12}, // 用得比 7 多，但只占周额度 8%
		10: {WeeklyLimitUSD: 50, UsageUSD: 5},   // 刚好等于平均：可继续
	}}
	nextReset := now.Add(20 * time.Minute)
	reserved := Dynamic5hPressureStatus{Enabled: true, DataAvailable: true, State: Dynamic5hPressurePeak, PeakActive: true, EvaluatedAt: now, LimitRatio: 0.2, ReserveActive: true, ReserveUsageShare: 0.1, NextResetAt: &nextReset}
	svc.storeStatus(ctx, reserved)

	heavy, err := svc.subscriptionQuotaUserStatus(ctx, 7)
	require.NoError(t, err)
	require.InDelta(t, 10.0, heavy.LimitUSD, 1e-9)
	require.True(t, heavy.CurrentlyLimited)
	require.True(t, heavy.ReserveLimited)
	require.True(t, heavy.RecoverAt.Equal(nextReset), "the reserve lifts when the next account recovers")
	err = svc.CheckUser(ctx, 7)
	require.ErrorIs(t, err, ErrDynamic5hPressureLimitExceeded, "gateway handling stays the same")
	require.Contains(t, err.Error(), "保留")

	for _, userID := range []int64{8, 9, 10} {
		light, err := svc.subscriptionQuotaUserStatus(ctx, userID)
		require.NoError(t, err)
		require.False(t, light.CurrentlyLimited, userID)
		require.NoError(t, svc.CheckUser(ctx, userID))
	}

	noShare := reserved
	noShare.ReserveUsageShare = 0
	svc.storeStatus(ctx, noShare)
	require.NoError(t, svc.CheckUser(ctx, 7), "without an average share nobody is reserved out")

	svc.storeStatus(ctx, reserved)
	svc.policyRepo = &dynamic5hSnapshotRepository{policies: map[int64]Dynamic5hUserPolicy{7: {Exempt: true}}}
	require.NoError(t, svc.CheckUser(ctx, 7), "exempt users are never reserved out")
}

func TestDynamic5hRecordPressureSampleStoresAccountQuota(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 30, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	svc.historyRepo = &dynamic5hHistoryTestRepository{}
	accountRepo := &dynamic5hAccountHistoryTestRepository{now: now}
	svc.accountHistoryRepo = accountRepo
	svc.accountRepo = &dynamic5hPublicAccountRepository{accounts: []Account{
		dynamic5hTestAccount(5, now, 40, 2*time.Hour),
		{ID: 6, Platform: PlatformAnthropic, Status: StatusActive, Schedulable: true, Extra: map[string]any{"codex_5h_used_percent": 10.0}},
	}}
	require.NoError(t, svc.RecordPressureSample(ctx))
	require.Len(t, accountRepo.inserted, 1, "only OpenAI accounts with Codex usage are recorded")
	sample := accountRepo.inserted[0]
	require.Equal(t, int64(5), sample.AccountID)
	require.Equal(t, now.Truncate(time.Minute), sample.SampledAt)
	require.Equal(t, 40.0, *sample.FiveHourUsedPercent)
	require.Equal(t, 10.0, *sample.SevenDayUsedPercent)
	require.True(t, sample.FiveHourResetAt.Equal(now.Add(2*time.Hour).Truncate(time.Second)))

	require.NoError(t, svc.prunePressureHistory(ctx))
	require.Equal(t, now.Add(-dynamic5hPressureHistoryRetention), accountRepo.pruned)
}
