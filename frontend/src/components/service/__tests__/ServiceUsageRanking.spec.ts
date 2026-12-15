import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ServiceUsageRanking from '../ServiceUsageRanking.vue'

const { getUserUsageRanking } = vi.hoisted(() => ({ getUserUsageRanking: vi.fn() }))
vi.mock('@/api/serviceCenter', () => ({ getUserUsageRanking }))

const firstPage = {
  items: [
    { rank: 1, username: '使用者甲', actual_cost: 12.34567891, email: 'private@example.com' },
    { rank: 2, username: '', actual_cost: 0.00000001 }
  ],
  page: 1,
  has_more: true,
  updated_at: '2026-12-16T00:00:00Z'
}

const mountRanking = () => mount(ServiceUsageRanking, { global: { stubs: { LoadingSpinner: true } } })
const button = (wrapper: ReturnType<typeof mountRanking>, label: string) => wrapper.findAll('button').find((item) => item.text() === label)!

beforeEach(() => { getUserUsageRanking.mockReset() })

describe('ServiceUsageRanking', () => {
  it('shows usernames and actual USD costs, and navigates through the ranking', async () => {
    getUserUsageRanking.mockResolvedValueOnce(firstPage).mockResolvedValueOnce({
      items: [{ rank: 51, username: '使用者乙', actual_cost: 1 }],
      page: 2,
      has_more: false,
      updated_at: '2026-12-16T00:01:00Z'
    })
    const wrapper = mountRanking()
    await flushPromises()
    expect(getUserUsageRanking).toHaveBeenCalledWith(1)
    expect(wrapper.text()).toContain('使用者甲')
    expect(wrapper.text()).toContain('匿名使用者')
    expect(wrapper.text()).toContain('依瀏覽器時區統計今天及前 6 天')
    expect(wrapper.text()).toContain('$12.3457')
    expect(wrapper.text()).toContain('$0.0000')
    expect(wrapper.text()).not.toContain('private@example.com')

    await button(wrapper, '下一頁').trigger('click')
    await flushPromises()
    expect(getUserUsageRanking).toHaveBeenLastCalledWith(2)
    expect(wrapper.text()).toContain('使用者乙')
    expect(wrapper.text()).toContain('51')
    expect(button(wrapper, '下一頁').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('distinguishes an empty ranking from a failed request and allows retry', async () => {
    getUserUsageRanking.mockRejectedValueOnce(new Error('network error')).mockResolvedValueOnce({
      items: [], page: 1, has_more: false, updated_at: '2026-12-16T00:00:00Z'
    })
    const wrapper = mountRanking()
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('載入排行失敗')
    expect(wrapper.text()).not.toContain('目前沒有使用紀錄')
    await button(wrapper, '重新整理').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('目前沒有使用紀錄')
    wrapper.unmount()
  })
})
