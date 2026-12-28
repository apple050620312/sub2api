package handler

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// WeeklyUsageRanking 回傳有效訂閱的本週已用額度排行，只含使用者名稱、分組與已用額度。
func (h *ServiceCenterHandler) WeeklyUsageRanking(c *gin.Context) {
	if _, ok := middleware2.GetAuthSubjectFromContext(c); !ok {
		response.Unauthorized(c, "使用者尚未登入")
		return
	}
	page := 1
	if raw := c.Query("page"); raw != "" {
		var err error
		page, err = strconv.Atoi(raw)
		if err != nil || page < 1 || page > 1_000_000 {
			response.BadRequest(c, "頁碼無效")
			return
		}
	}
	ranking, err := h.service.WeeklyUsageRanking(c.Request.Context(), page)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, ranking)
}
