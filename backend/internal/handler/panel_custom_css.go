package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GetPanelCustomCSS serves the active stylesheet to all panel visitors.
func (h *SettingHandler) GetPanelCustomCSS(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	settings, err := h.settingService.GetPanelCustomCSS(c.Request.Context())
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if !settings.Enabled {
		c.Data(http.StatusOK, "text/css; charset=utf-8", nil)
		return
	}
	if fileID := c.Query("file"); fileID != "" {
		for _, file := range settings.Files {
			if file.ID == fileID && file.Enabled {
				c.Data(http.StatusOK, "text/css; charset=utf-8", []byte(file.CSS))
				return
			}
		}
		c.Status(http.StatusNotFound)
		return
	}
	var imports strings.Builder
	for _, file := range settings.Files {
		if file.Enabled {
			// A relative URL preserves installations with a custom API prefix.
			fmt.Fprintf(&imports, "@import url(\"?file=%s\");\n", url.QueryEscape(file.ID))
		}
	}
	c.Data(http.StatusOK, "text/css; charset=utf-8", []byte(imports.String()))
}

func (h *ServiceCenterHandler) GetAdminPanelCustomCSS(c *gin.Context) {
	settings, err := h.settings.GetPanelCustomCSS(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}

func (h *ServiceCenterHandler) UpdateAdminPanelCustomCSS(c *gin.Context) {
	var request struct {
		Enabled *bool                         `json:"enabled" binding:"required"`
		CSS     *string                       `json:"css"`
		Files   *[]service.PanelCustomCSSFile `json:"files"`
	}
	// JSON escaping can expand the encoded stylesheet beyond its UTF-8 size.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8*1024*1024)
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BadRequest(c, "CSS 配置格式无效或请求过大")
		return
	}
	if (request.CSS == nil) == (request.Files == nil) {
		response.BadRequest(c, "请提供 CSS 文件列表")
		return
	}
	settings := service.PanelCustomCSS{Enabled: *request.Enabled}
	if request.Files != nil {
		settings.Files = *request.Files
	} else {
		settings.CSS = *request.CSS
	}
	if err := h.settings.UpdatePanelCustomCSS(c.Request.Context(), settings); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	saved, err := h.settings.GetPanelCustomCSS(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, saved)
}
