# Codex Executor：Native 與 CLIProxyAPI

本文說明 Sub2API 的可替換 Codex 上游執行層（Codex Executor），以及如何在不改變帳號池、OAuth、調度與計費的前提下，以 CLIProxyAPI 原始 Codex Executor 執行已選定帳號的上游請求。

> 目前尚未證實 Codex `503 server_is_overloaded` 的根本原因。本整合的目的是提供**可逐帳號 Canary、可立即回滾、可量化比較**的替代執行層，不保證能消除 503。

## 1. 架構

```
Client → Sub2API Gateway → Sub2API Scheduler（選帳號 A）
       → Forward（executor 分流點）
           ├─ native      → Sub2API 原有 Codex 管線（forwardResponsesNative，行為不變）
           └─ cliproxyapi → 共用業務處理 → CLIProxyAPI 原始 CodexExecutor → OpenAI Upstream
       → Sub2API 既有回應處理（SSE 轉發、Usage 擷取、計費、錯誤分類、冷卻、故障轉移）
```

Sub2API 仍是下列功能的唯一管理者：使用者與 API Key、訂閱／餘額／計費／UsageLog、帳號資料庫、OAuth Token 與 Refresh Token、自動刷新與憑證持久化、分組／優先級／權重、使用者與帳號併發、等待佇列、帳號調度與故障轉移、Sticky Session、額度與健康狀態、Proxy、冷卻與暫停調度、管理介面與 Ops Dashboard。

CLIProxyAPI Executor 只執行「Sub2API 已選定帳號」的單次上游請求：

- 不建立 auth manager、auth store、`auths/` 目錄、背景 refresh loop、scheduler、cooldown 或 usage 持久化。
- 每次執行使用 Sub2API Token Provider 提供的 access token（含 Sub2API 既有自動刷新）。
- 不跨帳號重試、不換號；所有重試與故障轉移預算由 Sub2API handler 管理。

## 2. 整合方式與選擇理由

| 方案 | 結論 | 具體證據 |
|------|------|----------|
| 1. 直接使用 CLIProxyAPI 公開 SDK | 不可行 | Codex Executor 位於 `internal/runtime/executor`（Go internal 限制，跨 module 無法 import）。SDK 唯一的執行入口是 `sdk/cliproxy.Service`，它會建立自己的 auth manager／conductor（含 auto refresh loop、cooldown、selection、retry），違反「單一帳號池／單一 OAuth 管理者」。 |
| **2. 最小化 Fork + 公開 Adapter** | **採用** | 以 `git subtree` 引入固定 commit 的上游原始碼，只新增一個公開 Adapter 套件與一個兩行早退的 Transport Hook。原始 executor 程式碼不刪改。 |
| 3. 抽取程式碼成內部套件 | 未採用 | 會變成「參考後重寫」，失去 upstream 可同步性，也無法宣稱是 CLIProxyAPI Executor。 |
| 4. Sidecar | 未採用 | 方案 2 已可行，不需新增常駐服務。 |

### 版本固定

| 項目 | 值 |
|------|----|
| 上游 Repository | <https://github.com/router-for-me/CLIProxyAPI> |
| Release | v8.1.19 |
| Commit | `44c9b4e06f50259502dde8ff106c9614b35180b4` |
| Go Module | `github.com/router-for-me/CLIProxyAPI/v8 v8.1.19`，`replace => ./third_party/cliproxyapi` |
| 原始碼位置 | `backend/third_party/cliproxyapi/`（git subtree，`--squash`） |
| 授權 | MIT，原始 `LICENSE` 與版權聲明完整保留 |
| Patch 清單 | `backend/third_party/cliproxyapi/SUB2API_PATCHES.md` |

建置只編譯 Adapter 實際可達的 94 個上游套件（Go 套件相依範圍自動限縮），不刪除任何上游原始碼。上游 `go 1.26.10` 與 Sub2API `go 1.27.4` 相容，無需變更 Toolchain。

引入後 Sub2API 的相依版本變化（由 Go MVS 決定）：`MoeForge/moego` alpha.1→alpha.5、`gin` 1.9.1→1.10.1、`testify` 1.11.1→1.12.1 等；全部後端建置與單元測試在新版本下通過。

## 3. 程式碼位置

| 位置 | 職責 |
|------|------|
| `backend/third_party/cliproxyapi/sdk/sub2api/codexadapter/` | Fork 內公開 Adapter：建立單次執行的 `cliproxyauth.Auth`、注入 Transport、強制關閉 cloaking 與圖片工具注入、錯誤結構化 |
| `backend/third_party/cliproxyapi/sdk/httptransport/exclusive.go` | Patch 0001：宿主獨占 RoundTripper |
| `backend/internal/pkg/cliproxyexec/` | Sub2API 宿主整合：帳號隔離 Transport Pool、executor 結果轉為 `*http.Response` |
| `backend/internal/service/codex_executor.go` | Executor 介面、選擇邏輯、設定驗證、生命週期 |
| `backend/internal/service/openai_gateway_codex_executor.go` | `Forward` 分流點、共用業務處理、跨租戶隔離 |
| `backend/internal/service/codex_executor_metrics.go` | 首次／最終結果指標、管理端摘要 |
| `backend/cmd/codex-executor-bench/` | A/B Benchmark 工具 |

## 4. Upstream Fidelity Matrix

| 元件 | 狀態 | 說明 |
|------|------|------|
| `CodexExecutor.Execute`／`ExecuteStream`／compact | 原樣重用 | 直接呼叫上游方法 |
| Request Builder（`/responses`、`/responses/compact` URL、Header 組裝） | 原樣重用 | |
| Protocol Translator（openai-response ↔ codex） | 原樣重用 | 經 `sdk/translator/builtin` 註冊 |
| Payload 正規化（instructions、output budget、tool schema、parallel tool calls、web_search history、reasoning replay cache、encrypted content 清理、session instructions、刪除 `previous_response_id` 等） | 原樣重用 | Sub2API 不再做 Native 的 Codex transform，避免重複轉換 |
| SSE Scanner、Bootstrap Buffering、Terminal Failure 分類、未完成串流偵測、output 補齊、非串流聚合 | 原樣重用 | Bootstrap Buffering 預設關閉（與官方預設一致），可設定開啟 |
| 錯誤分類與 Retry-After 解析 | 原樣重用 | 以上游 error interfaces（`StatusCode`、`RetryAfter`、`IsCredentialScoped`…）結構化，不重新分類 |
| Response 解碼（zstd 等） | 原樣重用 | |
| Credential Provider | Adapter 注入 | 每次執行由 Sub2API 帳號建立 `Auth{Metadata: access_token, account_id}` |
| Transport | Adapter 注入（Patch 0001） | 標準 `crypto/tls`、帳號獨立連線池、帳號 Proxy；Proxy 無效即失敗，不回退直連 |
| Config | Adapter 注入 | 記憶體內設定：`disable-codex-cloaking: true`、`disable-image-generation: passthrough` |
| Client Headers | Adapter 注入 | Sub2API 白名單 + 跨租戶隔離後的真實客戶端 Header |
| Logger | 沿用上游 logrus | 上游 request log 預設關閉；Adapter 不記錄 Token |
| Usage Reporter | 上游內部發布、無 plugin 接收 | Sub2API 以自身 SSE 解析計費，避免重複計費 |
| uTLS Chrome 指紋 | 排除 | 由獨占 Transport 繞過（安全／政策） |
| Cloaking（偽造 `codex-tui ... Mac OS` UA／originator） | 排除 | 設定關閉；缺少下游 UA 時改用 Sub2API 既有出站身分 |
| image_generation 工具自動注入 | 排除 | `passthrough` 模式；圖片權限由 Sub2API 分組控管 |
| Auth Manager、Conductor、Scheduler、Refresh、Cooldown、Retry、Home 控制面、Plugin Hooks | 排除 | 未實例化 |
| Codex WebSocket Executor（`CodexWebsocketsExecutor`／`CodexAutoExecutor`） | 尚未支援 | 見第 8 節 |

**對 A/B 測試的影響**：Sub2API 內的 CLIProxyAPI Executor 與官方 CLIProxyAPI Release 在 Transport（標準 TLS vs uTLS）、客戶端身分（真實/ Sub2API 身分 vs cloaking）、調度與重試（Sub2API vs CPA conductor）三方面不同。因此比較結果只能歸因於「協議處理與串流／錯誤處理」，不能歸因於 TLS 指紋或偽裝身分；若官方 Release 表現顯著較佳，差異可能來自上述被排除的元件或其調度策略。

## 5. 分流點與共用業務處理

`Forward`（`openai_gateway_codex_executor.go`）在任何 Native 專屬轉換之前決定 executor。CLIProxyAPI 分支只重做下列 Sub2API 共用業務處理：

1. `codex_cli_only` 客戶端限制。
2. 分組圖片生成權限（含模型映射後重新判定）、帳號圖片工具策略、圖片計費設定。
3. 帳號模型映射、compact 模型映射與 compact fallback 模型。
4. Fast Policy（`service_tier` 過濾／封鎖）。
5. OAuth access token（Sub2API Token Provider）。
6. 跨租戶隔離（與 Native 相同）：Header 白名單、`x-codex-turn-state` 跨帳號守衛、`session_id`／`conversation_id` 以 API Key × 帳號命名空間雜湊、thread／window／installation／request id 帳號 scoping、`client_metadata` 與 `prompt_cache_key` scoping、下游憑證 Header 移除。

不套用的 Native 專屬處理：Codex OAuth transform、指紋收斂、工具名別名、namespace 攤平、legacy ingress 正規化、reasoning 正規化、Native 內部重試（invalid_encrypted_content、rejected field、compact fallback retry）。

錯誤回應沿用 Native 一般 OAuth 路徑的判定（`shouldFailoverOpenAIUpstreamResponse`、`handleFailoverSideEffects`、`handleErrorResponse`），兩個 executor 共用同一套帳號健康、冷卻、Retry-After 與臨時不可調度規則。

## 6. 端點相容性矩陣

| 端點／功能 | native | cliproxyapi | 說明 |
|------------|:------:|:-----------:|------|
| `POST /v1/responses`、`/responses`、`/backend-api/codex/responses`（SSE） | ✅ | ✅ | |
| 非串流 Responses | ✅ | ✅ | CPA 上游串流後聚合 |
| Tool Calling、Reasoning、Structured Output、Image Input、Service Tier | ✅ | ✅ | 由 CPA 協議處理 |
| `POST /responses/compact` 及別名 | ✅ | ✅ | 上游 `/responses/compact` |
| Usage（input／output／cached／reasoning tokens） | ✅ | ✅ | 由 Sub2API 自身串流解析計費 |
| Context Cancellation | ✅ | ✅ | 客戶端取消後套用相同排空時限 |
| HTTP 503／429／401／403 | ✅ | ✅ | Sub2API 錯誤流程 |
| 流內 503（輸出前） | ✅ | ✅ | CPA bootstrap（開啟時）或 Sub2API 輸出前守衛 |
| `previous_response_id` | ✅ | ⚠️ | CPA HTTP 路徑依上游設計刪除該欄位（需完整上下文） |
| 帳號測試 | ✅ | ✅ | 測試經實際 executor 執行並顯示 |
| WebSocket 入站（ctx_pool／passthrough／WS→HTTP bridge） | ✅ | ↩️ Native | Phase 1 明確保留 Native，記錄 `ws_client_transport_not_supported` |
| Native Responses WebSocket 上游 | ✅ | ❌ | 尚未支援 |
| Chat Completions／Anthropic Messages 經 Codex | ✅ | ↩️ Native | 未經 `Forward`，維持 Native |
| Images、Alpha Search、Model Discovery、Live／Realtime | ✅ | ↩️ Native | P2，維持 Native |

↩️ 表示「依文件定義使用 Native 原有路徑」，不會默默改用 CLIProxyAPI。

## 7. 設定、啟用、Canary 與回滾

### 設定（`config.yaml`）

```yaml
gateway:
  codex_executor:
    default: native            # native | cliproxyapi
    cliproxyapi:
      enabled: false           # 總開關
      stream_bootstrap_buffering: false
      stream_bootstrap_timeout_seconds: 0
      upstream_request_compression: false
```

環境變數：`GATEWAY_CODEX_EXECUTOR_DEFAULT`、`GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_ENABLED`、`GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_STREAM_BOOTSTRAP_BUFFERING`、`GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_STREAM_BOOTSTRAP_TIMEOUT_SECONDS`、`GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_UPSTREAM_REQUEST_COMPRESSION`。

選擇順序：帳號 `extra.codex_executor`（`inherit`｜`native`｜`cliproxyapi`）→ `default` → `native`。總開關關閉時一律 Native。升級後預設 Native，既有帳號行為不變，無需資料遷移。非 OpenAI OAuth／Setup Token 帳號設定為 `native`／`cliproxyapi` 會被 API 以 `INVALID_CODEX_EXECUTOR` 拒絕。

### 啟用步驟

1. 設定 `gateway.codex_executor.cliproxyapi.enabled: true`，維持 `default: native`，重啟。
2. 管理介面 → 帳號 → 編輯 OpenAI OAuth 帳號 → 「Codex Executor」選 `CLIProxyAPI`。帳號列表會顯示實際使用的 executor。
3. 帳號測試：測試輸出會顯示 `Codex Executor：cliproxyapi`。

### Canary

1. 建立專用分組，只放 1–2 個設為 `cliproxyapi` 的帳號，綁定測試用 API Key。
2. 以 `GET /api/v1/admin/ops/codex-executor`（權限 `ops.read`）觀察 `first_attempts` 與 `final`；同時檢查 `openai.codex_executor_attempt`／`openai.codex_executor_request_final` 結構化日誌。
3. 穩定後以批量編輯逐步擴大帳號範圍；或設 `default: cliproxyapi` 並將特定帳號設為 `native` 作為對照組。

### Session 安全

- HTTP 請求以「單次請求」為切換邊界：設定變更只影響之後的新請求；進行中的請求與串流不會改變 executor。
- 兩個 executor 的連線池完全分離；CLIProxyAPI Transport 以帳號為單位隔離，不同帳號不共用連線，Proxy 變更時舊連線立即淘汰。帳號變更事件（停用、刪除、憑證、Proxy、分組）會清理該帳號的 executor 連線。
- 不會在 503 時自動於 Native／CLIProxyAPI 之間切換。

### 回滾

- **單一或部分帳號**：管理介面（含批量編輯）將「Codex Executor」改為 `Sub2API Native` 或 `繼承全域設定`，下一個請求立即生效，無需重啟。
- **全部**：`gateway.codex_executor.cliproxyapi.enabled: false`（或 `GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_ENABLED=false`）並重啟，所有帳號回到 Native。
- 不需修改客戶端 Base URL、API Key，也不需重新匯入帳號。

## 8. 已知限制與後續工作

1. **Native WebSocket Executor（尚未支援）**：CPA 的 `CodexWebsocketsExecutor` 需要宿主提供長連線生命週期與 session 綁定；Phase 1 WS 入站維持 Native。後續需整合並以獨立測試覆蓋連線重用、session 綁定與帳號切換邊界。WS→HTTP Bridge 不視為等效替代。
2. **Chat Completions／Anthropic Messages 經 Codex 的相容路徑**：仍走 Native。
3. **`previous_response_id`**：CPA HTTP 路徑依上游設計刪除，客戶端需送完整上下文（Codex CLI 預設即如此）。
4. **Native 內部重試**（invalid_encrypted_content、rejected field、compact fallback retry）不在 CPA 路徑；CPA 路徑只依 Sub2API handler 的跨帳號故障轉移。
5. **指標為行程內計數器**：重啟歸零、多實例需分別讀取；高基數資訊只在結構化日誌。
6. **上游 Usage Reporter**：CPA 的 usage 記錄在行程內被丟棄（無 plugin），計費完全以 Sub2API 為準。
7. 真實上游 A/B 測試尚未執行（需合法授權帳號，見第 10 節）。

## 9. 相關修正：#9311 流內 503 未觸發臨時不可調度

獨立於 executor 的修正（Native 與 CLIProxyAPI 皆受益）：HTTP 503 與 HTTP 200 流內 `server_is_overloaded` 都被歸為「請求範圍容量降載」，原本只接受 model scope 規則，account／legacy scope 的臨時不可調度規則被靜默忽略。現在**管理員明確設定且命中**的規則不論 scope 皆生效；未設定規則時維持原本不改帳號健康的保護。

## 10. 503 A/B 測試方法

三組基準：

1. Sub2API Native（API Key → 只含 native 帳號的分組）
2. Sub2API 內 CLIProxyAPI Executor（API Key → 只含 cliproxyapi 帳號的分組；建議同一批帳號輪流切換，或帳號特性相近）
3. 獨立部署的官方 CLIProxyAPI Release（依其授權與支援方式自行部署、匯入自己合法擁有的帳號）

```bash
cd backend
go build -o codex-executor-bench ./cmd/codex-executor-bench
cat > targets.json <<'JSON'
[
  {"name": "sub2api-native", "base_url": "https://sub2api.example.com", "api_key_env": "BENCH_KEY_NATIVE"},
  {"name": "sub2api-cliproxyapi", "base_url": "https://sub2api.example.com", "api_key_env": "BENCH_KEY_CPA"},
  {"name": "official-cliproxyapi", "base_url": "http://127.0.0.1:8317", "api_key_env": "BENCH_KEY_OFFICIAL"}
]
JSON
export BENCH_KEY_NATIVE=... BENCH_KEY_CPA=... BENCH_KEY_OFFICIAL=...
export BENCH_ADMIN_AUTH=<受限管理員金鑰（需 ops.read）>
./codex-executor-bench -targets targets.json -model gpt-5.5 -requests 20 -interval 5s \
  -admin-url https://sub2api.example.com -admin-auth-header x-api-key
```

安全上限：每目標最多 200 次、間隔至少 1 秒、`max_output_tokens` ≤ 512、單一目標連續錯誤 5 次即停止。請求以 round-robin 交錯，使三組在相同時間窗與網路條件下受測。

### 判讀方式

| 觀察 | 解讀 |
|------|------|
| CPA 的「首次上游 503 比例」明顯低於 Native（伺服端差分） | 上游拒絕率可能與 Native 執行層的請求形態有關 |
| 首次 503 比例相近，但 CPA／Native 的「最終 503 比例」不同 | 差異來自錯誤恢復（bootstrap、故障轉移），不是上游拒絕率降低 |
| 兩個 Sub2API executor 都高，官方 CLIProxyAPI 低 | 問題可能在 Sub2API 共用 Gateway、帳號池調度、或被排除的 Transport／身分元件 |
| 三組都高 | 傾向上游服務或帳號狀態問題 |
| 只有特定帳號高 | 帳號層級問題（方案、標記、Proxy 品質） |

**不要把最終成功率的提升解讀為上游拒絕率下降**；必須同時比較首次上游 503 比例。

## 11. 更新 CLIProxyAPI

```bash
git fetch cliproxyapi <tag-or-commit>
git subtree pull --prefix=backend/third_party/cliproxyapi cliproxyapi <commit> --squash
# 更新 codexadapter.UpstreamCommit／UpstreamVersion
cd backend/third_party/cliproxyapi
go test ./sdk/sub2api/... ./sdk/httptransport/ ./internal/runtime/executor/helps/
go test -run Codex ./internal/runtime/executor/
cd ../..
go mod tidy && go build ./...
go test -tags=unit ./internal/service/ -run 'CodexExecutor|CapacityShed'
go test -tags=unit ./cmd/codex-executor-bench/
```

若 Patch 衝突：Patch 0001 是兩處以 `httptransport.ExclusiveRoundTripper(ctx)` 判斷的早退；Patch 0002 只新增檔案。另需檢查 Adapter 依賴的上游符號（`executor.NewCodexExecutor`、`cliproxyexecutor.Options`、`config.Codex.*`、`handlers.BuildOpenAIResponsesStream*Chunk`）是否變更。
