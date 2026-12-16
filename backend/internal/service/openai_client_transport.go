package service

import (
	"strings"

	"github.com/gin-gonic/gin"
)

// OpenAIClientTransport 表示客户端入站协议类型。
type OpenAIClientTransport string

const (
	OpenAIClientTransportUnknown OpenAIClientTransport = ""
	OpenAIClientTransportHTTP    OpenAIClientTransport = "http"
	OpenAIClientTransportWS      OpenAIClientTransport = "ws"
)

const openAIClientTransportContextKey = "openai_client_transport"

// SetOpenAIClientTransport 标记当前请求的客户端入站协议。
func SetOpenAIClientTransport(c *gin.Context, transport OpenAIClientTransport) {
	if c == nil {
		return
	}
	normalized := normalizeOpenAIClientTransport(transport)
	if normalized == OpenAIClientTransportUnknown {
		return
	}
	c.Set(openAIClientTransportContextKey, string(normalized))
}

// GetOpenAIClientTransport 读取当前请求的客户端入站协议。
func GetOpenAIClientTransport(c *gin.Context) OpenAIClientTransport {
	if c == nil {
		return OpenAIClientTransportUnknown
	}
	raw, ok := c.Get(openAIClientTransportContextKey)
	if !ok || raw == nil {
		return OpenAIClientTransportUnknown
	}

	switch v := raw.(type) {
	case OpenAIClientTransport:
		return normalizeOpenAIClientTransport(v)
	case string:
		return normalizeOpenAIClientTransport(OpenAIClientTransport(v))
	default:
		return OpenAIClientTransportUnknown
	}
}

func normalizeOpenAIClientTransport(transport OpenAIClientTransport) OpenAIClientTransport {
	switch strings.ToLower(strings.TrimSpace(string(transport))) {
	case string(OpenAIClientTransportHTTP), "http_sse", "sse":
		return OpenAIClientTransportHTTP
	case string(OpenAIClientTransportWS), "websocket":
		return OpenAIClientTransportWS
	default:
		return OpenAIClientTransportUnknown
	}
}

func resolveOpenAIWSDecisionByClientTransport(
	decision OpenAIWSProtocolDecision,
	clientTransport OpenAIClientTransport,
	allowHTTPIngressWSUpstream ...bool,
) OpenAIWSProtocolDecision {
	if clientTransport == OpenAIClientTransportHTTP {
		// 开启后 HTTP 入站可改走 WSv2 上游；仅限账号本身已判定 WSv2 的情况。
		if len(allowHTTPIngressWSUpstream) > 0 && allowHTTPIngressWSUpstream[0] &&
			decision.Transport == OpenAIUpstreamTransportResponsesWebsocketV2 {
			decision.Reason = openAIHTTPIngressWSUpstreamReasonPrefix + decision.Reason
			return decision
		}
		return openAIWSHTTPDecision("client_protocol_http")
	}
	return decision
}

// openAIHTTPIngressWSUpstreamReasonPrefix 标记由 HTTP 入站改走 WSv2 上游的决策，
// 便于在日志与 ops 中区分首次上游错误率。
const openAIHTTPIngressWSUpstreamReasonPrefix = "http_ingress_"

func isOpenAIHTTPIngressWSUpstreamDecision(decision OpenAIWSProtocolDecision) bool {
	return decision.Transport == OpenAIUpstreamTransportResponsesWebsocketV2 &&
		strings.HasPrefix(decision.Reason, openAIHTTPIngressWSUpstreamReasonPrefix)
}

func (s *OpenAIGatewayService) openAIHTTPIngressWSUpstreamEnabled(c *gin.Context) bool {
	if s == nil || s.cfg == nil || !s.cfg.Gateway.OpenAIWS.HTTPIngressWSUpstreamEnabled {
		return false
	}
	// compact 是一次性压缩请求，上游 WS 不提供该端点。
	return !isOpenAIResponsesCompactPath(c)
}
