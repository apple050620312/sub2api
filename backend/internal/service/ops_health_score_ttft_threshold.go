package service

import (
	"context"
	"math"
	"time"
)

// computeDashboardHealthScoreWithTTFTMax 與 computeDashboardHealthScore 相同，但 TTFT 分數
// 依管理員設定的 TTFT P99 門檻計算：P99 不超過門檻一半為 100 分，達到門檻為 0 分，
// 中間線性遞減。推理模型的首 Token 本來就需要數秒到數十秒，原本固定的 1 秒／3 秒
// 曲線會讓 TTFT 永遠 0 分。門檻未設定（<= 0）時維持原本的計分方式。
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
	// 錯誤率部分沿用原本的計算：不帶 TTFT 時 TTFT 那一半固定為 50。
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

// opsHealthScoreTTFTMax 回傳管理員設定的 TTFT P99 門檻（毫秒）；讀取失敗或未設定時回傳 0。
func (s *OpsService) opsHealthScoreTTFTMax(ctx context.Context) float64 {
	thresholds, err := s.GetMetricThresholds(ctx)
	if err != nil || thresholds == nil || thresholds.TTFTp99MsMax == nil {
		return 0
	}
	return *thresholds.TTFTp99MsMax
}
