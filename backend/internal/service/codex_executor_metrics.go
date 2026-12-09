package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/cliproxyexec"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// Codex Executor 指標。
//
// 定義：
//   - attempt：一次 Forward 呼叫（單一帳號上的一次上游執行）。
//   - first attempt：同一客戶端請求的第一次 attempt。
//   - final：客戶端最終收到的結果（handler 結束時記錄，含重試與故障轉移之後）。
//
// 只使用固定、低基數的維度（executor、結果類別）；Account ID、Request ID 等
// 高基數資訊只出現在結構化日誌中。

// 結果類別。
const (
	codexOutcomeOK           = "ok"
	codexOutcome401          = "status_401"
	codexOutcome403          = "status_403"
	codexOutcome429          = "status_429"
	codexOutcome503          = "status_503"
	codexOutcome5xx          = "status_5xx_other"
	codexOutcome4xx          = "status_4xx_other"
	codexOutcomeTransport    = "transport_error"
	codexOutcomeCanceled     = "canceled"
	codexOutcomeOtherError   = "error_other"
	codexOutcomeStreamBroken = "stream_failed"
)

var codexOutcomeClasses = []string{
	codexOutcomeOK, codexOutcome401, codexOutcome403, codexOutcome429, codexOutcome503,
	codexOutcome5xx, codexOutcome4xx, codexOutcomeTransport, codexOutcomeCanceled,
	codexOutcomeOtherError, codexOutcomeStreamBroken,
}

// TTFT 直方圖上界（毫秒）。
var codexTTFTBucketsMs = []int64{100, 250, 500, 1000, 2000, 3000, 5000, 8000, 13000, 21000, 34000, 60000, 120000}

type codexOutcomeCounters struct {
	byClass map[string]*atomic.Int64
	total   atomic.Int64
}

func newCodexOutcomeCounters() *codexOutcomeCounters {
	c := &codexOutcomeCounters{byClass: make(map[string]*atomic.Int64, len(codexOutcomeClasses))}
	for _, class := range codexOutcomeClasses {
		c.byClass[class] = &atomic.Int64{}
	}
	return c
}

func (c *codexOutcomeCounters) add(class string) {
	counter, ok := c.byClass[class]
	if !ok {
		counter = c.byClass[codexOutcomeOtherError]
	}
	counter.Add(1)
	c.total.Add(1)
}

func (c *codexOutcomeCounters) snapshot() map[string]int64 {
	out := make(map[string]int64, len(c.byClass)+1)
	for class, counter := range c.byClass {
		out[class] = counter.Load()
	}
	out["total"] = c.total.Load()
	return out
}

type codexExecutorKindMetrics struct {
	attempts      *codexOutcomeCounters
	firstAttempts *codexOutcomeCounters
	final         *codexOutcomeCounters

	failovers        atomic.Int64
	requestsRetried  atomic.Int64
	streamsStarted   atomic.Int64
	streamsCompleted atomic.Int64
	compactAttempts  atomic.Int64
	compactSucceeded atomic.Int64

	ttftMu      sync.Mutex
	ttftCount   int64
	ttftSumMs   int64
	ttftBuckets []int64 // len(codexTTFTBucketsMs)+1（最後一格為溢出）

	durationSumMs atomic.Int64
	durationCount atomic.Int64
}

func newCodexExecutorKindMetrics() *codexExecutorKindMetrics {
	return &codexExecutorKindMetrics{
		attempts:      newCodexOutcomeCounters(),
		firstAttempts: newCodexOutcomeCounters(),
		final:         newCodexOutcomeCounters(),
		ttftBuckets:   make([]int64, len(codexTTFTBucketsMs)+1),
	}
}

func (m *codexExecutorKindMetrics) observeTTFT(ms int64) {
	if ms < 0 {
		return
	}
	idx := sort.Search(len(codexTTFTBucketsMs), func(i int) bool { return ms <= codexTTFTBucketsMs[i] })
	m.ttftMu.Lock()
	m.ttftCount++
	m.ttftSumMs += ms
	m.ttftBuckets[idx]++
	m.ttftMu.Unlock()
}

type codexExecutorMetricsRegistry struct {
	startedAt time.Time
	kinds     map[CodexExecutorKind]*codexExecutorKindMetrics
}

var codexExecutorMetrics = newCodexExecutorMetricsRegistry()

func newCodexExecutorMetricsRegistry() *codexExecutorMetricsRegistry {
	return &codexExecutorMetricsRegistry{
		startedAt: time.Now(),
		kinds: map[CodexExecutorKind]*codexExecutorKindMetrics{
			CodexExecutorKindNative:      newCodexExecutorKindMetrics(),
			CodexExecutorKindCLIProxyAPI: newCodexExecutorKindMetrics(),
		},
	}
}

func (r *codexExecutorMetricsRegistry) forKind(kind CodexExecutorKind) *codexExecutorKindMetrics {
	if m, ok := r.kinds[kind]; ok {
		return m
	}
	return r.kinds[CodexExecutorKindNative]
}

// classifyCodexForwardOutcome 把一次 Forward 結果歸類為低基數類別。
func classifyCodexForwardOutcome(c *gin.Context, result *OpenAIForwardResult, err error) string {
	if err == nil {
		return codexOutcomeOK
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return codexOutcomeCanceled
	}
	var failoverErr *UpstreamFailoverError
	if errors.As(err, &failoverErr) {
		if failoverErr.StatusCode == http.StatusBadGateway && bytes.Equal(failoverErr.ResponseBody, openAITransportFailoverBody) {
			return codexOutcomeTransport
		}
		return codexOutcomeFromStatus(failoverErr.StatusCode)
	}
	if c != nil && c.Writer != nil && c.Writer.Written() {
		status := c.Writer.Status()
		if status >= http.StatusOK && status < http.StatusMultipleChoices {
			// 已提交 200 串流後失敗。
			return codexOutcomeStreamBroken
		}
		return codexOutcomeFromStatus(status)
	}
	return codexOutcomeOtherError
}

func codexOutcomeFromStatus(status int) string {
	switch {
	case status >= 200 && status < 300:
		return codexOutcomeOK
	case status == http.StatusUnauthorized:
		return codexOutcome401
	case status == http.StatusForbidden:
		return codexOutcome403
	case status == http.StatusTooManyRequests:
		return codexOutcome429
	case status == http.StatusServiceUnavailable:
		return codexOutcome503
	case status >= 500:
		return codexOutcome5xx
	case status >= 400:
		return codexOutcome4xx
	default:
		return codexOutcomeOtherError
	}
}

const codexExecutorRequestTrackerKey = "codex_executor_request_tracker"

// codexExecutorRequestTracker 跨同一客戶端請求的多次 attempt 累積狀態。
type codexExecutorRequestTracker struct {
	mu        sync.Mutex
	attempts  int
	firstKind CodexExecutorKind
	lastKind  CodexExecutorKind
	accounts  map[int64]struct{}
	finished  bool
}

type codexExecutorAttempt struct {
	tracker *codexExecutorRequestTracker
	kind    CodexExecutorKind
	account int64
	index   int
	compact bool
	started time.Time
}

func codexRequestTracker(c *gin.Context, create bool) *codexExecutorRequestTracker {
	if c == nil {
		return nil
	}
	if raw, ok := c.Get(codexExecutorRequestTrackerKey); ok {
		if tracker, ok := raw.(*codexExecutorRequestTracker); ok {
			return tracker
		}
	}
	if !create {
		return nil
	}
	tracker := &codexExecutorRequestTracker{accounts: make(map[int64]struct{})}
	c.Set(codexExecutorRequestTrackerKey, tracker)
	return tracker
}

func beginCodexExecutorAttempt(c *gin.Context, account *Account, kind CodexExecutorKind, compact bool) *codexExecutorAttempt {
	tracker := codexRequestTracker(c, true)
	attempt := &codexExecutorAttempt{tracker: tracker, kind: kind, compact: compact, started: time.Now()}
	if account != nil {
		attempt.account = account.ID
	}
	if tracker != nil {
		tracker.mu.Lock()
		tracker.attempts++
		attempt.index = tracker.attempts
		if tracker.attempts == 1 {
			tracker.firstKind = kind
		}
		tracker.lastKind = kind
		tracker.accounts[attempt.account] = struct{}{}
		tracker.mu.Unlock()
	} else {
		attempt.index = 1
	}
	return attempt
}

func (a *codexExecutorAttempt) finish(c *gin.Context, result *OpenAIForwardResult, err error) {
	if a == nil {
		return
	}
	outcome := classifyCodexForwardOutcome(c, result, err)
	m := codexExecutorMetrics.forKind(a.kind)
	m.attempts.add(outcome)
	if a.index == 1 {
		m.firstAttempts.add(outcome)
	}
	if a.compact {
		m.compactAttempts.Add(1)
		if outcome == codexOutcomeOK {
			m.compactSucceeded.Add(1)
		}
	}
	if result != nil {
		if result.Stream {
			m.streamsStarted.Add(1)
			if outcome == codexOutcomeOK {
				m.streamsCompleted.Add(1)
			}
		}
		if result.FirstTokenMs != nil {
			m.observeTTFT(int64(*result.FirstTokenMs))
		}
		m.durationSumMs.Add(result.Duration.Milliseconds())
		m.durationCount.Add(1)
	} else if c != nil && c.Writer != nil && c.Writer.Written() && outcome == codexOutcomeStreamBroken {
		m.streamsStarted.Add(1)
	}
	fields := []zap.Field{
		zap.String("executor", string(a.kind)),
		zap.Int64("account_id", a.account),
		zap.Int("attempt", a.index),
		zap.String("outcome", outcome),
		zap.Bool("compact", a.compact),
		zap.Int64("duration_ms", time.Since(a.started).Milliseconds()),
	}
	var failoverErr *UpstreamFailoverError
	if errors.As(err, &failoverErr) {
		fields = append(fields, zap.Int("upstream_status", failoverErr.StatusCode))
	}
	if result != nil && result.FirstTokenMs != nil {
		fields = append(fields, zap.Int("ttft_ms", *result.FirstTokenMs))
	}
	if c != nil && c.Request != nil {
		logger.FromContext(c.Request.Context()).Info("openai.codex_executor_attempt", fields...)
	}
}

// FinishCodexExecutorRequest 在 handler 結束時記錄最終客戶端結果（含故障轉移後）。
// 未經 Forward 的請求（例如本地拒絕）不計入。
func FinishCodexExecutorRequest(c *gin.Context) {
	tracker := codexRequestTracker(c, false)
	if tracker == nil {
		return
	}
	tracker.mu.Lock()
	if tracker.finished || tracker.attempts == 0 {
		tracker.mu.Unlock()
		return
	}
	tracker.finished = true
	attempts := tracker.attempts
	lastKind := tracker.lastKind
	accountSwitches := len(tracker.accounts) - 1
	tracker.mu.Unlock()

	outcome := codexOutcomeOtherError
	if c.Request != nil && c.Request.Context().Err() != nil && (c.Writer == nil || !c.Writer.Written()) {
		outcome = codexOutcomeCanceled
	} else if c.Writer != nil && c.Writer.Written() {
		outcome = codexOutcomeFromStatus(c.Writer.Status())
	}
	m := codexExecutorMetrics.forKind(lastKind)
	m.final.add(outcome)
	if attempts > 1 {
		m.requestsRetried.Add(1)
	}
	if accountSwitches > 0 {
		m.failovers.Add(int64(accountSwitches))
	}
	if c.Request != nil {
		logger.FromContext(c.Request.Context()).Info("openai.codex_executor_request_final",
			zap.String("executor", string(lastKind)),
			zap.String("outcome", outcome),
			zap.Int("attempts", attempts),
			zap.Int("account_switches", accountSwitches),
		)
	}
}

// CodexExecutorKindStats 是單一 executor 的統計快照。
type CodexExecutorKindStats struct {
	Attempts         map[string]int64 `json:"attempts"`
	FirstAttempts    map[string]int64 `json:"first_attempts"`
	Final            map[string]int64 `json:"final"`
	RequestsRetried  int64            `json:"requests_retried"`
	Failovers        int64            `json:"account_failovers"`
	StreamsStarted   int64            `json:"streams_started"`
	StreamsCompleted int64            `json:"streams_completed"`
	CompactAttempts  int64            `json:"compact_attempts"`
	CompactSucceeded int64            `json:"compact_succeeded"`
	TTFTCount        int64            `json:"ttft_count"`
	TTFTAvgMs        float64          `json:"ttft_avg_ms"`
	// TTFTP95Ms 為直方圖估計值（對應桶上界）。
	TTFTP95Ms     int64   `json:"ttft_p95_ms"`
	DurationAvgMs float64 `json:"duration_avg_ms"`
	// 比例（0~1）。
	FirstAttempt503Rate     float64 `json:"first_attempt_503_rate"`
	Final503Rate            float64 `json:"final_503_rate"`
	FirstAttemptSuccessRate float64 `json:"first_attempt_success_rate"`
	FinalSuccessRate        float64 `json:"final_success_rate"`
	StreamCompletionRate    float64 `json:"stream_completion_rate"`
	CompactSuccessRate      float64 `json:"compact_success_rate"`
}

// CodexExecutorStatsSnapshot 是所有 executor 的統計快照。
type CodexExecutorStatsSnapshot struct {
	Since     time.Time                         `json:"since"`
	Executors map[string]CodexExecutorKindStats `json:"executors"`
}

func ratio(num, den int64) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) / float64(den)
}

// CodexExecutorStats 回傳行程內的 executor 統計快照。
func CodexExecutorStats() CodexExecutorStatsSnapshot {
	out := CodexExecutorStatsSnapshot{Since: codexExecutorMetrics.startedAt, Executors: map[string]CodexExecutorKindStats{}}
	for kind, m := range codexExecutorMetrics.kinds {
		stats := CodexExecutorKindStats{
			Attempts:         m.attempts.snapshot(),
			FirstAttempts:    m.firstAttempts.snapshot(),
			Final:            m.final.snapshot(),
			RequestsRetried:  m.requestsRetried.Load(),
			Failovers:        m.failovers.Load(),
			StreamsStarted:   m.streamsStarted.Load(),
			StreamsCompleted: m.streamsCompleted.Load(),
			CompactAttempts:  m.compactAttempts.Load(),
			CompactSucceeded: m.compactSucceeded.Load(),
		}
		m.ttftMu.Lock()
		stats.TTFTCount = m.ttftCount
		if m.ttftCount > 0 {
			stats.TTFTAvgMs = float64(m.ttftSumMs) / float64(m.ttftCount)
			target := (m.ttftCount*95 + 99) / 100
			var cumulative int64
			for i, n := range m.ttftBuckets {
				cumulative += n
				if cumulative >= target {
					if i < len(codexTTFTBucketsMs) {
						stats.TTFTP95Ms = codexTTFTBucketsMs[i]
					} else {
						stats.TTFTP95Ms = -1 // 超出最大桶
					}
					break
				}
			}
		}
		m.ttftMu.Unlock()
		if n := m.durationCount.Load(); n > 0 {
			stats.DurationAvgMs = float64(m.durationSumMs.Load()) / float64(n)
		}
		stats.FirstAttempt503Rate = ratio(stats.FirstAttempts[codexOutcome503], stats.FirstAttempts["total"])
		stats.Final503Rate = ratio(stats.Final[codexOutcome503], stats.Final["total"])
		stats.FirstAttemptSuccessRate = ratio(stats.FirstAttempts[codexOutcomeOK], stats.FirstAttempts["total"])
		stats.FinalSuccessRate = ratio(stats.Final[codexOutcomeOK], stats.Final["total"])
		stats.StreamCompletionRate = ratio(stats.StreamsCompleted, stats.StreamsStarted)
		stats.CompactSuccessRate = ratio(stats.CompactSucceeded, stats.CompactAttempts)
		out.Executors[string(kind)] = stats
	}
	return out
}

// resetCodexExecutorMetricsForTest 重置統計（僅測試）。
func resetCodexExecutorMetricsForTest() {
	codexExecutorMetrics = newCodexExecutorMetricsRegistry()
}

// CodexExecutorOverview 是管理端顯示用的 executor 設定與統計摘要。
type CodexExecutorOverview struct {
	Default                  string                               `json:"default"`
	CLIProxyAPIEnabled       bool                                 `json:"cliproxyapi_enabled"`
	StreamBootstrapBuffering bool                                 `json:"stream_bootstrap_buffering"`
	StreamBootstrapTimeoutS  int                                  `json:"stream_bootstrap_timeout_seconds"`
	UpstreamVersion          string                               `json:"cliproxyapi_upstream_version"`
	UpstreamCommit           string                               `json:"cliproxyapi_upstream_commit"`
	Capabilities             map[string]CodexExecutorCapabilities `json:"capabilities"`
	Stats                    CodexExecutorStatsSnapshot           `json:"stats"`
}

// GetCodexExecutorOverview 回傳 executor 設定與行程內統計。
func (s *OpsService) GetCodexExecutorOverview() CodexExecutorOverview {
	overview := CodexExecutorOverview{
		Default:         config.CodexExecutorNative,
		UpstreamVersion: cliproxyexec.UpstreamVersion,
		UpstreamCommit:  cliproxyexec.UpstreamCommit,
		Capabilities: map[string]CodexExecutorCapabilities{
			string(CodexExecutorKindNative):      {HTTPStreaming: true, HTTPNonStreaming: true, ResponsesCompact: true, UpstreamWebSocket: true, WebSocketHTTPBridge: true},
			string(CodexExecutorKindCLIProxyAPI): (&cliproxyAPICodexExecutor{}).Capabilities(),
		},
		Stats: CodexExecutorStats(),
	}
	if s != nil && s.cfg != nil {
		execCfg := s.cfg.Gateway.CodexExecutor
		overview.Default = execCfg.NormalizedDefault()
		overview.CLIProxyAPIEnabled = execCfg.CLIProxyAPI.Enabled
		overview.StreamBootstrapBuffering = execCfg.CLIProxyAPI.StreamBootstrapBuffering
		overview.StreamBootstrapTimeoutS = execCfg.CLIProxyAPI.StreamBootstrapTimeoutSeconds
	}
	return overview
}
