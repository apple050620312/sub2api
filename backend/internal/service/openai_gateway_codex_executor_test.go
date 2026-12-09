//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/cliproxyexec"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ---------- 選擇邏輯 ----------

func codexExecCfg(enabled bool, def string) *config.Config {
	cfg := &config.Config{}
	cfg.Gateway.CodexExecutor.Default = def
	cfg.Gateway.CodexExecutor.CLIProxyAPI.Enabled = enabled
	return cfg
}

func codexExecAccount(platform, accountType string, mode any) *Account {
	extra := map[string]any{}
	if mode != nil {
		extra[AccountExtraCodexExecutorKey] = mode
	}
	return &Account{ID: 7, Name: "acc", Platform: platform, Type: accountType, Extra: extra,
		Credentials: map[string]any{"access_token": "tok-7", "chatgpt_account_id": "ws-7"}}
}

func TestResolveCodexExecutor_SelectionMatrix(t *testing.T) {
	cases := []struct {
		name       string
		cfg        *config.Config
		account    *Account
		wantKind   CodexExecutorKind
		wantReason string
	}{
		{"nil config defaults native", nil, codexExecAccount(PlatformOpenAI, AccountTypeOAuth, nil), CodexExecutorKindNative, codexExecutorReasonGlobalDefault},
		{"upgrade default is native", codexExecCfg(true, ""), codexExecAccount(PlatformOpenAI, AccountTypeOAuth, nil), CodexExecutorKindNative, codexExecutorReasonGlobalDefault},
		{"inherit global cliproxyapi", codexExecCfg(true, "cliproxyapi"), codexExecAccount(PlatformOpenAI, AccountTypeOAuth, "inherit"), CodexExecutorKindCLIProxyAPI, codexExecutorReasonGlobalDefault},
		{"account override beats global", codexExecCfg(true, "cliproxyapi"), codexExecAccount(PlatformOpenAI, AccountTypeOAuth, "native"), CodexExecutorKindNative, codexExecutorReasonAccountOverride},
		{"account override cliproxyapi", codexExecCfg(true, "native"), codexExecAccount(PlatformOpenAI, AccountTypeOAuth, "cliproxyapi"), CodexExecutorKindCLIProxyAPI, codexExecutorReasonAccountOverride},
		{"kill switch forces native", codexExecCfg(false, "cliproxyapi"), codexExecAccount(PlatformOpenAI, AccountTypeOAuth, "cliproxyapi"), CodexExecutorKindNative, codexExecutorReasonCLIProxyAPIDisabled},
		{"setup token eligible", codexExecCfg(true, "native"), codexExecAccount(PlatformOpenAI, AccountTypeSetupToken, "cliproxyapi"), CodexExecutorKindCLIProxyAPI, codexExecutorReasonAccountOverride},
		{"invalid override falls back to default", codexExecCfg(true, "native"), codexExecAccount(PlatformOpenAI, AccountTypeOAuth, "bogus"), CodexExecutorKindNative, codexExecutorReasonInvalidOverride},
		{"openai api key untouched", codexExecCfg(true, "cliproxyapi"), codexExecAccount(PlatformOpenAI, AccountTypeAPIKey, "cliproxyapi"), CodexExecutorKindNative, codexExecutorReasonNotCodexAccount},
		{"claude untouched", codexExecCfg(true, "cliproxyapi"), codexExecAccount(PlatformAnthropic, AccountTypeOAuth, "cliproxyapi"), CodexExecutorKindNative, codexExecutorReasonNotCodexAccount},
		{"gemini untouched", codexExecCfg(true, "cliproxyapi"), codexExecAccount(PlatformGemini, AccountTypeOAuth, nil), CodexExecutorKindNative, codexExecutorReasonNotCodexAccount},
		{"grok untouched", codexExecCfg(true, "cliproxyapi"), codexExecAccount(PlatformGrok, AccountTypeOAuth, "cliproxyapi"), CodexExecutorKindNative, codexExecutorReasonNotCodexAccount},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := ResolveCodexExecutor(tc.cfg, tc.account)
			require.Equal(t, tc.wantKind, d.Kind)
			require.Equal(t, tc.wantReason, d.Reason)
		})
	}
}

func TestValidateCodexExecutorExtra(t *testing.T) {
	require.NoError(t, ValidateCodexExecutorExtra(PlatformOpenAI, AccountTypeOAuth, map[string]any{AccountExtraCodexExecutorKey: "cliproxyapi"}))
	require.NoError(t, ValidateCodexExecutorExtra(PlatformOpenAI, AccountTypeSetupToken, map[string]any{AccountExtraCodexExecutorKey: "native"}))
	require.NoError(t, ValidateCodexExecutorExtra(PlatformAnthropic, AccountTypeOAuth, map[string]any{AccountExtraCodexExecutorKey: "inherit"}))
	require.NoError(t, ValidateCodexExecutorExtra(PlatformAnthropic, AccountTypeOAuth, nil))
	require.Error(t, ValidateCodexExecutorExtra(PlatformOpenAI, AccountTypeAPIKey, map[string]any{AccountExtraCodexExecutorKey: "cliproxyapi"}))
	require.Error(t, ValidateCodexExecutorExtra(PlatformGemini, AccountTypeOAuth, map[string]any{AccountExtraCodexExecutorKey: "native"}))
	require.Error(t, ValidateCodexExecutorExtra(PlatformOpenAI, AccountTypeOAuth, map[string]any{AccountExtraCodexExecutorKey: "fast"}))
	require.Error(t, ValidateCodexExecutorExtra(PlatformOpenAI, AccountTypeOAuth, map[string]any{AccountExtraCodexExecutorKey: true}))
}

// ---------- Mock upstream ----------

type codexMockUpstream struct {
	srv      *httptest.Server
	mu       sync.Mutex
	requests []codexMockRequest
	handler  func(w http.ResponseWriter, r *http.Request, n int)
	count    atomic.Int64
}

type codexMockRequest struct {
	path    string
	headers http.Header
	body    string
}

func newCodexMockUpstream(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, n int)) *codexMockUpstream {
	t.Helper()
	m := &codexMockUpstream{handler: handler}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.requests = append(m.requests, codexMockRequest{path: r.URL.Path, headers: r.Header.Clone(), body: string(b)})
		m.mu.Unlock()
		n := int(m.count.Add(1))
		m.handler(w, r, n)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *codexMockUpstream) last() codexMockRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requests[len(m.requests)-1]
}

func writeCodexExecSSE(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("x-request-id", "req-upstream-1")
	w.WriteHeader(http.StatusOK)
	for _, f := range frames {
		_, _ = io.WriteString(w, "data: "+f+"\n\n")
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}
}

const (
	codexFrameCreated   = `{"type":"response.created","response":{"id":"resp_x","object":"response","status":"in_progress","model":"gpt-5.5"}}`
	codexFrameDelta     = `{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"hello"}`
	codexFrameToolDone  = `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Taipei\"}"}}`
	codexFrameCompleted = `{"type":"response.completed","response":{"id":"resp_x","object":"response","status":"completed","model":"gpt-5.5","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":11,"input_tokens_details":{"cached_tokens":4},"output_tokens":5,"output_tokens_details":{"reasoning_tokens":2},"total_tokens":16}}}`
	codexFrameOverload  = `{"type":"error","code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}`
)

func newCodexExecutorTestService(t *testing.T, upstreamURL string, opts cliproxyexec.Options) (*OpenAIGatewayService, *httpUpstreamRecorder) {
	t.Helper()
	resetCodexExecutorMetricsForTest()
	cfg := &config.Config{}
	cfg.Gateway.CodexExecutor.Default = config.CodexExecutorNative
	cfg.Gateway.CodexExecutor.CLIProxyAPI.Enabled = true
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	native := &httpUpstreamRecorder{}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: native}
	svc.setCLIProxyAPICodexExecutor(&cliproxyAPICodexExecutor{inner: cliproxyexec.New(opts), baseURL: upstreamURL})
	return svc, native
}

func newCodexExecutorTestContext(path string, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("User-Agent", "codex_cli_rs/0.200.0 (Linux; x86_64) test-terminal")
	c.Request.Header.Set("Originator", "codex_cli_rs")
	c.Request.Header.Set("Authorization", "Bearer sk-sub2api-user-key")
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	return c, rec
}

func cliproxyAccount() *Account {
	return &Account{ID: 9001, Name: "codex-a", Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 2,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"access_token": "oauth-token-a", "chatgpt_account_id": "ws-a"},
		Extra:       map[string]any{AccountExtraCodexExecutorKey: "cliproxyapi"}}
}

const codexStreamBody = `{"model":"gpt-5.5","stream":true,"instructions":"be brief","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`

// ---------- HTTP/SSE 垂直整合 ----------

func TestCodexExecutorForward_StreamingUsesCLIProxyAPIAndBillsOnce(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, codexFrameDelta, codexFrameCompleted)
	})
	svc, native := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	c, rec := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	account := cliproxyAccount()

	result, err := svc.Forward(context.Background(), c, account, []byte(codexStreamBody))
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Empty(t, native.requests, "native transport must not be used")
	require.Equal(t, int64(1), up.count.Load(), "exactly one upstream request, no internal retry")

	got := up.last()
	require.Equal(t, "/responses", got.path)
	require.Equal(t, "Bearer oauth-token-a", got.headers.Get("Authorization"), "Sub2API-owned OAuth token")
	require.Equal(t, "ws-a", got.headers.Get("Chatgpt-Account-Id"))
	require.Contains(t, got.headers.Get("User-Agent"), "test-terminal", "real client identity, no cloaking")
	require.NotContains(t, got.body, "sk-sub2api-user-key")

	require.Contains(t, rec.Body.String(), "response.completed")
	require.Contains(t, rec.Body.String(), "hello")
	require.Equal(t, 11, result.Usage.InputTokens)
	require.Equal(t, 5, result.Usage.OutputTokens)
	require.Equal(t, 4, result.Usage.CacheReadInputTokens)
	require.True(t, result.Stream)
	require.Equal(t, "cliproxyapi", c.GetString(OpsCodexExecutorKey))

	stats := CodexExecutorStats().Executors["cliproxyapi"]
	require.Equal(t, int64(1), stats.Attempts["ok"])
	require.Equal(t, int64(1), stats.FirstAttempts["ok"])
	require.Equal(t, int64(0), CodexExecutorStats().Executors["native"].Attempts["total"])
}

func TestCodexExecutorForward_ToolCallAndReasoningStream(t *testing.T) {
	reasoning := `{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"thinking"}`
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, reasoning, codexFrameToolDone, codexFrameCompleted)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	body := `{"model":"gpt-5.5","stream":true,"reasoning":{"effort":"high","summary":"auto"},"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}],"input":"weather?"}`
	c, rec := newCodexExecutorTestContext("/v1/responses", body)
	result, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(body))
	require.NoError(t, err)
	require.Contains(t, rec.Body.String(), "get_weather")
	require.Contains(t, rec.Body.String(), "thinking")
	require.NotNil(t, result.ReasoningEffort)
	require.Equal(t, "high", *result.ReasoningEffort)
	require.Contains(t, up.last().body, `"get_weather"`)
}

func TestCodexExecutorForward_NonStreamingAggregatesJSON(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, codexFrameDelta, codexFrameCompleted)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	body := `{"model":"gpt-5.5","stream":false,"input":"hi"}`
	c, rec := newCodexExecutorTestContext("/v1/responses", body)
	result, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(body))
	require.NoError(t, err)
	require.False(t, result.Stream)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"status":"completed"`)
	require.Equal(t, 11, result.Usage.InputTokens)
	require.Contains(t, up.last().body, `"stream":true`, "CLIProxyAPI executor streams upstream and aggregates")
}

func TestCodexExecutorForward_CompactUsesCompactEndpoint(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"cmp_1","object":"response.compaction","output":[{"type":"compaction","id":"cmp_item","encrypted_content":"enc"}],"usage":{"input_tokens":20,"output_tokens":3,"total_tokens":23}}`)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	body := `{"model":"gpt-5.5","input":[{"role":"user","content":[{"type":"input_text","text":"long"}]}]}`
	c, rec := newCodexExecutorTestContext("/v1/responses/compact", body)
	result, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(body))
	require.NoError(t, err)
	require.Equal(t, "/responses/compact", up.last().path)
	require.Contains(t, rec.Body.String(), "compaction")
	require.Equal(t, 20, result.Usage.InputTokens)
	stats := CodexExecutorStats().Executors["cliproxyapi"]
	require.Equal(t, int64(1), stats.CompactAttempts)
	require.Equal(t, int64(1), stats.CompactSucceeded)
}

// ---------- 503 / 429 / 401 / 403 ----------

func TestCodexExecutorForward_503BeforeOutputWithBootstrapFailsOverWithoutCommit(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, `{"type":"response.in_progress","response":{"id":"resp_x"}}`,
			`{"type":"response.metadata","metadata":{"m":1}}`, codexFrameOverload)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{StreamBootstrapBuffering: true, StreamBootstrapTimeout: 20 * time.Second})
	c, rec := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, http.StatusServiceUnavailable, failover.StatusCode)
	require.False(t, c.Writer.Written(), "nothing committed downstream before failover")
	require.Empty(t, rec.Body.String())
	require.Equal(t, int64(1), up.count.Load(), "executor must not retry across accounts or replay")
	require.Equal(t, int64(1), CodexExecutorStats().Executors["cliproxyapi"].FirstAttempts["status_503"])
}

func TestCodexExecutorForward_503AfterMetadataWithoutBootstrapStillFailsOverPreOutput(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, `{"type":"response.metadata","metadata":{"m":1}}`, codexFrameOverload)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover, "Sub2API pre-output stream guard handles the in-stream overload")
	require.Equal(t, int64(1), up.count.Load())
}

func TestCodexExecutorForward_503AfterContentIsNotReplayed(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, codexFrameDelta, codexFrameOverload)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{StreamBootstrapBuffering: true})
	c, rec := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) {
		require.False(t, failover.SafeToFailoverAfterWrite, "content already delivered; replay would duplicate output")
	}
	require.Contains(t, rec.Body.String(), "hello")
	require.Equal(t, int64(1), up.count.Load())
}

func TestCodexExecutorForward_HTTPStatusErrorsUseSub2APIErrorFlow(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		retryAfter string
	}{
		{"429_retry_after", http.StatusTooManyRequests, `{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"slow down"}}`, "9"},
		{"503", http.StatusServiceUnavailable, `{"error":{"type":"service_unavailable_error","code":"server_is_overloaded","message":"overloaded"}}`, ""},
		{"401", http.StatusUnauthorized, `{"error":{"type":"authentication_error","code":"invalid_api_key","message":"expired"}}`, ""},
		{"403", http.StatusForbidden, `{"error":{"type":"permission_error","code":"forbidden","message":"nope"}}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
			c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
			_, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
			require.Error(t, err)
			require.Equal(t, int64(1), up.count.Load(), "no executor-internal retry")
			var failover *UpstreamFailoverError
			if errors.As(err, &failover) {
				if tc.status == http.StatusTooManyRequests {
					require.Equal(t, http.StatusTooManyRequests, failover.StatusCode)
					require.Equal(t, "9", failover.ResponseHeaders.Get("Retry-After"), "Retry-After preserved for Sub2API cooldown")
				}
			} else {
				require.True(t, c.Writer.Written(), "non-failover errors are written by Sub2API error handler")
			}
		})
	}
}

// ---------- 異常串流 ----------

func TestCodexExecutorForward_UnexpectedEOFAndInvalidEvent(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, `{not json`, codexFrameDelta) // 無 response.completed 即結束
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	c, rec := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
	require.Error(t, err, "a stream without terminal event must not be reported as success")
	require.Contains(t, rec.Body.String(), "hello")
}

func TestCodexExecutorForward_ClientCancellationReleasesUpstream(t *testing.T) {
	released := make(chan struct{})
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: "+codexFrameCreated+"\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done() // 慢上游：直到連線被關閉
		close(released)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	svc.cfg.Gateway.StreamDataIntervalTimeout = 1 // 客戶端取消後的排空時限
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	ctx, cancel := context.WithCancel(context.Background())
	c.Request = c.Request.WithContext(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := svc.Forward(ctx, c, cliproxyAccount(), []byte(codexStreamBody))
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Forward did not return after client cancellation")
	}
	select {
	case <-released:
	case <-time.After(30 * time.Second):
		t.Fatal("upstream connection was not released")
	}
}

// ---------- 帳號隔離 / 總開關 ----------

func TestCodexExecutorForward_KillSwitchUsesNativePath(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeCodexExecSSE(w, codexFrameCompleted) })
	svc, native := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	svc.cfg.Gateway.CodexExecutor.CLIProxyAPI.Enabled = false
	native.responses = []*http.Response{{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader("data: " + codexFrameCompleted + "\n\n"))}}
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, _ = svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
	require.Equal(t, int64(0), up.count.Load(), "CLIProxyAPI executor must not run when disabled")
	require.Equal(t, "native", c.GetString(OpsCodexExecutorKey))
	require.Equal(t, codexExecutorReasonCLIProxyAPIDisabled, c.GetString(OpsCodexExecutorReasonKey))
}

func TestCodexExecutorForward_WebSocketClientStaysNative(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeCodexExecSSE(w, codexFrameCompleted) })
	svc, native := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	native.responses = []*http.Response{{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader("data: " + codexFrameCompleted + "\n\n"))}}
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	SetOpenAIClientTransport(c, OpenAIClientTransportWS)
	_, _ = svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
	require.Equal(t, int64(0), up.count.Load())
	require.Equal(t, "ws_client_transport_not_supported", c.GetString(OpsCodexExecutorReasonKey))
}

func TestCodexExecutorForward_AccountIsolationPerAccountCredential(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, codexFrameCompleted)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	a := cliproxyAccount()
	b := cliproxyAccount()
	b.ID, b.Credentials = 9002, map[string]any{"access_token": "oauth-token-b", "chatgpt_account_id": "ws-b"}
	for _, acc := range []*Account{a, b, a} {
		c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
		_, err := svc.Forward(context.Background(), c, acc, []byte(codexStreamBody))
		require.NoError(t, err)
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	require.Len(t, up.requests, 3)
	require.Equal(t, "Bearer oauth-token-a", up.requests[0].headers.Get("Authorization"))
	require.Equal(t, "Bearer oauth-token-b", up.requests[1].headers.Get("Authorization"))
	require.Equal(t, "ws-b", up.requests[1].headers.Get("Chatgpt-Account-Id"))
	require.Equal(t, "Bearer oauth-token-a", up.requests[2].headers.Get("Authorization"))
	executor := svc.getCodexExecutorRegistry().cliproxyapi.(*cliproxyAPICodexExecutor)
	require.Equal(t, 2, executor.inner.Pool().Len(), "one isolated transport per account")
	notifyCodexExecutorAccountChange(SchedulerOutboxEvent{EventType: SchedulerOutboxEventAccountChanged, AccountID: &b.ID})
}

func TestCodexExecutorForward_TokenRefreshUsesLatestCredential(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, codexFrameCompleted)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	acc := cliproxyAccount()
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, err := svc.Forward(context.Background(), c, acc, []byte(codexStreamBody))
	require.NoError(t, err)
	acc.Credentials["access_token"] = "oauth-token-a-refreshed" // Sub2API 刷新後的憑證
	c2, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, err = svc.Forward(context.Background(), c2, acc, []byte(codexStreamBody))
	require.NoError(t, err)
	require.Equal(t, "Bearer oauth-token-a-refreshed", up.last().headers.Get("Authorization"))
}

// ---------- 首次 vs 最終指標 ----------

func TestCodexExecutorMetrics_FirstAttemptVersusFinal(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"type":"service_unavailable_error","code":"server_is_overloaded","message":"overloaded"}}`)
			return
		}
		writeCodexExecSSE(w, codexFrameCreated, codexFrameDelta, codexFrameCompleted)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	a := cliproxyAccount()
	b := cliproxyAccount()
	b.ID = 9003
	_, err := svc.Forward(context.Background(), c, a, []byte(codexStreamBody))
	require.Error(t, err)
	_, err = svc.Forward(context.Background(), c, b, []byte(codexStreamBody)) // handler 故障轉移
	require.NoError(t, err)
	FinishCodexExecutorRequest(c)

	stats := CodexExecutorStats().Executors["cliproxyapi"]
	require.Equal(t, int64(1), stats.FirstAttempts["status_503"])
	require.Equal(t, int64(1), stats.FirstAttempts["total"])
	require.Equal(t, int64(2), stats.Attempts["total"])
	require.Equal(t, int64(1), stats.Final["ok"])
	require.Equal(t, int64(0), stats.Final["status_503"])
	require.Equal(t, int64(1), stats.Failovers)
	require.InDelta(t, 1.0, stats.FirstAttempt503Rate, 1e-9)
	require.InDelta(t, 0.0, stats.Final503Rate, 1e-9)
}

// ---------- Transport Pool ----------

func TestCodexExecutorTransportPool_InvalidProxyFailsClosed(t *testing.T) {
	pool := cliproxyexec.NewTransportPool()
	_, err := pool.RoundTripper(1, "ftp://bad-proxy:21")
	require.ErrorIs(t, err, cliproxyexec.ErrInvalidProxy)
	require.Zero(t, pool.Len(), "no direct-connection fallback is cached")
}

func TestCodexExecutorTransportPool_IsolationAndProxyChange(t *testing.T) {
	pool := cliproxyexec.NewTransportPool()
	a1, err := pool.RoundTripper(1, "http://proxy-a:8080")
	require.NoError(t, err)
	b1, err := pool.RoundTripper(2, "http://proxy-a:8080")
	require.NoError(t, err)
	require.NotSame(t, a1, b1, "accounts never share a transport even behind the same proxy")
	a2, err := pool.RoundTripper(1, "http://proxy-a:8080")
	require.NoError(t, err)
	require.Same(t, a1, a2)
	a3, err := pool.RoundTripper(1, "socks5://proxy-b:1080")
	require.NoError(t, err)
	require.NotSame(t, a1, a3, "proxy change yields a new transport")
	require.Equal(t, 2, pool.Len(), "old proxy transport of the account is evicted")
	pool.InvalidateAccount(1)
	require.Equal(t, 1, pool.Len())
}

func TestCodexExecutorTransport_ProxyIsHonored(t *testing.T) {
	var proxied atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+codexFrameCompleted+"\n\n")
	}))
	defer proxy.Close()
	exec := cliproxyexec.New(cliproxyexec.Options{})
	resp, _, err := exec.Do(context.Background(), cliproxyexec.Input{
		AccountID: 1, AccessToken: "t", ProxyURL: proxy.URL, BaseURL: "http://upstream.invalid/backend-api/codex",
		Model: "gpt-5.5", Payload: []byte(`{"model":"gpt-5.5","input":"hi"}`), Stream: true,
		Headers: http.Header{"User-Agent": {"codex_cli_rs/0.200.0"}},
	})
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, int64(1), proxied.Load(), "request must go through the account proxy")
}

var _ = bytes.NewReader

// ---------- 跨租戶隔離（與 Native 一致） ----------

func TestCodexExecutorForward_TenantIsolationOfSessionAndCacheKeys(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, codexFrameCompleted)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	body := `{"model":"gpt-5.5","stream":true,"prompt_cache_key":"shared-cache-key","input":"hi"}`
	sent := func(apiKeyID int64) codexMockRequest {
		c, _ := newCodexExecutorTestContext("/v1/responses", body)
		c.Request.Header.Set("session_id", "client-session-1")
		c.Request.Header.Set("Session-Id", "client-session-1")
		c.Request.Header.Set("Cookie", "secret=1")
		c.Request.Header.Set("X-Api-Key", "leak")
		c.Set("api_key", &APIKey{ID: apiKeyID})
		_, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(body))
		require.NoError(t, err)
		return up.last()
	}
	a := sent(101)
	b := sent(202)
	for _, req := range []codexMockRequest{a, b} {
		require.NotEqual(t, "client-session-1", req.headers.Get("session_id"), "raw client session id must not reach upstream")
		require.Empty(t, req.headers.Get("Cookie"))
		require.Empty(t, req.headers.Get("X-Api-Key"))
		require.NotContains(t, req.body, `"prompt_cache_key":"shared-cache-key"`, "prompt_cache_key is account/tenant scoped")
	}
	require.NotEmpty(t, a.headers.Get("Session-Id"))
	require.NotEqual(t, "client-session-1", a.headers.Get("Session-Id"))
	require.NotEqual(t, a.headers.Get("Session-Id"), b.headers.Get("Session-Id"), "different API keys get different upstream sessions")

	// 底線形式在交給 executor 前同樣被隔離（是否轉送由 CLIProxyAPI 協議決定）。
	svc2 := &OpenAIGatewayService{}
	isolate := func(apiKeyID int64) http.Header {
		c, _ := newCodexExecutorTestContext("/v1/responses", body)
		c.Request.Header.Set("session_id", "client-session-1")
		c.Set("api_key", &APIKey{ID: apiKeyID})
		h, _, err := svc2.isolateCodexExecutorRequest(c, cliproxyAccount(), []byte(body))
		require.NoError(t, err)
		require.Empty(t, h.Get("Authorization"))
		return h
	}
	h1, h2 := isolate(101), isolate(202)
	require.NotEqual(t, "client-session-1", h1.Get("session_id"))
	require.NotEqual(t, h1.Get("session_id"), h2.Get("session_id"))
}

func TestCodexExecutorForward_MappedImageModelRequiresGroupPermission(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeCodexExecSSE(w, codexFrameCompleted) })
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	account := cliproxyAccount()
	account.Credentials["model_mapping"] = map[string]any{"alias-img": "gpt-image-2"}
	body := `{"model":"alias-img","stream":true,"input":"draw"}`
	c, rec := newCodexExecutorTestContext("/v1/responses", body)
	c.Set("api_key", &APIKey{ID: 1, Group: &Group{AllowImageGeneration: false}})
	_, err := svc.Forward(context.Background(), c, account, []byte(body))
	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, int64(0), up.count.Load())
}

func TestCodexExecutorForward_MissingClientIdentityUsesSub2APIIdentityNotCLIProxyAPIDefault(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		writeCodexExecSSE(w, codexFrameCreated, codexFrameCompleted)
	})
	svc, _ := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	c.Request.Header.Del("User-Agent")
	c.Request.Header.Del("Originator")
	_, err := svc.Forward(context.Background(), c, cliproxyAccount(), []byte(codexStreamBody))
	require.NoError(t, err)
	got := up.last()
	require.Equal(t, CodexCanonicalUserAgent(), got.headers.Get("User-Agent"))
	require.NotContains(t, got.headers.Get("User-Agent"), "Mac OS", "CLIProxyAPI hardcoded identity must never be used")
	require.Equal(t, resolveCodexOutboundIdentity("").originator, got.headers.Get("Originator"), "Sub2API canonical originator")
}

func TestCodexExecutorForward_NonCodexAccountsAreNotCounted(t *testing.T) {
	up := newCodexMockUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { writeCodexExecSSE(w, codexFrameCompleted) })
	svc, native := newCodexExecutorTestService(t, up.srv.URL, cliproxyexec.Options{})
	native.responses = []*http.Response{{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader("data: " + codexFrameCompleted + "\n\n"))}}
	apiKeyAccount := &Account{ID: 5, Name: "apikey", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-x", "base_url": "http://upstream.example"},
		Extra:       map[string]any{AccountExtraCodexExecutorKey: "cliproxyapi"}}
	c, _ := newCodexExecutorTestContext("/v1/responses", codexStreamBody)
	_, _ = svc.Forward(context.Background(), c, apiKeyAccount, []byte(codexStreamBody))
	require.Equal(t, int64(0), up.count.Load())
	stats := CodexExecutorStats().Executors
	require.Equal(t, int64(0), stats["native"].Attempts["total"])
	require.Equal(t, int64(0), stats["cliproxyapi"].Attempts["total"])
	require.Empty(t, c.GetString(OpsCodexExecutorKey))
}
