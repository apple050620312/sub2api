//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// #9311：管理員為帳號設定的 503 臨時不可調度規則，必須對 HTTP 503 與
// HTTP 200 流內 server_is_overloaded（error / response.failed）同樣生效。
func TestOpenAICapacityShedExplicitRule_AccountScopeApplies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name  string
		scope any // nil 表示 legacy（未設定 scope）
		model string
	}{
		{"account_scope_with_model", TempUnschedScopeAccount, "gpt-6.1-sol"},
		{"account_scope_unknown_model", TempUnschedScopeAccount, ""},
		{"legacy_scope_unknown_model", nil, ""},
	}
	for _, tc := range cases {
		for _, path := range []string{"stream_error_frame", "stream_failed_frame", "http_503"} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				account := openAICapacityShedModelRuleAccount(AccountTypeOAuth)
				rule := account.Credentials["temp_unschedulable_rules"].([]any)[0].(map[string]any)
				if tc.scope == nil {
					delete(rule, "scope")
				} else {
					rule["scope"] = tc.scope
				}
				repo := &modelNotFoundAccountRepoStub{}
				svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo}}
				switch path {
				case "stream_error_frame":
					payload := []byte(`{"type":"error","error":{"code":"server_is_overloaded","type":"service_unavailable_error","message":"Our servers are currently overloaded. Please try again later."}}`)
					svc.newOpenAIStreamFailoverErrorWithModel(nil, account, false, "", payload, "overloaded", tc.model)
				case "stream_failed_frame":
					payload := []byte(`{"type":"response.failed","response":{"error":{"code":"server_is_overloaded","message":"overloaded"}}}`)
					svc.newOpenAIStreamFailoverErrorWithModel(nil, account, false, "", payload, "overloaded", tc.model)
				default:
					handled := svc.handleOpenAIAccountUpstreamError(context.Background(), account, http.StatusServiceUnavailable, http.Header{},
						[]byte(`{"error":{"code":"server_is_overloaded","message":"overloaded"}}`), tc.model)
					require.True(t, handled)
				}
				require.Equal(t, 1, repo.tempCalls+len(repo.modelRateLimitCalls), "explicit matching rule must take effect")
				if tc.model == "" {
					require.Equal(t, 1, repo.tempCalls, "without a model the rule can only apply at account scope")
				}
			})
		}
	}
}

// 未設定規則時，容量降載仍維持請求範圍語意，不改帳號健康（避免瞬時錯誤封鎖帳號池）。
func TestOpenAICapacityShedExplicitRule_NoRuleKeepsRequestScope(t *testing.T) {
	account := openAICapacityShedModelRuleAccount(AccountTypeOAuth)
	delete(account.Credentials, "temp_unschedulable_rules")
	repo := &modelNotFoundAccountRepoStub{}
	svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	failover := svc.newOpenAIStreamFailoverErrorWithModel(c, account, false, "",
		[]byte(`{"type":"error","error":{"code":"server_is_overloaded","message":"overloaded"}}`), "overloaded", "gpt-6.1-sol")
	require.True(t, failover.RequestScopedTransient)
	require.Zero(t, repo.tempCalls)
	require.Empty(t, repo.modelRateLimitCalls)
	require.False(t, svc.isOpenAIAccountRuntimeBlocked(account))
}
