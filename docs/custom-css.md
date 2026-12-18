# 面板自訂 CSS 使用說明

自訂 CSS 是管理員功能。儲存後會在內建樣式之後載入，所有使用者與管理員看到的面板都會套用。

## 開啟編輯器

1. 以管理員身分登入，開啟 **服務管理 → 外觀**。
2. 按 **新增文件**，或使用 **導入文件** 一次選擇多個 `.css` 檔案。
3. 選擇檔案後可修改名稱與內容，並使用每個檔案旁的開關決定是否套用。
4. 用上下箭頭排列檔案，按 **預覽** 在目前瀏覽器測試。
5. 開啟總開關，確認結果後按 **保存**，所有使用者的面板就會套用。

最多可保存 64 個檔案；每個 UTF-8 CSS 檔案最多 256 KiB，全部檔案合計最多 1 MiB。**導出當前文件**會下載目前選中的草稿。刪除檔案和調整順序都要按 **保存** 才會生效；預覽只影響目前瀏覽器，會依序顯示已啟用的檔案。原本單一 CSS 的設定會自動保留為一個檔案。

內建的「深色與淺色」主題預設停用。啟用該檔案和總開關並保存後，主題會隨面板的淺色／深色模式切換，涵蓋側欄、標頭、按鈕、表單、表格和對話框。它可像其他檔案一樣編輯、移動、導出或刪除；你也可以將自己的覆寫檔放在它下面。主題的英數字使用 Host Grotesk，簡體中文使用 Noto Sans SC（思源黑體簡體）；無法載入字型時會改用系統字型。

更新程式時，若已保存的內建主題仍與舊版預設內容完全相同，系統會使用新版主題並保留原本的開關、名稱及順序。自行修改過的內容和已刪除的檔案不會被覆蓋或還原。

內建主題的深色與淺色模式都使用一致的圓角；開關保留易於辨識的膠囊形外觀。

內建主題的顏色、圓角與陰影都集中在檔案開頭的 `--design-*` 變數，`:root` 為淺色、`html.dark` 為深色。面板原本的青綠強調色（`primary`）與冷灰色（`gray`、`dark`）utility 都會對應到這些變數，因此整個面板只會出現一種強調色與一組中性色。要調整配色時，建議在主題下方新增一個檔案，只覆寫需要的變數：

```css
:root { --design-accent: #0f766e; --design-accent-text: #0f766e; --design-accent-soft: #e6f4f2; --design-accent-line: #a7d8d1; }
html.dark { --design-accent: #5eead4; --design-accent-text: #5eead4; --design-accent-soft: #10201f; --design-accent-line: #2f5f59; }
```

| 變數 | 用途 |
| --- | --- |
| `--design-bg`、`--design-surface`、`--design-raised`、`--design-hover` | 頁面底色、次要底色（表頭、分頁籤）、卡片與輸入框、hover 與選取底色 |
| `--design-text`、`--design-secondary`、`--design-muted`、`--design-faint` | 主要文字、次要文字、說明文字、停用與最次要的提示 |
| `--design-line`、`--design-line-strong` | 一般邊框與分隔線、hover 時的邊框 |
| `--design-accent`、`--design-accent-text`、`--design-accent-soft`、`--design-accent-line`、`--design-action-text` | 主要按鈕與進度條、連結與圖示、選取與強調底色、強調邊框、主要按鈕文字 |
| `--design-focus` | 鍵盤焦點外框與焦點環 |
| `--design-danger`、`--design-success`、`--design-warning` | 危險、成功、警告按鈕與輸入錯誤邊框 |
| `--design-card-radius`、`--design-control-radius`、`--design-shadow` | 卡片與面板圓角、按鈕與輸入框圓角、浮動元素陰影 |

卡片、面板與彈窗統一使用 `--design-card-radius`（`rounded-full` 的膠囊與頭像不受影響）；一般版面元素不帶陰影，只有選單、提示和彈窗這類浮動元素使用 `--design-shadow`。

## 檔案順序與優先級

樣式檔由列表最上方開始依序載入，越下面越晚載入。當選擇器的權重相同時，後載入的規則會覆蓋先前的規則。CSS 原本的權重規則仍然適用：較精確的選擇器或 `!important` 可能蓋過後載入的規則。

例如可把基礎主題放在第一個檔案，個人覆寫放在第二個檔案：

```css
/* 01-theme.css */
.btn-primary { background: #2e5bff; }
```

```css
/* 02-overrides.css：與上方選擇器權重相同，因此會顯示綠色 */
.btn-primary { background: #0f766e; }
```

每個檔案獨立載入，可各自使用置於檔案開頭的 `@import`。外部資源仍受站台的內容安全政策與瀏覽器限制。

編輯器下方會顯示救援連結，網址包含 `disable_custom_css=1`。如果已儲存的樣式把導覽或按鈕藏起來，請開啟這個連結，再停用或修改樣式。

## 選擇器怎麼寫

優先使用 Sub2API 已有的共用 class、語意屬性和本功能提供的頁面標記。服務管理頁使用 `data-panel="service-management"`，各分頁使用 `data-panel-section`：

```css
/* 應用程式外框 */
.sidebar { background: #101827; }
.sidebar-link-active { color: #7dd3fc; }

/* 共用控制項 */
.btn-primary { border-radius: 999px; }
.input { border-radius: 0.75rem; }

/* 服務管理與服務中心 */
[data-panel="service-management"] {
  max-width: 1280px;
  margin-inline: auto;
}

[data-panel-section="appearance"] .input {
  font-family: ui-monospace, monospace;
}
```

使用頁面或元件標記，比依賴深層 DOM 結構穩定。不要依賴 Vue 產生的屬性、元素順序或畫面上的文字位置；如果缺少穩定標記，應先提出需求再寫長期主題。

## 修改或隱藏控制項

可以用 `display: none` 隱藏非必要控制項，但要確認不會讓使用者失去必要操作：

```css
/* 隱藏頁首的文件連結 */
header a[href*="docs"] {
  display: none !important;
}
```

Tailwind utility 的優先權較高時才使用 `!important`，並且只加在需要覆寫的宣告上。

## 淺色與深色主題

深色模式會在根元素加上 `dark` class。建議使用 CSS 變數，同時定義兩種模式：

```css
:root {
  --theme-accent: #0f766e;
  --theme-surface: #ffffff;
  --theme-text: #172033;
}

.dark {
  --theme-accent: #5eead4;
  --theme-surface: #10201f;
  --theme-text: #e6fffb;
}

.card,
[data-panel="service-management"] section {
  background: var(--theme-surface) !important;
  color: var(--theme-text);
}

.btn-primary {
  background: var(--theme-accent) !important;
}
```

## 安全與相容性

自訂 CSS 會以 `text/css` 回應，不會當成 HTML 或 JavaScript 執行。不要貼上 `<style>`、`<script>` 或 JavaScript。樣式是全站套用，儲存前請同時檢查使用者頁面和管理員頁面。

更新 Sub2API 後，請檢查路由、頁面標記和共用 class 是否仍存在。自訂 CSS 只改變面板呈現，不會改變後端權限，也不會從 API 回應中刪除資料。
