package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	xhtml "golang.org/x/net/html"
)

const (
	telegramForwardConfigKey = "telegram_discord_forward_config"
	telegramForwardStateKey  = "telegram_discord_forward_state"
	telegramForwardLockKey   = "jobs:telegram-discord-forward"
	telegramForwardCycle     = time.Minute
	telegramForwardTimeout   = 2 * time.Minute
	telegramForwardChunkSize = 4000 // UTF-16 code units; Discord embed descriptions allow 4096 characters.
	// Discord message content allows 2000 characters.
	telegramForwardMaxMessageContent = 2000
	telegramForwardEmbedColor        = 0x229ED9
)

var (
	errTelegramForwardConfig         = infraerrors.BadRequest("TELEGRAM_FORWARD_INVALID", "请设置有效的 Telegram 频道与 Discord Webhook")
	errTelegramForwardMessageContent = infraerrors.BadRequest("TELEGRAM_FORWARD_MESSAGE_TOO_LONG", "纯文字消息最多 2000 个字符")
	discordWebhookPath               = regexp.MustCompile(`^/api(?:/v[0-9]+)?/webhooks/[0-9]+/[A-Za-z0-9._-]+$`)
)

type TelegramDiscordForwardConfig struct {
	Enabled    bool     `json:"enabled"`
	Channels   []string `json:"channels"`
	WebhookURL string   `json:"webhook_url,omitempty"`
	// MessageContent is plain text sent with the first embed of each post,
	// for example a role mention such as <@&123>.
	MessageContent string               `json:"message_content,omitempty"`
	StartedAt      time.Time            `json:"started_at,omitempty"`
	ChannelSince   map[string]time.Time `json:"channel_since,omitempty"`
}

type TelegramDiscordForwardInput struct {
	Enabled      bool     `json:"enabled"`
	Channels     []string `json:"channels"`
	WebhookURL   string   `json:"webhook_url"`
	ClearWebhook bool     `json:"clear_webhook"`
	// MessageContent replaces the saved plain message; empty clears it.
	MessageContent string `json:"message_content"`
}

type TelegramDiscordForwardChannel struct {
	LastPostID    int64                   `json:"last_post_id"`
	Initialized   bool                    `json:"initialized"`
	LastCheckedAt *time.Time              `json:"last_checked_at,omitempty"`
	LastError     string                  `json:"last_error"`
	Pending       *telegramForwardPending `json:"pending,omitempty"`
}

type telegramForwardPending struct {
	PostID   int64     `json:"post_id"`
	PostedAt time.Time `json:"posted_at,omitempty"`
	Chunks   []string  `json:"chunks"`
	NextPart int       `json:"next_part"`
}

type telegramDiscordForwardState struct {
	Channels  map[string]TelegramDiscordForwardChannel `json:"channels"`
	NextIndex int                                      `json:"next_index"`
}

type TelegramDiscordForwardOverview struct {
	Enabled        bool                                     `json:"enabled"`
	Channels       []string                                 `json:"channels"`
	HasWebhook     bool                                     `json:"has_webhook"`
	MessageContent string                                   `json:"message_content"`
	Status         map[string]TelegramDiscordForwardChannel `json:"status"`
}

type telegramForwardReader interface {
	ReadNew(context.Context, string, int64) ([]telegramPost, error)
	ReadInitial(context.Context, string, int64) ([]telegramPost, bool, error)
}

// The existing reader can bootstrap public previews immediately. For channels
// without a preview, it advances through per-post embeds until reaching the end.
func (r *telegramWebReader) ReadInitial(ctx context.Context, channel string, after int64) ([]telegramPost, bool, error) {
	if after > 0 {
		posts, err := r.ReadNew(ctx, channel, after)
		if err != nil {
			return posts, false, err
		}
		return posts, len(posts) == 0, nil
	}
	posts, err := r.readPreview(ctx, channel, 0)
	if !errors.Is(err, errTelegramPreviewDisabled) {
		return posts, err == nil, err
	}
	posts, err = r.scanEmbeds(ctx, channel, after)
	return posts, err == nil && len(posts) == 0, err
}

// ReadNew uses Telegram's forward pagination so a busy channel does not lose
// older unseen posts when more than one preview page arrived between polls.
func (r *telegramWebReader) ReadNew(ctx context.Context, channel string, after int64) ([]telegramPost, error) {
	if !codexResetWatchChannelPattern.MatchString(channel) {
		return nil, errors.New("invalid Telegram channel")
	}
	status, body, err := r.get(ctx, fmt.Sprintf("https://t.me/s/%s?after=%d", channel, after))
	if err != nil {
		return nil, err
	}
	if status >= 300 && status < 400 {
		return r.scanEmbeds(ctx, channel, after)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("telegram HTTP %d", status)
	}
	posts, err := parseTelegramPreview(body)
	if err != nil {
		return nil, err
	}
	newPosts := make([]telegramPost, 0, len(posts))
	for _, post := range posts {
		if post.ID > after {
			newPosts = append(newPosts, post)
		}
	}
	if len(posts) == 0 && !bytes.Contains(body, []byte("tgme_channel_history")) {
		return r.scanEmbeds(ctx, channel, after)
	}
	return newPosts, nil
}

type TelegramDiscordForwardService struct {
	settings       SettingRepository
	reader         telegramForwardReader
	client         *http.Client
	translationURL string
	lock           LeaderLockCache
	db             *sql.DB
	owner          string
	now            func() time.Time

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	start  sync.Once
	stop   sync.Once
}

type telegramForwardRedactedError struct{ message string }

func (e telegramForwardRedactedError) Error() string { return e.message }

func NewTelegramDiscordForwardService(settings SettingRepository, lock LeaderLockCache, db *sql.DB) *TelegramDiscordForwardService {
	ctx, cancel := context.WithCancel(context.Background())
	return &TelegramDiscordForwardService{
		settings: settings, reader: newTelegramWebReader(),
		client:         &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		translationURL: "https://translate.googleapis.com/translate_a/single",
		lock:           lock, db: db, owner: uuid.NewString(), now: time.Now, ctx: ctx, cancel: cancel,
	}
}

func (s *TelegramDiscordForwardService) Start() {
	if s == nil || s.settings == nil || s.reader == nil {
		return
	}
	s.start.Do(func() {
		s.wg.Add(1)
		go s.loop()
	})
}

func (s *TelegramDiscordForwardService) Stop() {
	if s == nil {
		return
	}
	s.stop.Do(func() { s.cancel(); s.wg.Wait() })
}

func (s *TelegramDiscordForwardService) loop() {
	defer s.wg.Done()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
			ctx, cancel := context.WithTimeout(s.ctx, telegramForwardTimeout)
			if err := s.RunOnce(ctx); err != nil && s.ctx.Err() == nil {
				slog.Warn("telegram_discord_forward_failed", "error", err)
			}
			cfg, err := s.loadConfig(ctx)
			cancel()
			delay := telegramForwardCycle
			if err == nil && cfg.Enabled && len(cfg.Channels) > 0 {
				delay /= time.Duration(len(cfg.Channels))
			}
			timer.Reset(delay)
		}
	}
}

func validDiscordWebhook(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" &&
		(strings.EqualFold(u.Hostname(), "discord.com") || strings.EqualFold(u.Hostname(), "discordapp.com")) &&
		u.RawQuery == "" && u.Fragment == "" && discordWebhookPath.MatchString(u.EscapedPath())
}

func (s *TelegramDiscordForwardService) loadConfig(ctx context.Context) (TelegramDiscordForwardConfig, error) {
	cfg := TelegramDiscordForwardConfig{Channels: append([]string(nil), defaultCodexResetWatchChannels...)}
	raw, err := s.settings.GetValue(ctx, telegramForwardConfigKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, fmt.Errorf("decode telegram forwarding config: %w", err)
	}
	return cfg, nil
}

func (s *TelegramDiscordForwardService) loadState(ctx context.Context) (telegramDiscordForwardState, error) {
	state := telegramDiscordForwardState{Channels: make(map[string]TelegramDiscordForwardChannel)}
	raw, err := s.settings.GetValue(ctx, telegramForwardStateKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && strings.TrimSpace(raw) == "") {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return state, fmt.Errorf("decode telegram forwarding state: %w", err)
	}
	if state.Channels == nil {
		state.Channels = make(map[string]TelegramDiscordForwardChannel)
	}
	return state, nil
}

func (s *TelegramDiscordForwardService) saveState(ctx context.Context, state telegramDiscordForwardState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.settings.Set(ctx, telegramForwardStateKey, string(raw))
}

func (s *TelegramDiscordForwardService) GetOverview(ctx context.Context) (*TelegramDiscordForwardOverview, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	state, err := s.loadState(ctx)
	if err != nil {
		return nil, err
	}
	// Pending translations are internal delivery state, not part of the UI API.
	status := make(map[string]TelegramDiscordForwardChannel, len(cfg.Channels))
	for _, channel := range cfg.Channels {
		entry := state.Channels[channel]
		entry.Pending = nil
		status[channel] = entry
	}
	return &TelegramDiscordForwardOverview{Enabled: cfg.Enabled, Channels: cfg.Channels, HasWebhook: cfg.WebhookURL != "", MessageContent: cfg.MessageContent, Status: status}, nil
}

func (s *TelegramDiscordForwardService) UpdateConfig(ctx context.Context, input TelegramDiscordForwardInput) (*TelegramDiscordForwardOverview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, acquired := tryAcquireSingletonLeaderLock(ctx, s.lock, s.db, telegramForwardLockKey, s.owner+":config", telegramForwardTimeout+time.Minute)
	if !acquired {
		return nil, infraerrors.Conflict("TELEGRAM_FORWARD_BUSY", "Telegram 转发正在处理消息，请稍后再保存")
	}
	defer release()
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	channels := make([]string, 0, len(input.Channels))
	seen := map[string]bool{}
	for _, raw := range input.Channels {
		channel := normalizeCodexResetWatchChannel(raw)
		if channel == "" || seen[channel] {
			continue
		}
		if !codexResetWatchChannelPattern.MatchString(channel) {
			return nil, errTelegramForwardConfig
		}
		seen[channel] = true
		channels = append(channels, channel)
	}
	if len(channels) == 0 || len(channels) > codexResetWatchMaxChannels || (input.ClearWebhook && strings.TrimSpace(input.WebhookURL) != "") {
		return nil, errTelegramForwardConfig
	}
	webhook := cfg.WebhookURL
	if input.ClearWebhook {
		webhook = ""
	}
	if strings.TrimSpace(input.WebhookURL) != "" {
		webhook = strings.TrimSpace(input.WebhookURL)
	}
	if webhook != "" && !validDiscordWebhook(webhook) {
		return nil, errTelegramForwardConfig
	}
	messageContent := strings.TrimSpace(input.MessageContent)
	if len([]rune(messageContent)) > telegramForwardMaxMessageContent {
		return nil, errTelegramForwardMessageContent
	}
	if input.Enabled && webhook == "" {
		return nil, errTelegramForwardConfig
	}
	now := s.now().UTC().Truncate(time.Second)
	if cfg.ChannelSince == nil {
		cfg.ChannelSince = make(map[string]time.Time)
	}
	previous := make(map[string]bool, len(cfg.Channels))
	for _, channel := range cfg.Channels {
		previous[channel] = true
	}
	for _, channel := range channels {
		if !cfg.Enabled || !previous[channel] || cfg.ChannelSince[channel].IsZero() {
			cfg.ChannelSince[channel] = now
		}
	}
	for channel := range cfg.ChannelSince {
		if !seen[channel] {
			delete(cfg.ChannelSince, channel)
		}
	}
	if input.Enabled && !cfg.Enabled {
		cfg.StartedAt = now
	}
	cfg.Enabled, cfg.Channels, cfg.WebhookURL, cfg.MessageContent = input.Enabled, channels, webhook, messageContent
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	if err := s.settings.Set(ctx, telegramForwardConfigKey, string(raw)); err != nil {
		return nil, err
	}
	return s.GetOverview(ctx)
}

func (s *TelegramDiscordForwardService) RunOnce(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, acquired := tryAcquireSingletonLeaderLock(ctx, s.lock, s.db, telegramForwardLockKey, s.owner, telegramForwardTimeout+time.Minute)
	if !acquired {
		return nil
	}
	defer release()
	cfg, err := s.loadConfig(ctx)
	if err != nil || !cfg.Enabled {
		return err
	}
	if len(cfg.Channels) == 0 || !validDiscordWebhook(cfg.WebhookURL) {
		return errTelegramForwardConfig
	}
	state, err := s.loadState(ctx)
	if err != nil {
		return err
	}
	if state.NextIndex < 0 {
		state.NextIndex = 0
	}
	channel := cfg.Channels[state.NextIndex%len(cfg.Channels)]
	state.NextIndex = (state.NextIndex + 1) % len(cfg.Channels)
	entry, exists := state.Channels[channel]
	if !exists {
		entry.LastPostID = codexResetWatchSeedPosts[channel]
		// The reset watcher already tracks the latest known post of its channels.
		if raw, loadErr := s.settings.GetValue(ctx, CodexResetWatchStateKey); loadErr == nil {
			var watch CodexResetWatchState
			if json.Unmarshal([]byte(raw), &watch) == nil {
				watched := watch.Channels[channel]
				since := cfg.ChannelSince[channel]
				if since.IsZero() {
					since = cfg.StartedAt
				}
				if watched.LastCheckedAt != nil && watched.LastCheckedAt.Before(since) && watched.LastPostID > entry.LastPostID {
					entry.LastPostID = watched.LastPostID
				}
			}
		}
	}
	entry.LastError = ""
	runErr := s.forwardChannel(ctx, cfg, &state, channel, &entry)
	checked := s.now().UTC()
	entry.LastCheckedAt = &checked
	if runErr != nil {
		entry.LastError = runErr.Error()
	}
	state.Channels[channel] = entry
	if err := s.saveState(ctx, state); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

func (s *TelegramDiscordForwardService) forwardChannel(ctx context.Context, cfg TelegramDiscordForwardConfig, state *telegramDiscordForwardState, channel string, entry *TelegramDiscordForwardChannel) error {
	if entry.Pending != nil {
		if err := s.deliverPending(ctx, cfg, state, channel, entry); err != nil {
			return err
		}
	}
	var posts []telegramPost
	var readErr error
	if !entry.Initialized {
		var initialized bool
		posts, initialized, readErr = s.reader.ReadInitial(ctx, channel, entry.LastPostID)
		entry.Initialized = initialized
	} else {
		posts, readErr = s.reader.ReadNew(ctx, channel, entry.LastPostID)
	}
	sort.Slice(posts, func(i, j int) bool { return posts[i].ID < posts[j].ID })
	for _, post := range posts {
		if post.ID <= entry.LastPostID {
			continue
		}
		since := cfg.ChannelSince[channel]
		if since.IsZero() {
			since = cfg.StartedAt
		}
		if post.PostedAt.Before(since) {
			entry.LastPostID = post.ID
			continue
		}
		translated := ""
		text := post.ForwardText
		if text == "" {
			text = post.Text
		}
		if strings.TrimSpace(text) != "" {
			var err error
			translated, err = s.translate(ctx, text)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				translated = "（Google 翻譯暫時無法使用，以下為原文）\n" + text
				entry.LastError = "Google 翻译暂时无法使用，已转发原文"
			}
		} else {
			translated = "（此貼文沒有文字，請開啟原文查看。）"
		}
		entry.Pending = &telegramForwardPending{PostID: post.ID, PostedAt: post.PostedAt, Chunks: splitTelegramForwardText(translated)}
		state.Channels[channel] = *entry
		if err := s.saveState(ctx, *state); err != nil {
			// No message was sent yet. Do not persist this transient in-memory
			// pending value at the end of the run after the write failed.
			entry.Pending = nil
			return err
		}
		if err := s.deliverPending(ctx, cfg, state, channel, entry); err != nil {
			return err
		}
	}
	if readErr != nil {
		return errors.New("读取 Telegram 频道失败，稍后重试")
	}
	return nil
}

// Preserve linked URLs that are otherwise lost when Telegram's HTML is reduced
// to visible text. The reset watcher keeps using its original plain-text field.
func telegramForwardText(fragment string) string {
	tokenizer := xhtml.NewTokenizer(strings.NewReader(fragment))
	var result, anchor strings.Builder
	link := ""
	for {
		switch tokenizer.Next() {
		case xhtml.ErrorToken:
			return strings.TrimSpace(result.String())
		case xhtml.TextToken:
			text := string(tokenizer.Text())
			_, _ = result.WriteString(text)
			if link != "" {
				_, _ = anchor.WriteString(text)
			}
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			tag := tokenizer.Token()
			if tag.Data == "br" {
				_ = result.WriteByte('\n')
			}
			if tag.Data == "a" {
				for _, attr := range tag.Attr {
					if attr.Key == "href" {
						u, err := url.Parse(attr.Val)
						if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
							link = u.String()
							anchor.Reset()
						}
					}
				}
			}
		case xhtml.EndTagToken:
			if tokenizer.Token().Data == "a" && link != "" {
				if strings.TrimSpace(anchor.String()) != link {
					_, _ = result.WriteString(" (" + link + ")")
				}
				link = ""
			}
		}
	}
}

func (s *TelegramDiscordForwardService) deliverPending(ctx context.Context, cfg TelegramDiscordForwardConfig, state *telegramDiscordForwardState, channel string, entry *TelegramDiscordForwardChannel) error {
	pending := entry.Pending
	if pending.PostID <= 0 || pending.NextPart < 0 || pending.NextPart > len(pending.Chunks) || len(pending.Chunks) == 0 {
		return errors.New("转发进度无效")
	}
	for pending.NextPart < len(pending.Chunks) {
		payload, err := json.Marshal(telegramForwardPayload(cfg, channel, pending))
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.WebhookURL, bytes.NewReader(payload))
		if err != nil {
			return errors.New("无效的 Discord Webhook 设置")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := s.client.Do(req)
		if err != nil {
			return errors.New("无法连接至 Discord Webhook，稍后重试")
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return telegramForwardRedactedError{message: fmt.Sprintf("Discord Webhook 响应 HTTP %d，稍后重试", resp.StatusCode)}
		}
		pending.NextPart++
		state.Channels[channel] = *entry
		if err := s.saveState(ctx, *state); err != nil {
			return err
		}
	}
	entry.LastPostID = pending.PostID
	entry.Pending = nil
	state.Channels[channel] = *entry
	return s.saveState(ctx, *state)
}

// telegramForwardPayload puts the translated post in an embed. The configured
// plain message goes with the first part only, so a role mention pings once
// per post; text inside embeds never triggers Discord mentions.
func telegramForwardPayload(cfg TelegramDiscordForwardConfig, channel string, pending *telegramForwardPending) map[string]any {
	embed := map[string]any{
		"title":       "@" + channel,
		"url":         fmt.Sprintf("https://t.me/%s/%d", channel, pending.PostID),
		"description": pending.Chunks[pending.NextPart],
		"color":       telegramForwardEmbedColor,
	}
	if len(pending.Chunks) > 1 {
		embed["footer"] = map[string]any{"text": fmt.Sprintf("第 %d/%d 段", pending.NextPart+1, len(pending.Chunks))}
	}
	if !pending.PostedAt.IsZero() {
		embed["timestamp"] = pending.PostedAt.UTC().Format(time.RFC3339)
	}
	payload := map[string]any{"embeds": []any{embed}, "allowed_mentions": map[string]any{"parse": []string{}}}
	if pending.NextPart == 0 && cfg.MessageContent != "" {
		payload["content"] = cfg.MessageContent
		payload["allowed_mentions"] = map[string]any{"parse": []string{"roles", "users", "everyone"}}
	}
	return payload
}

func (s *TelegramDiscordForwardService) translate(ctx context.Context, text string) (string, error) {
	var translated strings.Builder
	for _, chunk := range splitTextUTF16(text, 600) {
		endpoint, err := url.Parse(s.translationURL)
		if err != nil {
			return "", errors.New("翻译服务地址无效（Google）")
		}
		query := endpoint.Query()
		query.Set("client", "gtx")
		query.Set("sl", "auto")
		query.Set("tl", "zh-TW")
		query.Set("dt", "t")
		query.Set("q", chunk)
		endpoint.RawQuery = query.Encode()
		requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			cancel()
			return "", errors.New("无法建立 Google 翻译请求")
		}
		resp, err := s.client.Do(req)
		if err != nil {
			cancel()
			return "", errors.New("翻译服务连接失败（Google）")
		}
		var result []json.RawMessage
		if resp.StatusCode == http.StatusOK {
			err = json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&result)
		} else {
			err = fmt.Errorf("翻译服务 HTTP %d（Google）", resp.StatusCode)
		}
		_ = resp.Body.Close()
		cancel()
		if err != nil || len(result) == 0 {
			return "", errors.New("翻译服务未返回有效结果（Google）")
		}
		var sentences [][]json.RawMessage
		if err := json.Unmarshal(result[0], &sentences); err != nil || len(sentences) == 0 {
			return "", errors.New("翻译服务未返回有效结果（Google）")
		}
		before := translated.Len()
		for _, sentence := range sentences {
			if len(sentence) == 0 {
				continue
			}
			var part string
			if json.Unmarshal(sentence[0], &part) == nil {
				_, _ = translated.WriteString(part)
			}
		}
		if translated.Len() == before {
			return "", errors.New("翻译服务未返回文字（Google）")
		}
	}
	return translated.String(), nil
}

func splitTelegramForwardText(text string) []string {
	return splitTextUTF16(text, telegramForwardChunkSize)
}

func splitTextUTF16(text string, limit int) []string {
	var chunks []string
	var current strings.Builder
	units := 0
	for _, r := range text {
		width := utf16.RuneLen(r)
		if units+width > limit {
			chunks = append(chunks, current.String())
			current.Reset()
			units = 0
		}
		_, _ = current.WriteRune(r)
		units += width
	}
	if current.Len() > 0 {
		chunks = append(chunks, current.String())
	}
	return chunks
}

func (s *CodexResetWatchService) GetTelegramForward(ctx context.Context) (*TelegramDiscordForwardOverview, error) {
	if s == nil || s.forward == nil {
		return nil, errors.New("转发服务未启用（Telegram）")
	}
	return s.forward.GetOverview(ctx)
}

func (s *CodexResetWatchService) UpdateTelegramForward(ctx context.Context, input TelegramDiscordForwardInput) (*TelegramDiscordForwardOverview, error) {
	if s == nil || s.forward == nil {
		return nil, errors.New("转发服务未启用（Telegram）")
	}
	return s.forward.UpdateConfig(ctx, input)
}
