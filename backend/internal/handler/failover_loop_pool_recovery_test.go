package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newPoolRecoveryTestContext(t *testing.T) (*gin.Context, context.CancelFunc) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
	return c, cancel
}

func TestOpenAISelectionRecovery_FirstFailureRetriesOnceWithoutExclusions(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()
	var r openAISelectionRecovery

	// 首次选号失败（未换过号）：只做一次忽略模型冷却的重选，随后按原逻辑报错。
	require.True(t, r.next(c, map[int64]struct{}{}, nil, nil))
	require.True(t, r.modelCooldownBypassed)
	require.False(t, r.next(c, map[int64]struct{}{}, nil, nil))
	require.Zero(t, r.poolRounds)
}

func TestOpenAISelectionRecovery_TransientFailoverRetriesFailedAccounts(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()
	r := openAISelectionRecovery{modelCooldownBypassed: true}
	failed := map[int64]struct{}{10: {}}
	lastErr := &service.UpstreamFailoverError{StatusCode: http.StatusBadGateway, SameAccountRetryDelay: time.Millisecond}

	for round := 1; round <= maxOpenAIPoolRecoveryRounds; round++ {
		failed[10] = struct{}{}
		require.True(t, r.next(c, failed, lastErr, nil), "round %d", round)
		require.Empty(t, failed, "排除集合应在恢复轮清空，让已失败账号重新参与选号")
	}
	failed[10] = struct{}{}
	require.False(t, r.next(c, failed, lastErr, nil), "恢复轮次必须有界")
}

func TestOpenAISelectionRecovery_NonTransientErrorsAreNotRetried(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()

	for _, lastErr := range []*service.UpstreamFailoverError{
		nil,
		{StatusCode: http.StatusTooManyRequests},
		{StatusCode: http.StatusBadRequest},
		{StatusCode: http.StatusUnauthorized},
		{StatusCode: http.StatusBadGateway, Stage: service.GatewayFailureStageAccountAuth},
	} {
		r := openAISelectionRecovery{modelCooldownBypassed: true}
		failed := map[int64]struct{}{10: {}}
		require.False(t, r.next(c, failed, lastErr, nil))
		require.Len(t, failed, 1)
	}
}

func TestOpenAISelectionRecovery_RequestScopedCapacityShedIsRetried(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()
	r := openAISelectionRecovery{modelCooldownBypassed: true}
	failed := map[int64]struct{}{3: {}, 7: {}}
	// 流内 server_is_overloaded 以 HTTP 200 承载，靠 RequestScopedTransient 识别。
	lastErr := &service.UpstreamFailoverError{StatusCode: http.StatusOK, RequestScopedTransient: true, SameAccountRetryDelay: time.Millisecond}

	require.True(t, r.next(c, failed, lastErr, nil))
	require.Empty(t, failed)
}

func TestOpenAISelectionRecovery_StopsWhenClientCanceled(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	r := openAISelectionRecovery{modelCooldownBypassed: true}
	failed := map[int64]struct{}{10: {}}
	cancel()

	require.False(t, r.next(c, failed, &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable}, nil))
	require.Len(t, failed, 1)
}

func TestOpenAIPoolRecoveryDelay(t *testing.T) {
	require.Equal(t, 6*time.Second, openAIPoolRecoveryDelay(&service.UpstreamFailoverError{SameAccountRetryDelay: 6 * time.Second}, 1))
	require.Equal(t, maxRequestScopedRetryDelay, openAIPoolRecoveryDelay(&service.UpstreamFailoverError{SameAccountRetryDelay: time.Minute}, 1))
	require.Equal(t, openAIPoolRecoveryBaseDelay, openAIPoolRecoveryDelay(&service.UpstreamFailoverError{}, 1))
	require.Equal(t, 2*openAIPoolRecoveryBaseDelay, openAIPoolRecoveryDelay(nil, 2))
	require.Equal(t, maxRequestScopedRetryDelay, openAIPoolRecoveryDelay(nil, 10))
}

// ---------- 過載恢復總等待預算 ----------

type fakeRecoveryClock struct{ t time.Time }

func (f *fakeRecoveryClock) now() time.Time { return f.t }

func newBudgetRecovery(budget time.Duration) (*openAISelectionRecovery, *fakeRecoveryClock) {
	clock := &fakeRecoveryClock{t: time.Unix(1_700_000_000, 0)}
	return &openAISelectionRecovery{modelCooldownBypassed: true, budget: budget, now: clock.now}, clock
}

func TestOpenAIOverloadRecoveryEligible_LongRetryAfterStillRecovered(t *testing.T) {
	longShed := &service.UpstreamFailoverError{
		StatusCode: http.StatusServiceUnavailable, RequestScopedTransient: true, UpstreamRetryAfter: 30 * time.Second,
	}
	// 啟用預算：Retry-After 很長的請求級降載不再直接回 503，交給預算控制等待。
	require.True(t, openAIOverloadRecoveryEligible(longShed))
	// 預算 0：維持舊判斷。
	require.False(t, openAIPoolRecoveryEligible(longShed))
}

func TestOpenAISelectionRecovery_BudgetAllowsMoreThanLegacyRounds(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()
	r, clock := newBudgetRecovery(60 * time.Second)
	lastErr := &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable, RequestScopedTransient: true, SameAccountRetryDelay: time.Millisecond}

	rounds := 0
	for rounds < maxOpenAIPoolRecoveryRounds+3 {
		failed := map[int64]struct{}{1: {}}
		if !r.next(c, failed, lastErr, nil) {
			break
		}
		rounds++
		clock.t = clock.t.Add(5 * time.Second)
	}
	require.Equal(t, maxOpenAIPoolRecoveryRounds+3, rounds, "預算內不受舊的 3 輪限制")
}

func TestOpenAISelectionRecovery_StopsWhenBudgetExhausted(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()
	r, clock := newBudgetRecovery(10 * time.Second)
	lastErr := &service.UpstreamFailoverError{StatusCode: http.StatusBadGateway, SameAccountRetryDelay: time.Millisecond}

	require.True(t, r.next(c, map[int64]struct{}{1: {}}, lastErr, nil))
	clock.t = clock.t.Add(11 * time.Second)
	failed := map[int64]struct{}{1: {}}
	require.False(t, r.next(c, failed, lastErr, nil), "預算用完才把錯誤交給使用者")
	require.Len(t, failed, 1)
}

func TestOpenAISelectionRecovery_BudgetStillRejectsNonTransient(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()
	r, _ := newBudgetRecovery(60 * time.Second)
	for _, lastErr := range []*service.UpstreamFailoverError{
		{StatusCode: http.StatusTooManyRequests},
		{StatusCode: http.StatusUnauthorized},
		{StatusCode: http.StatusBadRequest},
		{StatusCode: http.StatusBadGateway, Stage: service.GatewayFailureStageAccountAuth},
	} {
		require.False(t, r.next(c, map[int64]struct{}{1: {}}, lastErr, nil))
		require.False(t, r.extendSwitches(c, lastErr, nil))
	}
}

func TestOpenAISelectionRecovery_ExtendSwitchesWithinBudget(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	defer cancel()
	overload := &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable, RequestScopedTransient: true}

	legacy := openAISelectionRecovery{}
	require.False(t, legacy.extendSwitches(c, overload, nil), "預算為 0 時維持舊行為")

	r, clock := newBudgetRecovery(30 * time.Second)
	require.True(t, r.extendSwitches(c, overload, nil))
	clock.t = clock.t.Add(31 * time.Second)
	require.False(t, r.extendSwitches(c, overload, nil))

	capped, _ := newBudgetRecovery(time.Hour)
	for i := 0; i < maxOpenAISwitchExtensions; i++ {
		require.True(t, capped.extendSwitches(c, overload, nil))
	}
	require.False(t, capped.extendSwitches(c, overload, nil), "延長次數有硬上限")
}

func TestOpenAISelectionRecovery_ExtendSwitchesStopsWhenClientGone(t *testing.T) {
	c, cancel := newPoolRecoveryTestContext(t)
	r, _ := newBudgetRecovery(60 * time.Second)
	cancel()
	require.False(t, r.extendSwitches(c, &service.UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable}, nil))
}

func TestOpenAIPoolRecoveryBudgetDelay(t *testing.T) {
	require.Equal(t, 6*time.Second, openAIPoolRecoveryBudgetDelay(&service.UpstreamFailoverError{UpstreamRetryAfter: 6 * time.Second}, 1, time.Minute))
	require.Equal(t, maxOpenAIPoolRecoveryDelay, openAIPoolRecoveryBudgetDelay(&service.UpstreamFailoverError{UpstreamRetryAfter: time.Minute}, 1, time.Minute))
	require.Equal(t, 3*time.Second, openAIPoolRecoveryBudgetDelay(&service.UpstreamFailoverError{UpstreamRetryAfter: time.Minute}, 1, 3*time.Second), "不超過剩餘預算")
	require.Equal(t, time.Second, openAIPoolRecoveryBudgetDelay(&service.UpstreamFailoverError{SameAccountRetryDelay: time.Second}, 1, time.Minute))
	require.Equal(t, 2*openAIPoolRecoveryBaseDelay, openAIPoolRecoveryBudgetDelay(nil, 2, time.Minute))
}

func TestOpenAIUserSlotWaitTimeoutCoversRecoveryBudget(t *testing.T) {
	require.Equal(t, maxConcurrencyWait, (&OpenAIGatewayHandler{}).openAIUserSlotWaitTimeout())
	cfg := &config.Config{}
	cfg.Gateway.OpenAIOverloadRecoveryBudgetSeconds = 60
	require.Equal(t, maxConcurrencyWait+60*time.Second, (&OpenAIGatewayHandler{cfg: cfg}).openAIUserSlotWaitTimeout())
	r := newOpenAISelectionRecovery(cfg)
	require.Equal(t, 60*time.Second, r.budget)
}
