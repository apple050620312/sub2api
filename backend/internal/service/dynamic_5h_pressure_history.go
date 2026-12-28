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
	// dynamic5hPressureHistoryInterval 是背景紀錄壓力值的間隔；同一分鐘只保留一筆。
	dynamic5hPressureHistoryInterval = time.Minute
	// dynamic5hPressureHistoryRetention 是壓力歷史的保留期間，更早的資料會被清除。
	dynamic5hPressureHistoryRetention  = 30 * 24 * time.Hour
	dynamic5hPressureHistoryPruneEvery = time.Hour
	// dynamic5hPressureHistoryMaxPoints 是一次查詢回傳的最多資料點數。
	dynamic5hPressureHistoryMaxPoints = 300
)

var dynamic5hPressureHistoryBuckets = []time.Duration{
	time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

var ErrDynamic5hPressureHistoryUnavailable = errors.New("dynamic 5h pressure history unavailable")

// Dynamic5hPressureSample 是某一分鐘的號池壓力紀錄。
type Dynamic5hPressureSample struct {
	SampledAt           time.Time
	Pressure            float64
	RawPressure         float64
	Peak                bool
	AccountCount        int
	BlockedAccountCount int
	PeakThreshold       float64
	NormalThreshold     float64
	// FiveHourUsedPercent／SevenDayUsedPercent 是號池總覽的平均用量（0–100），
	// 沒有帳號窗口資料時為 nil。
	FiveHourUsedPercent *float64
	SevenDayUsedPercent *float64
}

// Dynamic5hPressureHistoryPoint 是一個時間區間內的彙總：Pressure／RawPressure 為平均值，
// MaxPressure 為區間內最高的平滑壓力值，Peak 表示區間內曾處於尖峰。
// FiveHourUsedPercent／SevenDayUsedPercent 為號池平均用量的區間平均，沒有紀錄時為 null。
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

// dynamic5hPressureHistoryBucket 選擇讓資料點不超過上限的最小彙總間隔。
func dynamic5hPressureHistoryBucket(span time.Duration) time.Duration {
	for _, bucket := range dynamic5hPressureHistoryBuckets {
		if span/bucket <= dynamic5hPressureHistoryMaxPoints {
			return bucket
		}
	}
	return dynamic5hPressureHistoryBuckets[len(dynamic5hPressureHistoryBuckets)-1]
}

// RecordPressureSample 重新計算壓力值並寫入本分鐘的紀錄；沒有可用帳號資料時不紀錄。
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
		// 與號池總覽相同的平均用量，讓歷史圖表和總覽的數字一致。
		accounts, err := s.accountRepo.ListAllWithFilters(ctx, "", "", "", "", 0, "")
		if err != nil {
			return err
		}
		summary := dynamic5hPublicPoolSummaryFor(accounts, s.now().UTC())
		sample.FiveHourUsedPercent, sample.SevenDayUsedPercent = summary.fiveHour.used, summary.sevenDay.used
	}
	return s.historyRepo.InsertDynamic5hPressureSample(ctx, sample)
}

func (s *Dynamic5hPressureService) prunePressureHistory(ctx context.Context) error {
	if s == nil || s.historyRepo == nil {
		return nil
	}
	_, err := s.historyRepo.PruneDynamic5hPressureHistory(ctx, s.now().UTC().Add(-dynamic5hPressureHistoryRetention))
	return err
}

// PressureHistory 回傳 [start, end) 期間的壓力歷史。結束時間不超過現在，開始時間不早於
// 保留期間，並依長度自動選擇彙總間隔。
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

// StartHistoryRecorder 啟動背景紀錄：每分鐘計算一次壓力值，不再只依賴使用者請求觸發；
// 每小時清除超過保留期間的資料。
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
