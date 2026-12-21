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

// Some accounts (seen on a Plus subscription) reject voice input that others
// accept. The request must move to another account without hurting this one.
func TestForwardOpenAIWSV2_AudioUnsupportedSwitchesAccount(t *testing.T) {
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
			[]byte(`{"type":"error","error":{"type":"invalid_request_error","code":"invalid_value","message":"Audio input is not supported by this model."}}`),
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
			ID: 5885, Name: "openai-ws-v2-noaudio", Platform: PlatformOpenAI,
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
		require.True(t, errors.As(err, &failoverErr), "stream=%v: got %T %v", stream, err, err)
		require.Equal(t, OpenAIAudioInputUnsupportedReason, failoverErr.Reason)
		require.True(t, failoverErr.ShouldRetryNextAccount())
		require.False(t, failoverErr.ShouldReportAccountScheduleFailure(), "the account is healthy")
		require.Equal(t, http.StatusBadRequest, failoverErr.ClientStatusCode)
		require.Equal(t, "Audio input is not supported by this model.", failoverErr.ClientMessage)
		require.Empty(t, recorder.Body.String(), "nothing may reach the client before switching")
	}
}
