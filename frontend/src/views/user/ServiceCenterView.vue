<template>
  <AppLayout>
    <div class="w-full space-y-8">
      <header class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 class="text-2xl font-bold text-gray-900 dark:text-white">{{ t('serviceCenter.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('serviceCenter.description') }}</p>
        </div>
        <button v-if="tab !== 'ranking'" class="btn btn-secondary inline-flex h-9 w-9 items-center justify-center" :disabled="loading" :title="t('dynamic5h.refresh')" @click="load">
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
        </button>
      </header>
      <div class="flex flex-wrap gap-3" role="tablist" :aria-label="t('serviceCenter.title')">
        <button role="tab" :aria-selected="tab === 'setup'" :class="tab === 'setup' ? 'btn btn-primary' : 'btn btn-secondary'" @click="tab = 'setup'">{{ t('serviceCenter.setupTitle') }}</button>
        <button role="tab" :aria-selected="tab === 'usage'" :class="tab === 'usage' ? 'btn btn-primary' : 'btn btn-secondary'" @click="tab = 'usage'">{{ t('dynamic5h.title') }}</button>
        <button role="tab" :aria-selected="tab === 'pool'" :class="tab === 'pool' ? 'btn btn-primary' : 'btn btn-secondary'" @click="tab = 'pool'">号池总览</button>
        <button role="tab" :aria-selected="tab === 'ranking'" :class="tab === 'ranking' ? 'btn btn-primary' : 'btn btn-secondary'" @click="tab = 'ranking'">使用額度排行</button>
      </div>
      <div v-show="tab === 'usage'" class="space-y-8" role="tabpanel">
      <div v-if="loading && !status" class="flex justify-center py-16"><LoadingSpinner /></div>
      <div v-else-if="status" class="space-y-8">
        <div v-if="!status.enabled" class="rounded-lg border border-gray-200 bg-white p-5 text-sm text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300">{{ t('dynamic5h.disabled') }}</div>
        <div v-else-if="!status.quota_available" class="rounded-lg border border-gray-200 bg-white p-5 text-sm text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300">{{ t('dynamic5h.unavailable') }}</div>
        <div v-else class="space-y-8">
          <section class="rounded-lg border border-gray-200 bg-white p-6 dark:border-dark-700 dark:bg-dark-800">
            <div class="mb-8 flex flex-wrap items-center justify-between gap-4">
              <span :class="stateClass" class="rounded-full px-3 py-1 text-sm font-semibold">{{ stateLabel }}</span>
              <span v-if="status.currently_limited" class="rounded-full bg-red-100 px-3 py-1 text-sm font-semibold text-red-700 dark:bg-red-900/30 dark:text-red-300">{{ t('dynamic5h.limited') }}</span>
              <span v-else class="rounded-full bg-emerald-100 px-3 py-1 text-sm font-semibold text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300">{{ t('dynamic5h.available') }}</span>
            </div>
            <UsageWindowBar :label="t('dynamic5h.usage')" :value="status.usage_percent" />
            <p class="mt-3 text-sm text-gray-600 dark:text-gray-300">{{ money(status.usage_usd) }} / {{ money(status.limit_usd) }} · {{ t('dynamic5h.weeklyAllowance', { value: money(status.seven_day_limit_usd) }) }}</p>
            <p class="mt-3 text-sm font-medium" :class="warningClass">{{ t(`dynamic5h.warning.${status.warning_level || 'normal'}`) }}</p>
            <div class="mt-8 grid gap-5 sm:grid-cols-2">
              <div class="rounded-lg bg-gray-50 p-5 dark:bg-dark-700/50">
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('dynamic5h.remaining') }}</p>
                <p class="mt-1 text-xl font-semibold text-gray-900 dark:text-white">{{ money(status.remaining_usd) }} ({{ status.remaining_percent.toFixed(1) }}%)</p>
              </div>
              <div class="rounded-lg bg-gray-50 p-5 dark:bg-dark-700/50">
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('dynamic5h.recover') }}</p>
                <p class="mt-1 text-sm font-semibold text-gray-900 dark:text-white">{{ formatTime(status.recover_at) }}</p>
              </div>
            </div>
            <div class="mt-4 flex flex-wrap gap-4 text-xs text-gray-500 dark:text-gray-400">
              <span v-if="status.exempt">{{ t('dynamic5h.exempt') }}</span>
            </div>
          </section>
          <section class="rounded-lg border border-gray-200 bg-white p-6 dark:border-dark-700 dark:bg-dark-800">
            <h2 class="font-semibold text-gray-900 dark:text-white">{{ t('dynamic5h.rulesTitle') }}</h2>
            <ul class="mt-3 list-disc space-y-2 pl-5 text-sm leading-6 text-gray-600 dark:text-gray-300">
              <li>{{ t('dynamic5h.ruleNormal') }}</li>
              <li>{{ t('dynamic5h.rulePeak') }}</li>
              <li>{{ t('dynamic5h.ruleDynamic') }}</li>
              <li>{{ t('dynamic5h.ruleRecover') }}</li>
            </ul>
          </section>
        </div>
        <div v-if="status.enabled && status.pool" class="space-y-5">
          <section class="rounded-lg border border-gray-200 bg-white p-6 dark:border-dark-700 dark:bg-dark-800">
            <div class="mb-6 flex flex-wrap items-start justify-between gap-4">
              <div><h2 class="font-semibold text-gray-900 dark:text-white">压力值与容量</h2><p class="mt-2 text-sm leading-6 text-gray-500">压力决定是否进入尖峰，不改变你的已消费金额。容量以一支账号的完整窗口为 1 个账号等值。</p></div>
              <span class="rounded-full bg-gray-50 px-3 py-1 text-sm dark:bg-dark-700">{{ pressureState }}</span>
            </div>
            <div class="grid gap-5 sm:grid-cols-2 xl:grid-cols-3">
              <div v-for="metric in pressureMetrics" :key="metric.label" class="rounded-lg bg-gray-50 p-5 dark:bg-dark-700/50">
                <p class="text-xs text-gray-500">{{ metric.label }}</p><p class="mt-2 text-lg font-semibold text-gray-900 dark:text-white">{{ metric.value }}</p>
              </div>
            </div>
          </section>
          <div class="rounded-lg border border-gray-200 bg-white px-5 py-4 text-sm text-gray-500 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-400">
            {{ t('dynamic5h.updatedAt') }}: {{ formatTime(status.pool.evaluated_at) }}
            <span v-if="status.pool.stale" class="ml-2 text-amber-600">{{ t('dynamic5h.stale') }}</span>
          </div>
        </div>
      </div>
      </div>
      <div v-show="tab === 'pool'" role="tabpanel" class="space-y-6">
        <section v-if="status?.pool" class="space-y-8 rounded-lg border border-gray-200 bg-white p-6 dark:border-dark-700 dark:bg-dark-800">
          <div><h2 class="font-semibold text-gray-900 dark:text-white">号池总览</h2><p class="mt-2 text-sm leading-6 text-gray-500">可用量按所有可用账号计算：用满等待重置、限流、过载或暂时不可用的账号仍计入（以实际用量计算）；仅排除已停用、未参与调度或授权到期的账号。7 天额度已用满的账号即使 5 小时窗口有余量也无法使用，5 小时按用满计算，并在 7 天重置时才恢复。</p></div>
          <div class="space-y-6">
            <div v-for="(window, windowIndex) in poolWindows" :key="window.label" :data-testid="windowIndex === 0 ? 'pool-window-5h' : 'pool-window-7d'" class="w-full rounded-lg bg-gray-50 p-6 dark:bg-dark-700/50">
              <UsageWindowBar v-if="window.used !== undefined" large :label="`${window.label}平均用量`" :value="window.used" />
              <p v-else class="text-lg text-gray-500">{{ window.label }}暂无窗口数据</p>
              <p class="mt-4 text-sm text-gray-500">
                剩余可用 {{ formatPercent(window.available) }} · {{ window.samples }} 个账号计入<span v-if="window.missing > 0">（另有 {{ window.missing }} 个可用账号缺少窗口数据）</span>
              </p>
              <div class="mt-5 border-t border-gray-200 pt-4 dark:border-dark-600">
                <p class="text-sm font-medium text-gray-600 dark:text-gray-300">预计恢复</p>
                <ul v-if="window.recovery.length" class="mt-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
                  <li v-for="step in window.recovery" :key="step.at" class="flex items-center justify-between gap-3 rounded-md bg-white px-3 py-2 text-sm dark:bg-dark-800">
                    <span class="text-gray-600 dark:text-gray-300">{{ recoveryIn(step.at) }}后</span>
                    <span class="font-medium">可用 {{ formatPercent(step.available_percent) }}<span class="ml-1 text-xs text-emerald-600 dark:text-emerald-400">+{{ step.gained_percent.toFixed(1) }}%</span><span class="ml-1 text-xs text-gray-500">· {{ step.accounts }} 个账号重置</span></span>
                  </li>
                </ul>
                <p v-else class="mt-2 text-sm text-gray-500">{{ window.available !== undefined && window.available >= 99.95 ? '全部可用，无需等待恢复' : '暂无可预测的恢复时间' }}</p>
              </div>
            </div>
          </div>
          <div data-testid="pool-reset-credits" class="flex flex-wrap items-baseline justify-between gap-3 rounded-lg bg-gray-50 p-6 dark:bg-dark-700/50">
            <div>
              <p class="text-lg font-medium text-gray-700 dark:text-gray-200">剩余重置卡</p>
              <p class="mt-1 text-sm text-gray-500">
                {{ status.pool.reset_credit_account_count ?? 0 }} 个账号有重置卡数据<span v-if="status.pool.reset_credit_next_expire_at">，最近一张于 {{ formatTime(status.pool.reset_credit_next_expire_at) }} 到期</span>
              </p>
            </div>
            <p class="text-3xl font-semibold text-gray-900 dark:text-white">{{ status.pool.reset_credit_count ?? 0 }} 张</p>
            <ul v-if="status.pool.reset_credits?.length" data-testid="pool-reset-credit-list" class="mt-2 grid w-full gap-2 sm:grid-cols-2 xl:grid-cols-3">
              <li
                v-for="(card, index) in status.pool.reset_credits"
                :key="index"
                :class="resetCardSoon(card.expires_at) ? 'border-amber-300 bg-amber-50 dark:border-amber-700 dark:bg-amber-900/20' : 'border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800'"
                class="flex items-center justify-between gap-3 rounded-md border px-3 py-2 text-sm"
              >
                <span class="text-gray-600 dark:text-gray-300">第 {{ index + 1 }} 张</span>
                <span v-if="card.expires_at" class="text-right">
                  <span class="font-medium">{{ formatTime(card.expires_at) }} 到期</span>
                  <span :class="resetCardSoon(card.expires_at) ? 'text-amber-600 dark:text-amber-400' : 'text-gray-500'" class="ml-1 text-xs">（{{ recoveryIn(card.expires_at) }}后）</span>
                </span>
                <span v-else class="text-gray-500">到期时间未知</span>
              </li>
            </ul>
          </div>
          <p class="text-sm leading-6 text-gray-500">数据更新时间：{{ formatTime(status.pool.evaluated_at) }}<span v-if="status.pool.stale" class="ml-2 text-amber-600">{{ t('dynamic5h.stale') }}</span></p>
        </section>
        <p v-else class="py-12 text-center text-sm text-gray-500">{{ loading ? '正在加载号池信息…' : '号池信息暂不可用，请刷新重试。' }}</p>
      </div>
      <div v-show="tab === 'setup'" role="tabpanel"><ServiceSetupPanel /></div>
      <div v-if="tab === 'ranking'" role="tabpanel"><ServiceUsageRanking /></div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import UsageWindowBar from '@/components/service/UsageWindowBar.vue'
import Icon from '@/components/icons/Icon.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import ServiceSetupPanel from '@/components/service/ServiceSetupPanel.vue'
import ServiceUsageRanking from '@/components/service/ServiceUsageRanking.vue'
import { getDynamic5hPressure } from '@/api/serviceCenter'
import { useAppStore } from '@/stores/app'
import type { Dynamic5hRecoveryStep, Dynamic5hUserStatus } from '@/types'

const { t } = useI18n()
const app = useAppStore()
const route = useRoute()
const tab = ref<'setup' | 'usage' | 'pool' | 'ranking'>(route.query.code || route.query.tab === 'setup' ? 'setup' : route.query.tab === 'pool' ? 'pool' : route.query.tab === 'ranking' ? 'ranking' : 'usage')
const money = (value = 0) => `$${value.toFixed(2)}`
const status = ref<Dynamic5hUserStatus | null>(null)
const loading = ref(false)
const formatPercent = (value?: number) => value === undefined ? '-' : `${value.toFixed(1)}%`
const poolWindows = computed(() => {
  const pool = status.value?.pool
  if (!pool) return []
  const usable = pool.usable_account_count ?? 0
  const build = (label: string, used: number | undefined, samples: number, recovery: Dynamic5hRecoveryStep[] | undefined) => ({
    label,
    used,
    samples,
    missing: Math.max(0, usable - samples),
    available: used === undefined ? undefined : Math.max(0, 100 - used),
    recovery: recovery ?? [],
  })
  return [
    build('5 小时', pool.five_hour_used_percent, pool.five_hour_sample_count, pool.five_hour_recovery),
    build('7 天', pool.seven_day_used_percent, pool.seven_day_sample_count, pool.seven_day_recovery),
  ]
})
// 48 小时内到期的重置卡以橘色提示。
const resetCardSoon = (at?: string) => !!at && new Date(at).getTime() - Date.now() <= 48 * 3600 * 1000
const recoveryIn = (at: string) => {
  const minutes = Math.max(1, Math.ceil((new Date(at).getTime() - Date.now()) / 60000))
  const days = Math.floor(minutes / 1440)
  const hours = Math.floor(minutes % 1440 / 60)
  const mins = minutes % 60
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${mins} 分钟`
  return `${mins} 分钟`
}
const pressureState = computed(() => {
  const pressure = status.value?.pool?.pressure_status
  if (!pressure?.data_available || pressure.stale) return '压力数据暂不可用'
  return pressure.state === 'peak' ? '尖峰' : '非尖峰'
})
const pressureMetrics = computed(() => {
  const pressure = status.value?.pool?.pressure_status
  if (!pressure) return []
  const available = pressure.data_available && !pressure.stale
  const capacity = (value: number) => available ? `${value.toFixed(2)} 个账号等值` : '-'
  return [
    { label: '平滑压力值', value: available ? formatPercent(pressure.pressure * 100) : '-' },
    { label: '即时压力值', value: available ? formatPercent(pressure.raw_pressure * 100) : '-' },
    { label: '进入 / 退出尖峰门槛', value: `${formatPercent(pressure.peak_threshold * 100)} / ${formatPercent(pressure.normal_threshold * 100)}` },
    { label: '剩余 5 小时容量', value: capacity(pressure.remaining_capacity) },
    { label: '每小时消耗估计', value: capacity(pressure.burn_rate_per_hour) },
    { label: '未来五小时需求估计', value: capacity(pressure.projected_demand) },
    { label: '下一小时恢复容量', value: capacity(pressure.capacity_recovering_next_hour) },
    { label: '有效 / 排除账号', value: `${pressure.account_count} / ${pressure.excluded_account_count}` },
    { label: '最近窗口恢复时间', value: pressure.next_reset_at ? formatTime(pressure.next_reset_at) : '-' },
  ]
})
let timer: ReturnType<typeof setInterval> | undefined

const stateLabel = computed(() => t(`dynamic5h.${status.value?.state === 'peak' ? 'peak' : 'normal'}`))
const stateClass = computed(() => status.value?.state === 'peak' ? 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300' : 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300')
const warningClass = computed(() => ({ limited: 'text-red-600', borrowed: 'text-amber-600', warning: 'text-amber-500', normal: 'text-emerald-600' }[status.value?.warning_level || 'normal']))
const formatTime = (value?: string) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : t('dynamic5h.now')
const load = async () => { if (loading.value) return; loading.value = true; try { status.value = await getDynamic5hPressure() } catch { app.showError('加载服务状态失败') } finally { loading.value = false } }

onMounted(() => { void load(); timer = setInterval(() => void load(), 30_000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer) })
</script>
