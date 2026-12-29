//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/require"
)

type forwardTestReader struct{ posts []telegramPost }

func (r *forwardTestReader) ReadInitial(_ context.Context, _ string, _ int64) ([]telegramPost, bool, error) {
	return r.posts, true, nil
}

func (r *forwardTestReader) ReadNew(_ context.Context, _ string, after int64) ([]telegramPost, error) {
	var posts []telegramPost
	for _, post := range r.posts {
		if post.ID > after {
			posts = append(posts, post)
		}
	}
	return posts, nil
}

type forwardRoundTrip func(*http.Request) (*http.Response, error)

func (f forwardRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func forwardResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestTelegramDiscordForwardRetriesOnlyUnsentParts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	settings := &memorySettingRepo{values: map[string]string{}}
	reader := &forwardTestReader{posts: []telegramPost{
		{ID: 1, PostedAt: now.Add(-time.Minute), Text: "old"},
		{ID: 2, PostedAt: now.Add(time.Second), Text: "new post"},
	}}
	translations, attempts := 0, 0
	type forwardEmbed struct {
		Title       string `json:"title"`
		URL         string `json:"url"`
		Description string `json:"description"`
		Timestamp   string `json:"timestamp"`
		Footer      struct {
			Text string `json:"text"`
		} `json:"footer"`
	}
	type forwardPayload struct {
		Content         string         `json:"content"`
		Embeds          []forwardEmbed `json:"embeds"`
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	var messages []forwardPayload
	client := &http.Client{Transport: forwardRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "translate.googleapis.com" {
			translations++
			require.Equal(t, "auto", req.URL.Query().Get("sl"))
			require.Equal(t, "zh-TW", req.URL.Query().Get("tl"))
			require.Equal(t, "new post", req.URL.Query().Get("q"))
			body, _ := json.Marshal([]any{[]any{[]any{strings.Repeat("測", 5000), "new post"}}})
			return forwardResponse(http.StatusOK, string(body)), nil
		}
		require.Equal(t, "discord.com", req.URL.Host)
		attempts++
		if attempts == 2 {
			return forwardResponse(http.StatusTooManyRequests, "rate limited"), nil
		}
		var payload forwardPayload
		require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
		require.Len(t, payload.Embeds, 1)
		require.LessOrEqual(t, len(utf16.Encode([]rune(payload.Embeds[0].Description))), 4096)
		messages = append(messages, payload)
		return forwardResponse(http.StatusNoContent, ""), nil
	})}
	svc := &TelegramDiscordForwardService{settings: settings, reader: reader, client: client, translationURL: "https://translate.googleapis.com/translate_a/single", now: func() time.Time { return now }, owner: "test"}
	input := TelegramDiscordForwardInput{Enabled: true, Channels: []string{"@newchannel"}, WebhookURL: "https://discord.com/api/webhooks/123/token", MessageContent: "  <@&42> 新消息  "}
	overview, err := svc.UpdateConfig(ctx, input)
	require.NoError(t, err)
	require.True(t, overview.HasWebhook)
	require.Equal(t, "<@&42> 新消息", overview.MessageContent)
	require.Equal(t, []string{"newchannel"}, overview.Channels)
	encoded, err := json.Marshal(overview)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), input.WebhookURL)

	err = svc.RunOnce(ctx)
	require.ErrorContains(t, err, "HTTP 429")
	state, err := svc.loadState(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, state.Channels["newchannel"].Pending.NextPart)
	require.Equal(t, int64(1), state.Channels["newchannel"].LastPostID)

	require.NoError(t, svc.RunOnce(ctx))
	state, err = svc.loadState(ctx)
	require.NoError(t, err)
	require.Nil(t, state.Channels["newchannel"].Pending)
	require.Equal(t, int64(2), state.Channels["newchannel"].LastPostID)
	require.Equal(t, 1, translations)
	require.Len(t, messages, 2)
	// The plain message and its role mention go with the first part only.
	require.Equal(t, "<@&42> 新消息", messages[0].Content)
	require.Equal(t, []string{"roles", "users", "everyone"}, messages[0].AllowedMentions.Parse)
	require.Empty(t, messages[1].Content)
	require.Empty(t, messages[1].AllowedMentions.Parse)
	require.NotEqual(t, messages[0].Embeds[0].Description, messages[1].Embeds[0].Description)
	for i, message := range messages {
		require.Equal(t, "@newchannel", message.Embeds[0].Title)
		require.Equal(t, "https://t.me/newchannel/2", message.Embeds[0].URL)
		require.Equal(t, now.Add(time.Second).Format(time.RFC3339), message.Embeds[0].Timestamp)
		require.Equal(t, []string{"第 1/2 段", "第 2/2 段"}[i], message.Embeds[0].Footer.Text)
	}
	require.NoError(t, svc.RunOnce(ctx))
	require.Len(t, messages, 2)
}

func TestTelegramDiscordForwardRejectsUnsafeWebhookAndPreservesSecret(t *testing.T) {
	ctx := context.Background()
	settings := &memorySettingRepo{values: map[string]string{}}
	svc := &TelegramDiscordForwardService{settings: settings, now: time.Now, owner: "test"}
	input := TelegramDiscordForwardInput{Enabled: true, Channels: []string{"example"}, WebhookURL: "https://discord.com/api/webhooks/123/token"}
	_, err := svc.UpdateConfig(ctx, input)
	require.NoError(t, err)
	input.WebhookURL = ""
	_, err = svc.UpdateConfig(ctx, input)
	require.NoError(t, err)
	cfg, err := svc.loadConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, "https://discord.com/api/webhooks/123/token", cfg.WebhookURL)
	for _, webhook := range []string{"http://discord.com/api/webhooks/123/token", "https://discord.com.evil.example/api/webhooks/123/token", "https://discord.com/api/webhooks/123/token?redirect=x", "https://user@discord.com/api/webhooks/123/token"} {
		input.WebhookURL = webhook
		_, err := svc.UpdateConfig(ctx, input)
		require.Error(t, err, webhook)
	}
	input.WebhookURL, input.Enabled, input.ClearWebhook = "", false, true
	overview, err := svc.UpdateConfig(ctx, input)
	require.NoError(t, err)
	require.False(t, overview.HasWebhook)
}

func TestTelegramDiscordForwardLimitsMessageContent(t *testing.T) {
	ctx := context.Background()
	svc := &TelegramDiscordForwardService{settings: newMemorySettingRepo(), now: time.Now, owner: "test"}
	input := TelegramDiscordForwardInput{Channels: []string{"example"}, MessageContent: strings.Repeat("字", 2001)}
	_, err := svc.UpdateConfig(ctx, input)
	require.ErrorContains(t, err, "2000")
	input.MessageContent = strings.Repeat("字", 2000)
	overview, err := svc.UpdateConfig(ctx, input)
	require.NoError(t, err)
	require.Len(t, []rune(overview.MessageContent), 2000)
	input.MessageContent = ""
	overview, err = svc.UpdateConfig(ctx, input)
	require.NoError(t, err)
	require.Empty(t, overview.MessageContent)
}

func TestTelegramForwardReadNewFiltersOlderPosts(t *testing.T) {
	client := &http.Client{Transport: forwardRoundTrip(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "999", req.URL.Query().Get("after"))
		return forwardResponse(http.StatusOK, `<div class="tgme_channel_history"><div class="tgme_widget_message_wrap"><div data-post="example/1"><time datetime="2026-12-28T00:00:00Z"></time><div class="tgme_widget_message_text">old</div></div></div></div>`), nil
	})}
	posts, err := (&telegramWebReader{client: client}).ReadNew(context.Background(), "example", 999)
	require.NoError(t, err)
	require.Empty(t, posts)
}

func TestTelegramForwardTextKeepsLinks(t *testing.T) {
	text := telegramForwardText(`消息<br><a href="https://example.com/news">原文</a> <a href="https://example.com/same">https://example.com/same</a>`)
	require.Equal(t, "消息\n原文 (https://example.com/news) https://example.com/same", text)
}

func TestTelegramDiscordForwardSendsOriginalWhenGoogleIsUnavailable(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	settings := newMemorySettingRepo()
	reader := &forwardTestReader{posts: []telegramPost{{ID: 1, PostedAt: now.Add(time.Second), Text: "Hello world"}}}
	var delivered string
	client := &http.Client{Transport: forwardRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "translate.googleapis.com" {
			return forwardResponse(http.StatusTooManyRequests, ""), nil
		}
		var payload struct {
			Content string `json:"content"`
			Embeds  []struct {
				Description string `json:"description"`
				Footer      *struct {
					Text string `json:"text"`
				} `json:"footer"`
			} `json:"embeds"`
			AllowedMentions struct {
				Parse []string `json:"parse"`
			} `json:"allowed_mentions"`
		}
		require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
		// Without a configured plain message nothing is sent outside the embed
		// and no mention can be triggered.
		require.Empty(t, payload.Content)
		require.Empty(t, payload.AllowedMentions.Parse)
		require.Len(t, payload.Embeds, 1)
		require.Nil(t, payload.Embeds[0].Footer)
		delivered = payload.Embeds[0].Description
		return forwardResponse(http.StatusNoContent, ""), nil
	})}
	svc := &TelegramDiscordForwardService{settings: settings, reader: reader, client: client, translationURL: "https://translate.googleapis.com/translate_a/single", now: func() time.Time { return now }, owner: "test"}
	_, err := svc.UpdateConfig(ctx, TelegramDiscordForwardInput{Enabled: true, Channels: []string{"example"}, WebhookURL: "https://discord.com/api/webhooks/123/token"})
	require.NoError(t, err)
	require.NoError(t, svc.RunOnce(ctx))
	require.Contains(t, delivered, "Google 翻譯暫時無法使用")
	require.Contains(t, delivered, "Hello world")
}
