import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { CodexResetWatchOverview, SubscriptionResetSchedule } from '@/api/admin/subscriptions'
import SubscriptionResetScheduleDialog from '../SubscriptionResetScheduleDialog.vue'

const api = vi.hoisted(() => ({
  listResetSchedules: vi.fn(),
  createResetSchedule: vi.fn(),
  cancelResetSchedule: vi.fn(),
  getResetWatch: vi.fn(),
  updateResetWatch: vi.fn()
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

function watchOverview(overrides: Partial<CodexResetWatchOverview['config']> = {}): CodexResetWatchOverview {
  return {
    config: {
      enabled: false,
      channels: ['willcodexreset', 'codexresetalerts'],
      min_confirmations: 2,
      delay_minutes: 15,
      reset_daily: true,
      reset_weekly: true,
      reset_monthly: true,
      ...overrides
    },
    state: {
      channels: {
        willcodexreset: { last_post_id: 372, last_checked_at: '2026-12-20T00:00:00Z', last_error: '' },
        codexresetalerts: { last_post_id: 124, last_error: 'read telegram channel codexresetalerts: timeout' }
      },
      next_index: 0,
      pending: [{ channel: 'willcodexreset', post_id: 372, posted_at: '2026-12-19T23:09:35Z' }],
      recent: [
        {
          channel: 'willcodexreset',
          post_id: 372,
          posted_at: '2026-12-19T23:09:35Z',
          title: 'Direct usage reset confirmed',
          kind: 'direct_reset',
          outcome: 'awaiting'
        }
      ]
    }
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
  api.getResetWatch.mockResolvedValue(watchOverview())
  api.updateResetWatch.mockImplementation(async (config) => ({ ...watchOverview(), config }))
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

  it('shows each channel, pending confirmations and recent posts', async () => {
    const wrapper = mountDialog()
    await flushPromises()

    expect(api.getResetWatch).toHaveBeenCalledTimes(1)
    const recent = wrapper.get('[data-testid="reset-watch-post-willcodexreset-372"]')
    expect(recent.text()).toContain('Direct usage reset confirmed')
    expect(recent.text()).toContain('@willcodexreset #372')
    expect(recent.text()).toContain('admin.subscriptions.resetWatch.outcome.awaiting')
    expect(wrapper.get('[data-testid="reset-watch-channel-codexresetalerts"]').text()).toContain('timeout')
    expect(wrapper.get('[data-testid="reset-watch-pending"]').text()).toContain('"required":2')
  })

  it('saves the watch config', async () => {
    const wrapper = mountDialog()
    await flushPromises()

    await wrapper.get('[data-testid="reset-watch-enabled"]').trigger('click')
    await wrapper.get('[data-testid="reset-watch-channels"]').setValue('@willcodexreset, codex_resets aisenteylab')
    await wrapper.get('[data-testid="reset-watch-quorum"]').setValue('3')
    await wrapper.get('[data-testid="reset-watch-delay"]').setValue('30')
    await wrapper.get('[data-testid="reset-watch-monthly"]').setValue(false)
    await wrapper.get('[data-testid="reset-watch-save"]').trigger('click')
    await flushPromises()

    expect(api.updateResetWatch).toHaveBeenCalledWith({
      enabled: true,
      channels: ['@willcodexreset', 'codex_resets', 'aisenteylab'],
      min_confirmations: 3,
      delay_minutes: 30,
      reset_daily: true,
      reset_weekly: true,
      reset_monthly: false
    })
    expect(toast.showSuccess).toHaveBeenCalledWith('admin.subscriptions.resetWatch.saved')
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
