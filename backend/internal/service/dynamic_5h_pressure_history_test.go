//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type dynamic5hHistoryTestRepository struct {
	samples     []Dynamic5hPressureSample
	listStart   time.Time
	listEnd     time.Time
	listBucket  time.Duration
	prunedUntil time.Time
}

func (r *dynamic5hHistoryTestRepository) InsertDynamic5hPressureSample(_ context.Context, sample Dynamic5hPressureSample) error {
	r.samples = append(r.samples, sample)
	return nil
}

func (r *dynamic5hHistoryTestRepository) ListDynamic5hPressureHistory(_ context.Context, start, end time.Time, bucket time.Duration) ([]Dynamic5hPressureHistoryPoint, error) {
	r.listStart, r.listEnd, r.listBucket = start, end, bucket
	return []Dynamic5hPressureHistoryPoint{{At: start, Pressure: 0.5, MaxPressure: 0.7, RawPressure: 0.6}}, nil
}

func (r *dynamic5hHistoryTestRepository) PruneDynamic5hPressureHistory(_ context.Context, before time.Time) (int64, error) {
	r.prunedUntil = before
	return 0, nil
}

func TestDynamic5hPressureHistoryBucketKeepsPointsBounded(t *testing.T) {
	require.Equal(t, time.Minute, dynamic5hPressureHistoryBucket(3*time.Hour))
	require.Equal(t, 5*time.Minute, dynamic5hPressureHistoryBucket(24*time.Hour))
	require.Equal(t, time.Hour, dynamic5hPressureHistoryBucket(7*24*time.Hour))
	require.Equal(t, 3*time.Hour, dynamic5hPressureHistoryBucket(30*24*time.Hour))
	for _, span := range []time.Duration{time.Hour, 6 * time.Hour, 48 * time.Hour, 14 * 24 * time.Hour, 31 * 24 * time.Hour} {
		require.LessOrEqual(t, int(span/dynamic5hPressureHistoryBucket(span)), dynamic5hPressureHistoryMaxPoints)
	}
}

func TestDynamic5hRecordPressureSampleStoresMinuteSample(t *testing.T) {
	now := time.Date(2026, 12, 21, 3, 4, 37, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	repo := &dynamic5hHistoryTestRepository{}
	svc.historyRepo = repo
	svc.accountRepo = &dynamic5hPublicAccountRepository{accounts: []Account{{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Extra: map[string]any{
			"codex_5h_used_percent": 40.0, "codex_5h_reset_at": now.Add(2 * time.Hour).Format(time.RFC3339),
			"codex_7d_used_percent": 25.0, "codex_7d_reset_at": now.Add(72 * time.Hour).Format(time.RFC3339),
		},
	}}}

	require.NoError(t, svc.RecordPressureSample(ctx))
	require.Len(t, repo.samples, 1)
	sample := repo.samples[0]
	require.Equal(t, now.Truncate(time.Minute), sample.SampledAt)
	require.Greater(t, sample.Pressure, 0.0)
	require.Equal(t, 1, sample.AccountCount)
	require.Equal(t, 0.8, sample.PeakThreshold)
	require.Equal(t, 0.7, sample.NormalThreshold)
	require.NotNil(t, sample.FiveHourUsedPercent, "the pool overview averages are stored with the sample")
	require.Equal(t, 40.0, *sample.FiveHourUsedPercent)
	require.NotNil(t, sample.SevenDayUsedPercent)
	require.Equal(t, 25.0, *sample.SevenDayUsedPercent)
}

func TestDynamic5hRecordPressureSampleSkipsWithoutData(t *testing.T) {
	now := time.Date(2026, 12, 21, 3, 4, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	repo := &dynamic5hHistoryTestRepository{}
	svc.historyRepo = repo
	svc.accountRepo = &dynamic5hPublicAccountRepository{}
	require.NoError(t, svc.RecordPressureSample(ctx))
	require.Empty(t, repo.samples, "no usable account data means nothing worth charting")
}

func TestDynamic5hPressureHistoryValidatesAndClampsRange(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	repo := &dynamic5hHistoryTestRepository{}
	svc.historyRepo = repo

	history, err := svc.PressureHistory(ctx, now.Add(-24*time.Hour), now.Add(6*time.Hour))
	require.NoError(t, err)
	require.Equal(t, now, repo.listEnd, "the future is not part of history")
	require.Equal(t, now.Add(-24*time.Hour), repo.listStart)
	require.EqualValues(t, 300, history.BucketSeconds)
	require.Equal(t, 0.8, history.PeakThreshold)
	require.Len(t, history.Points, 1)

	_, err = svc.PressureHistory(ctx, now, now.Add(-time.Hour))
	require.Error(t, err, "end before start")

	_, err = svc.PressureHistory(ctx, now.Add(-60*24*time.Hour), now)
	require.NoError(t, err)
	require.Equal(t, now.Add(-dynamic5hPressureHistoryRetention), repo.listStart, "older data has been pruned anyway")
}

func TestDynamic5hPressureHistoryUnavailableWithoutRepository(t *testing.T) {
	now := time.Now().UTC()
	svc, ctx := newDynamic5hTestService(t, now)
	_, err := svc.PressureHistory(ctx, now.Add(-time.Hour), now)
	require.Error(t, err)
}

func TestDynamic5hPrunePressureHistoryUsesRetention(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	svc, ctx := newDynamic5hTestService(t, now)
	repo := &dynamic5hHistoryTestRepository{}
	svc.historyRepo = repo
	require.NoError(t, svc.prunePressureHistory(ctx))
	require.Equal(t, now.Add(-30*24*time.Hour), repo.prunedUntil)
}
