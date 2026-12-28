import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ServiceCenterView from '../ServiceCenterView.vue'

vi.mock('vue-router', async () => ({
  ...await vi.importActual<typeof import('vue-router')>('vue-router'),
  useRoute: () => ({ query: {} })
}))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
const getWeeklyUsageRanking = vi.fn().mockResolvedValue({ items: [], page: 1, has_more: false, updated_at: '2026-12-22T00:00:00Z' })
vi.mock('@/api/serviceCenter', () => ({ getWeeklyUsageRanking: (...args: unknown[]) => getWeeklyUsageRanking(...args), getDynamic5hPressure: vi.fn().mockResolvedValue({ enabled: false }), getDynamic5hPressureHistory: vi.fn().mockResolvedValue({ start: '', end: '', bucket_seconds: 60, peak_threshold: 1, normal_threshold: 0.9, points: [] }) }))

describe('service center ranking tab', () => {
  it('opens the weekly quota ranking from the service center', async () => {
    const wrapper = shallowMount(ServiceCenterView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' } } }
    })
    await flushPromises()
    expect(wrapper.text()).not.toContain('本周已用额度排行')
    expect(getWeeklyUsageRanking).not.toHaveBeenCalled()
    const tab = wrapper.findAll('[role="tab"]').find((item) => item.text() === '周额度排行')!
    await tab.trigger('click')
    await flushPromises()
    expect(tab.attributes('aria-selected')).toBe('true')
    expect(getWeeklyUsageRanking).toHaveBeenCalledWith(1)
    expect(wrapper.text()).toContain('本周已用额度排行')
    wrapper.unmount()
  })
})
