package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type subscriptionResetScheduleRepository struct {
	db *sql.DB
}

// NewSubscriptionResetScheduleRepository stores admin-scheduled subscription quota resets.
func NewSubscriptionResetScheduleRepository(db *sql.DB) service.SubscriptionResetScheduleRepository {
	return &subscriptionResetScheduleRepository{db: db}
}

const subscriptionResetScheduleColumns = `id, run_at, reset_daily, reset_weekly, reset_monthly, status,
	affected_count, failed_count, error_message, created_by, created_by_email, created_at, started_at, finished_at, source`

func scanSubscriptionResetSchedule(row rowScanner) (*service.SubscriptionResetSchedule, error) {
	var (
		s          service.SubscriptionResetSchedule
		createdBy  sql.NullInt64
		startedAt  sql.NullTime
		finishedAt sql.NullTime
	)
	if err := row.Scan(&s.ID, &s.RunAt, &s.ResetDaily, &s.ResetWeekly, &s.ResetMonthly, &s.Status,
		&s.AffectedCount, &s.FailedCount, &s.ErrorMessage, &createdBy, &s.CreatedByEmail, &s.CreatedAt, &startedAt, &finishedAt, &s.Source); err != nil {
		return nil, err
	}
	if createdBy.Valid {
		v := createdBy.Int64
		s.CreatedBy = &v
	}
	if startedAt.Valid {
		v := startedAt.Time
		s.StartedAt = &v
	}
	if finishedAt.Valid {
		v := finishedAt.Time
		s.FinishedAt = &v
	}
	return &s, nil
}

func (r *subscriptionResetScheduleRepository) Create(ctx context.Context, schedule *service.SubscriptionResetSchedule) error {
	row := r.db.QueryRowContext(ctx, `INSERT INTO subscription_reset_schedules
		(run_at, reset_daily, reset_weekly, reset_monthly, status, created_by, created_by_email)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+subscriptionResetScheduleColumns,
		schedule.RunAt, schedule.ResetDaily, schedule.ResetWeekly, schedule.ResetMonthly, schedule.Status, schedule.CreatedBy, schedule.CreatedByEmail)
	created, err := scanSubscriptionResetSchedule(row)
	if err != nil {
		return err
	}
	*schedule = *created
	return nil
}

func (r *subscriptionResetScheduleRepository) CreateIfAbsent(ctx context.Context, schedule *service.SubscriptionResetSchedule) (bool, error) {
	if schedule.Source == "" {
		return false, errors.New("subscription reset schedule source is required")
	}
	row := r.db.QueryRowContext(ctx, `INSERT INTO subscription_reset_schedules
		(run_at, reset_daily, reset_weekly, reset_monthly, status, created_by, created_by_email, source)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (source) WHERE source <> '' DO NOTHING
		RETURNING `+subscriptionResetScheduleColumns,
		schedule.RunAt, schedule.ResetDaily, schedule.ResetWeekly, schedule.ResetMonthly, schedule.Status, schedule.CreatedBy, schedule.CreatedByEmail, schedule.Source)
	created, err := scanSubscriptionResetSchedule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	*schedule = *created
	return true, nil
}

func (r *subscriptionResetScheduleRepository) List(ctx context.Context, limit int) ([]service.SubscriptionResetSchedule, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+subscriptionResetScheduleColumns+`
		FROM subscription_reset_schedules
		ORDER BY (status = 'pending') DESC,
			CASE WHEN status = 'pending' THEN run_at END ASC,
			created_at DESC, id DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.SubscriptionResetSchedule, 0)
	for rows.Next() {
		s, err := scanSubscriptionResetSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

func (r *subscriptionResetScheduleRepository) Cancel(ctx context.Context, id int64) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE subscription_reset_schedules
		SET status = 'canceled', finished_at = NOW()
		WHERE id = $1 AND status = 'pending'`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *subscriptionResetScheduleRepository) Exists(ctx context.Context, id int64) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM subscription_reset_schedules WHERE id = $1)`, id).Scan(&exists)
	return exists, err
}

func (r *subscriptionResetScheduleRepository) ClaimDue(ctx context.Context, now time.Time) (*service.SubscriptionResetSchedule, error) {
	row := r.db.QueryRowContext(ctx, `UPDATE subscription_reset_schedules
		SET status = 'running', started_at = $1
		WHERE id = (
			SELECT id FROM subscription_reset_schedules
			WHERE status = 'pending' AND run_at <= $1
			ORDER BY run_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+subscriptionResetScheduleColumns, now)
	s, err := scanSubscriptionResetSchedule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

func (r *subscriptionResetScheduleRepository) Finish(ctx context.Context, id int64, status string, affected, failed int, message string, finishedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE subscription_reset_schedules
		SET status = $2, affected_count = $3, failed_count = $4, error_message = $5, finished_at = $6
		WHERE id = $1 AND status = 'running'`, id, status, affected, failed, message, finishedAt)
	return err
}

func (r *subscriptionResetScheduleRepository) FailStale(ctx context.Context, cutoff time.Time, message string) (int, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE subscription_reset_schedules
		SET status = 'failed', error_message = $2, finished_at = NOW()
		WHERE status = 'running' AND started_at < $1`, cutoff, message)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func (r *subscriptionResetScheduleRepository) ListActiveSubscriptionIDs(ctx context.Context, now time.Time) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM user_subscriptions
		WHERE status = $1 AND expires_at > $2 AND deleted_at IS NULL
		ORDER BY id`, service.SubscriptionStatusActive, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
