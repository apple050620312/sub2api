//go:build unit

package handler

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
	repo := &panelCSSSettingsRepo{}
	settings := service.NewSettingService(repo, nil)
	admin := &ServiceCenterHandler{settings: settings}
	public := &SettingHandler{settingService: settings}
	router := gin.New()
	router.PUT("/admin/css", admin.UpdateAdminPanelCustomCSS)
	router.GET("/css", public.GetPanelCustomCSS)
	initial, err := settings.GetPanelCustomCSS(context.Background())
	require.NoError(t, err)
	require.False(t, initial.Enabled)
	require.Len(t, initial.Files, 1)
	require.Equal(t, "builtin-design", initial.Files[0].ID)
	require.False(t, initial.Files[0].Enabled)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		return recorder
	}
	require.Equal(t, http.StatusOK, request(http.MethodPut, "/admin/css", `{"enabled":true,"css":".card { color: red }"}`).Code)
	published := request(http.MethodGet, "/css", "")
	require.Equal(t, http.StatusOK, published.Code)
	require.Equal(t, "@import url(\"?file=legacy\");\n", published.Body.String())
	require.Equal(t, ".card { color: red }", request(http.MethodGet, "/css?file=legacy", "").Body.String())
	require.Equal(t, "text/css; charset=utf-8", published.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", published.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "no-store", published.Header().Get("Cache-Control"))

	require.Equal(t, http.StatusOK, request(http.MethodPut, "/admin/css", `{"enabled":false,"css":".card { color: red }"}`).Code)
	require.Empty(t, request(http.MethodGet, "/css", "").Body.String())
	require.Equal(t, http.StatusBadRequest, request(http.MethodPut, "/admin/css", `{"enabled":true}`).Code)
	require.Equal(t, http.StatusBadRequest, request(http.MethodPut, "/admin/css", `{"enabled":true,"css":"`+strings.Repeat("x", service.MaxPanelCustomCSSBytes+1)+`"}`).Code)
}

func TestPanelCustomCSSFileOrderAndLegacyMigration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &panelCSSSettingsRepo{value: `{"enabled":true,"css":".old { color: blue }"}`}
	settings := service.NewSettingService(repo, nil)
	legacy, err := settings.GetPanelCustomCSS(context.Background())
	require.NoError(t, err)
	require.True(t, legacy.Enabled)
	require.Len(t, legacy.Files, 2)
	require.Equal(t, service.PanelCustomCSSFile{ID: "legacy", Name: "原有样式.css", Enabled: true, CSS: ".old { color: blue }"}, legacy.Files[0])
	require.Equal(t, "builtin-design", legacy.Files[1].ID)
	require.False(t, legacy.Files[1].Enabled)
	require.Contains(t, legacy.Files[1].CSS, "html.dark")

	admin := &ServiceCenterHandler{settings: settings}
	public := &SettingHandler{settingService: settings}
	router := gin.New()
	router.PUT("/admin/css", admin.UpdateAdminPanelCustomCSS)
	router.GET("/css", public.GetPanelCustomCSS)
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		payload, marshalErr := json.Marshal(body)
		require.NoError(t, marshalErr)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(string(payload))))
		return recorder
	}
	files := []service.PanelCustomCSSFile{
		{ID: "base", Name: "base.css", Enabled: true, CSS: `@import url("https://example.com/font.css"); .card { color: blue }`},
		{ID: "disabled", Name: "disabled.css", Enabled: false, CSS: ".card { color: green }"},
		{ID: "theme", Name: "theme.css", Enabled: true, CSS: ".card { color: red }"},
	}
	require.Equal(t, http.StatusOK, request(http.MethodPut, "/admin/css", service.PanelCustomCSS{Enabled: true, Files: files}).Code)
	require.Equal(t, "@import url(\"?file=base\");\n@import url(\"?file=theme\");\n", request(http.MethodGet, "/css", nil).Body.String())
	require.Equal(t, files[0].CSS, request(http.MethodGet, "/css?file=base", nil).Body.String())
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, "/css?file=disabled", nil).Code)
	files[0], files[2] = files[2], files[0]
	require.Equal(t, http.StatusOK, request(http.MethodPut, "/admin/css", service.PanelCustomCSS{Enabled: true, Files: files}).Code)
	require.Equal(t, "@import url(\"?file=theme\");\n@import url(\"?file=base\");\n", request(http.MethodGet, "/css", nil).Body.String())
	files[1].ID = files[0].ID
	require.Equal(t, http.StatusBadRequest, request(http.MethodPut, "/admin/css", service.PanelCustomCSS{Enabled: true, Files: files}).Code)
	require.Equal(t, http.StatusOK, request(http.MethodPut, "/admin/css", service.PanelCustomCSS{Enabled: true, Files: []service.PanelCustomCSSFile{}}).Code)
	stored, err := settings.GetPanelCustomCSS(context.Background())
	require.NoError(t, err)
	require.Empty(t, stored.Files, "removing the built-in file must persist")
}
