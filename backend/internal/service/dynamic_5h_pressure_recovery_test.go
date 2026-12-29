//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A reset only helps demand that arrives after it: a window restoring late in
// the horizon must not be credited as if it restored at the earliest reset.
func TestDynamic5hUsefulRecoveryCreditsEachResetByItsOwnTime(t *testing.T) {
	events := []dynamic5hRestoreEvent{
		{afterHours: 0.1, restored: 0.5},
		{afterHours: 4.9, restored: 1.0},
	}
	require.InDelta(t, 0.6, dynamic5hUsefulRecovery(events, 1, 5), 1e-9)
	// With plenty of demand both resets are fully usable.
	require.InDelta(t, 1.5, dynamic5hUsefulRecovery(events, 20, 5), 1e-9)
	// Resets beyond the horizon are worthless.
	require.Zero(t, dynamic5hUsefulRecovery([]dynamic5hRestoreEvent{{afterHours: 6, restored: 1}}, 5, 5))
}

// An account that is rate limited until its window resets restores everything
// it has used; counting that recovery must lower pool pressure instead of the
// account silently disappearing from the calculation.
func TestCalculateDynamic5hPressureCountsBlockedAccountRecovery(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	active := dynamic5hAccountWindow{used: 0.6, resetAt: now.Add(3 * time.Hour)}
	onlyActive, _, _, _ := calculateDynamic5hPressureWithRates([]dynamic5hAccountWindow{active}, now, nil)

	resetAt := now.Add(20 * time.Minute)
	blocked := dynamic5hAccountWindow{used: 1, resetAt: resetAt, blockedUntil: resetAt}
	withBlocked, remaining, _, _ := calculateDynamic5hPressureWithRates([]dynamic5hAccountWindow{active, blocked}, now, nil)

	require.InDelta(t, 0.4, remaining, 1e-9, "a blocked account has no capacity right now")
	require.Less(t, withBlocked, onlyActive, "the imminent recovery of the blocked account must relieve pressure")
}

// While an account is blocked for less than its window, it returns with its
// unused part when unblocked and the used part at the window reset.
func TestCalculateDynamic5hPressureBlockedAccountRestoresInTwoSteps(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	unblock := now.Add(30 * time.Minute)
	w := dynamic5hAccountWindow{used: 0.4, resetAt: now.Add(2 * time.Hour), blockedUntil: unblock}
	events := dynamic5hRestoreEventsFor(w, now)
	require.Equal(t, []dynamic5hRestoreEvent{{afterHours: 0.5, restored: 0.6}, {afterHours: 2, restored: 0.4}}, events)

	exhausted := dynamic5hAccountWindow{used: 1, resetAt: now.Add(time.Hour), blockedUntil: now.Add(3 * time.Hour)}
	require.Equal(t, []dynamic5hRestoreEvent{{afterHours: 3, restored: 1}}, dynamic5hRestoreEventsFor(exhausted, now),
		"an account blocked past its reset comes back with a full window")
}

func TestDynamic5hPressureWindowIncludesTemporarilyBlockedAccounts(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	newAccount := func() *Account {
		return &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Extra: map[string]any{
			"codex_5h_used_percent": 100.0,
			"codex_5h_reset_at":     now.Add(40 * time.Minute).Format(time.RFC3339),
			"codex_7d_used_percent": 50.0,
			"codex_7d_reset_at":     now.Add(3 * 24 * time.Hour).Format(time.RFC3339),
		}}
	}

	limited := newAccount()
	until := now.Add(40 * time.Minute)
	limited.RateLimitResetAt = &until
	w, ok := dynamic5hPressureWindowForAccount(limited, now)
	require.True(t, ok, "a rate limited account still recovers inside the horizon")
	require.Equal(t, until, w.blockedUntil)
	require.InDelta(t, 1.0, w.used, 1e-9)

	sevenDay := newAccount()
	sevenDay.Extra["codex_7d_used_percent"] = 100.0
	sevenDay.Extra["codex_7d_reset_at"] = now.Add(2 * time.Hour).Format(time.RFC3339)
	w, ok = dynamic5hPressureWindowForAccount(sevenDay, now)
	require.True(t, ok)
	require.Equal(t, now.Add(2*time.Hour), w.blockedUntil, "7d exhaustion blocks until the 7d reset")

	free := newAccount()
	w, ok = dynamic5hPressureWindowForAccount(free, now)
	require.True(t, ok)
	require.True(t, w.blockedUntil.IsZero())

	disabled := newAccount()
	disabled.Schedulable = false
	_, ok = dynamic5hPressureWindowForAccount(disabled, now)
	require.False(t, ok, "an account taken out of scheduling never contributes")
}

// Most accounts are exhausted and rate limited until a reset ten minutes away,
// so all traffic is concentrated on the one account still serving. Its burn
// already is the pool's current demand; counting the exhausted accounts' past
// burn on top of it double counts the same traffic and inflates pressure right
// before the pool recovers.
func TestCalculateDynamic5hPressureNotInflatedJustBeforeRecovery(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	reset := now.Add(10 * time.Minute)
	windows := []dynamic5hAccountWindow{
		{used: 0.5, resetAt: now.Add(4 * time.Hour)},
		{used: 1, resetAt: reset, blockedUntil: reset},
		{used: 1, resetAt: reset, blockedUntil: reset},
		{used: 1, resetAt: reset, blockedUntil: reset},
	}
	pressure, remaining, burn, _ := calculateDynamic5hPressureWithRates(windows, now, nil)
	require.InDelta(t, 0.5, remaining, 1e-9)
	require.InDelta(t, 0.5, burn, 1e-9, "blocked accounts are not consuming anything right now")
	require.Less(t, pressure, 1.0, "three full windows return in ten minutes; the pool is not under peak pressure")
}
