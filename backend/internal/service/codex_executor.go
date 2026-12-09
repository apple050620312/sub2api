package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/cliproxyexec"
)

// AccountExtraCodexExecutorKey 是帳號級 Codex Executor 覆寫的 extra 欄位。
// 取值：inherit（或缺省）| native | cliproxyapi。
const AccountExtraCodexExecutorKey = "codex_executor"

// CodexExecutorKind 表示實際執行上游請求的 Codex 執行層。
type CodexExecutorKind string

const (
	// CodexExecutorKindNative 是 Sub2API 原有 Codex 執行層（Forward 內建管線，行為不變）。
	CodexExecutorKindNative CodexExecutorKind = config.CodexExecutorNative
	// CodexExecutorKindCLIProxyAPI 是基於 CLIProxyAPI 原始 CodexExecutor 的執行層。
	CodexExecutorKindCLIProxyAPI CodexExecutorKind = config.CodexExecutorCLIProxyAPI
)

// CodexExecutorModeInherit 表示帳號沿用全域預設。
const CodexExecutorModeInherit = "inherit"

// 決策原因（低基數，可用於日誌與統計）。
const (
	codexExecutorReasonNotCodexAccount     = "account_not_codex_oauth"
	codexExecutorReasonAccountOverride     = "account_override"
	codexExecutorReasonGlobalDefault       = "global_default"
	codexExecutorReasonInvalidOverride     = "invalid_account_override"
	codexExecutorReasonCLIProxyAPIDisabled = "cliproxyapi_disabled"
	codexExecutorReasonSessionPinned       = "session_pinned"
)

// CodexExecutorDecision 是 executor 選擇結果。
type CodexExecutorDecision struct {
	Kind CodexExecutorKind
	// Requested 是帳號或全域設定要求的 executor（可能因總開關關閉而與 Kind 不同）。
	Requested CodexExecutorKind
	Reason    string
}

// IsCodexExecutorEligibleAccount 判斷帳號是否屬於可選擇 Codex Executor 的類型：
// 僅 OpenAI 平台的 OAuth / Setup Token（ChatGPT Codex 協議）帳號。
// OpenAI API Key 帳號與其他供應商帳號永遠走原有路徑。
func IsCodexExecutorEligibleAccount(account *Account) bool {
	return account != nil && account.Platform == PlatformOpenAI && account.IsOpenAIOAuthLike()
}

// codexExecutorAccountMode 讀取帳號覆寫（正規化後）。第二個回傳值表示值是否合法。
func codexExecutorAccountMode(account *Account) (string, bool) {
	if account == nil || account.Extra == nil {
		return CodexExecutorModeInherit, true
	}
	raw, exists := account.Extra[AccountExtraCodexExecutorKey]
	if !exists || raw == nil {
		return CodexExecutorModeInherit, true
	}
	value, ok := raw.(string)
	if !ok {
		return CodexExecutorModeInherit, false
	}
	switch mode := strings.ToLower(strings.TrimSpace(value)); mode {
	case "", CodexExecutorModeInherit:
		return CodexExecutorModeInherit, true
	case config.CodexExecutorNative, config.CodexExecutorCLIProxyAPI:
		return mode, true
	default:
		return CodexExecutorModeInherit, false
	}
}

// ResolveCodexExecutor 依「帳號覆寫 → 全域預設 → native」決定 executor。
// 純函式：只依賴設定與帳號，排程、協議決策與轉發都使用同一結果。
func ResolveCodexExecutor(cfg *config.Config, account *Account) CodexExecutorDecision {
	if !IsCodexExecutorEligibleAccount(account) {
		return CodexExecutorDecision{Kind: CodexExecutorKindNative, Requested: CodexExecutorKindNative, Reason: codexExecutorReasonNotCodexAccount}
	}
	var execCfg config.GatewayCodexExecutorConfig
	if cfg != nil {
		execCfg = cfg.Gateway.CodexExecutor
	}
	mode, valid := codexExecutorAccountMode(account)
	requested := CodexExecutorKind(execCfg.NormalizedDefault())
	reason := codexExecutorReasonGlobalDefault
	switch {
	case !valid:
		reason = codexExecutorReasonInvalidOverride
	case mode != CodexExecutorModeInherit:
		requested = CodexExecutorKind(mode)
		reason = codexExecutorReasonAccountOverride
	}
	if requested == CodexExecutorKindCLIProxyAPI && !execCfg.CLIProxyAPI.Enabled {
		return CodexExecutorDecision{Kind: CodexExecutorKindNative, Requested: requested, Reason: codexExecutorReasonCLIProxyAPIDisabled}
	}
	return CodexExecutorDecision{Kind: requested, Requested: requested, Reason: reason}
}

// ValidateCodexExecutorExtra 驗證帳號 extra.codex_executor。
// 非 OpenAI OAuth / Setup Token 帳號設定為 native 或 cliproxyapi 時明確拒絕，避免默默忽略。
func ValidateCodexExecutorExtra(platform, accountType string, extra map[string]any) error {
	if extra == nil {
		return nil
	}
	raw, exists := extra[AccountExtraCodexExecutorKey]
	if !exists || raw == nil {
		return nil
	}
	value, ok := raw.(string)
	if !ok {
		return fmt.Errorf("extra.%s must be a string (inherit|native|cliproxyapi)", AccountExtraCodexExecutorKey)
	}
	mode := strings.ToLower(strings.TrimSpace(value))
	switch mode {
	case "", CodexExecutorModeInherit:
		return nil
	case config.CodexExecutorNative, config.CodexExecutorCLIProxyAPI:
	default:
		return fmt.Errorf("extra.%s must be one of inherit|native|cliproxyapi", AccountExtraCodexExecutorKey)
	}
	if platform != PlatformOpenAI || (accountType != AccountTypeOAuth && accountType != AccountTypeSetupToken) {
		return fmt.Errorf("extra.%s is only supported for OpenAI OAuth accounts", AccountExtraCodexExecutorKey)
	}
	return nil
}

// CodexExecutorCapabilities 描述 executor 支援的執行模式。
type CodexExecutorCapabilities struct {
	HTTPStreaming     bool `json:"http_streaming"`
	HTTPNonStreaming  bool `json:"http_non_streaming"`
	ResponsesCompact  bool `json:"responses_compact"`
	UpstreamWebSocket bool `json:"upstream_websocket"`
	// WebSocketHTTPBridge 表示下游 WebSocket 可經 WS→HTTP Bridge 由本 executor 執行。
	WebSocketHTTPBridge bool `json:"websocket_http_bridge"`
}

// CodexExecutionRequest 是交給可替換 executor 的單次執行輸入。
// 帳號、憑證、Proxy 與模型映射均由 Sub2API 決定；executor 不得自行換號或刷新憑證。
type CodexExecutionRequest struct {
	Account     *Account
	AccessToken string
	ProxyURL    string
	// Model 為 Sub2API 模型映射後的上游模型；RequestedModel 為客戶端原始模型。
	Model          string
	RequestedModel string
	// Payload 為共用業務處理後、Native 專屬轉換前的 Responses 請求體。
	Payload       []byte
	Stream        bool
	Compact       bool
	ClientHeaders http.Header
	RequestID     string
	RequestPath   string
	CodexClient   bool
}

// CodexExecutor 是可替換的 Codex 上游執行層。
//
// Execute 回傳的 *http.Response 是 Sub2API 既有回應處理（SSE 轉發、Usage 擷取、
// 計費、錯誤分類、冷卻、故障轉移）所消費的契約；Transport 失敗與取消以 error 回傳。
// Native executor 即 Forward 內建管線本身，不經此介面（保持原行為零改動）。
type CodexExecutor interface {
	Kind() CodexExecutorKind
	Capabilities() CodexExecutorCapabilities
	Execute(ctx context.Context, req *CodexExecutionRequest) (*http.Response, error)
	// InvalidateAccount 清除帳號相關的連線與 Session 狀態（停用、刪除、憑證或 Proxy 變更）。
	InvalidateAccount(accountID int64)
	Close()
}

// cliproxyAPICodexExecutor 以 CLIProxyAPI 原始 CodexExecutor 執行（經 third_party fork 公開 Adapter）。
type cliproxyAPICodexExecutor struct {
	inner *cliproxyexec.Executor
	// baseURL 僅供測試覆寫。
	baseURL string
}

func newCLIProxyAPICodexExecutor(cfg config.GatewayCodexExecutorCLIProxyAPIConfig) *cliproxyAPICodexExecutor {
	return &cliproxyAPICodexExecutor{inner: cliproxyexec.New(cliproxyexec.Options{
		StreamBootstrapBuffering:   cfg.StreamBootstrapBuffering,
		StreamBootstrapTimeout:     time.Duration(cfg.StreamBootstrapTimeoutSeconds) * time.Second,
		UpstreamRequestCompression: cfg.UpstreamRequestCompression,
	})}
}

func (e *cliproxyAPICodexExecutor) Kind() CodexExecutorKind { return CodexExecutorKindCLIProxyAPI }

func (e *cliproxyAPICodexExecutor) Capabilities() CodexExecutorCapabilities {
	return CodexExecutorCapabilities{
		HTTPStreaming:       true,
		HTTPNonStreaming:    true,
		ResponsesCompact:    true,
		UpstreamWebSocket:   false,
		WebSocketHTTPBridge: false,
	}
}

func (e *cliproxyAPICodexExecutor) Execute(ctx context.Context, req *CodexExecutionRequest) (*http.Response, error) {
	if req == nil || req.Account == nil {
		return nil, fmt.Errorf("codex executor: missing account")
	}
	resp, _, err := e.inner.Do(ctx, cliproxyexec.Input{
		AccountID:        req.Account.ID,
		AccountName:      req.Account.Name,
		AccessToken:      req.AccessToken,
		ChatGPTAccountID: req.Account.GetChatGPTAccountID(),
		ProxyURL:         req.ProxyURL,
		BaseURL:          e.baseURL,
		Model:            req.Model,
		RequestedModel:   req.RequestedModel,
		Payload:          req.Payload,
		Stream:           req.Stream,
		Compact:          req.Compact,
		Headers:          req.ClientHeaders,
		RequestID:        req.RequestID,
		RequestPath:      req.RequestPath,
		CodexClient:      req.CodexClient,
	})
	return resp, err
}

func (e *cliproxyAPICodexExecutor) InvalidateAccount(accountID int64) {
	e.inner.InvalidateAccount(accountID)
}

func (e *cliproxyAPICodexExecutor) Close() { e.inner.Close() }

// codexExecutorRegistry 持有可替換 executor 實例（依設定延遲建立）。
type codexExecutorRegistry struct {
	cliproxyapi CodexExecutor
}

var (
	codexExecutorRegistryMu sync.Mutex
)

// getCodexExecutorRegistry 延遲建立 registry。總開關關閉時不建立 CLIProxyAPI executor。
func (s *OpenAIGatewayService) getCodexExecutorRegistry() *codexExecutorRegistry {
	if s == nil {
		return &codexExecutorRegistry{}
	}
	codexExecutorRegistryMu.Lock()
	defer codexExecutorRegistryMu.Unlock()
	if s.codexExecutors != nil {
		return s.codexExecutors
	}
	registry := &codexExecutorRegistry{}
	if s.cfg != nil && s.cfg.Gateway.CodexExecutor.CLIProxyAPI.Enabled {
		registry.cliproxyapi = newCLIProxyAPICodexExecutor(s.cfg.Gateway.CodexExecutor.CLIProxyAPI)
		executor := registry.cliproxyapi
		registerCodexExecutorAccountListener(executor.InvalidateAccount)
	}
	s.codexExecutors = registry
	return registry
}

// SetCodexExecutorForTest 替換 CLIProxyAPI executor（測試用）。
func (s *OpenAIGatewayService) setCLIProxyAPICodexExecutor(executor CodexExecutor) {
	codexExecutorRegistryMu.Lock()
	defer codexExecutorRegistryMu.Unlock()
	s.codexExecutors = &codexExecutorRegistry{cliproxyapi: executor}
}

// InvalidateCodexExecutorAccount 在帳號停用、刪除、憑證或 Proxy 變更時清理 executor 專屬連線狀態。
func (s *OpenAIGatewayService) InvalidateCodexExecutorAccount(accountID int64) {
	if s == nil {
		return
	}
	codexExecutorRegistryMu.Lock()
	registry := s.codexExecutors
	codexExecutorRegistryMu.Unlock()
	if registry != nil && registry.cliproxyapi != nil {
		registry.cliproxyapi.InvalidateAccount(accountID)
	}
}

// ResolveCodexExecutor 取得帳號本次請求應使用的 executor。
func (s *OpenAIGatewayService) ResolveCodexExecutor(account *Account) CodexExecutorDecision {
	var cfg *config.Config
	if s != nil {
		cfg = s.cfg
	}
	return ResolveCodexExecutor(cfg, account)
}

// CodexExecutorInfo 是帳號 executor 的唯讀摘要（帳號列表／帳號測試顯示用）。
type CodexExecutorInfo struct {
	Mode      string `json:"mode"`
	Effective string `json:"effective"`
	Requested string `json:"requested"`
	Reason    string `json:"reason"`
	Eligible  bool   `json:"eligible"`
}

// DescribeCodexExecutor 回傳帳號 executor 摘要。
func DescribeCodexExecutor(cfg *config.Config, account *Account) CodexExecutorInfo {
	decision := ResolveCodexExecutor(cfg, account)
	mode, _ := codexExecutorAccountMode(account)
	return CodexExecutorInfo{
		Mode:      mode,
		Effective: string(decision.Kind),
		Requested: string(decision.Requested),
		Reason:    decision.Reason,
		Eligible:  IsCodexExecutorEligibleAccount(account),
	}
}

// 帳號變更監聽：排程 outbox 事件（每個實例都會處理）觸發 executor 專屬連線清理。
var (
	codexExecutorAccountListenersMu sync.RWMutex
	codexExecutorAccountListeners   []func(accountID int64)
)

func registerCodexExecutorAccountListener(listener func(accountID int64)) {
	if listener == nil {
		return
	}
	codexExecutorAccountListenersMu.Lock()
	codexExecutorAccountListeners = append(codexExecutorAccountListeners, listener)
	codexExecutorAccountListenersMu.Unlock()
}

// notifyCodexExecutorAccountChange 在帳號變更（停用、刪除、憑證、Proxy、分組）時清理
// executor 專屬連線。帳號最後使用時間等高頻事件不觸發。
func notifyCodexExecutorAccountChange(event SchedulerOutboxEvent) {
	var ids []int64
	switch event.EventType {
	case SchedulerOutboxEventAccountChanged, SchedulerOutboxEventAccountGroupsChanged:
		if event.AccountID != nil && *event.AccountID > 0 {
			ids = append(ids, *event.AccountID)
		}
	case SchedulerOutboxEventAccountBulkChanged:
		if event.Payload != nil {
			ids = parseInt64Slice(event.Payload["account_ids"])
		}
	default:
		return
	}
	if len(ids) == 0 {
		return
	}
	codexExecutorAccountListenersMu.RLock()
	listeners := append([]func(int64){}, codexExecutorAccountListeners...)
	codexExecutorAccountListenersMu.RUnlock()
	for _, listener := range listeners {
		for _, id := range ids {
			listener(id)
		}
	}
}
