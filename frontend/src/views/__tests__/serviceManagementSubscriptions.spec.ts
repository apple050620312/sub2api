import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const api = vi.hoisted(() => ({ list: vi.fn(), switchGroup: vi.fn(), conflicts: vi.fn(), groups: vi.fn(), success: vi.fn(), error: vi.fn(), getForward: vi.fn(), saveForward: vi.fn() }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { tab: 'subscriptions' } }) }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: api.success, showError: api.error }) }))
vi.mock('@/api/admin/subscriptions', () => ({ default: {}, subscriptionsAPI: { list: api.list, switchGroup: api.switchGroup, listPlatformConflicts: api.conflicts, getTelegramDiscordForward: api.getForward, updateTelegramDiscordForward: api.saveForward } }))
vi.mock('@/api/admin/groups', () => ({ default: {}, getAll: api.groups }))
vi.mock('@/api/admin/dashboard', () => ({ default: {}, getDynamic5hPressureOverview: vi.fn().mockResolvedValue({ pool: { enabled: false }, users: [], accounts: [], audit_logs: [] }), getDynamic5hPressureConfig: vi.fn().mockResolvedValue({ peak_threshold: 1, normal_threshold: 0.9 }), resetDynamic5hUser: vi.fn(), setDynamic5hPressureConfig: vi.fn(), setDynamic5hUserPolicy: vi.fn() }))
vi.mock('@/api/admin/serviceCenter', () => ({ default: {}, serviceCenterAPI: {}, getPanelCustomCSS: vi.fn(), updatePanelCustomCSS: vi.fn() }))

import ServiceManagementView from '@/views/admin/ServiceManagementView.vue'

const groups = [
  { id: 1, name: 'OpenAI Plus', platform: 'openai', subscription_type: 'subscription', status: 'active', daily_limit_usd: 20 },
  { id: 7, name: 'OpenAI Pro', platform: 'openai', subscription_type: 'subscription', status: 'active', daily_limit_usd: 5 },
  { id: 8, name: 'OpenAI Pay', platform: 'openai', subscription_type: 'standard', status: 'active' },
  { id: 9, name: 'Claude Max', platform: 'anthropic', subscription_type: 'subscription', status: 'active' },
]
const rows = [{ id: 42, user_id: 11, group_id: 1, status: 'active', daily_usage_usd: 12, weekly_usage_usd: 0, monthly_usage_usd: 0, group: groups[0], user: { email: 'a@example.com' } }]
const mountView = () => mount(ServiceManagementView, { global: { stubs: {
  AppLayout: { template: '<div><slot /></div>' }, Icon: true, LoadingSpinner: true, ConfirmDialog: true, Pagination: true,
  DataTable: { props: ['data'], template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-status" :row="row" /><slot name="cell-actions" :row="row" /></div></div>' },
  BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
  Select: { props: ['modelValue', 'options'], emits: ['update:modelValue'], template: '<select :value="modelValue" @change="$emit(\'update:modelValue\', Number($event.target.value))"><option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option></select>' },
} } })

beforeEach(() => {
  vi.clearAllMocks()
  api.list.mockResolvedValue({ items: rows, total: 1 })
  api.groups.mockResolvedValue(groups)
  api.conflicts.mockResolvedValue([])
  api.getForward.mockResolvedValue({ enabled: false, channels: ['codex_resets'], has_webhook: false, message_content: '<@&1>', status: {} })
  api.saveForward.mockResolvedValue({ enabled: true, channels: ['codex_resets'], has_webhook: true, message_content: '<@&42>', status: {} })
})

describe('service management subscriptions', () => {
  it('saves Telegram forwarding settings without displaying a saved webhook', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-telegram-forward"]').trigger('click')
    await flushPromises()
    await wrapper.get('#telegram-forward-enabled').trigger('click')
    await wrapper.get('#telegram-forward-webhook').setValue('https://discord.com/api/webhooks/123/token')
    expect((wrapper.get('#telegram-forward-message').element as HTMLTextAreaElement).value).toBe('<@&1>')
    await wrapper.get('#telegram-forward-message').setValue('<@&42>')
    await wrapper.get('[data-test="telegram-forward-form"]').trigger('submit')
    await flushPromises()
    expect(api.saveForward).toHaveBeenCalledWith({ enabled: true, channels: ['codex_resets'], webhook_url: 'https://discord.com/api/webhooks/123/token', clear_webhook: false, message_content: '<@&42>' })
    expect((wrapper.get('#telegram-forward-webhook').element as HTMLInputElement).value).toBe('')
    expect(api.success).toHaveBeenCalledWith('serviceCenter.telegramForward.saved')
    wrapper.unmount()
  })

  it('only offers eligible groups on the same platform and moves the subscription', async () => {
    api.switchGroup.mockResolvedValue({ moved_api_keys: 2 })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="switch-group-42"]').trigger('click')
    const options = wrapper.get('[data-test="switch-group-select"]').findAll('option')
    expect(options.map(option => option.attributes('value'))).toEqual(['7'])
    expect(wrapper.get('[data-test="switch-group-over-limit"]').text()).toContain('12')
    await wrapper.get('#switch-group-form').trigger('submit')
    await flushPromises()
    expect(api.switchGroup).toHaveBeenCalledWith(42, 7, '')
    expect(api.list).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('shows translated subscription statuses and keeps unknown ones as-is', async () => {
    api.list.mockResolvedValue({ items: [
      { ...rows[0], id: 50, status: 'suspended' },
      { ...rows[0], id: 51, status: 'legacy_state' },
    ], total: 2 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('admin.subscriptions.status.suspended')
    expect(wrapper.text()).not.toContain('suspended ')
    expect(wrapper.text()).toContain('legacy_state')
    wrapper.unmount()
  })

  it('lists existing platform conflicts', async () => {
    api.conflicts.mockResolvedValue([{ user_id: 11, user_email: 'dup@example.com', platform: 'openai', subscriptions: [{ id: 42 }, { id: 43 }] }])
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-test="platform-conflicts"]').text()).toContain('dup@example.com')
    expect(wrapper.get('[data-test="platform-conflicts"]').text()).toContain('#42, #43')
    wrapper.unmount()
  })
})
