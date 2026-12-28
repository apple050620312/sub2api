package handler

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// noteDynamic5hPoolExhaustion 把“没有可用账号”的 OpenAI 请求告诉号池压力判断，
// 同一个请求只记一次（重试与多次标记不重复计算）。其他平台没有账号时不影响号池。
func noteDynamic5hPoolExhaustion(c *gin.Context) {
	if isOpsRoutingCapacityLimited(c) {
		return
	}
	path := ""
	if c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	apiKey := getOpsAPIKey(c)
	platform := guessPlatformFromPath(path)
	if c.Request != nil {
		platform = resolveOpsPlatform(c.Request.Context(), apiKey, platform)
	}
	if platform != service.PlatformOpenAI {
		return
	}
	var userID int64
	if apiKey != nil {
		userID = apiKey.UserID
	}
	service.NoteDynamic5hPoolExhausted(time.Now(), userID)
}
