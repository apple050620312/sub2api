import type { ApiKey, Group } from '@/types'
import { normalizePlanType, openAIPlanTypeLabel } from './planType'

export function serviceAccountPlanLabel(plan: string): string {
  switch (normalizePlanType(plan)) {
    case 'businessstandard':
    case 'team':
    case 'selfservebusinessusagebased': return 'Business Standard'
    case 'businesspremium':
    case 'selfservebusinessprolite': return 'Business Premium'
    case 'prolite':
    case 'pro5x': return 'Pro 5x'
    case 'pro':
    case 'chatgptpro': return 'Pro 20x'
    case 'promax': return 'Pro 50x'
    default: return openAIPlanTypeLabel(plan) || plan || '未知套餐'
  }
}

// 服務中心帳號的運行狀態：列表與詳情共用同一組中文標籤，避免直接顯示後端狀態碼。
export function serviceAccountStatusLabel(account: { status: string; paused?: boolean }): string {
  if (account.paused) return '已暂停'
  if (account.status === 'active') return '正常'
  if (account.status === 'error') return '需要处理'
  return '已停用'
}

export function serviceKeyUnavailableReason(key: ApiKey, groups: Group[], now = Date.now()): string {
  if (key.status !== 'active') return { inactive: '已停用', expired: '已到期', quota_exhausted: '额度已用尽' }[key.status] || '不可用'
  if (key.expires_at && new Date(key.expires_at).getTime() <= now) return '已到期'
  if (key.quota > 0 && key.quota_used >= key.quota) return '额度已用尽'
  if (!groups.some(group => group.id === key.group_id && group.platform === 'openai' && group.status === 'active')) return '分组当前不可用'
  if (!key.key) return '无法读取密钥'
  return ''
}
