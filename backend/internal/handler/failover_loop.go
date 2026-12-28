package handler

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"go.uber.org/zap"
)

// TempUnscheduler 用于 HandleFailoverError 中同账号重试耗尽后的临时封禁。
// GatewayService 隐式实现此接口。
type TempUnscheduler interface {
	TempUnscheduleRetryableError(ctx context.Context, accountID int64, failoverErr *service.UpstreamFailoverError)
}

// selectionPoolHasUntriedAccount reports whether a failed selection still has
// an account outside the current exclusion set. Pool recovery may reopen
// transiently failed accounts only after every account in a multi-account pool
// has been tried. Reopening the sole account would replay the same upstream
// request and append a second response to a stream that should terminate with
// an SSE error.
func selectionPoolHasUntriedAccount(err error, failedAccountIDs map[int64]struct{}) bool {
	if err == nil {
		return false
	}
	details := err.Error()
	const marker = "pool="
	start := strings.Index(details, marker)
	if start < 0 {
		// Preserve recovery for legacy errors without diagnostics.
		return true
	}
	start += len(marker)
	end := start
	for end < len(details) && details[end] >= '0' && details[end] <= '9' {
		end++
	}
	poolSize, parseErr := strconv.Atoi(details[start:end])
	if parseErr != nil {
		return true
	}
	return poolSize > len(failedAccountIDs)
}

// FailoverAction 表示 failover 错误处理后的下一步动作
type FailoverAction int

const (
	// FailoverContinue 继续循环（同账号重试或切换账号，调用方统一 continue）
	FailoverContinue FailoverAction = iota
	// FailoverExhausted 切换次数耗尽（调用方应返回错误响应）
	FailoverExhausted
	// FailoverCanceled context 已取消（调用方应直接 return）
	FailoverCanceled
)

const (
	// maxSameAccountRetries 同账号重试次数默认上限（针对 RetryableOnSameAccount 错误）。
	// 生产调用方通常传入账号级配置 account.GetPoolModeRetryCount()，该常量仅作兜底/测试默认值。
	maxSameAccountRetries = 3
	// sameAccountRetryDelay 同账号重试间隔
	sameAccountRetryDelay = 500 * time.Millisecond
	// maxRequestScopedRetryDelay 限制请求级瞬时错误的指数退避上限，避免高重试配置
	// 将单次请求拖入分钟级等待。
	maxRequestScopedRetryDelay = 8 * time.Second
	// singleAccountBackoffDelay 单账号分组 503 退避重试固定延时。
	// Service 层在 SingleAccountRetry 模式下已做充分原地重试（最多 3 次、总等待 30s），
	// Handler 层只需短暂间隔后重新进入 Service 层即可。
	singleAccountBackoffDelay = 2 * time.Second
	// maxProfitVetoAttempts 单次请求内允许的分组利润门终检否决次数上限。
	// 利润否决不产生上游请求，因此不会推进 SwitchCount；没有独立上限的话，
	// 「选号 → 终检否决 → 重选」在候选池与账号快照短暂不一致时可以空转很久。
	// 取值与 maxAccountSwitches 默认值一致：混合定价的大分组仍有充分重选机会，
	// 同时把整池越线时的无谓选号开销限制在常数级。
	maxProfitVetoAttempts = 10
)

const (
	// maxOpenAIPoolRecoveryRounds 换号把可选账号耗尽后，针对请求级瞬时故障（上游过载、
	// 输出前的 5xx / server_error）回到已失败账号再试的最大轮数。上游过载按波次出现，
	// 单账号或小池在一个波次内连续失败，此时换号无号可换，直接返回错误会让客户端
	// 中断；短暂等待后重试通常即可成功。
	maxOpenAIPoolRecoveryRounds = 3
	// openAIPoolRecoveryBaseDelay 恢复轮的基础等待，按轮次线性递增；上游给出
	// retry-after 时优先使用，两者都受 maxRequestScopedRetryDelay 封顶。
	openAIPoolRecoveryBaseDelay = 2 * time.Second
	// maxOpenAIPoolRecoveryDelay 啟用總等待預算時單輪最長等待；上游 Retry-After
	// 更長時也只等到此值即換回帳號池重試，並受剩餘預算限制。
	maxOpenAIPoolRecoveryDelay = 15 * time.Second
)

// openAISelectionRecovery 是 OpenAI 选号失败时的请求级有界恢复状态。
//
// 两步恢复，均只在选号失败时触发，不影响正常路径：
//  1. 首次失败时以 WithOpenAIModelTransientBlockBypass 重新选号一次：「账号+模型」
//     瞬时冷却只是调度偏好，不能把整池候选全部挡掉而返回「无可用账号」；
//  2. 已换号且最后一次失败属于瞬时故障时，等待后清空本请求的排除集合重试，
//     使用同一请求期限。旧模式最多 maxOpenAIPoolRecoveryRounds 轮。
//
// 能走到这里说明此前的失败都已被确认可以 failover（未写出语义输出），
// 因此重新尝试与普通换号同样安全。
type openAISelectionRecovery struct {
	modelCooldownBypassed bool
	poolRounds            int

	budget              time.Duration
	deadline            time.Time
	retryableAccountIDs map[int64]struct{}
	now                 func() time.Time
}

// Cloudflare's default Proxy Read Timeout is 125s. Reserve five seconds
// for proxy transit and writing the final response.
const maxOpenAIOverloadRecoveryBudget = 120 * time.Second

func openAIOverloadRecoveryBudget(cfg *config.Config) time.Duration {
	if cfg == nil || cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds <= 0 {
		return 0
	}
	return min(time.Duration(cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds)*time.Second, maxOpenAIOverloadRecoveryBudget)
}

func newOpenAISelectionRecovery(cfg *config.Config, requestStart time.Time) openAISelectionRecovery {
	budget := openAIOverloadRecoveryBudget(cfg)
	return openAISelectionRecovery{budget: budget, deadline: requestStart.Add(budget)}
}

func (r *openAISelectionRecovery) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// eligible 依是否啟用預算選擇判斷規則。
func (r *openAISelectionRecovery) eligible(failoverErr *service.UpstreamFailoverError) bool {
	if r != nil && r.budget > 0 {
		return openAIOverloadRecoveryEligible(failoverErr)
	}
	return openAIPoolRecoveryEligible(failoverErr)
}

func (r *openAISelectionRecovery) remaining() time.Duration {
	return r.deadline.Sub(r.clock())
}

func (r *openAISelectionRecovery) usesDeadline(failoverErr *service.UpstreamFailoverError) bool {
	return r.budget > 0 && r.eligible(failoverErr)
}

func (r *openAISelectionRecovery) retryFits(failoverErr *service.UpstreamFailoverError, delay time.Duration) bool {
	return !r.usesDeadline(failoverErr) || delay < r.remaining()
}

func (r *openAISelectionRecovery) excludeAccount(failedAccountIDs map[int64]struct{}, id int64, failoverErr *service.UpstreamFailoverError) {
	failedAccountIDs[id] = struct{}{}
	if !r.usesDeadline(failoverErr) {
		return
	}
	if r.retryableAccountIDs == nil {
		r.retryableAccountIDs = make(map[int64]struct{})
	}
	r.retryableAccountIDs[id] = struct{}{}
}

func (r *openAISelectionRecovery) selectionContext(ctx context.Context, lastFailoverErr *service.UpstreamFailoverError) (context.Context, context.CancelFunc) {
	if r.modelCooldownBypassed {
		ctx = service.WithOpenAIModelTransientBlockBypass(ctx)
	}
	if r.usesDeadline(lastFailoverErr) {
		return context.WithDeadline(ctx, r.deadline)
	}
	return ctx, func() {}
}

func (r *openAISelectionRecovery) limitAccountWait(selection *service.AccountSelectionResult, lastFailoverErr *service.UpstreamFailoverError) {
	if selection.WaitPlan != nil && r.usesDeadline(lastFailoverErr) {
		waitPlan := *selection.WaitPlan
		waitPlan.Timeout = min(waitPlan.Timeout, r.remaining())
		selection.WaitPlan = &waitPlan
	}
}

func (r *openAISelectionRecovery) forward(
	c *gin.Context,
	ctx context.Context,
	lastFailoverErr *service.UpstreamFailoverError,
	attempt func(context.Context) (*service.OpenAIForwardResult, error),
) (*service.OpenAIForwardResult, error) {
	if !r.usesDeadline(lastFailoverErr) {
		return attempt(ctx)
	}
	if !r.retryFits(lastFailoverErr, 0) {
		return nil, lastFailoverErr
	}
	ctx, disarm, release := service.WithOpenAIOverloadReplayDeadline(ctx, r.deadline)
	defer release()
	writer := &openAIOverloadReplayWriter{ResponseWriter: c.Writer, disarm: disarm}
	c.Writer = writer
	defer func() {
		if c.Writer == writer {
			c.Writer = writer.ResponseWriter
		}
	}()

	result, err := attempt(ctx)
	if err != nil && service.OpenAIOverloadReplayExpired(ctx) {
		return result, lastFailoverErr
	}
	return result, err
}

// A streaming response can run beyond the retry deadline once it starts
// delivering content. Keep SSE comments from disarming the deadline.
type openAIOverloadReplayWriter struct {
	gin.ResponseWriter
	disarm func()
}

func (w *openAIOverloadReplayWriter) Write(data []byte) (int, error) {
	content := bytes.TrimSpace(data)
	if len(content) > 0 && content[0] != ':' {
		w.disarm()
	}
	return w.ResponseWriter.Write(data)
}

func (w *openAIOverloadReplayWriter) WriteString(data string) (int, error) {
	content := strings.TrimSpace(data)
	if len(content) > 0 && content[0] != ':' {
		w.disarm()
	}
	return w.ResponseWriter.WriteString(data)
}

func (w *openAIOverloadReplayWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// extendSwitches 在換號次數用完、但最後一次失敗屬於可恢復的上游過載或瞬時 5xx 時，
// 只要仍在總等待預算內就允許繼續換到尚未嘗試的帳號，避免帳號池較大時
// 連續幾個帳號過載就把錯誤回給使用者。已失敗帳號仍留在排除集合，
// 帳號池用完後由 next 依預算等待並整池重試。
func (r *openAISelectionRecovery) extendSwitches(c *gin.Context, lastFailoverErr *service.UpstreamFailoverError, reqLog *zap.Logger) bool {
	if r == nil || !r.usesDeadline(lastFailoverErr) || c == nil || c.Request == nil || c.Request.Context().Err() != nil {
		return false
	}
	remaining := r.remaining()
	if remaining <= 0 {
		return false
	}
	if reqLog != nil {
		reqLog.Warn("openai.overload_recovery_extend_switches",
			zap.Int("upstream_status", lastFailoverErr.StatusCode),
			zap.Duration("budget_remaining", remaining),
		)
	}
	return true
}

// next 返回 true 表示调用方应 continue 重新选号；false 表示按原有逻辑返回错误。
func (r *openAISelectionRecovery) next(c *gin.Context, failedAccountIDs map[int64]struct{}, lastFailoverErr *service.UpstreamFailoverError, reqLog *zap.Logger) bool {
	if r == nil || c == nil || c.Request == nil || c.Request.Context().Err() != nil || !r.retryFits(lastFailoverErr, 0) {
		return false
	}
	if !r.modelCooldownBypassed {
		r.modelCooldownBypassed = true
		c.Request = c.Request.WithContext(service.WithOpenAIModelTransientBlockBypass(c.Request.Context()))
		if reqLog != nil {
			reqLog.Info("openai.account_select_retry_ignoring_model_cooldown",
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
		}
		return true
	}
	if len(failedAccountIDs) == 0 || !r.eligible(lastFailoverErr) {
		return false
	}
	retryAccountIDs := failedAccountIDs
	if r.budget > 0 {
		retryAccountIDs = r.retryableAccountIDs
	}
	if len(retryAccountIDs) == 0 || (r.budget == 0 && r.poolRounds >= maxOpenAIPoolRecoveryRounds) {
		return false
	}
	r.poolRounds++
	var delay time.Duration
	if r.budget > 0 {
		delay = openAIPoolRecoveryBudgetDelay(lastFailoverErr, r.poolRounds)
	} else {
		delay = openAIPoolRecoveryDelay(lastFailoverErr, r.poolRounds)
	}
	if !r.retryFits(lastFailoverErr, delay) {
		return false
	}
	if reqLog != nil {
		reqLog.Warn("openai.pool_recovery_retry",
			zap.Int("round", r.poolRounds),
			zap.Int("retryable_account_count", len(retryAccountIDs)),
			zap.Int("upstream_status", lastFailoverErr.StatusCode),
			zap.Duration("retry_delay", delay),
		)
	}
	ctx := c.Request.Context()
	if !sleepWithContext(ctx, delay) || ctx.Err() != nil || !r.retryFits(lastFailoverErr, 0) {
		return false
	}
	for id := range retryAccountIDs {
		delete(failedAccountIDs, id)
	}
	clear(r.retryableAccountIDs)
	return true
}

// openAIPoolRecoveryEligible 判断最后一次 failover 错误是否值得在耗尽可选账号后回到
// 已失败账号重试：仅限 Retry-After 未超出等待上限的请求级降载，或上游 5xx 类瞬时故障。
// 這是未啟用過載恢復預算（預算 0）時的舊判斷。
func openAIPoolRecoveryEligible(failoverErr *service.UpstreamFailoverError) bool {
	if failoverErr == nil || failoverErr.IsCredentialFailure() || !failoverErr.ShouldRetryNextAccount() {
		return false
	}
	if failoverErr.RequestScopedTransient {
		return failoverErr.UpstreamRetryAfter <= maxRequestScopedRetryDelay
	}
	return openAITransientUpstreamStatus(failoverErr.StatusCode)
}

// openAIOverloadRecoveryEligible 是啟用過載恢復預算時的判斷：上游 Retry-After 較長
// 的請求級降載同樣恢復（等待受單輪上限與剩餘預算約束），不因 Retry-After 長就
// 直接把 503 回給使用者。憑證失效、429 限額與 4xx 仍不恢復。
func openAIOverloadRecoveryEligible(failoverErr *service.UpstreamFailoverError) bool {
	if failoverErr == nil || failoverErr.IsCredentialFailure() || !failoverErr.ShouldRetryNextAccount() {
		return false
	}
	if failoverErr.RequestScopedTransient {
		return true
	}
	return openAITransientUpstreamStatus(failoverErr.StatusCode)
}

func openAITransientUpstreamStatus(status int) bool {
	switch status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	}
	return false
}

func openAIPoolRecoveryDelay(failoverErr *service.UpstreamFailoverError, round int) time.Duration {
	delay := time.Duration(0)
	if failoverErr != nil {
		delay = failoverErr.SameAccountRetryDelay
	}
	if delay <= 0 {
		if round < 1 {
			round = 1
		}
		delay = openAIPoolRecoveryBaseDelay * time.Duration(round)
	}
	if delay > maxRequestScopedRetryDelay {
		delay = maxRequestScopedRetryDelay
	}
	return delay
}

// openAIPoolRecoveryBudgetDelay paces pool retries even with a tiny retry hint.
// Use the server's overload hint up to the existing per-round wait limit.
func openAIPoolRecoveryBudgetDelay(failoverErr *service.UpstreamFailoverError, round int) time.Duration {
	delay := time.Duration(0)
	if failoverErr != nil {
		delay = failoverErr.UpstreamRetryAfter
		if delay <= 0 {
			delay = failoverErr.SameAccountRetryDelay
		}
	}
	if delay <= 0 {
		if round < 1 {
			round = 1
		}
		delay = openAIPoolRecoveryBaseDelay * time.Duration(round)
	}
	return min(max(delay, sameAccountRetryDelay), maxOpenAIPoolRecoveryDelay)
}

// profitVetoExhaustedMessage 是利润否决次数耗尽时返回给客户端的文案。
// 语义上等同于「无可用账号」：候选账号都不满足分组的利润约束。
const profitVetoExhaustedMessage = "No available accounts: all candidates rejected by group profit control"

func appendUpstreamRetryAfterField(fields []zap.Field, failoverErr *service.UpstreamFailoverError) []zap.Field {
	if failoverErr != nil && failoverErr.UpstreamRetryAfter > 0 {
		return append(fields, zap.Duration("upstream_retry_after", failoverErr.UpstreamRetryAfter))
	}
	return fields
}

func sameAccountRetryDelayFor(failoverErr *service.UpstreamFailoverError, retryCount int) time.Duration {
	if failoverErr == nil {
		return sameAccountRetryDelay
	}
	if failoverErr.SameAccountRetryDelay > 0 {
		return failoverErr.SameAccountRetryDelay
	}
	if !failoverErr.RequestScopedTransient || retryCount <= 1 {
		return sameAccountRetryDelay
	}

	delay := sameAccountRetryDelay
	for i := 1; i < retryCount; i++ {
		if delay >= maxRequestScopedRetryDelay/2 {
			return maxRequestScopedRetryDelay
		}
		delay *= 2
	}
	return delay
}

// wsSameAccountRetryAllowed preserves the WebSocket retry contract: an OAuth
// 429 deadline or a request-scoped transient failure may use the existing
// retry budget. The caller checks that the current turn can be replayed.
func wsSameAccountRetryAllowed(account *service.Account, failoverErr *service.UpstreamFailoverError, retryCount int) bool {
	if account == nil || failoverErr == nil {
		return false
	}
	if (failoverErr.StatusCode != http.StatusTooManyRequests || failoverErr.SameAccountRetryDeadline.IsZero()) && !failoverErr.RequestScopedTransient {
		return false
	}
	return sameAccountRetryAllowed(failoverErr, retryCount, effectiveSameAccountRetryLimit(failoverErr, account))
}

func sameAccountRetryAllowed(failoverErr *service.UpstreamFailoverError, retryCount, retryLimit int) bool {
	if failoverErr == nil || !failoverErr.RetryableOnSameAccount {
		return false
	}
	if !sameAccountRetryDeadlineAllows(failoverErr) {
		return false
	}
	// Error-specific caps (Grok capacity/stream-idle) remain hard limits even
	// when the error also carries a freshly reconstructed deadline.
	if failoverErr.SameAccountRetryMax > 0 {
		if retryLimit <= 0 {
			return false
		}
		if failoverErr.SameAccountRetryMax < retryLimit {
			retryLimit = failoverErr.SameAccountRetryMax
		}
		return retryCount < retryLimit
	}
	// OAuth 429 explicitly opts into a deadline window. It is intentionally not
	// bounded by the ordinary/default pool retry count.
	if !failoverErr.SameAccountRetryDeadline.IsZero() {
		return true
	}
	return retryLimit > 0 && retryCount < retryLimit
}

// sameAccountRetryDeadlineAllows prevents a retry from starting after the
// service-provided same-account retry window has elapsed.
func sameAccountRetryDeadlineAllows(failoverErr *service.UpstreamFailoverError) bool {
	return failoverErr == nil || failoverErr.SameAccountRetryDeadline.IsZero() || time.Now().Before(failoverErr.SameAccountRetryDeadline)
}

// sameAccountRetryDeadlineBound reports whether the same-account retry budget is
// bounded by the OAuth 429 deadline window rather than the pool-mode retry
// count. sameAccountRetryAllowed ignores the count in that case on purpose: the
// window, not a counter, decides how many attempts fit.
//
// Like sameAccountRetryLogLimit it describes the budget shape only: it is meant
// to be called once sameAccountRetryAllowed has accepted the attempt, so it does
// not re-check RetryableOnSameAccount or an already elapsed deadline.
func sameAccountRetryDeadlineBound(failoverErr *service.UpstreamFailoverError) bool {
	return failoverErr != nil &&
		failoverErr.SameAccountRetryMax <= 0 &&
		!failoverErr.SameAccountRetryDeadline.IsZero()
}

// sameAccountRetryLogLimit reports the retry cap that actually applies, so the
// structured retry logs never print a retry_count above the retry_limit they
// report (see #9245). A deadline-bound budget has no count cap: it is logged as
// -1 (0 already means same-account retries are disabled) and the remaining
// window is carried by sameAccountRetryBudgetRemaining.
func sameAccountRetryLogLimit(failoverErr *service.UpstreamFailoverError, retryLimit int) int {
	if sameAccountRetryDeadlineBound(failoverErr) {
		return -1
	}
	if failoverErr == nil || failoverErr.SameAccountRetryMax <= 0 {
		return retryLimit
	}
	if retryLimit <= 0 {
		return retryLimit
	}
	if failoverErr.SameAccountRetryMax < retryLimit {
		return failoverErr.SameAccountRetryMax
	}
	return retryLimit
}

// sameAccountRetryBudgetRemaining reports how much of the deadline-bound
// same-account retry budget is left. It is zero for count-bound budgets and for
// windows that already elapsed, matching sameAccountRetryDeadlineAllows.
//
// The log field is emitted unconditionally so the event schema stays fixed for
// log pipelines; read 0 together with retry_limit=-1 as "window already spent"
// and with a positive retry_limit as "count-bound budget".
func sameAccountRetryBudgetRemaining(failoverErr *service.UpstreamFailoverError) time.Duration {
	if !sameAccountRetryDeadlineBound(failoverErr) {
		return 0
	}
	remaining := time.Until(failoverErr.SameAccountRetryDeadline)
	if remaining <= 0 {
		return 0
	}
	return remaining
}

// effectiveSameAccountRetryLimit applies an error-specific cap without
// overriding an explicit account setting of zero (which disables retries).
func effectiveSameAccountRetryLimit(failoverErr *service.UpstreamFailoverError, account *service.Account) int {
	if account == nil {
		return 0
	}
	limit := account.GetPoolModeRetryCount()
	if limit > 0 && failoverErr != nil && failoverErr.SameAccountRetryMax > 0 && failoverErr.SameAccountRetryMax < limit {
		return failoverErr.SameAccountRetryMax
	}
	return limit
}

// FailoverState 跨循环迭代共享的 failover 状态
type FailoverState struct {
	SwitchCount           int
	MaxSwitches           int
	FailedAccountIDs      map[int64]struct{}
	SameAccountRetryCount map[int64]int
	LastFailoverErr       *service.UpstreamFailoverError
	ForceCacheBilling     bool
	hasBoundSession       bool
	// boundAccountID 是请求开始时粘性会话绑定的账号（无绑定为 0），
	// 供 ForceCacheBillingFor 判断最终服务账号是否就是原绑定账号。
	boundAccountID int64

	// profitVetoedAccountIDs 记录被分组利润门终检否决的账号，是 FailedAccountIDs
	// 的子集。之所以单独维护：HandleSelectionExhausted 的 503 退避分支会清空
	// FailedAccountIDs，而利润否决在同一请求内的判定不会改变（下游倍率 D 已在
	// 请求开始冻结），被清空的账号会被立即重选并再次否决，形成没有任何上游请求、
	// SwitchCount 也不前进的活锁。清空后必须把它们放回排除集。
	profitVetoedAccountIDs map[int64]struct{}
	// profitVetoCount 本次请求累计的利润否决次数，用于 maxProfitVetoAttempts 上限。
	profitVetoCount int
}

// NewFailoverState 创建 failover 状态
func NewFailoverState(maxSwitches int, hasBoundSession bool) *FailoverState {
	return &FailoverState{
		MaxSwitches:            maxSwitches,
		FailedAccountIDs:       make(map[int64]struct{}),
		SameAccountRetryCount:  make(map[int64]int),
		hasBoundSession:        hasBoundSession,
		profitVetoedAccountIDs: make(map[int64]struct{}),
	}
}

// SetBoundAccountID 记录请求开始时粘性会话绑定的账号 ID。
// 仅在 hasBoundSession 为 true 时生效；调用方传入的 ID 必须在 failover
// 循环改写本地绑定变量之前取得。
func (s *FailoverState) SetBoundAccountID(accountID int64) {
	if s.hasBoundSession && accountID > 0 {
		s.boundAccountID = accountID
	}
}

// ForceCacheBillingFor 返回由 accountID 完成本次请求时是否强制缓存计费。
// failover 后最终回到粘性会话原绑定账号时，该账号的上游 usage 已如实反映
// 缓存命中，不再把 input_tokens 转为 cache_read 计费；其余情况沿用
// ForceCacheBilling。
func (s *FailoverState) ForceCacheBillingFor(accountID int64) bool {
	if !s.ForceCacheBilling {
		return false
	}
	return s.boundAccountID == 0 || accountID != s.boundAccountID
}

// RecordProfitVeto 记录一次分组利润门终检否决：把账号加入排除列表（同时登记到
// 利润否决集，使其不被 503 退避分支清掉）并递增否决计数。
//
// 返回 FailoverContinue 表示调用方可以继续重选下一个账号；返回 FailoverExhausted
// 表示本次请求的利润否决次数已达上限，调用方应按「无可用账号」终止，
// 不得继续 continue。
func (s *FailoverState) RecordProfitVeto(accountID int64) FailoverAction {
	s.FailedAccountIDs[accountID] = struct{}{}
	if s.profitVetoedAccountIDs == nil {
		s.profitVetoedAccountIDs = make(map[int64]struct{})
	}
	s.profitVetoedAccountIDs[accountID] = struct{}{}
	s.profitVetoCount++
	if s.profitVetoCount >= maxProfitVetoAttempts {
		return FailoverExhausted
	}
	return FailoverContinue
}

// ProfitVetoCount 返回本次请求累计的利润否决次数（供日志使用）。
func (s *FailoverState) ProfitVetoCount() int { return s.profitVetoCount }

// allExclusionsAreProfitVetoed 判断排除列表是否已全部由利润门否决贡献。
// 此时清空 FailedAccountIDs 会被原样恢复，退避重试不会带来任何新候选。
func (s *FailoverState) allExclusionsAreProfitVetoed() bool {
	if len(s.profitVetoedAccountIDs) == 0 || len(s.FailedAccountIDs) == 0 {
		return false
	}
	for id := range s.FailedAccountIDs {
		if _, ok := s.profitVetoedAccountIDs[id]; !ok {
			return false
		}
	}
	return true
}

// HandleFailoverError 处理 UpstreamFailoverError，返回下一步动作。
// 包含：缓存计费判断、同账号重试、临时封禁、切换计数、Antigravity 延时。
func (s *FailoverState) HandleFailoverError(
	ctx context.Context,
	gatewayService TempUnscheduler,
	accountID int64,
	platform string,
	retryLimit int,
	failoverErr *service.UpstreamFailoverError,
) FailoverAction {
	// 客户端已断开：failover 只会用已取消的 context 重新选号并必然失败，
	// 不应再被当成账号耗尽处理（误报 502）。
	if ctx != nil && ctx.Err() != nil {
		return FailoverCanceled
	}
	s.LastFailoverErr = failoverErr
	if failoverErr == nil || !failoverErr.ShouldRetryNextAccount() {
		return FailoverExhausted
	}

	// 同账号重试不算切换账号，粘性会话仅在实际切换时强制缓存计费。
	retryCount := s.SameAccountRetryCount[accountID]
	sameAccountRetry := sameAccountRetryAllowed(failoverErr, retryCount, retryLimit)
	if needForceCacheBilling(s.hasBoundSession, failoverErr, sameAccountRetry) {
		s.ForceCacheBilling = true
	}

	// 同账号重试：对 RetryableOnSameAccount 的临时性错误，先在同一账号上重试。
	// 重试次数上限 retryLimit 由调用方传入（账号级 pool_mode_retry_count 配置）。
	if sameAccountRetry {
		s.SameAccountRetryCount[accountID]++
		retryDelay := sameAccountRetryDelayFor(failoverErr, s.SameAccountRetryCount[accountID])
		retryFields := appendUpstreamRetryAfterField([]zap.Field{
			zap.Int64("account_id", accountID),
			zap.Int("upstream_status", failoverErr.StatusCode),
			zap.Int("same_account_retry_count", s.SameAccountRetryCount[accountID]),
			zap.Int("same_account_retry_max", sameAccountRetryLogLimit(failoverErr, retryLimit)),
			zap.Duration("retry_delay", retryDelay),
			zap.Duration("retry_budget_remaining", sameAccountRetryBudgetRemaining(failoverErr)),
		}, failoverErr)
		logger.FromContext(ctx).Warn("gateway.failover_same_account_retry", retryFields...)
		if !sleepWithContext(ctx, retryDelay) {
			return FailoverCanceled
		}
		return FailoverContinue
	}

	// 同账号重试用尽，执行临时封禁
	if failoverErr.RetryableOnSameAccount {
		gatewayService.TempUnscheduleRetryableError(ctx, accountID, failoverErr)
	}

	// 加入失败列表
	s.FailedAccountIDs[accountID] = struct{}{}

	// 检查是否耗尽
	if s.SwitchCount >= s.MaxSwitches {
		return FailoverExhausted
	}

	// 递增切换计数
	s.SwitchCount++
	switchFields := appendUpstreamRetryAfterField([]zap.Field{
		zap.Int64("account_id", accountID),
		zap.Int("upstream_status", failoverErr.StatusCode),
		zap.Int("switch_count", s.SwitchCount),
		zap.Int("max_switches", s.MaxSwitches),
	}, failoverErr)
	logger.FromContext(ctx).Warn("gateway.failover_switch_account", switchFields...)

	// Antigravity 平台换号线性递增延时
	if platform == service.PlatformAntigravity {
		delay := time.Duration(s.SwitchCount-1) * time.Second
		if !sleepWithContext(ctx, delay) {
			return FailoverCanceled
		}
	}

	return FailoverContinue
}

// HandleSelectionExhausted 处理选号失败（所有候选账号都在排除列表中）时的退避重试决策。
// 针对 Antigravity 单账号分组的 503 (MODEL_CAPACITY_EXHAUSTED) 场景：
// 清除排除列表、等待退避后重新选号。
//
// 返回 FailoverContinue 时，调用方应设置 SingleAccountRetry context 并 continue。
// 返回 FailoverExhausted 时，调用方应返回错误响应。
// 返回 FailoverCanceled 时，调用方应直接 return。
func (s *FailoverState) HandleSelectionExhausted(ctx context.Context) FailoverAction {
	// 客户端已断开时选号失败是 context canceled 的必然结果，
	// 不代表账号耗尽，直接按取消终止。
	if ctx.Err() != nil {
		return FailoverCanceled
	}

	if s.LastFailoverErr != nil &&
		s.LastFailoverErr.StatusCode == http.StatusServiceUnavailable &&
		s.SwitchCount <= s.MaxSwitches {

		// 排除列表全由利润门否决贡献时，清空后会被原样恢复：退避重试拿不到
		// 任何新候选，而利润否决不推进 SwitchCount，退避条件将永远成立。
		// 这里直接判定耗尽，避免每 2s 空转一轮的活锁。
		if s.allExclusionsAreProfitVetoed() {
			logger.FromContext(ctx).Warn("gateway.failover_selection_exhausted_by_profit_veto",
				zap.Int("profit_veto_count", s.profitVetoCount),
				zap.Int("excluded_accounts", len(s.FailedAccountIDs)),
			)
			return FailoverExhausted
		}

		logger.FromContext(ctx).Warn("gateway.failover_single_account_backoff",
			zap.Duration("backoff_delay", singleAccountBackoffDelay),
			zap.Int("switch_count", s.SwitchCount),
			zap.Int("max_switches", s.MaxSwitches),
		)
		if !sleepWithContext(ctx, singleAccountBackoffDelay) {
			return FailoverCanceled
		}
		logger.FromContext(ctx).Warn("gateway.failover_single_account_retry",
			zap.Int("switch_count", s.SwitchCount),
			zap.Int("max_switches", s.MaxSwitches),
		)
		s.FailedAccountIDs = make(map[int64]struct{})
		// 利润门否决的账号不参与退避重试的解除：判定依据（冻结的下游倍率）在
		// 同一请求内不变，放它们回池只会被再次否决。
		for id := range s.profitVetoedAccountIDs {
			s.FailedAccountIDs[id] = struct{}{}
		}
		return FailoverContinue
	}
	return FailoverExhausted
}

// needForceCacheBilling 判断 failover 时是否需要强制缓存计费。
// 粘性会话实际切换账号、或上游明确标记时，将 input_tokens 转为 cache_read 计费。
func needForceCacheBilling(hasBoundSession bool, failoverErr *service.UpstreamFailoverError, sameAccountRetry bool) bool {
	return (hasBoundSession && !sameAccountRetry) || (failoverErr != nil && failoverErr.ForceCacheBilling)
}

// failoverClientGone 判断下游客户端是否已断开（请求 context 已取消）。
// 客户端断开后 failover 必须静默终止：用已取消的 context 重新选号只会得到
// context.Canceled，并被误报成账号耗尽（通用 502）；上游 detach 的在途请求
// 照常完成计费，但不再为无人接收的响应启动新的上游尝试。
// 响应尚未提交时把状态码标记为 499（client closed request），供访问日志归类。
func failoverClientGone(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.Context().Err() == nil {
		return false
	}
	// 先停 compact 心跳（接管 ResponseWriter，建立 happens-before），与
	// handleStreamingAwareError/errorResponse 等终结路径对齐，避免心跳
	// goroutine 与下面的状态标记并发触碰同一 writer。心跳已提交 200 时
	// 状态码已固化，不再标 499。
	if service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		return true
	}
	if !c.Writer.Written() {
		c.Status(statusClientClosedRequest)
	}
	return true
}

// sleepWithContext 等待指定时长，返回 false 表示 context 已取消。
func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
