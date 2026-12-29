import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { getStatus, getHistory, lineProps } = vi.hoisted(() => ({
  getStatus: vi.fn(),
  getHistory: vi.fn(),
  lineProps: [] as any[],
}))

vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key }),
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))
vi.mock('@/api/serviceCenter', () => ({
  getDynamic5hPressure: getStatus,
  getDynamic5hPressureHistory: getHistory,
}))
vi.mock('vue-chartjs', () => ({
  Line: {
    props: ['data', 'options'],
    setup(props: any) {
      lineProps.push(props)
      return () => null
    },
  },
}))

import ServiceCenterView from '../ServiceCenterView.vue'

const status = {
  enabled: true, quota_available: true, state: 'normal', currently_limited: false,
  usage_percent: 10, remaining_percent: 90,
  pool: {
    pressure_status: { enabled: true, data_available: true, stale: false, pressure: 0.5, raw_pressure: 0.6, state: 'normal', peak_threshold: 1, normal_threshold: 0.9, account_count: 3, excluded_account_count: 0, blocked_account_count: 1, remaining_capacity: 1, burn_rate_per_hour: 0.1, projected_demand: 0.5, capacity_recovering_next_hour: 0.2, evaluated_at: '2026-12-21T00:00:00Z' },
    accounts: [], five_hour_sample_count: 0, seven_day_sample_count: 0, usable_account_count: 3,
    reset_credit_count: 0, reset_credit_account_count: 0, stale: false, evaluated_at: '2026-12-21T00:00:00Z',
  },
}

const mountView = () => mount(ServiceCenterView, {
  global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true, LoadingSpinner: true, DateRangePicker: true } },
})

describe('service center pressure history', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    lineProps.length = 0
    getStatus.mockResolvedValue(status)
  })

  it('loads the last 24 hours and charts pressure against the peak thresholds', async () => {
    getHistory.mockResolvedValue({
      start: '2026-12-20T00:00:00Z', end: '2026-12-21T00:00:00Z', bucket_seconds: 300,
      peak_threshold: 1, normal_threshold: 0.9,
      points: [
        { at: '2026-12-20T10:00:00Z', pressure: 0.42, max_pressure: 0.5, raw_pressure: 0.45, peak: false },
        { at: '2026-12-20T10:05:00Z', pressure: 1.1, max_pressure: 1.3, raw_pressure: 1.2, peak: true },
      ],
    })
    const wrapper = mountView()
    await flushPromises()

    // 压力历史与号池用量历史共用同一个 API，默认都读取最近 24 小时。
    expect(getHistory).toHaveBeenCalled()
    for (const [start, end] of getHistory.mock.calls) {
      const span = new Date(end).getTime() - new Date(start).getTime()
      expect(span).toBeGreaterThan(23.9 * 3600000)
      expect(span).toBeLessThanOrEqual(24 * 3600000 + 1000)
    }

    expect(wrapper.find('[data-testid="pressure-history"]').exists()).toBe(true)
    const chart = lineProps.filter((props: any) => props.data.datasets[0]?.label === '平滑压力值').at(-1)!
    const labels = chart.data.datasets.map((dataset: any) => dataset.label)
    expect(labels).toEqual(['平滑压力值', '区间最高', '即时压力值', '进入尖峰门槛', '退出尖峰门槛'])
    expect(chart.data.datasets[0].data).toEqual([42, 110])
    expect(chart.data.datasets[3].data).toEqual([100, 100])
    expect(chart.data.datasets[4].data).toEqual([90, 90])
    wrapper.unmount()
  })

  it('colors the chart with the panel theme tokens and recolors when dark mode toggles', async () => {
    getHistory.mockResolvedValue({
      start: '2026-12-20T00:00:00Z', end: '2026-12-21T00:00:00Z', bucket_seconds: 300,
      peak_threshold: 1, normal_threshold: 0.9,
      points: [{ at: '2026-12-20T10:00:00Z', pressure: 0.42, max_pressure: 0.5, raw_pressure: 0.45, peak: false }],
    })
    const root = document.documentElement
    root.style.setProperty('--design-accent', '#2e5bff')
    root.style.setProperty('--design-line', '#e0e0df')
    const wrapper = mountView()
    await flushPromises()
    try {
      let chart = lineProps.at(-1)!
      expect(chart.data.datasets[0].borderColor).toBe('#2e5bff')
      expect(chart.data.datasets[0].backgroundColor).toBe('#2e5bff22')
      expect(chart.options.scales.x.grid.color).toBe('#e0e0df')

      root.style.setProperty('--design-accent', '#ededed')
      root.style.setProperty('--design-line', '#303030')
      root.classList.add('dark')
      await flushPromises()
      chart = lineProps.at(-1)!
      expect(chart.data.datasets[0].borderColor).toBe('#ededed')
      expect(chart.options.scales.y.grid.color).toBe('#303030')
    } finally {
      wrapper.unmount()
      root.classList.remove('dark')
      root.style.removeProperty('--design-accent')
      root.style.removeProperty('--design-line')
    }
  })

  it('shows an empty state when there is no history in the range', async () => {
    getHistory.mockResolvedValue({ start: '', end: '', bucket_seconds: 60, peak_threshold: 1, normal_threshold: 0.9, points: [] })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-testid="pressure-history"]').text()).toContain('该时间范围内暂无压力记录')
    expect(lineProps).toHaveLength(0)
    wrapper.unmount()
  })
})

describe('service center pool reserve', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getHistory.mockResolvedValue({ start: '2026-12-20T00:00:00Z', end: '2026-12-21T00:00:00Z', bucket_seconds: 300, peak_threshold: 1, normal_threshold: 0.8, points: [] })
  })

  it('explains when the user is paused by the light-user reserve', async () => {
    getStatus.mockResolvedValue({
      ...status, state: 'peak', limit_active: true, currently_limited: true, reserve_limited: true, warning_level: 'limited',
      usage_usd: 3, limit_usd: 6, seven_day_limit_usd: 50, remaining_usd: 3,
      pool: { ...status.pool, pressure_status: { ...status.pool.pressure_status, state: 'peak', reserve_active: true, reserve_usage_share: 0.125 } },
    })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('dynamic5h.reserveLimited')
    expect(wrapper.text()).not.toContain('dynamic5h.warning.limited')
    expect(wrapper.text()).toContain('保留给轻度用户')
    expect(wrapper.text()).toContain('12.5%')
    wrapper.unmount()
  })
})
