# 预约重置所有订阅额度

管理员可以预约一个时间，到时对**所有有效且未到期的订阅**执行一次「重置配额」，效果与在订阅列表逐笔按「重置配额」相同（含缓存失效）。自动管理（`onboarding-managed:`）与手动购买的订阅都会被重置。

## 操作方式

1. 进入「服务管理（`/admin/service-center`）→ 订阅管理」分页，点「预约重置」。
2. 选择执行时间（依浏览器时区填写，保存为 UTC，精确到分钟），勾选要重置的窗口：每日、每周、每月。
3. 按「建立预约」。下方列表会显示每笔预约的时间、窗口、状态与重置笔数；待执行的预约可以取消。

## 执行规则

- 背景程序每 30 秒检查一次到期的待执行预约。
- 通过条件式 `UPDATE ... WHERE status = 'pending'` 抢占，多个实例同时执行时每笔预约只会执行一次。
- 服务器停机期间错过的预约，会在恢复后立即执行一次，`started_at` 记录实际执行时间。
- 执行超过 15 分钟仍为 `running` 的预约会标记为 `failed`，**不会自动重跑**，避免把重置后新产生的用量再清一次。
- 列表与重置之间被删除的订阅会略过；其他错误计入失败笔数。全部失败时状态为 `failed`，部分失败仍为 `completed` 并记录错误。
- 每次执行都会写入一笔系统审计记录，动作为 `system.subscription.reset_schedule.execute`。
- 执行时间必须在未来一年以内。

## Codex 重置自动同步（Telegram）

服务管理（`/admin/service-center`）→ 订阅管理分页的「Codex 自动重置」按钮会开启独立的「Codex 重置自动同步」对话框，设置读取多个公开 Telegram 频道。触发后建立的预约出现在「预约重置」的预约记录中。**3 小时内至少有 N 个不同频道**确认 Codex 直接用量重置时，系统自动建立一笔延迟执行的预约重置；延迟期间可以在下方列表取消。

- 默认关闭。默认频道：`willcodexreset`、`codex_resets`、`aisenteylab`、`codexresetalerts`，至少 2 个频道确认、延迟 15 分钟。频道最多 8 个。
- 每个频道每 10 分钟读一次，各频道错开：4 个频道时每 2.5 分钟轮到下一个。
- 读取方式不需要登录或 Bot Token，User-Agent 为 `sub2api-codex-reset-watch/1.0`。有开公开预览的频道读 `https://t.me/s/<频道>`，一次取得最近 20 则，必要时往前翻最多 3 页；关闭预览的频道（例如 `willcodexreset`）改读 `https://t.me/<频道>/<编号>?embed=1`，每次往后最多看 30 个编号，略过被删除的贴文。
- 判断规则不使用模型，依各频道的固定标题：
  - 直接重置：`Direct usage reset confirmed`、`Codex reset confirmed`、`Codex 额度已重置`。
  - 重置卡：标题或内文含 `banked`、`重置卡`。`codex_resets` 的重置卡标题也是「Codex reset confirmed」，所以会连内文一起判断。
  - 预告：标题含 `announced`、`upcoming`、`expected`、`probability`、`chance`、`possible`、`即将`、`预计`。
  - 只有直接重置会计入确认；重置卡、预告与其他消息记为「忽略」。
- 同一频道的多则确认只算一次；确认之间相差超过 3 小时不会合并计算。超过 12 小时的贴文记为「已过期」。
- 触发后，与该次触发相差 3 小时内的其他确认记为「已合并」，不会重复预约。预约的 `source` 为最早那则确认的 `telegram:<频道>:<编号>`，数据库唯一索引保证不会重复建立；`created_by_email` 列出参与确认的所有频道与编号。
- 读取失败时保留该频道的进度，下次轮到时重试，不影响其他频道；错误消息显示在对话框中各频道的状态列。
- 默认频道从 2026-12-19 那次重置的贴文之后开始读，不会重放历史；新增的频道从头读，旧贴文因超过 12 小时只会记为「已过期」。
- 设置存于 `settings` 的 `codex_reset_watch_config`，各频道读取进度、等待中的确认与最近 30 则判断结果存于 `codex_reset_watch_state`。

## Telegram 消息翻译与 Discord 转发

在「服务管理 → 订阅管理」点选「Telegram 消息转发」，填入公开频道与 Discord Webhook，再启用并保存。默认关闭，频道清单默认为自动重置使用的四个频道，最多可设置 8 个。设置与进度独立于自动重置，即使自动重置关闭也能转发。

每个频道约每分钟检查一次，只转发启用或加入频道后发布的新贴文。贴文传至 Google 翻译并自动侦测来源语言，目标语言为繁体中文。翻译服务连线失败或被限流时，系统会标明翻译不可用并转发原文，避免漏掉通知。

Webhook 仅接受 Discord 官方 HTTPS Webhook 网址，保存后界面不会再次显示网址。翻译内容放在 embed 内：标题为来源频道并链接到原始 Telegram 贴文，附贴文时间，分段时页脚标示第几段。纯媒体贴文会传送原文链接。

「纯文字消息」为可选设置（最多 2000 字），会以一般消息内容随每则贴文的第一段 embed 一起发送，可用来 mention 身份组（例如 `<@&身份组 ID>`）；后续分段不再附带，避免重复通知。设置了纯文字消息时允许其中的身份组、用户与 @everyone mention；留空则不发送，也不会触发任何 mention。embed 内的翻译文字不会触发 mention。

长文字每段最多约 4000 字，转发失败时保留进度，下次检查重试；已成功传送的分段会记录进度。若 Discord 接收成功后连线中断或进度保存失败，重试仍可能重复发送该分段。

读取依赖 Telegram 公开网页，支持可公开读取的频道或贴文，不支持需要登录的私人频道。关闭公开预览的频道须逐个读取贴文；新加入且没有已知进度的频道会先扫描历史编号，需较长时间追上最新消息。每次逐篇扫描 30 个编号，若连续 30 个编号都无法读取，无法判断更后面的贴文。重新启用、变更频道或首次启用只转发新的贴文，已等待重试的消息除外。

设置存于 `settings.telegram_discord_forward_config`，进度与待发送分段存于 `settings.telegram_discord_forward_state`。Webhook 是密钥，设置读取 API 只返回 `has_webhook`。服务通过 Redis 锁与数据库后备锁协调多个程序。部署新映像不需额外数据表，退回旧版时会停止转发并保留设置与进度。

## API

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/v1/admin/subscriptions/reset-schedules` | 列出最近 50 笔，待执行的排在最前 |
| POST | `/api/v1/admin/subscriptions/reset-schedules` | 建立预约，body：`{"run_at":"2027-01-01T00:00:00Z","daily":true,"weekly":false,"monthly":true}` |
| POST | `/api/v1/admin/subscriptions/reset-schedules/:id/cancel` | 取消待执行的预约；非待执行返回 409，不存在返回 404 |
| GET | `/api/v1/admin/subscriptions/reset-watch` | 取得自动同步设置（`config`）与读取状态（`state`） |
| PUT | `/api/v1/admin/subscriptions/reset-watch` | 更新设置，body：`{"enabled":true,"channels":["willcodexreset","codex_resets","aisenteylab","codexresetalerts"],"min_confirmations":2,"delay_minutes":15,"reset_daily":true,"reset_weekly":true,"reset_monthly":true}` |
| GET | `/api/v1/admin/subscriptions/telegram-discord-forward` | 取得转发设置与频道状态，不返回 Webhook 网址 |
| PUT | `/api/v1/admin/subscriptions/telegram-discord-forward` | 更新 `enabled`、`channels`、`webhook_url`、`clear_webhook`、`message_content`；空网址保留既有值，`message_content` 为空则清除 |

返回栏位：`id`、`run_at`、`reset_daily`、`reset_weekly`、`reset_monthly`、`status`（`pending`／`running`／`completed`／`failed`／`canceled`）、`affected_count`、`failed_count`、`error_message`、`created_by`、`created_by_email`、`source`（自动建立时才有值）、`created_at`、`started_at`、`finished_at`。

## 数据表与部署

- 迁移 `backend/migrations/253_subscription_reset_schedules.sql` 新增 `subscription_reset_schedules` 数据表，不修改其他数据表。部署新映像时随既有迁移流程自动套用，不需要额外设置。
- 迁移 `backend/migrations/254_subscription_reset_schedule_source.sql` 新增 `source` 栏位与部分唯一索引。回复：`DROP INDEX IF EXISTS subscription_reset_schedules_source_uniq; ALTER TABLE subscription_reset_schedules DROP COLUMN IF EXISTS source;`
- 回复策略：退回旧版映像即可；如需移除数据表，执行 `DROP TABLE IF EXISTS subscription_reset_schedules;`，订阅与用量数据不受影响。已执行的重置无法回复，请在建立预约前确认时间与窗口。
