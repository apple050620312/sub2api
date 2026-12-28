//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGPT63AstraRates_OneThirdOf62(t *testing.T) {
	billing := NewBillingService(nil, nil)
	card, err := billing.GetModelPricing("gpt-6.3-astra")
	require.NoError(t, err)
	require.InDelta(t, 8e-6/3, card.InputPricePerToken, 1e-15)
	require.InDelta(t, 40e-6/3, card.OutputPricePerToken, 1e-15)
	require.InDelta(t, 10e-6/3, card.CacheCreationPricePerToken, 1e-15)
	require.InDelta(t, 0.4e-6/3, card.CacheReadPricePerToken, 1e-15)
	require.InDelta(t, 2*8e-6/3, card.InputPricePerTokenPriority, 1e-15)
	require.InDelta(t, 2*40e-6/3, card.OutputPricePerTokenPriority, 1e-15)

	catalog := map[string]json.RawMessage{"gpt-6.3-astra": json.RawMessage(`{"input_cost_per_token":1,"output_cost_per_token":1}`)}
	applyGPT63AstraCatalogRates(catalog)
	var entry LiteLLMModelPricing
	require.NoError(t, json.Unmarshal(catalog["gpt-6.3-astra"], &entry))
	require.InDelta(t, 8e-6/3, entry.InputCostPerToken, 1e-15)
	require.InDelta(t, 40e-6/3, entry.OutputCostPerToken, 1e-15)
}

func TestGPT63AstraRates_BundledJSONIsOneThird(t *testing.T) {
	raw := loadBundledModelPricingJSON(t)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(raw["gpt-6.3-astra"], &entry))
	for field, want := range map[string]float64{
		"input_cost_per_token":                     8e-6 / 3,
		"input_cost_per_token_priority":            2 * 8e-6 / 3,
		"input_cost_per_token_batches":             8e-6 / 6,
		"output_cost_per_token":                    40e-6 / 3,
		"output_cost_per_token_priority":           2 * 40e-6 / 3,
		"output_cost_per_token_batches":            40e-6 / 6,
		"cache_creation_input_token_cost":          10e-6 / 3,
		"cache_creation_input_token_cost_priority": 2 * 10e-6 / 3,
		"cache_creation_input_token_cost_batches":  10e-6 / 6,
		"cache_read_input_token_cost":              0.4e-6 / 3,
		"cache_read_input_token_cost_priority":     2 * 0.4e-6 / 3,
		"cache_read_input_token_cost_batches":      0.4e-6 / 6,
	} {
		require.InDelta(t, want, entry[field], 1e-15, field)
	}
}

func TestGPT63AstraRates_LongContext(t *testing.T) {
	billing := NewBillingService(nil, nil)
	card, err := billing.GetModelPricing("gpt-6.3-astra")
	require.NoError(t, err)
	cost := billing.computeTokenBreakdown(card, UsageTokens{InputTokens: 300000, OutputTokens: 1000}, 1, "", true)
	require.InDelta(t, 300000*8e-6/3*2, cost.InputCost, 1e-9)
	require.InDelta(t, 1000*40e-6/3*1.5, cost.OutputCost, 1e-9)
}

func TestGPT63RecalcV3_FromTwoThirdsDecreases(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63FactorRow(t, billing, 2.0/3)
	full := row.previousDefaultCost(billing, false)

	require.True(t, row.matchesPreviousDefault(billing))
	cost, err := row.reprice(t.Context(), billing, resolver, nil, "gpt-6.3-astra")
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.InDelta(t, full.TotalCost/3, cost.TotalCost, 1e-9)
	require.InDelta(t, row.OldCost.ActualCost/2, cost.ActualCost, 1e-8)
}

func TestGPT63RecalcV3_FromFull62Decreases(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63FactorRow(t, billing, 1)

	require.True(t, row.matchesPreviousDefault(billing))
	cost, err := row.reprice(t.Context(), billing, resolver, nil, "gpt-6.3-astra")
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.InDelta(t, row.OldCost.ActualCost/3, cost.ActualCost, 1e-8)
}

func TestGPT63RecalcV3_AlreadyOneThirdSkips(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63FactorRow(t, billing, 1.0/3)

	cost, err := row.reprice(t.Context(), billing, resolver, nil, "gpt-6.3-astra")
	require.NoError(t, err)
	require.Nil(t, cost)
}

func TestGPT63RecalcV3_UnrecognizedPriceIsNotPrevious(t *testing.T) {
	billing := NewBillingService(nil, nil)
	row := gpt63FactorRow(t, billing, 0.1)
	require.False(t, row.matchesPreviousDefault(billing))
}

func TestGPT63RecalcV3_ResolvesAliasWithTwoThirdsEvidence(t *testing.T) {
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)
	row := gpt63FactorRow(t, billing, 2.0/3)
	upstream := "gpt-6.3-astra"
	row.Model, row.UpstreamModel, row.AccountPlatform = "public", &upstream, PlatformOpenAI

	model, ambiguous := row.resolvedBillingModel(t.Context(), billing, resolver, nil)
	require.False(t, ambiguous)
	require.Equal(t, "gpt-6.3-astra", model)
}

func TestGPT63RecalcV3_OnlyReducesAndRunsLast(t *testing.T) {
	require.False(t, gpt63RecalcV3.increase, "v3 never adds usage")
	specs := gpt63RecalcSpecs()
	require.Equal(t, []string{gpt63RecalcV1.key, gpt63RecalcV2.key, gpt63RecalcV3.key},
		[]string{specs[0].key, specs[1].key, specs[2].key})
	require.NotEqual(t, gpt63RecalcV2.lockID, gpt63RecalcV3.lockID)
	require.NotEqual(t, gpt63RecalcV2.auditAction, gpt63RecalcV3.auditAction)
}
