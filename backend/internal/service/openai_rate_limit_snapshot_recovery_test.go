package service

import (
	"context"
	"testing"
	"time"
)

type recoveringCodexProbeRepo struct {
	accountUsageCodexProbeRepo
	clearCh chan [2]time.Time
}

func (r *recoveringCodexProbeRepo) ClearOpenAIRateLimitIfObserved(_ context.Context, _ int64, observedLimitedAt, observedResetAt time.Time) (bool, error) {
	r.clearCh <- [2]time.Time{observedLimitedAt, observedResetAt}
	return true, nil
}

type recordingRuntimeBlocker struct {
	cleared chan int64
}

func (b *recordingRuntimeBlocker) BlockAccountScheduling(*Account, time.Time, string) {}

func (b *recordingRuntimeBlocker) ClearAccountSchedulingBlock(accountID int64) {
	b.cleared <- accountID
}

func rateLimitedOpenAIAccount() *Account {
	limitedAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	resetAt := time.Now().Add(3 * 24 * time.Hour).UTC().Truncate(time.Second)
	return &Account{
		ID:               77,
		Platform:         PlatformOpenAI,
		Type:             AccountTypeOAuth,
		RateLimitedAt:    &limitedAt,
		RateLimitResetAt: &resetAt,
	}
}

func newRecoveringUsageService() (*AccountUsageService, *recoveringCodexProbeRepo, *recordingRuntimeBlocker) {
	repo := &recoveringCodexProbeRepo{
		accountUsageCodexProbeRepo: accountUsageCodexProbeRepo{updateExtraCh: make(chan map[string]any, 1)},
		clearCh:                    make(chan [2]time.Time, 1),
	}
	blocker := &recordingRuntimeBlocker{cleared: make(chan int64, 1)}
	return &AccountUsageService{accountRepo: repo, runtimeBlocker: blocker}, repo, blocker
}

func TestOpenAISnapshotWithQuotaLeftClearsStaleRateLimit(t *testing.T) {
	svc, repo, blocker := newRecoveringUsageService()
	account := rateLimitedOpenAIAccount()

	svc.persistOpenAICodexSnapshotAndRecover(context.Background(), account, map[string]any{
		"codex_5h_used_percent": 12.0,
		"codex_7d_used_percent": 40.0,
	}, true)

	select {
	case observed := <-repo.clearCh:
		if !observed[0].Equal(*account.RateLimitedAt) || !observed[1].Equal(*account.RateLimitResetAt) {
			t.Fatalf("clear must compare against the observed rate limit, got %v", observed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a fresh snapshot with quota left must clear the stale rate limit")
	}
	select {
	case id := <-blocker.cleared:
		if id != account.ID {
			t.Fatalf("cleared runtime block for %d, want %d", id, account.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the in-memory scheduling block must be cleared too")
	}
}

func TestOpenAISnapshotKeepsRateLimitWhenAWindowIsFullOrUnknown(t *testing.T) {
	cases := map[string]map[string]any{
		"7d full":    {"codex_5h_used_percent": 0.0, "codex_7d_used_percent": 100.0},
		"5h full":    {"codex_5h_used_percent": 100.0, "codex_7d_used_percent": 50.0},
		"7d unknown": {"codex_5h_used_percent": 10.0},
	}
	for name, updates := range cases {
		t.Run(name, func(t *testing.T) {
			svc, repo, _ := newRecoveringUsageService()
			svc.persistOpenAICodexSnapshotAndRecover(context.Background(), rateLimitedOpenAIAccount(), updates, true)
			<-repo.updateExtraCh
			select {
			case got := <-repo.clearCh:
				t.Fatalf("must not clear while a window is full or unknown: %v", got)
			case <-time.After(200 * time.Millisecond):
			}
		})
	}
}

func TestOpenAISnapshotFromRejectedProbeDoesNotClearRateLimit(t *testing.T) {
	svc, repo, _ := newRecoveringUsageService()
	svc.persistOpenAICodexSnapshotAndRecover(context.Background(), rateLimitedOpenAIAccount(), map[string]any{
		"codex_5h_used_percent": 12.0,
		"codex_7d_used_percent": 40.0,
	}, false)
	<-repo.updateExtraCh
	select {
	case got := <-repo.clearCh:
		t.Fatalf("a probe that was itself rejected must not clear the rate limit: %v", got)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestOpenAISnapshotLeavesShadowAndUnlimitedAccountsAlone(t *testing.T) {
	svc, repo, _ := newRecoveringUsageService()
	parentID := int64(1)
	shadow := rateLimitedOpenAIAccount()
	shadow.ParentAccountID = &parentID
	notLimited := &Account{ID: 78, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	for _, account := range []*Account{shadow, notLimited} {
		svc.persistOpenAICodexSnapshotAndRecover(context.Background(), account, map[string]any{
			"codex_5h_used_percent": 1.0,
			"codex_7d_used_percent": 1.0,
		}, true)
		<-repo.updateExtraCh
	}
	select {
	case got := <-repo.clearCh:
		t.Fatalf("shadow or non-limited accounts must not be cleared: %v", got)
	case <-time.After(200 * time.Millisecond):
	}
}

type recoveringAutoResetRepo struct {
	*autoResetTestAccountRepo
	clearCh chan [2]time.Time
}

func (r *recoveringAutoResetRepo) ClearOpenAIRateLimitIfObserved(_ context.Context, _ int64, observedLimitedAt, observedResetAt time.Time) (bool, error) {
	r.clearCh <- [2]time.Time{observedLimitedAt, observedResetAt}
	return true, nil
}

type blockClearingRecoverer struct {
	autoResetTestRecoverer
	cleared chan int64
}

func (r blockClearingRecoverer) notifyAccountSchedulingBlockCleared(accountID int64) {
	r.cleared <- accountID
}

func TestOpenAIAutoResetScanClearsStaleRateLimitWhenQuotaIsBack(t *testing.T) {
	now := time.Now().UTC()
	stale := now.Add(-openAIAutoResetSnapshotTTL - time.Minute).Format(time.RFC3339)
	limited := rateLimitedOpenAIAccount()
	limited.ID = 601
	limited.Status = StatusActive
	limited.Schedulable = true
	limited.Extra = map[string]any{
		OpenAIAutoResetCreditEnabledExtraKey:     true,
		OpenAIAutoResetCredit5hThresholdExtraKey: 0.95,
		OpenAIAutoResetCredit7dThresholdExtraKey: 0.95,
		"codex_5h_used_percent":                  0.0,
		"codex_7d_used_percent":                  100.0,
		"codex_usage_updated_at":                 stale,
	}
	repo := &recoveringAutoResetRepo{autoResetTestAccountRepo: &autoResetTestAccountRepo{account: limited}, clearCh: make(chan [2]time.Time, 1)}
	quota := &autoResetTestQuota{usage: &OpenAIQuotaUsage{
		FetchedAt: now.Unix(),
		RateLimit: &OpenAIRateLimit{
			PrimaryWindow:   &OpenAIRateLimitWindow{UsedPercent: 5, LimitWindowSeconds: 5 * 3600, ResetAfterSeconds: 3600, ResetAt: now.Add(time.Hour).Unix()},
			SecondaryWindow: &OpenAIRateLimitWindow{UsedPercent: 0, LimitWindowSeconds: 7 * 24 * 3600, ResetAfterSeconds: 7 * 24 * 3600, ResetAt: now.Add(7 * 24 * time.Hour).Unix()},
		},
		RateLimitResetCredits: &OpenAIRateLimitResetCredits{AvailableCount: 0},
	}}
	recoverer := blockClearingRecoverer{cleared: make(chan int64, 1)}
	idempotencyConfig := DefaultIdempotencyConfig()
	idempotencyConfig.ObserveOnly = false
	service := NewOpenAIQuotaAutoResetService(repo, quota, recoverer,
		NewIdempotencyCoordinator(newInMemoryIdempotencyRepo(), idempotencyConfig), nil, nil, nil)

	_ = service.evaluateAccount(context.Background(), limited.ID)

	select {
	case observed := <-repo.clearCh:
		if !observed[1].Equal(*limited.RateLimitResetAt) {
			t.Fatalf("clear must compare against the observed reset time, got %v", observed)
		}
	default:
		t.Fatal("a fresh /wham/usage snapshot with quota left must clear the stale rate limit")
	}
	select {
	case id := <-recoverer.cleared:
		if id != limited.ID {
			t.Fatalf("cleared runtime block for %d, want %d", id, limited.ID)
		}
	default:
		t.Fatal("the in-memory scheduling block must be cleared too")
	}
}
