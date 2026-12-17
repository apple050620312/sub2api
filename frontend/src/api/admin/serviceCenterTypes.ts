import type { ServiceAccountSummary, ServiceCenterConfig, OnboardingDiscordBinding } from '../serviceCenter'

export type { ServiceCenterConfig }

export interface OnboardingDiscordMember {
  id: string
  username: string
  display_name: string
  bound_email?: string
}

export interface ServiceManagementUser {
  user_id: number
  email: string
  username: string
  discord?: OnboardingDiscordBinding
  accounts: ServiceAccountSummary[]
  account_units: number
  subscriptions: Array<{ group_name: string; status: string; expires_at: string }>
}

export interface ServiceManagementOverview {
  config: ServiceCenterConfig
  users: ServiceManagementUser[]
  unassigned_accounts: ServiceAccountSummary[]
  template_accounts?: ServiceAccountSummary[]
}

