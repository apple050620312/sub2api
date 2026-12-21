package service

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/google/uuid"
)

// 每分鐘從上游額度 API（/wham/usage，只讀、不消耗額度）讀取所有啟用中的
// OpenAI OAuth 帳號的 5h／7d 用量，讓用量顯示、排程與壓力值不必等到有請求才更新。
const (
	openAIQuotaRefreshInterval   = time.Minute
	openAIQuotaRefreshBatchSize  = 100
	openAIQuotaRefreshWorkers    = 4
	openAIQuotaRefreshLeaderLock = "jobs:openai-quota-refresh"
)

type openAIQuotaRefreshAccounts interface {
	ListWithFilters(ctx context.Context, params pagination.PaginationParams, platform, accountType, status, search string, groupID int64, privacyMode string) ([]Account, *pagination.PaginationResult, error)
}

type openAIQuotaRefreshReader interface {
	QueryUsage(ctx context.Context, accountID int64) (*OpenAIQuotaUsage, error)
}

type openAIQuotaRefreshWriter interface {
	persistOpenAICodexSnapshotAndRecover(ctx context.Context, account *Account, updates map[string]any, allowRecovery bool)
}

type OpenAIQuotaRefreshService struct {
	accounts   openAIQuotaRefreshAccounts
	reader     openAIQuotaRefreshReader
	writer     openAIQuotaRefreshWriter
	leaderLock LeaderLockCache
	owner      string
	firstDelay time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	start  sync.Once
	stop   sync.Once
	wg     sync.WaitGroup
}

func newOpenAIQuotaRefreshService(accounts openAIQuotaRefreshAccounts, reader openAIQuotaRefreshReader, writer openAIQuotaRefreshWriter, leaderLock LeaderLockCache) *OpenAIQuotaRefreshService {
	ctx, cancel := context.WithCancel(context.Background())
	return &OpenAIQuotaRefreshService{
		accounts:   accounts,
		reader:     reader,
		writer:     writer,
		leaderLock: leaderLock,
		owner:      uuid.NewString(),
		firstDelay: 5 * time.Second,
		ctx:        ctx,
		cancel:     cancel,
	}
}

func ProvideOpenAIQuotaRefreshService(accountRepo AccountRepository, quotaService *OpenAIQuotaService, usageService *AccountUsageService, leaderLock LeaderLockCache) *OpenAIQuotaRefreshService {
	svc := newOpenAIQuotaRefreshService(accountRepo, quotaService, usageService, leaderLock)
	svc.Start()
	return svc
}

func (s *OpenAIQuotaRefreshService) Start() {
	if s == nil || s.accounts == nil || s.reader == nil || s.writer == nil {
		return
	}
	s.start.Do(func() {
		s.wg.Add(1)
		go s.loop()
	})
}

func (s *OpenAIQuotaRefreshService) Stop() {
	if s == nil {
		return
	}
	s.stop.Do(func() {
		s.cancel()
		s.wg.Wait()
	})
}

func (s *OpenAIQuotaRefreshService) loop() {
	defer s.wg.Done()
	timer := time.NewTimer(s.firstDelay)
	defer timer.Stop()
	select {
	case <-s.ctx.Done():
		return
	case <-timer.C:
		s.refreshAll(s.ctx)
	}
	ticker := time.NewTicker(openAIQuotaRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.refreshAll(s.ctx)
		}
	}
}

func (s *OpenAIQuotaRefreshService) refreshAll(ctx context.Context) {
	if !s.acquireLeader(ctx) {
		return
	}
	jobs := make(chan Account)
	var workers sync.WaitGroup
	for range openAIQuotaRefreshWorkers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for account := range jobs {
				s.refreshAccount(ctx, &account)
			}
		}()
	}
	defer func() {
		close(jobs)
		workers.Wait()
	}()
	for page := 1; ; page++ {
		accounts, pageInfo, err := s.accounts.ListWithFilters(ctx, pagination.PaginationParams{
			Page: page, PageSize: openAIQuotaRefreshBatchSize,
		}, PlatformOpenAI, AccountTypeOAuth, "", "", 0, "")
		if err != nil {
			slog.Warn("openai_quota_refresh_list_failed", "page", page, "error", err)
			return
		}
		for _, account := range accounts {
			// 倉庫的 active 篩選會排除限流中與暫停排程的帳號，正是最需要知道
			// 額度何時恢復的帳號，因此在這裡只看帳號本身是否啟用。
			if account.Status != StatusActive {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case jobs <- account:
			}
		}
		if len(accounts) < openAIQuotaRefreshBatchSize || pageInfo == nil || page >= pageInfo.Pages {
			return
		}
	}
}

func (s *OpenAIQuotaRefreshService) refreshAccount(ctx context.Context, account *Account) {
	usage, err := s.reader.QueryUsage(ctx, account.ID)
	if err != nil {
		return
	}
	now := time.Now()
	updates := buildOpenAIAutoResetUsageUpdates(usage, now)
	if account.IsShadow() {
		updates = buildCodexSparkWindowExtraUpdates(usage, now)
	}
	if !hasOpenAIQuotaObservation(updates) {
		return
	}
	s.writer.persistOpenAICodexSnapshotAndRecover(ctx, account, updates, !account.IsShadow())
}

// 多實例時只由一個實例讀取；Redis 異常時照常讀取，避免額度停止更新。
func (s *OpenAIQuotaRefreshService) acquireLeader(ctx context.Context) bool {
	if s.leaderLock == nil {
		return true
	}
	ok, err := s.leaderLock.TryAcquireLeaderLock(ctx, openAIQuotaRefreshLeaderLock, s.owner, 55*time.Second)
	if err != nil {
		slog.Warn("openai_quota_refresh_leader_lock_unavailable", "error", err)
		return true
	}
	return ok
}
