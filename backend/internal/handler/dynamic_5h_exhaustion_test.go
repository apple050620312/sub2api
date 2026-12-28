//go:build unit

package handler

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestNoteDynamic5hPoolExhaustionCountsOpenAIRequestsOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newContext := func(path string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", path, nil)
		return c
	}
	before := service.Dynamic5hPoolExhaustionEvents(time.Now())

	openAI := newContext("/v1/responses")
	markOpsRoutingCapacityLimited(openAI)
	markOpsRoutingCapacityLimited(openAI)
	require.Equal(t, before+1, service.Dynamic5hPoolExhaustionEvents(time.Now()), "retries of one request count once")

	markOpsRoutingCapacityLimited(newContext("/v1beta/models/gemini:generateContent"))
	require.Equal(t, before+1, service.Dynamic5hPoolExhaustionEvents(time.Now()), "other platforms do not affect the OpenAI pool")
	require.True(t, isOpsRoutingCapacityLimited(openAI))
}
