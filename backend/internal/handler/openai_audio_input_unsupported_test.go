package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// When no account in the group accepts voice input the client must see why.
func TestHandleFailoverExhausted_AudioInputUnsupportedRelaysReason(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, EndpointResponses, nil)

	h := &OpenAIGatewayHandler{}
	h.handleFailoverExhausted(c, &service.UpstreamFailoverError{
		StatusCode:       http.StatusBadRequest,
		Reason:           service.OpenAIAudioInputUnsupportedReason,
		ClientStatusCode: http.StatusBadRequest,
		ClientMessage:    "Audio input is not supported by this model.",
	}, false)

	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "Audio input is not supported by this model.")
	require.Contains(t, w.Body.String(), "invalid_request_error")
}
