package admin

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// toResponsePagination converts pagination.PaginationResult to response.PaginationResult
func toResponsePagination(p *pagination.PaginationResult) *response.PaginationResult {
	if p == nil {
		return nil
	}
	return &response.PaginationResult{
		Total:    p.Total,
		Page:     p.Page,
		PageSize: p.PageSize,
		Pages:    p.Pages,
	}
}

// SubscriptionHandler handles admin subscription management
type SubscriptionHandler struct {
	subscriptionService *service.SubscriptionService
	switchService       subscriptionSwitcher
	resetScheduler      subscriptionResetScheduler
	resetWatch          codexResetWatcher
}

// codexResetWatcher manages the Telegram watcher that books a reset when Codex confirms one.
type codexResetWatcher interface {
	GetOverview(ctx context.Context) (*service.CodexResetWatchOverview, error)
	UpdateConfig(ctx context.Context, cfg service.CodexResetWatchConfig) (*service.CodexResetWatchOverview, error)
}

type telegramDiscordForwarder interface {
	GetTelegramForward(context.Context) (*service.TelegramDiscordForwardOverview, error)
	UpdateTelegramForward(context.Context, service.TelegramDiscordForwardInput) (*service.TelegramDiscordForwardOverview, error)
}

func (h *SubscriptionHandler) GetTelegramForward(c *gin.Context) {
	forwarder, ok := h.resetWatch.(telegramDiscordForwarder)
	if !ok {
		response.InternalError(c, "Telegram forwarding is not configured")
		return
	}
	result, err := forwarder.GetTelegramForward(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *SubscriptionHandler) UpdateTelegramForward(c *gin.Context) {
	forwarder, ok := h.resetWatch.(telegramDiscordForwarder)
	if !ok {
		response.InternalError(c, "Telegram forwarding is not configured")
		return
	}
	var req service.TelegramDiscordForwardInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	result, err := forwarder.UpdateTelegramForward(c.Request.Context(), req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

// WithResetWatch attaches the Codex reset watcher and returns the handler.
func (h *SubscriptionHandler) WithResetWatch(svc codexResetWatcher) *SubscriptionHandler {
	h.resetWatch = svc
	return h
}

// GetResetWatch handles GET /api/v1/admin/subscriptions/reset-watch.
func (h *SubscriptionHandler) GetResetWatch(c *gin.Context) {
	if h.resetWatch == nil {
		response.InternalError(c, "Reset watch is not configured")
		return
	}
	overview, err := h.resetWatch.GetOverview(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, overview)
}

// UpdateResetWatch handles PUT /api/v1/admin/subscriptions/reset-watch.
func (h *SubscriptionHandler) UpdateResetWatch(c *gin.Context) {
	if h.resetWatch == nil {
		response.InternalError(c, "Reset watch is not configured")
		return
	}
	var req service.CodexResetWatchConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	overview, err := h.resetWatch.UpdateConfig(c.Request.Context(), req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, overview)
}

// subscriptionResetScheduler manages scheduled quota resets for every active subscription.
type subscriptionResetScheduler interface {
	Create(ctx context.Context, in service.CreateSubscriptionResetScheduleInput) (*service.SubscriptionResetSchedule, error)
	List(ctx context.Context) ([]service.SubscriptionResetSchedule, error)
	Cancel(ctx context.Context, id int64) error
}

// WithResetScheduler attaches the scheduled-reset service and returns the handler.
func (h *SubscriptionHandler) WithResetScheduler(svc subscriptionResetScheduler) *SubscriptionHandler {
	h.resetScheduler = svc
	return h
}

// CreateResetScheduleRequest schedules a quota reset for every active subscription.
type CreateResetScheduleRequest struct {
	RunAt   time.Time `json:"run_at" binding:"required"`
	Daily   bool      `json:"daily"`
	Weekly  bool      `json:"weekly"`
	Monthly bool      `json:"monthly"`
}

// ListResetSchedules handles GET /api/v1/admin/subscriptions/reset-schedules.
func (h *SubscriptionHandler) ListResetSchedules(c *gin.Context) {
	if h.resetScheduler == nil {
		response.InternalError(c, "Reset scheduler is not configured")
		return
	}
	items, err := h.resetScheduler.List(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

// CreateResetSchedule handles POST /api/v1/admin/subscriptions/reset-schedules.
func (h *SubscriptionHandler) CreateResetSchedule(c *gin.Context) {
	if h.resetScheduler == nil {
		response.InternalError(c, "Reset scheduler is not configured")
		return
	}
	var req CreateResetScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	in := service.CreateSubscriptionResetScheduleInput{
		RunAt:        req.RunAt,
		ResetDaily:   req.Daily,
		ResetWeekly:  req.Weekly,
		ResetMonthly: req.Monthly,
	}
	if subject, ok := middleware2.GetAuthSubjectFromContext(c); ok {
		in.ActorUserID = subject.UserID
	}
	schedule, err := h.resetScheduler.Create(c.Request.Context(), in)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, schedule)
}

// CancelResetSchedule handles POST /api/v1/admin/subscriptions/reset-schedules/:id/cancel.
func (h *SubscriptionHandler) CancelResetSchedule(c *gin.Context) {
	if h.resetScheduler == nil {
		response.InternalError(c, "Reset scheduler is not configured")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid schedule ID")
		return
	}
	if err := h.resetScheduler.Cancel(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"canceled": true})
}

// subscriptionSwitcher is the admin switch-group capability.
type subscriptionSwitcher interface {
	Switch(ctx context.Context, in service.SubscriptionSwitchInput) (*service.SubscriptionSwitchResult, error)
	ListPlatformConflicts(ctx context.Context) ([]service.SubscriptionPlatformConflict, error)
}

// WithSwitchService attaches the switch-group service and returns the handler.
func (h *SubscriptionHandler) WithSwitchService(svc subscriptionSwitcher) *SubscriptionHandler {
	h.switchService = svc
	return h
}

// SwitchGroupRequest moves a subscription to another group on the same platform.
type SwitchGroupRequest struct {
	GroupID int64  `json:"group_id" binding:"required,gt=0"`
	Notes   string `json:"notes"`
}

// SwitchGroup handles POST /api/v1/admin/subscriptions/:id/switch-group.
// Usage, windows, expiry and the user's API keys carry over to the new group.
func (h *SubscriptionHandler) SwitchGroup(c *gin.Context) {
	subscriptionID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid subscription ID")
		return
	}
	var req SwitchGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if h.switchService == nil {
		response.ErrorFrom(c, errors.New("subscription switch service unavailable"))
		return
	}
	result, err := h.switchService.Switch(c.Request.Context(), service.SubscriptionSwitchInput{
		SubscriptionID: subscriptionID,
		TargetGroupID:  req.GroupID,
		ActorUserID:    getAdminIDFromContext(c),
		Notes:          req.Notes,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, adminSubscriptionResponse(c, struct {
		*dto.AdminUserSubscription
		MovedAPIKeys int64 `json:"moved_api_keys"`
	}{dto.UserSubscriptionFromServiceAdmin(result.Subscription), result.MovedAPIKeys}))
}

// ListPlatformConflicts handles GET /api/v1/admin/subscriptions/platform-conflicts.
func (h *SubscriptionHandler) ListPlatformConflicts(c *gin.Context) {
	if h.switchService == nil {
		response.ErrorFrom(c, errors.New("subscription switch service unavailable"))
		return
	}
	conflicts, err := h.switchService.ListPlatformConflicts(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if conflicts == nil {
		conflicts = []service.SubscriptionPlatformConflict{}
	}
	response.Success(c, conflicts)
}

// NewSubscriptionHandler creates a new admin subscription handler
func NewSubscriptionHandler(subscriptionService *service.SubscriptionService) *SubscriptionHandler {
	return &SubscriptionHandler{
		subscriptionService: subscriptionService,
	}
}

// AssignSubscriptionRequest represents assign subscription request
type AssignSubscriptionRequest struct {
	UserID       int64  `json:"user_id" binding:"required"`
	GroupID      int64  `json:"group_id" binding:"required"`
	ValidityDays int    `json:"validity_days" binding:"omitempty,max=36500"` // max 100 years
	Notes        string `json:"notes"`
}

// BulkAssignSubscriptionRequest represents bulk assign subscription request
type BulkAssignSubscriptionRequest struct {
	UserIDs      []int64 `json:"user_ids" binding:"required,min=1,max=100,dive,gt=0"`
	GroupID      int64   `json:"group_id" binding:"required"`
	ValidityDays int     `json:"validity_days" binding:"omitempty,max=36500"` // max 100 years
	Notes        string  `json:"notes"`
}

// AdjustSubscriptionRequest represents adjust subscription request (extend or shorten)
type AdjustSubscriptionRequest struct {
	Days int `json:"days" binding:"required,min=-36500,max=36500"` // negative to shorten, positive to extend
}

// List handles listing all subscriptions with pagination and filters
// GET /api/v1/admin/subscriptions
func (h *SubscriptionHandler) List(c *gin.Context) {
	page, pageSize := response.ParsePagination(c)

	// Parse optional filters
	var userID, groupID *int64
	if userIDStr := c.Query("user_id"); userIDStr != "" {
		if id, err := strconv.ParseInt(userIDStr, 10, 64); err == nil {
			userID = &id
		}
	}
	if groupIDStr := c.Query("group_id"); groupIDStr != "" {
		if id, err := strconv.ParseInt(groupIDStr, 10, 64); err == nil {
			groupID = &id
		}
	}
	status := c.Query("status")
	platform := c.Query("platform")

	// Parse sorting parameters
	sortBy := c.DefaultQuery("sort_by", "created_at")
	sortOrder := c.DefaultQuery("sort_order", "desc")

	subscriptions, pagination, err := h.subscriptionService.List(c.Request.Context(), page, pageSize, userID, groupID, status, platform, sortBy, sortOrder)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	out := make([]dto.AdminUserSubscription, 0, len(subscriptions))
	for i := range subscriptions {
		out = append(out, *dto.UserSubscriptionFromServiceAdmin(&subscriptions[i]))
	}
	response.PaginatedWithResult(c, adminSubscriptionResponse(c, out), toResponsePagination(pagination))
}

// GetByID handles getting a subscription by ID
// GET /api/v1/admin/subscriptions/:id
func (h *SubscriptionHandler) GetByID(c *gin.Context) {
	subscriptionID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid subscription ID")
		return
	}

	subscription, err := h.subscriptionService.GetByID(c.Request.Context(), subscriptionID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, adminSubscriptionResponse(c, dto.UserSubscriptionFromServiceAdmin(subscription)))
}

// GetProgress handles getting subscription usage progress
// GET /api/v1/admin/subscriptions/:id/progress
func (h *SubscriptionHandler) GetProgress(c *gin.Context) {
	subscriptionID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid subscription ID")
		return
	}

	progress, err := h.subscriptionService.GetSubscriptionProgress(c.Request.Context(), subscriptionID)
	if err != nil {
		response.NotFound(c, "Subscription not found")
		return
	}

	response.Success(c, progress)
}

// Assign handles assigning a subscription to a user
// POST /api/v1/admin/subscriptions/assign
func (h *SubscriptionHandler) Assign(c *gin.Context) {
	var req AssignSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	// Get admin user ID from context
	adminID := getAdminIDFromContext(c)

	subscription, err := h.subscriptionService.AssignSubscription(c.Request.Context(), &service.AssignSubscriptionInput{
		UserID:       req.UserID,
		GroupID:      req.GroupID,
		ValidityDays: req.ValidityDays,
		AssignedBy:   adminID,
		Notes:        req.Notes,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, adminSubscriptionResponse(c, dto.UserSubscriptionFromServiceAdmin(subscription)))
}

// BulkAssign handles bulk assigning subscriptions to multiple users
// POST /api/v1/admin/subscriptions/bulk-assign
func (h *SubscriptionHandler) BulkAssign(c *gin.Context) {
	var req BulkAssignSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	// Get admin user ID from context
	adminID := getAdminIDFromContext(c)

	result, err := h.subscriptionService.BulkAssignSubscription(c.Request.Context(), &service.BulkAssignSubscriptionInput{
		UserIDs:      req.UserIDs,
		GroupID:      req.GroupID,
		ValidityDays: req.ValidityDays,
		AssignedBy:   adminID,
		Notes:        req.Notes,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, adminSubscriptionResponse(c, dto.BulkAssignResultFromService(result)))
}

// BulkAction applies one operation to selected subscriptions, returning each outcome.
// POST /api/v1/admin/subscriptions/bulk-action
func (h *SubscriptionHandler) BulkAction(c *gin.Context) {
	var req service.BulkSubscriptionActionInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if err := req.Validate(); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	executeAdminIdempotentJSONWithTimeout(c, "admin.subscriptions.bulk-action", req, service.DefaultWriteIdempotencyTTL(), 2*time.Minute, func(ctx context.Context) (any, error) {
		return h.subscriptionService.BulkSubscriptionAction(ctx, &req)
	})
}

// Extend handles adjusting a subscription (extend or shorten)
// POST /api/v1/admin/subscriptions/:id/extend
func (h *SubscriptionHandler) Extend(c *gin.Context) {
	subscriptionID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid subscription ID")
		return
	}

	var req AdjustSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	idempotencyPayload := struct {
		SubscriptionID int64                     `json:"subscription_id"`
		Body           AdjustSubscriptionRequest `json:"body"`
	}{
		SubscriptionID: subscriptionID,
		Body:           req,
	}
	executeAdminIdempotentJSONWithResponse(c, "admin.subscriptions.extend", idempotencyPayload, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) {
		subscription, execErr := h.subscriptionService.ExtendSubscription(ctx, subscriptionID, req.Days)
		if execErr != nil {
			return nil, execErr
		}
		return dto.UserSubscriptionFromServiceAdmin(subscription), nil
	}, func(data any) any { return adminSubscriptionResponse(c, data) })
}

// ResetSubscriptionQuotaRequest represents the reset quota request
type ResetSubscriptionQuotaRequest struct {
	Daily   bool `json:"daily"`
	Weekly  bool `json:"weekly"`
	Monthly bool `json:"monthly"`
}

// ResetQuota resets daily, weekly, and/or monthly usage for a subscription.
// POST /api/v1/admin/subscriptions/:id/reset-quota
func (h *SubscriptionHandler) ResetQuota(c *gin.Context) {
	subscriptionID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid subscription ID")
		return
	}
	var req ResetSubscriptionQuotaRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if !req.Daily && !req.Weekly && !req.Monthly {
		response.BadRequest(c, "At least one of 'daily', 'weekly', or 'monthly' must be true")
		return
	}
	sub, err := h.subscriptionService.AdminResetQuota(c.Request.Context(), subscriptionID, req.Daily, req.Weekly, req.Monthly)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, adminSubscriptionResponse(c, dto.UserSubscriptionFromServiceAdmin(sub)))
}

// Revoke handles revoking a subscription.
// POST /api/v1/admin/subscriptions/:id/revoke
// DELETE /api/v1/admin/subscriptions/:id is kept for backward compatibility.
func (h *SubscriptionHandler) Revoke(c *gin.Context) {
	subscriptionID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid subscription ID")
		return
	}

	err = h.subscriptionService.RevokeSubscription(c.Request.Context(), subscriptionID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, gin.H{"message": "Subscription revoked successfully"})
}

// Restore handles restoring a revoked subscription.
// POST /api/v1/admin/subscriptions/:id/restore
func (h *SubscriptionHandler) Restore(c *gin.Context) {
	subscriptionID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid subscription ID")
		return
	}

	subscription, err := h.subscriptionService.RestoreSubscription(c.Request.Context(), subscriptionID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, adminSubscriptionResponse(c, dto.UserSubscriptionFromServiceAdmin(subscription)))
}

// ListByGroup handles listing subscriptions for a specific group
// GET /api/v1/admin/groups/:id/subscriptions
func (h *SubscriptionHandler) ListByGroup(c *gin.Context) {
	groupID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid group ID")
		return
	}

	page, pageSize := response.ParsePagination(c)

	subscriptions, pagination, err := h.subscriptionService.ListGroupSubscriptions(c.Request.Context(), groupID, page, pageSize)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	out := make([]dto.AdminUserSubscription, 0, len(subscriptions))
	for i := range subscriptions {
		out = append(out, *dto.UserSubscriptionFromServiceAdmin(&subscriptions[i]))
	}
	response.PaginatedWithResult(c, adminSubscriptionResponse(c, out), toResponsePagination(pagination))
}

// ListByUser handles listing subscriptions for a specific user
// GET /api/v1/admin/users/:id/subscriptions
func (h *SubscriptionHandler) ListByUser(c *gin.Context) {
	userID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid user ID")
		return
	}

	subscriptions, err := h.subscriptionService.ListUserSubscriptions(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	out := make([]dto.AdminUserSubscription, 0, len(subscriptions))
	for i := range subscriptions {
		out = append(out, *dto.UserSubscriptionFromServiceAdmin(&subscriptions[i]))
	}
	response.Success(c, adminSubscriptionResponse(c, out))
}

// Helper function to get admin ID from context
func getAdminIDFromContext(c *gin.Context) int64 {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		return 0
	}
	return subject.UserID
}
