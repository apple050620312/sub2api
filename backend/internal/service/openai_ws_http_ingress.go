package service

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// HTTP 入站改走 WSv2 上游时，客户端看不到 WebSocket，因此尚未输出任何内容前的
// 上游失败必须与 HTTP 上游一样交给 handler 换号或按期限重试，不能直接写回客户端。

// openAIWSLocalRecoveryReasons 是 Forward 的 WS 重试循环会自行恢复的错误，不转为换号。
var openAIWSLocalRecoveryReasons = map[string]struct{}{
	"previous_response_not_found": {},
	"invalid_encrypted_content":   {},
	"policy_violation":            {},
	"message_too_big":             {},
}

// openAIHTTPIngressWSStreamFailoverError 将未输出内容前的 error / response.failed 事件
// 按 HTTP SSE 路径的同一规则分类；不应换号时返回 nil，由原流程处理。
func (s *OpenAIGatewayService) openAIHTTPIngressWSStreamFailoverError(
	c *gin.Context,
	account *Account,
	eventType string,
	payload []byte,
	canonicalModel string,
	headers http.Header,
) *UpstreamFailoverError {
	if eventType == "error" {
		if reason, _ := classifyOpenAIWSErrorEvent(payload); isOpenAIWSLocalRecoveryReason(reason) {
			return nil
		}
	}
	message := extractOpenAISSEErrorMessage(payload)
	shouldFailover := false
	if eventType == "error" {
		shouldFailover = openAIStreamErrorEventShouldFailover(payload, message)
	} else {
		shouldFailover = openAIStreamFailedEventShouldFailover(payload, message)
	}
	if !shouldFailover {
		return nil
	}
	clearOpenAIWSPendingStreamHeaders(c)
	requestID := ""
	if headers != nil {
		requestID = strings.TrimSpace(headers.Get("x-request-id"))
	}
	return s.newOpenAIStreamFailoverErrorWithModel(c, account, false, requestID, payload, message, canonicalModel, headers)
}

// openAIHTTPIngressWSFailoverError 将 WS 重试循环耗尽后的建连或读写失败转为换号错误。
// 返回 nil 表示保持原有处理（已输出内容、客户端取消或需本地恢复的错误）。
func (s *OpenAIGatewayService) openAIHTTPIngressWSFailoverError(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	canonicalModel string,
	wsErr error,
) *UpstreamFailoverError {
	if wsErr == nil || account == nil {
		return nil
	}
	if c != nil && c.Writer != nil && c.Writer.Written() {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return nil
	}
	var fallbackErr *openAIWSFallbackError
	if !errors.As(wsErr, &fallbackErr) || fallbackErr == nil {
		return nil
	}
	if isOpenAIWSLocalRecoveryReason(strings.TrimPrefix(strings.TrimSpace(fallbackErr.Reason), "prewarm_")) {
		return nil
	}

	var dialErr *openAIWSDialError
	if errors.As(wsErr, &dialErr) && dialErr != nil && dialErr.StatusCode > 0 {
		status := dialErr.StatusCode
		message := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(dialErr.ResponseBody)))
		if message == "" {
			message = sanitizeUpstreamErrorMessage(strings.TrimSpace(dialErr.Error()))
		}
		switch {
		case status == http.StatusTooManyRequests:
			// 限流信号已在建连失败时写入账号状态。
			s.recordOpenAIHTTPIngressWSUpstreamError(c, account, status, message, "failover")
			clearOpenAIWSPendingStreamHeaders(c)
			return s.newOpenAIWSRateLimitFailoverError(account, dialErr.ResponseHeaders, dialErr.ResponseBody, message)
		case status >= http.StatusInternalServerError || status == http.StatusUnauthorized || status == http.StatusForbidden:
			shouldDisable := s.handleOpenAIAccountUpstreamError(ctx, account, status, dialErr.ResponseHeaders, dialErr.ResponseBody, canonicalModel)
			s.recordOpenAIHTTPIngressWSUpstreamError(c, account, status, message, "failover")
			clearOpenAIWSPendingStreamHeaders(c)
			return s.newOpenAIAccountFailoverError(account, status, dialErr.ResponseHeaders, dialErr.ResponseBody, message, shouldDisable, false)
		}
	}

	// 其余为连接、读写或握手层失败：沿用 HTTP 传输错误的换号与冷却规则。
	var failoverErr *UpstreamFailoverError
	if errors.As(s.handleOpenAIUpstreamTransportError(ctx, c, account, wsErr, false), &failoverErr) {
		clearOpenAIWSPendingStreamHeaders(c)
		return failoverErr
	}
	return nil
}

func isOpenAIWSLocalRecoveryReason(reason string) bool {
	_, ok := openAIWSLocalRecoveryReasons[reason]
	return ok
}

func (s *OpenAIGatewayService) recordOpenAIHTTPIngressWSUpstreamError(c *gin.Context, account *Account, status int, message, kind string) {
	setOpsUpstreamError(c, status, message, "")
	proxyID, proxyName := opsUpstreamWSProxyAttribution(account)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            proxyID,
		ProxyName:          proxyName,
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: status,
		Kind:               kind,
		Message:            message,
	})
}

// clearOpenAIWSPendingStreamHeaders 移除 WS 转发预先设置、尚未送出的 SSE 响应头，
// 让下一次尝试或最终错误响应使用正确的 Content-Type。
func clearOpenAIWSPendingStreamHeaders(c *gin.Context) {
	if c == nil || c.Writer == nil || c.Writer.Written() {
		return
	}
	header := c.Writer.Header()
	for _, key := range []string{"Content-Type", "Cache-Control", "Connection", "X-Accel-Buffering"} {
		header.Del(key)
	}
}
