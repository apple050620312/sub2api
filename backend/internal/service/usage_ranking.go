package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

const UserUsageRankingPageSize = 50

type UserUsageRankingResponse struct {
	Items     []usagestats.UserUsageRankingItem `json:"items"`
	Page      int                               `json:"page"`
	HasMore   bool                              `json:"has_more"`
	UpdatedAt time.Time                         `json:"updated_at"`
}

func (s *UsageService) GetUserUsageRanking(ctx context.Context, now time.Time, page int) (*UserUsageRankingResponse, error) {
	if page < 1 || page > 1_000_000 {
		return nil, fmt.Errorf("invalid ranking page")
	}
	offset := (page - 1) * UserUsageRankingPageSize
	// Match the admin usage page: today and the preceding six calendar days.
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	startTime := time.Date(now.Year(), now.Month(), now.Day()-6, 0, 0, 0, 0, now.Location())
	endTime := today.AddDate(0, 0, 1)
	items, err := s.usageRepo.GetUserUsageRanking(ctx, startTime, endTime, UserUsageRankingPageSize+1, offset)
	if err != nil {
		return nil, fmt.Errorf("get user usage ranking: %w", err)
	}
	hasMore := len(items) > UserUsageRankingPageSize
	if hasMore {
		items = items[:UserUsageRankingPageSize]
	}
	if items == nil {
		items = []usagestats.UserUsageRankingItem{}
	}
	for i := range items {
		items[i].Rank = offset + i + 1
		items[i].Username = strings.TrimSpace(items[i].Username)
		// A username can itself be an email address. Do not disclose it on a
		// public ranking; the client renders an anonymous label instead.
		if strings.Contains(items[i].Username, "@") {
			items[i].Username = ""
		}
	}
	return &UserUsageRankingResponse{Items: items, Page: page, HasMore: hasMore, UpdatedAt: now}, nil
}
