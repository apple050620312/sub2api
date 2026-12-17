# 面板自訂 CSS 使用說明

自訂 CSS 是管理員功能。儲存後會在內建樣式之後載入，所有使用者與管理員看到的面板都會套用。

## 開啟編輯器

1. 以管理員身分登入。
2. 開啟 **服務管理 → 外觀**。
3. 啟用樣式，編輯 CSS，按 **預覽** 在目前瀏覽器測試。
4. 確認結果後按 **儲存**。

編輯器接受最多 256 KiB 的 UTF-8 CSS。**匯入**可讀取本機 `.css` 檔案，**匯出**會下載目前草稿。預覽只影響目前瀏覽器，儲存前不會讓其他人看到。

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
