package handler

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func (h *UsageHandler) GetUserUsageRanking(c *gin.Context) {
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
	ranking, err := h.usageService.GetUserUsageRanking(c.Request.Context(), timezone.NowInUserLocation(c.Query("timezone")), page)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, ranking)
}
