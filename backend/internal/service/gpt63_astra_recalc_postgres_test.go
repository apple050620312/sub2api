//go:build unit

package service

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func gpt63RecalcTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("GPT63_ASTRA_TEST_DSN")
	if dsn == "" {
		t.Skip("設定 GPT63_ASTRA_TEST_DSN 可執行 PostgreSQL 整合測試")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	// A private schema lets the test fail a batch without touching other tests.
	db.SetMaxOpenConns(1)
	schema := pq.QuoteIdentifier(fmt.Sprintf("gpt63_astra_%d", time.Now().UnixNano()))
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE")
	})
	_, err = db.Exec("SET search_path TO " + schema)
	require.NoError(t, err)
	_, err = db.Exec(`
		CREATE TABLE settings (key varchar(100) PRIMARY KEY, value text NOT NULL, updated_at timestamptz);
		CREATE TABLE accounts (id bigint PRIMARY KEY, platform text NOT NULL);
		CREATE TABLE channels (id bigint PRIMARY KEY, billing_model_source text, updated_at timestamptz NOT NULL);
		CREATE TABLE usage_logs (
			id bigint PRIMARY KEY, user_id bigint DEFAULT 1, account_id bigint DEFAULT 1,
			model text NOT NULL, requested_model text, upstream_model text, upstream_response_model text,
			model_mapping_chain text, group_id bigint, subscription_id bigint, channel_id bigint,
			billing_type smallint DEFAULT 1, billing_mode text DEFAULT 'token', created_at timestamptz NOT NULL,
			service_tier text, reasoning_effort text, long_context_billing_applied bool DEFAULT false,
			rate_multiplier numeric(10,4) DEFAULT 1.5, account_stats_cost numeric(20,10),
			image_count int DEFAULT 0, input_tokens int DEFAULT 1000000, output_tokens int DEFAULT 0,
			cache_creation_tokens int DEFAULT 0, cache_read_tokens int DEFAULT 0,
			cache_creation_5m_tokens int DEFAULT 0, cache_creation_1h_tokens int DEFAULT 0,
			cache_creation_30m_tokens int DEFAULT 0, cache_creation_12h_tokens int DEFAULT 0,
			image_input_tokens int DEFAULT 0, image_output_tokens int DEFAULT 0, image_size_breakdown jsonb,
			input_cost numeric(20,10) DEFAULT 8, output_cost numeric(20,10) DEFAULT 0,
			cache_creation_cost numeric(20,10) DEFAULT 0, cache_read_cost numeric(20,10) DEFAULT 0,
			image_input_cost numeric(20,10) DEFAULT 0, image_output_cost numeric(20,10) DEFAULT 0,
			total_cost numeric(20,10) DEFAULT 8, actual_cost numeric(20,10) DEFAULT 12
		);
		CREATE TABLE user_subscriptions (
			id bigint PRIMARY KEY, user_id bigint DEFAULT 1, group_id bigint DEFAULT 1,
			daily_usage_usd numeric(20,10), weekly_usage_usd numeric(20,10), monthly_usage_usd numeric(20,10),
			daily_window_start timestamptz, weekly_window_start timestamptz, monthly_window_start timestamptz,
			deleted_at timestamptz, updated_at timestamptz
		);
		CREATE TABLE audit_logs (id bigserial PRIMARY KEY, actor_role varchar(32), action varchar(128), extra jsonb);
		INSERT INTO accounts VALUES (1, 'openai');
	`)
	require.NoError(t, err)
	return db
}

func readGPT63RecalcState(t *testing.T, db *sql.DB) gpt63RecalcState {
	t.Helper()
	return readGPT63RecalcStateKey(t, db, gpt63RecalcKey)
}

func readGPT63RecalcStateKey(t *testing.T, db *sql.DB, key string) gpt63RecalcState {
	t.Helper()
	var raw []byte
	require.NoError(t, db.QueryRow("SELECT value FROM settings WHERE key = $1", key).Scan(&raw))
	var state gpt63RecalcState
	require.NoError(t, json.Unmarshal(raw, &state))
	return state
}

func assertGPT63Counters(t *testing.T, db *sql.DB, daily, weekly, monthly float64) {
	t.Helper()
	var counters [3]float64
	require.NoError(t, db.QueryRow(`
		SELECT daily_usage_usd, weekly_usage_usd, monthly_usage_usd FROM user_subscriptions WHERE id = 1
	`).Scan(&counters[0], &counters[1], &counters[2]))
	require.Equal(t, [3]float64{daily, weekly, monthly}, counters)
}

func assertGPT63ActualCost(t *testing.T, db *sql.DB, id int, want float64) {
	t.Helper()
	var cost float64
	require.NoError(t, db.QueryRow("SELECT actual_cost FROM usage_logs WHERE id = $1", id).Scan(&cost))
	require.Equal(t, want, cost, "usage log %d", id)
}

func TestGPT63AstraRecalcPostgresWindowsAndCompletion(t *testing.T) {
	db := gpt63RecalcTestDB(t)
	billing := NewBillingService(nil, nil)
	job := NewGPT63AstraRecalculation(nil, billing, NewModelPricingResolver(nil, billing), nil, nil)
	now := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	yesterday, lastWeek, lastMonth := now.AddDate(0, 0, -1), now.AddDate(0, 0, -7), now.AddDate(0, 0, -30)
	_, err := db.Exec(`
		INSERT INTO user_subscriptions (id, daily_usage_usd, weekly_usage_usd, monthly_usage_usd,
		                                 daily_window_start, weekly_window_start, monthly_window_start)
		VALUES (1, 3, 20, 30, $1, $2, $3)
	`, now, yesterday, lastWeek)
	require.NoError(t, err)
	_, err = db.Exec(`
		INSERT INTO usage_logs (id, model, requested_model, subscription_id, created_at, billing_type)
		VALUES (1, 'gpt-6.3-astra', NULL, 1, $1, 1),
		       (2, 'openai/GPT_6.3_ASTRA_2026_12_11', NULL, 1, $2, 1),
		       (3, 'gpt-6.3-astra-xhigh', NULL, 1, $3, 1),
		       (4, 'gpt-6.3-astra', NULL, NULL, $1, 0),
		       (5, 'gpt-6.2-astra', 'gpt-6.3-astra', 1, $1, 1),
		       (6, 'gpt-6.3-astra', NULL, 1, $1, 1),
		       (7, 'gpt-6.3-astra', NULL, 1, $1, 1),
		       (8, 'gpt-6.3-astra-preview', NULL, 1, $1, 1)
	`, now, yesterday, lastMonth)
	require.NoError(t, err)
	_, err = db.Exec(`
		UPDATE usage_logs SET input_cost = 0.8, total_cost = 0.8, actual_cost = 1.2 WHERE id = 6;
		UPDATE usage_logs SET input_cost = 2.6666666667, total_cost = 2.6666666667, actual_cost = 4 WHERE id = 7;
	`)
	require.NoError(t, err)

	db.SetMaxOpenConns(2)
	leader, err := db.Conn(t.Context())
	require.NoError(t, err)
	defer leader.Close()
	_, err = leader.ExecContext(t.Context(), "SELECT pg_advisory_lock($1)", gpt63RecalcLockID)
	require.NoError(t, err)
	require.ErrorIs(t, job.run(t.Context(), db), errGPT63RecalcInProgress)
	var markers int
	require.NoError(t, leader.QueryRowContext(t.Context(), "SELECT count(*) FROM settings WHERE key = $1", gpt63RecalcKey).Scan(&markers))
	require.Zero(t, markers)
	_, err = leader.ExecContext(t.Context(), "SELECT pg_advisory_unlock($1)", gpt63RecalcLockID)
	require.NoError(t, err)
	db.SetMaxIdleConns(0) // Discard the contender's session, which has the default search path.
	db.SetMaxIdleConns(1)
	require.NoError(t, leader.Close())
	db.SetMaxOpenConns(1)

	require.NoError(t, job.run(t.Context(), db))
	assertGPT63Counters(t, db, 0, 4, 14)
	for _, id := range []int{1, 2, 3, 4, 7} {
		assertGPT63ActualCost(t, db, id, 4)
	}
	assertGPT63ActualCost(t, db, 5, 12)
	assertGPT63ActualCost(t, db, 6, 1.2)
	assertGPT63ActualCost(t, db, 8, 12)
	state := readGPT63RecalcState(t, db)
	require.NotNil(t, state.CompletedAt)
	require.EqualValues(t, 8, state.Scanned)
	require.EqualValues(t, 4, state.Corrected)
	require.EqualValues(t, 1, state.Adjusted)
	require.EqualValues(t, 1, state.OutsideWindows)
	require.EqualValues(t, 1, state.NoSubscription)
	require.EqualValues(t, 1, state.NegativeDiff)
	require.Equal(t, 16.0, state.Reduced)
	require.Equal(t, 3.0, state.DailyReduced)
	require.Equal(t, 16.0, state.WeeklyReduced)
	require.Equal(t, 16.0, state.MonthlyReduced)
	require.Zero(t, state.IncreasedRows)
	var reason string
	require.NoError(t, db.QueryRow("SELECT extra->>'reason' FROM audit_logs WHERE action = $1", gpt63RecalcAuditAction).Scan(&reason))
	require.Equal(t, gpt63RecalcAuditReason, reason)

	_, err = db.Exec("INSERT INTO usage_logs (id, model, subscription_id, created_at) VALUES (9, 'gpt-6.3-astra', 1, $1)", now)
	require.NoError(t, err)
	require.NoError(t, job.run(t.Context(), db))
	assertGPT63Counters(t, db, 0, 4, 14)
	require.Equal(t, state, readGPT63RecalcState(t, db))
	assertGPT63ActualCost(t, db, 9, 12)
}

func TestGPT63AstraRecalcPostgresCrashResume(t *testing.T) {
	db := gpt63RecalcTestDB(t)
	billing := NewBillingService(nil, nil)
	job := NewGPT63AstraRecalculation(nil, billing, NewModelPricingResolver(nil, billing), nil, nil)
	_, err := db.Exec(`
		INSERT INTO user_subscriptions (id, daily_usage_usd, weekly_usage_usd, monthly_usage_usd,
		                                 daily_window_start, weekly_window_start, monthly_window_start)
		VALUES (1, 5000, 5000, 5000, NOW()-interval '1 hour', NOW()-interval '1 hour', NOW()-interval '1 hour')
	`)
	require.NoError(t, err)
	last := gpt63RecalcBatchSize + 2
	_, err = db.Exec(`
		INSERT INTO usage_logs (id, model, subscription_id, created_at)
		SELECT id, 'gpt-6.3-astra', 1, NOW() FROM generate_series(1, $1) AS id
	`, last)
	require.NoError(t, err)
	_, err = db.Exec(fmt.Sprintf("ALTER TABLE usage_logs ADD CONSTRAINT reject_last_correction CHECK (id <> %d OR actual_cost = 12)", last))
	require.NoError(t, err)
	require.ErrorContains(t, job.run(t.Context(), db), "reject_last_correction")
	state := readGPT63RecalcState(t, db)
	require.Nil(t, state.CompletedAt)
	require.EqualValues(t, gpt63RecalcBatchSize, state.LastID)
	require.EqualValues(t, last, state.ThroughID)
	assertGPT63Counters(t, db, 3400, 3400, 3400)
	assertGPT63ActualCost(t, db, 1, 4)
	assertGPT63ActualCost(t, db, last-1, 12)

	_, err = db.Exec("ALTER TABLE usage_logs DROP CONSTRAINT reject_last_correction")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO usage_logs (id, model, subscription_id, created_at) VALUES ($1, 'gpt-6.3-astra', 1, NOW())", last+1)
	require.NoError(t, err)
	require.NoError(t, job.run(t.Context(), db))
	assertGPT63Counters(t, db, 3384, 3384, 3384)
	state = readGPT63RecalcState(t, db)
	require.NotNil(t, state.CompletedAt)
	require.EqualValues(t, last, state.Corrected)
	require.EqualValues(t, 1, state.Adjusted)
	assertGPT63ActualCost(t, db, last, 4)
	assertGPT63ActualCost(t, db, last+1, 12)
	var auditCount int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM audit_logs WHERE action = $1", gpt63RecalcAuditAction).Scan(&auditCount))
	require.Equal(t, 1, auditCount)
}

func TestGPT63AstraRecalcV3PostgresReducesOnly(t *testing.T) {
	db := gpt63RecalcTestDB(t)
	billing := NewBillingService(nil, nil)
	job := NewGPT63AstraRecalculation(nil, billing, NewModelPricingResolver(nil, billing), nil, nil).withSpec(gpt63RecalcV3)
	now := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	yesterday, lastWeek, lastMonth := now.AddDate(0, 0, -1), now.AddDate(0, 0, -7), now.AddDate(0, 0, -30)
	_, err := db.Exec(`
		INSERT INTO user_subscriptions (id, daily_usage_usd, weekly_usage_usd, monthly_usage_usd,
		                                 daily_window_start, weekly_window_start, monthly_window_start)
		VALUES (1, 3, 20, 30, $1, $2, $3)
	`, now, yesterday, lastWeek)
	require.NoError(t, err)
	// Rows 1-4 were billed at two thirds (actual 8), row 5 at the full 6.2 price
	// (actual 12, the column defaults), row 6 already at one third (actual 4).
	_, err = db.Exec(`
		INSERT INTO usage_logs (id, model, subscription_id, created_at, billing_type)
		VALUES (1, 'gpt-6.3-astra', 1, $1, 1),
		       (2, 'gpt-6.3-astra', 1, $2, 1),
		       (3, 'gpt-6.3-astra', 1, $3, 1),
		       (4, 'gpt-6.3-astra', NULL, $1, 0),
		       (5, 'gpt-6.3-astra', 1, $1, 1),
		       (6, 'gpt-6.3-astra', 1, $1, 1);
		UPDATE usage_logs SET input_cost = 5.3333333333, total_cost = 5.3333333333, actual_cost = 8 WHERE id <= 4;
		UPDATE usage_logs SET input_cost = 2.6666666667, total_cost = 2.6666666667, actual_cost = 4 WHERE id = 6;
	`, now, yesterday, lastMonth)
	require.NoError(t, err)

	require.NoError(t, job.run(t.Context(), db))
	// Row 1 removes 3 daily and 4 weekly/monthly, row 2 removes 4 weekly/monthly,
	// row 5 removes 8 weekly/monthly; row 3 is outside every window.
	assertGPT63Counters(t, db, 0, 4, 14)
	for id := 1; id <= 6; id++ {
		assertGPT63ActualCost(t, db, id, 4)
	}
	state := readGPT63RecalcStateKey(t, db, gpt63RecalcV3.key)
	require.NotNil(t, state.CompletedAt)
	require.EqualValues(t, 6, state.Scanned)
	require.EqualValues(t, 5, state.Corrected)
	require.Zero(t, state.IncreasedRows)
	require.Zero(t, state.Increased)
	require.Equal(t, 16.0, state.Reduced)
	require.Equal(t, 3.0, state.DailyReduced)
	require.Equal(t, 16.0, state.WeeklyReduced)
	require.Equal(t, 16.0, state.MonthlyReduced)
	require.EqualValues(t, 1, state.OutsideWindows)
	require.EqualValues(t, 1, state.NoSubscription)
	require.Zero(t, state.NegativeDiff)
	require.EqualValues(t, 1, state.Adjusted)
	var markers int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM settings WHERE key IN ($1, $2)", gpt63RecalcKey, gpt63RecalcV2.key).Scan(&markers))
	require.Zero(t, markers, "v3 keeps its own progress key")
	var audits int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM audit_logs WHERE action = $1", gpt63RecalcV3.auditAction).Scan(&audits))
	require.Equal(t, 1, audits)

	// A completed run leaves later rows alone.
	_, err = db.Exec("INSERT INTO usage_logs (id, model, subscription_id, created_at, input_cost, total_cost, actual_cost) VALUES (7, 'gpt-6.3-astra', 1, $1, 5.3333333333, 5.3333333333, 8)", now)
	require.NoError(t, err)
	require.NoError(t, job.run(t.Context(), db))
	assertGPT63Counters(t, db, 0, 4, 14)
	assertGPT63ActualCost(t, db, 7, 8)
}
