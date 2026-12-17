//go:build unit

package service

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGPT63AstraRates_TwoThirdsOf62(t *testing.T) {
	billing := NewBillingService(nil, nil)
	card, err := billing.GetModelPricing("gpt-6.3-astra")
	require.NoError(t, err)
	require.InDelta(t, 8e-6*2/3, card.InputPricePerToken, 1e-15)
	require.InDelta(t, 40e-6*2/3, card.OutputPricePerToken, 1e-15)
	require.InDelta(t, 10e-6*2/3, card.CacheCreationPricePerToken, 1e-15)
	require.InDelta(t, 0.4e-6*2/3, card.CacheReadPricePerToken, 1e-15)
	require.InDelta(t, 2*8e-6*2/3, card.InputPricePerTokenPriority, 1e-15)
	require.InDelta(t, 2*40e-6*2/3, card.OutputPricePerTokenPriority, 1e-15)

	catalog := map[string]json.RawMessage{"gpt-6.3-astra": json.RawMessage(`{"input_cost_per_token":1,"output_cost_per_token":1}`)}
	applyGPT63AstraCatalogRates(catalog)
	var entry LiteLLMModelPricing
	require.NoError(t, json.Unmarshal(catalog["gpt-6.3-astra"], &entry))
	require.InDelta(t, 8e-6*2/3, entry.InputCostPerToken, 1e-15)
	require.InDelta(t, 40e-6*2/3, entry.OutputCostPerToken, 1e-15)
}

func TestGPT63AstraRates_BundledJSONIsTwoThirds(t *testing.T) {
	raw := loadBundledModelPricingJSON(t)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(raw["gpt-6.3-astra"], &entry))
	for field, want := range map[string]float64{
		"input_cost_per_token":                     8e-6 * 2 / 3,
		"input_cost_per_token_priority":            2 * 8e-6 * 2 / 3,
		"input_cost_per_token_batches":             8e-6 / 3,
		"output_cost_per_token":                    40e-6 * 2 / 3,
		"output_cost_per_token_priority":           2 * 40e-6 * 2 / 3,
		"output_cost_per_token_batches":            40e-6 / 3,
		"cache_creation_input_token_cost":          10e-6 * 2 / 3,
		"cache_creation_input_token_cost_priority": 2 * 10e-6 * 2 / 3,
		"cache_creation_input_token_cost_batches":  10e-6 / 3,
		"cache_read_input_token_cost":              0.4e-6 * 2 / 3,
		"cache_read_input_token_cost_priority":     2 * 0.4e-6 * 2 / 3,
	} {
		require.InDelta(t, want, entry[field], 1e-15, field)
	}
}

func TestGPT63AstraRates_LongContext(t *testing.T) {
	billing := NewBillingService(nil, nil)
	card, err := billing.GetModelPricing("gpt-6.3-astra")
	require.NoError(t, err)
	cost := billing.computeTokenBreakdown(card, UsageTokens{InputTokens: 300000, OutputTokens: 1000}, 1, "", true)
	require.InDelta(t, 300000*8e-6*2/3*2, cost.InputCost, 1e-9)
	require.InDelta(t, 1000*40e-6*2/3*1.5, cost.OutputCost, 1e-9)
}

func gpt63V2Row(t *testing.T, billing *BillingService, factor float64) gpt63AstraUsage {
	t.Helper()
	row := gpt63AstraUsage{
		UsageLog: UsageLog{Model: "gpt-6.3-astra", RateMultiplier: 1.5},
		Tokens:   UsageTokens{InputTokens: 1000000, OutputTokens: 1000, CacheReadTokens: 2000},
	}
	old := row.previousDefaultCost(billing, false)
	row.OldCost = CostBreakdown{
		InputCost: gpt63USD(old.InputCost * factor), OutputCost: gpt63USD(old.OutputCost * factor),
		CacheReadCost: gpt63USD(old.CacheReadCost * factor), TotalCost: gpt63USD(old.TotalCost * factor),
	}
	row.OldCost.ActualCost = gpt63USD(row.OldCost.TotalCost * 1.5)
	return row
}

func TestGPT63RecalcV2_FromOneThirdIncreases(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63V2Row(t, billing, 1.0/3)
	full := row.previousDefaultCost(billing, false)

	require.True(t, row.matchesPreviousDefault(billing))
	cost, err := row.reprice(t.Context(), billing, resolver, nil, "gpt-6.3-astra")
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.InDelta(t, full.TotalCost*2/3, cost.TotalCost, 1e-9)
	require.InDelta(t, full.TotalCost*2/3*1.5, cost.ActualCost, 1e-8)
	require.Greater(t, cost.ActualCost, row.OldCost.ActualCost)
}

func TestGPT63RecalcV2_FromFull62Decreases(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63V2Row(t, billing, 1)

	require.True(t, row.matchesPreviousDefault(billing))
	cost, err := row.reprice(t.Context(), billing, resolver, nil, "gpt-6.3-astra")
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.Less(t, cost.ActualCost, row.OldCost.ActualCost)
	require.InDelta(t, row.OldCost.ActualCost*2/3, cost.ActualCost, 1e-8)
}

func TestGPT63RecalcV2_AlreadyTwoThirdsSkips(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63V2Row(t, billing, 2.0/3)

	cost, err := row.reprice(t.Context(), billing, resolver, nil, "gpt-6.3-astra")
	require.NoError(t, err)
	require.Nil(t, cost)
}

func TestGPT63RecalcV2_UnrecognizedPriceIsNotPrevious(t *testing.T) {
	billing := NewBillingService(nil, nil)
	row := gpt63V2Row(t, billing, 0.1)
	require.False(t, row.matchesPreviousDefault(billing))
}

func TestGPT63RecalcV2_ResolvesAliasWithOneThirdEvidence(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63V2Row(t, billing, 1.0/3)
	upstream := "gpt-6.3-astra"
	row.Model, row.UpstreamModel, row.AccountPlatform = "public", &upstream, PlatformOpenAI

	model, ambiguous := row.resolvedBillingModel(t.Context(), billing, resolver, nil)
	require.False(t, ambiguous)
	require.Equal(t, "gpt-6.3-astra", model)
}

func TestGPT63RecalcV2_WindowIncrease(t *testing.T) {
	start := gpt63TestTime(0)
	added, in := gpt63WindowIncrease(gpt63TestTime(1), &start, 4)
	require.True(t, in)
	require.Equal(t, 4.0, added)
	added, in = gpt63WindowIncrease(gpt63TestTime(-1), &start, 4)
	require.False(t, in)
	require.Zero(t, added)
	added, in = gpt63WindowIncrease(gpt63TestTime(1), nil, 4)
	require.False(t, in)
	require.Zero(t, added)
}

func loadBundledModelPricingJSON(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile("../../resources/model-pricing/model_prices_and_context_window.json")
	require.NoError(t, err)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &raw))
	return raw
}

func gpt63TestTime(hours int) time.Time {
	return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).Add(time.Duration(hours) * time.Hour)
}
