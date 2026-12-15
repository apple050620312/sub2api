package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// GetUserUsageRanking reads the rolling usage directly from usage logs. It does
// not select email addresses or expose user IDs in the result.
func (r *usageLogRepository) GetUserUsageRanking(ctx context.Context, startTime, endTime time.Time, limit, offset int) (result []usagestats.UserUsageRankingItem, err error) {
	const query = `
		SELECT COALESCE(us.username, ''), COALESCE(SUM(u.actual_cost), 0) AS actual_cost
		FROM usage_logs u
		LEFT JOIN users us ON us.id = u.user_id
		WHERE u.created_at >= $1 AND u.created_at < $2
		GROUP BY u.user_id, us.username
		ORDER BY actual_cost DESC, u.user_id ASC
		LIMIT $3 OFFSET $4`

	rows, err := r.sql.QueryContext(ctx, query, startTime, endTime, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			result = nil
		}
	}()

	result = make([]usagestats.UserUsageRankingItem, 0)
	for rows.Next() {
		var row usagestats.UserUsageRankingItem
		if err = rows.Scan(&row.Username, &row.ActualCost); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
