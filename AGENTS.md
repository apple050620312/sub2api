# 这里记录简要开发历程、须注意事项、交接事项、项目规范

## 开发历程

- `main` 已同步原上游 `Wei-Shaw/sub2api` 的 `v0.2.30`，同步提交为 `439398e`。
- 2026-12-21 再同步上游 `v0.2.31`（含 graceful reload）；fork 的背景服务停止步骤接在 `provideAppLifecycle` 的 `backgroundSteps`。
- 同步前的版本保存在 `backup-pre-v0.2.30-20261218`，并已推送到 fork。
- fork 的服务中心功能集中在 `/service-center` 与 `/admin/service-center`；管理员服务管理页包含 5 小时用量、账号／Discord／引导配置、订阅管理与外观设置。
- 旧的 Discord 重置监测已从产品界面与启动流程移除，历史数据表与旧服务文件只作为数据兼容记录，不要重新接回。用户已于 2026-12-20 要求以 Telegram 频道重新推出自动重置：新版为 `CodexResetWatchService`，读取 `willcodexreset`、`codex_resets`、`aisenteylab`、`codexresetalerts` 四个频道（各 10 分钟一次、彼此错开），至少 2 个频道确认直接用量重置才建立延迟执行、可取消的预约重置（见 `docs/subscription-reset-schedules.md`）；重置卡与预告不触发，判断不使用模型。
- 号池压力值（`dynamic_5h_pressure.go`）的尖峰状态会启用 5 小时限额。2026-12-21 依用户要求避免额度快恢复前压力虚高：暂时无法使用的账号仍计入容量并在解除时加回、恢复额度依各自时间计入、需求只看目前可用账号；背景每分钟写入 `dynamic_5h_pressure_history`（保留 30 天），服务中心显示可选时间的压力历史图（见 `deploy/SERVICE_CENTER.md`）。
- 2026-12-29 依用户要求：GPT-6.3 Astra 改回 6.2 的 1/3（启动时 v3 回算，见 `docs/gpt63-astra-recalc.md`）；号池总览的预计恢复列出所有未恢复账号，并新增 5 小时／7 天平均用量历史图（压力历史表的 `pool_5h_used_percent`／`pool_7d_used_percent`）；旧的近 7 天使用额度排行已移除，改为依订阅管理数据的「周额度排行」（`/user/weekly-usage-ranking`）。
- 2026-12-29 依用户要求改善尖峰机制（见 `deploy/SERVICE_CENTER.md`）：消耗速度改用 `dynamic_5h_account_quota_history`（迁移 257，每分钟记录各账号 5h／7d 用量）的约 30 分钟实测值；号池塞爆（一半账号暂时无法使用；或 10 分钟内至少 2 位用户共 3 笔没有可用账号且有账号被挡）时维持尖峰；尖峰个人 5 小时上限改为依号池未来 5 小时可提供额度按周额度比例分配（保底 $1），取代固定 15%。用户不要每日上限。同日修正：比例改为号池每 5 小时可提供额度 ÷ 活跃用户周额度（旧版把已用与恢复额度相加而重复计算）；号池剩余不到 10% 时，5 小时用量占自己周额度比例高于活跃用户平均的人先暂停（`reserve_active`／`reserve_usage_share`，用户要求用比例、不用固定金额）。
- `OpenAIQuotaRefreshService` 每分钟以 `/wham/usage`（只读、不耗额度）读取所有启用中的 OpenAI OAuth 账号 5h／7d 用量并写回账号，不要改成 `/responses` 探测请求。
- 管理员自定义 CSS 使用设置键 `panel_custom_css`，由 `/api/v1/settings/custom.css` 提供给所有面板访客；编辑器位于服务管理的「外观」页，支持多文件、各自启用与排序。
- 内建 CSS 主题放在 `backend/internal/service/assets/panel-design-theme.css`，根据用户提供的深色与浅色设计稿制作，中文使用 Noto Sans SC，首次提供时默认停用；升级旧单档设置时必须保留原样式。
- 更新内建主题时只可自动替换内容与已知旧版完全一致的默认档，保留用户自行修改或删除的内容及文件顺序与启用状态。
- 服务中心重构必须保留原有引导、账号重新授权与详情、API Key 选择／建立、CC Switch 导入、用量排行及分页；服务管理必须保留 Discord 绑定、账号分配、订阅档位与同平台分组切换。旧 Discord 重置监测是用户明确要求移除的例外，已由 Telegram 自动同步取代。

## 须注意事项

- 服务中心的自动订阅只管理 `notes` 以 `onboarding-managed:` 开头的订阅；手动购买的订阅必须保留。
- 绑定、解除绑定、暂停、恢复与删除账号都必须经过 `ServiceCenterService.mutateUser`，在同一交易内重新计算账号等值与订阅状态。
- 修改自动订阅对账时，必须维持平台锁、用户列锁、账号列锁的顺序，避免与订阅指派流程死锁。
- 同平台若已有其他手动订阅，不得覆盖该订阅；自动订阅变更档位时须保留原有用量和到期时间，并同步处理 API Key 所属分组。
- 自定义 CSS 最多 64 个文件，每档上限 256 KiB、总计 1 MiB；样式由上而下加载，须保留旧版单档设置的兼容性。所有已启用 CSS 都套用到整个面板；不可将内容当作 HTML 或 JavaScript 执行。
- CSS 编辑器必须保留预览、导出、还原链接与 `disable_custom_css=1` 救援流程。
- 优先使用既有元件与共用 class，例如 `DataTable`、`Select`、`Input`、`TextArea`、`Toggle`、`BaseDialog`、`Pagination`、`StatusBadge`；不要为相同用途新增元件。
- 修改 Vue 元件时要同时检查中英文 locale、行动版 DataTable 呈现与既有测试 stub。
- 服务中心与服务管理的用量控件须保持较大的可读尺寸，使用既有 `UsageProgressBar` 的 `size="large"`，其他页面的默认尺寸不变。

## 交接事项

- 目前工作分支是 `main`。未合并的 `integrate-klno` 与 `feat/codex-executor-cliproxyapi` 仍保留，除非确认内容不再需要，否则不要删除。
- `upstream` 指向 `https://github.com/Wei-Shaw/sub2api.git`；`klno-upstream` 指向 KlN-4096 fork。
- 服务管理页的订阅管理使用既有 `/admin/subscriptions` API，群组切换使用 `/admin/subscriptions/:id/switch-group`。
- 部署目标是正式主机的 `/root/sub2api-deploy`（以 `update-ghcr.sh` 指定 Feature Image 的 digest）。用户已于 2026-12-21 授权：推送后 `Feature Image` 建置成功就直接部署，不必等一般 CI、也不必再询问。正式数据库仍只做唯读查询，修改数据或设置前要先确认。
- 推送前需确认 `git status` 干净、`main` 没有意外重置。
- 本机只跑最关键的测试：这次新增或修改的测试案例（`go test -run '<相关测试>'` 只跑改动的包、单一相关 Vitest spec）。不做完整编译与全面检查（不跑 `go build ./...`、整个包或全部 spec、前端 typecheck／build、golangci-lint），也不要在本机等完整测试套件；推送后交给 GitHub Actions 的 CI 跑完整编译、lint 与测试，CI 失败再依失败工作补跑与修正。（用户 2026-12-29 要求）
- 推送 `main` 后监看 `Feature Image` workflow，成功即部署并回报；一般 CI 在背景跑，失败时再依失败工作修正并重新部署。

## 项目规范

- 所有产品变更先在 `main` 完成，commit 消息使用清楚的 Conventional Commit 风格。
- 每次更改结束前必须 commit 并 push；这是项目用户明确授权的流程。
- 不要把密码、token、OAuth secret 或部署主机凭证写入 repository、测试输出或文件。
- 项目文件使用中文；`docs/custom-css.md` 是管理员及主题作者的自定义 CSS 操作说明。
- 项目内所有中文一律使用简体中文：产品界面文字、后端返回给用户的消息、代码注释、测试说明与文档（含本文件）。新增或修改内容都用简体，发现繁体就改成简体；用词也用大陆习惯（账号、用户、设置、返回、数据）。例外：用于匹配外部数据的字串（例如 `codex_reset_watch.go` 的 Telegram 频道关键词、`telegram_discord_forward.go` 的繁体翻译输出）、语言名称（如「日本語」）、逐字引用的外部原文、`README_JA.md`、受 checksum 保护的已执行迁移文件（`backend/migrations/`）与以 hash 比对的内建主题 CSS 及其 `testdata` 快照。上游原有的简体文字不要只为改用词而修改，以免增加同步冲突。commit message 仍用英文。
- 任何会改变公开 API、数据表或设置键的变更，都要同步更新型别、文件、测试与部署说明。
- 破坏性数据库操作必须提供迁移与回复策略；不要直接删除生产数据。
- 所有新增的 fork 自定义前端功能只能放在服务中心（`/service-center`）或服务管理（`/admin/service-center`）页面，不要加到上游原有页面（例如 `/admin/subscriptions`），以降低与上游同步时的冲突。
- 服务页只使用既有 Sub2API 元件；不要新增 `components/service` 专用元件。页面需要的组合直接使用既有 `DataTable`、`Select`、`Input`、`TextArea`、`Toggle`、`BaseDialog`、`ConfirmDialog`、`Pagination`、`StatusBadge`、`UsageProgressBar` 等元件。
- 重构时先比对既有功能与测试，将仍需要的行为及测试迁移到新页面；不得因更换元件而直接删除仍有效的功能或测试。
