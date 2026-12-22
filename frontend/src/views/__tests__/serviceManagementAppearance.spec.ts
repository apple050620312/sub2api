import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const api = vi.hoisted(() => ({ get: vi.fn(), update: vi.fn(), error: vi.fn(), success: vi.fn() }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { tab: 'appearance' } }) }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: api.success, showError: api.error }) }))
vi.mock('@/api/admin/serviceCenter', () => ({ default: {}, serviceCenterAPI: {}, getPanelCustomCSS: api.get, updatePanelCustomCSS: api.update }))
vi.mock('@/api/admin/dashboard', () => ({ default: {}, getDynamic5hPressureOverview: vi.fn().mockResolvedValue({ pool: { enabled: false }, users: [], accounts: [], audit_logs: [] }), getDynamic5hPressureConfig: vi.fn().mockResolvedValue({ peak_threshold: 1, normal_threshold: 0.9 }), resetDynamic5hUser: vi.fn(), setDynamic5hPressureConfig: vi.fn(), setDynamic5hUserPolicy: vi.fn() }))

import ServiceManagementView from '@/views/admin/ServiceManagementView.vue'

const initial = {
  enabled: true,
  files: [
    { id: 'base', name: 'base.css', enabled: true, css: '.card { color: blue }' },
    { id: 'theme', name: 'theme.css', enabled: true, css: '.card { color: red }' },
  ],
}
const mountView = () => mount(ServiceManagementView, { global: { stubs: {
  AppLayout: { template: '<div><slot /></div>' }, Icon: true, LoadingSpinner: true,
  DataTable: true, BaseDialog: true, ConfirmDialog: true,
} } })
const button = (wrapper: ReturnType<typeof mountView>, text: string) => wrapper.findAll('button').find(item => item.text() === text)!

beforeEach(() => {
  vi.clearAllMocks()
  api.get.mockResolvedValue(structuredClone(initial))
  api.update.mockImplementation(async payload => structuredClone(payload))
  document.querySelectorAll('[data-panel-custom-css-preview]').forEach(element => element.remove())
})

describe('service management appearance', () => {
  it('reorders and disables files, previews the draft and saves that order', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[aria-label="serviceCenter.appearance.moveDown: base.css"]').trigger('click')
    await wrapper.get('[aria-label="serviceCenter.appearance.fileEnabled: theme.css"]').trigger('click')
    await button(wrapper, 'serviceCenter.appearance.preview').trigger('click')
    await flushPromises()
    expect([...document.querySelectorAll('[data-panel-custom-css-preview]')].map(element => element.textContent)).toEqual(['.card { color: blue }'])
    await button(wrapper, 'serviceCenter.appearance.save').trigger('click')
    await flushPromises()
    expect(api.update).toHaveBeenCalledWith({ enabled: true, files: [
      { ...initial.files[1], enabled: false }, initial.files[0],
    ] })
    wrapper.unmount()
  })

  it('edits stylesheets in a monospace font so CSS like --token stays readable', async () => {
    const wrapper = mountView()
    await flushPromises()
    const editor = wrapper.get('#panel-custom-css-editor')
    expect(editor.element.closest('[class*="[&_textarea]:font-mono"]')).not.toBeNull()
    wrapper.unmount()
  })

  it('asks before refreshing an unsaved stylesheet', async () => {
    const wrapper = mountView()
    await flushPromises()
    await button(wrapper, 'serviceCenter.appearance.addFile').trigger('click')
    await wrapper.get('header button').trigger('click')
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(wrapper.findAllComponents({ name: 'ConfirmDialog' }).some(dialog => dialog.props('show'))).toBe(true)
    wrapper.unmount()
  })
})
