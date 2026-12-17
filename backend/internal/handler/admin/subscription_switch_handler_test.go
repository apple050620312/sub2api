package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type subscriptionSwitcherStub struct {
	got       service.SubscriptionSwitchInput
	conflicts []service.SubscriptionPlatformConflict
	err       error
}

func (s *subscriptionSwitcherStub) Switch(_ context.Context, in service.SubscriptionSwitchInput) (*service.SubscriptionSwitchResult, error) {
	s.got = in
	if s.err != nil {
		return nil, s.err
	}
	return &service.SubscriptionSwitchResult{
		Subscription: &service.UserSubscription{ID: in.SubscriptionID, UserID: 5, GroupID: in.TargetGroupID},
		FromGroupID:  1,
		MovedAPIKeys: 2,
	}, nil
}

func (s *subscriptionSwitcherStub) ListPlatformConflicts(context.Context) ([]service.SubscriptionPlatformConflict, error) {
	return s.conflicts, nil
}

func TestSubscriptionSwitchGroup_ForwardsRequestAndReturnsMovedKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &subscriptionSwitcherStub{}
	h := NewSubscriptionHandler(nil).WithSwitchService(stub)
	router := gin.New()
	router.POST("/subscriptions/:id/switch-group", h.SwitchGroup)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/subscriptions/42/switch-group", strings.NewReader(`{"group_id":7,"notes":"upgrade"}`)))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, int64(42), stub.got.SubscriptionID)
	require.Equal(t, int64(7), stub.got.TargetGroupID)
	require.Equal(t, "upgrade", stub.got.Notes)
	var body struct {
		Data struct {
			ID           int64 `json:"id"`
			GroupID      int64 `json:"group_id"`
			MovedAPIKeys int64 `json:"moved_api_keys"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, int64(42), body.Data.ID)
	require.Equal(t, int64(7), body.Data.GroupID)
	require.Equal(t, int64(2), body.Data.MovedAPIKeys)
}

func TestSubscriptionSwitchGroup_RejectsMissingGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &subscriptionSwitcherStub{}
	h := NewSubscriptionHandler(nil).WithSwitchService(stub)
	router := gin.New()
	router.POST("/subscriptions/:id/switch-group", h.SwitchGroup)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/subscriptions/42/switch-group", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Zero(t, stub.got.SubscriptionID)
}

func TestSubscriptionSwitchGroup_MapsServiceErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &subscriptionSwitcherStub{err: service.ErrSubscriptionSwitchPlatformMismatch}
	h := NewSubscriptionHandler(nil).WithSwitchService(stub)
	router := gin.New()
	router.POST("/subscriptions/:id/switch-group", h.SwitchGroup)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/subscriptions/42/switch-group", strings.NewReader(`{"group_id":3}`)))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "SUBSCRIPTION_SWITCH_PLATFORM_MISMATCH")
}

func TestSubscriptionPlatformConflicts_ListsConflicts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &subscriptionSwitcherStub{conflicts: []service.SubscriptionPlatformConflict{{UserID: 5, UserEmail: "a@example.com", Platform: "openai"}}}
	h := NewSubscriptionHandler(nil).WithSwitchService(stub)
	router := gin.New()
	router.GET("/subscriptions/platform-conflicts", h.ListPlatformConflicts)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/subscriptions/platform-conflicts", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"user_email":"a@example.com"`)
}
