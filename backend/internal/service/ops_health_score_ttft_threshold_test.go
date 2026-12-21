//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Codex reasoning models routinely need 5-30s before the first token, so the
// fixed 1s/3s TTFT curve scored every hour as zero. With a configured TTFT P99
// threshold the score is full up to half the threshold and zero at it.
func TestComputeBusinessHealthUsesConfiguredTTFTThreshold(t *testing.T) {
	overview := func(p99 int) *OpsDashboardOverview {
		return &OpsDashboardOverview{RequestCountTotal: 100, RequestCountSLA: 100, TTFT: OpsPercentiles{P99: &p99}}
	}
	require.InDelta(t, 100, computeBusinessHealthWithTTFTMax(overview(8000), 20000), 1e-9)
	require.InDelta(t, 100, computeBusinessHealthWithTTFTMax(overview(10000), 20000), 1e-9)
	require.InDelta(t, 75, computeBusinessHealthWithTTFTMax(overview(15000), 20000), 1e-9, "half way between 10s and 20s loses half the TTFT score")
	require.InDelta(t, 50, computeBusinessHealthWithTTFTMax(overview(20000), 20000), 1e-9)
	require.InDelta(t, 50, computeBusinessHealthWithTTFTMax(overview(54000), 20000), 1e-9)

	// No configured threshold keeps the original 1s/3s curve.
	require.InDelta(t, computeBusinessHealth(overview(2000)), computeBusinessHealthWithTTFTMax(overview(2000), 0), 1e-9)
}

func TestComputeDashboardHealthScoreWithTTFTMax(t *testing.T) {
	p99 := 12000
	o := &OpsDashboardOverview{RequestCountTotal: 100, RequestCountSLA: 100, TTFT: OpsPercentiles{P99: &p99}}
	require.Less(t, computeDashboardHealthScore(time.Now().UTC(), o), computeDashboardHealthScoreWithTTFTMax(time.Now().UTC(), o, 20000))
}
