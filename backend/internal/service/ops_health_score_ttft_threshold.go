package service

import (
	"context"
	"math"
	"time"
)

// computeDashboardHealthScoreWithTTFTMax 与 computeDashboardHealthScore 相同，但 TTFT 分数
// 依管理员设置的 TTFT P99 门槛计算：P99 不超过门槛一半为 100 分，达到门槛为 0 分，
// 中间线性递减。推理模型的首 Token 本来就需要数秒到数十秒，原本固定的 1 秒／3 秒
// 曲线会让 TTFT 永远 0 分。门槛未设置（<= 0）时维持原本的计分方式。
func computeDashboardHealthScoreWithTTFTMax(now time.Time, overview *OpsDashboardOverview, ttftMaxMs float64) int {
	if ttftMaxMs <= 0 || overview == nil {
		return computeDashboardHealthScore(now, overview)
	}
	if overview.RequestCountSLA <= 0 && overview.RequestCountTotal <= 0 && overview.ErrorCountTotal <= 0 {
		return 100
	}
	score := computeBusinessHealthWithTTFTMax(overview, ttftMaxMs)*0.7 + computeInfraHealth(now, overview)*0.3
	return int(math.Round(clampFloat64(score, 0, 100)))
}

func computeBusinessHealthWithTTFTMax(overview *OpsDashboardOverview, ttftMaxMs float64) float64 {
	if ttftMaxMs <= 0 {
		return computeBusinessHealth(overview)
	}
	// 错误率部分沿用原本的计算：不带 TTFT 时 TTFT 那一半固定为 50。
	withoutTTFT := *overview
	withoutTTFT.TTFT.P99 = nil
	errorHalf := computeBusinessHealth(&withoutTTFT) - 50

	ttftScore := 100.0
	if overview.TTFT.P99 != nil {
		p99 := float64(*overview.TTFT.P99)
		half := ttftMaxMs / 2
		switch {
		case p99 >= ttftMaxMs:
			ttftScore = 0
		case p99 > half:
			ttftScore = (ttftMaxMs - p99) / (ttftMaxMs - half) * 100
		}
	}
	return errorHalf + ttftScore*0.5
}

// opsHealthScoreTTFTMax 返回管理员设置的 TTFT P99 门槛（毫秒）；读取失败或未设置时返回 0。
func (s *OpsService) opsHealthScoreTTFTMax(ctx context.Context) float64 {
	thresholds, err := s.GetMetricThresholds(ctx)
	if err != nil || thresholds == nil || thresholds.TTFTp99MsMax == nil {
		return 0
	}
	return *thresholds.TTFTp99MsMax
}
