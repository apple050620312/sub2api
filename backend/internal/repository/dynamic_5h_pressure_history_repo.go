package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *dynamic5hPolicyRepository) InsertDynamic5hPressureSample(ctx context.Context, sample service.Dynamic5hPressureSample) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO dynamic_5h_pressure_history
(sampled_at, pressure, raw_pressure, peak, account_count, blocked_account_count, peak_threshold, normal_threshold,
 pool_5h_used_percent, pool_7d_used_percent)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (sampled_at) DO NOTHING`,
		sample.SampledAt, sample.Pressure, sample.RawPressure, sample.Peak,
		sample.AccountCount, sample.BlockedAccountCount, sample.PeakThreshold, sample.NormalThreshold,
		nullableFloat(sample.FiveHourUsedPercent), nullableFloat(sample.SevenDayUsedPercent))
	return err
}

// ListDynamic5hPressureHistory 以 start 为起点切成固定长度的区间汇总，区间内没有数据就不返回。
func (r *dynamic5hPolicyRepository) ListDynamic5hPressureHistory(ctx context.Context, start, end time.Time, bucket time.Duration) ([]service.Dynamic5hPressureHistoryPoint, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT date_bin($3::interval, sampled_at, $1) AS bucket,
       AVG(pressure), MAX(pressure), AVG(raw_pressure), BOOL_OR(peak),
       AVG(pool_5h_used_percent), AVG(pool_7d_used_percent)
FROM dynamic_5h_pressure_history
WHERE sampled_at >= $1 AND sampled_at < $2
GROUP BY 1 ORDER BY 1`, start, end, fmt.Sprintf("%d seconds", int64(bucket/time.Second)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	points := []service.Dynamic5hPressureHistoryPoint{}
	for rows.Next() {
		var point service.Dynamic5hPressureHistoryPoint
		var fiveHour, sevenDay sql.NullFloat64
		if err := rows.Scan(&point.At, &point.Pressure, &point.MaxPressure, &point.RawPressure, &point.Peak, &fiveHour, &sevenDay); err != nil {
			return nil, err
		}
		if fiveHour.Valid {
			point.FiveHourUsedPercent = &fiveHour.Float64
		}
		if sevenDay.Valid {
			point.SevenDayUsedPercent = &sevenDay.Float64
		}
		point.At = point.At.UTC()
		points = append(points, point)
	}
	return points, rows.Err()
}

func (r *dynamic5hPolicyRepository) PruneDynamic5hPressureHistory(ctx context.Context, before time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `DELETE FROM dynamic_5h_pressure_history WHERE sampled_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// nullableFloat 让 nil 写成 SQL NULL。
func nullableFloat(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}
