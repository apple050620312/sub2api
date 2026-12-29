/**
 * Admin Subscriptions API endpoints
 * Handles user subscription management for administrators
 */

import { apiClient } from '../client'
import type {
  UserSubscription,
  SubscriptionProgress,
  AssignSubscriptionRequest,
  BulkAssignSubscriptionRequest,
  ExtendSubscriptionRequest,
  PaginatedResponse
} from '@/types'

export type SubscriptionBulkAction = 'extend' | 'reset_quota' | 'revoke' | 'restore'

export interface SubscriptionBulkActionRequest {
  subscription_ids: number[]
  action: SubscriptionBulkAction
  days?: number
  daily?: boolean
  weekly?: boolean
  monthly?: boolean
}

export interface SubscriptionBulkActionResult {
  success_count: number
  failed_count: number
  results: Array<{ subscription_id: number; success: boolean; error?: string }>
}

export interface BulkAssignSubscriptionResult {
  success_count: number
  created_count: number
  reused_count: number
  failed_count: number
  subscriptions: UserSubscription[]
  errors: string[]
  statuses?: Record<string, 'created' | 'reused' | 'failed'>
}

export async function bulkAction(
  request: SubscriptionBulkActionRequest,
  idempotencyKey: string
): Promise<SubscriptionBulkActionResult> {
  const { data } = await apiClient.post<SubscriptionBulkActionResult>(
    '/admin/subscriptions/bulk-action',
    request,
    { headers: { 'Idempotency-Key': idempotencyKey } }
  )
  return data
}

/**
 * List all subscriptions with pagination
 * @param page - Page number (default: 1)
 * @param pageSize - Items per page (default: 20)
 * @param filters - Optional filters (status, user_id, group_id, sort_by, sort_order)
 * @returns Paginated list of subscriptions
 */
export async function list(
  page: number = 1,
  pageSize: number = 20,
  filters?: {
    status?: 'active' | 'expired' | 'revoked' | 'suspended'
    user_id?: number
    group_id?: number
    platform?: string
    sort_by?: string
    sort_order?: 'asc' | 'desc'
  },
  options?: {
    signal?: AbortSignal
  }
): Promise<PaginatedResponse<UserSubscription>> {
  const { data } = await apiClient.get<PaginatedResponse<UserSubscription>>(
    '/admin/subscriptions',
    {
      params: {
        page,
        page_size: pageSize,
        ...filters
      },
      signal: options?.signal
    }
  )
  return data
}

/**
 * Get subscription by ID
 * @param id - Subscription ID
 * @returns Subscription details
 */
export async function getById(id: number): Promise<UserSubscription> {
  const { data } = await apiClient.get<UserSubscription>(`/admin/subscriptions/${id}`)
  return data
}

/**
 * Get subscription progress
 * @param id - Subscription ID
 * @returns Subscription progress with usage stats
 */
export async function getProgress(id: number): Promise<SubscriptionProgress> {
  const { data } = await apiClient.get<SubscriptionProgress>(`/admin/subscriptions/${id}/progress`)
  return data
}

/**
 * Assign subscription to user
 * @param request - Assignment request
 * @returns Created subscription
 */
export async function assign(request: AssignSubscriptionRequest): Promise<UserSubscription> {
  const { data } = await apiClient.post<UserSubscription>('/admin/subscriptions/assign', request)
  return data
}

/**
 * Bulk assign subscriptions to multiple users
 * @param request - Bulk assignment request
 * @returns Per-user assignment outcomes and created or reused subscriptions
 */
export async function bulkAssign(
  request: BulkAssignSubscriptionRequest
): Promise<BulkAssignSubscriptionResult> {
  const { data } = await apiClient.post<BulkAssignSubscriptionResult>(
    '/admin/subscriptions/bulk-assign',
    request
  )
  return data
}

/**
 * Extend subscription validity
 * @param id - Subscription ID
 * @param request - Extension request with days
 * @returns Updated subscription
 */
export async function extend(
  id: number,
  request: ExtendSubscriptionRequest
): Promise<UserSubscription> {
  const { data } = await apiClient.post<UserSubscription>(
    `/admin/subscriptions/${id}/extend`,
    request
  )
  return data
}

/**
 * Revoke subscription
 * @param id - Subscription ID
 * @returns Success confirmation
 */
export async function revoke(id: number): Promise<{ message: string }> {
  const { data } = await apiClient.post<{ message: string }>(`/admin/subscriptions/${id}/revoke`)
  return data
}

/**
 * Restore revoked subscription
 * @param id - Subscription ID
 * @returns Restored subscription
 */
export async function restore(id: number): Promise<UserSubscription> {
  const { data } = await apiClient.post<UserSubscription>(`/admin/subscriptions/${id}/restore`)
  return data
}

/**
 * Reset daily, weekly, and/or monthly usage quota for a subscription
 * @param id - Subscription ID
 * @param options - Which windows to reset
 * @returns Updated subscription
 */
export async function resetQuota(
  id: number,
  options: { daily: boolean; weekly: boolean; monthly: boolean }
): Promise<UserSubscription> {
  const { data } = await apiClient.post<UserSubscription>(
    `/admin/subscriptions/${id}/reset-quota`,
    options
  )
  return data
}

/**
 * List subscriptions by group
 * @param groupId - Group ID
 * @param page - Page number
 * @param pageSize - Items per page
 * @returns Paginated list of subscriptions in the group
 */
export async function listByGroup(
  groupId: number,
  page: number = 1,
  pageSize: number = 20
): Promise<PaginatedResponse<UserSubscription>> {
  const { data } = await apiClient.get<PaginatedResponse<UserSubscription>>(
    `/admin/groups/${groupId}/subscriptions`,
    {
      params: { page, page_size: pageSize }
    }
  )
  return data
}

/**
 * List subscriptions by user
 * @param userId - User ID
 * @param page - Page number
 * @param pageSize - Items per page
 * @returns Paginated list of user's subscriptions
 */
export async function listByUser(
  userId: number,
  page: number = 1,
  pageSize: number = 20
): Promise<PaginatedResponse<UserSubscription>> {
  const { data } = await apiClient.get<PaginatedResponse<UserSubscription>>(
    `/admin/users/${userId}/subscriptions`,
    {
      params: { page, page_size: pageSize }
    }
  )
  return data
}

export interface SubscriptionPlatformConflict {
  user_id: number
  user_email: string
  platform: string
  subscriptions: UserSubscription[]
}

/**
 * Move a subscription to another group on the same platform. Usage, windows,
 * expiry and the user's API keys in the old group carry over.
 */
export async function switchGroup(
  id: number,
  groupId: number,
  notes = ''
): Promise<UserSubscription & { moved_api_keys: number }> {
  const { data } = await apiClient.post<UserSubscription & { moved_api_keys: number }>(
    `/admin/subscriptions/${id}/switch-group`,
    { group_id: groupId, notes }
  )
  return data
}

/** Users holding more than one non-deleted subscription on a platform. */
export async function listPlatformConflicts(): Promise<SubscriptionPlatformConflict[]> {
  const { data } = await apiClient.get<SubscriptionPlatformConflict[]>('/admin/subscriptions/platform-conflicts')
  return data
}

export type SubscriptionResetScheduleStatus = 'pending' | 'running' | 'completed' | 'failed' | 'canceled'

/** A scheduled quota reset that applies to every active subscription. */
export interface SubscriptionResetSchedule {
  id: number
  run_at: string
  reset_daily: boolean
  reset_weekly: boolean
  reset_monthly: boolean
  status: SubscriptionResetScheduleStatus
  affected_count: number
  failed_count: number
  error_message: string
  created_by?: number
  created_by_email: string
  /** Set when an automatic trigger (e.g. the Telegram reset watch) booked the schedule. */
  source?: string
  created_at: string
  started_at?: string
  finished_at?: string
}

export interface CreateSubscriptionResetScheduleRequest {
  run_at: string
  daily: boolean
  weekly: boolean
  monthly: boolean
}

export async function listResetSchedules(): Promise<SubscriptionResetSchedule[]> {
  const { data } = await apiClient.get<SubscriptionResetSchedule[]>('/admin/subscriptions/reset-schedules')
  return data
}

export async function createResetSchedule(
  request: CreateSubscriptionResetScheduleRequest
): Promise<SubscriptionResetSchedule> {
  const { data } = await apiClient.post<SubscriptionResetSchedule>('/admin/subscriptions/reset-schedules', request)
  return data
}

export async function cancelResetSchedule(id: number): Promise<{ canceled: boolean }> {
  const { data } = await apiClient.post<{ canceled: boolean }>(`/admin/subscriptions/reset-schedules/${id}/cancel`)
  return data
}

export interface CodexResetWatchConfig {
  enabled: boolean
  channels: string[]
  min_confirmations: number
  delay_minutes: number
  reset_daily: boolean
  reset_weekly: boolean
  reset_monthly: boolean
}

export type CodexResetWatchKind = 'direct_reset' | 'banked_reset' | 'forecast' | 'other'
export type CodexResetWatchOutcome = 'scheduled' | 'awaiting' | 'merged' | 'stale' | 'ignored' | 'duplicate'

export interface CodexResetWatchMessage {
  channel: string
  post_id: number
  posted_at: string
  title: string
  kind: CodexResetWatchKind
  outcome: CodexResetWatchOutcome
  schedule_id?: number
}

export interface CodexResetWatchChannelState {
  last_post_id: number
  last_checked_at?: string
  last_error: string
}

export interface CodexResetWatchConfirmation {
  channel: string
  post_id: number
  posted_at: string
}

export interface CodexResetWatchOverview {
  config: CodexResetWatchConfig
  state: {
    channels: Record<string, CodexResetWatchChannelState>
    next_index: number
    pending: CodexResetWatchConfirmation[]
    last_triggered_at?: string
    recent: CodexResetWatchMessage[]
  }
}

/** Telegram watcher that books a reset for every subscription once enough channels confirm a Codex reset. */
export async function getResetWatch(): Promise<CodexResetWatchOverview> {
  const { data } = await apiClient.get<CodexResetWatchOverview>('/admin/subscriptions/reset-watch')
  return data
}

export async function updateResetWatch(config: CodexResetWatchConfig): Promise<CodexResetWatchOverview> {
  const { data } = await apiClient.put<CodexResetWatchOverview>('/admin/subscriptions/reset-watch', config)
  return data
}

export interface TelegramDiscordForwardOverview {
  enabled: boolean
  channels: string[]
  has_webhook: boolean
  message_content: string
  status: Record<string, { last_post_id: number; initialized: boolean; last_checked_at?: string; last_error: string }>
}

export interface TelegramDiscordForwardInput {
  enabled: boolean
  channels: string[]
  webhook_url: string
  clear_webhook: boolean
  message_content: string
}

export async function getTelegramDiscordForward(): Promise<TelegramDiscordForwardOverview> {
  const { data } = await apiClient.get<TelegramDiscordForwardOverview>('/admin/subscriptions/telegram-discord-forward')
  return data
}

export async function updateTelegramDiscordForward(config: TelegramDiscordForwardInput): Promise<TelegramDiscordForwardOverview> {
  const { data } = await apiClient.put<TelegramDiscordForwardOverview>('/admin/subscriptions/telegram-discord-forward', config)
  return data
}

export const subscriptionsAPI = {
  list,
  listResetSchedules,
  createResetSchedule,
  cancelResetSchedule,
  getResetWatch,
  updateResetWatch,
  getTelegramDiscordForward,
  updateTelegramDiscordForward,
  switchGroup,
  listPlatformConflicts,
  getById,
  getProgress,
  assign,
  bulkAssign,
  bulkAction,
  extend,
  revoke,
  restore,
  resetQuota,
  listByGroup,
  listByUser
}

export default subscriptionsAPI
