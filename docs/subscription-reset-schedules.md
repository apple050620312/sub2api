# 預約重置所有訂閱額度

管理員可以預約一個時間，到時對**所有有效且未到期的訂閱**執行一次「重置配額」，效果與在訂閱列表逐筆按「重置配額」相同（含快取失效）。自動管理（`onboarding-managed:`）與手動購買的訂閱都會被重置。

## 操作方式

1. 進入「服務管理（`/admin/service-center`）→ 訂閱管理」分頁，點「預約重置」。
2. 選擇執行時間（依瀏覽器時區填寫，儲存為 UTC，精確到分鐘），勾選要重置的窗口：每日、每週、每月。
3. 按「建立預約」。下方列表會顯示每筆預約的時間、窗口、狀態與重置筆數；待執行的預約可以取消。

## 執行規則

- 背景程序每 30 秒檢查一次到期的待執行預約。
- 透過條件式 `UPDATE ... WHERE status = 'pending'` 搶占，多個實例同時執行時每筆預約只會執行一次。
- 伺服器停機期間錯過的預約，會在恢復後立即執行一次，`started_at` 記錄實際執行時間。
- 執行超過 15 分鐘仍為 `running` 的預約會標記為 `failed`，**不會自動重跑**，避免把重置後新產生的用量再清一次。
- 列表與重置之間被刪除的訂閱會略過；其他錯誤計入失敗筆數。全部失敗時狀態為 `failed`，部分失敗仍為 `completed` 並記錄錯誤。
- 每次執行都會寫入一筆系統稽核紀錄，動作為 `system.subscription.reset_schedule.execute`。
- 執行時間必須在未來一年以內。

## Codex 重置自動同步（Telegram）

服務管理（`/admin/service-center`）→ 訂閱管理分頁的「Codex 自動重置」按鈕會開啟獨立的「Codex 重置自動同步」對話框，設定讀取多個公開 Telegram 頻道。觸發後建立的預約出現在「預約重置」的預約紀錄中。**3 小時內至少有 N 個不同頻道**確認 Codex 直接用量重置時，系統自動建立一筆延遲執行的預約重置；延遲期間可以在下方列表取消。

- 預設關閉。預設頻道：`willcodexreset`、`codex_resets`、`aisenteylab`、`codexresetalerts`，至少 2 個頻道確認、延遲 15 分鐘。頻道最多 8 個。
- 每個頻道每 10 分鐘讀一次，各頻道錯開：4 個頻道時每 2.5 分鐘輪到下一個。
- 讀取方式不需要登入或 Bot Token，User-Agent 為 `sub2api-codex-reset-watch/1.0`。有開公開預覽的頻道讀 `https://t.me/s/<頻道>`，一次取得最近 20 則，必要時往前翻最多 3 頁；關閉預覽的頻道（例如 `willcodexreset`）改讀 `https://t.me/<頻道>/<編號>?embed=1`，每次往後最多看 30 個編號，略過被刪除的貼文。
- 判斷規則不使用模型，依各頻道的固定標題：
  - 直接重置：`Direct usage reset confirmed`、`Codex reset confirmed`、`Codex 额度已重置`。
  - 重置卡：標題或內文含 `banked`、`重置卡`。`codex_resets` 的重置卡標題也是「Codex reset confirmed」，所以會連內文一起判斷。
  - 預告：標題含 `announced`、`upcoming`、`expected`、`probability`、`chance`、`possible`、`即将`、`预计`。
  - 只有直接重置會計入確認；重置卡、預告與其他訊息記為「忽略」。
- 同一頻道的多則確認只算一次；確認之間相差超過 3 小時不會合併計算。超過 12 小時的貼文記為「已過期」。
- 觸發後，與該次觸發相差 3 小時內的其他確認記為「已合併」，不會重複預約。預約的 `source` 為最早那則確認的 `telegram:<頻道>:<編號>`，資料庫唯一索引保證不會重複建立；`created_by_email` 列出參與確認的所有頻道與編號。
- 讀取失敗時保留該頻道的進度，下次輪到時重試，不影響其他頻道；錯誤訊息顯示在對話框中各頻道的狀態列。
- 預設頻道從 2026-12-19 那次重置的貼文之後開始讀，不會重放歷史；新增的頻道從頭讀，舊貼文因超過 12 小時只會記為「已過期」。
- 設定存於 `settings` 的 `codex_reset_watch_config`，各頻道讀取進度、等待中的確認與最近 30 則判斷結果存於 `codex_reset_watch_state`。

## Telegram 訊息翻譯與 Discord 轉發

在「服務管理 → 訂閱管理」點選「Telegram 消息转发」，填入公開頻道與 Discord Webhook，再啟用並儲存。預設關閉，頻道清單預設為自動重置使用的四個頻道，最多可設定 8 個。設定與進度獨立於自動重置，即使自動重置關閉也能轉發。

每個頻道約每分鐘檢查一次，只轉發啟用或加入頻道後發布的新貼文。貼文傳至 Google 翻譯並自動偵測來源語言，目標語言為繁體中文。翻譯服務連線失敗或被限流時，系統會標明翻譯不可用並轉發原文，避免漏掉通知。

Webhook 僅接受 Discord 官方 HTTPS Webhook 網址，儲存後介面不會再次顯示網址。訊息附原始 Telegram 連結，不允許觸發 Discord mention。純媒體貼文會傳送原文連結。長文字會分段，轉發失敗時保留進度，下次檢查重試；已成功傳送的分段會記錄進度。若 Discord 接收成功後連線中斷或進度儲存失敗，重試仍可能重複發送該分段。

讀取依賴 Telegram 公開網頁，支援可公開讀取的頻道或貼文，不支援需要登入的私人頻道。關閉公開預覽的頻道須逐個讀取貼文；新加入且沒有已知進度的頻道會先掃描歷史編號，需較長時間追上最新訊息。每次逐篇掃描 30 個編號，若連續 30 個編號都無法讀取，無法判斷更後面的貼文。重新啟用、變更頻道或首次啟用只轉發新的貼文，已等待重試的訊息除外。

設定存於 `settings.telegram_discord_forward_config`，進度與待發送分段存於 `settings.telegram_discord_forward_state`。Webhook 是密鑰，設定讀取 API 只回傳 `has_webhook`。服務透過 Redis 鎖與資料庫後備鎖協調多個程序。部署新映像不需額外資料表，退回舊版時會停止轉發並保留設定與進度。

## API

| 方法 | 路徑 | 說明 |
|------|------|------|
| GET | `/api/v1/admin/subscriptions/reset-schedules` | 列出最近 50 筆，待執行的排在最前 |
| POST | `/api/v1/admin/subscriptions/reset-schedules` | 建立預約，body：`{"run_at":"2027-01-01T00:00:00Z","daily":true,"weekly":false,"monthly":true}` |
| POST | `/api/v1/admin/subscriptions/reset-schedules/:id/cancel` | 取消待執行的預約；非待執行回傳 409，不存在回傳 404 |
| GET | `/api/v1/admin/subscriptions/reset-watch` | 取得自動同步設定（`config`）與讀取狀態（`state`） |
| PUT | `/api/v1/admin/subscriptions/reset-watch` | 更新設定，body：`{"enabled":true,"channels":["willcodexreset","codex_resets","aisenteylab","codexresetalerts"],"min_confirmations":2,"delay_minutes":15,"reset_daily":true,"reset_weekly":true,"reset_monthly":true}` |
| GET | `/api/v1/admin/subscriptions/telegram-discord-forward` | 取得轉發設定與頻道狀態，不回傳 Webhook 網址 |
| PUT | `/api/v1/admin/subscriptions/telegram-discord-forward` | 更新 `enabled`、`channels`、`webhook_url`、`clear_webhook`；空網址保留既有值 |

回傳欄位：`id`、`run_at`、`reset_daily`、`reset_weekly`、`reset_monthly`、`status`（`pending`／`running`／`completed`／`failed`／`canceled`）、`affected_count`、`failed_count`、`error_message`、`created_by`、`created_by_email`、`source`（自動建立時才有值）、`created_at`、`started_at`、`finished_at`。

## 資料表與部署

- 遷移 `backend/migrations/253_subscription_reset_schedules.sql` 新增 `subscription_reset_schedules` 資料表，不修改其他資料表。部署新映像時隨既有遷移流程自動套用，不需要額外設定。
- 遷移 `backend/migrations/254_subscription_reset_schedule_source.sql` 新增 `source` 欄位與部分唯一索引。回復：`DROP INDEX IF EXISTS subscription_reset_schedules_source_uniq; ALTER TABLE subscription_reset_schedules DROP COLUMN IF EXISTS source;`
- 回復策略：退回舊版映像即可；如需移除資料表，執行 `DROP TABLE IF EXISTS subscription_reset_schedules;`，訂閱與用量資料不受影響。已執行的重置無法回復，請在建立預約前確認時間與窗口。
