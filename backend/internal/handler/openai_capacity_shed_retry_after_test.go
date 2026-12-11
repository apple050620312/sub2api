//go:build unit

package handler

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func capacityShedSSEOverloadResponse(retryAfterSec string) *http.Response {
	stream := fmt.Sprintf(
		"event: response.created\n"+
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_shed\"}}\n\n"+
			"event: error\n"+
			"data: {\"type\":\"error\",\"error\":{\"type\":\"service_unavailable_error\",\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\",\"headers\":{\"retry-after\":%q}}}\n\n",
		retryAfterSec,
	)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(bytes.NewBufferString(stream)),
	}
}

func capacityShedHTTPOverloadResponse(retryAfterMs string) *http.Response {
	h := http.Header{"Content-Type": []string{"application/json"}}
	if retryAfterMs != "" {
		h.Set("Retry-After-Ms", retryAfterMs)
	}
	return &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header:     h,
		Body: io.NopCloser(bytes.NewBufferString(
			`{"error":{"type":"service_unavailable_error","code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`,
		)),
	}
}

func TestOpenAIGatewayHandlerResponses_LongOverloadRetryAfterSwitchesImmediately(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := newAstraProCapturedUpstream(capacityShedSSEOverloadResponse("315"), astra200())
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	c, rec := newAstraProFailoverContext(t, astraProRequestBody)

	handler.Responses(c)

	_, accountIDs, _ := upstream.snapshot()
	require.Equal(t, []int64{1, 2}, accountIDs)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "completed", gjson.GetBytes(rec.Body.Bytes(), "status").String())
}

func TestOpenAIGatewayHandlerResponses_ShortOverloadRetryAfterRetriesSameAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := newAstraProCapturedUpstream(capacityShedHTTPOverloadResponse("10"), astra200())
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	c, rec := newAstraProFailoverContext(t, astraProRequestBody)

	handler.Responses(c)

	_, accountIDs, _ := upstream.snapshot()
	require.Equal(t, []int64{1, 1}, accountIDs)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestOpenAIGatewayHandlerResponses_AllAccountsLongOverloadFailsFast503(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := newAstraProCapturedUpstream(
		capacityShedSSEOverloadResponse("315"),
		capacityShedSSEOverloadResponse("335"),
	)
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	c, rec := newAstraProFailoverContext(t, astraProRequestBody)

	handler.Responses(c)

	_, accountIDs, _ := upstream.snapshot()
	require.Equal(t, []int64{1, 2}, accountIDs)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, gjson.GetBytes(rec.Body.Bytes(), "error.message").String(), "servers are currently overloaded")
}

// 啟用過載恢復預算時，整池長時間過載不會立刻回 503：在預算內等待後整池重試，
// 上游恢復即回傳成功，使用者看不到錯誤。
func TestOpenAIGatewayHandlerResponses_AllAccountsLongOverloadRecoversWithinBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := newAstraProCapturedUpstream(
		capacityShedSSEOverloadResponse("315"),
		capacityShedSSEOverloadResponse("335"),
		astra200(),
	)
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	handler.cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds = 20
	synctest.Test(t, func(t *testing.T) {
		c, rec := newAstraProFailoverContext(t, astraProRequestBody)
		handler.Responses(c)
		_, accountIDs, _ := upstream.snapshot()
		require.Len(t, accountIDs, 3, "兩個帳號都過載後，預算內整池重試第三次")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "completed", gjson.GetBytes(rec.Body.Bytes(), "status").String())
	})
}

func TestOpenAIGatewayHandlerResponses_RecoversAfterManyOverloads(t *testing.T) {
	gin.SetMode(gin.TestMode)

	answers := make([]*http.Response, 0, 81)
	for range 80 {
		answers = append(answers, capacityShedHTTPOverloadResponse("500"))
	}
	upstream := newAstraProCapturedUpstream(append(answers, astra200())...)
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	handler.cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds = 120
	handler.maxAccountSwitches = 1
	synctest.Test(t, func(t *testing.T) {
		c, rec := newAstraProFailoverContext(t, astraProRequestBody)

		handler.Responses(c)

		_, accountIDs, _ := upstream.snapshot()
		require.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, accountIDs, 81)
		require.Equal(t, "completed", gjson.GetBytes(rec.Body.Bytes(), "status").String())
	})
}

// 預算用完仍無法恢復時才回錯誤。
func TestOpenAIGatewayHandlerResponses_AllAccountsLongOverloadBudgetExhausted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	answers := make([]*http.Response, 0, 64)
	for i := 0; i < 64; i++ {
		answers = append(answers, capacityShedSSEOverloadResponse("315"))
	}
	upstream := newAstraProCapturedUpstream(answers...)
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	handler.cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds = 1
	c, rec := newAstraProFailoverContext(t, astraProRequestBody)
	handler.Responses(c)
	_, accountIDs, _ := upstream.snapshot()
	require.Equal(t, []int64{1, 2}, accountIDs, "剩餘時間不足以等待時不再發送上游請求")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, gjson.GetBytes(rec.Body.Bytes(), "error.message").String(), "servers are currently overloaded")
}

func TestOpenAIGatewayHandlerResponses_OverloadDoesNotRestartRequestBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &preludeDelayUpstream{
		astraProCapturedUpstream: newAstraProCapturedUpstream(capacityShedHTTPOverloadResponse("500"), astra200()),
		delay:                    time.Second,
	}
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	handler.cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds = 1
	synctest.Test(t, func(t *testing.T) {
		c, rec := newAstraProFailoverContext(t, astraProRequestBody)

		handler.Responses(c)

		_, accountIDs, _ := upstream.snapshot()
		require.Equal(t, []int64{1}, accountIDs)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})
}

func TestOpenAIGatewayHandlerResponses_OverloadDeadlineCancelsPendingReplay(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &stalledOverloadReplayUpstream{}
	handler := newOpenAIResponsesFailoverTestHandler(t, upstream)
	handler.cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds = 1
	synctest.Test(t, func(t *testing.T) {
		c, rec := newAstraProFailoverContext(t, astraProRequestBody)
		startedAt := time.Now()

		handler.Responses(c)

		require.Equal(t, 2, upstream.calls)
		require.Equal(t, time.Second, time.Since(startedAt))
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Contains(t, gjson.GetBytes(rec.Body.Bytes(), "error.message").String(), "servers are currently overloaded")
	})
}

type stalledOverloadReplayUpstream struct {
	service.HTTPUpstream
	calls int
}

func (u *stalledOverloadReplayUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	if u.calls == 1 {
		return capacityShedHTTPOverloadResponse("500"), nil
	}
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(3 * time.Second):
		return astra200(), nil
	}
}

type preludeDelayUpstream struct {
	*astraProCapturedUpstream
	delay time.Duration
}

func (u *preludeDelayUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	time.Sleep(u.delay)
	return u.astraProCapturedUpstream.Do(req, proxyURL, accountID, concurrency)
}
