package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type Dynamic5hPressureState string

const (
	Dynamic5hPressureNormal Dynamic5hPressureState = "normal"
	Dynamic5hPressurePeak   Dynamic5hPressureState = "peak"

	dynamic5hWindow      = 5 * time.Hour
	dynamic5hActiveLease = 15 * time.Minute
)

var ErrDynamic5hPressureLimitExceeded = infraerrors.TooManyRequests(
	"DYNAMIC_5H_PRESSURE_LIMIT_EXCEEDED",
	"已达到滚动五小时限额，请等待额度恢复后重试。",
)

// ErrDynamic5hPoolReserved 与 ErrDynamic5hPressureLimitExceeded 使用相同的 reason，
// 网关照同样方式处理，只是说明不同：号池快见底时暂时保留给轻度用户。
var ErrDynamic5hPoolReserved = infraerrors.TooManyRequests(
	"DYNAMIC_5H_PRESSURE_LIMIT_EXCEEDED",
	"号池额度暂时紧张，目前保留给最近五小时用量较少的用户，请等待额度恢复后重试。",
)

type Dynamic5hPressureStatus struct {
	Enabled                    bool                   `json:"enabled"`
	DataAvailable              bool                   `json:"data_available"`
	Pressure                   float64                `json:"pressure"`
	RawPressure                float64                `json:"raw_pressure"`
	State                      Dynamic5hPressureState `json:"state"`
	PeakActive                 bool                   `json:"peak_active"`
	AccountCount               int                    `json:"account_count"`
	ActiveUserCount            int64                  `json:"active_user_count"`
	RemainingCapacity          float64                `json:"remaining_capacity"`
	BurnRatePerHour            float64                `json:"burn_rate_per_hour"`
	ProjectedDemand            float64                `json:"projected_demand"`
	EvaluatedAt                time.Time              `json:"evaluated_at"`
	Stale                      bool                   `json:"stale"`
	CapacityRecoveringNextHour float64                `json:"capacity_recovering_next_hour"`
	ExcludedAccountCount       int                    `json:"excluded_account_count"`
	// BlockedAccountCount 是计入压力值、但目前暂时无法使用（限流、过载、暂停调度、
	// 7 天用满）的账号数；它们现在没有可用量，恢复后才加回额度。
	BlockedAccountCount int        `json:"blocked_account_count"`
	NextResetAt         *time.Time `json:"next_reset_at,omitempty"`
	PeakThreshold       float64    `json:"peak_threshold"`
	NormalThreshold     float64    `json:"normal_threshold"`
	// BurnMeasured 表示消耗速度来自约 30 分钟的实测用量变化，否则为推估值。
	BurnMeasured bool `json:"burn_measured"`
	// Saturated 表示号池已塞爆（至少一半账号暂时无法使用；或最近 10 分钟多位用户
	// 遇到没有可用账号且有账号被挡），此时不论压力值都维持尖峰。ExhaustionEvents
	// 是最近 10 分钟没有可用账号的笔数。
	Saturated        bool `json:"saturated"`
	ExhaustionEvents int  `json:"exhaustion_events"`
	// CapacityUSD 是号池每 5 小时可提供的额度换算成的计费金额，USDPerCapacityUnit
	// 是每用掉一个账号 5 小时窗口对应的计费金额。
	CapacityUSD        float64 `json:"capacity_usd"`
	USDPerCapacityUnit float64 `json:"usd_per_capacity_unit"`
	// LimitRatio 是尖峰时个人 5 小时上限占周额度的比例；0 表示沿用固定的 15%。
	// LimitRatioAt 是比例最后一次成功计算的时间。
	LimitRatio   float64    `json:"limit_ratio"`
	LimitRatioAt *time.Time `json:"limit_ratio_at,omitempty"`
	// ReserveActive 表示号池目前可用的剩余量低于每 5 小时可提供量的 10%。此时最近
	// 5 小时用量占自己周额度的比例高于 ReserveUsageShare（活跃用户平均）的用户先暂停。
	ReserveActive     bool    `json:"reserve_active"`
	ReserveUsageShare float64 `json:"reserve_usage_share"`
}

type Dynamic5hUserStatus struct {
	Enabled          bool                   `json:"enabled"`
	State            Dynamic5hPressureState `json:"state"`
	LimitActive      bool                   `json:"limit_active"`
	CurrentlyLimited bool                   `json:"currently_limited"`
	UsagePercent     float64                `json:"usage_percent"`
	RemainingPercent float64                `json:"remaining_percent"`
	WindowStartedAt  *time.Time             `json:"window_started_at,omitempty"`
	RecoverAt        *time.Time             `json:"recover_at,omitempty"`
	Exempt           bool                   `json:"exempt"`
	WarningLevel     string                 `json:"warning_level"`
	QuotaAvailable   bool                   `json:"quota_available"`
	SevenDayLimitUSD float64                `json:"seven_day_limit_usd"`
	LimitUSD         float64                `json:"limit_usd"`
	UsageUSD         float64                `json:"usage_usd"`
	RemainingUSD     float64                `json:"remaining_usd"`
	// ReserveLimited 表示用户因号池保留（而非个人上限）暂时无法使用。
	ReserveLimited bool                 `json:"reserve_limited"`
	LastUsedAt     *time.Time           `json:"-"`
	Pool           *Dynamic5hPublicPool `json:"pool,omitempty"`
}

type Dynamic5hPublicPool struct {
	PressureStatus      Dynamic5hPressureStatus  `json:"pressure_status"`
	Accounts            []Dynamic5hPublicAccount `json:"accounts"`
	FiveHourUsedPercent *float64                 `json:"five_hour_used_percent,omitempty"`
	FiveHourSampleCount int                      `json:"five_hour_sample_count"`
	SevenDayUsedPercent *float64                 `json:"seven_day_used_percent,omitempty"`
	SevenDaySampleCount int                      `json:"seven_day_sample_count"`
	// UsableAccountCount 是计入号池总览的账号数（账号本身可用；用满等重置、限流、
	// 过载、暂时不可用都算可用）。样本数小于此值的差额为缺少可信窗口数据的账号。
	UsableAccountCount int `json:"usable_account_count"`
	// FiveHourRecovery／SevenDayRecovery 依各账号重置时间预测的可用量恢复进程。
	FiveHourRecovery []Dynamic5hRecoveryStep `json:"five_hour_recovery,omitempty"`
	SevenDayRecovery []Dynamic5hRecoveryStep `json:"seven_day_recovery,omitempty"`
	// ResetCreditCount 是可用账号剩余的重置卡总数（已过期的不计；影子账号与母账号
	// 共用卡片不重复计算）。ResetCreditAccountCount 是有重置卡数据的账号数。
	ResetCreditCount        int        `json:"reset_credit_count"`
	ResetCreditAccountCount int        `json:"reset_credit_account_count"`
	ResetCreditNextExpireAt *time.Time `json:"reset_credit_next_expire_at,omitempty"`
	// ResetCredits 列出每张剩余重置卡（依到期时间排序，不含账号信息）。
	// 上游只回报张数、没有逐张明细的卡片，ExpiresAt 为空并排在最后。
	ResetCredits []Dynamic5hPublicResetCredit `json:"reset_credits,omitempty"`
	Stale        bool                         `json:"stale"`
	EvaluatedAt  time.Time                    `json:"evaluated_at"`
	NextResetAt  *time.Time                   `json:"next_reset_at,omitempty"`
}

// Dynamic5hPublicResetCredit 是一张剩余重置卡。
type Dynamic5hPublicResetCredit struct {
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Dynamic5hRecoveryStep 是号池可用量在某个时间点因账号窗口重置而回升后的状态。
type Dynamic5hRecoveryStep struct {
	At time.Time `json:"at"`
	// AvailablePercent 是此时间点之后的号池平均可用量（0–100）。
	AvailablePercent float64 `json:"available_percent"`
	// GainedPercent 是此时间点相较前一步回升的平均可用量。
	GainedPercent float64 `json:"gained_percent"`
	// Accounts 是此时间点重置的账号数。
	Accounts int `json:"accounts"`
}

type Dynamic5hPublicAccount struct {
	Name          string     `json:"name"`
	Platform      string     `json:"platform"`
	Included      bool       `json:"included"`
	Reason        string     `json:"reason"`
	FiveHourUsed  *float64   `json:"five_hour_used_percent,omitempty"`
	FiveHourReset *time.Time `json:"five_hour_reset_at,omitempty"`
	SevenDayUsed  *float64   `json:"seven_day_used_percent,omitempty"`
	SevenDayReset *time.Time `json:"seven_day_reset_at,omitempty"`
}

type Dynamic5hAdminUserStatus struct {
	UserID int64  `json:"user_id"`
	Email  string `json:"email"`
	Active bool   `json:"active"`
	Dynamic5hUserStatus
}

type Dynamic5hUserPolicy struct {
	Exempt bool `json:"exempt"`
}

// Dynamic5hPressureThresholds are the administrator-controlled hysteresis
// thresholds for entering and leaving peak mode. Values are pressure ratios.
type Dynamic5hPressureThresholds struct {
	PeakThreshold   float64 `json:"peak_threshold"`
	NormalThreshold float64 `json:"normal_threshold"`
}

type Dynamic5hAuditLog struct {
	ID          int64                `json:"id"`
	UserID      int64                `json:"user_id"`
	ActorUserID *int64               `json:"actor_user_id,omitempty"`
	ActorEmail  string               `json:"actor_email"`
	UserEmail   string               `json:"user_email"`
	Action      string               `json:"action"`
	BeforeUsage *float64             `json:"before_usage,omitempty"`
	AfterUsage  *float64             `json:"after_usage,omitempty"`
	OldPolicy   *Dynamic5hUserPolicy `json:"old_policy,omitempty"`
	NewPolicy   *Dynamic5hUserPolicy `json:"new_policy,omitempty"`
	CreatedAt   time.Time            `json:"created_at"`
}

type Dynamic5hPolicyRepository interface {
	GetUserPolicy(context.Context, int64) (Dynamic5hUserPolicy, bool, error)
	ListUserPolicies(context.Context) (map[int64]Dynamic5hUserPolicy, error)
	UpsertUserPolicy(context.Context, int64, Dynamic5hUserPolicy, int64) error
	RecordUsageReset(context.Context, int64, int64, float64, float64) error
	ListAuditLogs(context.Context, int) ([]Dynamic5hAuditLog, error)
}

// Dynamic5hPressureSettingsRepository persists the pool pressure thresholds.
// It is kept separate from the user policy repository so deployments that use
// an alternative policy store can still use the built-in configuration values.
type Dynamic5hPressureSettingsRepository interface {
	GetDynamic5hPressureThresholds(context.Context) (Dynamic5hPressureThresholds, bool, error)
	SetDynamic5hPressureThresholds(context.Context, Dynamic5hPressureThresholds, int64) error
}

type Dynamic5hAccountDiagnostic struct {
	AccountID     int64      `json:"account_id"`
	Name          string     `json:"name"`
	Platform      string     `json:"platform"`
	Included      bool       `json:"included"`
	Reason        string     `json:"reason"`
	FiveHourUsed  *float64   `json:"five_hour_used_percent,omitempty"`
	FiveHourReset *time.Time `json:"five_hour_reset_at,omitempty"`
	SevenDayUsed  *float64   `json:"seven_day_used_percent,omitempty"`
	SevenDayReset *time.Time `json:"seven_day_reset_at,omitempty"`
	RejoinAt      *time.Time `json:"rejoin_at,omitempty"`
}

type Dynamic5hAdminOverview struct {
	Pool      Dynamic5hPressureStatus      `json:"pool"`
	Users     []Dynamic5hAdminUserStatus   `json:"users"`
	Accounts  []Dynamic5hAccountDiagnostic `json:"accounts"`
	AuditLogs []Dynamic5hAuditLog          `json:"audit_logs"`
	Metrics   Dynamic5hMetricsSnapshot     `json:"metrics"`
}

type dynamic5hAccountWindow struct {
	accountID int64
	used      float64
	resetAt   time.Time
	// blockedUntil 非零且晚于现在时，账号目前无法使用（限流、过载、暂停调度或
	// 7 天用满），到此时间才恢复可用。
	blockedUntil time.Time
}

// dynamic5hRestoreEvent 是某个账号在 afterHours 小时后加回的可用量（以一个
// 5 小时窗口为 1）。
type dynamic5hRestoreEvent struct{ afterHours, restored float64 }

// Dynamic5hPressureCache keeps cache technology and key layout outside the
// service layer. Cache errors always result in fail-open enforcement.
type Dynamic5hPressureCache interface {
	LoadStatus(ctx context.Context) (Dynamic5hPressureStatus, bool, error)
	StoreStatus(ctx context.Context, status Dynamic5hPressureStatus) error
	AcquireRefreshLock(ctx context.Context, token string, ttl time.Duration) (bool, error)
	ReleaseRefreshLock(ctx context.Context, token string) error
}

type Dynamic5hPressureService struct {
	accountRepo  AccountRepository
	userRepo     UserRepository
	policyRepo   Dynamic5hPolicyRepository
	settingsRepo Dynamic5hPressureSettingsRepository
	quotaRepo    Subscription5hQuotaRepository
	historyRepo  Dynamic5hPressureHistoryRepository
	// accountHistoryRepo 保存各账号的用量历史，用于实测消耗速度与每窗口金额。
	accountHistoryRepo Dynamic5hAccountQuotaHistoryRepository
	exhaustion         *dynamic5hExhaustionLog
	recorder           dynamic5hHistoryRecorder
	cache              Dynamic5hPressureCache
	cfg                config.Dynamic5hPressureConfig

	mu                 sync.RWMutex
	status             Dynamic5hPressureStatus
	refreshing         bool
	lastAttempt        time.Time
	now                func() time.Time
	policyMu           sync.Mutex
	policies           map[int64]Dynamic5hUserPolicy
	policyLoadedAt     time.Time
	policyAttemptAt    time.Time
	thresholdMu        sync.RWMutex
	thresholdsLoaded   bool
	thresholdsLoadedAt time.Time
	peakThreshold      float64
	normalThreshold    float64
	metrics            dynamic5hMetrics
	lastUSDPerUnit     float64
}

func NewDynamic5hPressureService(accountRepo AccountRepository, cache Dynamic5hPressureCache, cfg *config.Config, userRepo ...UserRepository) *Dynamic5hPressureService {
	pressureCfg := config.Dynamic5hPressureConfig{}
	if cfg != nil {
		pressureCfg = cfg.Gateway.Dynamic5hPressure
	}
	pressureCfg = normalizeDynamic5hPressureConfig(pressureCfg)
	s := &Dynamic5hPressureService{
		accountRepo: accountRepo, cache: cache, cfg: pressureCfg, now: time.Now,
		peakThreshold: pressureCfg.PeakThreshold, normalThreshold: pressureCfg.NormalThreshold,
	}
	if len(userRepo) > 0 {
		s.userRepo = userRepo[0]
	}
	s.status = Dynamic5hPressureStatus{Enabled: pressureCfg.Enabled, State: Dynamic5hPressureNormal}
	return s
}

func ProvideDynamic5hPressureService(accountRepo AccountRepository, cache Dynamic5hPressureCache, cfg *config.Config, userRepo UserRepository, policyRepo Dynamic5hPolicyRepository) *Dynamic5hPressureService {
	svc := NewDynamic5hPressureService(accountRepo, cache, cfg, userRepo)
	svc.policyRepo = policyRepo
	if settingsRepo, ok := policyRepo.(Dynamic5hPressureSettingsRepository); ok {
		svc.settingsRepo = settingsRepo
	}
	svc.quotaRepo, _ = policyRepo.(Subscription5hQuotaRepository)
	svc.historyRepo, _ = policyRepo.(Dynamic5hPressureHistoryRepository)
	svc.accountHistoryRepo, _ = policyRepo.(Dynamic5hAccountQuotaHistoryRepository)
	svc.StartHistoryRecorder()
	return svc
}

func normalizeDynamic5hPressureConfig(c config.Dynamic5hPressureConfig) config.Dynamic5hPressureConfig {
	if c.RefreshIntervalSeconds <= 0 {
		c.RefreshIntervalSeconds = 30
	}
	if c.PeakThreshold <= 0 {
		c.PeakThreshold = 1.0
	}
	if c.NormalThreshold <= 0 || c.NormalThreshold > c.PeakThreshold {
		c.NormalThreshold = math.Min(0.9, c.PeakThreshold*0.9)
	}
	if c.EWMAAlpha <= 0 || c.EWMAAlpha > 1 {
		c.EWMAAlpha = 0.35
	}
	return c
}

func (s *Dynamic5hPressureService) currentPressureConfig() config.Dynamic5hPressureConfig {
	if s == nil {
		return config.Dynamic5hPressureConfig{}
	}
	s.thresholdMu.RLock()
	peak, normal := s.peakThreshold, s.normalThreshold
	s.thresholdMu.RUnlock()
	c := s.cfg
	if peak > 0 {
		c.PeakThreshold = peak
	}
	if normal > 0 {
		c.NormalThreshold = normal
	}
	return normalizeDynamic5hPressureConfig(c)
}

func validateDynamic5hPressureThresholds(thresholds Dynamic5hPressureThresholds) error {
	if math.IsNaN(thresholds.PeakThreshold) || math.IsInf(thresholds.PeakThreshold, 0) ||
		math.IsNaN(thresholds.NormalThreshold) || math.IsInf(thresholds.NormalThreshold, 0) ||
		thresholds.NormalThreshold <= 0 || thresholds.PeakThreshold <= 0 ||
		thresholds.NormalThreshold > thresholds.PeakThreshold {
		return fmt.Errorf("dynamic 5h thresholds must satisfy 0 < normal_threshold <= peak_threshold")
	}
	return nil
}

func (s *Dynamic5hPressureService) loadPersistedPressureThresholds(ctx context.Context) error {
	if s == nil || s.settingsRepo == nil {
		return nil
	}
	s.thresholdMu.Lock()
	if s.thresholdsLoaded && s.now().Sub(s.thresholdsLoadedAt) >= 0 && s.now().Sub(s.thresholdsLoadedAt) < 30*time.Second {
		s.thresholdMu.Unlock()
		return nil
	}
	thresholds, found, err := s.settingsRepo.GetDynamic5hPressureThresholds(ctx)
	if err != nil {
		s.thresholdMu.Unlock()
		return err
	}
	if found && validateDynamic5hPressureThresholds(thresholds) == nil {
		s.peakThreshold = thresholds.PeakThreshold
		s.normalThreshold = thresholds.NormalThreshold
	}
	s.thresholdsLoaded = true
	s.thresholdsLoadedAt = s.now()
	s.thresholdMu.Unlock()
	return nil
}

// AdminPressureConfig returns the effective thresholds used by the pressure
// state machine. Persisted values take precedence over YAML defaults.
func (s *Dynamic5hPressureService) AdminPressureConfig(ctx context.Context) Dynamic5hPressureThresholds {
	if s == nil {
		return Dynamic5hPressureThresholds{}
	}
	_ = s.loadPersistedPressureThresholds(ctx)
	c := s.currentPressureConfig()
	return Dynamic5hPressureThresholds{PeakThreshold: c.PeakThreshold, NormalThreshold: c.NormalThreshold}
}

// SetAdminPressureConfig validates and persists new pressure thresholds before
// making them active in this process.
func (s *Dynamic5hPressureService) SetAdminPressureConfig(ctx context.Context, thresholds Dynamic5hPressureThresholds, actorID int64) error {
	if s == nil {
		return fmt.Errorf("dynamic 5h pressure service unavailable")
	}
	if err := validateDynamic5hPressureThresholds(thresholds); err != nil {
		return err
	}
	if s.settingsRepo != nil {
		if err := s.settingsRepo.SetDynamic5hPressureThresholds(ctx, thresholds, actorID); err != nil {
			return err
		}
	}
	s.thresholdMu.Lock()
	s.peakThreshold = thresholds.PeakThreshold
	s.normalThreshold = thresholds.NormalThreshold
	s.thresholdsLoaded = true
	s.thresholdsLoadedAt = s.now()
	s.thresholdMu.Unlock()
	return nil
}

func (s *Dynamic5hPressureService) MaybeRefresh() {
	if s == nil || !s.cfg.Enabled || s.accountRepo == nil {
		return
	}
	now := s.now()
	s.mu.Lock()
	if s.refreshing || now.Sub(s.lastAttempt) < time.Duration(s.cfg.RefreshIntervalSeconds)*time.Second {
		s.mu.Unlock()
		return
	}
	s.refreshing = true
	s.lastAttempt = now
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := s.Refresh(ctx); err != nil {
			slog.Warn("dynamic 5h pressure refresh failed; retaining last-good state", "error", err)
		}
		s.mu.Lock()
		s.refreshing = false
		s.mu.Unlock()
	}()
}

func (s *Dynamic5hPressureService) Refresh(ctx context.Context) (Dynamic5hPressureStatus, error) {
	if s == nil {
		return Dynamic5hPressureStatus{State: Dynamic5hPressureNormal}, nil
	}
	if err := s.loadPersistedPressureThresholds(ctx); err != nil {
		slog.Warn("dynamic 5h pressure thresholds could not be loaded; using current values", "error", err)
	}
	pressureCfg := s.currentPressureConfig()
	if !pressureCfg.Enabled {
		status := Dynamic5hPressureStatus{State: Dynamic5hPressureNormal, EvaluatedAt: s.now().UTC()}
		s.storeStatus(ctx, status)
		return status, nil
	}
	if s.accountRepo == nil {
		return s.cachedStatus(), nil
	}
	lockToken, acquired := s.acquireRefreshLock(ctx)
	if !acquired {
		return s.loadStatus(ctx), nil
	}
	defer s.releaseRefreshLock(context.Background(), lockToken)
	accounts, err := s.accountRepo.ListActive(ctx)
	if err != nil {
		s.metrics.refreshFailures.Add(1)
		return s.cachedStatus(), err
	}
	now := s.now().UTC()
	windows := make([]dynamic5hAccountWindow, 0, len(accounts))
	var recoveringNextHour float64
	var nextResetAt *time.Time
	blockedCount := 0
	for i := range accounts {
		w, ok := dynamic5hPressureWindowForAccount(&accounts[i], now)
		if !ok {
			continue
		}
		w.accountID = accounts[i].ID
		windows = append(windows, w)
		if w.blockedUntil.After(now) {
			blockedCount++
		}
		for _, event := range dynamic5hRestoreEventsFor(w, now) {
			if event.afterHours <= 1 {
				recoveringNextHour += event.restored
			}
			at := now.Add(time.Duration(event.afterHours * float64(time.Hour)))
			if nextResetAt == nil || at.Before(*nextResetAt) {
				nextResetAt = &at
			}
		}
	}
	// 三个尖峰信号共用较短的时限：查询变慢时退回原本的推估，不拖住状态发布。
	signalCtx, cancelSignals := context.WithTimeout(ctx, dynamic5hSignalTimeout)
	defer cancelSignals()
	measuredRates := s.dynamic5hMeasuredBurnRates(signalCtx, windows, now)
	raw, remaining, burnPerHour, projected := calculateDynamic5hPressureWithRates(windows, now, measuredRates)
	previous := s.loadStatus(ctx)
	pressure := raw
	if previous.DataAvailable {
		pressure = pressureCfg.EWMAAlpha*raw + (1-pressureCfg.EWMAAlpha)*previous.Pressure
	}
	if math.IsNaN(pressure) || math.IsInf(pressure, 0) {
		pressure = 0
	}
	pressure = math.Min(100, pressure)
	state := nextDynamic5hPressureState(previous.State, pressure, len(windows) > 0, pressureCfg)
	exhaustionEvents, exhaustionUsers := s.exhaustionLog().count(now)
	saturated := dynamic5hPoolSaturated(exhaustionEvents, exhaustionUsers, blockedCount, len(windows))
	if saturated {
		state = Dynamic5hPressurePeak
	}
	usdPerUnit := s.dynamic5hUSDPerUnit(signalCtx, windows, now)
	poolUnits := dynamic5hPoolUnitsPerWindow(windows, now)
	capacityUSD := poolUnits * usdPerUnit
	limitRatio, usageShare, ok := s.dynamic5hLimitRatio(signalCtx, capacityUSD, now)
	limitRatioAt := &now
	if !ok {
		// 读取失败时短时间沿用上一次的比例；太久没有成功计算就退回固定 15%，
		// 也不依比例暂停任何人。
		limitRatio, usageShare, limitRatioAt = 0, 0, nil
		if previous.LimitRatioAt != nil && now.Sub(*previous.LimitRatioAt) <= dynamic5hLimitRatioMaxAge {
			limitRatio, usageShare, limitRatioAt = previous.LimitRatio, previous.ReserveUsageShare, previous.LimitRatioAt
		}
	}
	status := Dynamic5hPressureStatus{
		Enabled: true, DataAvailable: len(windows) > 0,
		Pressure: pressure, RawPressure: raw, State: state, PeakActive: state == Dynamic5hPressurePeak,
		AccountCount: len(windows), RemainingCapacity: remaining,
		BurnRatePerHour: burnPerHour, ProjectedDemand: projected,
		EvaluatedAt:                now,
		CapacityRecoveringNextHour: recoveringNextHour, ExcludedAccountCount: len(accounts) - len(windows), NextResetAt: nextResetAt,
		BlockedAccountCount: blockedCount,
		PeakThreshold:       pressureCfg.PeakThreshold, NormalThreshold: pressureCfg.NormalThreshold,
		BurnMeasured: measuredRates != nil, Saturated: saturated, ExhaustionEvents: exhaustionEvents,
		CapacityUSD: capacityUSD, USDPerCapacityUnit: usdPerUnit,
		LimitRatio: limitRatio, LimitRatioAt: limitRatioAt,
		ReserveActive: dynamic5hReserveActive(state, remaining, poolUnits), ReserveUsageShare: usageShare,
	}
	s.storeStatus(ctx, status)
	return status, nil
}

// calculateDynamic5hPressureWithRates 以未来 5 小时的预估需求除以这段时间真正用得到的
// 容量。容量 = 现在可用的剩余量 + 各账号在预测期间内恢复的额度；账号重置时加回
// 的额度等于它目前已用掉的部分（被暂时封锁的账号则在解除时加回）。需求只依
// 目前可用账号的消耗速度估计：rates 内有实测速度的账号以实测值取代
// “窗口已用量 ÷ 已过时间”的推估，rates 为 nil 时全部使用推估。
func calculateDynamic5hPressureWithRates(windows []dynamic5hAccountWindow, now time.Time, rates map[int64]float64) (pressure, remaining, burnPerHour, projected float64) {
	horizon := dynamic5hWindow.Hours()
	events := make([]dynamic5hRestoreEvent, 0, len(windows))
	for _, w := range windows {
		u := math.Max(0, math.Min(1, w.used))
		remainingHours := math.Min(horizon, w.resetAt.Sub(now).Hours())
		if remainingHours <= 0 {
			continue
		}
		// 被封锁的账号现在没有在消耗：原本的流量已转到其他账号、反映在它们的
		// 消耗速度里。再把它过去的速度算进需求会重复计算，让恢复前的压力虚高。
		if !w.blockedUntil.After(now) {
			if rate, ok := rates[w.accountID]; ok && w.accountID != 0 {
				burnPerHour += rate
			} else {
				elapsed := math.Max(5.0/60.0, horizon-remainingHours)
				burnPerHour += u / elapsed
			}
			remaining += 1 - u
		}
		events = append(events, dynamic5hRestoreEventsFor(w, now)...)
	}
	projected = burnPerHour * horizon
	effectiveRemaining := remaining + dynamic5hUsefulRecovery(events, burnPerHour, horizon)
	if effectiveRemaining <= 0 {
		if projected > 0 {
			return 100, remaining, burnPerHour, projected
		}
		return 0, remaining, burnPerHour, projected
	}
	return projected / effectiveRemaining, remaining, burnPerHour, projected
}

// dynamic5hRestoreEventsFor 返回账号在未来加回可用量的时间点。可用账号在窗口重置时
// 加回已用量；被封锁的账号若在重置前解除，先在解除时加回未用部分、重置时再加回
// 已用部分，否则在解除时直接得到完整的新窗口。
func dynamic5hRestoreEventsFor(w dynamic5hAccountWindow, now time.Time) []dynamic5hRestoreEvent {
	u := math.Max(0, math.Min(1, w.used))
	resetHours := w.resetAt.Sub(now).Hours()
	if !w.blockedUntil.After(now) {
		if u > 0 && resetHours > 0 {
			return []dynamic5hRestoreEvent{{afterHours: resetHours, restored: u}}
		}
		return nil
	}
	blockedHours := w.blockedUntil.Sub(now).Hours()
	if blockedHours >= resetHours {
		return []dynamic5hRestoreEvent{{afterHours: blockedHours, restored: 1}}
	}
	var events []dynamic5hRestoreEvent
	if 1-u > 0 {
		events = append(events, dynamic5hRestoreEvent{afterHours: blockedHours, restored: 1 - u})
	}
	if u > 0 {
		events = append(events, dynamic5hRestoreEvent{afterHours: resetHours, restored: u})
	}
	return events
}

// dynamic5hUsefulRecovery 计算预测期间内真正用得到的恢复额度：在 t 小时后加回的
// 额度只能供 t 之后的需求使用，所以所有在 t 之后加回的额度合计不能超过
// burnPerHour × (horizon − t)。由最晚的恢复往前逐一套用这个上限即为最大可计入量。
func dynamic5hUsefulRecovery(events []dynamic5hRestoreEvent, burnPerHour, horizonHours float64) float64 {
	sorted := append([]dynamic5hRestoreEvent(nil), events...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].afterHours > sorted[j].afterHours })
	credited := 0.0
	for _, event := range sorted {
		if event.restored <= 0 || event.afterHours >= horizonHours {
			continue
		}
		room := burnPerHour*(horizonHours-math.Max(0, event.afterHours)) - credited
		if room <= 0 {
			continue
		}
		credited += math.Min(event.restored, room)
	}
	return credited
}

func nextDynamic5hPressureState(previous Dynamic5hPressureState, pressure float64, available bool, c config.Dynamic5hPressureConfig) Dynamic5hPressureState {
	if !available {
		return Dynamic5hPressureNormal
	}
	if previous == Dynamic5hPressurePeak {
		if pressure < c.NormalThreshold {
			return Dynamic5hPressureNormal
		}
		return Dynamic5hPressurePeak
	}
	if pressure >= c.PeakThreshold {
		return Dynamic5hPressurePeak
	}
	return Dynamic5hPressureNormal
}

// dynamic5hPressureWindowForAccount 返回计入压力值的账号窗口。除了目前可用的账号，
// 暂时无法使用（限流、过载、暂停调度、7 天用满）的账号也会计入：现在没有可用量，
// 但会在 blockedUntil 恢复。停用、未参与调度、授权到期等账号不计入。
func dynamic5hPressureWindowForAccount(a *Account, now time.Time) (dynamic5hAccountWindow, bool) {
	if a == nil || !a.Schedulable || !a.IsActive() {
		return dynamic5hAccountWindow{}, false
	}
	if a.AutoPauseOnExpired && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
		return dynamic5hAccountWindow{}, false
	}
	if a.IsAPIKeyOrBedrock() && a.IsQuotaExceeded() {
		return dynamic5hAccountWindow{}, false
	}
	w, ok := dynamic5hWindowDataForAccount(a, now)
	if !ok {
		return dynamic5hAccountWindow{}, false
	}
	for _, until := range []*time.Time{a.RateLimitResetAt, a.OverloadUntil, a.TempUnschedulableUntil} {
		if until != nil && until.After(now) && until.After(w.blockedUntil) {
			w.blockedUntil = *until
		}
	}
	if used, ok := resolveAccountExtraNumber(a.Extra, "codex_7d_used_percent"); ok && used >= 100 {
		reset := parseSchedulingResetAt(a.Extra["codex_7d_reset_at"])
		switch {
		case reset == nil:
			// 没有 7 天重置时间：预测期间内不会恢复。
			w.blockedUntil = now.Add(365 * 24 * time.Hour)
		case reset.After(now) && reset.After(w.blockedUntil):
			w.blockedUntil = *reset
		}
	}
	return w, true
}

func dynamic5hWindowDataForAccount(a *Account, now time.Time) (dynamic5hAccountWindow, bool) {
	if a == nil {
		return dynamic5hAccountWindow{}, false
	}
	platform := strings.ToLower(strings.TrimSpace(a.Platform))
	if platform != PlatformOpenAI {
		return dynamic5hAccountWindow{}, false
	}
	switch platform {
	case PlatformOpenAI:
		if !openAICodexSnapshotIdentityTrusted(a) {
			return dynamic5hAccountWindow{}, false
		}
		used, ok := resolveAccountExtraNumber(a.Extra, "codex_5h_used_percent")
		resetAt, hasReset := openAICodexWindowResetAt(a.Extra, "5h")
		if !ok || !hasReset {
			return dynamic5hAccountWindow{}, false
		}
		if !resetAt.After(now) {
			// A rolling window that reset before the account was used again is a
			// fresh idle window. The synthetic deadline is internal forecasting
			// state; the real next reset starts with the account's next use.
			return dynamic5hAccountWindow{used: 0, resetAt: now.Add(dynamic5hWindow)}, true
		}
		return dynamic5hAccountWindow{used: used / 100, resetAt: resetAt}, true
	default:
		return dynamic5hAccountWindow{}, false
	}
}

func (s *Dynamic5hPressureService) AdminStatus(ctx context.Context, refresh bool) Dynamic5hPressureStatus {
	if s == nil {
		return Dynamic5hPressureStatus{State: Dynamic5hPressureNormal}
	}
	if refresh {
		if status, err := s.Refresh(ctx); err == nil {
			return s.usableStatus(status)
		}
	} else {
		s.MaybeRefresh()
	}
	return s.loadStatus(ctx)
}

func (s *Dynamic5hPressureService) PublicUserStatus(ctx context.Context, userID int64) (Dynamic5hUserStatus, error) {
	result, err := s.subscriptionQuotaUserStatus(ctx, userID)
	if err != nil {
		return result, err
	}
	pressure := s.AdminStatus(ctx, false)
	result.Pool = &Dynamic5hPublicPool{PressureStatus: pressure, Accounts: []Dynamic5hPublicAccount{}, Stale: pressure.Stale, EvaluatedAt: pressure.EvaluatedAt, NextResetAt: pressure.NextResetAt}
	if s.accountRepo != nil {
		accounts, err := s.accountRepo.ListAllWithFilters(ctx, "", "", "", "", 0, "")
		if err != nil {
			return result, err
		}
		summary := dynamic5hPublicPoolSummaryFor(accounts, s.now().UTC())
		result.Pool.FiveHourUsedPercent, result.Pool.FiveHourSampleCount = summary.fiveHour.used, summary.fiveHour.count
		result.Pool.SevenDayUsedPercent, result.Pool.SevenDaySampleCount = summary.sevenDay.used, summary.sevenDay.count
		result.Pool.FiveHourRecovery, result.Pool.SevenDayRecovery = summary.fiveHour.recovery, summary.sevenDay.recovery
		result.Pool.UsableAccountCount = summary.usable
		result.Pool.ResetCreditCount = summary.resetCredits.count
		result.Pool.ResetCreditAccountCount = summary.resetCredits.accounts
		result.Pool.ResetCreditNextExpireAt = summary.resetCredits.nextExpireAt
		result.Pool.ResetCredits = summary.resetCredits.cards
		// 一般用户的号池总览只显示整体用量与恢复预测，不返回个别账号
		// （名称、状态、窗口数据）；Accounts 保持空数组以兼容旧前端。
	}
	return result, nil
}

type dynamic5hPublicWindowSummary struct {
	used     *float64
	count    int
	recovery []Dynamic5hRecoveryStep
}

type dynamic5hPublicPoolSummary struct {
	usable       int
	fiveHour     dynamic5hPublicWindowSummary
	sevenDay     dynamic5hPublicWindowSummary
	resetCredits dynamic5hPublicResetCredits
}

type dynamic5hPublicResetCredits struct {
	count        int
	accounts     int
	nextExpireAt *time.Time
	cards        []Dynamic5hPublicResetCredit
}

// dynamic5hPublicAccountResetCreditCards 返回账号未过期的每张重置卡。
func dynamic5hPublicAccountResetCreditCards(a *Account, now time.Time) (cards []Dynamic5hPublicResetCredit, ok bool) {
	if a == nil || a.Extra == nil {
		return nil, false
	}
	raw, exists := a.Extra[openaiQuotaResetCreditsKey]
	if !exists || raw == nil {
		return nil, false
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	var snapshot OpenAIRateLimitResetCredits
	if err := json.Unmarshal(encoded, &snapshot); err != nil {
		return nil, false
	}
	if len(snapshot.Credits) == 0 {
		for i := 0; i < snapshot.AvailableCount; i++ {
			cards = append(cards, Dynamic5hPublicResetCredit{})
		}
		return cards, true
	}
	for _, credit := range snapshot.Credits {
		expires := strings.TrimSpace(credit.ExpiresAt)
		at, err := time.Parse(time.RFC3339, expires)
		if expires == "" || err != nil {
			cards = append(cards, Dynamic5hPublicResetCredit{})
			continue
		}
		if !at.After(now) {
			continue
		}
		value := at
		cards = append(cards, Dynamic5hPublicResetCredit{ExpiresAt: &value})
	}
	return cards, true
}

type dynamic5hPublicWindowSample struct {
	used    float64
	resetAt *time.Time
}

// dynamic5hPublicAccountUsable 判断账号本身是否可用（号池总览的计入条件）。
// 额度用满等待重置、上游限流、过载或暂时不可调度都属于「可用但暂时没有余量」，
// 会以实际用量计入；只排除停用、未参与调度、授权到期、本地额度上限与非 OpenAI 账号。
// 此函数只用于显示，不影响尖峰判断使用的 dynamic5hPressureWindowForAccount。
func dynamic5hPublicAccountUsable(a *Account, now time.Time) bool {
	if a == nil || !a.Schedulable || !a.IsActive() {
		return false
	}
	if a.AutoPauseOnExpired && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
		return false
	}
	if a.IsAPIKeyOrBedrock() && a.IsQuotaExceeded() {
		return false
	}
	return strings.ToLower(strings.TrimSpace(a.Platform)) == PlatformOpenAI
}

func dynamic5hPublicFiveHourSample(a *Account, now time.Time) (dynamic5hPublicWindowSample, bool) {
	window, ok := dynamic5hWindowDataForAccount(a, now)
	if !ok || !finitePercent(window.used*100) {
		return dynamic5hPublicWindowSample{}, false
	}
	sample := dynamic5hPublicWindowSample{used: clampPercent(window.used * 100)}
	if sample.used > 0 && window.resetAt.After(now) {
		resetAt := window.resetAt
		sample.resetAt = &resetAt
	}
	return sample, true
}

func dynamic5hPublicSevenDaySample(a *Account, now time.Time) (dynamic5hPublicWindowSample, bool) {
	if !openAICodexSnapshotIdentityTrusted(a) {
		return dynamic5hPublicWindowSample{}, false
	}
	used, ok := resolveAccountExtraNumber(a.Extra, "codex_7d_used_percent")
	if !ok || !finitePercent(used) {
		return dynamic5hPublicWindowSample{}, false
	}
	reset := parseSchedulingResetAt(a.Extra["codex_7d_reset_at"])
	if reset != nil && !reset.After(now) {
		// 已到重置时间：视为新的空闲窗口。
		return dynamic5hPublicWindowSample{used: 0}, true
	}
	sample := dynamic5hPublicWindowSample{used: clampPercent(used)}
	if sample.used > 0 && reset != nil {
		sample.resetAt = reset
	}
	return sample, true
}

func dynamic5hPublicPoolSummaryFor(accounts []Account, now time.Time) dynamic5hPublicPoolSummary {
	var summary dynamic5hPublicPoolSummary
	var fiveHour, sevenDay []dynamic5hPublicWindowSample
	for index := range accounts {
		account := &accounts[index]
		if !dynamic5hPublicAccountUsable(account, now) {
			continue
		}
		summary.usable++
		if !account.IsShadow() {
			if cards, ok := dynamic5hPublicAccountResetCreditCards(account, now); ok {
				summary.resetCredits.count += len(cards)
				summary.resetCredits.accounts++
				summary.resetCredits.cards = append(summary.resetCredits.cards, cards...)
				for _, card := range cards {
					if card.ExpiresAt != nil && (summary.resetCredits.nextExpireAt == nil || card.ExpiresAt.Before(*summary.resetCredits.nextExpireAt)) {
						summary.resetCredits.nextExpireAt = card.ExpiresAt
					}
				}
			}
		}
		sevenDaySample, hasSevenDay := dynamic5hPublicSevenDaySample(account, now)
		if hasSevenDay {
			sevenDay = append(sevenDay, sevenDaySample)
		}
		if sample, ok := dynamic5hPublicFiveHourSample(account, now); ok {
			// 7 天额度已用满时，即使 5 小时窗口是空的也无法使用：5 小时视为用满，
			// 并在 7 天重置时才恢复（没有重置时间则不列入恢复预测）。
			if hasSevenDay && sevenDaySample.used >= 100 {
				sample.used = 100
				sample.resetAt = sevenDaySample.resetAt
			}
			fiveHour = append(fiveHour, sample)
		}
	}
	sort.SliceStable(summary.resetCredits.cards, func(i, j int) bool {
		a, b := summary.resetCredits.cards[i].ExpiresAt, summary.resetCredits.cards[j].ExpiresAt
		switch {
		case a == nil:
			return false
		case b == nil:
			return true
		default:
			return a.Before(*b)
		}
	})
	summary.fiveHour = dynamic5hSummarizePublicWindow(fiveHour)
	summary.sevenDay = dynamic5hSummarizePublicWindow(sevenDay)
	return summary
}

// dynamic5hSummarizePublicWindow 计算平均用量，并依各账号重置时间推算平均可用量的
// 回升进程：某账号重置时，其用量归零，号池平均可用量增加 used/N。同一分钟内的
// 重置合并为一步；所有尚未恢复且有重置时间的账号都会列出。
func dynamic5hSummarizePublicWindow(samples []dynamic5hPublicWindowSample) dynamic5hPublicWindowSummary {
	out := dynamic5hPublicWindowSummary{count: len(samples)}
	if len(samples) == 0 {
		return out
	}
	n := float64(len(samples))
	var total float64
	type event struct {
		at    time.Time
		delta float64
	}
	events := make([]event, 0, len(samples))
	for _, sample := range samples {
		total += sample.used
		if sample.resetAt != nil && sample.used > 0 {
			events = append(events, event{at: sample.resetAt.Truncate(time.Minute), delta: sample.used / n})
		}
	}
	avg := total / n
	out.used = &avg
	sort.Slice(events, func(i, j int) bool { return events[i].at.Before(events[j].at) })
	available := 100 - avg
	for _, e := range events {
		if last := len(out.recovery) - 1; last >= 0 && out.recovery[last].At.Equal(e.at) {
			out.recovery[last].GainedPercent += e.delta
			available += e.delta
			out.recovery[last].AvailablePercent = clampPercent(available)
			out.recovery[last].Accounts++
			continue
		}
		available += e.delta
		out.recovery = append(out.recovery, Dynamic5hRecoveryStep{At: e.at, AvailablePercent: clampPercent(available), GainedPercent: e.delta, Accounts: 1})
	}
	return out
}

func finitePercent(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func clampPercent(value float64) float64 {
	return math.Max(0, math.Min(100, value))
}

func (s *Dynamic5hPressureService) AdminOverview(ctx context.Context) Dynamic5hAdminOverview {
	return s.subscriptionQuotaAdminOverview(ctx)
}

func dynamic5hAccountDiagnostic(a *Account, now time.Time) Dynamic5hAccountDiagnostic {
	d := Dynamic5hAccountDiagnostic{AccountID: a.ID, Name: a.Name, Platform: a.Platform}
	platform := strings.ToLower(strings.TrimSpace(a.Platform))
	if platform != PlatformOpenAI {
		d.Reason = "unsupported_platform"
		return d
	}
	var fiveUsedKey, fiveResetKey, sevenUsedKey, sevenResetKey string
	openAIFiveHourReset := false
	switch platform {
	case PlatformOpenAI:
		fiveUsedKey, fiveResetKey, sevenUsedKey, sevenResetKey = "codex_5h_used_percent", "codex_5h_reset_at", "codex_7d_used_percent", "codex_7d_reset_at"
	default:
		d.Reason = "unsupported_platform"
		return d
	}
	if value, ok := resolveAccountExtraNumber(a.Extra, fiveUsedKey); ok {
		d.FiveHourUsed = &value
	}
	switch platform {
	case PlatformOpenAI:
		if resetAt, ok := openAICodexWindowResetAt(a.Extra, "5h"); ok {
			d.FiveHourReset = &resetAt
			openAIFiveHourReset = !resetAt.After(now)
		}
	default:
		d.FiveHourReset = parseSchedulingResetAt(a.Extra[fiveResetKey])
	}
	if openAIFiveHourReset && d.FiveHourUsed != nil {
		zero := 0.0
		d.FiveHourUsed = &zero
		// Until the account is used again there is no real rolling-window
		// deadline to present to an administrator.
		d.FiveHourReset = nil
	}
	if value, ok := resolveAccountExtraNumber(a.Extra, sevenUsedKey); ok {
		d.SevenDayUsed = &value
	}
	d.SevenDayReset = parseSchedulingResetAt(a.Extra[sevenResetKey])
	switch {
	case !a.IsActive():
		d.Reason = "disabled"
	case !a.Schedulable:
		d.Reason = "unschedulable"
	case a.AutoPauseOnExpired && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt):
		d.Reason = "credential_expired"
	case a.RateLimitResetAt != nil && now.Before(*a.RateLimitResetAt):
		d.Reason = "rate_limited"
		d.RejoinAt = a.RateLimitResetAt
	case a.OverloadUntil != nil && now.Before(*a.OverloadUntil):
		d.Reason = "overloaded"
		d.RejoinAt = a.OverloadUntil
	case a.TempUnschedulableUntil != nil && now.Before(*a.TempUnschedulableUntil):
		d.Reason = "temporarily_unavailable"
		d.RejoinAt = a.TempUnschedulableUntil
	case d.SevenDayUsed != nil && *d.SevenDayUsed >= 100 && (d.SevenDayReset == nil || d.SevenDayReset.After(now)):
		d.Reason = "seven_day_exhausted"
		d.RejoinAt = d.SevenDayReset
	case platform == PlatformOpenAI && !openAICodexSnapshotIdentityTrusted(a):
		d.Reason = "identity_mismatch"
	case openAIFiveHourReset && d.FiveHourUsed != nil:
		d.Included = true
		d.Reason = "included"
	case d.FiveHourUsed == nil || d.FiveHourReset == nil:
		d.Reason = "snapshot_missing"
	case !d.FiveHourReset.After(now):
		d.Reason = "snapshot_expired"
		d.RejoinAt = d.FiveHourReset
	default:
		d.Included = true
		d.Reason = "included"
	}
	return d
}

func (s *Dynamic5hPressureService) CheckUser(ctx context.Context, userID int64, _ ...string) error {
	if s == nil || s.quotaRepo == nil {
		return nil
	}
	return s.checkSubscriptionQuota(ctx, userID)
}

func (s *Dynamic5hPressureService) SetUserPolicy(ctx context.Context, userID int64, policy Dynamic5hUserPolicy, actorIDs ...int64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if s.policyRepo == nil {
		return fmt.Errorf("five-hour policy repository unavailable")
	}
	var actorID int64
	if len(actorIDs) > 0 {
		actorID = actorIDs[0]
	}
	if err := s.policyRepo.UpsertUserPolicy(ctx, userID, policy, actorID); err != nil {
		return err
	}
	s.policyMu.Lock()
	s.policyLoadedAt, s.policyAttemptAt, s.policies = time.Time{}, time.Time{}, nil
	s.policyMu.Unlock()
	return nil
}

func (s *Dynamic5hPressureService) ResetUserUsage(ctx context.Context, userID int64, actorIDs ...int64) error {
	var actorID int64
	if len(actorIDs) > 0 {
		actorID = actorIDs[0]
	}
	return s.resetSubscriptionQuota(ctx, userID, actorID)
}

func (s *Dynamic5hPressureService) cachedStatus() Dynamic5hPressureStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

func (s *Dynamic5hPressureService) loadStatus(ctx context.Context) Dynamic5hPressureStatus {
	if s.cache != nil {
		status, found, err := s.cache.LoadStatus(ctx)
		if err != nil {
			s.metrics.statusReadFailures.Add(1)
		}
		if err == nil && found {
			s.mu.Lock()
			s.status = status
			s.mu.Unlock()
			return s.usableStatus(status)
		}
	}
	return s.usableStatus(s.cachedStatus())
}

func (s *Dynamic5hPressureService) storeStatus(ctx context.Context, status Dynamic5hPressureStatus) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
	if s.cache != nil {
		// 计算可能已用掉调用方的时限；发布状态使用独立的短时限。
		storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := s.cache.StoreStatus(storeCtx, status); err != nil {
			s.metrics.statusWriteFailures.Add(1)
			slog.Warn("dynamic 5h pressure status persistence failed", "error", err)
		}
	}
}

func (s *Dynamic5hPressureService) acquireRefreshLock(ctx context.Context) (string, bool) {
	if s.cache == nil {
		return "", true
	}
	token := fmt.Sprintf("%d", s.now().UnixNano())
	ok, err := s.cache.AcquireRefreshLock(ctx, token, 15*time.Second)
	return token, err == nil && ok
}

func (s *Dynamic5hPressureService) releaseRefreshLock(ctx context.Context, token string) {
	if s.cache == nil || token == "" {
		return
	}
	_ = s.cache.ReleaseRefreshLock(ctx, token)
}
