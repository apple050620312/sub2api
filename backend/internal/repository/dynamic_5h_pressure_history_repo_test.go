package repository

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDynamic5hPressureHistoryInsertIgnoresSameMinute(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := &dynamic5hPolicyRepository{db: db}
	at := time.Date(2026, 12, 21, 3, 4, 0, 0, time.UTC)

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO dynamic_5h_pressure_history`)+`.*ON CONFLICT \(sampled_at\) DO NOTHING`).
		WithArgs(at, 0.5, 0.6, true, 4, 1, 1.0, 0.9, 62.5, nil).
		WillReturnResult(sqlmock.NewResult(0, 1))
	fiveHour := 62.5
	require.NoError(t, repo.InsertDynamic5hPressureSample(context.Background(), service.Dynamic5hPressureSample{
		SampledAt: at, Pressure: 0.5, RawPressure: 0.6, Peak: true, AccountCount: 4, BlockedAccountCount: 1,
		PeakThreshold: 1.0, NormalThreshold: 0.9, FiveHourUsedPercent: &fiveHour,
	}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDynamic5hPressureHistoryListAggregatesBuckets(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := &dynamic5hPolicyRepository{db: db}
	start := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)

	mock.ExpectQuery(`date_bin\(\$3::interval, sampled_at, \$1\).*FROM dynamic_5h_pressure_history.*GROUP BY 1 ORDER BY 1`).
		WithArgs(start, end, "300 seconds").
		WillReturnRows(sqlmock.NewRows([]string{"bucket", "pressure", "max_pressure", "raw_pressure", "peak", "five_hour", "seven_day"}).
			AddRow(start, 0.4, 0.7, 0.5, false, nil, nil).
			AddRow(start.Add(5*time.Minute), 0.9, 1.2, 1.1, true, 80.0, 45.5))
	points, err := repo.ListDynamic5hPressureHistory(context.Background(), start, end, 5*time.Minute)
	require.NoError(t, err)
	fiveHour, sevenDay := 80.0, 45.5
	require.Equal(t, []service.Dynamic5hPressureHistoryPoint{
		{At: start, Pressure: 0.4, MaxPressure: 0.7, RawPressure: 0.5},
		{At: start.Add(5 * time.Minute), Pressure: 0.9, MaxPressure: 1.2, RawPressure: 1.1, Peak: true,
			FiveHourUsedPercent: &fiveHour, SevenDayUsedPercent: &sevenDay},
	}, points, "samples recorded before pool usage was stored have no usage values")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDynamic5hPressureHistoryPruneDeletesOlderRows(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := &dynamic5hPolicyRepository{db: db}
	before := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)

	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM dynamic_5h_pressure_history WHERE sampled_at < $1`)).
		WithArgs(before).WillReturnResult(sqlmock.NewResult(0, 12))
	deleted, err := repo.PruneDynamic5hPressureHistory(context.Background(), before)
	require.NoError(t, err)
	require.EqualValues(t, 12, deleted)

	var _ service.Dynamic5hPressureHistoryRepository = repo
	require.NoError(t, mock.ExpectationsWereMet())
}
