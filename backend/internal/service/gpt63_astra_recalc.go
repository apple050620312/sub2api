package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/lib/pq"
)

const (
	gpt63RecalcKey               = "gpt63_astra_price_recalc_v1"
	gpt63RecalcLockID      int64 = 736242163358846303
	gpt63RecalcAuditAction       = "subscription.gpt63_astra_price_recalc"
	gpt63RecalcAuditReason       = "GPT-6.3 Astra 價格調整，減少訂閱已用量"
	gpt63RecalcBatchSize         = 200
	gpt63RecalcScanPage          = 10000
)

// GPT63AstraRecalculation is the one-time startup job for the Astra price cut.
type GPT63AstraRecalculation struct {
	cfg           *config.Config
	billing       *BillingService
	resolver      *ModelPricingResolver
	groups        GroupRepository
	subscriptions *SubscriptionService
}

func NewGPT63AstraRecalculation(cfg *config.Config, billing *BillingService, resolver *ModelPricingResolver, groups GroupRepository, subscriptions *SubscriptionService) *GPT63AstraRecalculation {
	return &GPT63AstraRecalculation{cfg: cfg, billing: billing, resolver: resolver, groups: groups, subscriptions: subscriptions}
}

func (r *GPT63AstraRecalculation) Run(ctx context.Context) {
	err := r.runWithDedicatedConnection(ctx)
	if err != nil {
		slog.Error("gpt63_astra_price_recalc_failed", "error", err)
	}
}

func (r *GPT63AstraRecalculation) runWithDedicatedConnection(ctx context.Context) error {
	// The session lock and all batches share this connection. Keep the regular
	// pool available for live requests, even when its configured limit is one.
	connector, err := pq.NewConnector(r.cfg.Database.DSNWithTimezone(r.cfg.Timezone))
	if err != nil {
		return err
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()
	return r.run(ctx, db)
}

type gpt63RecalcState struct {
	StartedAt   time.Time  `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	ThroughID   int64      `json:"through_usage_id"`
	LastID      int64      `json:"last_usage_id"`

	Scanned          int64   `json:"rows_scanned"`
	Corrected        int64   `json:"rows_corrected"`
	Adjusted         int64   `json:"subscriptions_adjusted"`
	Reduced          float64 `json:"usage_reduced_usd"`
	DailyReduced     float64 `json:"daily_reduced_usd"`
	WeeklyReduced    float64 `json:"weekly_reduced_usd"`
	MonthlyReduced   float64 `json:"monthly_reduced_usd"`
	OutsideWindows   int64   `json:"rows_outside_current_windows"`
	NegativeDiff     int64   `json:"rows_negative_diff"`
	NoSubscription   int64   `json:"rows_without_subscription_billing"`
	SubscriptionGone int64   `json:"rows_subscription_missing"`
	AmbiguousModel   int64   `json:"rows_ambiguous_billing_model"`
	NonToken         int64   `json:"rows_non_token"`
}

func (state gpt63RecalcState) log(message string) {
	slog.Info(message,
		"last_usage_id", state.LastID, "through_usage_id", state.ThroughID,
		"rows_scanned", state.Scanned, "rows_corrected", state.Corrected,
		"subscriptions_adjusted", state.Adjusted, "usage_reduced_usd", state.Reduced,
		"daily_reduced_usd", state.DailyReduced, "weekly_reduced_usd", state.WeeklyReduced,
		"monthly_reduced_usd", state.MonthlyReduced, "rows_outside_current_windows", state.OutsideWindows,
		"rows_negative_diff", state.NegativeDiff, "rows_without_subscription_billing", state.NoSubscription,
		"rows_subscription_missing", state.SubscriptionGone, "rows_ambiguous_billing_model", state.AmbiguousModel,
		"rows_non_token", state.NonToken,
	)
}

func (r *GPT63AstraRecalculation) run(ctx context.Context, db *sql.DB) error {
	startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := db.Conn(startCtx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	var acquired bool
	if err := conn.QueryRowContext(startCtx, "SELECT pg_try_advisory_lock($1)", gpt63RecalcLockID).Scan(&acquired); err != nil {
		// The server might have granted the lock before losing the response.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		return err
	}
	if !acquired {
		slog.Info("gpt63_astra_price_recalc_in_progress")
		return nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", gpt63RecalcLockID); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()

	state, err := loadGPT63RecalcState(startCtx, conn)
	if err != nil {
		return err
	}
	if state.CompletedAt != nil {
		slog.Info("gpt63_astra_price_recalc_skipped", "completed_at", state.CompletedAt)
		return nil
	}
	state.log("gpt63_astra_price_recalc_started")
	for state.LastID < state.ThroughID {
		batchCtx, cancel := context.WithTimeout(ctx, time.Minute)
		err := r.processBatch(batchCtx, conn, &state)
		cancel()
		if err != nil {
			return fmt.Errorf("處理 Astra 用量批次（最後完成的 ID %d）: %w", state.LastID, err)
		}
		state.log("gpt63_astra_price_recalc_batch")
	}
	if err := r.invalidateCaches(ctx, conn); err != nil {
		return fmt.Errorf("清除訂閱用量快取: %w", err)
	}

	finishCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	completedAt := time.Now().UTC()
	state.CompletedAt = &completedAt
	if err := saveGPT63RecalcState(finishCtx, conn, state); err != nil {
		return err
	}
	state.log("gpt63_astra_price_recalc_completed")
	return nil
}

func loadGPT63RecalcState(ctx context.Context, conn *sql.Conn) (gpt63RecalcState, error) {
	var state gpt63RecalcState
	var encoded []byte
	err := conn.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = $1", gpt63RecalcKey).Scan(&encoded)
	if err == nil {
		if err := json.Unmarshal(encoded, &state); err != nil {
			return state, fmt.Errorf("讀取 Astra 回算進度: %w", err)
		}
		return state, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}

	// The first startup's committed history defines the scope. Persist its high
	// water mark so resuming the job does not pull in newly billed requests.
	err = conn.QueryRowContext(ctx, "SELECT NOW(), COALESCE(MAX(id), 0) FROM usage_logs").Scan(&state.StartedAt, &state.ThroughID)
	if err != nil {
		return state, err
	}
	return state, saveGPT63RecalcState(ctx, conn, state)
}

type gpt63StateWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func saveGPT63RecalcState(ctx context.Context, db gpt63StateWriter, state gpt63RecalcState) error {
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, gpt63RecalcKey, string(encoded))
	return err
}

func loadGPT63UsageBatch(ctx context.Context, conn *sql.Conn, state gpt63RecalcState) ([]gpt63AstraUsage, int64, error) {
	// Bound a scan even if the database has a large gap between Astra requests.
	// GPT63ModelID validates the exact spelling in Go. The substring here only
	// prefilters all possible spellings including case, dates, and path prefixes.
	var throughID int64
	err := conn.QueryRowContext(ctx, `
		SELECT COALESCE((SELECT id FROM usage_logs WHERE id > $1 AND id <= $2
		                 ORDER BY id OFFSET $3 LIMIT 1), $2)
	`, state.LastID, state.ThroughID, gpt63RecalcScanPage-1).Scan(&throughID)
	if err != nil {
		return nil, 0, err
	}
	rows, err := conn.QueryContext(ctx, `
		SELECT u.id, u.user_id, u.account_id, u.model, COALESCE(u.requested_model, ''),
		       u.upstream_model, u.upstream_response_model, u.model_mapping_chain,
		       u.group_id, u.subscription_id, u.channel_id, u.billing_type, u.billing_mode,
		       u.created_at, u.service_tier, u.reasoning_effort, u.long_context_billing_applied,
		       u.rate_multiplier, u.account_stats_cost, u.image_count,
		       u.input_tokens, u.output_tokens, u.cache_creation_tokens, u.cache_read_tokens,
		       u.cache_creation_5m_tokens, u.cache_creation_1h_tokens, u.cache_creation_30m_tokens, u.cache_creation_12h_tokens,
		       u.image_input_tokens, u.image_output_tokens, COALESCE((u.image_size_breakdown->>'image_cache_read_tokens')::int, 0),
		       u.input_cost, u.output_cost, u.cache_creation_cost, u.cache_read_cost,
		       u.image_input_cost, u.image_output_cost, u.total_cost, u.actual_cost,
		       COALESCE(c.billing_model_source, ''),
		       u.channel_id IS NOT NULL AND (c.id IS NULL OR c.updated_at > u.created_at), a.platform
		FROM usage_logs u
		JOIN accounts a ON a.id = u.account_id
		LEFT JOIN channels c ON c.id = u.channel_id
		WHERE u.id > $1 AND u.id <= $2 AND u.created_at <= $5 AND
		    (u.model ILIKE $3 OR u.requested_model ILIKE $3 OR u.upstream_model ILIKE $3
		     OR u.model_mapping_chain ILIKE $3 OR u.upstream_response_model ILIKE $3)
		ORDER BY u.id LIMIT $4
	`, state.LastID, throughID, "%6.3%astra%", gpt63RecalcBatchSize, state.StartedAt)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	var batch []gpt63AstraUsage
	for rows.Next() {
		var row gpt63AstraUsage
		tokens, old := &row.Tokens, &row.OldCost
		if err := rows.Scan(
			&row.ID, &row.UserID, &row.AccountID, &row.Model, &row.RequestedModel,
			&row.UpstreamModel, &row.UpstreamResponseModel, &row.ModelMappingChain,
			&row.GroupID, &row.SubscriptionID, &row.ChannelID, &row.BillingType, &row.BillingMode,
			&row.CreatedAt, &row.ServiceTier, &row.ReasoningEffort, &row.LongContextBillingApplied,
			&row.RateMultiplier, &row.AccountStatsCost, &row.ImageCount,
			&tokens.InputTokens, &tokens.OutputTokens, &tokens.CacheCreationTokens, &tokens.CacheReadTokens,
			&tokens.CacheCreation5mTokens, &tokens.CacheCreation1hTokens, &tokens.CacheCreation30mTokens, &tokens.CacheCreation12hTokens,
			&tokens.ImageInputTokens, &tokens.ImageOutputTokens, &tokens.ImageCacheReadTokens,
			&old.InputCost, &old.OutputCost, &old.CacheCreationCost, &old.CacheReadCost,
			&old.ImageInputCost, &old.ImageOutputCost, &old.TotalCost, &old.ActualCost,
			&row.ChannelBillingSource, &row.ChannelPolicyUncertain, &row.AccountPlatform,
		); err != nil {
			return nil, 0, err
		}
		batch = append(batch, row)
	}
	if len(batch) == gpt63RecalcBatchSize {
		throughID = batch[len(batch)-1].ID
	}
	return batch, throughID, rows.Err()
}

type gpt63Correction struct {
	row         *gpt63AstraUsage
	cost        *CostBreakdown
	accountCost *float64
	diff        float64
}

func (r *GPT63AstraRecalculation) processBatch(ctx context.Context, conn *sql.Conn, state *gpt63RecalcState) error {
	batch, throughID, err := loadGPT63UsageBatch(ctx, conn, *state)
	if err != nil {
		return err
	}
	next := *state
	next.LastID = throughID
	next.Scanned += int64(len(batch))
	var corrections []gpt63Correction
	groups := make(map[int64]*Group)
	for i := range batch {
		row := &batch[i]
		var group *Group
		if row.GroupID != nil {
			id := *row.GroupID
			var loaded bool
			group, loaded = groups[id]
			if !loaded {
				group, err = r.groups.GetByID(ctx, id)
				if err != nil && !errors.Is(err, ErrGroupNotFound) {
					return err
				}
				groups[id] = group
			}
		}
		pricingCtx := usagePricingContext(ctx, &APIKey{Group: group}, row.AccountPlatform)
		model, ambiguous := row.resolvedBillingModel(pricingCtx, r.billing, r.resolver, group)
		if ambiguous {
			next.AmbiguousModel++
		}
		if model == "" {
			continue
		}
		if row.BillingType != BillingTypeSubscription || row.SubscriptionID == nil {
			next.NoSubscription++
		}
		if mode := optionalStringValue(row.BillingMode); mode != "" && mode != string(BillingModeToken) {
			next.NonToken++
			continue
		}
		cost, err := row.reprice(pricingCtx, r.billing, r.resolver, group, model)
		if err != nil {
			return fmt.Errorf("回算 usage_logs.id=%d: %w", row.ID, err)
		}
		if cost == nil {
			continue
		}
		diff := gpt63USD(row.OldCost.ActualCost - cost.ActualCost)
		if diff < 0 {
			next.NegativeDiff++
			continue
		}
		var channel *Channel
		if row.AccountStatsCost != nil && group != nil && r.resolver.channelService != nil {
			channel, err = r.resolver.channelService.GetChannelForGroup(pricingCtx, group.ID)
			if err != nil {
				return err
			}
		}
		accountCost := row.repriceAccountStats(r.billing, channel, group, cost)
		corrections = append(corrections, gpt63Correction{row: row, cost: cost, accountCost: accountCost, diff: diff})
	}
	if err := commitGPT63Batch(ctx, conn, &next, corrections); err != nil {
		return err
	}
	*state = next
	return nil
}

func commitGPT63Batch(ctx context.Context, conn *sql.Conn, next *gpt63RecalcState, corrections []gpt63Correction) error {
	// Lock subscriptions in a consistent order across batches.
	sort.SliceStable(corrections, func(i, j int) bool {
		subscriptionID := func(row *gpt63AstraUsage) int64 {
			if row.SubscriptionID == nil {
				return 0
			}
			return *row.SubscriptionID
		}
		return subscriptionID(corrections[i].row) < subscriptionID(corrections[j].row)
	})
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, change := range corrections {
		if err := change.apply(ctx, tx, next); err != nil {
			return fmt.Errorf("修正 usage_logs.id=%d: %w", change.row.ID, err)
		}
	}
	// The row cost, subscription counters, audit, and cursor commit together.
	if err := saveGPT63RecalcState(ctx, tx, *next); err != nil {
		return err
	}
	return tx.Commit()
}

func (change gpt63Correction) apply(ctx context.Context, tx *sql.Tx, state *gpt63RecalcState) error {
	row, cost := change.row, change.cost
	result, err := tx.ExecContext(ctx, `
		UPDATE usage_logs SET input_cost = $2, output_cost = $3, cache_creation_cost = $4,
			cache_read_cost = $5, image_input_cost = $6, image_output_cost = $7, total_cost = $8,
			actual_cost = $9, account_stats_cost = $10
		WHERE id = $1
	`, row.ID, cost.InputCost, cost.OutputCost, cost.CacheCreationCost, cost.CacheReadCost,
		cost.ImageInputCost, cost.ImageOutputCost, cost.TotalCost, cost.ActualCost, change.accountCost)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil || updated == 0 {
		return err
	}
	state.Corrected++
	if change.diff == 0 || row.BillingType != BillingTypeSubscription || row.SubscriptionID == nil {
		return nil
	}

	var groupID int64
	var daily, weekly, monthly float64
	var dailyStart, weeklyStart, monthlyStart *time.Time
	err = tx.QueryRowContext(ctx, `
		SELECT group_id, daily_usage_usd, weekly_usage_usd, monthly_usage_usd,
		       daily_window_start, weekly_window_start, monthly_window_start
		FROM user_subscriptions WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL FOR UPDATE
	`, *row.SubscriptionID, row.UserID).Scan(&groupID, &daily, &weekly, &monthly, &dailyStart, &weeklyStart, &monthlyStart)
	if errors.Is(err, sql.ErrNoRows) {
		state.SubscriptionGone++
		return nil
	}
	if err != nil {
		return err
	}

	dailyReduction, inDaily := gpt63WindowReduction(row.CreatedAt, dailyStart, daily, change.diff)
	weeklyReduction, inWeekly := gpt63WindowReduction(row.CreatedAt, weeklyStart, weekly, change.diff)
	monthlyReduction, inMonthly := gpt63WindowReduction(row.CreatedAt, monthlyStart, monthly, change.diff)
	if !inDaily && !inWeekly && !inMonthly {
		state.OutsideWindows++
	}
	reduction := math.Max(dailyReduction, math.Max(weeklyReduction, monthlyReduction))
	if reduction == 0 {
		return nil
	}

	// Live billing adds ActualCost (already including the customer multiplier)
	// to each window. The lock serializes this subtraction with usage and resets.
	_, err = tx.ExecContext(ctx, `
		UPDATE user_subscriptions
		SET daily_usage_usd = GREATEST(daily_usage_usd - $2::numeric, 0),
		    weekly_usage_usd = GREATEST(weekly_usage_usd - $3::numeric, 0),
		    monthly_usage_usd = GREATEST(monthly_usage_usd - $4::numeric, 0),
		    updated_at = NOW()
		WHERE id = $1
	`, *row.SubscriptionID, dailyReduction, weeklyReduction, monthlyReduction)
	if err != nil {
		return err
	}
	state.Reduced = gpt63USD(state.Reduced + reduction)
	state.DailyReduced = gpt63USD(state.DailyReduced + dailyReduction)
	state.WeeklyReduced = gpt63USD(state.WeeklyReduced + weeklyReduction)
	state.MonthlyReduced = gpt63USD(state.MonthlyReduced + monthlyReduction)

	result, err = tx.ExecContext(ctx, `
		INSERT INTO audit_logs (actor_role, action, extra)
		SELECT 'system', $1::text, jsonb_build_object('reason', $2::text, 'subscription_id', $3::bigint,
			'user_id', $4::bigint, 'group_id', $5::bigint)
		WHERE NOT EXISTS (
			SELECT 1 FROM audit_logs WHERE action = $1::text AND extra->>'subscription_id' = $3::bigint::text
		)
	`, gpt63RecalcAuditAction, gpt63RecalcAuditReason, *row.SubscriptionID, row.UserID, groupID)
	if err != nil {
		return fmt.Errorf("寫入訂閱用量稽核: %w", err)
	}
	added, err := result.RowsAffected()
	state.Adjusted += added
	return err
}

func gpt63WindowReduction(createdAt time.Time, windowStart *time.Time, usage, diff float64) (float64, bool) {
	if windowStart == nil || createdAt.Before(*windowStart) {
		return 0, false
	}
	return math.Min(math.Max(usage, 0), diff), true
}

func (r *GPT63AstraRecalculation) invalidateCaches(ctx context.Context, conn *sql.Conn) error {
	if r.subscriptions == nil {
		return nil
	}
	// The audit entries are committed with the corrections. A restart after
	// commit can still invalidate the corresponding local and Redis caches.
	var after int64
	for {
		queryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		rows, err := conn.QueryContext(queryCtx, `
			SELECT id, (extra->>'user_id')::bigint, (extra->>'group_id')::bigint
			FROM audit_logs WHERE action = $1 AND id > $2 ORDER BY id LIMIT $3
		`, gpt63RecalcAuditAction, after, gpt63RecalcBatchSize)
		if err != nil {
			cancel()
			return err
		}
		type target struct{ id, userID, groupID int64 }
		var targets []target
		for rows.Next() {
			var item target
			if err := rows.Scan(&item.id, &item.userID, &item.groupID); err != nil {
				_ = rows.Close()
				cancel()
				return err
			}
			targets = append(targets, item)
		}
		err = rows.Err()
		_ = rows.Close()
		cancel()
		if err != nil {
			return err
		}
		for _, item := range targets {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := r.subscriptions.invalidateSubscriptionCaches(item.userID, item.groupID); err != nil {
				return err
			}
			after = item.id
		}
		if len(targets) < gpt63RecalcBatchSize {
			return nil
		}
	}
}
