<template>
  <AppLayout>
    <div class="space-y-6" data-panel="service-management">
      <header class="card flex flex-wrap items-center justify-between gap-4 p-6">
        <div>
          <h1 class="text-2xl font-bold text-gray-900 dark:text-white">{{ t('serviceCenter.adminTitle') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('serviceCenter.description') }}</p>
        </div>
        <button type="button" class="flex h-8 w-8 items-center justify-center rounded-lg bg-gray-100 text-gray-500 transition-colors hover:bg-gray-200 dark:bg-dark-700 dark:text-gray-400 dark:hover:bg-dark-600" :disabled="refreshingCurrent" :title="t('common.refresh')" :aria-label="t('common.refresh')" @click="refreshCurrent">
          <Icon name="refresh" size="sm" :stroke-width="2" :class="{ 'animate-spin': refreshingCurrent }" />
        </button>
      </header>
      <div class="flex flex-wrap gap-2 rounded-xl border border-gray-200 bg-white p-2 dark:border-dark-700 dark:bg-dark-800" role="tablist" :aria-label="t('serviceCenter.adminTitle')">
        <button role="tab" :aria-selected="tab === 'usage'" :class="tab === 'usage' ? 'btn btn-primary' : 'btn btn-ghost'" @click="tab = 'usage'">{{ t('dynamic5h.title') }}</button>
        <button v-for="panel in setupTabs" :key="panel.value" role="tab" :aria-selected="tab === panel.value" :class="tab === panel.value ? 'btn btn-primary' : 'btn btn-ghost'" @click="tab = panel.value">{{ panel.label }}</button>
        <button role="tab" :aria-selected="tab === 'subscriptions'" :class="tab === 'subscriptions' ? 'btn btn-primary' : 'btn btn-ghost'" @click="tab = 'subscriptions'">{{ t('serviceCenter.subscriptions.tab') }}</button>
        <button role="tab" :aria-selected="tab === 'appearance'" :class="tab === 'appearance' ? 'btn btn-primary' : 'btn btn-ghost'" @click="tab = 'appearance'">{{ t('serviceCenter.appearance.tab') }}</button>
      </div>
      <div v-show="tab === 'usage'" class="space-y-8" role="tabpanel">
      <div v-if="loading && !overview" class="flex justify-center py-16"><LoadingSpinner /></div>
      <div v-else-if="overview" class="space-y-8">
        <section class="card">
          <div class="border-b border-gray-100 p-6 dark:border-dark-700">
            <h2 class="font-semibold">尖峰压力门槛</h2>
            <p class="mt-2 text-sm text-gray-500">管理员可调整进入尖峰与离开尖峰的压力百分比。离开门槛必须小于或等于进入门槛。</p>
          </div>
          <form class="grid gap-4 p-6 sm:grid-cols-[1fr_1fr_auto] sm:items-end" @submit.prevent="savePressureConfig">
            <label class="block text-sm text-gray-600 dark:text-gray-300">
              <span class="mb-2 block">进入尖峰门槛 (%)</span>
              <input v-model.number="pressureConfig.peak" type="number" min="0.1" step="0.1" class="input w-full" required />
            </label>
            <label class="block text-sm text-gray-600 dark:text-gray-300">
              <span class="mb-2 block">离开尖峰门槛 (%)</span>
              <input v-model.number="pressureConfig.normal" type="number" min="0.1" step="0.1" class="input w-full" required />
            </label>
            <button class="btn btn-primary" type="submit" :disabled="configSaving">{{ configSaving ? '保存中…' : '保存门槛' }}</button>
          </form>
        </section>
        <div v-if="!overview.pool.enabled" class="rounded-lg border border-gray-200 bg-white p-5 text-sm text-gray-600 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-300">{{ t('admin.pressure5hPage.disabled') }}</div>
        <div v-else class="space-y-8">
          <section class="grid grid-cols-2 gap-3 sm:gap-5 xl:grid-cols-4">
            <div v-for="metric in metrics" :key="metric.label" class="min-w-0 rounded-lg border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800 sm:p-5">
              <p class="text-xs text-gray-500 dark:text-gray-400">{{ metric.label }}</p>
              <p :class="metric.compact ? 'text-base sm:text-lg' : 'text-xl sm:text-2xl'" class="mt-2 break-words font-bold text-gray-900 dark:text-white">{{ metric.value }}</p>
            </div>
          </section>

          <section class="card">
            <div class="border-b border-gray-100 p-6 dark:border-dark-700"><h2 class="font-semibold">{{ t('admin.pressure5hPage.users') }}</h2><p class="mt-2 text-sm text-gray-500">五小时额度为有效订阅七天美元额度的 15%。非尖峰不额外限流。</p></div>
            <!-- 手机版 DataTable 会改成带框卡片，卡片外层没有内距时要补上，避免和外框重叠。 -->
            <div class="p-4 md:p-0"><DataTable :columns="columns" :data="overview.users" row-key="user_id" :actions-count="2">
              <template #cell-email="{ row }"><p class="whitespace-nowrap font-medium">{{ row.email || '已删除用户' }}</p><span class="mt-1 inline-block text-xs text-gray-500">{{ t(`admin.pressure5hPage.${row.active ? 'active' : 'inactive'}`) }}</span></template>
              <template #cell-usage="{ row }"><div class="w-64 max-w-full"><div role="progressbar" :aria-label="t('admin.pressure5hPage.usage')" aria-valuemin="0" aria-valuemax="100" :aria-valuenow="Math.min(Math.max(row.usage_percent, 0), 100)" :aria-valuetext="`${row.usage_percent.toFixed(1)}%`"><UsageProgressBar label="5h" :utilization="row.usage_percent" color="emerald" label-width="auto" size="large" /></div><p class="mt-2 text-sm text-gray-500">{{ money(row.usage_usd) }} / {{ money(row.limit_usd) }}</p></div></template>
              <template #cell-remaining_percent="{ value }">{{ value.toFixed(1) }}%</template>
              <template #cell-recover_at="{ value }"><span class="whitespace-nowrap">{{ formatTime(value) }}</span></template>
              <template #cell-actions="{ row }"><div class="flex flex-wrap gap-2"><button class="btn btn-secondary btn-sm" :disabled="saving" :aria-pressed="row.exempt" @click="askAction(row, 'exempt')">{{ row.exempt ? '取消豁免' : '豁免限流' }}</button><button class="btn btn-secondary btn-sm" :disabled="saving" @click="askAction(row, 'reset')">重置用量</button></div></template>
            </DataTable></div>
          </section>


          <details class="overflow-hidden rounded-lg border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
            <summary class="cursor-pointer list-none px-6 py-5 font-semibold text-gray-900 dark:text-white">{{ t('admin.pressure5hPage.audit') }}</summary>
            <div v-if="overview.audit_logs.length === 0" class="p-6 text-sm text-gray-500">{{ t('admin.pressure5hPage.noAudit') }}</div>
            <div v-else class="divide-y divide-gray-100 dark:divide-dark-700"><div v-for="log in overview.audit_logs" :key="log.id" class="grid gap-3 px-6 py-4 text-sm md:grid-cols-[170px_1fr_2fr]"><span>{{ formatTime(log.created_at) }}</span><span>{{ log.actor_email || '系统' }}</span><span>{{ t(`admin.pressure5hPage.auditActions.${log.action}`) }} · {{ log.user_email || '已删除用户' }}<small class="mt-1 block text-gray-400">{{ auditChange(log) }}</small></span></div></div>
          </details>
        </div>
      </div>
      </div>
      <div v-show="isSetupTab" role="tabpanel" data-panel-section="setup">
  <div class="space-y-8">
    <section v-show="tab === 'accounts'" class="card overflow-visible">
      <div class="flex flex-wrap items-center justify-between gap-4 border-b border-gray-100 p-6 dark:border-dark-700">
        <div><h2 class="text-lg font-semibold">用户与账号</h2><p class="mt-1 text-sm text-gray-500">所有账号统一由号池调度，所属关系仅用于服务中心管理。</p></div>
        <button class="btn btn-secondary" :disabled="managementLoading" @click="managementLoad">刷新</button>
      </div>
      <div class="p-6"><input v-model="managementSearch" class="input w-full sm:max-w-md" aria-label="搜索用户或账号" placeholder="搜索用户邮箱、Discord 或 GPT 账号名称" /></div>
      <div class="p-4 md:p-0"><DataTable :columns="managementUserColumns" :data="managementFilteredUsers" :loading="managementLoading" row-key="user_id" :actions-count="2">
        <template #cell-email="{ row }"><p class="font-medium">{{ row.email }}</p><p class="mt-1 text-xs text-gray-500">{{ row.username || '未设置用户名' }}</p></template>
        <template #cell-discord="{ row }">{{ row.discord?.discord_username || '未绑定' }}</template>
        <template #cell-accounts="{ row }"><div v-if="row.accounts.length" class="space-y-3"><div v-for="account in row.accounts" :key="account.id" class="flex flex-wrap items-center gap-3"><button class="text-left text-primary-600 hover:underline" @click="managementDetail = account"><span class="block">{{ account.name }}</span><span class="mt-1 block text-xs text-gray-500">{{ account.email || '未提供邮箱' }} · {{ serviceAccountPlanLabel(account.plan_type) }}</span></button><button class="btn btn-secondary btn-sm" :disabled="managementBusy" :aria-label="`解绑 ${row.email} 的 ${account.name}`" @click="managementAskUnbind(row, account)">解绑</button></div></div><span v-else class="text-gray-400">暂无账号</span></template>
        <template #cell-account_units="{ row }"><p class="whitespace-nowrap">{{ row.account_units }} 个 Plus 等值</p><p class="mt-1 text-xs text-gray-500">{{ managementAssignedGroupName(row.account_units) }}</p></template>
        <template #cell-subscriptions="{ row }"><div v-if="row.subscriptions?.length" class="space-y-1"><p v-for="subscription in row.subscriptions" :key="`${subscription.group_name}-${subscription.expires_at}`">{{ subscription.group_name }} · {{ subscription.status }} · {{ new Date(subscription.expires_at).toLocaleDateString() }}</p></div><span v-else class="text-gray-400">无自动订阅</span></template>
        <template #cell-actions="{ row }"><div class="flex flex-wrap gap-2"><button class="btn btn-secondary btn-sm" @click="managementOpenAssignment(row, 'account')">分配账号</button><button class="btn btn-secondary btn-sm" @click="managementOpenAssignment(row, 'discord')">绑定 Discord</button></div></template>
      </DataTable></div>
    </section>
    <section v-show="tab === 'discord' || tab === 'onboarding'" class="card p-6">
      <div class="mb-6 flex flex-wrap items-start justify-between gap-4"><div><h2 class="text-lg font-semibold">服务配置</h2><p class="mt-1 text-sm text-gray-500">配置 Discord、新手接入流程和自动订阅。保存后会重新核对账号资格。</p></div><button class="btn btn-primary" :disabled="managementBusy || managementLoading" @click="managementSave">{{ managementBusy ? '处理中…' : '保存配置' }}</button></div>
      <label v-show="tab === 'onboarding'" class="mb-6 flex items-center gap-3 text-sm"><input v-model="managementForm.enabled" type="checkbox" class="rounded" />启用新手引导</label>
      <div v-show="tab === 'discord'" class="grid gap-5 md:grid-cols-2">
        <label class="space-y-2 text-sm"><span>Discord Client ID</span><input v-model="managementForm.discord.client_id" class="input" /></label>
        <label class="space-y-2 text-sm"><span>Discord Client Secret</span><input v-model="managementForm.discord.client_secret" type="password" autocomplete="new-password" class="input" :placeholder="managementForm.discord.client_secret_configured ? '已配置，留空保持不变' : '请输入 Client Secret'" /></label>
        <label class="space-y-2 text-sm"><span>Discord Bot Token</span><input v-model="managementForm.discord.bot_token" type="password" autocomplete="new-password" class="input" :placeholder="managementForm.discord.bot_token_configured ? '已配置，留空保持不变' : '请输入 Bot Token'" /></label>
        <label class="space-y-2 text-sm"><span>Discord 服务器 ID</span><input v-model="managementForm.discord.guild_id" class="input" /></label>
        <label class="space-y-2 text-sm"><span>Discord 身份组 ID</span><input v-model="managementForm.discord.role_id" class="input" /></label>
        <label class="space-y-2 text-sm"><span>Discord 回调地址</span><input v-model="managementForm.discord.redirect_uri" class="input" placeholder="https://example.com/onboarding" /></label>
      </div>
      <div v-show="tab === 'onboarding'" class="mt-8 space-y-5">
        <div class="grid gap-5 md:grid-cols-2"><label class="space-y-2 text-sm"><span>OpenAI 回调地址</span><input v-model="managementForm.openai_redirect_uri" class="input" placeholder="留空使用默认 OAuth 流程" /></label><label class="space-y-2 text-sm"><span>CC Switch 下载地址</span><input v-model="managementForm.ccswitch_download_url" class="input" /></label></div>
        <h3 class="font-semibold">新账号调用规则</h3>
        <label class="block text-sm" for="service-account-template">指定模板账号</label>
        <div class="max-w-2xl"><Select id="service-account-template" v-model="managementForm.account_template_id" :options="managementTemplateOptions" searchable aria-label="指定模板账号" /></div>
        <p class="text-sm leading-6 text-gray-500">新接入的 OAuth 账号复制此模板的模型规则、分组、代理、并发、优先级及计费倍率。账号凭据、身份、用量和临时状态使用新账号自己的数据。修改模板不会覆盖已接入账号。</p>
        <p v-if="!managementForm.account_template_id" class="text-sm text-amber-600" role="alert">尚未指定模板，新用户暂时无法添加账号。</p>
        <p v-else-if="!managementTemplateOptions.some(option => option.value === managementForm.account_template_id)" class="text-sm text-amber-600" role="alert">之前指定的模板已不可用，请重新选择。</p>
      </div>
      <div v-show="tab === 'onboarding'">
      <div class="mb-5 mt-8"><h3 class="font-semibold">按账号数量分配订阅</h3><p class="mt-2 text-sm leading-6 text-gray-500">把所有有效账号换算成 Plus 等值，每人只匹配一个档位。1～4 个分别对应下表；5 个及以上使用最后一档。未配置的档位不自动分配订阅。</p></div>
      <p v-if="managementOverview?.config.subscription_rules_need_review" class="mb-5 rounded-lg bg-amber-50 p-4 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-200" role="alert">旧规则中存在同一数量对应多个不同订阅的情况，相关档位已留空。请按下面的账号数量重新选择并保存。</p>
      <div class="mb-5 rounded-lg bg-gray-50 p-4 text-sm leading-6 text-gray-600 dark:bg-dark-900 dark:text-gray-300">Plus、Business Standard = 1 个等值；Pro 5x、Business Premium = 5 个等值。普通 Business（team）按 Standard 识别；Pro 20x、Pro 50x 也使用 5 个及以上档位。</div>
      <DataTable :columns="managementTierColumns" :data="managementTiers" row-key="key">
        <template #cell-label="{ row }"><p class="whitespace-nowrap font-medium">{{ row.label }}</p><p class="mt-1 text-xs text-gray-500">{{ row.example }}</p></template>
        <template #cell-group="{ row }"><div class="min-w-64"><Select v-model="managementForm.subscription_rules[row.key]!.group_id" :options="managementGroupOptions" searchable :aria-label="`${row.label} 对应订阅`" /></div></template>
        <template #cell-validity="{ row }"><input v-model.number="managementForm.subscription_rules[row.key]!.validity_days" type="number" min="1" max="36500" class="input w-28" :aria-label="`${row.label} 订阅有效期（天）`" /></template>
      </DataTable>
      <p class="mt-5 text-sm leading-6 text-gray-500">例如 2 支 Plus 会获得“2 个 Plus 等值”这一行选择的订阅，不会叠加 1 个等值的订阅。暂停、删除或解绑账号后重新匹配档位；恢复原档位保留订阅原有效期及用量。手动购买的订阅不受影响。</p>
      </div>
    </section>
    <BaseDialog :show="!!managementAssignment" :title="managementAssignmentKind === 'account' ? '分配 GPT 账号' : '绑定现有 Discord 成员'" width="normal" @close="managementAssignment = null">
      <div class="space-y-5"><p class="rounded-lg bg-gray-50 p-4 text-sm dark:bg-dark-900">目标用户：<strong class="break-all">{{ managementAssignment?.email }}</strong></p>
        <template v-if="managementAssignmentKind === 'account'"><label class="mb-2 block text-sm">选择 GPT 账号</label><Select v-model="managementAccountID" :options="managementAccountOptions" searchable aria-label="选择 GPT 账号" placeholder="按账号名称或邮箱选择" /></template>
        <template v-else><p class="text-sm text-gray-500">搜索服务器里的昵称或 Discord 用户名。机器人需具有成员列表权限和授予身份组权限。</p><Select v-model="managementMemberID" :options="managementMemberOptions" remote :loading="managementMembersLoading" aria-label="选择 Discord 成员" placeholder="搜索 Discord 成员" @search="managementLoadMembers" /><p v-if="managementMemberError" role="alert" class="text-sm text-red-600">{{ managementMemberError }}</p></template>
      </div>
      <template #footer><button class="btn btn-secondary" @click="managementAssignment = null">取消</button><button class="btn btn-primary ml-3" :disabled="managementBusy || (managementAssignmentKind === 'account' ? !managementAccountID : !managementMemberID)" @click="managementAskAssignment">下一步</button></template>
    </BaseDialog>
    <BaseDialog :show="!!managementDetail" :title="managementDetail?.name || '账号详情'" width="normal" @close="managementDetail = null">
      <div v-if="managementDetail" class="space-y-6">
        <p class="break-all text-sm text-gray-500">{{ managementDetail.email || '未提供邮箱' }} · {{ serviceAccountPlanLabel(managementDetail.plan_type) }}</p>
        <dl class="grid grid-cols-1 gap-x-6 gap-y-5 text-sm sm:grid-cols-2"><div v-for="item in managementDetailItems" :key="item.label"><dt class="text-gray-500">{{ item.label }}</dt><dd class="mt-1 break-words font-medium">{{ item.value }}</dd></div></dl>
        <div v-for="window in managementDetailWindows" :key="window.label" class="space-y-2"><UsageProgressBar :label="window.label" :utilization="window.value || 0" :utilization-unknown="window.value === undefined" color="emerald" label-width="auto" size="large" /><p class="text-xs text-gray-500">{{ window.value === undefined ? '暂无上游用量数据' : `重置时间：${managementDetailTime(window.reset)}` }}</p></div>
      </div>
    </BaseDialog>
    <ConfirmDialog :show="!!managementConfirmation" :title="managementConfirmation?.title || ''" :message="managementConfirmation?.message || ''" :danger="managementConfirmation?.danger" @cancel="managementConfirmation = null" @confirm="managementConfirm" />
  </div>
      </div>

      <section v-if="tab === 'subscriptions'" role="tabpanel" class="space-y-6" data-panel-section="subscriptions">
        <div v-if="platformConflicts.length" data-test="platform-conflicts" class="rounded-lg border border-amber-300 bg-amber-50 p-4 text-sm text-amber-800 dark:border-amber-700 dark:bg-amber-900/20 dark:text-amber-300">
          <p class="font-medium">{{ t('admin.subscriptions.platformConflicts.title') }}</p>
          <p class="mt-1 text-xs">{{ t('admin.subscriptions.platformConflicts.hint') }}</p>
          <ul class="mt-2 list-disc pl-5"><li v-for="conflict in platformConflicts" :key="`${conflict.user_id}-${conflict.platform}`">{{ conflict.user_email || conflict.user_id }} · {{ conflict.platform }} · {{ conflict.subscriptions.map(sub => `#${sub.id}`).join(', ') }}</li></ul>
        </div>
        <div class="card overflow-visible">
          <div class="flex flex-wrap items-end justify-between gap-4 border-b border-gray-100 p-6 dark:border-dark-700">
            <div><h2 class="text-lg font-semibold">{{ t('serviceCenter.subscriptions.title') }}</h2><p class="mt-1 text-sm text-gray-500">{{ t('serviceCenter.subscriptions.description') }}</p></div>
            <div class="flex w-full flex-wrap items-center gap-3 sm:w-auto"><button type="button" class="btn btn-secondary" data-test="open-reset-schedule" @click="showResetScheduleDialog = true">{{ t('admin.subscriptions.resetSchedule.button') }}</button><button type="button" class="btn btn-secondary" data-test="open-reset-watch" @click="showResetWatchDialog = true">{{ t('admin.subscriptions.resetWatch.button') }}</button><button type="button" class="btn btn-secondary" data-test="open-telegram-forward" @click="openTelegramForward">{{ t('serviceCenter.telegramForward.button') }}</button><div class="w-full sm:w-72"><Select v-model="subscriptionUserId" :options="subscriptionUserOptions" remote clearable :loading="userSearching" :placeholder="t('serviceCenter.subscriptions.searchUser')" :aria-label="t('serviceCenter.subscriptions.searchUser')" @search="searchSubscriptionUsers" @update:model-value="changeSubscriptionUser" /></div></div>
          </div>
          <div class="p-4 md:p-0"><DataTable :columns="subscriptionColumns" :data="subscriptions" :loading="subscriptionsLoading" row-key="id" :actions-count="1">
            <template #cell-user="{ row }">{{ row.user?.email || `#${row.user_id}` }}</template>
            <template #cell-group="{ row }">{{ row.group?.name || `#${row.group_id}` }}</template>
            <template #cell-status="{ row }"><StatusBadge :status="row.status" :label="subscriptionStatusLabel(row.status)" /></template>
            <template #cell-actions="{ row }"><button v-if="row.status === 'active' || row.status === 'expired'" class="btn btn-secondary btn-sm" :data-test="`switch-group-${row.id}`" @click="openSwitchGroup(row)">{{ t('admin.subscriptions.switchGroup.action') }}</button></template>
          </DataTable></div>
          <Pagination v-if="subscriptionTotal > 0" :page="subscriptionPage" :page-size="subscriptionPageSize" :total="subscriptionTotal" :show-page-size-selector="false" @update:page="changeSubscriptionPage" />
        </div>
        <SubscriptionResetScheduleDialog :show="showResetScheduleDialog" @close="showResetScheduleDialog = false" />
        <CodexResetWatchDialog :show="showResetWatchDialog" @close="showResetWatchDialog = false" />
        <BaseDialog :show="showTelegramForward" :title="t('serviceCenter.telegramForward.title')" width="normal" @close="showTelegramForward = false">
          <form class="space-y-4" data-test="telegram-forward-form" @submit.prevent="saveTelegramForward">
            <p class="text-sm text-gray-500">{{ t('serviceCenter.telegramForward.hint') }}</p>
            <div class="flex items-center justify-between gap-3"><label for="telegram-forward-enabled" class="input-label">{{ t('serviceCenter.telegramForward.enabled') }}</label><Toggle id="telegram-forward-enabled" v-model="telegramForward.enabled" :aria-label="t('serviceCenter.telegramForward.enabled')" /></div>
            <Input id="telegram-forward-channels" v-model="telegramForwardChannels" :label="t('serviceCenter.telegramForward.channels')" :hint="t('serviceCenter.telegramForward.channelsHint')" />
            <Input id="telegram-forward-webhook" v-model="telegramForward.webhook_url" type="password" autocomplete="new-password" :label="t('serviceCenter.telegramForward.webhook')" :placeholder="telegramForwardHasWebhook ? t('serviceCenter.telegramForward.webhookSaved') : 'https://discord.com/api/webhooks/…'" />
            <label v-if="telegramForwardHasWebhook" class="flex items-center gap-2 text-sm"><input v-model="telegramForward.clear_webhook" type="checkbox" />{{ t('serviceCenter.telegramForward.clearWebhook') }}</label>
            <TextArea id="telegram-forward-message" v-model="telegramForward.message_content" :label="t('serviceCenter.telegramForward.messageContent')" :hint="t('serviceCenter.telegramForward.messageContentHint')" :rows="2" placeholder="<@&123456789012345678>" />
            <p v-if="telegramForwardError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ telegramForwardError }}</p>
            <ul v-if="telegramForwardStatus" class="space-y-1 text-xs text-gray-500"><li v-for="channel in telegramForwardSavedChannels" :key="channel"><span class="font-medium">@{{ channel }}</span><span v-if="telegramForwardStatus[channel]?.last_checked_at"> · {{ t('serviceCenter.telegramForward.lastChecked', { time: formatDateTimeToMinute(telegramForwardStatus[channel].last_checked_at!), id: telegramForwardStatus[channel].last_post_id }) }}</span><span v-if="telegramForwardStatus[channel]?.last_error" class="block break-words text-red-600">{{ telegramForwardStatus[channel].last_error }}</span></li></ul>
            <div class="flex justify-end"><button type="submit" class="btn btn-primary" :disabled="telegramForwardSaving || !telegramForwardLoaded">{{ t('serviceCenter.telegramForward.save') }}</button></div>
          </form>
        </BaseDialog>
        <BaseDialog :show="!!switchingSubscription" :title="t('admin.subscriptions.switchGroup.title')" width="narrow" @close="closeSwitchGroup">
          <form v-if="switchingSubscription" id="switch-group-form" class="space-y-4" @submit.prevent="submitSwitchGroup">
            <p class="text-sm text-gray-600 dark:text-gray-400">{{ t('admin.subscriptions.switchGroup.description') }} <strong>{{ switchingSubscription.user?.email || `#${switchingSubscription.user_id}` }}</strong></p>
            <label class="input-label block">{{ t('admin.subscriptions.switchGroup.target') }}</label>
            <Select v-model="switchGroupId" :options="switchGroupOptions" :placeholder="t('admin.subscriptions.switchGroup.selectTarget')" :aria-label="t('admin.subscriptions.switchGroup.target')" data-test="switch-group-select" />
            <div v-if="switchTargetGroup" class="rounded-lg bg-gray-50 p-4 text-sm dark:bg-dark-700">
              <p class="mb-1 text-gray-600 dark:text-gray-400">{{ t('admin.subscriptions.switchGroup.usageVsLimit') }}</p>
              <p v-for="window in switchUsageWindows" :key="window.key" :class="window.over ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-white'" :data-test="window.over ? 'switch-group-over-limit' : undefined">{{ t(`admin.subscriptions.switchGroup.${window.key}`) }}: ${{ window.used.toFixed(2) }} / {{ window.limit == null ? t('admin.subscriptions.switchGroup.unlimited') : `$${window.limit.toFixed(2)}` }}</p>
              <p class="mt-2 text-xs text-gray-500">{{ t('admin.subscriptions.switchGroup.keysHint') }}</p>
            </div>
            <Input v-model="switchNotes" :label="t('admin.subscriptions.switchGroup.notes')" />
          </form>
          <template #footer><button type="button" class="btn btn-secondary" @click="closeSwitchGroup">{{ t('common.cancel') }}</button><button type="submit" form="switch-group-form" class="btn btn-primary ml-3" :disabled="switching || !switchGroupId">{{ t('admin.subscriptions.switchGroup.confirm') }}</button></template>
        </BaseDialog>
      </section>

      <section v-if="tab === 'appearance'" role="tabpanel" class="card" data-panel-section="appearance">
        <div class="border-b border-gray-100 p-6 dark:border-dark-700"><h2 class="text-lg font-semibold">{{ t('serviceCenter.appearance.title') }}</h2><p class="mt-1 text-sm text-gray-500">{{ t('serviceCenter.appearance.description') }}</p></div>
        <div v-if="cssLoading" class="flex justify-center p-10"><LoadingSpinner /></div>
        <div v-else class="space-y-5 p-6">
          <div class="flex items-center justify-between gap-4"><div><p class="font-medium">{{ t('serviceCenter.appearance.enabled') }}</p><p class="mt-1 text-sm text-gray-500">{{ t('serviceCenter.appearance.enabledHint') }}</p></div><Toggle v-model="cssDraft.enabled" :aria-label="t('serviceCenter.appearance.enabled')" /></div>
          <div class="space-y-3">
            <div class="flex flex-wrap items-center justify-between gap-3"><div><h3 class="font-semibold">{{ t('serviceCenter.appearance.files') }}</h3><p class="mt-1 text-sm text-gray-500">{{ t('serviceCenter.appearance.orderHint') }}</p></div><button type="button" class="btn btn-secondary" :disabled="cssDraft.files.length >= 64" @click="addCssFile">{{ t('serviceCenter.appearance.addFile') }}</button></div>
            <p v-if="!cssDraft.files.length" class="rounded-lg bg-gray-50 p-4 text-sm text-gray-500 dark:bg-dark-700">{{ t('serviceCenter.appearance.noFiles') }}</p>
            <ol v-else class="space-y-2">
              <li v-for="(file, index) in cssDraft.files" :key="file.id" class="flex flex-wrap items-center gap-2 rounded-lg border border-gray-200 p-3 dark:border-dark-700" :class="selectedCssId === file.id ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20' : ''">
                <span class="w-8 text-sm text-gray-500">{{ index + 1 }}</span>
                <button type="button" class="min-w-32 flex-1 break-all text-left font-medium text-primary-600" :aria-pressed="selectedCssId === file.id" @click="selectedCssId = file.id">{{ file.name || t('serviceCenter.appearance.unnamed') }}</button>
                <Toggle v-model="file.enabled" :aria-label="`${t('serviceCenter.appearance.fileEnabled')}: ${file.name}`" />
                <button type="button" class="btn btn-secondary btn-sm" :disabled="index === 0" :aria-label="`${t('serviceCenter.appearance.moveUp')}: ${file.name}`" @click="moveCssFile(index, -1)">↑</button>
                <button type="button" class="btn btn-secondary btn-sm" :disabled="index === cssDraft.files.length - 1" :aria-label="`${t('serviceCenter.appearance.moveDown')}: ${file.name}`" @click="moveCssFile(index, 1)">↓</button>
                <button type="button" class="btn btn-danger btn-sm" :aria-label="`${t('serviceCenter.appearance.remove')}: ${file.name}`" @click="cssDeleting = file">{{ t('serviceCenter.appearance.remove') }}</button>
              </li>
            </ol>
          </div>
          <div v-if="selectedCssFile" class="space-y-4 border-t border-gray-100 pt-5 dark:border-dark-700">
            <Input id="panel-custom-css-name" v-model="selectedCssFile.name" :label="t('serviceCenter.appearance.fileName')" />
            <TextArea id="panel-custom-css-editor" v-model="selectedCssFile.css" class="[&_textarea]:font-mono [&_textarea]:text-xs [&_textarea]:leading-5" spellcheck="false" :label="t('serviceCenter.appearance.editor')" :rows="18" placeholder="/* CSS */" />
          </div>
          <p class="text-sm text-gray-500">{{ t('serviceCenter.appearance.limit') }}</p>
          <div class="flex flex-wrap gap-2">
            <button type="button" class="btn btn-secondary" @click="toggleCssPreview">{{ t(previewingCSS ? 'serviceCenter.appearance.stopPreview' : 'serviceCenter.appearance.preview') }}</button>
            <button type="button" class="btn btn-secondary" @click="cssFileInput?.click()">{{ t('serviceCenter.appearance.import') }}</button>
            <input ref="cssFileInput" type="file" accept=".css,text/css" multiple class="hidden" @change="importCss" />
            <button type="button" class="btn btn-secondary" :disabled="!selectedCssFile" @click="exportCss">{{ t('serviceCenter.appearance.export') }}</button>
            <button type="button" class="btn btn-primary ml-auto" :disabled="cssSaving || !cssLoaded" @click="saveCss">{{ t(cssSaving ? 'serviceCenter.appearance.saving' : 'serviceCenter.appearance.save') }}</button>
          </div>
          <p v-if="previewingCSS" role="status" class="rounded-lg bg-primary-50 p-3 text-sm text-primary-700 dark:bg-primary-900/20 dark:text-primary-300">{{ t('serviceCenter.appearance.previewHint') }}</p>
          <p class="rounded-lg bg-amber-50 p-4 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">{{ t('serviceCenter.appearance.recovery') }} <a :href="recoveryURL" class="break-all underline">{{ recoveryURL }}</a></p>
        </div>
        <ConfirmDialog :show="!!cssDeleting" :title="t('serviceCenter.appearance.remove')" :message="t('serviceCenter.appearance.removeConfirm', { name: cssDeleting?.name || '' })" danger @cancel="cssDeleting = null" @confirm="removeCssFile" />
      </section>
      <ConfirmDialog :show="!!confirmation" :title="confirmation?.title || ''" :message="confirmation?.message || ''" @cancel="confirmation = null" @confirm="confirmAction" />
      <ConfirmDialog :show="refreshConfirmation" :title="t('common.refresh')" :message="t('serviceCenter.unsavedRefresh')" danger @cancel="refreshConfirmation = false" @confirm="confirmRefresh" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import UsageProgressBar from '@/components/account/UsageProgressBar.vue'
import Icon from '@/components/icons/Icon.vue'
import DataTable from '@/components/common/DataTable.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import SubscriptionResetScheduleDialog from '@/components/admin/subscription/SubscriptionResetScheduleDialog.vue'
import CodexResetWatchDialog from '@/components/admin/subscription/CodexResetWatchDialog.vue'
import Input from '@/components/common/Input.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select from '@/components/common/Select.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import TextArea from '@/components/common/TextArea.vue'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores/app'
import { serviceAccountPlanLabel, serviceAccountStatusLabel } from '@/utils/serviceCenter'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { getDynamic5hPressureConfig, getDynamic5hPressureOverview, resetDynamic5hUser, setDynamic5hPressureConfig, setDynamic5hUserPolicy } from '@/api/admin/dashboard'
import { getPanelCustomCSS, updatePanelCustomCSS, type PanelCustomCSS, type PanelCustomCSSFile } from '@/api/admin/serviceCenter'
import { subscriptionsAPI, type SubscriptionPlatformConflict } from '@/api/admin/subscriptions'
import { getAll as getAllGroups } from '@/api/admin/groups'
import { searchUsers, type SimpleUser } from '@/api/admin/usage'
import { formatDateTimeToMinute } from '@/utils/format'
import { extractApiErrorMessage } from '@/utils/apiError'
import { previewPanelCustomCss, reloadPanelCustomCss, stopPanelCustomCssPreview } from '@/utils/panelCustomCss'
import type { AdminGroup, Dynamic5hAdminOverview, Dynamic5hAdminUserStatus, UserSubscription } from '@/types'
import { serviceCenterAPI, type ServiceCenterConfig } from '@/api/admin/serviceCenter'
import type { ServiceManagementOverview, ServiceManagementUser, OnboardingDiscordMember } from '@/api/admin/serviceCenterTypes'
import type { ServiceAccountSummary } from '@/api/serviceCenter'

const { t } = useI18n()
type SetupTab = 'accounts' | 'discord' | 'onboarding'
type Tab = 'usage' | SetupTab | 'subscriptions' | 'appearance'
const setupTabs: Array<{ value: SetupTab; label: string }> = [{ value: 'accounts', label: '用户与账号' }, { value: 'discord', label: 'Discord' }, { value: 'onboarding', label: '引导与订阅' }]
const route = useRoute()
const availableTabs: Tab[] = ['usage', 'accounts', 'discord', 'onboarding', 'subscriptions', 'appearance']
const showResetScheduleDialog = ref(false)
const showResetWatchDialog = ref(false)
const showTelegramForward = ref(false)
const telegramForward = reactive({ enabled: false, webhook_url: '', clear_webhook: false, message_content: '' })
const telegramForwardChannels = ref('')
const telegramForwardSavedChannels = ref<string[]>([])
const telegramForwardHasWebhook = ref(false)
const telegramForwardStatus = ref<Awaited<ReturnType<typeof subscriptionsAPI.getTelegramDiscordForward>>['status'] | null>(null)
const telegramForwardSaving = ref(false)
const telegramForwardLoaded = ref(false)
const telegramForwardError = ref('')
function applyTelegramForward(data: Awaited<ReturnType<typeof subscriptionsAPI.getTelegramDiscordForward>>) {
  Object.assign(telegramForward, { enabled: data.enabled, webhook_url: '', clear_webhook: false, message_content: data.message_content ?? '' })
  telegramForwardChannels.value = data.channels.join(', ')
  telegramForwardSavedChannels.value = data.channels
  telegramForwardHasWebhook.value = data.has_webhook
  telegramForwardStatus.value = data.status
}

async function openTelegramForward() {
  showTelegramForward.value = true
  telegramForwardLoaded.value = false
  telegramForwardError.value = ''
  try {
    applyTelegramForward(await subscriptionsAPI.getTelegramDiscordForward())
    telegramForwardLoaded.value = true
  } catch { telegramForwardError.value = t('serviceCenter.telegramForward.loadError') }
}

async function saveTelegramForward() {
  telegramForwardSaving.value = true
  telegramForwardError.value = ''
  try {
    const channels = telegramForwardChannels.value.split(/[\s,，]+/).map(item => item.trim()).filter(Boolean)
    applyTelegramForward(await subscriptionsAPI.updateTelegramDiscordForward({ ...telegramForward, channels }))
    app.showSuccess(t('serviceCenter.telegramForward.saved'))
  } catch (error) { telegramForwardError.value = extractApiErrorMessage(error, t('serviceCenter.telegramForward.saveError')) }
  finally { telegramForwardSaving.value = false }
}
const tab = ref<Tab>(availableTabs.includes(route.query.tab as Tab) ? route.query.tab as Tab : 'usage')
const isSetupTab = computed(() => setupTabs.some(panel => panel.value === tab.value))
const managementTiers = Array.from({ length: 5 }, (_, index) => ({ key: String(index + 1), label: index === 4 ? '5 个及以上 Plus 等值' : `${index + 1} 个 Plus 等值`, example: index === 4 ? '5 支 Plus / 1 支 Pro 5x / 1 支 Business Premium' : `${index + 1} 支 Plus 或 Business Standard` }))
const managementTierColumns = [{ key: 'label', label: '有效账号数量' }, { key: 'group', label: '对应订阅' }, { key: 'validity', label: '有效期（天）' }]
const managementOverview = ref<ServiceManagementOverview | null>(null)
const managementLoading = ref(false)
const managementBusy = ref(false)
const managementSearch = ref('')
const managementGroupOptions = ref<Array<{ value: number; label: string }>>([{ value: 0, label: '不自动分配订阅' }])
const managementEmptyRules = () => Object.fromEntries(managementTiers.map(tier => [tier.key, { group_id: 0, validity_days: 30 }]))
const managementForm = reactive<ServiceCenterConfig & { account_template_id: number; discord: ServiceCenterConfig['discord'] & { client_secret: string; bot_token: string } }>({ enabled: true, account_template_id: 0, discord: { client_id: '', client_secret: '', bot_token: '', client_secret_configured: false, bot_token_configured: false, guild_id: '', role_id: '', redirect_uri: '' }, subscription_rules: managementEmptyRules(), openai_redirect_uri: '', ccswitch_download_url: '' })
let managementSavedSnapshot = ''
const managementUserColumns = [{ key: 'email', label: '用户' }, { key: 'discord', label: 'Discord' }, { key: 'accounts', label: 'GPT 账号' }, { key: 'account_units', label: '有效贡献' }, { key: 'subscriptions', label: '自动订阅' }, { key: 'actions', label: '操作' }]
const managementFilteredUsers = computed(() => (managementOverview.value?.users || []).filter(user => `${user.email} ${user.username} ${user.discord?.discord_username || ''} ${user.accounts.map(account => `${account.name} ${account.email}`).join(' ')}`.toLowerCase().includes(managementSearch.value.toLowerCase())))
const managementDetail = ref<ServiceAccountSummary | null>(null)
const managementAssignment = ref<ServiceManagementUser | null>(null)
const managementAssignmentKind = ref<'account' | 'discord'>('account')
const managementAccountID = ref<number>(0)
const managementMemberID = ref('')
const managementMembers = ref<OnboardingDiscordMember[]>([])
const managementMembersLoading = ref(false)
const managementMemberError = ref('')
let managementMemberRequest = 0
const managementAccountOptions = computed(() => (managementOverview.value?.unassigned_accounts || []).map(account => ({ value: account.id, label: `${account.name} · ${account.email || serviceAccountPlanLabel(account.plan_type)}` })))
const managementTemplateOptions = computed(() => [{ value: 0, label: '暂不接入新账号' }, ...(managementOverview.value?.template_accounts || []).map(account => ({ value: account.id, label: `${account.name} · ${account.email || serviceAccountPlanLabel(account.plan_type)}` }))])
const managementMemberOptions = computed(() => managementMembers.value.map(member => ({ value: member.id, label: `${member.display_name} (@${member.username})${member.bound_email ? ` · 已绑定 ${member.bound_email}` : ''}`, disabled: !!member.bound_email && member.bound_email !== managementAssignment.value?.email })))
const managementConfirmation = ref<{ title: string; message: string; danger?: boolean; action: () => Promise<void> } | null>(null)
const managementErrorMessage = (error: unknown) => (error as { response?: { data?: { message?: string } } })?.response?.data?.message || '操作失败，请稍后重试'
async function managementLoad() {
  managementLoading.value = true
  try {
    const [data, groups] = await Promise.all([serviceCenterAPI.getOverview(), getAllGroups('openai')])
    managementOverview.value = data
    const rules = { ...managementEmptyRules(), ...structuredClone(data.config.subscription_rules) }
    Object.assign(managementForm, data.config, { account_template_id: data.config.account_template_id || 0, discord: { ...data.config.discord, client_secret: '', bot_token: '' }, subscription_rules: rules })
    managementSavedSnapshot = JSON.stringify(managementForm)
    managementGroupOptions.value = [{ value: 0, label: '不自动分配订阅' }, ...groups.filter(group => group.subscription_type === 'subscription' && group.status === 'active').map(group => ({ value: group.id, label: group.name }))]
  } catch (error) { app.showError(managementErrorMessage(error)) } finally { managementLoading.value = false }
}
async function managementPerform(action: () => Promise<unknown>) {
  if (managementBusy.value) return
  managementBusy.value = true
  try { await action(); app.showSuccess('操作成功'); await managementLoad() } catch (error) { app.showError(managementErrorMessage(error)) } finally { managementBusy.value = false }
}
function managementAssignedGroupName(units: number) {
  const rule = managementOverview.value?.config.subscription_rules[String(Math.min(5, units))]
  return managementGroupOptions.value.find(group => group.value === rule?.group_id)?.label || '未配置对应订阅'
}
function managementSave() {
  const payload = { ...managementForm, discord: { ...managementForm.discord }, subscription_rules: Object.fromEntries(Object.entries(managementForm.subscription_rules).map(([tier, rule]) => [tier, { ...rule }])) }
  const mapping = managementTiers.map(tier => `${tier.label}：${managementGroupOptions.value.find(group => group.value === managementForm.subscription_rules[tier.key]?.group_id)?.label || '不自动分配订阅'}`).join('；')
  const template = managementTemplateOptions.value.find(option => option.value === managementForm.account_template_id)?.label || '模板已不可用'
  managementConfirmation.value = { title: '确认保存服务配置', message: `新账号模板：${template}。${mapping}。保存后将重新匹配所有用户的自动订阅，手动订阅保持不变。`, action: async () => { await serviceCenterAPI.updateConfig(payload) } }
}
async function managementLoadMembers(query = '') {
  const request = ++managementMemberRequest
  managementMembersLoading.value = true
  managementMemberError.value = ''
  try { const result = await serviceCenterAPI.getDiscordMembers(query); if (request === managementMemberRequest) managementMembers.value = result } catch (error) { if (request === managementMemberRequest) managementMemberError.value = managementErrorMessage(error) } finally { if (request === managementMemberRequest) managementMembersLoading.value = false }
}
function managementOpenAssignment(user: ServiceManagementUser, kind: 'account' | 'discord') {
  managementAssignment.value = user
  managementAssignmentKind.value = kind
  managementAccountID.value = 0
  managementMemberID.value = ''
  if (kind === 'discord') void managementLoadMembers()
}
function managementAskAssignment() {
  const user = managementAssignment.value
  if (!user) return
  const account = managementOverview.value?.unassigned_accounts.find(account => account.id === managementAccountID.value)
  const member = managementMembers.value.find(member => member.id === managementMemberID.value)
  if (managementAssignmentKind.value === 'account' && account) {
    managementConfirmation.value = { title: '确认分配账号', message: `将 GPT 账号“${account.name}”（${account.email || serviceAccountPlanLabel(account.plan_type)}）绑定到 ${user.email}，并更新其订阅资格。`, action: async () => { await serviceCenterAPI.bindAccount(account.id, user.user_id); managementAssignment.value = null } }
  } else if (managementAssignmentKind.value === 'discord' && member) {
    managementConfirmation.value = { title: '确认绑定 Discord', message: `将 Discord 成员“${member.display_name}”（@${member.username}）绑定到 ${user.email}，并授予配置的身份组。`, action: async () => { await serviceCenterAPI.bindDiscordMember(user.user_id, member.id); managementAssignment.value = null } }
  }
}
function managementAskUnbind(user: ServiceManagementUser, account: ServiceAccountSummary) {
  managementConfirmation.value = { title: '确认解绑账号', message: `解除 ${user.email} 与 GPT 账号“${account.name}”的绑定。该用户的自动订阅资格将重新计算。`, danger: true, action: () => serviceCenterAPI.unbindAccount(account.id) }
}
async function managementConfirm() { const pending = managementConfirmation.value; if (!pending || managementBusy.value) return; managementConfirmation.value = null; await managementPerform(pending.action) }

const managementDetailTime = (value?: string) => value ? new Date(value).toLocaleString() : '暂无'
const managementDetailItems = computed(() => managementDetail.value ? [
  { label: '运行状态', value: serviceAccountStatusLabel(managementDetail.value) },
  { label: '调度状态', value: managementDetail.value.schedulable ? '允许调度' : '已由管理员停用' },
  { label: '并发数', value: managementDetail.value.concurrency },
  { label: '订阅分组', value: managementDetail.value.groups.join('、') || '暂未分配' },
  { label: '添加时间', value: managementDetailTime(managementDetail.value.created_at) },
  { label: '更新时间', value: managementDetailTime(managementDetail.value.updated_at) },
  { label: '最近使用', value: managementDetailTime(managementDetail.value.last_used_at) },
  { label: '账号有效期', value: managementDetailTime(managementDetail.value.expires_at) },
  { label: 'OAuth 令牌到期', value: managementDetailTime(managementDetail.value.auth_expires_at) },
  { label: '上游限流恢复', value: managementDetailTime(managementDetail.value.rate_limit_reset_at) },
  { label: '临时暂停截止', value: managementDetailTime(managementDetail.value.blocked_until) },
] : [])
const managementDetailWindows = computed(() => [
  { label: '上游五小时窗口', value: managementDetail.value?.usage.five_hour_used_percent, reset: managementDetail.value?.usage.five_hour_reset_at },
  { label: '上游七天窗口', value: managementDetail.value?.usage.seven_day_used_percent, reset: managementDetail.value?.usage.seven_day_reset_at },
])
const money = (value = 0) => `$${value.toFixed(2)}`
const overview = ref<Dynamic5hAdminOverview | null>(null)
const loading = ref(false)
const app = useAppStore()
const columns = [{ key: 'email', label: '用户邮箱' }, { key: 'usage', label: '五小时用量' }, { key: 'remaining_percent', label: '剩余' }, { key: 'recover_at', label: '恢复时间' }, { key: 'actions', label: '操作' }]
const confirmation = ref<{ user: Dynamic5hAdminUserStatus; action: 'exempt' | 'reset'; title: string; message: string } | null>(null)
const saving = ref(false)
const configSaving = ref(false)
const pressureConfig = ref({ peak: 100, normal: 90 })
const savedPressureConfig = ref({ peak: 100, normal: 90 })
const pressureConfigDirty = computed(() => pressureConfig.value.peak !== savedPressureConfig.value.peak || pressureConfig.value.normal !== savedPressureConfig.value.normal)
let timer: ReturnType<typeof setInterval> | undefined

const metrics = computed(() => overview.value ? [
  { label: t('admin.pressure5hPage.pressure'), value: `${(overview.value.pool.pressure * 100).toFixed(1)}% (${t(`admin.pressure5hPage.states.${overview.value.pool.state}`)})` },
  { label: t('admin.pressure5hPage.effectiveAccounts'), value: overview.value.pool.account_count },
  { label: t('admin.pressure5hPage.activeUsers'), value: overview.value.pool.active_user_count },
  { label: t('admin.pressure5hPage.enforcement'), value: t(`admin.pressure5hPage.${overview.value.pool.peak_active && overview.value.pool.data_available && !overview.value.pool.stale ? 'on' : 'off'}`) },
  { label: t('admin.pressure5hPage.recoveringNextHour'), value: overview.value.pool.capacity_recovering_next_hour.toFixed(2) },
  { label: t('admin.pressure5hPage.excludedAccounts'), value: overview.value.pool.excluded_account_count },
  { label: t('admin.pressure5hPage.nextReset'), value: formatTime(overview.value.pool.next_reset_at), compact: true },
  { label: t('admin.pressure5hPage.thresholds'), value: `${(overview.value.pool.peak_threshold * 100).toFixed(0)}% / ${(overview.value.pool.normal_threshold * 100).toFixed(0)}%` },
  { label: t('admin.pressure5hPage.saturated'), value: overview.value.pool.saturated ? t('admin.pressure5hPage.saturatedYes', { count: overview.value.pool.exhaustion_events ?? 0 }) : t('admin.pressure5hPage.saturatedNo') },
  { label: t('admin.pressure5hPage.reserve'), value: overview.value.pool.reserve_active ? t('admin.pressure5hPage.reserveYes', { share: ((overview.value.pool.reserve_usage_share ?? 0) * 100).toFixed(1) }) : t('admin.pressure5hPage.saturatedNo') },
  { label: t('admin.pressure5hPage.capacityUsd'), value: `$${(overview.value.pool.capacity_usd ?? 0).toFixed(2)} / $${(overview.value.pool.usd_per_capacity_unit ?? 0).toFixed(2)}` },
  { label: t('admin.pressure5hPage.limitRatio'), value: `${((overview.value.pool.limit_ratio || 0.15) * 100).toFixed(1)}%` },
] : [])

const knownSubscriptionStatuses = ['active', 'expired', 'suspended', 'revoked']
const subscriptionStatusLabel = (status: string) => knownSubscriptionStatuses.includes(status) ? t(`admin.subscriptions.status.${status}`) : status

const subscriptions = ref<UserSubscription[]>([])
const subscriptionGroups = ref<AdminGroup[]>([])
const platformConflicts = ref<SubscriptionPlatformConflict[]>([])
const subscriptionPage = ref(1)
const subscriptionPageSize = 20
const subscriptionTotal = ref(0)
const subscriptionUserId = ref<number | null>(null)
const subscriptionUsers = ref<SimpleUser[]>([])
const subscriptionsLoading = ref(false)
const userSearching = ref(false)
const switching = ref(false)
const switchingSubscription = ref<UserSubscription | null>(null)
const switchGroupId = ref<number | null>(null)
const switchNotes = ref('')
let subscriptionRequest = 0
let userSearchRequest = 0
const subscriptionColumns = [
  { key: 'user', label: t('serviceCenter.subscriptions.user') },
  { key: 'group', label: t('serviceCenter.subscriptions.group') },
  { key: 'status', label: t('serviceCenter.subscriptions.status') },
  { key: 'actions', label: t('serviceCenter.subscriptions.actions') }
]
const subscriptionUserOptions = computed(() => subscriptionUsers.value.map(user => ({ value: user.id, label: user.email })))
const switchGroupOptions = computed(() => {
  const sub = switchingSubscription.value
  if (!sub) return []
  const platform = sub.group?.platform ?? subscriptionGroups.value.find(group => group.id === sub.group_id)?.platform
  if (!platform) return []
  return subscriptionGroups.value.filter(group => group.id !== sub.group_id && group.platform === platform && group.subscription_type === 'subscription' && group.status === 'active').map(group => ({ value: group.id, label: group.name }))
})
const switchTargetGroup = computed(() => subscriptionGroups.value.find(group => group.id === switchGroupId.value))
const switchUsageWindows = computed(() => {
  const sub = switchingSubscription.value
  const target = switchTargetGroup.value
  if (!sub || !target) return []
  return [
    { key: 'daily', used: sub.daily_usage_usd ?? 0, limit: target.daily_limit_usd ?? null },
    { key: 'weekly', used: sub.weekly_usage_usd ?? 0, limit: target.weekly_limit_usd ?? null },
    { key: 'monthly', used: sub.monthly_usage_usd ?? 0, limit: target.monthly_limit_usd ?? null }
  ].map(window => ({ ...window, over: window.limit != null && window.limit > 0 && window.used > window.limit }))
})
async function loadSubscriptions() {
  const request = ++subscriptionRequest
  subscriptionsLoading.value = true
  try {
    const [result, groups, conflicts] = await Promise.all([
      subscriptionsAPI.list(subscriptionPage.value, subscriptionPageSize, { user_id: subscriptionUserId.value ?? undefined }),
      getAllGroups(), subscriptionsAPI.listPlatformConflicts().catch(() => [])
    ])
    if (request !== subscriptionRequest) return
    subscriptions.value = result.items
    subscriptionTotal.value = result.total
    subscriptionGroups.value = groups
    platformConflicts.value = conflicts ?? []
  } catch {
    if (request === subscriptionRequest) app.showError(t('admin.subscriptions.failedToLoad'))
  } finally {
    if (request === subscriptionRequest) subscriptionsLoading.value = false
  }
}
async function searchSubscriptionUsers(query: string) {
  const request = ++userSearchRequest
  if (!query.trim()) { subscriptionUsers.value = []; userSearching.value = false; return }
  userSearching.value = true
  try {
    const result = await searchUsers(query.trim())
    if (request === userSearchRequest) subscriptionUsers.value = result.filter(user => !user.deleted)
  } catch {
    if (request === userSearchRequest) app.showError(t('serviceCenter.subscriptions.searchError'))
  } finally {
    if (request === userSearchRequest) userSearching.value = false
  }
}
function changeSubscriptionUser() { subscriptionPage.value = 1; void loadSubscriptions() }
function changeSubscriptionPage(page: number) { subscriptionPage.value = page; void loadSubscriptions() }
function openSwitchGroup(subscription: UserSubscription) {
  switchingSubscription.value = subscription
  switchGroupId.value = switchGroupOptions.value.length === 1 ? Number(switchGroupOptions.value[0].value) : null
  switchNotes.value = ''
}
function closeSwitchGroup() { if (!switching.value) switchingSubscription.value = null }
async function submitSwitchGroup() {
  if (!switchingSubscription.value || !switchGroupId.value || switching.value) return
  switching.value = true
  try {
    const result = await subscriptionsAPI.switchGroup(switchingSubscription.value.id, switchGroupId.value, switchNotes.value)
    app.showSuccess(t('admin.subscriptions.switchGroup.success', { count: result.moved_api_keys }))
    switchingSubscription.value = null
    await loadSubscriptions()
  } catch (error) {
    app.showError((error as { message?: string })?.message || t('admin.subscriptions.switchGroup.failed'))
  } finally { switching.value = false }
}

const cssDraft = ref<PanelCustomCSS>({ enabled: false, files: [] })
let cssSavedSnapshot = ''
const selectedCssId = ref('')
const selectedCssFile = computed(() => cssDraft.value.files.find(file => file.id === selectedCssId.value))
const cssDeleting = ref<PanelCustomCSSFile | null>(null)
const cssLoaded = ref(false)
const cssLoading = ref(false)
const cssSaving = ref(false)
const previewingCSS = ref(false)
const cssFileInput = ref<HTMLInputElement | null>(null)
const recoveryURL = `${window.location.origin}${window.location.pathname}?tab=appearance&disable_custom_css=1`
async function loadCss() {
  cssLoading.value = true
  try { cssDraft.value = await getPanelCustomCSS(); selectedCssId.value = cssDraft.value.files[0]?.id || ''; cssSavedSnapshot = JSON.stringify(cssDraft.value); cssLoaded.value = true }
  catch { app.showError(t('serviceCenter.appearance.loadError')) }
  finally { cssLoading.value = false }
}
function toggleCssPreview() {
  previewingCSS.value = !previewingCSS.value
  if (previewingCSS.value) previewPanelCustomCss(cssDraft.value.files.filter(file => file.enabled).map(file => file.css))
  else stopPanelCustomCssPreview()
}
watch(() => cssDraft.value.files, files => { if (previewingCSS.value) previewPanelCustomCss(files.filter(file => file.enabled).map(file => file.css)) }, { deep: true })
function createCssFile(name: string, css = ''): PanelCustomCSSFile {
  return { id: `css-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`, name, enabled: true, css }
}
function addCssFile() {
  if (cssDraft.value.files.length >= 64) return
  const file = createCssFile(`custom-${cssDraft.value.files.length + 1}.css`)
  cssDraft.value.files.push(file)
  selectedCssId.value = file.id
}
function moveCssFile(index: number, direction: -1 | 1) {
  const target = index + direction
  if (target < 0 || target >= cssDraft.value.files.length) return
  const [file] = cssDraft.value.files.splice(index, 1)
  if (file) cssDraft.value.files.splice(target, 0, file)
}
function removeCssFile() {
  if (!cssDeleting.value) return
  const index = cssDraft.value.files.findIndex(file => file.id === cssDeleting.value?.id)
  if (index >= 0) cssDraft.value.files.splice(index, 1)
  if (!selectedCssFile.value) selectedCssId.value = cssDraft.value.files[Math.max(0, index - 1)]?.id || ''
  cssDeleting.value = null
}
async function saveCss() {
  if (cssSaving.value || !cssLoaded.value) return
  const sizes = cssDraft.value.files.map(file => new TextEncoder().encode(file.css).length)
  if (sizes.some(size => size > 256 * 1024) || sizes.reduce((sum, size) => sum + size, 0) > 1024 * 1024) { app.showError(t('serviceCenter.appearance.tooLarge')); return }
  if (cssDraft.value.files.some(file => !file.name.trim() || [...file.name].length > 120)) { app.showError(t('serviceCenter.appearance.invalidName')); return }
  cssSaving.value = true
  try {
    cssDraft.value = await updatePanelCustomCSS({ enabled: cssDraft.value.enabled, files: cssDraft.value.files.map(file => ({ ...file })) })
    cssSavedSnapshot = JSON.stringify(cssDraft.value)
    previewingCSS.value = false
    reloadPanelCustomCss()
    app.showSuccess(t('serviceCenter.appearance.saved'))
  } catch { app.showError(t('serviceCenter.appearance.saveError')) }
  finally { cssSaving.value = false }
}
async function importCss(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  if (!files.length) return
  if (files.length + cssDraft.value.files.length > 64) { app.showError(t('serviceCenter.appearance.tooMany')); return }
  if (files.some(file => file.size > 256 * 1024) || files.reduce((sum, file) => sum + file.size, 0) + cssDraft.value.files.reduce((sum, file) => sum + new TextEncoder().encode(file.css).length, 0) > 1024 * 1024) { app.showError(t('serviceCenter.appearance.tooLarge')); return }
  try {
    const imported = await Promise.all(files.map(async file => createCssFile(file.name, await file.text())))
    cssDraft.value.files.push(...imported)
    selectedCssId.value = imported[0]?.id || selectedCssId.value
  }
  catch { app.showError(t('serviceCenter.appearance.importError')) }
}
function exportCss() {
  if (!selectedCssFile.value) return
  const url = URL.createObjectURL(new Blob([selectedCssFile.value.css], { type: 'text/css;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = selectedCssFile.value.name.replace(/[\\/]/g, '_') || 'sub2api-custom.css'
  link.click()
  URL.revokeObjectURL(url)
}
const refreshConfirmation = ref(false)
const refreshingCurrent = computed(() => tab.value === 'usage' ? loading.value : tab.value === 'appearance' ? cssLoading.value || cssSaving.value : tab.value === 'subscriptions' ? subscriptionsLoading.value || switching.value : managementLoading.value || managementBusy.value)
function refreshCurrent() {
  if ((tab.value === 'appearance' && cssLoaded.value && JSON.stringify(cssDraft.value) !== cssSavedSnapshot) ||
      (isSetupTab.value && managementSavedSnapshot && JSON.stringify(managementForm) !== managementSavedSnapshot)) {
    refreshConfirmation.value = true
    return
  }
  confirmRefresh()
}
function confirmRefresh() {
  refreshConfirmation.value = false
  if (tab.value === 'appearance') { previewingCSS.value = false; stopPanelCustomCssPreview(); void loadCss() }
  else if (tab.value === 'subscriptions') void loadSubscriptions()
  else if (isSetupTab.value) void managementLoad()
  else void load()
}
watch(tab, (next, previous) => {
  if (previous === 'appearance') { previewingCSS.value = false; stopPanelCustomCssPreview() }
  if (next === 'appearance' && !cssLoaded.value && !cssLoading.value) void loadCss()
  if (next === 'subscriptions') void loadSubscriptions()
  if (isSetupTab.value && !managementOverview.value && !managementLoading.value) void managementLoad()
}, { immediate: true })
const formatTime = (value?: string) => value ? new Date(value).toLocaleString() : '-'
const auditChange = (log: Dynamic5hAdminOverview['audit_logs'][number]) => log.action === 'usage_reset'
  ? `${(log.before_usage || 0).toFixed(2)} -> ${(log.after_usage || 0).toFixed(2)}`
  : `${log.old_policy?.exempt ? '豁免限流' : '按订阅限流'} → ${log.new_policy?.exempt ? '豁免限流' : '按订阅限流'}`
const load = async () => {
  if (loading.value) return
  loading.value = true
  try {
    const [nextOverview, nextConfig] = await Promise.all([getDynamic5hPressureOverview(), getDynamic5hPressureConfig()])
    overview.value = nextOverview
    const replaceDraft = !pressureConfigDirty.value && !configSaving.value
    savedPressureConfig.value = { peak: nextConfig.peak_threshold * 100, normal: nextConfig.normal_threshold * 100 }
    if (replaceDraft) pressureConfig.value = { ...savedPressureConfig.value }
  } catch { app.showError('加载服务状态失败') } finally { loading.value = false }
}
async function savePressureConfig() {
  if (configSaving.value) return
  const peak = Number(pressureConfig.value.peak) / 100
  const normal = Number(pressureConfig.value.normal) / 100
  if (!(Number.isFinite(peak) && Number.isFinite(normal) && normal > 0 && normal <= peak)) {
    app.showError('请确保 0 < 离开门槛 ≤ 进入门槛')
    return
  }
  configSaving.value = true
  try {
    const saved = await setDynamic5hPressureConfig({ peak_threshold: peak, normal_threshold: normal })
    pressureConfig.value = { peak: saved.peak_threshold * 100, normal: saved.normal_threshold * 100 }
    savedPressureConfig.value = { ...pressureConfig.value }
    await load()
    app.showSuccess('压力门槛已保存')
  } catch { app.showError('保存压力门槛失败') } finally { configSaving.value = false }
}
function askAction(user: Dynamic5hAdminUserStatus, action: 'exempt' | 'reset') {
  const title = action === 'reset' ? '重置五小时用量' : user.exempt ? '取消限流豁免' : '豁免五小时限流'
  confirmation.value = { user, action, title, message: `确定对 ${user.email || '已删除用户'} 执行“${title}”？${action === 'reset' ? '仅清零额外五小时窗口，订阅原始账单和用量保持不变。' : '非尖峰始终不受此额外限制。'}` }
}
async function confirmAction() {
  const pending = confirmation.value
  if (!pending || saving.value) return
  confirmation.value = null
  saving.value = true
  try {
    if (pending.action === 'reset') await resetDynamic5hUser(pending.user.user_id)
    else await setDynamic5hUserPolicy(pending.user.user_id, { exempt: !pending.user.exempt })
    await load()
    app.showSuccess('已更新用户限流策略')
  } catch { app.showError('更新失败，请稍后重试') } finally { saving.value = false }
}

onMounted(() => { void load(); timer = setInterval(() => void load(), 30_000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer); subscriptionRequest++; userSearchRequest++; stopPanelCustomCssPreview() })
</script>
