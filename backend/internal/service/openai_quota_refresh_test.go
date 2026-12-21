//go:build unit

package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type quotaRefreshAccountsStub struct {
	accounts []Account
	filters  []string
}

func (s *quotaRefreshAccountsStub) ListWithFilters(_ context.Context, params pagination.PaginationParams, platform, accountType, status, _ string, _ int64, _ string) ([]Account, *pagination.PaginationResult, error) {
	s.filters = append(s.filters, platform+"/"+accountType+"/"+status)
	start := (params.Page - 1) * params.PageSize
	if start >= len(s.accounts) {
		return nil, &pagination.PaginationResult{Pages: 1}, nil
	}
	end := min(start+params.PageSize, len(s.accounts))
	pages := (len(s.accounts) + params.PageSize - 1) / params.PageSize
	return s.accounts[start:end], &pagination.PaginationResult{Pages: pages}, nil
}

type quotaRefreshReaderStub struct {
	mu      sync.Mutex
	queried []int64
	fail    map[int64]bool
}

func (s *quotaRefreshReaderStub) QueryUsage(_ context.Context, accountID int64) (*OpenAIQuotaUsage, error) {
	s.mu.Lock()
	s.queried = append(s.queried, accountID)
	s.mu.Unlock()
	if s.fail[accountID] {
		return nil, errors.New("upstream 500")
	}
	return &OpenAIQuotaUsage{RateLimit: &OpenAIRateLimit{
		PrimaryWindow:   &OpenAIRateLimitWindow{UsedPercent: 42, LimitWindowSeconds: 18000, ResetAfterSeconds: 3600},
		SecondaryWindow: &OpenAIRateLimitWindow{UsedPercent: 10, LimitWindowSeconds: 604800, ResetAfterSeconds: 86400},
	}}, nil
}

type quotaRefreshWriterStub struct {
	mu       sync.Mutex
	written  map[int64]map[string]any
	recovery map[int64]bool
}

func (s *quotaRefreshWriterStub) persistOpenAICodexSnapshotAndRecover(_ context.Context, account *Account, updates map[string]any, allowRecovery bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.written[account.ID] = updates
	s.recovery[account.ID] = allowRecovery
}

func TestOpenAIQuotaRefreshReadsEveryActiveOAuthAccount(t *testing.T) {
	accounts := make([]Account, 0, 120)
	for id := int64(1); id <= 120; id++ {
		accounts = append(accounts, Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: id%2 == 0})
	}
	// The repository's "active" filter hides rate-limited and paused accounts,
	// which are exactly the ones whose recovery must be noticed.
	limited := time.Now().Add(time.Hour)
	accounts[2].RateLimitResetAt = &limited
	accounts[3].TempUnschedulableUntil = &limited
	accounts = append(accounts, Account{ID: 500, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusError})
	repo := &quotaRefreshAccountsStub{accounts: accounts}
	reader := &quotaRefreshReaderStub{fail: map[int64]bool{7: true}}
	writer := &quotaRefreshWriterStub{written: map[int64]map[string]any{}, recovery: map[int64]bool{}}
	svc := newOpenAIQuotaRefreshService(repo, reader, writer, nil)

	svc.refreshAll(context.Background())

	require.Len(t, reader.queried, 120, "every page, unschedulable and rate-limited accounts are read too")
	require.NotContains(t, reader.queried, int64(500), "accounts in error are skipped")
	require.Contains(t, repo.filters, PlatformOpenAI+"/"+AccountTypeOAuth+"/")
	require.Len(t, writer.written, 119, "a failed read keeps the previous snapshot")
	require.NotContains(t, writer.written, int64(7))
	require.Equal(t, 42.0, writer.written[8]["codex_5h_used_percent"])
	require.Equal(t, 10.0, writer.written[8]["codex_7d_used_percent"])
	require.True(t, writer.recovery[8], "a fresh read may lift a stale rate limit")
}

func TestOpenAIQuotaRefreshRunsEveryMinuteUntilStopped(t *testing.T) {
	require.Equal(t, time.Minute, openAIQuotaRefreshInterval)
	repo := &quotaRefreshAccountsStub{accounts: []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive}}}
	reader := &quotaRefreshReaderStub{}
	writer := &quotaRefreshWriterStub{written: map[int64]map[string]any{}, recovery: map[int64]bool{}}
	svc := newOpenAIQuotaRefreshService(repo, reader, writer, nil)
	svc.firstDelay = time.Millisecond

	svc.Start()
	require.Eventually(t, func() bool {
		reader.mu.Lock()
		defer reader.mu.Unlock()
		return len(reader.queried) == 1
	}, time.Second, 5*time.Millisecond)
	svc.Stop()
	svc.Stop()
}
