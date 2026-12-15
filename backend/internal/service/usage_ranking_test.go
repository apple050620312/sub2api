package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type usageRankingWindowRepo struct {
	UsageLogRepository
	start time.Time
	end   time.Time
}

func (r *usageRankingWindowRepo) GetUserUsageRanking(_ context.Context, start, end time.Time, _, _ int) ([]usagestats.UserUsageRankingItem, error) {
	r.start, r.end = start, end
	return nil, nil
}

func TestUserUsageRankingUsesSevenCalendarDays(t *testing.T) {
	for _, tc := range []struct {
		name     string
		location string
		now      string
		start    string
		end      string
	}{
		{
			name: "UTC", location: "UTC", now: "2026-12-16T04:30:00Z",
			start: "2026-12-10T00:00:00Z", end: "2026-12-17T00:00:00Z",
		},
		{
			name: "Taipei crosses UTC midnight", location: "Asia/Taipei", now: "2026-12-16T16:30:00Z",
			start: "2026-12-10T16:00:00Z", end: "2026-12-17T16:00:00Z",
		},
		{
			name: "New York spring transition", location: "America/New_York", now: "2026-03-08T08:00:00Z",
			start: "2026-03-02T05:00:00Z", end: "2026-03-09T04:00:00Z",
		},
		{
			name: "New York autumn transition", location: "America/New_York", now: "2026-11-01T08:00:00Z",
			start: "2026-10-26T04:00:00Z", end: "2026-11-02T05:00:00Z",
		},
		{
			name: "São Paulo skipped midnight", location: "America/Sao_Paulo", now: "2018-11-04T14:00:00Z",
			start: "2018-10-29T03:00:00Z", end: "2018-11-05T01:00:00Z",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.location)
			require.NoError(t, err)
			now, err := time.Parse(time.RFC3339, tc.now)
			require.NoError(t, err)
			now = now.In(loc)
			repo := &usageRankingWindowRepo{}

			ranking, err := NewUsageService(repo, nil, nil, nil).GetUserUsageRanking(context.Background(), now, 1)
			require.NoError(t, err)
			require.Equal(t, tc.start, repo.start.UTC().Format(time.RFC3339))
			require.Equal(t, tc.end, repo.end.UTC().Format(time.RFC3339))
			require.Equal(t, now, ranking.UpdatedAt)
		})
	}
}
