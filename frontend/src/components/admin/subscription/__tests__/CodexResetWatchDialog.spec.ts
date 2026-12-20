import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { CodexResetWatchOverview } from '@/api/admin/subscriptions'
import CodexResetWatchDialog from '../CodexResetWatchDialog.vue'

const api = vi.hoisted(() => ({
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
  return mount(CodexResetWatchDialog, {
    props: { show: true },
    global: {
      stubs: {
        BaseDialog: { props: ['show', 'title'], template: '<section><slot /></section>' }
      }
    }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  api.getResetWatch.mockResolvedValue(watchOverview())
  api.updateResetWatch.mockImplementation(async (config) => ({ ...watchOverview(), config }))
})

describe('CodexResetWatchDialog', () => {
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

})
