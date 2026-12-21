package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func audioRejection() error {
	return &service.OpenAIUpstreamRequestRejectedError{
		StatusCode: http.StatusBadRequest,
		ErrType:    "invalid_request_error",
		Code:       "invalid_value",
		Message:    "The combined audio input is too large.",
	}
}

func TestOpenAIForwardErrorResponse_RelaysRequestRejectionOnStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, EndpointResponses, nil)
	c.Header("Content-Type", "text/event-stream")
	_, _ = c.Writer.WriteString("data: {\"type\":\"response.created\"}\n\n")

	h := &OpenAIGatewayHandler{}
	require.True(t, h.writeForwardErrorResponse(c, true, audioRejection()))

	body := w.Body.String()
	require.Contains(t, body, "event: response.failed\n")
	require.Contains(t, body, "The combined audio input is too large.")
	require.Contains(t, body, `"code":"invalid_value"`)
	require.NotContains(t, body, "Upstream request failed")
}

func TestOpenAIForwardErrorResponse_RelaysRequestRejectionAsJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, EndpointResponses, nil)

	h := &OpenAIGatewayHandler{}
	require.True(t, h.writeForwardErrorResponse(c, false, audioRejection()))
	require.Equal(t, http.StatusBadRequest, w.Code)

	var parsed map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &parsed))
	errorObj, ok := parsed["error"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "invalid_request_error", errorObj["type"])
	require.Equal(t, "The combined audio input is too large.", errorObj["message"])
}

// The WS forwarder already answered a non-stream request with a JSON error body;
// appending an SSE frame would corrupt it.
func TestOpenAIForwardErrorResponse_RequestRejectionKeepsWrittenJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, EndpointResponses, nil)
	c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "upstream_error", "message": "The combined audio input is too large."}})
	before := w.Body.String()

	h := &OpenAIGatewayHandler{}
	require.False(t, h.writeForwardErrorResponse(c, false, audioRejection()))
	require.Equal(t, before, w.Body.String())
	require.False(t, strings.Contains(w.Body.String(), "data:"))
}

func TestOpenAIForwardErrorResponse_OtherErrorsKeepGenericFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, EndpointResponses, nil)

	h := &OpenAIGatewayHandler{}
	require.True(t, h.writeForwardErrorResponse(c, false, errors.New("dial tcp: timeout")))
	require.Equal(t, http.StatusBadGateway, w.Code)
	require.Contains(t, w.Body.String(), "Upstream request failed")
}

func TestShouldSkipOpenAIAccountFailureReport_RequestRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	require.True(t, shouldSkipOpenAIAccountFailureReport(c, audioRejection()))
	require.False(t, shouldSkipOpenAIAccountFailureReport(c, errors.New("dial tcp: timeout")))
}
