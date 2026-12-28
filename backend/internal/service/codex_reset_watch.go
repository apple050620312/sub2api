package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// The Codex reset watcher follows public Telegram channels that announce Codex usage
// resets. When at least MinConfirmations different channels confirm a direct usage
// reset within codexResetWatchEventWindow, it books a SubscriptionResetSchedule a few
// minutes later, so admins can still cancel it from the scheduled-reset list.

const (
	CodexResetWatchConfigKey = "codex_reset_watch_config"
	CodexResetWatchStateKey  = "codex_reset_watch_state"

	CodexResetKindDirect   = "direct_reset"
	CodexResetKindBanked   = "banked_reset"
	CodexResetKindForecast = "forecast"
	CodexResetKindOther    = "other"

	CodexResetOutcomeScheduled = "scheduled"
	CodexResetOutcomeAwaiting  = "awaiting"
	CodexResetOutcomeMerged    = "merged"
	CodexResetOutcomeStale     = "stale"
	CodexResetOutcomeIgnored   = "ignored"
	CodexResetOutcomeDuplicate = "duplicate"

	codexResetWatchDefaultDelay  = 15
	codexResetWatchMaxDelay      = 12 * 60
	codexResetWatchMaxChannels   = 8
	codexResetWatchCycle         = 10 * time.Minute // every channel is read once per cycle
	codexResetWatchRunTimeout    = 90 * time.Second
	codexResetWatchScanWindow    = 30
	codexResetWatchFetchParallel = 5
	codexResetWatchPreviewPages  = 3
	codexResetWatchMaxPostAge    = 12 * time.Hour
	codexResetWatchEventWindow   = 3 * time.Hour
	codexResetWatchRecentLimit   = 30
	codexResetWatchTitleMaxRunes = 200
	codexResetWatchFetchTimeout  = 15 * time.Second
	codexResetWatchMaxBodyBytes  = 2 << 20
	codexResetWatchUserAgent     = "sub2api-codex-reset-watch/1.0"
)

// defaultCodexResetWatchChannels are the public channels the watcher reads by default.
var defaultCodexResetWatchChannels = []string{"willcodexreset", "codex_resets", "aisenteylab", "codexresetalerts"}

// codexResetWatchSeedPosts is the last post of each default channel when the watcher
// shipped (all of them reporting the 2026-12-19 reset). Earlier posts are never replayed.
var codexResetWatchSeedPosts = map[string]int64{
	"willcodexreset":   371,
	"codex_resets":     90,
	"aisenteylab":      115,
	"codexresetalerts": 124,
}

var (
	codexResetWatchChannelPattern = regexp.MustCompile(`^[a-z0-9_]{4,32}$`)

	ErrCodexResetWatchChannel  = infraerrors.BadRequest("CODEX_RESET_WATCH_CHANNEL_INVALID", "channels must be 1-8 public Telegram usernames (4-32 letters, digits or underscores)")
	ErrCodexResetWatchQuorum   = infraerrors.BadRequest("CODEX_RESET_WATCH_QUORUM_INVALID", "min_confirmations must be between 1 and the number of channels")
	ErrCodexResetWatchDelay    = infraerrors.BadRequest("CODEX_RESET_WATCH_DELAY_INVALID", "delay_minutes must be between 1 and 720")
	ErrCodexResetWatchWindow   = infraerrors.BadRequest("CODEX_RESET_WATCH_WINDOW_REQUIRED", "select at least one of daily, weekly or monthly")
	errTelegramPreviewDisabled = errors.New("telegram channel preview disabled")
)

type CodexResetWatchConfig struct {
	Enabled          bool     `json:"enabled"`
	Channels         []string `json:"channels"`
	MinConfirmations int      `json:"min_confirmations"`
	DelayMinutes     int      `json:"delay_minutes"`
	ResetDaily       bool     `json:"reset_daily"`
	ResetWeekly      bool     `json:"reset_weekly"`
	ResetMonthly     bool     `json:"reset_monthly"`
}

type CodexResetWatchMessage struct {
	Channel    string    `json:"channel"`
	PostID     int64     `json:"post_id"`
	PostedAt   time.Time `json:"posted_at"`
	Title      string    `json:"title"`
	Kind       string    `json:"kind"`
	Outcome    string    `json:"outcome"`
	ScheduleID *int64    `json:"schedule_id,omitempty"`
}

type CodexResetWatchChannelState struct {
	LastPostID    int64      `json:"last_post_id"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	LastError     string     `json:"last_error"`
}

// CodexResetWatchConfirmation is a direct-reset post still waiting for other channels.
type CodexResetWatchConfirmation struct {
	Channel  string    `json:"channel"`
	PostID   int64     `json:"post_id"`
	PostedAt time.Time `json:"posted_at"`
}

type CodexResetWatchState struct {
	Channels        map[string]CodexResetWatchChannelState `json:"channels"`
	NextIndex       int                                    `json:"next_index"`
	Pending         []CodexResetWatchConfirmation          `json:"pending"`
	LastTriggeredAt *time.Time                             `json:"last_triggered_at,omitempty"`
	Recent          []CodexResetWatchMessage               `json:"recent"`
}

type CodexResetWatchOverview struct {
	Config CodexResetWatchConfig `json:"config"`
	State  CodexResetWatchState  `json:"state"`
}

type telegramPost struct {
	ID          int64
	PostedAt    time.Time
	Title       string
	Text        string
	ForwardText string
}

// telegramChannelReader returns the posts after `after` in ascending id order. On an
// error it may still return the posts it read before the failure.
type telegramChannelReader interface {
	ReadAfter(ctx context.Context, channel string, after int64) ([]telegramPost, error)
}

type codexResetScheduler interface {
	CreateFromSource(ctx context.Context, source string, in CreateSubscriptionResetScheduleInput) (*SubscriptionResetSchedule, bool, error)
}

type CodexResetWatchService struct {
	settings  SettingRepository
	scheduler codexResetScheduler
	reader    telegramChannelReader
	now       func() time.Time
	forward   *TelegramDiscordForwardService

	mu     sync.Mutex // keeps two runs from overlapping; only RunOnce writes the state key
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	start  sync.Once
	stop   sync.Once
}

func NewCodexResetWatchService(settings SettingRepository, scheduler codexResetScheduler, reader telegramChannelReader) *CodexResetWatchService {
	ctx, cancel := context.WithCancel(context.Background())
	return &CodexResetWatchService{settings: settings, scheduler: scheduler, reader: reader, now: time.Now, ctx: ctx, cancel: cancel}
}

// ProvideCodexResetWatchService builds the watcher and starts its poller. The poller
// does nothing until an admin enables it.
func ProvideCodexResetWatchService(settings SettingRepository, schedules *SubscriptionResetScheduleService, leaderLock LeaderLockCache, db *sql.DB) *CodexResetWatchService {
	svc := NewCodexResetWatchService(settings, schedules, newTelegramWebReader())
	svc.forward = NewTelegramDiscordForwardService(settings, leaderLock, db)
	svc.Start()
	return svc
}

func (s *CodexResetWatchService) Start() {
	if s == nil || s.settings == nil || s.scheduler == nil || s.reader == nil {
		return
	}
	s.start.Do(func() {
		if s.forward != nil {
			s.forward.Start()
		}
		s.wg.Add(1)
		go s.loop()
	})
}

func (s *CodexResetWatchService) Stop() {
	if s == nil {
		return
	}
	s.stop.Do(func() {
		if s.forward != nil {
			s.forward.Stop()
		}
		s.cancel()
		s.wg.Wait()
	})
}

// codexResetWatchTick spreads the channels evenly over one cycle, so with four
// channels one channel is read every 2.5 minutes and each channel every 10 minutes.
func codexResetWatchTick(channels int) time.Duration {
	if channels < 1 {
		channels = 1
	}
	return codexResetWatchCycle / time.Duration(channels)
}

func (s *CodexResetWatchService) loop() {
	defer s.wg.Done()
	timer := time.NewTimer(30 * time.Second)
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
			next := codexResetWatchTick(len(defaultCodexResetWatchChannels))
			if cfg, err := s.loadConfig(ctx); err == nil {
				next = codexResetWatchTick(len(cfg.Channels))
			}
			cancel()
			timer.Reset(next)
		}
	}
}

func defaultCodexResetWatchConfig() CodexResetWatchConfig {
	return CodexResetWatchConfig{
		Channels:         append([]string(nil), defaultCodexResetWatchChannels...),
		MinConfirmations: 2,
		DelayMinutes:     codexResetWatchDefaultDelay,
		ResetDaily:       true,
		ResetWeekly:      true,
		ResetMonthly:     true,
	}
}

func normalizeCodexResetWatchChannel(channel string) string {
	channel = strings.TrimSpace(channel)
	for _, prefix := range []string{"https://", "http://"} {
		channel = strings.TrimPrefix(channel, prefix)
	}
	channel = strings.TrimPrefix(channel, "t.me/")
	channel = strings.TrimPrefix(channel, "s/")
	channel = strings.TrimPrefix(channel, "@")
	return strings.ToLower(strings.Trim(channel, "/"))
}

func validateCodexResetWatchConfig(cfg CodexResetWatchConfig) (CodexResetWatchConfig, error) {
	channels := make([]string, 0, len(cfg.Channels))
	seen := map[string]bool{}
	for _, raw := range cfg.Channels {
		channel := normalizeCodexResetWatchChannel(raw)
		if channel == "" || seen[channel] {
			continue
		}
		if !codexResetWatchChannelPattern.MatchString(channel) {
			return cfg, ErrCodexResetWatchChannel
		}
		seen[channel] = true
		channels = append(channels, channel)
	}
	if len(channels) == 0 || len(channels) > codexResetWatchMaxChannels {
		return cfg, ErrCodexResetWatchChannel
	}
	cfg.Channels = channels
	if cfg.MinConfirmations < 1 || cfg.MinConfirmations > len(channels) {
		return cfg, ErrCodexResetWatchQuorum
	}
	if cfg.DelayMinutes < 1 || cfg.DelayMinutes > codexResetWatchMaxDelay {
		return cfg, ErrCodexResetWatchDelay
	}
	if !cfg.ResetDaily && !cfg.ResetWeekly && !cfg.ResetMonthly {
		return cfg, ErrCodexResetWatchWindow
	}
	return cfg, nil
}

func (s *CodexResetWatchService) loadConfig(ctx context.Context) (CodexResetWatchConfig, error) {
	raw, err := s.settings.GetValue(ctx, CodexResetWatchConfigKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return defaultCodexResetWatchConfig(), nil
	}
	if err != nil {
		return defaultCodexResetWatchConfig(), err
	}
	cfg := defaultCodexResetWatchConfig()
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return defaultCodexResetWatchConfig(), fmt.Errorf("decode %s: %w", CodexResetWatchConfigKey, err)
	}
	valid, err := validateCodexResetWatchConfig(cfg)
	if err != nil {
		// A stored config that no longer validates stays visible but never runs.
		fallback := defaultCodexResetWatchConfig()
		fallback.DelayMinutes, fallback.ResetDaily, fallback.ResetWeekly, fallback.ResetMonthly = cfg.DelayMinutes, cfg.ResetDaily, cfg.ResetWeekly, cfg.ResetMonthly
		return fallback, nil
	}
	return valid, nil
}

func (s *CodexResetWatchService) loadState(ctx context.Context, channels []string) (CodexResetWatchState, error) {
	state := CodexResetWatchState{}
	raw, err := s.settings.GetValue(ctx, CodexResetWatchStateKey)
	switch {
	case errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == ""):
	case err != nil:
		return state, err
	default:
		if err := json.Unmarshal([]byte(raw), &state); err != nil {
			return CodexResetWatchState{}, fmt.Errorf("decode %s: %w", CodexResetWatchStateKey, err)
		}
	}
	if state.Channels == nil {
		state.Channels = map[string]CodexResetWatchChannelState{}
	}
	for _, channel := range channels {
		if _, ok := state.Channels[channel]; !ok {
			state.Channels[channel] = CodexResetWatchChannelState{LastPostID: codexResetWatchSeedPosts[channel]}
		}
	}
	if state.Pending == nil {
		state.Pending = []CodexResetWatchConfirmation{}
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

func (s *CodexResetWatchService) GetOverview(ctx context.Context) (*CodexResetWatchOverview, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	state, err := s.loadState(ctx, cfg.Channels)
	if err != nil {
		return nil, err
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

// RunOnce reads the next channel in rotation and handles its new posts. A read error
// keeps that channel's position, so the failed posts are retried on its next turn.
func (s *CodexResetWatchService) RunOnce(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.loadConfig(ctx)
	if err != nil || !cfg.Enabled {
		return err
	}
	state, err := s.loadState(ctx, cfg.Channels)
	if err != nil {
		return err
	}
	channel := cfg.Channels[state.NextIndex%len(cfg.Channels)]
	state.NextIndex = (state.NextIndex + 1) % len(cfg.Channels)
	channelState := state.Channels[channel]

	posts, readErr := s.reader.ReadAfter(ctx, channel, channelState.LastPostID)
	var runErr error
	if readErr != nil {
		runErr = fmt.Errorf("read telegram channel %s: %w", channel, readErr)
	}
	for _, post := range posts {
		if post.ID <= channelState.LastPostID {
			continue
		}
		message, err := s.handlePost(ctx, cfg, &state, channel, post)
		if err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("schedule reset for telegram post %s/%d: %w", channel, post.ID, err))
			break
		}
		channelState.LastPostID = post.ID
		state.Recent = append(state.Recent, message)
	}
	if len(state.Recent) > codexResetWatchRecentLimit {
		state.Recent = append([]CodexResetWatchMessage(nil), state.Recent[len(state.Recent)-codexResetWatchRecentLimit:]...)
	}
	checked := s.now().UTC()
	channelState.LastCheckedAt = &checked
	channelState.LastError = ""
	if runErr != nil {
		channelState.LastError = runErr.Error()
	}
	state.Channels[channel] = channelState
	if err := s.saveState(ctx, state); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

func (s *CodexResetWatchService) handlePost(ctx context.Context, cfg CodexResetWatchConfig, state *CodexResetWatchState, channel string, post telegramPost) (CodexResetWatchMessage, error) {
	postedAt := post.PostedAt.UTC()
	message := CodexResetWatchMessage{
		Channel:  channel,
		PostID:   post.ID,
		PostedAt: postedAt,
		Title:    truncateRunes(post.Title, codexResetWatchTitleMaxRunes),
		Kind:     classifyCodexResetPost(post.Title, post.Text),
	}
	now := s.now()
	switch {
	case message.Kind != CodexResetKindDirect:
		message.Outcome = CodexResetOutcomeIgnored
		return message, nil
	case now.Sub(postedAt) > codexResetWatchMaxPostAge:
		message.Outcome = CodexResetOutcomeStale
		return message, nil
	case state.LastTriggeredAt != nil && absDuration(postedAt.Sub(*state.LastTriggeredAt)) < codexResetWatchEventWindow:
		message.Outcome = CodexResetOutcomeMerged
		return message, nil
	}

	// Every new confirmation is checked against every kept one, so all kept
	// confirmations stay pairwise within the window. Channels no longer configured
	// never count toward the quorum.
	configured := make(map[string]bool, len(cfg.Channels))
	for _, c := range cfg.Channels {
		configured[c] = true
	}
	pending := make([]CodexResetWatchConfirmation, 0, len(state.Pending)+1)
	hasChannel := false
	for _, c := range state.Pending {
		if !configured[c.Channel] || absDuration(postedAt.Sub(c.PostedAt)) >= codexResetWatchEventWindow || now.Sub(c.PostedAt) > codexResetWatchMaxPostAge {
			continue
		}
		hasChannel = hasChannel || c.Channel == channel
		pending = append(pending, c)
	}
	if !hasChannel {
		pending = append(pending, CodexResetWatchConfirmation{Channel: channel, PostID: post.ID, PostedAt: postedAt})
	}
	sort.SliceStable(pending, func(i, j int) bool { return pending[i].PostedAt.Before(pending[j].PostedAt) })
	if len(pending) < cfg.MinConfirmations {
		state.Pending = pending
		message.Outcome = CodexResetOutcomeAwaiting
		return message, nil
	}

	first := pending[0]
	evidence := make([]string, 0, len(pending))
	for _, c := range pending {
		evidence = append(evidence, fmt.Sprintf("@%s #%d", c.Channel, c.PostID))
	}
	schedule, created, err := s.scheduler.CreateFromSource(ctx, fmt.Sprintf("telegram:%s:%d", first.Channel, first.PostID), CreateSubscriptionResetScheduleInput{
		RunAt:          now.Add(time.Duration(cfg.DelayMinutes) * time.Minute),
		ResetDaily:     cfg.ResetDaily,
		ResetWeekly:    cfg.ResetWeekly,
		ResetMonthly:   cfg.ResetMonthly,
		ActorUserEmail: "telegram " + strings.Join(evidence, ", "),
	})
	if err != nil {
		return message, err
	}
	state.LastTriggeredAt = &postedAt
	state.Pending = []CodexResetWatchConfirmation{}
	if !created {
		message.Outcome = CodexResetOutcomeDuplicate
		return message, nil
	}
	id := schedule.ID
	message.ScheduleID = &id
	message.Outcome = CodexResetOutcomeScheduled
	slog.Info("codex_reset_watch_scheduled", "confirmations", strings.Join(evidence, ", "), "schedule_id", id, "run_at", schedule.RunAt)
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

// classifyCodexResetPost reads the headline (and, for banked resets, the body) of a
// channel post. Headlines seen in the default channels include
// "Direct usage reset confirmed", "Codex reset confirmed", "Codex 额度已重置",
// "Banked reset issued", "Codex 重置卡已发放", "Codex reset expected by ...",
// "93% chance of a Codex reset ..." and "Codex 额度即将重置". @codex_resets uses
// "Codex reset confirmed" for banked resets too, so the body decides those.
func classifyCodexResetPost(title, text string) string {
	t := strings.ToLower(title)
	body := strings.ToLower(text)
	switch {
	case t == "":
		return CodexResetKindOther
	case containsAny(t, "announced", "upcoming", "probability", "possible", "expected", "chance", "即将", "即將", "预计", "預計"):
		return CodexResetKindForecast
	case strings.Contains(t, "direct usage reset"):
		return CodexResetKindDirect
	case containsAny(t, "banked", "重置卡", "reset card") || containsAny(body, "banked", "重置卡", "reset card"):
		return CodexResetKindBanked
	case containsAny(t, "reset confirmed", "额度已重置", "額度已重置"):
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
	telegramPreviewPostID     = regexp.MustCompile(`data-post="[^"/]+/(\d+)"`)
)

const telegramPreviewMessageMarker = `<div class="tgme_widget_message_wrap`

// parseTelegramEmbed reads one post: a t.me/<channel>/<id>?embed=1 page or one message
// block of a t.me/s/<channel> page. It returns nil, nil when there is no post.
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
		post.ForwardText = telegramForwardText(string(text[1]))
		for _, line := range strings.Split(post.Text, "\n") {
			line = strings.TrimSpace(strings.TrimLeftFunc(line, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }))
			if line != "" {
				post.Title = line
				break
			}
		}
	}
	return post, nil
}

// parseTelegramPreview reads every post on a t.me/s/<channel> page, oldest first.
func parseTelegramPreview(body []byte) ([]telegramPost, error) {
	blocks := strings.Split(string(body), telegramPreviewMessageMarker)
	posts := make([]telegramPost, 0, len(blocks))
	for _, block := range blocks[1:] {
		idMatch := telegramPreviewPostID.FindStringSubmatch(block)
		if idMatch == nil {
			continue
		}
		id, err := strconv.ParseInt(idMatch[1], 10, 64)
		if err != nil {
			continue
		}
		post, err := parseTelegramEmbed([]byte(block))
		if err != nil {
			return nil, err
		}
		if post == nil {
			continue
		}
		post.ID = id
		posts = append(posts, *post)
	}
	sort.Slice(posts, func(i, j int) bool { return posts[i].ID < posts[j].ID })
	return posts, nil
}

// telegramWebReader reads public channels without logging in. It uses the
// t.me/s/<channel> preview when the channel allows it and otherwise walks the
// per-post embed pages, stepping over deleted posts.
type telegramWebReader struct {
	client *http.Client
}

func newTelegramWebReader() *telegramWebReader {
	return &telegramWebReader{client: &http.Client{
		Timeout: codexResetWatchFetchTimeout,
		// A disabled preview redirects to the channel page; treat that as "no preview".
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (r *telegramWebReader) get(ctx context.Context, url string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", codexResetWatchUserAgent)
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, codexResetWatchMaxBodyBytes))
	return resp.StatusCode, body, err
}

func (r *telegramWebReader) ReadAfter(ctx context.Context, channel string, after int64) ([]telegramPost, error) {
	if !codexResetWatchChannelPattern.MatchString(channel) {
		return nil, fmt.Errorf("invalid telegram channel %q", channel)
	}
	posts, err := r.readPreview(ctx, channel, after)
	if errors.Is(err, errTelegramPreviewDisabled) {
		return r.scanEmbeds(ctx, channel, after)
	}
	return posts, err
}

func (r *telegramWebReader) readPreview(ctx context.Context, channel string, after int64) ([]telegramPost, error) {
	byID := map[int64]telegramPost{}
	url := fmt.Sprintf("https://t.me/s/%s", channel)
	for page := 0; page < codexResetWatchPreviewPages; page++ {
		status, body, err := r.get(ctx, url)
		if err != nil {
			return nil, err
		}
		if status >= 300 && status < 400 {
			return nil, errTelegramPreviewDisabled
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("unexpected status %d", status)
		}
		posts, err := parseTelegramPreview(body)
		if err != nil {
			return nil, err
		}
		if len(posts) == 0 {
			if page == 0 {
				return nil, errTelegramPreviewDisabled
			}
			break
		}
		for _, p := range posts {
			if p.ID > after {
				byID[p.ID] = p
			}
		}
		oldest := posts[0].ID
		if after <= 0 || oldest <= after+1 {
			break
		}
		url = fmt.Sprintf("https://t.me/s/%s?before=%d", channel, oldest)
	}
	out := make([]telegramPost, 0, len(byID))
	for _, p := range byID {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *telegramWebReader) scanEmbeds(ctx context.Context, channel string, after int64) ([]telegramPost, error) {
	type result struct {
		post *telegramPost
		err  error
	}
	results := make([]result, codexResetWatchScanWindow)
	sem := make(chan struct{}, codexResetWatchFetchParallel)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			id := after + 1 + int64(i)
			status, body, err := r.get(ctx, fmt.Sprintf("https://t.me/%s/%d?embed=1&mode=tme", channel, id))
			if err == nil && status != http.StatusOK {
				err = fmt.Errorf("post %d: unexpected status %d", id, status)
			}
			if err != nil {
				results[i] = result{err: err}
				return
			}
			post, err := parseTelegramEmbed(body)
			if post != nil {
				post.ID = id
			}
			results[i] = result{post: post, err: err}
		}(i)
	}
	wg.Wait()
	posts := make([]telegramPost, 0)
	for _, res := range results {
		if res.err != nil {
			return posts, res.err
		}
		if res.post != nil {
			posts = append(posts, *res.post)
		}
	}
	return posts, nil
}
