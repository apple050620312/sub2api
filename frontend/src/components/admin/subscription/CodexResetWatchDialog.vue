<template>
  <BaseDialog
    :show="show"
    :title="t('admin.subscriptions.resetWatch.title')"
    width="normal"
    @close="emit('close')"
  >
    <section class="space-y-3" data-testid="reset-watch">
      <div class="flex items-center justify-between gap-3">
        <span class="text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.subscriptions.resetWatch.enabled') }}</span>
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
      <p v-if="watchError" class="text-sm text-red-600 dark:text-red-400">{{ watchError }}</p>
      <div class="flex justify-end">
        <button type="button" class="btn btn-primary" :disabled="watchSaving" data-testid="reset-watch-save" @click="saveWatch">
          {{ t('admin.subscriptions.resetWatch.save') }}
        </button>
      </div>
    </section>

    <section class="mt-6 space-y-3 border-t border-gray-200 pt-4 dark:border-dark-700">
      <h4 class="text-sm font-medium text-gray-900 dark:text-white">{{ t('admin.subscriptions.resetWatch.statusTitle') }}</h4>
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
      <p v-if="watchState && watchState.recent.length === 0" class="text-sm text-gray-500 dark:text-gray-400">
        {{ t('admin.subscriptions.resetWatch.noRecent') }}
      </p>
      <ul
        v-else-if="watchState"
        class="max-h-72 divide-y divide-gray-100 overflow-y-auto rounded-lg border border-gray-200 dark:divide-dark-700 dark:border-dark-600"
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
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.subscriptions.resetWatch.scheduleHint') }}</p>
    </section>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import Toggle from '@/components/common/Toggle.vue'
import { adminAPI } from '@/api/admin'
import type { CodexResetWatchConfig, CodexResetWatchOutcome, CodexResetWatchOverview } from '@/api/admin/subscriptions'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTimeToMinute } from '@/utils/format'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const appStore = useAppStore()

type WindowKey = 'daily' | 'weekly' | 'monthly'
const windowOptions: WindowKey[] = ['daily', 'weekly', 'monthly']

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
    case 'awaiting':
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

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      watchError.value = ''
      void loadWatch()
    }
  },
  { immediate: true }
)
</script>
