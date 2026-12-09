package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

// gin context keys（可觀測性）。
const (
	OpsCodexExecutorKey       = "codex_executor"
	OpsCodexExecutorReasonKey = "codex_executor_reason"
)

// Forward 是 /v1/responses、/responses、/backend-api/codex/responses 及 compact 別名的
// 單帳號轉發入口。它在任何 Native 專屬請求轉換之前決定 Codex Executor：
//
//   - cliproxyapi：交給 CLIProxyAPI 原始 CodexExecutor（forwardOpenAIViaCodexExecutor）。
//   - native：沿用原有管線 forwardResponsesNative（行為不變）。
//
// 每次呼叫視為一次「上游嘗試」，結果記入 executor 指標以區分首次與最終結果。
func (s *OpenAIGatewayService) Forward(ctx context.Context, c *gin.Context, account *Account, body []byte) (*OpenAIForwardResult, error) {
	if !IsCodexExecutorEligibleAccount(account) {
		// OpenAI API Key、Grok、國產供應商等帳號不參與 executor 選擇，也不計入 executor 指標。
		return s.forwardResponsesNative(ctx, c, account, body)
	}
	decision := s.ResolveCodexExecutor(account)
	kind, reason := decision.Kind, decision.Reason
	if kind == CodexExecutorKindCLIProxyAPI && GetOpenAIClientTransport(c) == OpenAIClientTransportWS {
		// Phase 1：WebSocket 入站維持 Native 路徑（文件定義），不默默切換 executor。
		kind, reason = CodexExecutorKindNative, "ws_client_transport_not_supported"
	}
	var executor CodexExecutor
	if kind == CodexExecutorKindCLIProxyAPI {
		executor = s.getCodexExecutorRegistry().cliproxyapi
		if executor == nil {
			kind, reason = CodexExecutorKindNative, "cliproxyapi_unavailable"
		}
	}
	if c != nil {
		c.Set(OpsCodexExecutorKey, string(kind))
		c.Set(OpsCodexExecutorReasonKey, reason)
	}
	attempt := beginCodexExecutorAttempt(c, account, kind, isOpenAIResponsesCompactPath(c))
	var (
		result *OpenAIForwardResult
		err    error
	)
	if kind == CodexExecutorKindCLIProxyAPI {
		result, err = s.forwardOpenAIViaCodexExecutor(ctx, c, account, body, executor)
	} else {
		result, err = s.forwardResponsesNative(ctx, c, account, body)
	}
	attempt.finish(c, result, err)
	return result, err
}

// forwardOpenAIViaCodexExecutor 以可替換 executor 執行。
//
// 分流位置早於所有 Native 專屬轉換（Codex OAuth transform、client_metadata／
// 指紋收斂、帳號身分改寫、namespace／工具名改寫、Native Session 處理），
// 只保留 Sub2API 共用業務處理：codex_cli_only 限制、圖片權限與計費、
// 模型映射、Fast Policy、Token 取得。上游協議處理全部交給 executor。
func (s *OpenAIGatewayService) forwardOpenAIViaCodexExecutor(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	executor CodexExecutor,
) (*OpenAIForwardResult, error) {
	beginUpstreamResponseModelObservation(c)
	ClearActualOpenAIUpstreamEndpoint(c)
	clearOpenAIResponsesClientToolMapping(c)
	clearOpenAIResponsesNamespaceNames(c)
	setCodexToolNameReverse(c, nil)
	startTime := time.Now()
	if _, err := s.prepareCodexAccountIdentitySource(ctx, c, account); err != nil {
		return nil, err
	}

	// 1. 共用業務：codex_cli_only 客戶端限制。
	restrictionResult := s.detectCodexClientRestriction(c, account, body)
	logCodexCLIOnlyDetection(ctx, c, account, getAPIKeyIDFromContext(c), restrictionResult, body)
	if restrictionResult.Enabled && !restrictionResult.Matched {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{
			"type":    "forbidden_error",
			"message": CodexClientRestrictionMessage(restrictionResult),
		}})
		return nil, errors.New("codex_cli_only restriction: only codex official clients are allowed")
	}

	compact := isOpenAIResponsesCompactPath(c)
	requestedModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	reqStream := gjson.GetBytes(body, "stream").Bool() && !compact

	// 2. 共用業務：圖片生成權限（分組）與計費設定。
	canonicalImageIntentBody := body
	imageIntent := resolveOpenAIImageIntentHint(c, requestedModel, canonicalImageIntentBody, IsImageGenerationIntent)
	apiKey := getAPIKeyFromContext(c)
	if imageIntent && !GroupAllowsImageGeneration(apiKeyGroup(apiKey)) {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{
			"type": "permission_error", "message": ImageGenerationPermissionMessage(),
		}})
		return nil, errors.New("image generation disabled for group")
	}

	// 3. 共用業務：帳號模型映射（含 compact 映射與 compact fallback 模型）。
	billingModel, upstreamModel := resolveOpenAIForwardMappedModels(account, requestedModel, compact)
	if compact {
		if compactModel := s.resolveOpenAICompactFallbackModel(account, requestedModel); compactModel != "" {
			upstreamModel = compactModel
		}
	}
	if upstreamModel == "" {
		upstreamModel = billingModel
	}
	if upstreamModel != "" && upstreamModel != requestedModel {
		mapped, setErr := sjson.SetBytes(body, "model", upstreamModel)
		if setErr != nil {
			return nil, fmt.Errorf("apply codex executor model mapping: %w", setErr)
		}
		body = mapped
	}

	// 共用業務：映射後的模型可能是圖片模型，需重新判定分組圖片權限（與 Native 一致）。
	if !imageIntent && (IsImageGenerationIntent(openAIResponsesEndpoint, billingModel, nil) || isOpenAIImageGenerationModel(upstreamModel)) {
		imageIntent = true
		SetOpenAIImageIntentHint(c, true)
	}
	if imageIntent && !GroupAllowsImageGeneration(apiKeyGroup(apiKey)) {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{
			"type": "permission_error", "message": ImageGenerationPermissionMessage(),
		}})
		return nil, errors.New("image generation disabled for group")
	}
	// 共用業務：帳號級 Codex 圖片工具策略（block 時移除客戶端 image_generation 工具）。
	isCodexClient := openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator"))
	if isCodexClient && account.CodexImageGenerationExplicitToolPolicy() == codexImageGenerationExplicitToolPolicyStrip {
		stripped, changed, stripErr := stripOpenAIImageGenerationToolsFromRawPayload(body)
		if stripErr != nil {
			return nil, stripErr
		}
		if changed {
			body = stripped
			imageIntent = IsImageGenerationIntent(openAIResponsesEndpoint, billingModel, body)
		}
	}

	// 4. 共用業務：Fast Policy（service_tier 過濾／封鎖）。
	updatedBody, policyErr := s.applyOpenAIFastPolicyToBody(ctx, account, upstreamModel, body)
	if policyErr != nil {
		var blocked *OpenAIFastBlockedError
		if errors.As(policyErr, &blocked) {
			writeOpenAIFastPolicyBlockedResponse(c, blocked)
		}
		return nil, policyErr
	}
	body = updatedBody

	imageBillingModel, imageSizeTier, imageInputSize := "", "", ""
	if imageIntent {
		imageCfg, imageCfgErr := resolveOpenAIResponsesImageBillingConfigDetailedFromBody(body, billingModel)
		if imageCfgErr != nil {
			setOpsUpstreamError(c, http.StatusBadRequest, imageCfgErr.Error(), "")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
				"type": "invalid_request_error", "message": imageCfgErr.Error(), "param": "size",
			}})
			return nil, imageCfgErr
		}
		imageBillingModel, imageSizeTier, imageInputSize = imageCfg.Model, imageCfg.SizeTier, imageCfg.InputSize
	}
	reasoningEffort := extractOpenAIReasoningEffortFromBody(body, upstreamModel, billingModel, requestedModel)

	// 5. OAuth 憑證：一律取自 Sub2API Token Provider（含既有自動刷新）。
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	requestPath := ""
	if c != nil && c.Request != nil && c.Request.URL != nil {
		requestPath = c.Request.URL.Path
	}
	// 6. 共用業務：跨租戶隔離（與 Native 相同的 API Key × 帳號命名空間）。
	clientHeaders, body, err := s.isolateCodexExecutorRequest(c, account, body)
	if err != nil {
		return nil, err
	}
	requestID, _ := ctx.Value(ctxkey.RequestID).(string)
	SetOpsUpstreamModel(c, upstreamModel)
	SetActualOpenAIUpstreamEndpoint(c, openAIResponsesUpstreamEndpoint)

	logger.FromContext(ctx).Info("openai.codex_executor_dispatch",
		zap.String("executor", string(executor.Kind())),
		zap.Int64("account_id", account.ID),
		zap.String("model", upstreamModel),
		zap.Bool("stream", reqStream),
		zap.Bool("compact", compact),
	)

	// 與 Native HTTPUpstream 相同的取消語意：與客戶端取消解耦以完成計費，
	// 但客戶端取消後啟動排空時限，逾時即關閉上游連線（不會無限等待慢上游）。
	detachedCtx, releaseDetached := detachUpstreamContext(ctx)
	defer releaseDetached()
	upstreamCtx, cancelAttempt := pkghttputil.NewUpstreamAttemptContext(detachedCtx, s.codexExecutorDrainTimeout())
	defer cancelAttempt()
	upstreamStart := time.Now()
	resp, err := executor.Execute(upstreamCtx, &CodexExecutionRequest{
		Account:        account,
		AccessToken:    token,
		ProxyURL:       proxyURL,
		Model:          upstreamModel,
		RequestedModel: requestedModel,
		Payload:        body,
		Stream:         reqStream,
		Compact:        compact,
		ClientHeaders:  clientHeaders,
		RequestID:      requestID,
		RequestPath:    requestPath,
		CodexClient:    isCodexClient,
	})
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(upstreamStart).Milliseconds())
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Transport-level failure（Proxy／DNS／TCP／TLS）：與 Native 相同，轉成 failover。
		return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, err, true)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(respBody))
		// 錯誤分類、冷卻、暫停調度與 failover 決策沿用 Sub2API Native 一般 OAuth 路徑
		// （非 passthrough 的「原樣代理」語意），兩個 executor 共用同一套帳號健康判定。
		upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
		if s.shouldFailoverOpenAIUpstreamResponse(account, resp.StatusCode, upstreamMsg, respBody) {
			upstreamDetail := ""
			if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
				maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
				if maxBytes <= 0 {
					maxBytes = 2048
				}
				upstreamDetail = truncateString(string(respBody), maxBytes)
			}
			appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
				ProxyID:            opsUpstreamProxyID(account),
				ProxyName:          opsUpstreamProxyName(account),
				Platform:           account.Platform,
				AccountID:          account.ID,
				AccountName:        account.Name,
				UpstreamStatusCode: resp.StatusCode,
				UpstreamRequestID:  resp.Header.Get("x-request-id"),
				Kind:               "failover",
				Message:            upstreamMsg,
				Detail:             upstreamDetail,
			})
			shouldDisable := s.handleFailoverSideEffects(ctx, resp, account, respBody, upstreamModel)
			return nil, s.newOpenAIAccountFailoverError(
				account,
				resp.StatusCode,
				resp.Header,
				respBody,
				upstreamMsg,
				shouldDisable,
				!shouldDisable && account.IsPoolMode() && (account.IsPoolModeRetryableStatus(resp.StatusCode) || isOpenAITransientProcessingError(resp.StatusCode, upstreamMsg, respBody)),
			)
		}
		return s.handleErrorResponse(ctx, resp, c, account, body, resolveOpenAIErrorSchedulingModel(billingModel, upstreamModel))
	}

	if extractOpenAICodexTurnState(resp.Header) != "" {
		s.noteOpenAICodexTurnStateProvenance(c, account)
	}

	mappedModel := ""
	if upstreamModel != billingModel {
		mappedModel = upstreamModel
	}
	var (
		usage            *OpenAIUsage
		firstTokenMs     *int
		responseID       string
		imageCount       int
		imageOutputSizes []string
	)
	if reqStream {
		result, handleErr := s.handleStreamingResponsePassthrough(ctx, resp, c, account, startTime, billingModel, mappedModel)
		if handleErr != nil {
			return nil, handleErr
		}
		usage, firstTokenMs, responseID = result.usage, result.firstTokenMs, strings.TrimSpace(result.responseID)
		imageCount, imageOutputSizes = result.imageCount, result.imageOutputSizes
	} else {
		result, handleErr := s.handleNonStreamingResponsePassthrough(ctx, resp, c, account, billingModel, mappedModel)
		if handleErr != nil {
			return nil, handleErr
		}
		usage, responseID = result.usage, strings.TrimSpace(result.responseID)
		imageCount, imageOutputSizes = result.imageCount, result.imageOutputSizes
	}

	s.bindHTTPResponseAccount(ctx, c, account, responseID)
	if !account.IsShadow() {
		if snapshot := ParseCodexRateLimitHeaders(resp.Header); snapshot != nil {
			s.updateCodexUsageSnapshot(ctx, account.ID, snapshot)
		}
	} else if account.ParentAccountID != nil {
		notifyOpenAIAutoReset(*account.ParentAccountID)
	}
	if usage == nil {
		usage = &OpenAIUsage{}
	}
	serviceTier := extractOpenAIServiceTierFromBody(body)
	forwardResult := &OpenAIForwardResult{
		RequestID:                     resp.Header.Get("x-request-id"),
		UpstreamHeaders:               resp.Header,
		ResponseID:                    responseID,
		Usage:                         *usage,
		Model:                         billingModel,
		UpstreamModel:                 mappedModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
		ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, serviceTier),
		ReasoningEffort:               reasoningEffort,
		Stream:                        reqStream,
		Duration:                      time.Since(startTime),
		FirstTokenMs:                  firstTokenMs,
	}
	if imageCount > 0 {
		forwardResult.ImageCount = imageCount
		forwardResult.ImageSize = imageSizeTier
		forwardResult.ImageInputSize = imageInputSize
		forwardResult.ImageOutputSizes = imageOutputSizes
		forwardResult.BillingModel = imageBillingModel
	}
	return forwardResult, nil
}

// codexExecutorDrainTimeout 與 repository HTTPUpstream 的排空時限一致。
func (s *OpenAIGatewayService) codexExecutorDrainTimeout() time.Duration {
	if s != nil && s.cfg != nil && s.cfg.Gateway.StreamDataIntervalTimeout > 0 {
		return time.Duration(s.cfg.Gateway.StreamDataIntervalTimeout) * time.Second
	}
	return pkghttputil.DefaultUpstreamDrainTimeout
}

// codexExecutorForwardedHeaderPrefixes／codexExecutorForwardedHeaders 是交給可替換
// executor 的下游 Header 白名單：只包含客戶端身分與 Codex 協議語意，不含任何憑證。
var codexExecutorForwardedHeaderPrefixes = []string{"x-codex-", "x-openai-"}

var codexExecutorForwardedHeaders = map[string]struct{}{
	"user-agent":          {},
	"originator":          {},
	"version":             {},
	"openai-beta":         {},
	"session_id":          {},
	"session-id":          {},
	"conversation_id":     {},
	"conversation-id":     {},
	"thread_id":           {},
	"thread-id":           {},
	"x-client-request-id": {},
}

// codexExecutorSessionHeaders 以 API Key × 帳號命名空間隔離（與 Native 的
// isolateOpenAIUpstreamSessionID 一致），避免共用上游帳號的不同使用者會話碰撞。
// 連字號形式（session-id、thread-id 等）由 applyCodexAccountIdentityHeaders 統一 scoping。
var codexExecutorSessionHeaders = []string{"session_id", "conversation_id"}

// isolateCodexExecutorRequest 套用 Sub2API 共用的跨租戶隔離，不做任何 Native 執行層
// 專屬的協議改寫：
//   - Header 白名單（移除 Authorization／Cookie／API Key 等下游憑證）。
//   - x-codex-turn-state 跨帳號回帶守衛。
//   - session_id／conversation_id 以 API Key × 帳號命名空間雜湊。
//   - thread／window／installation／request id 與 turn metadata 帳號 scoping。
//   - 請求體 client_metadata 身分欄位與 prompt_cache_key 帳號 scoping。
func (s *OpenAIGatewayService) isolateCodexExecutorRequest(c *gin.Context, account *Account, body []byte) (http.Header, []byte, error) {
	headers := make(http.Header)
	if c != nil && c.Request != nil {
		for key, values := range c.Request.Header {
			lower := strings.ToLower(key)
			_, allowed := codexExecutorForwardedHeaders[lower]
			if !allowed {
				for _, prefix := range codexExecutorForwardedHeaderPrefixes {
					if strings.HasPrefix(lower, prefix) {
						allowed = true
						break
					}
				}
			}
			if allowed {
				headers[key] = append([]string(nil), values...)
			}
		}
	}
	s.guardOpenAICodexTurnStateEcho(c, account, headers)
	apiKeyID := getAPIKeyIDFromContext(c)
	identity := codexAccountIdentitySource(c, account)
	for _, name := range codexExecutorSessionHeaders {
		for key, values := range headers {
			if !strings.EqualFold(key, name) || len(values) == 0 {
				continue
			}
			raw := strings.TrimSpace(values[0])
			if raw == "" {
				delete(headers, key)
				continue
			}
			headers[key] = []string{isolateOpenAIUpstreamSessionID(apiKeyID, identity, raw)}
		}
	}
	applyCodexAccountIdentityHeaders(headers, identity, apiKeyID)
	s.applyCodexExecutorClientIdentity(account, headers)
	scoped, _, err := applyCodexAccountIdentityClientMetadataRaw(body, identity, apiKeyID, codexClientSessionID(c))
	if err != nil {
		return nil, nil, err
	}
	return headers, scoped, nil
}

// applyCodexExecutorClientIdentity 決定交給 executor 的客戶端身分，順序與 Native 相同：
// 帳號自訂 User-Agent → gateway.force_codex_cli → 真實下游 User-Agent → Sub2API 既有標準身分。
// 下游未提供時一律補上 Sub2API 自身的出站身分，確保 CLIProxyAPI 不會退回其內建的
// 硬編碼 codex-tui／Mac OS 身分（cloaking 亦已在 Adapter 關閉）。
func (s *OpenAIGatewayService) applyCodexExecutorClientIdentity(account *Account, headers http.Header) {
	identity := resolveCodexOutboundIdentity("")
	switch {
	case account != nil && strings.TrimSpace(account.GetOpenAIUserAgent()) != "":
		headers.Set("User-Agent", strings.TrimSpace(account.GetOpenAIUserAgent()))
	case s != nil && s.cfg != nil && s.cfg.Gateway.ForceCodexCLI:
		headers.Set("User-Agent", CodexCanonicalUserAgent())
	case strings.TrimSpace(headers.Get("User-Agent")) == "":
		headers.Set("User-Agent", identity.userAgent)
	}
	if strings.TrimSpace(headers.Get("Originator")) == "" {
		headers.Set("Originator", identity.originator)
	}
}
