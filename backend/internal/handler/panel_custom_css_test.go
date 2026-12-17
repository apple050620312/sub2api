//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type panelCSSSettingsRepo struct {
	service.SettingRepository
	value string
}

func (r *panelCSSSettingsRepo) GetValue(_ context.Context, _ string) (string, error) {
	if r.value == "" {
		return "", service.ErrSettingNotFound
	}
	return r.value, nil
}

func (r *panelCSSSettingsRepo) Set(_ context.Context, _, value string) error {
	r.value = value
	return nil
}

func TestPanelCustomCSSPublishAndDisable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := service.NewSettingService(&panelCSSSettingsRepo{}, nil)
	admin := &ServiceCenterHandler{settings: settings}
	public := &SettingHandler{settingService: settings}
	router := gin.New()
	router.PUT("/admin/css", admin.UpdateAdminPanelCustomCSS)
	router.GET("/css", public.GetPanelCustomCSS)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		return recorder
	}
	require.Equal(t, http.StatusOK, request(http.MethodPut, "/admin/css", `{"enabled":true,"css":".card { color: red }"}`).Code)
	published := request(http.MethodGet, "/css", "")
	require.Equal(t, http.StatusOK, published.Code)
	require.Equal(t, ".card { color: red }", published.Body.String())
	require.Equal(t, "text/css; charset=utf-8", published.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", published.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "no-store", published.Header().Get("Cache-Control"))

	require.Equal(t, http.StatusOK, request(http.MethodPut, "/admin/css", `{"enabled":false,"css":".card { color: red }"}`).Code)
	require.Empty(t, request(http.MethodGet, "/css", "").Body.String())
	require.Equal(t, http.StatusBadRequest, request(http.MethodPut, "/admin/css", `{"enabled":true}`).Code)
	require.Equal(t, http.StatusBadRequest, request(http.MethodPut, "/admin/css", `{"enabled":true,"css":"`+strings.Repeat("x", service.MaxPanelCustomCSSBytes+1)+`"}`).Code)
}
