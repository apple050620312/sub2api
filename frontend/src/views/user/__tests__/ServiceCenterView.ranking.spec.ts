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
vi.mock('@/api/serviceCenter', () => ({ getDynamic5hPressure: vi.fn().mockResolvedValue({ enabled: false }), getDynamic5hPressureHistory: vi.fn().mockResolvedValue({ start: '', end: '', bucket_seconds: 60, peak_threshold: 1, normal_threshold: 0.9, points: [] }) }))

describe('service center ranking tab', () => {
  it('opens the usage ranking from the service center', async () => {
    const wrapper = shallowMount(ServiceCenterView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' } } }
    })
    await flushPromises()
    expect(wrapper.find('service-usage-ranking-stub').exists()).toBe(false)
    const tab = wrapper.findAll('[role="tab"]').find((item) => item.text() === '使用額度排行')!
    await tab.trigger('click')
    expect(tab.attributes('aria-selected')).toBe('true')
    expect(wrapper.find('service-usage-ranking-stub').exists()).toBe(true)
    wrapper.unmount()
  })
})
