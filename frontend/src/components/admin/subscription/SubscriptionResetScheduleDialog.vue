<template>
  <BaseDialog
    :show="show"
    :title="t('admin.subscriptions.resetSchedule.title')"
    width="normal"
    @close="emit('close')"
  >
    <section class="mb-6 space-y-3 border-b border-gray-200 pb-4 dark:border-dark-700" data-testid="reset-watch">
      <div class="flex items-center justify-between gap-3">
        <h4 class="text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.subscriptions.resetWatch.title') }}</h4>
        <Toggle v-model="watchConfig.enabled" data-testid="reset-watch-enabled" :aria-label="t('admin.subscriptions.resetWatch.enabled')" />
      </div>
      <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.subscriptions.resetWatch.hint') }}</p>
      <div>
        <label for="reset-watch-channels" class="input-label">{{ t('admin.subscriptions.resetWatch.channels') }}</label>
        <input id="reset-watch-channels" v-model="channelsText" type="text" class="input" data-testid="reset-watch-channels" />
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.subscriptions.resetWatch.channelsHint') }}</p>
      </div>
      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label for="reset-watch-quorum" class="input-label">{{ t('admin.subscriptions.resetWatch.minConfirmations') }}</label>
          <input
            id="reset-watch-quorum"
            v-model.number="watchConfig.min_confirmations"
            type="number"
            min="1"
            max="8"
            class="input"
            data-testid="reset-watch-quorum"
          />
        </div>
        <div>
          <label for="reset-watch-delay" class="input-label">{{ t('admin.subscriptions.resetWatch.delay') }}</label>
          <input
            id="reset-watch-delay"
            v-model.number="watchConfig.delay_minutes"
            type="number"
            min="1"
            max="720"
            class="input"
            data-testid="reset-watch-delay"
          />
        </div>
      </div>
      <fieldset>
        <legend class="input-label">{{ t('admin.subscriptions.resetSchedule.windows') }}</legend>
        <div class="flex flex-wrap gap-4">
          <label v-for="window in windowOptions" :key="window" class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <input v-model="watchConfig[watchWindowKey(window)]" type="checkbox" :data-testid="`reset-watch-${window}`" />
            {{ t(`admin.subscriptions.${window}`) }}
          </label>
        </div>
      </fieldset>
      <ul v-if="watchState" class="space-y-1 text-xs text-gray-500 dark:text-gray-400">
        <li v-for="channel in watchConfig.channels" :key="channel" :data-testid="`reset-watch-channel-${channel}`">
          <span class="font-medium text-gray-700 dark:text-gray-300">@{{ channel }}</span>
          ·
          <template v-if="watchState.channels[channel]?.last_checked_at">
            {{ t('admin.subscriptions.resetWatch.lastChecked', { time: formatDateTimeToMinute(watchState.channels[channel].last_checked_at!), id: watchState.channels[channel].last_post_id }) }}
          </template>
          <template v-else>{{ t('admin.subscriptions.resetWatch.neverChecked') }}</template>
          <span v-if="watchState.channels[channel]?.last_error" class="block break-words text-red-600 dark:text-red-400">{{ watchState.channels[channel].last_error }}</span>
        </li>
      </ul>
      <p v-if="watchState && watchState.pending.length > 0" class="text-xs text-amber-600 dark:text-amber-400" data-testid="reset-watch-pending">
        {{ t('admin.subscriptions.resetWatch.pending', { sources: pendingLabel, count: watchState.pending.length, required: watchConfig.min_confirmations }) }}
      </p>
      <ul
        v-if="watchState && watchState.recent.length > 0"
        class="max-h-48 divide-y divide-gray-100 overflow-y-auto rounded-lg border border-gray-200 dark:divide-dark-700 dark:border-dark-600"
      >
        <li
          v-for="message in recentMessages"
          :key="`${message.channel}-${message.post_id}`"
          class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm"
          :data-testid="`reset-watch-post-${message.channel}-${message.post_id}`"
        >
          <div class="min-w-0">
            <div class="truncate text-gray-900 dark:text-gray-100">{{ message.title || t('admin.subscriptions.resetWatch.untitled') }}</div>
            <div class="text-xs text-gray-500 dark:text-gray-400">@{{ message.channel }} #{{ message.post_id }} · {{ formatDateTimeToMinute(message.posted_at) }}</div>
          </div>
          <StatusBadge :status="outcomeBadge(message.outcome)" :label="t(`admin.subscriptions.resetWatch.outcome.${message.outcome}`)" />
        </li>
      </ul>
      <p v-if="watchError" class="text-sm text-red-600 dark:text-red-400">{{ watchError }}</p>
      <div class="flex justify-end">
        <button type="button" class="btn btn-secondary" :disabled="watchSaving" data-testid="reset-watch-save" @click="saveWatch">
          {{ t('admin.subscriptions.resetWatch.save') }}
        </button>
      </div>
    </section>

    <form id="subscription-reset-schedule-form" class="space-y-4" novalidate @submit.prevent="submit">
      <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.subscriptions.resetSchedule.hint') }}</p>
      <div>
        <label for="subscription-reset-run-at" class="input-label">{{ t('admin.subscriptions.resetSchedule.runAt') }}</label>
        <input
          id="subscription-reset-run-at"
          v-model="runAt"
          type="datetime-local"
          class="input"
          :min="minRunAt"
          data-testid="reset-schedule-run-at"
        />
      </div>
      <fieldset>
        <legend class="input-label">{{ t('admin.subscriptions.resetSchedule.windows') }}</legend>
        <div class="flex flex-wrap gap-4">
          <label v-for="window in windowOptions" :key="window" class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <input v-model="windows[window]" type="checkbox" :data-testid="`reset-schedule-${window}`" />
            {{ t(`admin.subscriptions.${window}`) }}
          </label>
        </div>
      </fieldset>
      <p v-if="formError" class="text-sm text-red-600 dark:text-red-400">{{ formError }}</p>
      <div class="flex justify-end">
        <button type="submit" class="btn btn-primary" :disabled="submitting" data-testid="reset-schedule-create">
          {{ t('admin.subscriptions.resetSchedule.create') }}
        </button>
      </div>
    </form>

    <div class="mt-6 border-t border-gray-200 pt-4 dark:border-dark-700">
      <h4 class="mb-3 text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.subscriptions.resetSchedule.listTitle') }}</h4>
      <p v-if="!loading && schedules.length === 0" class="text-sm text-gray-500 dark:text-gray-400">
        {{ t('admin.subscriptions.resetSchedule.empty') }}
      </p>
      <ul v-else class="max-h-72 divide-y divide-gray-100 overflow-y-auto rounded-lg border border-gray-200 dark:divide-dark-700 dark:border-dark-600">
        <li
          v-for="schedule in schedules"
          :key="schedule.id"
          class="flex flex-wrap items-center justify-between gap-3 px-3 py-2 text-sm"
          :data-testid="`reset-schedule-row-${schedule.id}`"
        >
          <div class="min-w-0 space-y-1">
            <div class="font-medium text-gray-900 dark:text-gray-100">{{ formatDateTimeToMinute(schedule.run_at) }}</div>
            <div class="text-xs text-gray-500 dark:text-gray-400">
              {{ windowLabels(schedule) }}
              <template v-if="schedule.status === 'completed' || schedule.status === 'failed'">
                · {{ t('admin.subscriptions.resetSchedule.affected', { count: schedule.affected_count }) }}
                <template v-if="schedule.failed_count > 0">· {{ t('admin.subscriptions.resetSchedule.failed', { count: schedule.failed_count }) }}</template>
              </template>
            </div>
            <div v-if="schedule.source" class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.subscriptions.resetWatch.autoSource') }} · {{ schedule.created_by_email }}
            </div>
            <div v-if="schedule.error_message" class="break-words text-xs text-red-600 dark:text-red-400">{{ schedule.error_message }}</div>
          </div>
          <div class="flex items-center gap-3">
            <StatusBadge :status="badgeStatus(schedule.status)" :label="t(`admin.subscriptions.resetSchedule.status.${schedule.status}`)" />
            <button
              v-if="schedule.status === 'pending'"
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="cancelingId === schedule.id"
              :data-testid="`reset-schedule-cancel-${schedule.id}`"
              @click="pendingCancel = schedule"
            >
              {{ t('admin.subscriptions.resetSchedule.cancel') }}
            </button>
          </div>
        </li>
      </ul>
    </div>
  </BaseDialog>
  <ConfirmDialog
    :show="pendingCancel !== null"
    :title="t('admin.subscriptions.resetSchedule.cancel')"
    :message="t('admin.subscriptions.resetSchedule.confirmCancel')"
    :confirm-text="t('admin.subscriptions.resetSchedule.cancel')"
    danger
    @confirm="confirmCancel"
    @cancel="pendingCancel = null"
  />
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import { adminAPI } from '@/api/admin'
import type {
  CodexResetWatchConfig,
  CodexResetWatchOutcome,
  CodexResetWatchOverview,
  SubscriptionResetSchedule,
  SubscriptionResetScheduleStatus
} from '@/api/admin/subscriptions'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTimeToMinute } from '@/utils/format'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const appStore = useAppStore()

type WindowKey = 'daily' | 'weekly' | 'monthly'
const windowOptions: WindowKey[] = ['daily', 'weekly', 'monthly']

const runAt = ref('')
const windows = reactive<Record<WindowKey, boolean>>({ daily: true, weekly: true, monthly: true })
const schedules = ref<SubscriptionResetSchedule[]>([])
const loading = ref(false)
const submitting = ref(false)
const cancelingId = ref<number | null>(null)
const formError = ref('')
const pendingCancel = ref<SubscriptionResetSchedule | null>(null)

const watchConfig = reactive<CodexResetWatchConfig>({
  enabled: false,
  channels: ['willcodexreset', 'codex_resets', 'aisenteylab', 'codexresetalerts'],
  min_confirmations: 2,
  delay_minutes: 15,
  reset_daily: true,
  reset_weekly: true,
  reset_monthly: true
})
const watchState = ref<CodexResetWatchOverview['state'] | null>(null)
const watchSaving = ref(false)
const watchError = ref('')
const channelsText = ref(watchConfig.channels.join(', '))
const pendingLabel = computed(() =>
  (watchState.value?.pending ?? []).map((item) => `@${item.channel} #${item.post_id}`).join(', ')
)
const recentMessages = computed(() => [...(watchState.value?.recent ?? [])].reverse())

function watchWindowKey(window: WindowKey): 'reset_daily' | 'reset_weekly' | 'reset_monthly' {
  return `reset_${window}` as const
}

function outcomeBadge(outcome: CodexResetWatchOutcome): string {
  switch (outcome) {
    case 'scheduled':
      return 'success'
    case 'merged':
    case 'duplicate':
      return 'warning'
    default:
      return 'inactive'
  }
}

function applyWatch(overview: CodexResetWatchOverview) {
  Object.assign(watchConfig, overview.config)
  channelsText.value = overview.config.channels.join(', ')
  watchState.value = overview.state
}

function parseChannels(text: string): string[] {
  return text.split(/[\s,，]+/).map((item) => item.trim()).filter(Boolean)
}

async function loadWatch() {
  try {
    applyWatch(await adminAPI.subscriptions.getResetWatch())
  } catch (err) {
    watchError.value = extractApiErrorMessage(err, t('common.error'))
  }
}

async function saveWatch() {
  watchError.value = ''
  watchSaving.value = true
  try {
    applyWatch(await adminAPI.subscriptions.updateResetWatch({ ...watchConfig, channels: parseChannels(channelsText.value) }))
    appStore.showSuccess(t('admin.subscriptions.resetWatch.saved'))
  } catch (err) {
    watchError.value = extractApiErrorMessage(err, t('common.error'))
  } finally {
    watchSaving.value = false
  }
}

function toLocalInputValue(date: Date): string {
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

const minRunAt = computed(() => toLocalInputValue(new Date()))

function windowLabels(schedule: SubscriptionResetSchedule): string {
  return [
    schedule.reset_daily && t('admin.subscriptions.daily'),
    schedule.reset_weekly && t('admin.subscriptions.weekly'),
    schedule.reset_monthly && t('admin.subscriptions.monthly')
  ].filter(Boolean).join(' / ')
}

function badgeStatus(status: SubscriptionResetScheduleStatus): string {
  switch (status) {
    case 'completed':
      return 'success'
    case 'failed':
      return 'error'
    case 'pending':
    case 'running':
      return 'warning'
    default:
      return 'inactive'
  }
}

async function loadSchedules() {
  loading.value = true
  try {
    schedules.value = await adminAPI.subscriptions.listResetSchedules()
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    loading.value = false
  }
}

async function submit() {
  formError.value = ''
  if (!runAt.value) {
    formError.value = t('admin.subscriptions.resetSchedule.runAtRequired')
    return
  }
  if (!windows.daily && !windows.weekly && !windows.monthly) {
    formError.value = t('admin.subscriptions.resetSchedule.windowRequired')
    return
  }
  submitting.value = true
  try {
    await adminAPI.subscriptions.createResetSchedule({
      run_at: new Date(runAt.value).toISOString(),
      daily: windows.daily,
      weekly: windows.weekly,
      monthly: windows.monthly
    })
    appStore.showSuccess(t('admin.subscriptions.resetSchedule.created'))
    runAt.value = ''
    await loadSchedules()
  } catch (err) {
    formError.value = extractApiErrorMessage(err, t('common.error'))
  } finally {
    submitting.value = false
  }
}

async function confirmCancel() {
  const schedule = pendingCancel.value
  pendingCancel.value = null
  if (!schedule) return
  cancelingId.value = schedule.id
  try {
    await adminAPI.subscriptions.cancelResetSchedule(schedule.id)
    appStore.showSuccess(t('admin.subscriptions.resetSchedule.canceled'))
    await loadSchedules()
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    cancelingId.value = null
  }
}

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      formError.value = ''
      watchError.value = ''
      void loadSchedules()
      void loadWatch()
    }
  },
  { immediate: true }
)
</script>
