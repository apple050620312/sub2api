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

「預約重置」對話框上方的「Codex 重置自動同步」會讀取公開 Telegram 頻道（預設 `@willcodexreset`）。頻道確認 Codex 直接用量重置時，系統自動建立一筆延遲執行的預約重置；延遲期間可以在下方列表取消。

- 預設關閉。啟用後背景程序每 5 分鐘讀一次，設定項目為頻道、延遲分鐘數（1～720，預設 15）與重置窗口。
- 讀取方式是 `https://t.me/<頻道>/<編號>?embed=1` 的公開嵌入頁，不需要登入或 Bot Token，User-Agent 為 `sub2api-codex-reset-watch/1.0`。頻道關閉了 `t.me/s/` 預覽，所以逐則往後讀；被刪除的編號會略過，每次最多往後看 30 則。
- 只有標題為「Direct usage reset confirmed」或「Codex reset confirmed」的貼文會觸發。「Banked reset issued」（重置卡）、「announced an upcoming reset」（預告）、「Reset probability reached」（機率）都只記錄為「忽略」。
- 超過 12 小時的貼文記為「已過期」，不會觸發；與上一次觸發的貼文相差 2 小時以內的確認訊息記為「已合併」，不會重複預約。
- 每則貼文用 `source = telegram:<頻道>:<編號>` 建立預約，資料庫唯一索引保證同一則貼文只會預約一次。
- 讀取失敗時停在失敗的那一則，下次重試，不會跳過；錯誤訊息顯示在對話框中。
- 預設頻道從第 371 則之後開始讀，不會重放歷史貼文；更換頻道時會從頭讀，舊貼文因超過 12 小時而只會記為「已過期」。
- 設定存於 `settings` 的 `codex_reset_watch_config`，讀取進度與最近 20 則判斷結果存於 `codex_reset_watch_state`。

## API

| 方法 | 路徑 | 說明 |
|------|------|------|
| GET | `/api/v1/admin/subscriptions/reset-schedules` | 列出最近 50 筆，待執行的排在最前 |
| POST | `/api/v1/admin/subscriptions/reset-schedules` | 建立預約，body：`{"run_at":"2027-01-01T00:00:00Z","daily":true,"weekly":false,"monthly":true}` |
| POST | `/api/v1/admin/subscriptions/reset-schedules/:id/cancel` | 取消待執行的預約；非待執行回傳 409，不存在回傳 404 |
| GET | `/api/v1/admin/subscriptions/reset-watch` | 取得自動同步設定（`config`）與讀取狀態（`state`） |
| PUT | `/api/v1/admin/subscriptions/reset-watch` | 更新設定，body：`{"enabled":true,"channel":"willcodexreset","delay_minutes":15,"reset_daily":true,"reset_weekly":true,"reset_monthly":true}` |

回傳欄位：`id`、`run_at`、`reset_daily`、`reset_weekly`、`reset_monthly`、`status`（`pending`／`running`／`completed`／`failed`／`canceled`）、`affected_count`、`failed_count`、`error_message`、`created_by`、`created_by_email`、`source`（自動建立時才有值）、`created_at`、`started_at`、`finished_at`。

## 資料表與部署

- 遷移 `backend/migrations/253_subscription_reset_schedules.sql` 新增 `subscription_reset_schedules` 資料表，不修改其他資料表。部署新映像時隨既有遷移流程自動套用，不需要額外設定。
- 遷移 `backend/migrations/254_subscription_reset_schedule_source.sql` 新增 `source` 欄位與部分唯一索引。回復：`DROP INDEX IF EXISTS subscription_reset_schedules_source_uniq; ALTER TABLE subscription_reset_schedules DROP COLUMN IF EXISTS source;`
- 回復策略：退回舊版映像即可；如需移除資料表，執行 `DROP TABLE IF EXISTS subscription_reset_schedules;`，訂閱與用量資料不受影響。已執行的重置無法回復，請在建立預約前確認時間與窗口。
