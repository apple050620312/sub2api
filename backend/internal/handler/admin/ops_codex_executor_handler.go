package admin

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// GetCodexExecutorOverview 回傳 Codex Executor 設定、能力與首次／最終結果統計。
// GET /api/v1/admin/ops/codex-executor
func (h *OpsHandler) GetCodexExecutorOverview(c *gin.Context) {
	if h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Ops service not available")
		return
	}
	response.Success(c, h.opsService.GetCodexExecutorOverview())
}
