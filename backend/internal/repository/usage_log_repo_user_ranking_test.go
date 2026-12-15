package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestUserUsageRankingAggregatesRollingWindowAndPaginates(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	// Deliberately omit email: the user-facing query must not require it.
	_, err = db.ExecContext(ctx, `CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE TABLE usage_logs (user_id INTEGER, actual_cost REAL, total_cost REAL, created_at DATETIME)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO users VALUES (1, '甲'), (2, '乙'), (3, '')`)
	require.NoError(t, err)

	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	end := start.Add(7 * 24 * time.Hour)
	insert := func(userID int, actual, total float64, at time.Time) {
		_, err := db.ExecContext(ctx, `INSERT INTO usage_logs VALUES ($1, $2, $3, $4)`, userID, actual, total, at)
		require.NoError(t, err)
	}
	insert(1, 1, 100, start)
	insert(1, 2, 100, start.Add(time.Hour))
	insert(2, 4.25, 1, end.Add(-time.Second))
	insert(3, 3, 3, start.Add(time.Hour))
	insert(4, 1, 1, start.Add(time.Hour)) // Missing user remains anonymous.
	insert(1, 500, 500, start.Add(-time.Second))
	insert(1, 900, 900, end)

	repo := &usageLogRepository{sql: db}
	first, err := repo.GetUserUsageRanking(ctx, start, end, 2, 0)
	require.NoError(t, err)
	require.Equal(t, []usagestats.UserUsageRankingItem{
		{Username: "乙", ActualCost: 4.25},
		{Username: "甲", ActualCost: 3},
	}, first)
	second, err := repo.GetUserUsageRanking(ctx, start, end, 2, 2)
	require.NoError(t, err)
	require.Equal(t, []usagestats.UserUsageRankingItem{
		{Username: "", ActualCost: 3},
		{Username: "", ActualCost: 1},
	}, second)
	empty, err := repo.GetUserUsageRanking(ctx, start, end, 2, 4)
	require.NoError(t, err)
	require.Empty(t, empty)
}
