//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func readTelegramFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "telegram_reset_watch", name))
	require.NoError(t, err)
	return body
}

func TestParseTelegramEmbedReadsTitleAndTime(t *testing.T) {
	post, err := parseTelegramEmbed(readTelegramFixture(t, "direct_reset.html"))
	require.NoError(t, err)
	require.NotNil(t, post)
	require.Equal(t, "Direct usage reset confirmed", post.Title)
	require.Equal(t, time.Date(2026, 12, 19, 23, 9, 35, 0, time.UTC), post.PostedAt.UTC())
	require.Contains(t, post.Text, "The tracker recorded a direct usage reset.")
}

func TestParseTelegramEmbedMissingPostReturnsNil(t *testing.T) {
	post, err := parseTelegramEmbed(readTelegramFixture(t, "not_found.html"))
	require.NoError(t, err)
	require.Nil(t, post)
}

func TestParseTelegramEmbedServiceMessageHasNoTitle(t *testing.T) {
	post, err := parseTelegramEmbed(readTelegramFixture(t, "service_message.html"))
	require.NoError(t, err)
	require.NotNil(t, post)
	require.Empty(t, post.Title)
}

func TestParseTelegramPreviewReadsEveryPost(t *testing.T) {
	posts, err := parseTelegramPreview(readTelegramFixture(t, "preview_codexresetalerts.html"))
	require.NoError(t, err)
	require.Len(t, posts, 20)
	last := posts[len(posts)-1]
	require.EqualValues(t, 124, last.ID)
	require.Equal(t, "Codex reset confirmed", last.Title)
	require.Equal(t, time.Date(2026, 12, 19, 21, 57, 0, 0, time.UTC), last.PostedAt.UTC().Truncate(time.Minute))
	for i := 1; i < len(posts); i++ {
		require.Less(t, posts[i-1].ID, posts[i].ID)
	}
}

func previewPost(t *testing.T, fixture string, id int64) telegramPost {
	t.Helper()
	posts, err := parseTelegramPreview(readTelegramFixture(t, fixture))
	require.NoError(t, err)
	for _, p := range posts {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("post %d not in %s", id, fixture)
	return telegramPost{}
}

func TestClassifyCodexResetPostAcrossChannels(t *testing.T) {
	embed := map[string]string{
		"direct_reset.html":          CodexResetKindDirect,
		"codex_reset_confirmed.html": CodexResetKindDirect,
		"banked.html":                CodexResetKindBanked,
		"announced.html":             CodexResetKindForecast,
		"probability.html":           CodexResetKindForecast,
		"service_message.html":       CodexResetKindOther,
	}
	for name, want := range embed {
		post, err := parseTelegramEmbed(readTelegramFixture(t, name))
		require.NoError(t, err, name)
		require.Equal(t, want, classifyCodexResetPost(post.Title, post.Text), name)
	}

	preview := []struct {
		fixture string
		id      int64
		want    string
	}{
		{"preview_codex_resets.html", 90, CodexResetKindDirect},
		{"preview_codex_resets.html", 83, CodexResetKindBanked}, // "Codex reset confirmed" headline, banked body
		{"preview_codex_resets.html", 81, CodexResetKindBanked},
		{"preview_codex_resets.html", 89, CodexResetKindForecast},
		{"preview_codex_resets.html", 79, CodexResetKindForecast},
		{"preview_aisenteylab.html", 115, CodexResetKindDirect},
		{"preview_aisenteylab.html", 107, CodexResetKindBanked},
		{"preview_aisenteylab.html", 114, CodexResetKindForecast},
		{"preview_aisenteylab.html", 106, CodexResetKindForecast},
		{"preview_codexresetalerts.html", 124, CodexResetKindDirect},
		{"preview_codexresetalerts.html", 116, CodexResetKindBanked},
		{"preview_codexresetalerts.html", 123, CodexResetKindForecast},
		{"preview_codexresetalerts.html", 111, CodexResetKindForecast},
	}
	for _, tc := range preview {
		post := previewPost(t, tc.fixture, tc.id)
		require.Equal(t, tc.want, classifyCodexResetPost(post.Title, post.Text), "%s #%d %q", tc.fixture, tc.id, post.Title)
	}
}

// --- watcher ---

type memorySettingRepo struct {
	mu     sync.Mutex
	values map[string]string
}

func newMemorySettingRepo() *memorySettingRepo {
	return &memorySettingRepo{values: map[string]string{}}
}

func (r *memorySettingRepo) Get(_ context.Context, key string) (*Setting, error) {
	v, err := r.GetValue(context.Background(), key)
	if err != nil {
		return nil, err
	}
	return &Setting{Key: key, Value: v}, nil
}
func (r *memorySettingRepo) GetValue(_ context.Context, key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}
func (r *memorySettingRepo) Set(_ context.Context, key, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.values[key] = value
	return nil
}
func (r *memorySettingRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return nil, errors.New("not implemented")
}
func (r *memorySettingRepo) SetMultiple(context.Context, map[string]string) error {
	return errors.New("not implemented")
}
func (r *memorySettingRepo) GetAll(context.Context) (map[string]string, error) {
	return nil, errors.New("not implemented")
}
func (r *memorySettingRepo) Delete(_ context.Context, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.values, key)
	return nil
}

type fakeTelegramReader struct {
	mu    sync.Mutex
	posts map[string][]telegramPost
	fail  map[string]error
	reads []string
}

func (f *fakeTelegramReader) ReadAfter(_ context.Context, channel string, after int64) ([]telegramPost, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, channel)
	if err := f.fail[channel]; err != nil {
		return nil, err
	}
	out := []telegramPost{}
	for _, p := range f.posts[channel] {
		if p.ID > after {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakeTelegramReader) add(channel string, id int64, postedAt time.Time, title, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts[channel] = append(f.posts[channel], telegramPost{ID: id, PostedAt: postedAt, Title: title, Text: text})
}

type watchHarness struct {
	svc      *CodexResetWatchService
	settings *memorySettingRepo
	repo     *fakeResetScheduleRepo
	reader   *fakeTelegramReader
	now      time.Time
}

func newWatchHarness(t *testing.T, cfg *CodexResetWatchConfig) *watchHarness {
	t.Helper()
	repo := newFakeResetScheduleRepo(1)
	h := &watchHarness{settings: newMemorySettingRepo(), repo: repo, reader: &fakeTelegramReader{posts: map[string][]telegramPost{}, fail: map[string]error{}}}
	h.now = time.Date(2026, 12, 20, 0, 0, 30, 0, time.UTC)
	schedules := NewSubscriptionResetScheduleService(repo, &fakeQuotaResetter{}, nil)
	schedules.now = func() time.Time { return h.now }
	h.svc = NewCodexResetWatchService(h.settings, schedules, h.reader)
	h.svc.now = func() time.Time { return h.now }
	if cfg != nil {
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		require.NoError(t, h.settings.Set(context.Background(), CodexResetWatchConfigKey, string(raw)))
	}
	return h
}

func enabledWatchConfig() *CodexResetWatchConfig {
	cfg := defaultCodexResetWatchConfig()
	cfg.Enabled = true
	return &cfg
}

func (h *watchHarness) state(t *testing.T) CodexResetWatchState {
	t.Helper()
	overview, err := h.svc.GetOverview(context.Background())
	require.NoError(t, err)
	return overview.State
}

// pollAll reads every configured channel once, in rotation order.
func (h *watchHarness) pollAll(t *testing.T) {
	t.Helper()
	for range defaultCodexResetWatchChannels {
		require.NoError(t, h.svc.RunOnce(context.Background()))
	}
}

func TestCodexResetWatchDisabledDoesNothing(t *testing.T) {
	h := newWatchHarness(t, nil)
	require.NoError(t, h.svc.RunOnce(context.Background()))
	require.Empty(t, h.reader.reads)
	require.Empty(t, h.repo.schedules)
}

func TestCodexResetWatchReadsOneChannelPerRunInRotation(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.pollAll(t)
	h.pollAll(t)
	want := append(append([]string{}, defaultCodexResetWatchChannels...), defaultCodexResetWatchChannels...)
	require.Equal(t, want, h.reader.reads)
}

func TestCodexResetWatchNeedsTwoChannelsToConfirm(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.reader.add("codexresetalerts", 125, h.now.Add(-40*time.Minute), "Codex reset confirmed", "Our checks show that Codex usage limits reset.")
	h.pollAll(t)

	require.Empty(t, h.repo.schedules, "one channel is not enough")
	st := h.state(t)
	require.Equal(t, CodexResetOutcomeAwaiting, st.Recent[len(st.Recent)-1].Outcome)
	require.Len(t, st.Pending, 1)

	h.now = h.now.Add(10 * time.Minute)
	h.reader.add("aisenteylab", 116, h.now.Add(-5*time.Minute), "Codex 额度已重置", "所有付费用户的 Codex 额度已重置。")
	h.pollAll(t)

	require.Len(t, h.repo.schedules, 1)
	s := h.repo.schedules[1]
	require.Equal(t, time.Date(2026, 12, 20, 0, 25, 0, 0, time.UTC), s.RunAt)
	require.Equal(t, "telegram:codexresetalerts:125", s.Source)
	require.Contains(t, s.CreatedByEmail, "@codexresetalerts #125")
	require.Contains(t, s.CreatedByEmail, "@aisenteylab #116")
	st = h.state(t)
	require.Equal(t, CodexResetOutcomeScheduled, st.Recent[len(st.Recent)-1].Outcome)
	require.Empty(t, st.Pending)

	// Later confirmations of the same reset are merged, not booked again.
	h.now = h.now.Add(10 * time.Minute)
	h.reader.add("willcodexreset", 372, h.now.Add(-time.Minute), "Direct usage reset confirmed", "")
	h.reader.add("codex_resets", 91, h.now.Add(-time.Minute), "Codex reset confirmed", "Back to 100%. - Tibo")
	h.pollAll(t)
	require.Len(t, h.repo.schedules, 1)
	st = h.state(t)
	require.Equal(t, CodexResetOutcomeMerged, st.Recent[len(st.Recent)-1].Outcome)
}

func TestCodexResetWatchSameChannelTwiceIsNotAQuorum(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.reader.add("codexresetalerts", 125, h.now.Add(-20*time.Minute), "Codex reset confirmed", "")
	h.reader.add("codexresetalerts", 126, h.now.Add(-10*time.Minute), "Codex reset confirmed", "")
	h.pollAll(t)
	require.Empty(t, h.repo.schedules)
}

func TestCodexResetWatchConfirmationsTooFarApartDoNotCombine(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.reader.add("codexresetalerts", 125, h.now.Add(-5*time.Hour), "Codex reset confirmed", "")
	h.reader.add("aisenteylab", 116, h.now.Add(-time.Minute), "Codex 额度已重置", "")
	h.pollAll(t)
	require.Empty(t, h.repo.schedules)
}

func TestCodexResetWatchIgnoresBankedForecastAndStalePosts(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.reader.add("codex_resets", 91, h.now.Add(-time.Minute), "Codex reset confirmed", "Banked reset is online - Tibo")
	h.reader.add("aisenteylab", 116, h.now.Add(-time.Minute), "Codex 重置卡已发放", "")
	h.reader.add("codexresetalerts", 125, h.now.Add(-time.Minute), "93% chance of a Codex reset by Dec 21", "")
	h.reader.add("willcodexreset", 372, h.now.Add(-13*time.Hour), "Direct usage reset confirmed", "")
	h.reader.add("codexresetalerts", 126, h.now.Add(-13*time.Hour), "Codex reset confirmed", "")
	h.pollAll(t)

	require.Empty(t, h.repo.schedules)
	outcomes := map[string]int{}
	for _, m := range h.state(t).Recent {
		outcomes[m.Outcome]++
	}
	require.Equal(t, map[string]int{CodexResetOutcomeIgnored: 3, CodexResetOutcomeStale: 2}, outcomes)
}

func TestCodexResetWatchStartsAfterSeedPosts(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.reader.add("codexresetalerts", 124, h.now.Add(-2*time.Hour), "Codex reset confirmed", "")
	h.reader.add("aisenteylab", 115, h.now.Add(-2*time.Hour), "Codex 额度已重置", "")
	h.pollAll(t)
	require.Empty(t, h.repo.schedules)
	require.Empty(t, h.state(t).Recent)
}

func TestCodexResetWatchKeepsPositionOnReadError(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.reader.fail["willcodexreset"] = errors.New("network down")
	require.Error(t, h.svc.RunOnce(context.Background()))
	st := h.state(t)
	ch := st.Channels["willcodexreset"]
	require.EqualValues(t, 371, ch.LastPostID)
	require.Contains(t, ch.LastError, "network down")

	// The failing channel does not block the rotation.
	require.NoError(t, h.svc.RunOnce(context.Background()))
	require.Equal(t, []string{"willcodexreset", "codex_resets"}, h.reader.reads)
}

func TestCodexResetWatchUpdateConfigValidates(t *testing.T) {
	h := newWatchHarness(t, nil)
	ctx := context.Background()
	base := func() CodexResetWatchConfig { return *enabledWatchConfig() }

	bad := base()
	bad.Channels = []string{"willcodexreset", "bad channel!"}
	_, err := h.svc.UpdateConfig(ctx, bad)
	require.Error(t, err)

	bad = base()
	bad.Channels = nil
	_, err = h.svc.UpdateConfig(ctx, bad)
	require.Error(t, err)

	bad = base()
	bad.MinConfirmations = 5
	_, err = h.svc.UpdateConfig(ctx, bad)
	require.Error(t, err)

	bad = base()
	bad.DelayMinutes = 0
	_, err = h.svc.UpdateConfig(ctx, bad)
	require.Error(t, err)

	bad = base()
	bad.ResetDaily, bad.ResetWeekly, bad.ResetMonthly = false, false, false
	_, err = h.svc.UpdateConfig(ctx, bad)
	require.Error(t, err)

	good := base()
	good.Channels = []string{"@WillCodexReset", "https://t.me/codex_resets", "willcodexreset"}
	good.MinConfirmations = 2
	overview, err := h.svc.UpdateConfig(ctx, good)
	require.NoError(t, err)
	require.Equal(t, []string{"willcodexreset", "codex_resets"}, overview.Config.Channels)
}

func TestCodexResetWatchDefaultConfig(t *testing.T) {
	h := newWatchHarness(t, nil)
	overview, err := h.svc.GetOverview(context.Background())
	require.NoError(t, err)
	cfg := overview.Config
	require.False(t, cfg.Enabled)
	require.Equal(t, []string{"willcodexreset", "codex_resets", "aisenteylab", "codexresetalerts"}, cfg.Channels)
	require.Equal(t, 2, cfg.MinConfirmations)
	require.Equal(t, 15, cfg.DelayMinutes)
	require.Equal(t, 10*time.Minute/4, codexResetWatchTick(len(cfg.Channels)))
}

func TestCodexResetWatchIgnoresPendingFromRemovedChannels(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.reader.add("codexresetalerts", 125, h.now.Add(-30*time.Minute), "Codex reset confirmed", "")
	h.pollAll(t)
	require.Len(t, h.state(t).Pending, 1)

	cfg := *enabledWatchConfig()
	cfg.Channels = []string{"willcodexreset", "codex_resets", "aisenteylab"}
	_, err := h.svc.UpdateConfig(context.Background(), cfg)
	require.NoError(t, err)

	h.reader.add("aisenteylab", 116, h.now.Add(-time.Minute), "Codex 额度已重置", "")
	for range cfg.Channels {
		require.NoError(t, h.svc.RunOnce(context.Background()))
	}
	require.Empty(t, h.repo.schedules, "a removed channel must not count toward the quorum")
}

func TestCodexResetWatchQuorumMustFitInOneWindow(t *testing.T) {
	cfg := enabledWatchConfig()
	cfg.MinConfirmations = 3
	h := newWatchHarness(t, cfg)
	// Regression guard: the -2h post is within 3h of both others, but the three span 4h.
	h.reader.add("codexresetalerts", 125, h.now.Add(-4*time.Hour), "Codex reset confirmed", "")
	h.reader.add("aisenteylab", 116, h.now, "Codex 额度已重置", "")
	h.reader.add("codex_resets", 91, h.now.Add(-2*time.Hour), "Codex reset confirmed", "")
	h.pollAll(t)
	require.Empty(t, h.repo.schedules)
}
