package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// The Codex reset watcher follows a public Telegram channel that announces Codex
// usage resets (by default @willcodexreset). When the channel confirms a direct
// usage reset it books a SubscriptionResetSchedule a few minutes later, so admins
// can still cancel it from the scheduled-reset list before it runs.

const (
	CodexResetWatchConfigKey = "codex_reset_watch_config"
	CodexResetWatchStateKey  = "codex_reset_watch_state"

	CodexResetKindDirect   = "direct_reset"
	CodexResetKindBanked   = "banked_reset"
	CodexResetKindForecast = "forecast"
	CodexResetKindOther    = "other"

	CodexResetOutcomeScheduled = "scheduled"
	CodexResetOutcomeMerged    = "merged"
	CodexResetOutcomeStale     = "stale"
	CodexResetOutcomeIgnored   = "ignored"
	CodexResetOutcomeDuplicate = "duplicate"

	codexResetWatchDefaultChannel = "willcodexreset"
	// Last post of the default channel when the watcher shipped. Posts up to it are
	// history and are never replayed.
	codexResetWatchSeedPostID    = 371
	codexResetWatchDefaultDelay  = 15
	codexResetWatchMaxDelay      = 12 * 60
	codexResetWatchPollInterval  = 5 * time.Minute
	codexResetWatchRunTimeout    = 90 * time.Second
	codexResetWatchScanWindow    = 30
	codexResetWatchFetchParallel = 5
	codexResetWatchMaxPostAge    = 12 * time.Hour
	codexResetWatchMergeWindow   = 2 * time.Hour
	codexResetWatchRecentLimit   = 20
	codexResetWatchTitleMaxRunes = 200
	codexResetWatchFetchTimeout  = 15 * time.Second
	codexResetWatchMaxBodyBytes  = 1 << 20
	codexResetWatchUserAgent     = "sub2api-codex-reset-watch/1.0"
)

var (
	codexResetWatchChannelPattern = regexp.MustCompile(`^[a-z0-9_]{4,32}$`)

	ErrCodexResetWatchChannel = infraerrors.BadRequest("CODEX_RESET_WATCH_CHANNEL_INVALID", "channel must be a public Telegram username (4-32 letters, digits or underscores)")
	ErrCodexResetWatchDelay   = infraerrors.BadRequest("CODEX_RESET_WATCH_DELAY_INVALID", "delay_minutes must be between 1 and 720")
	ErrCodexResetWatchWindow  = infraerrors.BadRequest("CODEX_RESET_WATCH_WINDOW_REQUIRED", "select at least one of daily, weekly or monthly")
)

type CodexResetWatchConfig struct {
	Enabled      bool   `json:"enabled"`
	Channel      string `json:"channel"`
	DelayMinutes int    `json:"delay_minutes"`
	ResetDaily   bool   `json:"reset_daily"`
	ResetWeekly  bool   `json:"reset_weekly"`
	ResetMonthly bool   `json:"reset_monthly"`
}

type CodexResetWatchMessage struct {
	PostID     int64     `json:"post_id"`
	PostedAt   time.Time `json:"posted_at"`
	Title      string    `json:"title"`
	Kind       string    `json:"kind"`
	Outcome    string    `json:"outcome"`
	ScheduleID *int64    `json:"schedule_id,omitempty"`
}

type CodexResetWatchState struct {
	Channel         string                   `json:"channel"`
	LastPostID      int64                    `json:"last_post_id"`
	LastCheckedAt   *time.Time               `json:"last_checked_at,omitempty"`
	LastError       string                   `json:"last_error"`
	LastTriggeredAt *time.Time               `json:"last_triggered_at,omitempty"`
	Recent          []CodexResetWatchMessage `json:"recent"`
}

type CodexResetWatchOverview struct {
	Config CodexResetWatchConfig `json:"config"`
	State  CodexResetWatchState  `json:"state"`
}

type telegramPost struct {
	ID       int64
	PostedAt time.Time
	Title    string
	Text     string
}

// telegramPostFetcher returns nil, nil when the post does not exist (never posted or deleted).
type telegramPostFetcher interface {
	FetchPost(ctx context.Context, channel string, id int64) (*telegramPost, error)
}

type codexResetScheduler interface {
	CreateFromSource(ctx context.Context, source string, in CreateSubscriptionResetScheduleInput) (*SubscriptionResetSchedule, bool, error)
}

type CodexResetWatchService struct {
	settings  SettingRepository
	scheduler codexResetScheduler
	fetcher   telegramPostFetcher
	now       func() time.Time

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	start  sync.Once
	stop   sync.Once
}

func NewCodexResetWatchService(settings SettingRepository, scheduler codexResetScheduler, fetcher telegramPostFetcher) *CodexResetWatchService {
	ctx, cancel := context.WithCancel(context.Background())
	return &CodexResetWatchService{settings: settings, scheduler: scheduler, fetcher: fetcher, now: time.Now, ctx: ctx, cancel: cancel}
}

// ProvideCodexResetWatchService builds the watcher and starts its poller. The poller
// does nothing until an admin enables it.
func ProvideCodexResetWatchService(settings SettingRepository, schedules *SubscriptionResetScheduleService) *CodexResetWatchService {
	svc := NewCodexResetWatchService(settings, schedules, newTelegramEmbedFetcher())
	svc.Start()
	return svc
}

func (s *CodexResetWatchService) Start() {
	if s == nil || s.settings == nil || s.scheduler == nil || s.fetcher == nil {
		return
	}
	s.start.Do(func() {
		s.wg.Add(1)
		go s.loop()
	})
}

func (s *CodexResetWatchService) Stop() {
	if s == nil {
		return
	}
	s.stop.Do(func() {
		s.cancel()
		s.wg.Wait()
	})
}

func (s *CodexResetWatchService) loop() {
	defer s.wg.Done()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
			ctx, cancel := context.WithTimeout(s.ctx, codexResetWatchRunTimeout)
			if err := s.RunOnce(ctx); err != nil && s.ctx.Err() == nil {
				slog.Warn("codex_reset_watch_failed", "error", err)
			}
			cancel()
			timer.Reset(codexResetWatchPollInterval)
		}
	}
}

func defaultCodexResetWatchConfig() CodexResetWatchConfig {
	return CodexResetWatchConfig{Channel: codexResetWatchDefaultChannel, DelayMinutes: codexResetWatchDefaultDelay, ResetDaily: true, ResetWeekly: true, ResetMonthly: true}
}

func normalizeCodexResetWatchChannel(channel string) string {
	channel = strings.TrimSpace(channel)
	channel = strings.TrimPrefix(channel, "https://t.me/")
	channel = strings.TrimPrefix(channel, "t.me/")
	channel = strings.TrimPrefix(channel, "@")
	return strings.ToLower(strings.Trim(channel, "/"))
}

func validateCodexResetWatchConfig(cfg CodexResetWatchConfig) (CodexResetWatchConfig, error) {
	cfg.Channel = normalizeCodexResetWatchChannel(cfg.Channel)
	if !codexResetWatchChannelPattern.MatchString(cfg.Channel) {
		return cfg, ErrCodexResetWatchChannel
	}
	if cfg.DelayMinutes < 1 || cfg.DelayMinutes > codexResetWatchMaxDelay {
		return cfg, ErrCodexResetWatchDelay
	}
	if !cfg.ResetDaily && !cfg.ResetWeekly && !cfg.ResetMonthly {
		return cfg, ErrCodexResetWatchWindow
	}
	return cfg, nil
}

func initialCodexResetWatchState(channel string) CodexResetWatchState {
	state := CodexResetWatchState{Channel: channel}
	if channel == codexResetWatchDefaultChannel {
		state.LastPostID = codexResetWatchSeedPostID
	}
	return state
}

func (s *CodexResetWatchService) loadConfig(ctx context.Context) (CodexResetWatchConfig, error) {
	cfg := defaultCodexResetWatchConfig()
	raw, err := s.settings.GetValue(ctx, CodexResetWatchConfigKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return defaultCodexResetWatchConfig(), fmt.Errorf("decode %s: %w", CodexResetWatchConfigKey, err)
	}
	cfg.Channel = normalizeCodexResetWatchChannel(cfg.Channel)
	if cfg.Channel == "" {
		cfg.Channel = codexResetWatchDefaultChannel
	}
	return cfg, nil
}

func (s *CodexResetWatchService) loadState(ctx context.Context, channel string) (CodexResetWatchState, error) {
	raw, err := s.settings.GetValue(ctx, CodexResetWatchStateKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return initialCodexResetWatchState(channel), nil
	}
	if err != nil {
		return CodexResetWatchState{}, err
	}
	var state CodexResetWatchState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return CodexResetWatchState{}, fmt.Errorf("decode %s: %w", CodexResetWatchStateKey, err)
	}
	if state.Channel != channel {
		return initialCodexResetWatchState(channel), nil
	}
	if state.Recent == nil {
		state.Recent = []CodexResetWatchMessage{}
	}
	return state, nil
}

func (s *CodexResetWatchService) saveState(ctx context.Context, state CodexResetWatchState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.settings.Set(ctx, CodexResetWatchStateKey, string(raw))
}

// GetOverview and UpdateConfig never wait for a running scan: only RunOnce writes the
// state key, and mu only keeps two scans from overlapping.
func (s *CodexResetWatchService) GetOverview(ctx context.Context) (*CodexResetWatchOverview, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	state, err := s.loadState(ctx, cfg.Channel)
	if err != nil {
		return nil, err
	}
	if state.Recent == nil {
		state.Recent = []CodexResetWatchMessage{}
	}
	return &CodexResetWatchOverview{Config: cfg, State: state}, nil
}

func (s *CodexResetWatchService) UpdateConfig(ctx context.Context, cfg CodexResetWatchConfig) (*CodexResetWatchOverview, error) {
	cfg, err := validateCodexResetWatchConfig(cfg)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	if err := s.settings.Set(ctx, CodexResetWatchConfigKey, string(raw)); err != nil {
		return nil, err
	}
	return s.GetOverview(ctx)
}

type codexResetFetchResult struct {
	post *telegramPost
	err  error
}

// RunOnce scans the next posts after the last one it has seen and books a reset for
// each newly confirmed direct usage reset. On a fetch error it stops before that post
// so the post is retried on the next run instead of being skipped.
func (s *CodexResetWatchService) RunOnce(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.loadConfig(ctx)
	if err != nil || !cfg.Enabled {
		return err
	}
	state, err := s.loadState(ctx, cfg.Channel)
	if err != nil {
		return err
	}

	first := state.LastPostID + 1
	results := s.fetchRange(ctx, cfg.Channel, first, codexResetWatchScanWindow)
	var runErr error
	for i, result := range results {
		id := first + int64(i)
		if result.err != nil {
			runErr = fmt.Errorf("fetch telegram post %s/%d: %w", cfg.Channel, id, result.err)
			break
		}
		if result.post == nil {
			continue
		}
		result.post.ID = id
		message, err := s.handlePost(ctx, cfg, &state, result.post)
		if err != nil {
			runErr = fmt.Errorf("schedule reset for telegram post %s/%d: %w", cfg.Channel, id, err)
			break
		}
		state.LastPostID = id
		state.Recent = append(state.Recent, message)
	}
	if len(state.Recent) > codexResetWatchRecentLimit {
		state.Recent = append([]CodexResetWatchMessage(nil), state.Recent[len(state.Recent)-codexResetWatchRecentLimit:]...)
	}
	checked := s.now().UTC()
	state.LastCheckedAt = &checked
	state.LastError = ""
	if runErr != nil {
		state.LastError = runErr.Error()
	}
	if err := s.saveState(ctx, state); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

func (s *CodexResetWatchService) fetchRange(ctx context.Context, channel string, first int64, count int) []codexResetFetchResult {
	results := make([]codexResetFetchResult, count)
	sem := make(chan struct{}, codexResetWatchFetchParallel)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			post, err := s.fetcher.FetchPost(ctx, channel, first+int64(i))
			results[i] = codexResetFetchResult{post: post, err: err}
		}(i)
	}
	wg.Wait()
	return results
}

func (s *CodexResetWatchService) handlePost(ctx context.Context, cfg CodexResetWatchConfig, state *CodexResetWatchState, post *telegramPost) (CodexResetWatchMessage, error) {
	message := CodexResetWatchMessage{
		PostID:   post.ID,
		PostedAt: post.PostedAt.UTC(),
		Title:    truncateRunes(post.Title, codexResetWatchTitleMaxRunes),
		Kind:     classifyCodexResetPost(post.Title),
	}
	now := s.now()
	switch {
	case message.Kind != CodexResetKindDirect:
		message.Outcome = CodexResetOutcomeIgnored
		return message, nil
	case now.Sub(post.PostedAt) > codexResetWatchMaxPostAge:
		message.Outcome = CodexResetOutcomeStale
		return message, nil
	case state.LastTriggeredAt != nil && absDuration(post.PostedAt.Sub(*state.LastTriggeredAt)) < codexResetWatchMergeWindow:
		message.Outcome = CodexResetOutcomeMerged
		return message, nil
	}
	source := fmt.Sprintf("telegram:%s:%d", cfg.Channel, post.ID)
	schedule, created, err := s.scheduler.CreateFromSource(ctx, source, CreateSubscriptionResetScheduleInput{
		RunAt:          now.Add(time.Duration(cfg.DelayMinutes) * time.Minute),
		ResetDaily:     cfg.ResetDaily,
		ResetWeekly:    cfg.ResetWeekly,
		ResetMonthly:   cfg.ResetMonthly,
		ActorUserEmail: fmt.Sprintf("telegram @%s #%d", cfg.Channel, post.ID),
	})
	if err != nil {
		return message, err
	}
	triggered := post.PostedAt.UTC()
	state.LastTriggeredAt = &triggered
	if !created {
		message.Outcome = CodexResetOutcomeDuplicate
		return message, nil
	}
	id := schedule.ID
	message.ScheduleID = &id
	message.Outcome = CodexResetOutcomeScheduled
	slog.Info("codex_reset_watch_scheduled", "channel", cfg.Channel, "post_id", post.ID, "schedule_id", id, "run_at", schedule.RunAt)
	return message, nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// classifyCodexResetPost reads the headline the channel's bot puts on every post,
// e.g. "Direct usage reset confirmed", "Banked reset issued",
// "Tibo announced an upcoming reset" or "Reset probability reached 87%".
func classifyCodexResetPost(title string) string {
	t := strings.ToLower(title)
	switch {
	case t == "":
		return CodexResetKindOther
	case strings.Contains(t, "announced") || strings.Contains(t, "upcoming") || strings.Contains(t, "probability") || strings.Contains(t, "possible") || strings.Contains(t, "expected"):
		return CodexResetKindForecast
	case strings.Contains(t, "banked"):
		return CodexResetKindBanked
	case strings.Contains(t, "reset confirmed"):
		return CodexResetKindDirect
	default:
		return CodexResetKindOther
	}
}

var (
	telegramEmbedTimePattern  = regexp.MustCompile(`<time[^>]*\sdatetime="([^"]+)"`)
	telegramEmbedTextPattern  = regexp.MustCompile(`(?s)<div class="tgme_widget_message_text[^"]*"[^>]*>(.*?)</div>`)
	telegramEmbedBreakPattern = regexp.MustCompile(`(?i)<br\s*/?>`)
	telegramEmbedTagPattern   = regexp.MustCompile(`<[^>]*>`)
)

// parseTelegramEmbed reads a t.me/<channel>/<id>?embed=1 page. It returns nil, nil
// when the page holds no post.
func parseTelegramEmbed(body []byte) (*telegramPost, error) {
	match := telegramEmbedTimePattern.FindSubmatch(body)
	if match == nil {
		return nil, nil
	}
	postedAt, err := time.Parse(time.RFC3339, string(match[1]))
	if err != nil {
		return nil, fmt.Errorf("parse telegram post time %q: %w", match[1], err)
	}
	post := &telegramPost{PostedAt: postedAt}
	if text := telegramEmbedTextPattern.FindSubmatch(body); text != nil {
		plain := telegramEmbedBreakPattern.ReplaceAllString(string(text[1]), "\n")
		plain = html.UnescapeString(telegramEmbedTagPattern.ReplaceAllString(plain, ""))
		post.Text = strings.TrimSpace(plain)
		for _, line := range strings.Split(post.Text, "\n") {
			line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "✅⚠️❗🔔 \u200d"))
			if line != "" {
				post.Title = line
				break
			}
		}
	}
	return post, nil
}

type telegramEmbedFetcher struct {
	client *http.Client
}

func newTelegramEmbedFetcher() *telegramEmbedFetcher {
	return &telegramEmbedFetcher{client: &http.Client{Timeout: codexResetWatchFetchTimeout}}
}

func (f *telegramEmbedFetcher) FetchPost(ctx context.Context, channel string, id int64) (*telegramPost, error) {
	if !codexResetWatchChannelPattern.MatchString(channel) || id <= 0 {
		return nil, fmt.Errorf("invalid telegram post %q/%d", channel, id)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://t.me/%s/%d?embed=1&mode=tme", channel, id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", codexResetWatchUserAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, codexResetWatchMaxBodyBytes))
	if err != nil {
		return nil, err
	}
	return parseTelegramEmbed(body)
}
