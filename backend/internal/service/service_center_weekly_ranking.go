package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	// WeeklyUsageRankingPageSize 是周用量排行每页的笔数。
	WeeklyUsageRankingPageSize = 50
	weeklyUsageRankingScanSize = 200
)

// WeeklyUsageRankingItem 只包含其他用户可以看到的信息：用户名称、分组与本周已用额度。
type WeeklyUsageRankingItem struct {
	Rank           int      `json:"rank"`
	Username       string   `json:"username"`
	GroupName      string   `json:"group_name"`
	WeeklyUsageUSD float64  `json:"weekly_usage_usd"`
	WeeklyLimitUSD *float64 `json:"weekly_limit_usd"`
}

type WeeklyUsageRankingResponse struct {
	Items     []WeeklyUsageRankingItem `json:"items"`
	Page      int                      `json:"page"`
	HasMore   bool                     `json:"has_more"`
	UpdatedAt time.Time                `json:"updated_at"`
}

// WeeklyUsageRanking 依管理员订阅管理看到的数据排行：有效订阅的本周已用额度，
// 已过期的周期与订阅管理一样显示为 0。
func (s *ServiceCenterService) WeeklyUsageRanking(ctx context.Context, page int) (*WeeklyUsageRankingResponse, error) {
	if page < 1 || page > 1_000_000 {
		return nil, fmt.Errorf("invalid ranking page")
	}
	if s == nil || s.subscriptions == nil {
		return nil, fmt.Errorf("subscription service unavailable")
	}
	var subs []UserSubscription
	for scan := 1; ; scan++ {
		batch, pag, err := s.subscriptions.List(ctx, scan, weeklyUsageRankingScanSize, nil, nil, SubscriptionStatusActive, "", "", "")
		if err != nil {
			return nil, fmt.Errorf("list subscriptions: %w", err)
		}
		subs = append(subs, batch...)
		if pag == nil || scan >= pag.Pages || len(batch) == 0 {
			break
		}
	}

	items := make([]WeeklyUsageRankingItem, 0, len(subs))
	for _, sub := range subs {
		if sub.Status != SubscriptionStatusActive {
			continue
		}
		item := WeeklyUsageRankingItem{WeeklyUsageUSD: sub.WeeklyUsageUSD}
		if sub.User != nil {
			item.Username = strings.TrimSpace(sub.User.Username)
		}
		// 用户名称本身可能是电子邮件，公开排行不显示，前端改显示匿名。
		if strings.Contains(item.Username, "@") {
			item.Username = ""
		}
		if sub.Group != nil {
			item.GroupName = sub.Group.Name
			item.WeeklyLimitUSD = sub.Group.WeeklyLimitUSD
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].WeeklyUsageUSD > items[j].WeeklyUsageUSD })

	offset := (page - 1) * WeeklyUsageRankingPageSize
	result := &WeeklyUsageRankingResponse{Items: []WeeklyUsageRankingItem{}, Page: page, UpdatedAt: time.Now().UTC()}
	if offset < len(items) {
		end := min(offset+WeeklyUsageRankingPageSize, len(items))
		result.Items = items[offset:end]
		result.HasMore = end < len(items)
	}
	for i := range result.Items {
		result.Items[i].Rank = offset + i + 1
	}
	return result, nil
}
