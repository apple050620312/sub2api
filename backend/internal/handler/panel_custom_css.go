package handler

import (
	"net/http"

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
		settings.CSS = ""
	}
	c.Data(http.StatusOK, "text/css; charset=utf-8", []byte(settings.CSS))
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
		Enabled *bool   `json:"enabled" binding:"required"`
		CSS     *string `json:"css" binding:"required"`
	}
	// JSON escaping can expand the encoded stylesheet beyond its UTF-8 size.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*1024*1024)
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BadRequest(c, "CSS 配置格式无效或请求过大")
		return
	}
	settings := service.PanelCustomCSS{Enabled: *request.Enabled, CSS: *request.CSS}
	if err := h.settings.UpdatePanelCustomCSS(c.Request.Context(), settings); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}
