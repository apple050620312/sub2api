package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type rankingRepoStub struct {
	service.UsageLogRepository
	items      []usagestats.UserUsageRankingItem
	err        error
	start, end time.Time
	limit      int
	offset     int
	called     bool
}

func (s *rankingRepoStub) GetUserUsageRanking(_ context.Context, start, end time.Time, limit, offset int) ([]usagestats.UserUsageRankingItem, error) {
	s.called, s.start, s.end, s.limit, s.offset = true, start, end, limit, offset
	return s.items, s.err
}

func rankingTestRouter(repo *rankingRepoStub, authenticated bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if authenticated {
		router.Use(func(c *gin.Context) {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
			c.Next()
		})
	}
	h := NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, nil, nil, nil)
	router.GET("/user/usage-ranking", h.GetUserUsageRanking)
	return router
}

func TestUserUsageRankingRequiresAuthenticationAndValidPage(t *testing.T) {
	for _, tc := range []struct {
		name          string
		path          string
		authenticated bool
		status        int
	}{
		{"unauthenticated", "/user/usage-ranking", false, http.StatusUnauthorized},
		{"zero page", "/user/usage-ranking?page=0", true, http.StatusBadRequest},
		{"invalid page", "/user/usage-ranking?page=abc", true, http.StatusBadRequest},
		{"too large page", "/user/usage-ranking?page=1000001", true, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &rankingRepoStub{}
			rec := httptest.NewRecorder()
			rankingTestRouter(repo, tc.authenticated).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			require.Equal(t, tc.status, rec.Code)
			require.False(t, repo.called)
		})
	}
}

func TestUserUsageRankingReturnsNamesWithoutEmails(t *testing.T) {
	repo := &rankingRepoStub{items: make([]usagestats.UserUsageRankingItem, 51)}
	repo.items[0] = usagestats.UserUsageRankingItem{Username: "  使用者甲  ", ActualCost: 12.34567891}
	repo.items[1] = usagestats.UserUsageRankingItem{Username: "private@example.com", ActualCost: 2}
	before := time.Now().UTC()
	rec := httptest.NewRecorder()
	rankingTestRouter(repo, true).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/user/usage-ranking?page=2", nil))
	after := time.Now().UTC()
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, repo.called)
	require.Equal(t, 51, repo.limit)
	require.Equal(t, 50, repo.offset)
	require.NotContains(t, rec.Body.String(), "private@example.com")
	require.NotContains(t, rec.Body.String(), `"email"`)
	require.NotContains(t, rec.Body.String(), `"user_id"`)

	var result struct {
		Data service.UserUsageRankingResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.False(t, result.Data.UpdatedAt.Before(before))
	require.False(t, result.Data.UpdatedAt.After(after))
	require.Equal(t, 2, result.Data.Page)
	require.True(t, result.Data.HasMore)
	require.Len(t, result.Data.Items, 50)
	require.Equal(t, usagestats.UserUsageRankingItem{Rank: 51, Username: "使用者甲", ActualCost: 12.34567891}, result.Data.Items[0])
	require.Equal(t, usagestats.UserUsageRankingItem{Rank: 52, ActualCost: 2}, result.Data.Items[1])
}

func TestUserUsageRankingUsesRequestTimezone(t *testing.T) {
	for _, tc := range []struct {
		name     string
		query    string
		location string
	}{
		{name: "UTC", query: "?timezone=UTC", location: "UTC"},
		{name: "Taipei", query: "?timezone=Asia%2FTaipei", location: "Asia/Taipei"},
		{name: "New York", query: "?timezone=America%2FNew_York", location: "America/New_York"},
		{name: "missing", location: timezone.Location().String()},
		{name: "invalid", query: "?timezone=invalid", location: timezone.Location().String()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.location)
			require.NoError(t, err)
			repo := &rankingRepoStub{}
			rec := httptest.NewRecorder()
			rankingTestRouter(repo, true).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/user/usage-ranking"+tc.query, nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var result struct {
				Data service.UserUsageRankingResponse `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
			now := result.Data.UpdatedAt.In(loc)
			today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
			require.True(t, repo.start.Equal(time.Date(now.Year(), now.Month(), now.Day()-6, 0, 0, 0, 0, loc)))
			require.True(t, repo.end.Equal(today.AddDate(0, 0, 1)))
		})
	}
}

func TestUserUsageRankingEmptyAndDatabaseFailure(t *testing.T) {
	repo := &rankingRepoStub{}
	router := rankingTestRouter(repo, true)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/user/usage-ranking", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"items":[]`)
	require.Contains(t, rec.Body.String(), `"has_more":false`)

	repo.err = errors.New("database failure")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/user/usage-ranking", nil))
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
