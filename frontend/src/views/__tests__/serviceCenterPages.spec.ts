import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))

const { getUserStatus, getAdminOverview, getPressureConfig, setPressureConfig, setPolicy, getRanking, getHistory } = vi.hoisted(() => ({
  getUserStatus: vi.fn(),
  getAdminOverview: vi.fn(),
  getPressureConfig: vi.fn(),
  setPressureConfig: vi.fn(),
  setPolicy: vi.fn(),
  getRanking: vi.fn(),
  getHistory: vi.fn(),
}))

vi.mock('vue-chartjs', async () => {
  const { defineComponent, h } = await import('vue')
  return {
    Line: defineComponent({
      props: { data: { type: Object, required: true } },
      setup: (props) => () => h('div', { 'data-testid': 'line-chart' }, JSON.stringify((props.data as any).datasets.map((d: any) => [d.label, d.data]))),
    }),
  }
})

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})
vi.mock('@/api/serviceCenter', () => ({
  getDynamic5hPressure: getUserStatus,
  getDynamic5hPressureHistory: getHistory,
  getWeeklyUsageRanking: getRanking,
  default: { getDynamic5hPressure: getUserStatus },
}))
vi.mock('@/api/admin/dashboard', () => ({
  getDynamic5hPressureOverview: getAdminOverview,
  getDynamic5hPressureConfig: getPressureConfig,
  setDynamic5hPressureConfig: setPressureConfig,
  resetDynamic5hUser: vi.fn(),
  setDynamic5hUserPolicy: setPolicy,
  default: { getDynamic5hPressureOverview: getAdminOverview },
}))

import UserServiceCenterView from '@/views/user/ServiceCenterView.vue'
import AdminServiceManagementView from '@/views/admin/ServiceManagementView.vue'

const global = {
  stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    Icon: true,
    LoadingSpinner: true,
  },
}

describe('dedicated Dynamic 5h pages', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getRanking.mockReset()
    getHistory.mockResolvedValue({ start: '', end: '', bucket_seconds: 60, peak_threshold: 1, normal_threshold: 0.9, points: [] })
    getPressureConfig.mockResolvedValue({ peak_threshold: 1, normal_threshold: 0.9 })
  })

  it('lets administrators save pressure thresholds while enforcement is disabled', async () => {
    getAdminOverview.mockResolvedValue({ pool: { enabled: false }, users: [], accounts: [], audit_logs: [] })
    getPressureConfig.mockResolvedValue({ peak_threshold: 1.2, normal_threshold: 1.05 })
    setPressureConfig.mockResolvedValue({ peak_threshold: 1.3, normal_threshold: 1.1 })
    const wrapper = mount(AdminServiceManagementView, { global })
    await flushPromises()

    const inputs = wrapper.findAll('input[type="number"]')
    expect((inputs[0]!.element as HTMLInputElement).value).toBe('120')
    expect((inputs[1]!.element as HTMLInputElement).value).toBe('105')
    await inputs[0]!.setValue('130')
    await inputs[1]!.setValue('110')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(setPressureConfig).toHaveBeenCalledWith({ peak_threshold: 1.3, normal_threshold: 1.1 })
    wrapper.unmount()
  })

  it('rejects a leaving threshold above the entering threshold', async () => {
    getAdminOverview.mockResolvedValue({ pool: { enabled: false }, users: [], accounts: [], audit_logs: [] })
    const wrapper = mount(AdminServiceManagementView, { global })
    await flushPromises()
    await wrapper.findAll('input[type="number"]')[1]!.setValue('110')
    await wrapper.find('form').trigger('submit')
    expect(setPressureConfig).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('preserves unsaved thresholds when the status refreshes', async () => {
    getAdminOverview.mockResolvedValue({ pool: { enabled: false }, users: [], accounts: [], audit_logs: [] })
    const wrapper = mount(AdminServiceManagementView, { global })
    await flushPromises()
    const peakInput = wrapper.findAll('input[type="number"]')[0]!
    await peakInput.setValue('125')
    await wrapper.find('header button').trigger('click')
    await flushPromises()
    expect((peakInput.element as HTMLInputElement).value).toBe('125')
    wrapper.unmount()
  })

  it('separates pool capacity from personal usage and distinguishes unknown windows', async () => {
    getUserStatus.mockResolvedValueOnce({
      enabled: true, quota_available: true, state: 'normal', currently_limited: false,
      usage_percent: 20, remaining_percent: 80,
      pool: {
        five_hour_used_percent: 40, five_hour_sample_count: 2,
        seven_day_sample_count: 0, stale: false, usable_account_count: 3, reset_credit_count: 3, reset_credit_account_count: 2, reset_credits: [{ expires_at: new Date(Date.now() + 20 * 3600000).toISOString() }, { expires_at: new Date(Date.now() + 15 * 86400000).toISOString() }, {}],
        five_hour_recovery: [{ at: new Date(Date.now() + 90 * 60000).toISOString(), available_percent: 85, gained_percent: 25, accounts: 1 }],
        evaluated_at: '2026-10-20T00:00:00Z',
        accounts: [
          { name: '同名账号', platform: 'openai', included: true, reason: 'included', five_hour_used_percent: 0 },
          { name: '同名账号', platform: 'openai', included: false, reason: 'snapshot_missing' },
        ],
      },
    })
    const wrapper = mount(UserServiceCenterView, { global, attachTo: document.body })
    await flushPromises()
    const poolPanel = wrapper.findAll('[role="tabpanel"]')[1]!
    expect(poolPanel.isVisible()).toBe(false)
    await wrapper.findAll('[role="tab"]')[2]!.trigger('click')
    expect(poolPanel.isVisible()).toBe(true)
    const fiveHour = poolPanel.find('[data-testid="pool-window-5h"]')
    const sevenDay = poolPanel.find('[data-testid="pool-window-7d"]')
    expect(fiveHour.find('[role="progressbar"]').attributes('aria-valuetext')).toBe('40.0%')
    expect(fiveHour.text()).toContain('剩余可用 60.0%')
    expect(fiveHour.text()).toContain('2 个账号计入')
    expect(fiveHour.text()).toContain('另有 1 个可用账号缺少窗口数据')
    expect(fiveHour.text()).toMatch(/1 小时 3\d 分钟后/)
    expect(fiveHour.text()).toContain('可用 85.0%')
    expect(fiveHour.text()).toContain('+25.0%')
    expect(sevenDay.text()).toContain('暂无窗口数据')
    expect(sevenDay.text()).toContain('暂无可预测的恢复时间')
    expect(fiveHour.text()).toContain('5 小时平均用量')
    expect(sevenDay.text()).toContain('7 天暂无窗口数据')
    expect(poolPanel.text()).not.toMatch(/\b(5h|7d)\b/)
    const credits = poolPanel.find('[data-testid="pool-reset-credits"]')
    expect(credits.text()).toContain('剩余重置卡')
    expect(credits.text()).toContain('3 张')
    const cardItems = credits.findAll('[data-testid="pool-reset-credit-list"] li')
    expect(cardItems).toHaveLength(3)
    expect(cardItems[0]!.text()).toContain('第 1 张')
    expect(cardItems[0]!.classes()).toContain('bg-amber-50')
    expect(cardItems[1]!.classes()).not.toContain('bg-amber-50')
    expect(cardItems[2]!.text()).toContain('到期时间未知')
    expect(credits.text()).toContain('2 个账号有重置卡数据')
    // 個別帳號不再顯示：沒有帳號表格、帳號名稱與帳號狀態
    expect(poolPanel.find('table').exists()).toBe(false)
    expect(poolPanel.text()).not.toContain('同名账号')
    expect(poolPanel.text()).not.toContain('窗口数据不完整')
    // 只剩 5h 平均用量條；7d 無數據不顯示條
    expect(poolPanel.findAll('[role="progressbar"]')).toHaveLength(1)
    wrapper.unmount()
  })

  it('shows a user’s uncapped usage and zero remaining capacity', async () => {
    getUserStatus.mockResolvedValueOnce({
      enabled: true,
      quota_available: true,
      state: 'peak',
      limit_active: true,
      currently_limited: true,
      usage_percent: 180,
      remaining_percent: 0,
      window_started_at: '2026-09-18T00:00:00Z',
      recover_at: '2026-09-18T05:00:00Z',
    })

    const wrapper = mount(UserServiceCenterView, { global })
    await flushPromises()

    expect(wrapper.text()).toContain('dynamic5h.limited')
    expect(wrapper.find('[role="progressbar"]').attributes('aria-valuetext')).toBe('180.0%')
    expect(wrapper.text()).toContain('0.0%')
    expect(wrapper.find('[role="progressbar"]').attributes('aria-valuenow')).toBe('100')
    wrapper.unmount()
  })

  it('shows missing subscription allowance instead of a misleading zero', async () => {
    getUserStatus.mockResolvedValueOnce({
      enabled: true,
      state: 'normal',
      limit_active: false,
      currently_limited: false,
      usage_percent: 0,
      remaining_percent: 0,
    })

    const wrapper = mount(UserServiceCenterView, { global })
    await flushPromises()

    expect(wrapper.text()).toContain('dynamic5h.unavailable')
    expect(wrapper.find('[role="progressbar"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('refreshes usage on the service center usage tab', async () => {
    getUserStatus.mockResolvedValue({ enabled: false })
    const wrapper = mount(UserServiceCenterView, { global })
    await flushPromises()
    expect(getUserStatus).toHaveBeenCalledTimes(1)
    await wrapper.get('header button').trigger('click')
    await flushPromises()
    expect(getUserStatus).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('allows usage above 100% outside peak and keeps setup in the same page', async () => {
    getUserStatus.mockResolvedValueOnce({
      enabled: true,
      quota_available: true,
      state: 'normal',
      currently_limited: false,
      usage_percent: 140,
      remaining_percent: 0,
      usage_usd: 21,
      limit_usd: 15,
      seven_day_limit_usd: 100,
      window_started_at: '2026-09-18T00:00:00Z',
    })
    const wrapper = mount(UserServiceCenterView, { global, attachTo: document.body })
    await flushPromises()
    expect(wrapper.text()).toContain('dynamic5h.available')
    expect(wrapper.text()).not.toContain('dynamic5h.limited')
    expect(wrapper.text()).toContain('$21.00 / $15.00')
    expect(wrapper.find('[data-panel-section="setup"]').isVisible()).toBe(false)
    await wrapper.findAll('[role="tab"]')[0]!.trigger('click')
    expect(wrapper.find('[data-panel-section="setup"]').isVisible()).toBe(true)
    expect(wrapper.findAll('[role="tab"]')[0]!.attributes('aria-selected')).toBe('true')
    wrapper.unmount()
  })

  it('renders every active user in the administrator overview', async () => {
    getAdminOverview.mockResolvedValueOnce({
      pool: {
        enabled: true,
        data_available: true,
        calibration_ready: true,
        pressure: 0.9,
        raw_pressure: 0.9,
        state: 'peak',
        peak_active: true,
        account_count: 4,
        active_user_count: 3,
        remaining_capacity: 1,
        burn_rate_per_hour: 1,
        projected_demand: 4,
        pool_capacity: 400,
        capacity_recovering_next_hour: 0,
        excluded_account_count: 0,
        peak_threshold: 0.85,
        normal_threshold: 0.7,
        evaluated_at: '2026-09-18T00:00:00Z',
      },
      users: [
        { user_id: 1, enabled: true, state: 'peak', limit_active: true, currently_limited: true, usage_percent: 180, remaining_percent: 0, window_started_at: '2026-09-18T00:00:00Z' },
        { user_id: 3, enabled: true, state: 'peak', limit_active: true, currently_limited: false, usage_percent: 60, remaining_percent: 40, window_started_at: '2026-09-18T00:00:00Z' },
        { user_id: 2, enabled: true, state: 'peak', limit_active: true, currently_limited: false, usage_percent: 20, remaining_percent: 80, window_started_at: '2026-09-18T00:00:00Z' },
      ],
      accounts: [],
      audit_logs: [],
    })

    const wrapper = mount(AdminServiceManagementView, { global })
    await flushPromises()

    const text = wrapper.text()
    expect(text).toContain('admin.pressure5hPage.users')
    expect(wrapper.findAll('[role="progressbar"]')).toHaveLength(3)
    // 欄位名稱已說明是五小時用量，進度條只顯示短標籤，手機卡片才放得下百分比。
    const bar = wrapper.find('[role="progressbar"]')
    expect(bar.attributes('aria-label')).toBe('admin.pressure5hPage.usage')
    expect(bar.text()).toMatch(/^5h\d/)
    expect(bar.text()).not.toContain('admin.pressure5hPage.usage')
    wrapper.unmount()
  })

  it('keeps account pool usage out of the administrator page', async () => {
    getAdminOverview.mockResolvedValueOnce({
      pool: {
        enabled: true,
        data_available: true,
        calibration_ready: true,
        pressure: 0.2,
        raw_pressure: 0.2,
        state: 'normal',
        peak_active: false,
        account_count: 1,
        active_user_count: 0,
        remaining_capacity: 1,
        burn_rate_per_hour: 0,
        projected_demand: 0,
        pool_capacity: 100,
        capacity_recovering_next_hour: 0,
        excluded_account_count: 0,
        peak_threshold: 0.85,
        normal_threshold: 0.7,
        evaluated_at: '2026-09-18T05:00:00Z',
      },
      users: [],
      accounts: [{
        account_id: 42,
        name: 'idle after reset',
        platform: 'openai',
        included: true,
        reason: 'included',
        five_hour_used_percent: 0,
      }],
      audit_logs: [],
    })

    const wrapper = mount(AdminServiceManagementView, { global })
    await flushPromises()

    expect(wrapper.text()).not.toContain('idle after reset')
    expect(wrapper.text()).not.toContain('admin.pressure5hPage.accountDiagnostics')
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs.map(button => button.text())).toEqual(['dynamic5h.title', '用户与账号', 'Discord', '引导与订阅', 'serviceCenter.subscriptions.tab', 'serviceCenter.appearance.tab'])
    wrapper.unmount()
  })

  it('shows the pool 5-hour and 7-day usage history together', async () => {
    getUserStatus.mockResolvedValue({ enabled: true, quota_available: true, state: 'normal', currently_limited: false, usage_percent: 20, remaining_percent: 80, pool: { five_hour_used_percent: 40, five_hour_sample_count: 2, seven_day_used_percent: 30, seven_day_sample_count: 2, evaluated_at: '2026-12-29T00:00:00Z', accounts: [] } })
    getHistory.mockResolvedValue({
      start: '2026-12-28T00:00:00Z', end: '2026-12-29T00:00:00Z', bucket_seconds: 300, peak_threshold: 1, normal_threshold: 0.9,
      points: [
        { at: '2026-12-28T00:00:00Z', pressure: 0.5, max_pressure: 0.6, raw_pressure: 0.5, peak: false, five_hour_used_percent: null, seven_day_used_percent: null },
        { at: '2026-12-28T00:05:00Z', pressure: 0.5, max_pressure: 0.6, raw_pressure: 0.5, peak: false, five_hour_used_percent: 62.346, seven_day_used_percent: 41.2 },
      ],
    })
    const wrapper = mount(UserServiceCenterView, { global })
    await flushPromises()
    const chart = wrapper.find('[data-testid="pool-usage-history"]')
    expect(chart.exists()).toBe(true)
    expect(chart.text()).toContain('号池用量历史')
    expect(JSON.parse(chart.find('[data-testid="line-chart"]').text())).toEqual([
      ['5 小时平均用量', [null, 62.35]],
      ['7 天平均用量', [null, 41.2]],
    ])
    wrapper.unmount()
  })

  it('shows an empty pool usage history before any usage was recorded', async () => {
    getUserStatus.mockResolvedValue({ enabled: true, quota_available: true, state: 'normal', currently_limited: false, usage_percent: 20, remaining_percent: 80, pool: { five_hour_used_percent: 40, five_hour_sample_count: 2, evaluated_at: '2026-12-29T00:00:00Z', accounts: [] } })
    getHistory.mockResolvedValue({
      start: '', end: '', bucket_seconds: 60, peak_threshold: 1, normal_threshold: 0.9,
      points: [{ at: '2026-12-28T00:00:00Z', pressure: 0.5, max_pressure: 0.6, raw_pressure: 0.5, peak: false, five_hour_used_percent: null, seven_day_used_percent: null }],
    })
    const wrapper = mount(UserServiceCenterView, { global })
    await flushPromises()
    const chart = wrapper.find('[data-testid="pool-usage-history"]')
    expect(chart.find('[data-testid="line-chart"]').exists()).toBe(false)
    expect(chart.text()).toContain('该时间范围内暂无号池用量记录')
    wrapper.unmount()
  })

  it('loads the weekly usage ranking on tab selection with only name, group and usage', async () => {
    getUserStatus.mockResolvedValue({ enabled: false })
    getRanking.mockResolvedValueOnce({
      items: [{ rank: 1, username: '使用者甲', group_name: 'OpenAI (2x)', weekly_usage_usd: 12.34567891, weekly_limit_usd: 100 }, { rank: 2, username: '', group_name: 'OpenAI (1x)', weekly_usage_usd: 0, weekly_limit_usd: null }],
      page: 1, has_more: true, updated_at: '2026-12-16T00:00:00Z',
    }).mockResolvedValueOnce({ items: [{ rank: 51, username: '使用者乙', group_name: 'OpenAI (1x)', weekly_usage_usd: 1, weekly_limit_usd: 50 }], page: 2, has_more: false, updated_at: '2026-12-16T00:01:00Z' })
    const wrapper = mount(UserServiceCenterView, { global })
    await flushPromises()
    await wrapper.findAll('[role="tab"]')[3]!.trigger('click')
    await flushPromises()
    expect(getRanking).toHaveBeenCalledWith(1)
    expect(wrapper.text()).toContain('使用者甲')
    expect(wrapper.text()).toContain('匿名使用者')
    expect(wrapper.text()).toContain('OpenAI (2x)')
    expect(wrapper.text()).toContain('$12.35 / $100.00')
    expect(wrapper.text()).toContain('$0.00')
    expect(wrapper.findAll('[role="tabpanel"]').at(-1)!.findAll('th').map(th => th.text())).toEqual(['使用者名稱', '分組', '已用額度'])
    await wrapper.findAll('button').find(button => button.text() === '下一頁')!.trigger('click')
    await flushPromises()
    expect(getRanking).toHaveBeenLastCalledWith(2)
    expect(wrapper.text()).toContain('使用者乙')
    expect(wrapper.findAll('button').find(button => button.text() === '下一頁')!.attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('allows retry after a ranking error and distinguishes an empty result', async () => {
    getUserStatus.mockResolvedValue({ enabled: false })
    getRanking.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ items: [], page: 1, has_more: false, updated_at: '2026-12-16T00:00:00Z' })
    const wrapper = mount(UserServiceCenterView, { global })
    await flushPromises()
    await wrapper.findAll('[role="tab"]')[3]!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').text()).toContain('載入排行失敗')
    await wrapper.findAll('button').find(button => button.text() === '重新整理')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('目前沒有使用紀錄')
    wrapper.unmount()
  })
})
