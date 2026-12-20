import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { SubscriptionResetSchedule } from '@/api/admin/subscriptions'
import SubscriptionResetScheduleDialog from '../SubscriptionResetScheduleDialog.vue'

const api = vi.hoisted(() => ({
  listResetSchedules: vi.fn(),
  createResetSchedule: vi.fn(),
  cancelResetSchedule: vi.fn()
}))
const toast = vi.hoisted(() => ({ showSuccess: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { subscriptions: api } }))
vi.mock('@/utils/format', () => ({ formatDateTimeToMinute: (value: string) => value }))
vi.mock('@/stores/app', () => ({ useAppStore: () => toast }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key} ${JSON.stringify(params)}` : key
  })
}))

function schedule(overrides: Partial<SubscriptionResetSchedule> = {}): SubscriptionResetSchedule {
  return {
    id: 1,
    run_at: '2027-01-01T00:00:00Z',
    reset_daily: true,
    reset_weekly: false,
    reset_monthly: true,
    status: 'pending',
    affected_count: 0,
    failed_count: 0,
    error_message: '',
    created_by_email: '',
    created_at: '2026-12-19T00:00:00Z',
    ...overrides
  }
}

function mountDialog() {
  return mount(SubscriptionResetScheduleDialog, {
    props: { show: true },
    global: {
      stubs: {
        BaseDialog: { props: ['show', 'title'], template: '<section><slot /></section>' },
        ConfirmDialog: {
          name: 'ConfirmDialog',
          props: ['show', 'title', 'message', 'confirmText', 'danger'],
          emits: ['confirm', 'cancel'],
          template: '<div v-if="show" data-testid="confirm"><button data-testid="confirm-yes" @click="$emit(\'confirm\')" /></div>'
        }
      }
    }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  api.listResetSchedules.mockResolvedValue([])
  api.createResetSchedule.mockResolvedValue(schedule())
  api.cancelResetSchedule.mockResolvedValue({ canceled: true })
})

describe('SubscriptionResetScheduleDialog', () => {
  it('creates a schedule with the chosen local time as UTC and selected windows', async () => {
    const wrapper = mountDialog()
    await flushPromises()
    await wrapper.get('[data-testid="reset-schedule-run-at"]').setValue('2027-01-02T03:04')
    await wrapper.get('[data-testid="reset-schedule-weekly"]').setValue(false)
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(api.createResetSchedule).toHaveBeenCalledWith({
      run_at: new Date('2027-01-02T03:04').toISOString(),
      daily: true,
      weekly: false,
      monthly: true
    })
    expect(api.listResetSchedules).toHaveBeenCalledTimes(2)
  })

  it('requires a time and at least one window before calling the API', async () => {
    const wrapper = mountDialog()
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    expect(wrapper.text()).toContain('admin.subscriptions.resetSchedule.runAtRequired')

    await wrapper.get('[data-testid="reset-schedule-run-at"]').setValue('2027-01-02T03:04')
    for (const key of ['daily', 'weekly', 'monthly']) {
      await wrapper.get(`[data-testid="reset-schedule-${key}"]`).setValue(false)
    }
    await wrapper.get('form').trigger('submit')
    expect(wrapper.text()).toContain('admin.subscriptions.resetSchedule.windowRequired')
    expect(api.createResetSchedule).not.toHaveBeenCalled()
  })

  it('lists schedules and cancels a pending one after confirmation', async () => {
    api.listResetSchedules.mockResolvedValue([
      schedule({ id: 7 }),
      schedule({ id: 8, status: 'completed', affected_count: 12, failed_count: 1, error_message: '1 subscription(s) failed' })
    ])
    const wrapper = mountDialog()
    await flushPromises()

    expect(wrapper.find('[data-testid="reset-schedule-cancel-8"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="reset-schedule-row-8"]').text()).toContain('{"count":12}')
    await wrapper.get('[data-testid="reset-schedule-cancel-7"]').trigger('click')
    expect(api.cancelResetSchedule).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="confirm-yes"]').trigger('click')
    await flushPromises()
    expect(api.cancelResetSchedule).toHaveBeenCalledWith(7)
  })

  it('marks schedules booked by the watcher', async () => {
    api.listResetSchedules.mockResolvedValue([
      schedule({ id: 9, source: 'telegram:willcodexreset:372', created_by_email: 'telegram @willcodexreset #372, @codexresetalerts #125' })
    ])
    const wrapper = mountDialog()
    await flushPromises()

    expect(wrapper.get('[data-testid="reset-schedule-row-9"]').text()).toContain('telegram @willcodexreset #372, @codexresetalerts #125')
  })
})
