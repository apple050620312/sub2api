package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// InsertDynamic5hAccountQuotaSamples 写入各账号本分钟的用量；同一账号同一分钟只保留一笔。
func (r *dynamic5hPolicyRepository) InsertDynamic5hAccountQuotaSamples(ctx context.Context, samples []service.Dynamic5hAccountQuotaSample) error {
	for _, sample := range samples {
		if _, err := r.db.ExecContext(ctx, `INSERT INTO dynamic_5h_account_quota_history
(account_id, sampled_at, five_hour_used_percent, seven_day_used_percent, five_hour_reset_at, seven_day_reset_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (account_id, sampled_at) DO NOTHING`,
			sample.AccountID, sample.SampledAt.UTC(),
			nullableFloat(sample.FiveHourUsedPercent), nullableFloat(sample.SevenDayUsedPercent),
			nullableTime(sample.FiveHourResetAt), nullableTime(sample.SevenDayResetAt)); err != nil {
			return err
		}
	}
	return nil
}

// nullableTime 让 nil 写成 SQL NULL。
func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

// ListDynamic5hAccountQuotaBaselines 返回每个账号在 [from, to] 内最早的一笔记录。
func (r *dynamic5hPolicyRepository) ListDynamic5hAccountQuotaBaselines(ctx context.Context, from, to time.Time) ([]service.Dynamic5hAccountQuotaSample, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT ON (account_id) account_id, sampled_at,
       five_hour_used_percent, seven_day_used_percent, five_hour_reset_at, seven_day_reset_at
FROM dynamic_5h_account_quota_history
WHERE sampled_at >= $1 AND sampled_at <= $2
ORDER BY account_id, sampled_at ASC`, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var samples []service.Dynamic5hAccountQuotaSample
	for rows.Next() {
		var sample service.Dynamic5hAccountQuotaSample
		var five, seven sql.NullFloat64
		var fiveReset, sevenReset sql.NullTime
		if err := rows.Scan(&sample.AccountID, &sample.SampledAt, &five, &seven, &fiveReset, &sevenReset); err != nil {
			return nil, err
		}
		sample.SampledAt = sample.SampledAt.UTC()
		if five.Valid {
			sample.FiveHourUsedPercent = &five.Float64
		}
		if seven.Valid {
			sample.SevenDayUsedPercent = &seven.Float64
		}
		if fiveReset.Valid {
			reset := fiveReset.Time.UTC()
			sample.FiveHourResetAt = &reset
		}
		if sevenReset.Valid {
			reset := sevenReset.Time.UTC()
			sample.SevenDayResetAt = &reset
		}
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

func (r *dynamic5hPolicyRepository) PruneDynamic5hAccountQuotaHistory(ctx context.Context, before time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `DELETE FROM dynamic_5h_account_quota_history WHERE sampled_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// SumDynamic5hAccountCost 返回这些账号在 (start, end] 的实际计费金额合计。
func (r *dynamic5hPolicyRepository) SumDynamic5hAccountCost(ctx context.Context, accountIDs []int64, start, end time.Time) (float64, error) {
	if len(accountIDs) == 0 {
		return 0, nil
	}
	var total float64
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(GREATEST(actual_cost, 0)), 0) FROM usage_logs
WHERE account_id = ANY($1) AND created_at > $2 AND created_at <= $3`, pq.Array(accountIDs), start, end).Scan(&total)
	return total, err
}
