package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWeeklyUsageRankingRequiresAuthenticationAndValidPage(t *testing.T) {
	for _, tc := range []struct {
		name          string
		path          string
		authenticated bool
		status        int
	}{
		{"unauthenticated", "/user/weekly-usage-ranking", false, http.StatusUnauthorized},
		{"zero page", "/user/weekly-usage-ranking?page=0", true, http.StatusBadRequest},
		{"invalid page", "/user/weekly-usage-ranking?page=abc", true, http.StatusBadRequest},
		{"too large page", "/user/weekly-usage-ranking?page=1000001", true, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			router := gin.New()
			if tc.authenticated {
				router.Use(func(c *gin.Context) {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
					c.Next()
				})
			}
			router.GET("/user/weekly-usage-ranking", (&ServiceCenterHandler{}).WeeklyUsageRanking)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			require.Equal(t, tc.status, rec.Code)
		})
	}
}
