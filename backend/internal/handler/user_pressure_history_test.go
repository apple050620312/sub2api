package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGetDynamic5hPressureHistoryRejectsBadRange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &UserHandler{}
	for _, query := range []string{
		"",
		"start=yesterday&end=2026-12-21T00:00:00Z",
		"start=2026-12-21T00:00:00Z&end=2026-12-20T00:00:00Z",
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/user/5h-pressure/history?"+query, nil)
		h.GetDynamic5hPressureHistory(c)
		require.Equal(t, http.StatusBadRequest, w.Code, query)
	}
}

func TestGetDynamic5hPressureHistoryUnavailableWithoutService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &UserHandler{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/user/5h-pressure/history?start=2026-12-20T00:00:00Z&end=2026-12-21T00:00:00Z", nil)
	h.GetDynamic5hPressureHistory(c)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}
