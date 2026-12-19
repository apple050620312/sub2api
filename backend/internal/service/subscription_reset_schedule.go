package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	SubscriptionResetScheduleStatusPending   = "pending"
	SubscriptionResetScheduleStatusRunning   = "running"
	SubscriptionResetScheduleStatusCompleted = "completed"
	SubscriptionResetScheduleStatusFailed    = "failed"
	SubscriptionResetScheduleStatusCanceled  = "canceled"

	subscriptionResetScheduleInterval = 30 * time.Second
	// A run never takes longer than this; a schedule still "running" after
	// subscriptionResetScheduleStaleAfter is assumed to belong to a crashed instance.
	subscriptionResetScheduleRunTimeout = 10 * time.Minute
	subscriptionResetScheduleStaleAfter = 15 * time.Minute
	subscriptionResetScheduleMaxAhead   = 366 * 24 * time.Hour
	subscriptionResetScheduleListLimit  = 50
)

var (
	ErrSubscriptionResetScheduleNotFound   = infraerrors.NotFound("SUBSCRIPTION_RESET_SCHEDULE_NOT_FOUND", "subscription reset schedule not found")
	ErrSubscriptionResetScheduleNotPending = infraerrors.Conflict("SUBSCRIPTION_RESET_SCHEDULE_NOT_PENDING", "only pending schedules can be canceled")
	ErrSubscriptionResetScheduleWindow     = infraerrors.BadRequest("SUBSCRIPTION_RESET_SCHEDULE_WINDOW_REQUIRED", "select at least one of daily, weekly or monthly")
	ErrSubscriptionResetScheduleRunAt      = infraerrors.BadRequest("SUBSCRIPTION_RESET_SCHEDULE_RUN_AT_INVALID", "run_at must be in the future and within one year")
)

// SubscriptionResetSchedule is an admin-scheduled quota reset for every active subscription.
type SubscriptionResetSchedule struct {
	ID             int64     `json:"id"`
	RunAt          time.Time `json:"run_at"`
	ResetDaily     bool      `json:"reset_daily"`
	ResetWeekly    bool      `json:"reset_weekly"`
	ResetMonthly   bool      `json:"reset_monthly"`
	Status         string    `json:"status"`
	AffectedCount  int       `json:"affected_count"`
	FailedCount    int       `json:"failed_count"`
	ErrorMessage   string    `json:"error_message"`
	CreatedBy      *int64    `json:"created_by,omitempty"`
	CreatedByEmail string    `json:"created_by_email"`
	// Source identifies an automatic trigger (for example "telegram:willcodexreset:371");
	// empty for schedules an admin created by hand. Non-empty sources are unique.
	Source     string     `json:"source"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// SubscriptionResetScheduleRepository persists schedules. ClaimDue must be safe to
// call from several instances at once: each due schedule is returned to one caller only.
type SubscriptionResetScheduleRepository interface {
	Create(ctx context.Context, schedule *SubscriptionResetSchedule) error
	// CreateIfAbsent inserts a schedule with a non-empty Source unless one with the
	// same Source already exists; it reports whether a row was inserted.
	CreateIfAbsent(ctx context.Context, schedule *SubscriptionResetSchedule) (bool, error)
	List(ctx context.Context, limit int) ([]SubscriptionResetSchedule, error)
	// Cancel marks a pending schedule canceled; it reports whether a row changed.
	Cancel(ctx context.Context, id int64) (bool, error)
	Exists(ctx context.Context, id int64) (bool, error)
	// ClaimDue moves the oldest due pending schedule to running and returns it, or nil.
	ClaimDue(ctx context.Context, now time.Time) (*SubscriptionResetSchedule, error)
	Finish(ctx context.Context, id int64, status string, affected, failed int, message string, finishedAt time.Time) error
	// FailStale marks running schedules started before cutoff as failed.
	FailStale(ctx context.Context, cutoff time.Time, message string) (int, error)
	ListActiveSubscriptionIDs(ctx context.Context, now time.Time) ([]int64, error)
}

type subscriptionQuotaResetter interface {
	AdminResetQuota(ctx context.Context, subscriptionID int64, resetDaily, resetWeekly, resetMonthly bool) (*UserSubscription, error)
}

// CreateSubscriptionResetScheduleInput is what an admin submits.
type CreateSubscriptionResetScheduleInput struct {
	RunAt          time.Time
	ResetDaily     bool
	ResetWeekly    bool
	ResetMonthly   bool
	ActorUserID    int64
	ActorUserEmail string
}

// SubscriptionResetScheduleService stores schedules and runs them when due.
type SubscriptionResetScheduleService struct {
	repo  SubscriptionResetScheduleRepository
	subs  subscriptionQuotaResetter
	audit *AuditLogService
	now   func() time.Time

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	start  sync.Once
	stop   sync.Once
}

func NewSubscriptionResetScheduleService(repo SubscriptionResetScheduleRepository, subs subscriptionQuotaResetter, audit *AuditLogService) *SubscriptionResetScheduleService {
	ctx, cancel := context.WithCancel(context.Background())
	return &SubscriptionResetScheduleService{repo: repo, subs: subs, audit: audit, now: time.Now, ctx: ctx, cancel: cancel}
}

// ProvideSubscriptionResetScheduleService builds the service and starts its scanner.
func ProvideSubscriptionResetScheduleService(repo SubscriptionResetScheduleRepository, subs *SubscriptionService, audit *AuditLogService) *SubscriptionResetScheduleService {
	svc := NewSubscriptionResetScheduleService(repo, subs, audit)
	svc.Start()
	return svc
}

func (s *SubscriptionResetScheduleService) Create(ctx context.Context, in CreateSubscriptionResetScheduleInput) (*SubscriptionResetSchedule, error) {
	schedule, err := s.newSchedule(in)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, schedule); err != nil {
		return nil, err
	}
	return schedule, nil
}

// CreateFromSource creates a schedule for an automatic trigger. A second call with the
// same source creates nothing and reports created=false.
func (s *SubscriptionResetScheduleService) CreateFromSource(ctx context.Context, source string, in CreateSubscriptionResetScheduleInput) (*SubscriptionResetSchedule, bool, error) {
	if strings.TrimSpace(source) == "" {
		return nil, false, fmt.Errorf("subscription reset schedule source is required")
	}
	schedule, err := s.newSchedule(in)
	if err != nil {
		return nil, false, err
	}
	schedule.Source = source
	created, err := s.repo.CreateIfAbsent(ctx, schedule)
	if err != nil {
		return nil, false, err
	}
	if !created {
		return nil, false, nil
	}
	return schedule, true, nil
}

func (s *SubscriptionResetScheduleService) newSchedule(in CreateSubscriptionResetScheduleInput) (*SubscriptionResetSchedule, error) {
	if !in.ResetDaily && !in.ResetWeekly && !in.ResetMonthly {
		return nil, ErrSubscriptionResetScheduleWindow
	}
	now := s.now()
	runAt := in.RunAt.UTC().Truncate(time.Minute)
	if !runAt.After(now) || runAt.After(now.Add(subscriptionResetScheduleMaxAhead)) {
		return nil, ErrSubscriptionResetScheduleRunAt
	}
	schedule := &SubscriptionResetSchedule{
		RunAt:          runAt,
		ResetDaily:     in.ResetDaily,
		ResetWeekly:    in.ResetWeekly,
		ResetMonthly:   in.ResetMonthly,
		Status:         SubscriptionResetScheduleStatusPending,
		CreatedByEmail: in.ActorUserEmail,
	}
	if in.ActorUserID > 0 {
		actor := in.ActorUserID
		schedule.CreatedBy = &actor
	}
	return schedule, nil
}

func (s *SubscriptionResetScheduleService) List(ctx context.Context) ([]SubscriptionResetSchedule, error) {
	return s.repo.List(ctx, subscriptionResetScheduleListLimit)
}

func (s *SubscriptionResetScheduleService) Cancel(ctx context.Context, id int64) error {
	changed, err := s.repo.Cancel(ctx, id)
	if err != nil {
		return err
	}
	if changed {
		return nil
	}
	exists, err := s.repo.Exists(ctx, id)
	if err != nil {
		return err
	}
	if !exists {
		return ErrSubscriptionResetScheduleNotFound
	}
	return ErrSubscriptionResetScheduleNotPending
}

func (s *SubscriptionResetScheduleService) Start() {
	if s == nil || s.repo == nil || s.subs == nil {
		return
	}
	s.start.Do(func() {
		s.wg.Add(1)
		go s.loop()
	})
}

func (s *SubscriptionResetScheduleService) Stop() {
	if s == nil {
		return
	}
	s.stop.Do(func() {
		s.cancel()
		s.wg.Wait()
	})
}

func (s *SubscriptionResetScheduleService) loop() {
	defer s.wg.Done()
	ticker := time.NewTicker(subscriptionResetScheduleInterval)
	defer ticker.Stop()
	for {
		if err := s.RunDue(s.ctx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("subscription_reset_schedule_scan_failed", "error", err)
		}
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunDue executes every schedule whose time has come. Overdue schedules (for
// example after downtime) still run once; interrupted runs are not retried
// because usage recorded after the reset would be cleared a second time.
func (s *SubscriptionResetScheduleService) RunDue(ctx context.Context) error {
	now := s.now()
	if n, err := s.repo.FailStale(ctx, now.Add(-subscriptionResetScheduleStaleAfter), "interrupted before completion; not retried automatically"); err != nil {
		return err
	} else if n > 0 {
		slog.Warn("subscription_reset_schedule_marked_stale", "count", n)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		schedule, err := s.repo.ClaimDue(ctx, s.now())
		if err != nil {
			return err
		}
		if schedule == nil {
			return nil
		}
		s.execute(ctx, schedule)
	}
}

func (s *SubscriptionResetScheduleService) execute(parent context.Context, schedule *SubscriptionResetSchedule) {
	ctx, cancel := context.WithTimeout(parent, subscriptionResetScheduleRunTimeout)
	defer cancel()

	status := SubscriptionResetScheduleStatusCompleted
	affected, failed := 0, 0
	var message string
	ids, err := s.repo.ListActiveSubscriptionIDs(ctx, s.now())
	if err != nil {
		status = SubscriptionResetScheduleStatusFailed
		message = "list active subscriptions: " + err.Error()
	} else {
		var firstErr error
		for _, id := range ids {
			if ctx.Err() != nil {
				failed += len(ids) - affected - failed
				firstErr = ctx.Err()
				break
			}
			_, resetErr := s.subs.AdminResetQuota(ctx, id, schedule.ResetDaily, schedule.ResetWeekly, schedule.ResetMonthly)
			switch {
			case resetErr == nil:
				affected++
			case errors.Is(resetErr, ErrSubscriptionNotFound):
				// Removed between listing and reset; nothing to do.
			default:
				failed++
				if firstErr == nil {
					firstErr = resetErr
				}
			}
		}
		if failed > 0 {
			message = fmt.Sprintf("%d subscription(s) failed: %v", failed, firstErr)
			if affected == 0 {
				status = SubscriptionResetScheduleStatusFailed
			}
		}
	}

	// Record the outcome even when the parent context is shutting down.
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer finishCancel()
	if err := s.repo.Finish(finishCtx, schedule.ID, status, affected, failed, truncateResetScheduleMessage(message), s.now()); err != nil {
		slog.Error("subscription_reset_schedule_finish_failed", "schedule_id", schedule.ID, "error", err)
	}
	slog.Info("subscription_reset_schedule_executed", "schedule_id", schedule.ID, "status", status, "affected", affected, "failed", failed)
	s.audit.Record(&AuditLog{
		ActorEmail: "system",
		ActorRole:  "system",
		AuthMethod: "system",
		Action:     "system.subscription.reset_schedule.execute",
		Method:     "SYSTEM",
		Path:       fmt.Sprintf("/system/subscriptions/reset-schedules/%d", schedule.ID),
		StatusCode: resetScheduleAuditStatus(status),
		Extra: map[string]any{
			"schedule_id":   schedule.ID,
			"run_at":        schedule.RunAt,
			"reset_daily":   schedule.ResetDaily,
			"reset_weekly":  schedule.ResetWeekly,
			"reset_monthly": schedule.ResetMonthly,
			"affected":      affected,
			"failed":        failed,
			"status":        status,
		},
	})
}

func resetScheduleAuditStatus(status string) int {
	if status == SubscriptionResetScheduleStatusCompleted {
		return 200
	}
	return 500
}

func truncateResetScheduleMessage(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 1000 {
		return message[:1000]
	}
	return message
}
