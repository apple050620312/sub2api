package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	// dynamic5hPressureHistoryInterval 是背景记录压力值的间隔；同一分钟只保留一笔。
	dynamic5hPressureHistoryInterval = time.Minute
	// dynamic5hPressureHistoryRetention 是压力历史的保留期间，更早的数据会被清除。
	dynamic5hPressureHistoryRetention  = 30 * 24 * time.Hour
	dynamic5hPressureHistoryPruneEvery = time.Hour
	// dynamic5hPressureHistoryMaxPoints 是一次查询返回的最多数据点数。
	dynamic5hPressureHistoryMaxPoints = 300
)

var dynamic5hPressureHistoryBuckets = []time.Duration{
	time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

var ErrDynamic5hPressureHistoryUnavailable = errors.New("dynamic 5h pressure history unavailable")

// Dynamic5hPressureSample 是某一分钟的号池压力记录。
type Dynamic5hPressureSample struct {
	SampledAt           time.Time
	Pressure            float64
	RawPressure         float64
	Peak                bool
	AccountCount        int
	BlockedAccountCount int
	PeakThreshold       float64
	NormalThreshold     float64
	// FiveHourUsedPercent／SevenDayUsedPercent 是号池总览的平均用量（0–100），
	// 没有账号窗口数据时为 nil。
	FiveHourUsedPercent *float64
	SevenDayUsedPercent *float64
}

// Dynamic5hPressureHistoryPoint 是一个时间区间内的汇总：Pressure／RawPressure 为平均值，
// MaxPressure 为区间内最高的平滑压力值，Peak 表示区间内曾处于尖峰。
// FiveHourUsedPercent／SevenDayUsedPercent 为号池平均用量的区间平均，没有记录时为 null。
type Dynamic5hPressureHistoryPoint struct {
	At                  time.Time `json:"at"`
	Pressure            float64   `json:"pressure"`
	MaxPressure         float64   `json:"max_pressure"`
	RawPressure         float64   `json:"raw_pressure"`
	Peak                bool      `json:"peak"`
	FiveHourUsedPercent *float64  `json:"five_hour_used_percent"`
	SevenDayUsedPercent *float64  `json:"seven_day_used_percent"`
}

type Dynamic5hPressureHistory struct {
	Start           time.Time                       `json:"start"`
	End             time.Time                       `json:"end"`
	BucketSeconds   int64                           `json:"bucket_seconds"`
	PeakThreshold   float64                         `json:"peak_threshold"`
	NormalThreshold float64                         `json:"normal_threshold"`
	Points          []Dynamic5hPressureHistoryPoint `json:"points"`
}

type Dynamic5hPressureHistoryRepository interface {
	InsertDynamic5hPressureSample(ctx context.Context, sample Dynamic5hPressureSample) error
	ListDynamic5hPressureHistory(ctx context.Context, start, end time.Time, bucket time.Duration) ([]Dynamic5hPressureHistoryPoint, error)
	PruneDynamic5hPressureHistory(ctx context.Context, before time.Time) (int64, error)
}

type dynamic5hHistoryRecorder struct {
	start  sync.Once
	stop   sync.Once
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// dynamic5hPressureHistoryBucket 选择让数据点不超过上限的最小汇总间隔。
func dynamic5hPressureHistoryBucket(span time.Duration) time.Duration {
	for _, bucket := range dynamic5hPressureHistoryBuckets {
		if span/bucket <= dynamic5hPressureHistoryMaxPoints {
			return bucket
		}
	}
	return dynamic5hPressureHistoryBuckets[len(dynamic5hPressureHistoryBuckets)-1]
}

// RecordPressureSample 重新计算压力值并写入本分钟的记录；没有可用账号数据时不记录。
func (s *Dynamic5hPressureService) RecordPressureSample(ctx context.Context) error {
	if s == nil || s.historyRepo == nil {
		return nil
	}
	status, err := s.Refresh(ctx)
	if err != nil {
		return err
	}
	if !status.Enabled || !status.DataAvailable || status.Stale {
		return nil
	}
	sample := Dynamic5hPressureSample{
		SampledAt:           s.now().UTC().Truncate(time.Minute),
		Pressure:            status.Pressure,
		RawPressure:         status.RawPressure,
		Peak:                status.State == Dynamic5hPressurePeak,
		AccountCount:        status.AccountCount,
		BlockedAccountCount: status.BlockedAccountCount,
		PeakThreshold:       status.PeakThreshold,
		NormalThreshold:     status.NormalThreshold,
	}
	if s.accountRepo != nil {
		// 与号池总览相同的平均用量，让历史图表和总览的数字一致。
		accounts, err := s.accountRepo.ListAllWithFilters(ctx, "", "", "", "", 0, "")
		if err != nil {
			return err
		}
		summary := dynamic5hPublicPoolSummaryFor(accounts, s.now().UTC())
		sample.FiveHourUsedPercent, sample.SevenDayUsedPercent = summary.fiveHour.used, summary.sevenDay.used
		if s.accountHistoryRepo != nil {
			// 各账号的用量历史：供实测消耗速度与分析各模型实际消耗的账号额度。
			if err := s.accountHistoryRepo.InsertDynamic5hAccountQuotaSamples(ctx, dynamic5hAccountQuotaSamples(accounts, sample.SampledAt)); err != nil {
				slog.Warn("dynamic 5h account quota history sample failed", "error", err)
			}
		}
	}
	return s.historyRepo.InsertDynamic5hPressureSample(ctx, sample)
}

func (s *Dynamic5hPressureService) prunePressureHistory(ctx context.Context) error {
	if s == nil || s.historyRepo == nil {
		return nil
	}
	before := s.now().UTC().Add(-dynamic5hPressureHistoryRetention)
	if _, err := s.historyRepo.PruneDynamic5hPressureHistory(ctx, before); err != nil {
		return err
	}
	if s.accountHistoryRepo != nil {
		if _, err := s.accountHistoryRepo.PruneDynamic5hAccountQuotaHistory(ctx, before); err != nil {
			return err
		}
	}
	return nil
}

// PressureHistory 返回 [start, end) 期间的压力历史。结束时间不超过现在，开始时间不早于
// 保留期间，并依长度自动选择汇总间隔。
func (s *Dynamic5hPressureService) PressureHistory(ctx context.Context, start, end time.Time) (Dynamic5hPressureHistory, error) {
	if s == nil || s.historyRepo == nil {
		return Dynamic5hPressureHistory{}, ErrDynamic5hPressureHistoryUnavailable
	}
	now := s.now().UTC()
	start, end = start.UTC(), end.UTC()
	if end.After(now) {
		end = now
	}
	if oldest := now.Add(-dynamic5hPressureHistoryRetention); start.Before(oldest) {
		start = oldest
	}
	if !end.After(start) {
		return Dynamic5hPressureHistory{}, fmt.Errorf("end must be after start")
	}
	bucket := dynamic5hPressureHistoryBucket(end.Sub(start))
	points, err := s.historyRepo.ListDynamic5hPressureHistory(ctx, start, end, bucket)
	if err != nil {
		return Dynamic5hPressureHistory{}, err
	}
	if points == nil {
		points = []Dynamic5hPressureHistoryPoint{}
	}
	thresholds := s.AdminPressureConfig(ctx)
	return Dynamic5hPressureHistory{
		Start: start, End: end, BucketSeconds: int64(bucket / time.Second),
		PeakThreshold: thresholds.PeakThreshold, NormalThreshold: thresholds.NormalThreshold,
		Points: points,
	}, nil
}

// StartHistoryRecorder 启动背景记录：每分钟计算一次压力值，不再只依赖用户请求触发；
// 每小时清除超过保留期间的数据。
func (s *Dynamic5hPressureService) StartHistoryRecorder() {
	if s == nil || s.historyRepo == nil || s.accountRepo == nil || !s.cfg.Enabled {
		return
	}
	s.recorder.start.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		s.recorder.cancel = cancel
		s.recorder.wg.Add(1)
		go s.recordHistoryLoop(ctx)
	})
}

func (s *Dynamic5hPressureService) StopHistoryRecorder() {
	if s == nil {
		return
	}
	s.recorder.stop.Do(func() {
		if s.recorder.cancel != nil {
			s.recorder.cancel()
		}
		s.recorder.wg.Wait()
	})
}

func (s *Dynamic5hPressureService) recordHistoryLoop(ctx context.Context) {
	defer s.recorder.wg.Done()
	ticker := time.NewTicker(dynamic5hPressureHistoryInterval)
	defer ticker.Stop()
	var lastPrune time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := s.RecordPressureSample(runCtx); err != nil {
			slog.Warn("dynamic 5h pressure history sample failed", "error", err)
		}
		if time.Since(lastPrune) >= dynamic5hPressureHistoryPruneEvery {
			if err := s.prunePressureHistory(runCtx); err != nil {
				slog.Warn("dynamic 5h pressure history prune failed", "error", err)
			} else {
				lastPrune = time.Now()
			}
		}
		cancel()
	}
}
