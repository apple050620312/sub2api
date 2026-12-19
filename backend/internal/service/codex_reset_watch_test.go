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

func TestClassifyCodexResetPost(t *testing.T) {
	cases := map[string]string{
		"direct_reset.html":          CodexResetKindDirect,
		"codex_reset_confirmed.html": CodexResetKindDirect,
		"banked.html":                CodexResetKindBanked,
		"announced.html":             CodexResetKindForecast,
		"probability.html":           CodexResetKindForecast,
		"service_message.html":       CodexResetKindOther,
	}
	for name, want := range cases {
		post, err := parseTelegramEmbed(readTelegramFixture(t, name))
		require.NoError(t, err, name)
		require.Equal(t, want, classifyCodexResetPost(post.Title), name)
	}
	require.Equal(t, CodexResetKindForecast, classifyCodexResetPost("Tibo announced an upcoming banked reset"))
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

type fakeTelegramFetcher struct {
	mu    sync.Mutex
	posts map[int64]*telegramPost
	fail  map[int64]error
	calls []int64
}

func (f *fakeTelegramFetcher) FetchPost(_ context.Context, _ string, id int64) (*telegramPost, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	if err := f.fail[id]; err != nil {
		return nil, err
	}
	return f.posts[id], nil
}

type watchHarness struct {
	svc      *CodexResetWatchService
	settings *memorySettingRepo
	repo     *fakeResetScheduleRepo
	fetcher  *fakeTelegramFetcher
	now      time.Time
}

func newWatchHarness(t *testing.T, cfg *CodexResetWatchConfig) *watchHarness {
	t.Helper()
	now := time.Date(2026, 12, 20, 0, 0, 30, 0, time.UTC)
	repo := newFakeResetScheduleRepo(1)
	schedules := NewSubscriptionResetScheduleService(repo, &fakeQuotaResetter{}, nil)
	schedules.now = func() time.Time { return now }
	h := &watchHarness{settings: newMemorySettingRepo(), repo: repo, fetcher: &fakeTelegramFetcher{posts: map[int64]*telegramPost{}, fail: map[int64]error{}}, now: now}
	h.svc = NewCodexResetWatchService(h.settings, schedules, h.fetcher)
	h.svc.now = func() time.Time { return h.now }
	if cfg != nil {
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		require.NoError(t, h.settings.Set(context.Background(), CodexResetWatchConfigKey, string(raw)))
	}
	return h
}

func enabledWatchConfig() *CodexResetWatchConfig {
	return &CodexResetWatchConfig{Enabled: true, Channel: "willcodexreset", DelayMinutes: 15, ResetDaily: true, ResetWeekly: true, ResetMonthly: true}
}

func (h *watchHarness) state(t *testing.T) CodexResetWatchState {
	t.Helper()
	overview, err := h.svc.GetOverview(context.Background())
	require.NoError(t, err)
	return overview.State
}

func TestCodexResetWatchDisabledDoesNothing(t *testing.T) {
	h := newWatchHarness(t, nil)
	require.NoError(t, h.svc.RunOnce(context.Background()))
	require.Empty(t, h.fetcher.calls)
	require.Empty(t, h.repo.schedules)
}

func TestCodexResetWatchSchedulesResetAfterDelay(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.fetcher.posts[372] = &telegramPost{ID: 372, PostedAt: h.now.Add(-10 * time.Minute), Title: "Direct usage reset confirmed"}

	require.NoError(t, h.svc.RunOnce(context.Background()))

	require.Len(t, h.repo.schedules, 1)
	s := h.repo.schedules[1]
	require.Equal(t, time.Date(2026, 12, 20, 0, 15, 0, 0, time.UTC), s.RunAt)
	require.Equal(t, "telegram:willcodexreset:372", s.Source)
	require.True(t, s.ResetDaily && s.ResetWeekly && s.ResetMonthly)
	require.Equal(t, SubscriptionResetScheduleStatusPending, s.Status)

	st := h.state(t)
	require.EqualValues(t, 372, st.LastPostID)
	require.Len(t, st.Recent, 1)
	require.Equal(t, CodexResetOutcomeScheduled, st.Recent[0].Outcome)
	require.NotNil(t, st.Recent[0].ScheduleID)
}

func TestCodexResetWatchStartsAfterSeedAndScansPastGaps(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.fetcher.posts[371] = &telegramPost{ID: 371, PostedAt: h.now.Add(-time.Hour), Title: "Direct usage reset confirmed"}
	h.fetcher.posts[371+25] = &telegramPost{ID: 396, PostedAt: h.now.Add(-time.Minute), Title: "Reset probability reached 87%"}

	require.NoError(t, h.svc.RunOnce(context.Background()))

	require.NotContains(t, h.fetcher.calls, int64(371), "history up to the seed post is never replayed")
	require.Empty(t, h.repo.schedules)
	st := h.state(t)
	require.EqualValues(t, 396, st.LastPostID)
	require.Equal(t, CodexResetOutcomeIgnored, st.Recent[0].Outcome)
}

func TestCodexResetWatchIgnoresBankedAndStalePosts(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.fetcher.posts[372] = &telegramPost{ID: 372, PostedAt: h.now.Add(-time.Minute), Title: "Banked reset issued"}
	h.fetcher.posts[373] = &telegramPost{ID: 373, PostedAt: h.now.Add(-13 * time.Hour), Title: "Direct usage reset confirmed"}

	require.NoError(t, h.svc.RunOnce(context.Background()))

	require.Empty(t, h.repo.schedules)
	st := h.state(t)
	require.Equal(t, CodexResetOutcomeIgnored, st.Recent[0].Outcome)
	require.Equal(t, CodexResetOutcomeStale, st.Recent[1].Outcome)
}

func TestCodexResetWatchMergesRepeatedConfirmations(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.fetcher.posts[372] = &telegramPost{ID: 372, PostedAt: h.now.Add(-30 * time.Minute), Title: "Direct usage reset confirmed"}
	require.NoError(t, h.svc.RunOnce(context.Background()))

	h.now = h.now.Add(5 * time.Minute)
	h.fetcher.posts[373] = &telegramPost{ID: 373, PostedAt: h.now.Add(-time.Minute), Title: "Codex reset confirmed"}
	require.NoError(t, h.svc.RunOnce(context.Background()))

	require.Len(t, h.repo.schedules, 1)
	st := h.state(t)
	require.EqualValues(t, 373, st.LastPostID)
	require.Equal(t, CodexResetOutcomeMerged, st.Recent[1].Outcome)
}

func TestCodexResetWatchStopsAtFetchErrorWithoutSkipping(t *testing.T) {
	h := newWatchHarness(t, enabledWatchConfig())
	h.fetcher.fail[372] = errors.New("network down")
	h.fetcher.posts[373] = &telegramPost{ID: 373, PostedAt: h.now.Add(-time.Minute), Title: "Direct usage reset confirmed"}

	require.Error(t, h.svc.RunOnce(context.Background()))
	require.Empty(t, h.repo.schedules)
	st := h.state(t)
	require.EqualValues(t, codexResetWatchSeedPostID, st.LastPostID)
	require.Contains(t, st.LastError, "network down")

	delete(h.fetcher.fail, 372)
	require.NoError(t, h.svc.RunOnce(context.Background()))
	require.Len(t, h.repo.schedules, 1)
	require.Empty(t, h.state(t).LastError)
}

func TestCodexResetWatchUpdateConfigValidates(t *testing.T) {
	h := newWatchHarness(t, nil)
	ctx := context.Background()

	_, err := h.svc.UpdateConfig(ctx, CodexResetWatchConfig{Enabled: true, Channel: "bad channel!", DelayMinutes: 15, ResetDaily: true})
	require.Error(t, err)
	_, err = h.svc.UpdateConfig(ctx, CodexResetWatchConfig{Enabled: true, Channel: "willcodexreset", DelayMinutes: 0, ResetDaily: true})
	require.Error(t, err)
	_, err = h.svc.UpdateConfig(ctx, CodexResetWatchConfig{Enabled: true, Channel: "willcodexreset", DelayMinutes: 15})
	require.Error(t, err)

	overview, err := h.svc.UpdateConfig(ctx, CodexResetWatchConfig{Enabled: true, Channel: "@WillCodexReset", DelayMinutes: 30, ResetDaily: true})
	require.NoError(t, err)
	require.Equal(t, "willcodexreset", overview.Config.Channel)
	require.Equal(t, 30, overview.Config.DelayMinutes)
}

func TestCodexResetWatchDefaultConfigIsDisabled(t *testing.T) {
	h := newWatchHarness(t, nil)
	overview, err := h.svc.GetOverview(context.Background())
	require.NoError(t, err)
	require.False(t, overview.Config.Enabled)
	require.Equal(t, "willcodexreset", overview.Config.Channel)
	require.Equal(t, 15, overview.Config.DelayMinutes)
	require.EqualValues(t, codexResetWatchSeedPostID, overview.State.LastPostID)
}
