//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeResetScheduleRepo struct {
	schedules map[int64]*SubscriptionResetSchedule
	nextID    int64
	active    []int64
}

func newFakeResetScheduleRepo(active ...int64) *fakeResetScheduleRepo {
	return &fakeResetScheduleRepo{schedules: map[int64]*SubscriptionResetSchedule{}, active: active}
}

func (r *fakeResetScheduleRepo) Create(_ context.Context, s *SubscriptionResetSchedule) error {
	r.nextID++
	s.ID = r.nextID
	cp := *s
	r.schedules[s.ID] = &cp
	return nil
}

func (r *fakeResetScheduleRepo) CreateIfAbsent(ctx context.Context, s *SubscriptionResetSchedule) (bool, error) {
	for _, existing := range r.schedules {
		if existing.Source != "" && existing.Source == s.Source {
			return false, nil
		}
	}
	return true, r.Create(ctx, s)
}

func (r *fakeResetScheduleRepo) List(context.Context, int) ([]SubscriptionResetSchedule, error) {
	out := []SubscriptionResetSchedule{}
	for _, s := range r.schedules {
		out = append(out, *s)
	}
	return out, nil
}

func (r *fakeResetScheduleRepo) Cancel(_ context.Context, id int64) (bool, error) {
	s, ok := r.schedules[id]
	if !ok || s.Status != SubscriptionResetScheduleStatusPending {
		return false, nil
	}
	s.Status = SubscriptionResetScheduleStatusCanceled
	return true, nil
}

func (r *fakeResetScheduleRepo) Exists(_ context.Context, id int64) (bool, error) {
	_, ok := r.schedules[id]
	return ok, nil
}

func (r *fakeResetScheduleRepo) ClaimDue(_ context.Context, now time.Time) (*SubscriptionResetSchedule, error) {
	var due *SubscriptionResetSchedule
	for _, s := range r.schedules {
		if s.Status == SubscriptionResetScheduleStatusPending && !s.RunAt.After(now) && (due == nil || s.RunAt.Before(due.RunAt)) {
			due = s
		}
	}
	if due == nil {
		return nil, nil
	}
	due.Status = SubscriptionResetScheduleStatusRunning
	started := now
	due.StartedAt = &started
	cp := *due
	return &cp, nil
}

func (r *fakeResetScheduleRepo) Finish(_ context.Context, id int64, status string, affected, failed int, message string, finishedAt time.Time) error {
	s := r.schedules[id]
	s.Status, s.AffectedCount, s.FailedCount, s.ErrorMessage, s.FinishedAt = status, affected, failed, message, &finishedAt
	return nil
}

func (r *fakeResetScheduleRepo) FailStale(_ context.Context, cutoff time.Time, message string) (int, error) {
	n := 0
	for _, s := range r.schedules {
		if s.Status == SubscriptionResetScheduleStatusRunning && s.StartedAt != nil && s.StartedAt.Before(cutoff) {
			s.Status, s.ErrorMessage = SubscriptionResetScheduleStatusFailed, message
			n++
		}
	}
	return n, nil
}

func (r *fakeResetScheduleRepo) ListActiveSubscriptionIDs(context.Context, time.Time) ([]int64, error) {
	return r.active, nil
}

type resetCall struct {
	id                     int64
	daily, weekly, monthly bool
}

type fakeQuotaResetter struct {
	calls []resetCall
	fail  map[int64]error
}

func (f *fakeQuotaResetter) AdminResetQuota(_ context.Context, id int64, d, w, m bool) (*UserSubscription, error) {
	f.calls = append(f.calls, resetCall{id, d, w, m})
	if err := f.fail[id]; err != nil {
		return nil, err
	}
	return &UserSubscription{ID: id}, nil
}

func newTestResetScheduleService(repo *fakeResetScheduleRepo, subs *fakeQuotaResetter, now time.Time) *SubscriptionResetScheduleService {
	svc := NewSubscriptionResetScheduleService(repo, subs, nil)
	svc.now = func() time.Time { return now }
	return svc
}

func TestSubscriptionResetScheduleCreateValidates(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	svc := newTestResetScheduleService(newFakeResetScheduleRepo(), &fakeQuotaResetter{}, now)

	_, err := svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(time.Hour)})
	require.ErrorIs(t, err, ErrSubscriptionResetScheduleWindow)

	_, err = svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(-time.Minute), ResetDaily: true})
	require.ErrorIs(t, err, ErrSubscriptionResetScheduleRunAt)

	_, err = svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(400 * 24 * time.Hour), ResetDaily: true})
	require.ErrorIs(t, err, ErrSubscriptionResetScheduleRunAt)

	s, err := svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(90*time.Minute + 30*time.Second), ResetWeekly: true, ActorUserID: 5})
	require.NoError(t, err)
	require.Equal(t, SubscriptionResetScheduleStatusPending, s.Status)
	require.Equal(t, now.Add(90*time.Minute), s.RunAt, "run_at is truncated to the minute")
	require.Equal(t, int64(5), *s.CreatedBy)
}

func TestSubscriptionResetScheduleRunsDueScheduleOnceForEveryActiveSubscription(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	repo := newFakeResetScheduleRepo(11, 12, 13)
	subs := &fakeQuotaResetter{fail: map[int64]error{12: ErrSubscriptionNotFound}}
	svc := newTestResetScheduleService(repo, subs, now.Add(-time.Hour))
	due, err := svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(-30 * time.Minute), ResetDaily: true, ResetMonthly: true})
	require.NoError(t, err)
	later, err := svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(time.Hour), ResetWeekly: true})
	require.NoError(t, err)

	svc.now = func() time.Time { return now }
	require.NoError(t, svc.RunDue(context.Background()))
	require.Equal(t, []resetCall{{11, true, false, true}, {12, true, false, true}, {13, true, false, true}}, subs.calls)
	got := repo.schedules[due.ID]
	require.Equal(t, SubscriptionResetScheduleStatusCompleted, got.Status)
	require.Equal(t, 2, got.AffectedCount, "a subscription deleted mid-run is skipped, not counted as failed")
	require.Zero(t, got.FailedCount)
	require.Equal(t, SubscriptionResetScheduleStatusPending, repo.schedules[later.ID].Status)

	require.NoError(t, svc.RunDue(context.Background()))
	require.Len(t, subs.calls, 3, "a completed schedule never runs again")
}

func TestSubscriptionResetScheduleRecordsPartialAndTotalFailure(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	repo := newFakeResetScheduleRepo(1, 2)
	boom := errors.New("db down")
	subs := &fakeQuotaResetter{fail: map[int64]error{2: boom}}
	svc := newTestResetScheduleService(repo, subs, now.Add(-time.Hour))
	partial, _ := svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(-time.Minute), ResetDaily: true})
	svc.now = func() time.Time { return now }
	require.NoError(t, svc.RunDue(context.Background()))
	require.Equal(t, SubscriptionResetScheduleStatusCompleted, repo.schedules[partial.ID].Status)
	require.Equal(t, 1, repo.schedules[partial.ID].FailedCount)
	require.Contains(t, repo.schedules[partial.ID].ErrorMessage, "db down")

	subs.fail[1] = boom
	svc.now = func() time.Time { return now.Add(-time.Hour) }
	total, _ := svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(-time.Minute), ResetDaily: true})
	svc.now = func() time.Time { return now }
	require.NoError(t, svc.RunDue(context.Background()))
	require.Equal(t, SubscriptionResetScheduleStatusFailed, repo.schedules[total.ID].Status)
}

func TestSubscriptionResetScheduleCancelAndStaleRuns(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	repo := newFakeResetScheduleRepo(1)
	subs := &fakeQuotaResetter{}
	svc := newTestResetScheduleService(repo, subs, now)

	s, _ := svc.Create(context.Background(), CreateSubscriptionResetScheduleInput{RunAt: now.Add(time.Hour), ResetDaily: true})
	require.NoError(t, svc.Cancel(context.Background(), s.ID))
	require.ErrorIs(t, svc.Cancel(context.Background(), s.ID), ErrSubscriptionResetScheduleNotPending)
	require.ErrorIs(t, svc.Cancel(context.Background(), 999), ErrSubscriptionResetScheduleNotFound)

	svc.now = func() time.Time { return now.Add(2 * time.Hour) }
	require.NoError(t, svc.RunDue(context.Background()))
	require.Empty(t, subs.calls, "canceled schedules never run")

	started := now.Add(-20 * time.Minute)
	repo.schedules[50] = &SubscriptionResetSchedule{ID: 50, RunAt: started, ResetDaily: true, Status: SubscriptionResetScheduleStatusRunning, StartedAt: &started}
	svc.now = func() time.Time { return now }
	require.NoError(t, svc.RunDue(context.Background()))
	require.Equal(t, SubscriptionResetScheduleStatusFailed, repo.schedules[50].Status)
	require.Empty(t, subs.calls, "an interrupted run is not retried")
}
