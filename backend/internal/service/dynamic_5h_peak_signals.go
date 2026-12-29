package service

import (
	"context"
	"math"
	"sync"
	"time"
)

// 尖峰判断使用的三个信号：
//  1. 实测消耗速度：比较各账号现在与约 30 分钟前的 5 小时用量，而不是以
//     “窗口已用量 ÷ 窗口已过时间”推估（窗口刚开始时会严重高估）。
//  2. 号池饱和：最近 10 分钟有多位用户遇到“没有可用账号”且号池确实有账号被挡，
//     或至少一半账号暂时无法使用时，压力值再低也维持尖峰（塞爆时消耗量测不到，
//     压力值反而会下降）。只看失败笔数的话，单一用户反复打到没有账号的分组就能
//     让所有人进入尖峰，所以要求多位用户与号池本身的证据。
//  3. 依剩余容量分配的个人 5 小时上限：未来 5 小时号池能提供的额度（美元）依
//     周额度比例分给最近 5 小时有用量的用户，取代固定的周额度 15%。
const (
	dynamic5hBurnLookback        = 30 * time.Minute
	dynamic5hBurnMinSpan         = 10 * time.Minute
	dynamic5hCostLookback        = 60 * time.Minute
	dynamic5hCostMinSpan         = 20 * time.Minute
	dynamic5hCostMinUnits        = 0.3
	dynamic5hDefaultUSDPerUnit   = 6.0
	dynamic5hMinUSDPerUnit       = 0.5
	dynamic5hMaxUSDPerUnit       = 100.0
	dynamic5hResetJitter         = 2 * time.Minute
	dynamic5hSignalTimeout       = 3 * time.Second
	dynamic5hLimitRatioMaxAge    = 5 * time.Minute
	dynamic5hExhaustionWindow    = 10 * time.Minute
	dynamic5hExhaustionMinEvents = 3
	dynamic5hExhaustionMinUsers  = 2
	dynamic5hExhaustionMaxEvents = 1024
	// subscription5hFloorUSD 是尖峰时每人至少保留的 5 小时额度（不超过周额度），
	// 让轻度用户在号池吃紧时仍能少量使用。
	subscription5hFloorUSD = 1.0
	// 号池目前可用的剩余量低于每 5 小时可提供量的 dynamic5hReserveShare 时，最近
	// 5 小时用量占自己周额度的比例高于活跃用户平均的人先暂停，把最后的额度保留给
	// 用得较少的用户，避免所有人一起遇到没有可用账号。
	dynamic5hReserveShare = 0.1
)

// Subscription5hDefaultRatio 与 Subscription5hFloorUSD 供仓库层计算 RecoverAt 时使用，
// 与 subscription5hLimitUSD 保持一致。
const (
	Subscription5hDefaultRatio = subscription5hWeeklyRatio
	Subscription5hFloorUSD     = subscription5hFloorUSD
)

// Dynamic5hAccountQuotaSample 是某个账号某一分钟的 5 小时／7 天用量记录。
type Dynamic5hAccountQuotaSample struct {
	AccountID           int64
	SampledAt           time.Time
	FiveHourUsedPercent *float64
	SevenDayUsedPercent *float64
	FiveHourResetAt     *time.Time
	SevenDayResetAt     *time.Time
}

// Dynamic5hAccountQuotaHistoryRepository 保存各账号的用量历史，并提供实测消耗与
// 计费金额的查询。
type Dynamic5hAccountQuotaHistoryRepository interface {
	InsertDynamic5hAccountQuotaSamples(ctx context.Context, samples []Dynamic5hAccountQuotaSample) error
	// ListDynamic5hAccountQuotaBaselines 返回每个账号在 [from, to] 内最早的一笔记录。
	ListDynamic5hAccountQuotaBaselines(ctx context.Context, from, to time.Time) ([]Dynamic5hAccountQuotaSample, error)
	PruneDynamic5hAccountQuotaHistory(ctx context.Context, before time.Time) (int64, error)
	// SumDynamic5hAccountCost 返回这些账号在 (start, end] 的实际计费金额合计。
	SumDynamic5hAccountCost(ctx context.Context, accountIDs []int64, start, end time.Time) (float64, error)
}

// dynamic5hExhaustionLog 记录“没有可用账号”的请求时间，只保留最近的事件。
type dynamic5hExhaustionLog struct {
	mu     sync.Mutex
	events []dynamic5hExhaustionEvent
}

type dynamic5hExhaustionEvent struct {
	at     time.Time
	userID int64
}

var dynamic5hPoolExhaustion = &dynamic5hExhaustionLog{}

// NoteDynamic5hPoolExhausted 记录一笔因号池没有可用账号而失败的 OpenAI 请求；
// userID 为 0 表示无法识别用户（不计入不同用户数）。
func NoteDynamic5hPoolExhausted(at time.Time, userID int64) {
	dynamic5hPoolExhaustion.note(at, userID)
}

// Dynamic5hPoolExhaustionEvents 返回最近 10 分钟记录到的笔数。
func Dynamic5hPoolExhaustionEvents(now time.Time) int {
	events, _ := dynamic5hPoolExhaustion.count(now)
	return events
}

// note 记录一笔事件。每位用户（无法识别的用户合并计算）在窗口内最多保留
// dynamic5hExhaustionMinEvents 笔，单一用户无法挤掉其他用户的记录。
func (l *dynamic5hExhaustionLog) note(at time.Time, userID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = l.trimLocked(at)
	mine := 0
	for _, event := range l.events {
		if event.userID == userID {
			mine++
		}
	}
	if mine >= dynamic5hExhaustionMinEvents {
		return
	}
	l.events = append(l.events, dynamic5hExhaustionEvent{at: at, userID: userID})
	if len(l.events) > dynamic5hExhaustionMaxEvents {
		l.events = append([]dynamic5hExhaustionEvent(nil), l.events[len(l.events)-dynamic5hExhaustionMaxEvents:]...)
	}
}

// count 返回最近 10 分钟的笔数与不同用户数。
func (l *dynamic5hExhaustionLog) count(now time.Time) (events, users int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = l.trimLocked(now)
	seen := map[int64]struct{}{}
	for _, event := range l.events {
		if event.userID > 0 {
			seen[event.userID] = struct{}{}
		}
	}
	return len(l.events), len(seen)
}

func (l *dynamic5hExhaustionLog) trimLocked(now time.Time) []dynamic5hExhaustionEvent {
	cutoff := now.Add(-dynamic5hExhaustionWindow)
	kept := l.events[:0]
	for _, event := range l.events {
		if event.at.After(cutoff) {
			kept = append(kept, event)
		}
	}
	return kept
}

func (s *Dynamic5hPressureService) exhaustionLog() *dynamic5hExhaustionLog {
	if s.exhaustion != nil {
		return s.exhaustion
	}
	return dynamic5hPoolExhaustion
}

// dynamic5hPoolSaturated 判断号池是否已塞爆：至少一半账号暂时无法使用；或最近
// 10 分钟有多位用户遇到没有可用账号，且号池确实有账号被挡。
func dynamic5hPoolSaturated(exhaustionEvents, exhaustionUsers, blocked, accounts int) bool {
	if accounts <= 0 {
		return false
	}
	if accounts >= 2 && blocked*2 >= accounts {
		return true
	}
	return blocked > 0 && exhaustionEvents >= dynamic5hExhaustionMinEvents && exhaustionUsers >= dynamic5hExhaustionMinUsers
}

// dynamic5hSampleWindow 把历史记录换成与 dynamic5hWindowDataForAccount 相同的窗口：
// 记录当时已到重置时间的窗口视为空闲。
func dynamic5hSampleWindow(sample Dynamic5hAccountQuotaSample) (used float64, resetAt time.Time, ok bool) {
	if sample.FiveHourUsedPercent == nil || sample.FiveHourResetAt == nil {
		return 0, time.Time{}, false
	}
	if !sample.FiveHourResetAt.After(sample.SampledAt) {
		return 0, sample.SampledAt.Add(dynamic5hWindow), true
	}
	return math.Max(0, math.Min(1, *sample.FiveHourUsedPercent/100)), *sample.FiveHourResetAt, true
}

// dynamic5hWindowConsumption 返回账号从 base 记录到目前窗口 cur 用掉的 5 小时窗口
// 比例。重置时间改变表示窗口已重置，新窗口的已用量即为这段时间的消耗。
func dynamic5hWindowConsumption(base Dynamic5hAccountQuotaSample, cur dynamic5hAccountWindow) (float64, bool) {
	baseUsed, baseReset, ok := dynamic5hSampleWindow(base)
	if !ok {
		return 0, false
	}
	curUsed := math.Max(0, math.Min(1, cur.used))
	diff := cur.resetAt.Sub(baseReset)
	if diff > dynamic5hResetJitter || diff < -dynamic5hResetJitter {
		return curUsed, true
	}
	return math.Max(0, curUsed-baseUsed), true
}

// dynamic5hMeasuredConsumption 计算有基准记录的账号自基准以来的消耗。rates 是每个
// 账号每小时消耗的窗口比例；units 是合计消耗；since 是最早的基准时间。
func dynamic5hMeasuredConsumption(windows []dynamic5hAccountWindow, baselines []Dynamic5hAccountQuotaSample, now time.Time) (rates map[int64]float64, units float64, since time.Time, accountIDs []int64) {
	byAccount := make(map[int64]Dynamic5hAccountQuotaSample, len(baselines))
	for _, sample := range baselines {
		byAccount[sample.AccountID] = sample
	}
	rates = map[int64]float64{}
	for _, w := range windows {
		base, ok := byAccount[w.accountID]
		if !ok || w.accountID == 0 {
			continue
		}
		elapsed := now.Sub(base.SampledAt)
		if elapsed <= 0 {
			continue
		}
		consumed, ok := dynamic5hWindowConsumption(base, w)
		if !ok {
			continue
		}
		rates[w.accountID] = consumed / elapsed.Hours()
		units += consumed
		accountIDs = append(accountIDs, w.accountID)
		if since.IsZero() || base.SampledAt.Before(since) {
			since = base.SampledAt
		}
	}
	return rates, units, since, accountIDs
}

// dynamic5hMeasuredBurnRates 返回可用来取代推估值的实测速度；有基准记录的可用账号
// 不到一半时不采用，回到原本的推估。
func (s *Dynamic5hPressureService) dynamic5hMeasuredBurnRates(ctx context.Context, windows []dynamic5hAccountWindow, now time.Time) map[int64]float64 {
	if s.accountHistoryRepo == nil {
		return nil
	}
	baselines, err := s.accountHistoryRepo.ListDynamic5hAccountQuotaBaselines(ctx, now.Add(-dynamic5hBurnLookback), now.Add(-dynamic5hBurnMinSpan))
	if err != nil || len(baselines) == 0 {
		return nil
	}
	rates, _, _, _ := dynamic5hMeasuredConsumption(windows, baselines, now)
	usable := 0
	for _, w := range windows {
		if !w.blockedUntil.After(now) {
			usable++
		}
	}
	if usable == 0 || len(rates)*2 < usable {
		return nil
	}
	return rates
}

// dynamic5hUSDPerUnit 估算号池每用掉一个 5 小时窗口（一个账号的 100%）向用户收取的
// 金额：最近约 1 小时的实际计费 ÷ 实测消耗。消耗太少时沿用上次的结果或默认值。
func (s *Dynamic5hPressureService) dynamic5hUSDPerUnit(ctx context.Context, windows []dynamic5hAccountWindow, now time.Time) float64 {
	fallback := func() float64 {
		s.mu.RLock()
		last := s.lastUSDPerUnit
		s.mu.RUnlock()
		if last > 0 {
			return last
		}
		return dynamic5hDefaultUSDPerUnit
	}
	if s.accountHistoryRepo == nil {
		return fallback()
	}
	baselines, err := s.accountHistoryRepo.ListDynamic5hAccountQuotaBaselines(ctx, now.Add(-dynamic5hCostLookback), now.Add(-dynamic5hCostMinSpan))
	if err != nil || len(baselines) == 0 {
		return fallback()
	}
	_, units, since, accountIDs := dynamic5hMeasuredConsumption(windows, baselines, now)
	if units < dynamic5hCostMinUnits || len(accountIDs) == 0 {
		return fallback()
	}
	cost, err := s.accountHistoryRepo.SumDynamic5hAccountCost(ctx, accountIDs, since, now)
	if err != nil || cost <= 0 {
		return fallback()
	}
	perUnit := math.Max(dynamic5hMinUSDPerUnit, math.Min(dynamic5hMaxUSDPerUnit, cost/units))
	s.mu.Lock()
	s.lastUSDPerUnit = perUnit
	s.mu.Unlock()
	return perUnit
}

// dynamic5hPoolUnitsPerWindow 返回号池每 5 小时可提供的窗口数：每个账号在 5 小时内
// 提供一个完整窗口；被暂时封锁的账号只计入解除后剩下的时间，整段都被封锁
// （例如 7 天额度用满）则不计。
func dynamic5hPoolUnitsPerWindow(windows []dynamic5hAccountWindow, now time.Time) float64 {
	horizon := dynamic5hWindow.Hours()
	units := 0.0
	for _, w := range windows {
		blocked := math.Max(0, w.blockedUntil.Sub(now).Hours())
		units += math.Max(0, math.Min(1, (horizon-blocked)/horizon))
	}
	return units
}

// dynamic5hReserveActive 判断是否进入保留：尖峰中且号池目前可用的剩余量低于每
// 5 小时可提供量的 10%。
func dynamic5hReserveActive(state Dynamic5hPressureState, remainingUnits, poolUnits float64) bool {
	return state == Dynamic5hPressurePeak && poolUnits > 0 && remainingUnits < poolUnits*dynamic5hReserveShare
}

// dynamic5hLimitRatio 计算个人 5 小时上限占周额度的比例：
// 号池每 5 小时可提供的额度 ÷ 活跃用户周额度合计。
// 用户最近 5 小时已用的部分会在账号窗口恢复时回到号池，已包含在每 5 小时的
// 可提供量里，不再另外加上，否则会重复计算、让上限放大。
// usageShare 是活跃用户最近 5 小时用量合计 ÷ 周额度合计，号池保留时比例高于它的
// 用户先暂停。
// 活跃用户是最近 5 小时有用量、且未豁免的订阅用户。没有活跃用户时返回 0，
// 表示沿用固定比例。读取失败时 ok 为 false，由调用方沿用上一次的比例。
func (s *Dynamic5hPressureService) dynamic5hLimitRatio(ctx context.Context, capacityUSD float64, now time.Time) (ratio, usageShare float64, ok bool) {
	if s.quotaRepo == nil || capacityUSD < 0 {
		return 0, 0, true
	}
	userIDs, err := s.quotaRepo.ListSubscription5hUserIDs(ctx, now)
	if err != nil {
		return 0, 0, false
	}
	policies, err := s.policySnapshot(ctx)
	if err != nil {
		policies = nil
	}
	weekly, usage := 0.0, 0.0
	for _, userID := range userIDs {
		if policies[userID].Exempt {
			continue
		}
		quota, err := s.quotaRepo.ReadSubscription5hQuota(ctx, userID, now, 0)
		if err != nil {
			return 0, 0, false
		}
		if quota.UsageUSD <= 0 || quota.WeeklyLimitUSD <= 0 {
			continue
		}
		weekly += quota.WeeklyLimitUSD
		usage += quota.UsageUSD
	}
	if weekly <= 0 {
		return 0, 0, true
	}
	ratio, usageShare = capacityUSD/weekly, usage/weekly
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || math.IsNaN(usageShare) || math.IsInf(usageShare, 0) {
		return 0, 0, true
	}
	return math.Max(0, math.Min(1, ratio)), math.Max(0, usageShare), true
}

// subscription5hLimitUSD 返回个人 5 小时上限：周额度 × 比例，至少保留
// subscription5hFloorUSD（不超过周额度）。比例 <= 0 时使用固定的 15%。
func subscription5hLimitUSD(weeklyUSD, ratio float64) float64 {
	if weeklyUSD <= 0 {
		return 0
	}
	if ratio <= 0 {
		ratio = subscription5hWeeklyRatio
	}
	return math.Max(weeklyUSD*ratio, math.Min(subscription5hFloorUSD, weeklyUSD))
}

// dynamic5hAccountQuotaSamples 把账号目前的 5 小时／7 天用量整理成历史记录。
func dynamic5hAccountQuotaSamples(accounts []Account, at time.Time) []Dynamic5hAccountQuotaSample {
	samples := make([]Dynamic5hAccountQuotaSample, 0, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		if a.Platform != PlatformOpenAI || !openAICodexSnapshotIdentityTrusted(a) {
			continue
		}
		sample := Dynamic5hAccountQuotaSample{AccountID: a.ID, SampledAt: at}
		if used, ok := resolveAccountExtraNumber(a.Extra, "codex_5h_used_percent"); ok {
			sample.FiveHourUsedPercent = &used
		}
		if used, ok := resolveAccountExtraNumber(a.Extra, "codex_7d_used_percent"); ok {
			sample.SevenDayUsedPercent = &used
		}
		if reset, ok := openAICodexWindowResetAt(a.Extra, "5h"); ok {
			reset = reset.UTC()
			sample.FiveHourResetAt = &reset
		}
		if reset, ok := openAICodexWindowResetAt(a.Extra, "7d"); ok {
			reset = reset.UTC()
			sample.SevenDayResetAt = &reset
		}
		if sample.FiveHourUsedPercent == nil && sample.SevenDayUsedPercent == nil {
			continue
		}
		samples = append(samples, sample)
	}
	return samples
}
