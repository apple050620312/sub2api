//go:build unit

package service

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// gpt63FactorRow is a usage row billed at factor × the 6.2 Astra card.
func gpt63FactorRow(t *testing.T, billing *BillingService, factor float64) gpt63AstraUsage {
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
