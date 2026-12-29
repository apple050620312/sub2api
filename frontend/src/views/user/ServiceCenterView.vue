<template>
  <AppLayout>
    <div class="w-full space-y-8">
      <header class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 class="text-2xl font-bold text-gray-900 dark:text-white">{{ t('serviceCenter.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('serviceCenter.description') }}</p>
        </div>
        <button v-if="tab !== 'ranking'" type="button" class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-gray-100 text-gray-500 transition-colors hover:bg-gray-200 dark:bg-dark-700 dark:text-gray-400 dark:hover:bg-dark-600" :disabled="refreshingCenter" :title="t('common.refresh')" :aria-label="t('common.refresh')" @click="refreshCenter">
          <Icon name="refresh" size="sm" :stroke-width="2" :class="{ 'animate-spin': refreshingCenter }" />
        </button>
      </header>
      <div class="flex flex-wrap gap-3" role="tablist" :aria-label="t('serviceCenter.title')">
        <button role="tab" :aria-selected="tab === 'setup'" :class="tab === 'setup' ? 'btn btn-primary' : 'btn btn-secondary'" @click="tab = 'setup'">{{ t('serviceCenter.setupTitle') }}</button>
        <button role="tab" :aria-selected="tab === 'usage'" :class="tab === 'usage' ? 'btn btn-primary' : 'btn btn-secondary'" @click="tab = 'usage'">{{ t('dynamic5h.title') }}</button>
        <button role="tab" :aria-selected="tab === 'pool'" :class="tab === 'pool' ? 'btn btn-primary' : 'btn btn-secondary'" @click="tab = 'pool'">号池总览</button>
        <button role="tab" :aria-selected="tab === 'ranking'" :class="tab === 'ranking' ? 'btn btn-primary' : 'btn btn-secondary'" @click="openRanking">周额度排行</button>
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
            <div role="progressbar" :aria-label="t('dynamic5h.usage')" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="Math.min(Math.max(status.usage_percent, 0), 100)" :aria-valuetext="`${status.usage_percent.toFixed(1)}%`">
              <UsageProgressBar :label="t('dynamic5h.usage')" :utilization="status.usage_percent" color="emerald" label-width="auto" size="large" />
            </div>
            <p class="mt-3 text-sm text-gray-600 dark:text-gray-300">{{ money(status.usage_usd) }} / {{ money(status.limit_usd) }} · {{ t('dynamic5h.weeklyAllowance', { value: money(status.seven_day_limit_usd) }) }}</p>
            <p class="mt-3 text-sm font-medium" :class="warningClass">{{ status.reserve_limited ? t('dynamic5h.reserveLimited') : t(`dynamic5h.warning.${status.warning_level || 'normal'}`) }}</p>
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
              <li>{{ t('dynamic5h.ruleReserve') }}</li>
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
            <div class="grid grid-cols-2 gap-3 sm:gap-5 xl:grid-cols-3">
              <div v-for="metric in pressureMetrics" :key="metric.label" class="min-w-0 rounded-lg bg-gray-50 p-4 dark:bg-dark-700/50 sm:p-5">
                <p class="text-xs text-gray-500">{{ metric.label }}</p><p class="mt-2 break-words text-base font-semibold text-gray-900 dark:text-white sm:text-lg">{{ metric.value }}</p>
              </div>
            </div>
          </section>
          <section data-testid="pressure-history" class="rounded-lg border border-gray-200 bg-white p-6 dark:border-dark-700 dark:bg-dark-800">
            <div class="mb-4 flex flex-wrap items-start justify-between gap-4">
              <div><h2 class="font-semibold text-gray-900 dark:text-white">压力值历史</h2><p class="mt-2 text-sm leading-6 text-gray-500">每分钟记录一次，保留 30 天；时间范围较长时按区间取平均。平滑压力值达到进入尖峰门槛时启用 5 小时限额，降到退出门槛以下才解除。</p></div>
              <DateRangePicker v-model:start-date="historyStartDate" v-model:end-date="historyEndDate" @change="onHistoryRangeChange" />
            </div>
            <div v-if="historyLoading" class="flex h-64 items-center justify-center"><LoadingSpinner /></div>
            <div v-else-if="historyChartData" class="h-64"><Line :data="historyChartData" :options="historyChartOptions" /></div>
            <div v-else class="flex h-64 items-center justify-center text-sm text-gray-500 dark:text-gray-400">该时间范围内暂无压力记录</div>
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
              <div v-if="window.used !== undefined" role="progressbar" :aria-label="`${window.label}平均用量`" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="Math.min(Math.max(window.used, 0), 100)" :aria-valuetext="`${window.used.toFixed(1)}%`">
                <UsageProgressBar :label="`${window.label}平均用量`" :utilization="window.used" color="emerald" label-width="auto" size="large" />
              </div>
              <p v-else class="text-lg text-gray-500">{{ window.label }}暂无窗口数据</p>
              <p class="mt-4 text-sm text-gray-500">
                剩余可用 {{ formatPercent(window.available) }} · {{ window.samples }} 个账号计入<span v-if="window.missing > 0">（另有 {{ window.missing }} 个可用账号缺少窗口数据）</span>
              </p>
              <div class="mt-5 border-t border-gray-200 pt-4 dark:border-dark-600">
                <p class="text-sm font-medium text-gray-600 dark:text-gray-300">预计恢复</p>
                <ul v-if="window.recovery.length" class="mt-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
                  <li v-for="step in window.recovery" :key="step.at" class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 rounded-md bg-white px-3 py-2 text-sm dark:bg-dark-800">
                    <span class="whitespace-nowrap text-gray-600 dark:text-gray-300">{{ recoveryIn(step.at) }}后</span>
                    <span class="whitespace-nowrap font-medium">可用 {{ formatPercent(step.available_percent) }}<span class="ml-1 text-xs text-emerald-600 dark:text-emerald-400">+{{ step.gained_percent.toFixed(1) }}%</span><span class="ml-1 text-xs text-gray-500">· {{ step.accounts }} 个账号重置</span></span>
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
          <div data-testid="pool-usage-history" class="rounded-lg bg-gray-50 p-6 dark:bg-dark-700/50">
            <div class="mb-4 flex flex-wrap items-start justify-between gap-4">
              <div><h3 class="text-lg font-medium text-gray-700 dark:text-gray-200">号池用量历史</h3><p class="mt-2 text-sm leading-6 text-gray-500">与上方相同的 5 小时与 7 天平均用量，每分钟记录一次，保留 30 天；时间范围较长时按区间取平均。</p></div>
              <DateRangePicker v-model:start-date="poolHistoryStartDate" v-model:end-date="poolHistoryEndDate" @change="onPoolHistoryRangeChange" />
            </div>
            <div v-if="poolHistoryLoading" class="flex h-64 items-center justify-center"><LoadingSpinner /></div>
            <div v-else-if="poolHistoryChartData" class="h-64"><Line :data="poolHistoryChartData" :options="poolHistoryChartOptions" /></div>
            <div v-else class="flex h-64 items-center justify-center text-sm text-gray-500 dark:text-gray-400">该时间范围内暂无号池用量记录</div>
          </div>
          <p class="text-sm leading-6 text-gray-500">数据更新时间：{{ formatTime(status.pool.evaluated_at) }}<span v-if="status.pool.stale" class="ml-2 text-amber-600">{{ t('dynamic5h.stale') }}</span></p>
        </section>
        <p v-else class="py-12 text-center text-sm text-gray-500">{{ loading ? '正在加载号池信息…' : '号池信息暂不可用，请刷新重试。' }}</p>
      </div>
      <div v-show="tab === 'setup'" role="tabpanel" data-panel-section="setup">
    <div class="w-full space-y-8">
      <header class="card p-6">
        <p class="text-sm font-semibold text-primary-600 dark:text-primary-400">新用户引导</p>
        <h2 class="mt-2 text-lg font-semibold text-gray-900 dark:text-white">接入并开始使用</h2>
        <p class="mt-2 text-sm leading-6 text-gray-600 dark:text-gray-300">按顺序完成下面三步。你的邮箱和 OAuth 令牌不会显示给其他用户。</p>
      </header>

      <div v-if="setupLoading" class="card flex items-center justify-center gap-3 p-8 text-gray-500"><LoadingSpinner size="sm" />正在加载引导状态…</div>
      <template v-else>
        <section class="card p-6">
          <div class="flex flex-wrap items-start justify-between gap-4">
            <div>
              <p class="text-xs font-semibold uppercase tracking-wider text-gray-400">第一步</p>
              <h2 class="mt-1 text-lg font-semibold text-gray-900 dark:text-white">添加自己的 OpenAI OAuth 账号</h2>
              <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">只允许 Plus、Pro 或 Business 账号，账号接入后统一由号池调度。</p>
            </div>
            <StatusBadge :status="setupOverview?.account_units ? 'active' : 'inactive'" :label="setupOverview?.accounts.length ? `${setupOverview.account_units} 个 Plus 等值` : '未添加'" />
          </div>
          <div class="mt-4 flex flex-wrap gap-3">
            <button class="btn btn-primary" :disabled="setupBusy || !setupOverview?.ready_for_account" @click="startOpenAI">打开 OpenAI 授权</button>
            <span v-if="!setupOverview?.ready_for_account" class="self-center text-sm text-amber-600">{{ setupOverview?.account_setup_message || '账号接入暂未配置，请联系管理员。' }}</span>
          </div>
          <div v-if="oauthStart" class="mt-5 space-y-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-700/50">
            <p class="text-sm text-gray-700 dark:text-gray-200">授权完成后，把回调地址粘贴到下面，系统会自动提取 code 和 state。</p>
            <a class="break-all text-sm text-primary-600 hover:underline" :href="oauthStart.auth_url" target="_blank" rel="noreferrer">重新打开授权页面</a>
            <TextArea v-model="callbackURL" placeholder="粘贴 http://localhost:1455/auth/callback?code=...&state=..." />
            <button class="btn btn-primary" :disabled="setupBusy || !callbackURL || !oauthSessionID" @click="completeOpenAI">提交回调并绑定账号</button>
          </div>
          <div class="mt-6">
            <DataTable :columns="setupAccountColumns" :data="setupOverview?.accounts || []" row-key="id" :actions-count="4">
              <template #cell-name="{ row }"><p class="font-medium">{{ row.name }}</p><p class="mt-1 text-xs text-gray-500">{{ row.email || '未提供邮箱' }}</p></template>
              <template #cell-plan_type="{ value }">{{ serviceAccountPlanLabel(value) }}</template>
              <template #cell-status="{ row }"><StatusBadge :status="row.paused ? 'inactive' : row.status" :label="serviceAccountStatusLabel(row)" /></template>
              <template #cell-actions="{ row }"><div class="flex flex-wrap gap-2"><button class="btn btn-secondary btn-sm" @click="setupDetail = row">详情</button><button class="btn btn-secondary btn-sm" :disabled="setupBusy" @click="openReauthorization(row)">重新授权</button><button class="btn btn-secondary btn-sm" :disabled="setupBusy || (!row.paused && row.status !== 'active')" @click="askAccountAction(row, row.paused ? 'resume' : 'pause')">{{ row.paused ? '恢复' : '暂停' }}</button><button class="btn btn-danger btn-sm" :disabled="setupBusy" @click="askAccountAction(row, 'delete')">删除</button></div></template>
            </DataTable>
            <p class="mt-4 text-sm leading-6 text-gray-500">账号接入后统一由号池调度。暂停或删除账号会重新计算自动订阅资格；恢复账号不会重置用量或延长原有效期。</p>
          </div>
          <div v-if="setupOverview?.subscriptions?.length" class="mt-6 space-y-3 border-t border-gray-100 pt-6 dark:border-dark-700">
            <h3 class="font-medium">当前订阅</h3><div v-for="subscription in setupOverview.subscriptions" :key="subscription.group_name" class="flex flex-wrap items-center justify-between gap-3 text-sm"><span>{{ subscription.group_name }}</span><StatusBadge :status="subscription.status" :label="subscription.status === 'active' ? '有效' : subscription.status === 'suspended' ? '已暂停' : '已到期'" /><span class="text-gray-500">到期：{{ new Date(subscription.expires_at).toLocaleString() }}</span></div>
          </div>
        </section>

        <section class="card p-6" aria-label="第二步：API Key">
          <div class="flex flex-wrap items-start justify-between gap-4">
            <div><p class="text-xs font-semibold uppercase tracking-wider text-gray-400">第二步</p><h2 class="mt-1 text-lg font-semibold text-gray-900 dark:text-white">API Key</h2><p class="mt-1 text-sm text-gray-500 dark:text-gray-400">已有可用 Key 时直接复用，下一步将使用你选择的 Key。</p></div>
            <StatusBadge :status="selectedKey ? 'active' : 'inactive'" :label="selectedKey ? '已完成' : '未完成'" />
          </div>
          <div v-if="keyLoadError" class="mt-4 flex flex-wrap items-center gap-3 text-sm text-red-600" role="alert">{{ keyLoadError }}<button class="btn btn-secondary btn-sm" @click="loadSetup">重试</button></div>
          <div v-else-if="existingKeys.length" class="mt-5 space-y-3">
            <label class="input-label block">用于 CC Switch 的 API Key</label>
            <Select v-model="selectedKeyID" :options="keyOptions" searchable aria-label="用于 CC Switch 的 API Key" />
            <p v-if="selectedKey" class="text-sm text-gray-500">已选择“{{ selectedKey.name }}” · {{ keyGroupName(selectedKey) }}，无需重复创建。</p>
            <p v-else class="text-sm text-amber-600">已有 Key 当前不可用于 OpenAI，请检查对应分组、有效期和额度，或创建新的 Key。</p>
            <button class="btn btn-secondary btn-sm" @click="showKeyForm = !showKeyForm">{{ showKeyForm ? '收起创建表单' : '创建另一个 API Key' }}</button>
          </div>
          <div v-if="!keyLoadError && (!existingKeys.length || showKeyForm)" class="mt-5 space-y-4 rounded-lg bg-gray-50 p-4 dark:bg-dark-900">
            <div class="grid gap-4 sm:grid-cols-2"><Input v-model="keyName" label="Key 名称" placeholder="例如：我的 Codex" id="service-key-name" /><div><label class="input-label mb-1.5 block">订阅分组</label><Select v-model="keyGroupID" :options="keyGroups.map(group => ({ value: group.id, label: group.name }))" aria-label="API Key 订阅分组" /></div></div>
            <button class="btn btn-primary" :disabled="setupBusy || !setupOverview?.ready_for_key || !keyName.trim() || !keyGroupID" @click="createKey">创建 API Key</button>
            <p v-if="!setupOverview?.ready_for_key" class="text-sm text-amber-600">请先完成 GPT 账号接入，并确认已有有效的 OpenAI 订阅。</p>
          </div>
          <p v-if="setupOverview?.ready_for_key && !keyGroups.length" class="mt-3 text-sm text-amber-600">暂无可用的 OpenAI 分组，请联系管理员配置订阅分配。</p>
          <div v-if="createdKey" class="mt-4 rounded-xl border border-emerald-200 bg-emerald-50 p-4 dark:border-emerald-800 dark:bg-emerald-900/20">
            <p class="text-sm font-semibold text-emerald-800 dark:text-emerald-200">请立即复制并保存：</p>
            <code class="mt-2 block break-all text-sm text-emerald-900 dark:text-emerald-100">{{ createdKey }}</code>
          </div>
        </section>

        <section class="card p-6" aria-label="第三步：CC Switch">
          <p class="text-xs font-semibold uppercase tracking-wider text-gray-400">第三步</p>
          <h2 class="mt-1 text-lg font-semibold text-gray-900 dark:text-white">下载并配置 CC Switch</h2>
          <ol class="mt-4 list-decimal space-y-2 pl-5 text-sm leading-6 text-gray-600 dark:text-gray-300">
            <li>下载并安装 CC Switch。</li>
            <li>点击“导入至 CCS”，选择导入的来源并切换到它。</li>
            <li>重启 Codex，使新的 API 来源生效。</li>
          </ol>
          <p v-if="selectedKey" class="mt-4 text-sm text-gray-600 dark:text-gray-300">本次导入：<strong>{{ selectedKey.name }}</strong> · {{ keyGroupName(selectedKey) }}</p>
          <div class="mt-4 flex flex-wrap gap-3">
            <a v-if="setupOverview?.config.ccswitch_download_url" class="btn btn-secondary" :href="setupOverview.config.ccswitch_download_url" target="_blank" rel="noreferrer">下载 CC Switch</a>
            <a v-if="importURL" class="btn btn-primary" :href="importURL">导入至 CCS</a>
          </div>
          <p v-if="!selectedKey" class="mt-3 text-sm text-amber-600">请在第二步选择可用的 API Key，或创建一个新的 Key。</p>
        </section>
      </template>
      <BaseDialog v-if="setupDetail" :show="true" :title="setupDetail.name || '账号详情'" width="normal" @close="setupDetail = null">
        <div v-if="setupDetail" class="space-y-6">
          <p class="break-all text-sm text-gray-500">{{ setupDetail.email || '未提供邮箱' }} · {{ serviceAccountPlanLabel(setupDetail.plan_type) }}</p>
          <dl class="grid grid-cols-1 gap-x-6 gap-y-5 text-sm sm:grid-cols-2">
            <div v-for="item in setupDetails" :key="item.label"><dt class="text-gray-500">{{ item.label }}</dt><dd class="mt-1 break-words font-medium">{{ item.value }}</dd></div>
          </dl>
          <div v-for="window in setupWindows" :key="window.label" class="space-y-2">
            <UsageProgressBar :label="window.label" :utilization="window.value || 0" :utilization-unknown="window.value === undefined" color="emerald" label-width="auto" size="large" />
            <p class="text-xs text-gray-500">{{ window.value === undefined ? '暂无上游用量数据' : `重置时间：${detailTime(window.reset)}` }}</p>
          </div>
        </div>
      </BaseDialog>
      <BaseDialog v-if="reauthAccount" :show="true" :title="`重新授权：${reauthAccount.name}`" :show-close-button="!setupBusy" :close-on-escape="!setupBusy" @close="closeReauthorization">
        <div class="space-y-5">
          <div class="rounded-lg bg-gray-50 p-4 dark:bg-dark-900"><p class="font-medium">{{ reauthAccount.name }}</p><p class="mt-1 text-sm text-gray-500">{{ reauthAccount.email || '未提供邮箱' }} · {{ serviceAccountPlanLabel(reauthAccount.plan_type) }}</p></div>
          <p class="text-sm leading-6 text-gray-600 dark:text-gray-300">请使用上面同一个 GPT 账号及原工作区登录。原有调用设置、暂停状态和使用记录会保留，订阅用量与有效期不会重置。</p>
          <div class="space-y-3"><p class="text-sm font-medium">1. 打开授权页面并完成登录</p><button class="btn btn-primary" :disabled="setupBusy" @click="startReauthorization">{{ reauthStart ? '重新开始授权' : '打开 OpenAI 授权' }}</button><a v-if="reauthStart" class="block text-sm text-primary-600 hover:underline" :href="reauthStart.auth_url" target="_blank" rel="noreferrer">重新打开授权页面</a></div>
          <div v-if="reauthStart" class="space-y-3"><label for="service-account-reauth-callback" class="block text-sm font-medium">2. 粘贴完整回调地址</label><p class="text-sm leading-6 text-gray-500">跳转到 localhost 后，即使页面无法打开，也可以复制浏览器地址栏中的完整链接。</p><TextArea id="service-account-reauth-callback" v-model="reauthCallbackURL" :disabled="setupBusy" placeholder="粘贴 http://localhost:1455/auth/callback?code=...&state=..." /></div>
          <p v-if="reauthError" role="alert" class="text-sm leading-6 text-red-600 dark:text-red-400">{{ reauthError }}</p>
        </div>
        <template #footer><button class="btn btn-secondary" :disabled="setupBusy" @click="closeReauthorization">取消</button><button class="btn btn-primary" :disabled="setupBusy || !reauthStart || !reauthCallbackURL.trim()" @click="completeReauthorization">{{ setupBusy ? '正在处理…' : '提交回调并重新授权' }}</button></template>
      </BaseDialog>
      <ConfirmDialog :show="!!setupConfirmation" :title="setupConfirmation?.title || ''" :message="setupConfirmation?.message || ''" :danger="setupConfirmation?.action === 'delete'" @cancel="setupConfirmation = null" @confirm="confirmAccountAction" />
    </div>
      </div>
      <div v-if="tab === 'ranking'" role="tabpanel" class="card p-6">
        <div class="flex flex-wrap items-start justify-between gap-4"><div><h2 class="font-semibold">本周已用额度排行</h2><p class="mt-2 text-sm text-gray-500">与订阅管理相同，显示每个有效订阅本周已用的额度（美元），周期已重置的显示为 $0.00。</p><p v-if="ranking" class="mt-2 text-xs text-gray-500">数据时间：{{ new Date(ranking.updated_at).toLocaleString('zh-CN', { hour12: false }) }}</p></div><button class="btn btn-secondary" :disabled="rankingLoading" @click="loadRanking(ranking?.page ?? 1)">刷新</button></div>
        <p v-if="rankingError" role="alert" class="mt-5 text-sm text-red-600">加载排行失败，请刷新。</p>
        <div v-if="rankingLoading && !ranking" class="flex justify-center py-12"><LoadingSpinner /></div>
        <DataTable v-else-if="ranking" class="mt-5" :columns="rankingColumns" :data="ranking.items" row-key="rank">
          <template #empty><p class="py-4 text-center text-sm text-gray-500">目前没有使用记录。</p></template>
          <template #cell-username="{ value }">{{ value || '匿名用户' }}</template>
          <template #cell-weekly_usage_usd="{ value, row }">${{ value.toFixed(2) }}<template v-if="row.weekly_limit_usd != null"> / ${{ row.weekly_limit_usd.toFixed(2) }}</template></template>
        </DataTable>
        <div v-if="ranking && (ranking.page > 1 || ranking.has_more)" class="mt-6 flex items-center justify-end gap-3 text-sm">
          <button class="btn btn-secondary" :disabled="rankingLoading || ranking.page <= 1" @click="loadRanking(ranking.page - 1)">上一页</button>
          <span class="text-gray-500">第 {{ ranking.page }} 页</span>
          <button class="btn btn-secondary" :disabled="rankingLoading || !ranking.has_more" @click="loadRanking(ranking.page + 1)">下一页</button>
        </div>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import UsageProgressBar from '@/components/account/UsageProgressBar.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import { Chart as ChartJS, CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend, Filler } from 'chart.js'
import { Line } from 'vue-chartjs'
import Icon from '@/components/icons/Icon.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import DataTable from '@/components/common/DataTable.vue'
import Select from '@/components/common/Select.vue'
import Input from '@/components/common/Input.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TextArea from '@/components/common/TextArea.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { completeOpenAIOnboarding, deleteServiceAccount, getServiceCenterOverview, setServiceAccountPaused, startOpenAIOnboarding, getDynamic5hPressure, getDynamic5hPressureHistory, getWeeklyUsageRanking, startServiceAccountReauthorization, completeServiceAccountReauthorization, type OnboardingOAuthStart, type ServiceAccountSummary, type ServiceCenterOverview, type WeeklyUsageRanking, type Dynamic5hPressureHistory } from '@/api/serviceCenter'
import { useAppStore } from '@/stores/app'
import type { ApiKey, Group, Dynamic5hRecoveryStep, Dynamic5hUserStatus } from '@/types'
import { buildGatewayUrl } from '@/api/client'
import { keysAPI } from '@/api/keys'
import { userGroupsAPI } from '@/api/groups'
import { serviceAccountPlanLabel, serviceAccountStatusLabel, serviceKeyUnavailableReason } from '@/utils/serviceCenter'
import { buildCcSwitchImportDeeplink, CC_SWITCH_USAGE_SCRIPT } from '@/utils/ccswitchImport'

const { t } = useI18n()
const app = useAppStore()
const route = useRoute()
const tab = ref<'setup' | 'usage' | 'pool' | 'ranking'>(route.query.code || route.query.tab === 'setup' ? 'setup' : route.query.tab === 'pool' ? 'pool' : route.query.tab === 'ranking' ? 'ranking' : 'usage')
const money = (value = 0) => `$${value.toFixed(2)}`
const status = ref<Dynamic5hUserStatus | null>(null)
const setupOverview = ref<ServiceCenterOverview | null>(null)
const setupLoading = ref(true)
const setupBusy = ref(false)
const oauthStart = ref<OnboardingOAuthStart | null>(null)
const oauthSessionID = ref('')
const callbackURL = ref('')
const keyName = ref('我的 Codex')
const keyGroups = ref<Group[]>([])
const keyGroupID = ref<number>()
const createdKey = ref('')
const existingKeys = ref<ApiKey[]>([])
const selectedKeyID = ref<number>()
const showKeyForm = ref(false)
const keyLoadError = ref('')
const selectedKey = computed(() => existingKeys.value.find(key => key.id === selectedKeyID.value && !serviceKeyUnavailableReason(key, keyGroups.value)))
const keyGroupName = (key: ApiKey) => keyGroups.value.find(group => group.id === key.group_id)?.name || key.group?.name || '分组不可用'
const keyOptions = computed(() => existingKeys.value.map(key => {
  const reason = serviceKeyUnavailableReason(key, keyGroups.value)
  return { value: key.id, label: `${key.name} · ${keyGroupName(key)}${reason ? ` · ${reason}` : ''}`, disabled: !!reason }
}))
const setupDetail = ref<ServiceAccountSummary | null>(null)
const reauthAccount = ref<ServiceAccountSummary | null>(null)
const reauthStart = ref<OnboardingOAuthStart | null>(null)
const reauthCallbackURL = ref('')
const reauthError = ref('')
const setupAccountColumns = [{ key: 'name', label: 'GPT 账号' }, { key: 'plan_type', label: '套餐' }, { key: 'status', label: '状态' }, { key: 'actions', label: '操作' }]
const setupConfirmation = ref<{ account: ServiceAccountSummary; action: 'pause' | 'resume' | 'delete'; title: string; message: string } | null>(null)
const reportError = (error: unknown) => app.showError((error as { response?: { data?: { message?: string } } })?.response?.data?.message || (error instanceof TypeError ? '回调链接格式无效，请粘贴完整的回调地址' : '操作失败，请稍后重试'))
function openReauthorization(account: ServiceAccountSummary) {
  if (setupBusy.value) return
  reauthStart.value = null
  reauthCallbackURL.value = ''
  reauthError.value = ''
  reauthAccount.value = account
}
function closeReauthorization() {
  if (!setupBusy.value) reauthAccount.value = null
}
async function startReauthorization() {
  if (setupBusy.value || !reauthAccount.value) return
  setupBusy.value = true
  reauthError.value = ''
  reauthStart.value = null
  reauthCallbackURL.value = ''
  const popup = window.open('about:blank', '_blank')
  try {
    reauthStart.value = await startServiceAccountReauthorization(reauthAccount.value.id)
    if (popup) { popup.opener = null; popup.location.href = reauthStart.value.auth_url }
  } catch (error) {
    popup?.close()
    reauthError.value = (error as { response?: { data?: { message?: string } } })?.response?.data?.message || '无法打开授权，请稍后重试'
  } finally { setupBusy.value = false }
}
async function completeReauthorization() {
  const account = reauthAccount.value
  const session = reauthStart.value
  if (setupBusy.value || !account || !session) return
  setupBusy.value = true
  reauthError.value = ''
  try {
    const parsed = new URL(reauthCallbackURL.value.trim())
    const code = parsed.searchParams.get('code')
    const state = parsed.searchParams.get('state')
    if (!code || !state) throw new TypeError('invalid callback')
    await completeServiceAccountReauthorization(account.id, { session_id: session.session_id, code, state, onboarding_state: session.onboarding_state })
    reauthAccount.value = null
    app.showSuccess(`“${account.name}”${account.email ? `（${account.email}）` : ''}重新授权成功`)
    await loadSetup()
  } catch (error) {
    reauthError.value = (error as { response?: { data?: { message?: string } } })?.response?.data?.message || (error instanceof TypeError ? '回调链接格式无效，请粘贴包含 code 和 state 的完整链接' : '重新授权失败，请重新开始授权')
  } finally { setupBusy.value = false }
}
function askAccountAction(account: ServiceAccountSummary, action: 'pause' | 'resume' | 'delete') {
  const label = { pause: '暂停', resume: '恢复', delete: '删除' }[action]
  setupConfirmation.value = { account, action, title: `确认${label}账号`, message: `确定${label}“${account.name}”（${account.email || serviceAccountPlanLabel(account.plan_type)}）？自动订阅资格会同步更新。${action === 'delete' ? '删除后需要重新授权才能添加。' : '订阅用量和原有效期保持不变。'}` }
}
async function confirmAccountAction() {
  const pending = setupConfirmation.value
  if (!pending || setupBusy.value) return
  setupConfirmation.value = null
  setupBusy.value = true
  try {
    if (pending.action === 'delete') await deleteServiceAccount(pending.account.id)
    else await setServiceAccountPaused(pending.account.id, pending.action === 'pause')
    await loadSetup()
    app.showSuccess('账号及订阅已更新')
  } catch (error) { reportError(error) } finally { setupBusy.value = false }
}

const redirectURI = computed(() => `${window.location.origin}/onboarding`)
const importURL = computed(() => {
  if (!selectedKey.value) return ''
  return buildCcSwitchImportDeeplink({
    baseUrl: buildGatewayUrl(''),
    clientType: 'gemini',
    providerName: 'Sub2API Codex',
    apiKey: selectedKey.value.key,
    usageScript: CC_SWITCH_USAGE_SCRIPT,
    platform: 'openai',
  })
})

async function loadSetup() {
  setupLoading.value = true
  try {
    setupOverview.value = await getServiceCenterOverview()
    keyGroups.value = (await userGroupsAPI.getAvailable()).filter(group => group.platform === 'openai' && group.status === 'active')
    if (!keyGroups.value.some(group => group.id === keyGroupID.value)) {
      keyGroupID.value = (keyGroups.value.find(group => group.subscription_type === 'subscription') || keyGroups.value[0])?.id
    }
    keyLoadError.value = ''
    try {
      const keys: ApiKey[] = []
      for (let page = 1; ; page++) {
        const batch = await keysAPI.list(page, 100)
        keys.push(...batch.items)
        if (!batch.items.length || keys.length >= batch.total) break
      }
      existingKeys.value = keys.filter(key => key.group?.platform === 'openai' || keyGroups.value.some(group => group.id === key.group_id))
      if (!selectedKey.value) selectedKeyID.value = existingKeys.value.find(key => !serviceKeyUnavailableReason(key, keyGroups.value))?.id
    } catch {
      existingKeys.value = []
      keyLoadError.value = '加载已有 API Key 失败，请重试后继续。'
    }
  } catch (error) { reportError(error) } finally {
    setupLoading.value = false
  }
}

async function startOpenAI() {
  setupBusy.value = true
  const popup = window.open('about:blank', '_blank')
  try {
    oauthStart.value = await startOpenAIOnboarding(redirectURI.value)
    oauthSessionID.value = oauthStart.value.session_id
    if (popup) { popup.opener = null; popup.location.href = oauthStart.value.auth_url }
  } catch (error) { popup?.close(); reportError(error) } finally {
    setupBusy.value = false
  }
}

async function completeOpenAI() {
  setupBusy.value = true
  try {
    const parsed = new URL(callbackURL.value.trim())
    if (!parsed.searchParams.get('code') || !parsed.searchParams.get('state')) throw new TypeError('invalid callback')
    await completeOpenAIOnboarding({
      session_id: oauthSessionID.value,
      code: parsed.searchParams.get('code') || '',
      state: parsed.searchParams.get('state') || '',
      onboarding_state: oauthStart.value?.onboarding_state || '',
      redirect_uri: oauthStart.value?.redirect_uri || redirectURI.value,
    })
    oauthStart.value = null
    callbackURL.value = ''
    await loadSetup()
  } catch (error) { reportError(error) } finally {
    setupBusy.value = false
  }
}

async function createKey() {
  if (!keyGroupID.value || !setupOverview.value?.ready_for_key || setupBusy.value) return
  setupBusy.value = true
  try {
    const key = await keysAPI.create(keyName.value.trim(), keyGroupID.value)
    createdKey.value = key.key
    selectedKeyID.value = key.id
    await loadSetup()
    showKeyForm.value = false
  } catch (error) { reportError(error) } finally {
    setupBusy.value = false
  }
}

const detailTime = (value?: string) => value ? new Date(value).toLocaleString() : '暂无'
const setupDetails = computed(() => setupDetail.value ? [
  { label: '运行状态', value: serviceAccountStatusLabel(setupDetail.value) },
  { label: '调度状态', value: setupDetail.value.schedulable ? '允许调度' : '已由管理员停用' },
  { label: '并发数', value: setupDetail.value.concurrency },
  { label: '订阅分组', value: setupDetail.value.groups.join('、') || '暂未分配' },
  { label: '添加时间', value: detailTime(setupDetail.value.created_at) },
  { label: '更新时间', value: detailTime(setupDetail.value.updated_at) },
  { label: '最近使用', value: detailTime(setupDetail.value.last_used_at) },
  { label: '账号有效期', value: detailTime(setupDetail.value.expires_at) },
  { label: 'OAuth 令牌到期', value: detailTime(setupDetail.value.auth_expires_at) },
  { label: '上游限流恢复', value: detailTime(setupDetail.value.rate_limit_reset_at) },
  { label: '临时暂停截止', value: detailTime(setupDetail.value.blocked_until) },
] : [])
const setupWindows = computed(() => [
  { label: '上游五小时窗口', value: setupDetail.value?.usage.five_hour_used_percent, reset: setupDetail.value?.usage.five_hour_reset_at },
  { label: '上游七天窗口', value: setupDetail.value?.usage.seven_day_used_percent, reset: setupDetail.value?.usage.seven_day_reset_at },
])
const ranking = ref<WeeklyUsageRanking | null>(null)
const rankingLoading = ref(false)
const rankingError = ref(false)
const rankingColumns = [{ key: 'username', label: '用户名称' }, { key: 'group_name', label: '分组' }, { key: 'weekly_usage_usd', label: '已用额度' }]
const loadRanking = async (page: number) => { if (rankingLoading.value) return; rankingLoading.value = true; rankingError.value = false; try { ranking.value = await getWeeklyUsageRanking(page) } catch { rankingError.value = true } finally { rankingLoading.value = false } }
function openRanking() { if (tab.value !== 'ranking') { tab.value = 'ranking'; void loadRanking(1) } }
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
    { label: pressure.burn_measured ? '每小时消耗（实测）' : '每小时消耗（推估）', value: capacity(pressure.burn_rate_per_hour) },
    { label: '未来五小时需求估计', value: capacity(pressure.projected_demand) },
    { label: '下一小时恢复容量', value: capacity(pressure.capacity_recovering_next_hour) },
    { label: '计入 / 暂时无法使用 / 排除账号', value: `${pressure.account_count} / ${pressure.blocked_account_count ?? 0} / ${pressure.excluded_account_count}` },
    { label: '最近窗口恢复时间', value: pressure.next_reset_at ? formatTime(pressure.next_reset_at) : '-' },
    { label: '号池塞爆', value: available ? (pressure.saturated ? `是（近 10 分钟 ${pressure.exhaustion_events ?? 0} 笔没有可用账号）` : '否') : '-' },
    { label: '保留给轻度用户', value: available ? (pressure.reserve_active ? `是（号池剩余不到 10%，5 小时用量超过周额度 ${formatPercent((pressure.reserve_usage_share ?? 0) * 100)} 的用户暂停）` : '否') : '-' },
    { label: '号池每五小时可提供额度', value: available && pressure.capacity_usd !== undefined ? `$${pressure.capacity_usd.toFixed(2)}（每个账号窗口约 $${(pressure.usd_per_capacity_unit ?? 0).toFixed(2)}）` : '-' },
    { label: '尖峰时个人五小时上限', value: available ? (pressure.limit_ratio ? `周额度的 ${formatPercent(pressure.limit_ratio * 100)}` : '周额度的 15%') : '-' },
  ]
})
let timer: ReturnType<typeof setInterval> | undefined

const stateLabel = computed(() => t(`dynamic5h.${status.value?.state === 'peak' ? 'peak' : 'normal'}`))
const stateClass = computed(() => status.value?.state === 'peak' ? 'bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300' : 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300')
const warningClass = computed(() => ({ limited: 'text-red-600', borrowed: 'text-amber-600', warning: 'text-amber-500', normal: 'text-emerald-600' }[status.value?.warning_level || 'normal']))
const formatTime = (value?: string) => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : t('dynamic5h.now')
const load = async () => { if (loading.value) return; loading.value = true; try { status.value = await getDynamic5hPressure() } catch { app.showError('加载服务状态失败') } finally { loading.value = false } }
const refreshingCenter = computed(() => tab.value === 'setup' ? setupLoading.value || setupBusy.value : loading.value)
function refreshCenter() {
  if (refreshingCenter.value) return
  if (tab.value === 'setup') void loadSetup()
  else { void load(); void loadPressureHistory(); void loadPoolHistory() }
}

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend, Filler)

// 压力历史：默认最近 24 小时；自选日期时从开始日 0 点到结束日 24 点（未来部分由后端截掉）。
const HOUR_MS = 3_600_000
const localDate = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const historyPreset = ref<string | null>('last24Hours')
const historyStartDate = ref(localDate(new Date(Date.now() - 24 * HOUR_MS)))
const historyEndDate = ref(localDate(new Date()))
const pressureHistory = ref<Dynamic5hPressureHistory | null>(null)
const historyLoading = ref(false)

function historyRange(preset = historyPreset.value, startDate = historyStartDate.value, endDate = historyEndDate.value): { start: Date; end: Date } {
  if (preset === 'last24Hours') {
    const end = new Date()
    return { start: new Date(end.getTime() - 24 * HOUR_MS), end }
  }
  const start = new Date(`${startDate}T00:00:00`)
  const end = new Date(`${endDate}T00:00:00`)
  end.setDate(end.getDate() + 1)
  return { start, end }
}

// 号池用量历史：和压力历史同一个 API，但有自己的时间范围。
const poolHistoryPreset = ref<string | null>('last24Hours')
const poolHistoryStartDate = ref(localDate(new Date(Date.now() - 24 * HOUR_MS)))
const poolHistoryEndDate = ref(localDate(new Date()))
const poolHistory = ref<Dynamic5hPressureHistory | null>(null)
const poolHistoryLoading = ref(false)

async function loadPoolHistory() {
  poolHistoryLoading.value = true
  try {
    const { start, end } = historyRange(poolHistoryPreset.value, poolHistoryStartDate.value, poolHistoryEndDate.value)
    poolHistory.value = await getDynamic5hPressureHistory(start.toISOString(), end.toISOString())
  } catch {
    poolHistory.value = null
  } finally {
    poolHistoryLoading.value = false
  }
}

function onPoolHistoryRangeChange(range: { startDate: string; endDate: string; preset: string | null }) {
  poolHistoryPreset.value = range.preset
  poolHistoryStartDate.value = range.startDate
  poolHistoryEndDate.value = range.endDate
  void loadPoolHistory()
}

async function loadPressureHistory() {
  historyLoading.value = true
  try {
    const { start, end } = historyRange()
    pressureHistory.value = await getDynamic5hPressureHistory(start.toISOString(), end.toISOString())
  } catch {
    pressureHistory.value = null
  } finally {
    historyLoading.value = false
  }
}

function onHistoryRangeChange(range: { startDate: string; endDate: string; preset: string | null }) {
  historyPreset.value = range.preset
  historyStartDate.value = range.startDate
  historyEndDate.value = range.endDate
  void loadPressureHistory()
}

const historyLabel = (value: string, history: Dynamic5hPressureHistory) => {
  const d = new Date(value)
  const pad = (n: number) => String(n).padStart(2, '0')
  const day = `${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
  if (history.bucket_seconds >= 86400) return day
  const time = `${pad(d.getHours())}:${pad(d.getMinutes())}`
  const spanMs = new Date(history.end).getTime() - new Date(history.start).getTime()
  return spanMs > 24 * HOUR_MS ? `${day} ${time}` : time
}

// 图表颜色优先取面板主题的 --design-* token，未启用自定义主题时退回 Tailwind 色；切换深浅色时重新取色。
const chartThemeVersion = ref(0)
let chartThemeObserver: MutationObserver | null = null
function chartThemeColors() {
  void chartThemeVersion.value
  const root = document.documentElement
  const dark = root.classList.contains('dark')
  const style = getComputedStyle(root)
  const token = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback
  return {
    accent: token('--design-accent', '#3b82f6'),
    faint: token('--design-faint', '#9ca3af'),
    text: token('--design-muted', dark ? '#e5e7eb' : '#374151'),
    grid: token('--design-line', dark ? '#374151' : '#e5e7eb'),
  }
}
// 只有 #rrggbb 能直接加上透明度；其他写法（rgb()、具名色）改用固定的淡色底。
const translucent = (color: string) => /^#[0-9a-f]{6}$/i.test(color) ? `${color}22` : 'rgba(148, 163, 184, 0.13)'

const historyChartData = computed(() => {
  const history = pressureHistory.value
  if (!history?.points?.length) return null
  const colors = chartThemeColors()
  const percent = (value: number) => Math.round(value * 10000) / 100
  const points = history.points
  const line = (label: string, data: number[], color: string, extra: Record<string, unknown> = {}) => ({
    label, data, borderColor: color, backgroundColor: translucent(color), borderWidth: 2, pointRadius: 0, pointHoverRadius: 4, tension: 0.3, ...extra,
  })
  return {
    labels: points.map((point) => historyLabel(point.at, history)),
    datasets: [
      line('平滑压力值', points.map((point) => percent(point.pressure)), colors.accent, { fill: true }),
      line('区间最高', points.map((point) => percent(point.max_pressure)), '#f59e0b', { borderWidth: 1 }),
      line('即时压力值', points.map((point) => percent(point.raw_pressure)), colors.faint, { borderWidth: 1 }),
      line('进入尖峰门槛', points.map(() => percent(history.peak_threshold)), '#ef4444', { borderDash: [6, 4], borderWidth: 1, tension: 0 }),
      line('退出尖峰门槛', points.map(() => percent(history.normal_threshold)), '#10b981', { borderDash: [6, 4], borderWidth: 1, tension: 0 }),
    ],
  }
})

const poolHistoryChartData = computed(() => {
  const history = poolHistory.value
  const points = history?.points ?? []
  if (!history || !points.some((point) => point.five_hour_used_percent != null || point.seven_day_used_percent != null)) return null
  const colors = chartThemeColors()
  const round = (value: number | null | undefined) => value == null ? null : Math.round(value * 100) / 100
  const line = (label: string, data: Array<number | null>, color: string, extra: Record<string, unknown> = {}) => ({
    label, data, borderColor: color, backgroundColor: translucent(color), borderWidth: 2, pointRadius: 0, pointHoverRadius: 4, tension: 0.3, spanGaps: true, ...extra,
  })
  return {
    labels: points.map((point) => historyLabel(point.at, history)),
    datasets: [
      line('5 小时平均用量', points.map((point) => round(point.five_hour_used_percent)), colors.accent, { fill: true }),
      line('7 天平均用量', points.map((point) => round(point.seven_day_used_percent)), '#f59e0b'),
    ],
  }
})

const poolHistoryChartOptions = computed(() => {
  const options = historyChartOptions.value
  return { ...options, scales: { ...options.scales, y: { ...options.scales.y, max: 100 } } }
})

const historyChartOptions = computed(() => {
  const { text, grid } = chartThemeColors()
  return {
    responsive: true,
    maintainAspectRatio: false,
    interaction: { intersect: false, mode: 'index' as const },
    plugins: {
      legend: { position: 'top' as const, labels: { color: text, usePointStyle: true, pointStyle: 'circle', padding: 15, font: { size: 11 } } },
      tooltip: { callbacks: { label: (context: any) => `${context.dataset.label}: ${Number(context.raw).toFixed(1)}%` } },
    },
    scales: {
      x: { grid: { color: grid }, ticks: { color: text, font: { size: 10 }, maxTicksLimit: 12 } },
      y: { beginAtZero: true, grid: { color: grid }, ticks: { color: text, font: { size: 10 }, callback: (value: string | number) => `${value}%` } },
    },
  }
})

onMounted(() => {
  void load(); void loadSetup(); void loadPressureHistory(); void loadPoolHistory(); if (tab.value === 'ranking') void loadRanking(1); timer = setInterval(() => void load(), 30_000)
  chartThemeObserver = new MutationObserver(() => { chartThemeVersion.value++ })
  chartThemeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'style'] })
})
onBeforeUnmount(() => { if (timer) clearInterval(timer); chartThemeObserver?.disconnect() })
</script>
