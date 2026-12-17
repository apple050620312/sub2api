import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SubscriptionsView from '../SubscriptionsView.vue'

const { list, switchGroup, listPlatformConflicts, getAll, showError, showSuccess } = vi.hoisted(() => ({
  list: vi.fn(),
  switchGroup: vi.fn(),
  listPlatformConflicts: vi.fn(),
  getAll: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    subscriptions: { list, switchGroup, listPlatformConflicts },
    groups: { getAll },
    users: { list: vi.fn() }
  }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

const groups = [
  { id: 1, name: 'OpenAI Plus', platform: 'openai', subscription_type: 'subscription', status: 'active', daily_limit_usd: 20, weekly_limit_usd: null, monthly_limit_usd: null },
  { id: 7, name: 'OpenAI Pro', platform: 'openai', subscription_type: 'subscription', status: 'active', daily_limit_usd: 5, weekly_limit_usd: null, monthly_limit_usd: null },
  { id: 8, name: 'OpenAI Pay', platform: 'openai', subscription_type: 'standard', status: 'active' },
  { id: 9, name: 'Claude Max', platform: 'anthropic', subscription_type: 'subscription', status: 'active' }
]
const rows = [
  { id: 42, user_id: 11, group_id: 1, status: 'active', daily_usage_usd: 12, weekly_usage_usd: 0, monthly_usage_usd: 0, group: groups[0], user: { email: 'a@example.com' } }
]

function mountView() {
  return mount(SubscriptionsView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
        DataTable: {
          name: 'DataTable',
          props: ['data', 'selectedKeys'],
          template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-actions" :row="row" /></div></div>'
        },
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
        Pagination: true, Select: true, ConfirmDialog: true, Icon: true,
        GroupBadge: true, GroupOptionItem: true, EmptyState: true, Teleport: true, RouterLink: true
      }
    }
  })
}

let wrapper: ReturnType<typeof mountView>

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  list.mockResolvedValue({ items: rows, total: 1, pages: 1 })
  getAll.mockResolvedValue(groups)
  listPlatformConflicts.mockResolvedValue([])
})
afterEach(() => wrapper?.unmount())

describe('subscription switch group', () => {
  it('offers only other subscription groups on the same platform', async () => {
    wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="switch-group-42"]').trigger('click')

    const options = wrapper.findAll('[data-test="switch-group-option"]').map((o) => o.attributes('value'))
    expect(options).toEqual(['7'])
    expect(wrapper.get('[data-test="switch-group-over-limit"]').text()).toContain('12')
  })

  it('submits the switch and reloads the list', async () => {
    switchGroup.mockResolvedValue({ id: 42, group_id: 7, moved_api_keys: 2 })
    wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="switch-group-42"]').trigger('click')
    await wrapper.get('[data-test="switch-group-select"]').setValue('7')
    await wrapper.get('#switch-group-form').trigger('submit')
    await flushPromises()

    expect(switchGroup).toHaveBeenCalledWith(42, 7, '')
    expect(showSuccess).toHaveBeenCalled()
    expect(list).toHaveBeenCalledTimes(2)
  })

  it('shows a banner listing existing platform conflicts', async () => {
    listPlatformConflicts.mockResolvedValue([
      { user_id: 11, user_email: 'dup@example.com', platform: 'openai', subscriptions: [{ id: 42 }, { id: 43 }] }
    ])
    wrapper = mountView()
    await flushPromises()

    const banner = wrapper.get('[data-test="platform-conflicts"]')
    expect(banner.text()).toContain('dup@example.com')
    expect(banner.text()).toContain('#42')
    expect(banner.text()).toContain('#43')
  })
})
