package handler

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// WeeklyUsageRanking 返回有效订阅的本周已用额度排行，只含用户名称、分组与已用额度。
func (h *ServiceCenterHandler) WeeklyUsageRanking(c *gin.Context) {
	if _, ok := middleware2.GetAuthSubjectFromContext(c); !ok {
		response.Unauthorized(c, "用户尚未登录")
		return
	}
	page := 1
	if raw := c.Query("page"); raw != "" {
		var err error
		page, err = strconv.Atoi(raw)
		if err != nil || page < 1 || page > 1_000_000 {
			response.BadRequest(c, "页码无效")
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
