# 這裡紀錄簡要開發歷程、須注意事項、交接事項、項目規範

## 開發歷程

- `main` 已同步原上游 `Wei-Shaw/sub2api` 的 `v0.2.30`，同步提交為 `439398e`。
- 2026-12-21 再同步上游 `v0.2.31`（含 graceful reload）；fork 的背景服務停止步驟接在 `provideAppLifecycle` 的 `backgroundSteps`。
- 同步前的版本保存在 `backup-pre-v0.2.30-20261218`，並已推送到 fork。
- fork 的服務中心功能集中在 `/service-center` 與 `/admin/service-center`；管理員服務管理頁包含 5 小時用量、帳號／Discord／引導配置、訂閱管理與外觀設定。
- 舊的 Discord 重置監測已從產品介面與啟動流程移除，歷史資料表與舊服務檔案只作為資料相容紀錄，不要重新接回。使用者已於 2026-12-20 要求以 Telegram 頻道重新推出自動重置：新版為 `CodexResetWatchService`，讀取 `willcodexreset`、`codex_resets`、`aisenteylab`、`codexresetalerts` 四個頻道（各 10 分鐘一次、彼此錯開），至少 2 個頻道確認直接用量重置才建立延遲執行、可取消的預約重置（見 `docs/subscription-reset-schedules.md`）；重置卡與預告不觸發，判斷不使用模型。
- 號池壓力值（`dynamic_5h_pressure.go`）的尖峰狀態會啟用 5 小時限額。2026-12-21 依使用者要求避免額度快恢復前壓力虛高：暫時無法使用的帳號仍計入容量並在解除時加回、恢復額度依各自時間計入、需求只看目前可用帳號；背景每分鐘寫入 `dynamic_5h_pressure_history`（保留 30 天），服務中心顯示可選時間的壓力歷史圖（見 `deploy/SERVICE_CENTER.md`）。
- 2026-12-29 依使用者要求：GPT-6.3 Astra 改回 6.2 的 1/3（啟動時 v3 回算，見 `docs/gpt63-astra-recalc.md`）；號池總覽的預計恢復列出所有未恢復帳號，並新增 5 小時／7 天平均用量歷史圖（壓力歷史表的 `pool_5h_used_percent`／`pool_7d_used_percent`）；舊的近 7 天使用額度排行已移除，改為依訂閱管理資料的「週額度排行」（`/user/weekly-usage-ranking`）。
- `OpenAIQuotaRefreshService` 每分鐘以 `/wham/usage`（只讀、不耗額度）讀取所有啟用中的 OpenAI OAuth 帳號 5h／7d 用量並寫回帳號，不要改成 `/responses` 探測請求。
- 管理員自訂 CSS 使用設定鍵 `panel_custom_css`，由 `/api/v1/settings/custom.css` 提供給所有面板訪客；編輯器位於服務管理的「外觀」頁，支援多檔案、各自啟用與排序。
- 內建 CSS 主題放在 `backend/internal/service/assets/panel-design-theme.css`，根據使用者提供的深色與淺色設計稿製作，中文使用 Noto Sans SC，首次提供時預設停用；升級舊單檔設定時必須保留原樣式。
- 更新內建主題時只可自動替換內容與已知舊版完全一致的預設檔，保留使用者自行修改或刪除的內容及檔案順序與啟用狀態。
- 服務中心重構必須保留原有引導、帳號重新授權與詳情、API Key 選擇／建立、CC Switch 匯入、用量排行及分頁；服務管理必須保留 Discord 綁定、帳號分配、訂閱檔位與同平台分組切換。舊 Discord 重置監測是使用者明確要求移除的例外，已由 Telegram 自動同步取代。

## 須注意事項

- 服務中心的自動訂閱只管理 `notes` 以 `onboarding-managed:` 開頭的訂閱；手動購買的訂閱必須保留。
- 綁定、解除綁定、暫停、恢復與刪除帳號都必須經過 `ServiceCenterService.mutateUser`，在同一交易內重新計算帳號等值與訂閱狀態。
- 修改自動訂閱對帳時，必須維持平台鎖、使用者列鎖、帳號列鎖的順序，避免與訂閱指派流程死鎖。
- 同平台若已有其他手動訂閱，不得覆蓋該訂閱；自動訂閱變更檔位時須保留原有用量和到期時間，並同步處理 API Key 所屬分組。
- 自訂 CSS 最多 64 個檔案，每檔上限 256 KiB、總計 1 MiB；樣式由上而下載入，須保留舊版單檔設定的相容性。所有已啟用 CSS 都套用到整個面板；不可將內容當作 HTML 或 JavaScript 執行。
- CSS 編輯器必須保留預覽、匯出、還原連結與 `disable_custom_css=1` 救援流程。
- 優先使用既有元件與共用 class，例如 `DataTable`、`Select`、`Input`、`TextArea`、`Toggle`、`BaseDialog`、`Pagination`、`StatusBadge`；不要為相同用途新增元件。
- 修改 Vue 元件時要同時檢查中英文 locale、行動版 DataTable 呈現與既有測試 stub。
- 服務中心與服務管理的用量控件須保持較大的可讀尺寸，使用既有 `UsageProgressBar` 的 `size="large"`，其他頁面的預設尺寸不變。

## 交接事項

- 目前工作分支是 `main`。未合併的 `integrate-klno` 與 `feat/codex-executor-cliproxyapi` 仍保留，除非確認內容不再需要，否則不要刪除。
- `upstream` 指向 `https://github.com/Wei-Shaw/sub2api.git`；`klno-upstream` 指向 KlN-4096 fork。
- 服務管理頁的訂閱管理使用既有 `/admin/subscriptions` API，群組切換使用 `/admin/subscriptions/:id/switch-group`。
- 部署目標是正式主機的 `/root/sub2api-deploy`（以 `update-ghcr.sh` 指定 Feature Image 的 digest）。使用者已於 2026-12-21 授權：推送後 `Feature Image` 建置成功就直接部署，不必等一般 CI、也不必再詢問。正式資料庫仍只做唯讀查詢，修改資料或設定前要先確認。
- 推送前需確認 `git status` 乾淨、`main` 沒有意外重置。
- 本機只跑關鍵測試：新增或修改的測試、受影響的測試案例（`go test -run`、相關 Vitest spec）、`go build`／`go vet` 與前端 typecheck。不要在本機等完整測試套件（例如整個 `internal/service` 套件要好幾分鐘）；推送後交給 GitHub Actions 的 CI 跑完整測試，CI 失敗再依失敗工作補跑與修正。
- 推送 `main` 後監看 `Feature Image` workflow，成功即部署並回報；一般 CI 在背景跑，失敗時再依失敗工作修正並重新部署。

## 項目規範

- 所有產品變更先在 `main` 完成，commit 訊息使用清楚的 Conventional Commit 風格。
- 每次更改結束前必須 commit 並 push；這是專案使用者明確授權的流程。
- 不要把密碼、token、OAuth secret 或部署主機憑證寫入 repository、測試輸出或文件。
- 專案文件使用中文；`docs/custom-css.md` 是管理員及主題作者的自訂 CSS 操作說明。
- 任何會改變公開 API、資料表或設定鍵的變更，都要同步更新型別、文件、測試與部署說明。
- 破壞性資料庫操作必須提供遷移與回復策略；不要直接刪除生產資料。
- 所有新增的 fork 自訂前端功能只能放在服務中心（`/service-center`）或服務管理（`/admin/service-center`）頁面，不要加到上游原有頁面（例如 `/admin/subscriptions`），以降低與上游同步時的衝突。
- 服務頁只使用既有 Sub2API 元件；不要新增 `components/service` 專用元件。頁面需要的組合直接使用既有 `DataTable`、`Select`、`Input`、`TextArea`、`Toggle`、`BaseDialog`、`ConfirmDialog`、`Pagination`、`StatusBadge`、`UsageProgressBar` 等元件。
- 重構時先比對既有功能與測試，將仍需要的行為及測試遷移到新頁面；不得因更換元件而直接刪除仍有效的功能或測試。
