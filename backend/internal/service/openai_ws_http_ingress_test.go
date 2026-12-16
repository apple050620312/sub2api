package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const openAIHTTPIngressWSOverloadedMessage = "Our servers are currently overloaded. Please try again later."

type openAIHTTPIngressWSFixture struct {
	svc      *OpenAIGatewayService
	account  *Account
	upstream *httpUpstreamRecorder
	rec      *httptest.ResponseRecorder
	c        *gin.Context
	wsDials  *atomic.Int32
}

// newOpenAIHTTPIngressWSFixture 建立 HTTP 入站请求与假 WS 上游；handler 为 nil 时 WS 握手直接回 503。
func newOpenAIHTTPIngressWSFixture(t *testing.T, enabled bool, path string, handler func(conn *websocket.Conn)) *openAIHTTPIngressWSFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dials := &atomic.Int32{}
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dials.Add(1)
		if handler == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"server_is_overloaded","message":"` + openAIHTTPIngressWSOverloadedMessage + `"}}`))
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade websocket failed: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()
		var req map[string]any
		if err := conn.ReadJSON(&req); err != nil {
			t.Errorf("read ws request failed: %v", err)
			return
		}
		handler(conn)
	}))
	t.Cleanup(wsServer.Close)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	c.Request.Header.Set("User-Agent", "custom-client/1.0")
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)

	upstream := &httpUpstreamRecorder{
		resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(
				`{"id":"resp_http","usage":{"input_tokens":1,"output_tokens":1,"input_tokens_details":{"cached_tokens":0}}}`,
			)),
		},
	}

	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.HTTPIngressWSUpstreamEnabled = enabled
	cfg.Gateway.OpenAIWS.RetryTotalBudgetMS = 1

	svc := &OpenAIGatewayService{
		cfg:              cfg,
		httpUpstream:     upstream,
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
		toolCorrector:    NewCodexToolCorrector(),
	}
	account := &Account{
		ID:          7101,
		Name:        "openai-apikey",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": wsServer.URL,
		},
		Extra: map[string]any{
			"responses_websockets_v2_enabled": true,
		},
	}
	return &openAIHTTPIngressWSFixture{svc: svc, account: account, upstream: upstream, rec: rec, c: c, wsDials: dials}
}

func writeOpenAIHTTPIngressWSCompleted(conn *websocket.Conn, id string) {
	_ = conn.WriteJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": id, "model": "gpt-5.1"}})
	_ = conn.WriteJSON(map[string]any{"type": "response.output_text.delta", "delta": "hi"})
	_ = conn.WriteJSON(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"id":    id,
			"model": "gpt-5.1",
			"usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "input_tokens_details": map[string]any{"cached_tokens": 0}},
		},
	})
}

func TestOpenAIHTTPIngressWSUpstream_UsesWebSocketWhenEnabled(t *testing.T) {
	f := newOpenAIHTTPIngressWSFixture(t, true, "/openai/v1/responses", func(conn *websocket.Conn) {
		writeOpenAIHTTPIngressWSCompleted(conn, "resp_ws_ok")
	})

	body := []byte(`{"model":"gpt-5.1","stream":true,"input":[{"type":"input_text","text":"hello"}]}`)
	result, err := f.svc.Forward(context.Background(), f.c, f.account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, result.OpenAIWSMode, "开启后 HTTP 入站应走 WS 上游")
	require.Nil(t, f.upstream.lastReq, "不应再打 HTTP 上游")
	require.Equal(t, int32(1), f.wsDials.Load())
	require.Contains(t, f.rec.Body.String(), "response.completed", "客户端仍以 SSE 收到事件")
	require.Equal(t, "text/event-stream", f.rec.Header().Get("Content-Type"))

	require.True(t, strings.HasPrefix(f.c.GetString("openai_ws_transport_reason"), openAIHTTPIngressWSUpstreamReasonPrefix))
}

func TestOpenAIHTTPIngressWSUpstream_DisabledKeepsHTTP(t *testing.T) {
	f := newOpenAIHTTPIngressWSFixture(t, false, "/openai/v1/responses", func(conn *websocket.Conn) {
		writeOpenAIHTTPIngressWSCompleted(conn, "resp_ws_unused")
	})

	body := []byte(`{"model":"gpt-5.1","stream":false,"input":[{"type":"input_text","text":"hello"}]}`)
	result, err := f.svc.Forward(context.Background(), f.c, f.account, body)
	require.NoError(t, err)
	require.False(t, result.OpenAIWSMode)
	require.NotNil(t, f.upstream.lastReq)
	require.Equal(t, int32(0), f.wsDials.Load())
	reason, _ := f.c.Get("openai_ws_transport_reason")
	require.Equal(t, "client_protocol_http", reason)
}

func TestOpenAIHTTPIngressWSUpstream_CompactStaysHTTP(t *testing.T) {
	f := newOpenAIHTTPIngressWSFixture(t, true, "/openai/v1/responses/compact", func(conn *websocket.Conn) {
		writeOpenAIHTTPIngressWSCompleted(conn, "resp_ws_unused")
	})

	body := []byte(`{"model":"gpt-5.1","input":[{"type":"input_text","text":"hello"}]}`)
	_, err := f.svc.Forward(context.Background(), f.c, f.account, body)
	require.NoError(t, err)
	require.NotNil(t, f.upstream.lastReq, "compact 必须走 HTTP 上游")
	require.Equal(t, int32(0), f.wsDials.Load())
}

func requireOpenAIHTTPIngressWSOverloadFailover(t *testing.T, f *openAIHTTPIngressWSFixture, err error) {
	t.Helper()
	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "overloaded 应交给 handler 换号重试，got %v", err)
	require.True(t, failoverErr.RequestScopedTransient, "应归类为请求级过载")
	require.False(t, f.c.Writer.Written(), "不得把错误写给客户端")
	require.Empty(t, f.rec.Body.String())
	require.Empty(t, f.c.Writer.Header().Get("Content-Type"), "预设的 SSE 响应头应被清除")
	require.Nil(t, f.upstream.lastReq, "不应回退 HTTP 上游")
}

func TestOpenAIHTTPIngressWSUpstream_ErrorEventOverloadFailsOver(t *testing.T) {
	f := newOpenAIHTTPIngressWSFixture(t, true, "/openai/v1/responses", func(conn *websocket.Conn) {
		_ = conn.WriteJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_x"}})
		_ = conn.WriteJSON(map[string]any{
			"type":  "error",
			"error": map[string]any{"code": "server_is_overloaded", "type": "service_unavailable_error", "message": openAIHTTPIngressWSOverloadedMessage},
		})
	})

	body := []byte(`{"model":"gpt-5.1","stream":true,"input":[{"type":"input_text","text":"hello"}]}`)
	_, err := f.svc.Forward(context.Background(), f.c, f.account, body)
	requireOpenAIHTTPIngressWSOverloadFailover(t, f, err)
}

func TestOpenAIHTTPIngressWSUpstream_ResponseFailedOverloadFailsOver(t *testing.T) {
	f := newOpenAIHTTPIngressWSFixture(t, true, "/openai/v1/responses", func(conn *websocket.Conn) {
		_ = conn.WriteJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_y"}})
		_ = conn.WriteJSON(map[string]any{
			"type": "response.failed",
			"response": map[string]any{
				"id":    "resp_y",
				"error": map[string]any{"code": "server_is_overloaded", "message": openAIHTTPIngressWSOverloadedMessage},
			},
		})
	})

	body := []byte(`{"model":"gpt-5.1","stream":true,"input":[{"type":"input_text","text":"hello"}]}`)
	_, err := f.svc.Forward(context.Background(), f.c, f.account, body)
	requireOpenAIHTTPIngressWSOverloadFailover(t, f, err)
}

func TestOpenAIHTTPIngressWSUpstream_HandshakeOverloadFailsOver(t *testing.T) {
	f := newOpenAIHTTPIngressWSFixture(t, true, "/openai/v1/responses", nil)

	body := []byte(`{"model":"gpt-5.1","stream":true,"input":[{"type":"input_text","text":"hello"}]}`)
	_, err := f.svc.Forward(context.Background(), f.c, f.account, body)
	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "握手 503 应交给 handler 换号重试，got %v", err)
	require.Equal(t, http.StatusServiceUnavailable, failoverErr.StatusCode)
	require.False(t, f.c.Writer.Written())
	require.Nil(t, f.upstream.lastReq)
	require.GreaterOrEqual(t, f.wsDials.Load(), int32(1))
}

func TestOpenAIHTTPIngressWSUpstream_ErrorAfterOutputStaysOnStream(t *testing.T) {
	f := newOpenAIHTTPIngressWSFixture(t, true, "/openai/v1/responses", func(conn *websocket.Conn) {
		_ = conn.WriteJSON(map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_z"}})
		_ = conn.WriteJSON(map[string]any{"type": "response.output_text.delta", "delta": "partial"})
		_ = conn.WriteJSON(map[string]any{
			"type":  "error",
			"error": map[string]any{"code": "server_is_overloaded", "message": openAIHTTPIngressWSOverloadedMessage},
		})
	})

	body := []byte(`{"model":"gpt-5.1","stream":true,"input":[{"type":"input_text","text":"hello"}]}`)
	_, err := f.svc.Forward(context.Background(), f.c, f.account, body)
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr), "已输出内容后不可换号重放")
	require.True(t, f.c.Writer.Written())
	require.Contains(t, f.rec.Body.String(), "partial")
	require.Equal(t, "server_is_overloaded", gjson.Get(strings.TrimPrefix(strings.TrimSpace(lastSSEDataLine(f.rec.Body.String())), "data: "), "error.code").String())
}

func lastSSEDataLine(body string) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "data: ") {
			return lines[i]
		}
	}
	return ""
}
