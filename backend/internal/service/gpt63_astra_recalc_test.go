//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// previousDefaultCost is a test fixture for the original 6.3 Astra rate.
func (row *gpt63AstraUsage) previousDefaultCost(billing *BillingService, longContext bool) *CostBreakdown {
	pricing := billing.applyModelSpecificPricingPolicy("gpt-6.3-astra", billing.fallbackPrices["gpt-6.2-astra"])
	return billing.computeTokenBreakdown(pricing, row.Tokens, 1, optionalStringValue(row.ServiceTier), longContext)
}

func TestGPT63AstraRecalcTokenCosts(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	const model = "gpt-6.3-astra-2026-12-11"
	for _, tt := range []struct {
		name        string
		tier        string
		longContext bool
		freeFast    bool
		rate        float64
		addOn       float64
	}{
		{name: "standard", rate: 1},
		{name: "priority", tier: "priority", rate: 1.25},
		{name: "long context", tier: "priority", longContext: true, rate: 1.25},
		{name: "free fast", tier: "priority", freeFast: true, rate: 1.25},
		{name: "additive search charge", rate: 1.25, addOn: 0.01},
		{name: "free subscription", rate: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			row := gpt63AstraUsage{
				UsageLog: UsageLog{Model: model, RateMultiplier: tt.rate, ServiceTier: &tt.tier, LongContextBillingApplied: tt.longContext},
				Tokens: UsageTokens{InputTokens: 300000, OutputTokens: 300, CacheReadTokens: 400,
					CacheCreationTokens: 600, CacheCreation30mTokens: 400, CacheCreation12hTokens: 200,
					ImageInputTokens: 20, ImageOutputTokens: 5},
			}
			old := row.previousDefaultCost(billing, tt.longContext)
			row.OldCost = *old
			row.OldCost.TotalCost = gpt63USD(old.TotalCost + tt.addOn)
			oldActual := old.TotalCost
			if tt.freeFast {
				oldActual /= 2
			}
			// The search charge uses the base multiplier, distinct from the token rate.
			row.OldCost.ActualCost = gpt63USD(oldActual*tt.rate + tt.addOn)
			repriced, err := row.reprice(ctx, billing, resolver, nil, model)
			require.NoError(t, err)
			require.NotNil(t, repriced)
			require.InDelta(t, old.InputCost*2/3, repriced.InputCost, 1e-10)
			require.InDelta(t, old.OutputCost*2/3, repriced.OutputCost, 1e-10)
			require.InDelta(t, old.CacheCreationCost*2/3, repriced.CacheCreationCost, 1e-10)
			require.InDelta(t, old.CacheReadCost*2/3, repriced.CacheReadCost, 1e-10)
			require.InDelta(t, old.ImageInputCost*2/3, repriced.ImageInputCost, 1e-10)
			require.InDelta(t, old.ImageOutputCost*2/3, repriced.ImageOutputCost, 1e-10)
			require.InDelta(t, old.TotalCost*2/3+tt.addOn, repriced.TotalCost, 1e-10)
			require.InDelta(t, oldActual*tt.rate*2/3+tt.addOn, repriced.ActualCost, 1e-10)

			row.OldCost = *repriced
			repeated, err := row.reprice(ctx, billing, resolver, nil, model)
			require.NoError(t, err)
			require.Nil(t, repeated, "stored repriced components produce no second correction")
		})
	}
}

func TestGPT63AstraRecalcBillingScope(t *testing.T) {
	const astra = "gpt-6.3-astra"
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	for _, tt := range []struct {
		name, model, requested, upstream, source, response, want string
		ambiguous                                                bool
		channelChanged                                           bool
	}{
		{name: "plain", model: astra, want: astra},
		{name: "dated spelling", model: "openai/GPT_6.3_ASTRA_2026_12_11", want: "openai/GPT_6.3_ASTRA_2026_12_11"},
		{name: "effort alias", model: astra + "-xhigh", want: astra + "-xhigh"},
		{name: "tagged price", model: astra + ":latest", want: astra + ":latest"},
		{name: "unknown suffix", model: astra + "-preview"},
		{name: "account mapping to Astra", model: "public", upstream: astra, want: astra},
		{name: "account mapping away from Astra", model: astra, upstream: "gpt-6.2-astra"},
		{name: "explicit requested billing", model: "gpt-6.2-astra", requested: astra, upstream: "gpt-6.2-astra", source: BillingModelSourceRequested, want: astra},
		{name: "explicit requested non-Astra", model: astra, requested: "gpt-6.2-astra", upstream: astra, source: BillingModelSourceRequested},
		{name: "channel mapping away from Astra", model: "gpt-6.2-astra", requested: astra, upstream: astra, source: BillingModelSourceChannelMapped},
		{name: "possible response with same former rates", model: astra, response: "gpt-6.2-astra", source: BillingModelSourceResponse, ambiguous: true},
		{name: "modified channel with indistinguishable models", model: astra, upstream: "gpt-6.2-astra", source: BillingModelSourceRequested, ambiguous: true, channelChanged: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			row := gpt63AstraUsage{
				UsageLog:             UsageLog{Model: tt.model, RequestedModel: tt.requested, UpstreamModel: &tt.upstream, UpstreamResponseModel: &tt.response},
				ChannelBillingSource: tt.source, ChannelPolicyUncertain: tt.channelChanged, AccountPlatform: PlatformOpenAI,
				Tokens: UsageTokens{InputTokens: 100, OutputTokens: 10},
			}
			row.OldCost = *row.previousDefaultCost(billing, false)
			model, ambiguous := row.resolvedBillingModel(context.Background(), billing, resolver, nil)
			require.Equal(t, tt.want, model)
			require.Equal(t, tt.ambiguous, ambiguous)
		})
	}
}

func TestGPT63AstraRecalcWindowReduction(t *testing.T) {
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name    string
		created time.Time
		window  *time.Time
		usage   float64
		want    float64
		inside  bool
	}{
		{"before reset", start.Add(-time.Microsecond), &start, 5, 0, false},
		{"at reset", start, &start, 5, 2, true},
		{"floor at zero", start.Add(time.Second), &start, 1, 1, true},
		{"no active window", start, nil, 5, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, inside := gpt63WindowReduction(tt.created, tt.window, tt.usage, 2)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.inside, inside)
		})
	}
}
