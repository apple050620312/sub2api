package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Upstream rejected the request content (for example Codex Desktop voice input
// that exceeds the audio limit). The forwarder must surface it as a typed
// request rejection so the handler can relay the reason instead of a generic
// 502, and must not turn it into an account failover.
func TestForwardOpenAIWSV2_InvalidRequestErrorEventIsRequestRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, stream := range []bool{true, false} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

		cfg := newOpenAIWSV2TestConfig()
		cfg.Security.URLAllowlist.Enabled = false
		cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		cfg.Gateway.OpenAIWS.MinIdlePerAccount = 0
		captureConn := &openAIWSCaptureConn{events: [][]byte{
			[]byte(`{"type":"response.created","response":{"id":"resp_audio","status":"in_progress"}}`),
			[]byte(`{"type":"error","error":{"type":"invalid_request_error","code":"invalid_value","message":"The combined audio input is too large."}}`),
		}}
		pool := newOpenAIWSConnPool(cfg)
		pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: captureConn})
		svc := &OpenAIGatewayService{
			cfg:              cfg,
			httpUpstream:     &httpUpstreamRecorder{},
			cache:            &stubGatewayCache{},
			openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
			toolCorrector:    NewCodexToolCorrector(),
			openaiWSPool:     pool,
		}
		account := &Account{
			ID: 5884, Name: "openai-ws-v2-audio", Platform: PlatformOpenAI,
			Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"responses_websockets_v2_enabled": true},
		}

		body := []byte(`{"model":"gpt-5.5","stream":false,"input":"hello"}`)
		if stream {
			body = []byte(`{"model":"gpt-5.5","stream":true,"input":"hello"}`)
		}
		result, err := svc.Forward(context.Background(), c, account, body)
		require.Error(t, err)
		require.Nil(t, result)

		var failoverErr *UpstreamFailoverError
		require.False(t, errors.As(err, &failoverErr), "content rejection must not switch accounts")
		var rejected *OpenAIUpstreamRequestRejectedError
		require.True(t, errors.As(err, &rejected), "stream=%v: got %T %v", stream, err, err)
		require.Equal(t, http.StatusBadRequest, rejected.StatusCode)
		require.Equal(t, "invalid_request_error", rejected.ErrType)
		require.Equal(t, "invalid_value", rejected.Code)
		require.Equal(t, "The combined audio input is too large.", rejected.Message)
		require.Contains(t, err.Error(), "The combined audio input is too large.")
	}
}

func TestForwardOpenAIWSV2_ServerErrorEventIsNotRequestRejection(t *testing.T) {
	require.Nil(t, newOpenAIUpstreamRequestRejectedError("server_error", "server_error", "boom"))
	require.Nil(t, newOpenAIUpstreamRequestRejectedError("rate_limit_error", "rate_limit_exceeded", "slow down"))
	got := newOpenAIUpstreamRequestRejectedError("invalid_value", "invalid_request_error", "Audio input is not supported by this model.")
	require.NotNil(t, got)
	require.Equal(t, http.StatusBadRequest, got.StatusCode)
}
