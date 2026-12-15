<template>
  <section class="rounded-lg border border-gray-200 bg-white p-6 dark:border-dark-700 dark:bg-dark-800">
    <div class="flex flex-wrap items-start justify-between gap-4">
      <div>
        <h2 class="font-semibold text-gray-900 dark:text-white">近 7 天使用者使用額度排行</h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">統計最近 168 小時的使用紀錄，依實際扣除金額（美元）排序。</p>
        <p v-if="ranking" class="mt-2 text-xs text-gray-500 dark:text-gray-400">資料時間：{{ formatTime(ranking.updated_at) }}</p>
      </div>
      <button class="btn btn-secondary" :disabled="loading" @click="load(ranking?.page ?? 1)">重新整理</button>
    </div>

    <p v-if="error" role="alert" class="mt-6 text-sm text-red-600 dark:text-red-400">載入排行失敗，請重新整理。</p>
    <div v-if="loading && !ranking" class="flex justify-center py-12"><LoadingSpinner /></div>
    <template v-else-if="ranking">
      <p v-if="ranking.items.length === 0" class="py-12 text-center text-sm text-gray-500 dark:text-gray-400">目前沒有使用紀錄。</p>
      <div v-else class="mt-6 overflow-x-auto">
        <table class="w-full min-w-[320px] text-left text-sm">
          <thead class="border-b border-gray-200 text-gray-500 dark:border-dark-700 dark:text-gray-400">
            <tr><th scope="col" class="px-3 py-3">排名</th><th scope="col" class="px-3 py-3">使用者名稱</th><th scope="col" class="px-3 py-3 text-right">使用額度（美元）</th></tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="item in ranking.items" :key="item.rank" class="text-gray-900 dark:text-gray-100">
              <td class="px-3 py-3">{{ item.rank }}</td>
              <td class="break-all px-3 py-3">{{ item.username || '匿名使用者' }}</td>
              <td class="whitespace-nowrap px-3 py-3 text-right tabular-nums">{{ money(item.actual_cost) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="ranking.page > 1 || ranking.has_more" class="mt-6 flex items-center justify-end gap-3 text-sm">
        <button class="btn btn-secondary" :disabled="loading || ranking.page <= 1" @click="load(ranking.page - 1)">上一頁</button>
        <span class="text-gray-500 dark:text-gray-400">第 {{ ranking.page }} 頁</span>
        <button class="btn btn-secondary" :disabled="loading || !ranking.has_more" @click="load(ranking.page + 1)">下一頁</button>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { getUserUsageRanking, type UserUsageRanking } from '@/api/serviceCenter'

const ranking = ref<UserUsageRanking | null>(null)
const loading = ref(false)
const error = ref(false)
const moneyFormatter = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 8 })
const money = (value: number) => `$${moneyFormatter.format(value)}`
const formatTime = (value: string) => new Date(value).toLocaleString('zh-TW', { hour12: false })

const load = async (page: number) => {
  if (loading.value) return
  loading.value = true
  error.value = false
  try {
    ranking.value = await getUserUsageRanking(page)
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

onMounted(() => { void load(1) })
</script>
