# 面板自定义 CSS 使用说明

自定义 CSS 是管理员功能。保存后会在内建样式之后加载，所有用户与管理员看到的面板都会套用。

## 开启编辑器

1. 以管理员身分登录，开启 **服务管理 → 外观**。
2. 按 **新增文件**，或使用 **导入文件** 一次选择多个 `.css` 文件。
3. 选择文件后可修改名称与内容，并使用每个文件旁的开关决定是否套用。
4. 用上下箭头排列文件，按 **预览** 在目前浏览器测试。
5. 开启总开关，确认结果后按 **保存**，所有用户的面板就会套用。

最多可保存 64 个文件；每个 UTF-8 CSS 文件最多 256 KiB，全部文件合计最多 1 MiB。**导出当前文件**会下载目前选中的草稿。删除文件和调整顺序都要按 **保存** 才会生效；预览只影响目前浏览器，会依序显示已启用的文件。原本单一 CSS 的设置会自动保留为一个文件。

内建的「深色与浅色」主题默认停用。启用该文件和总开关并保存后，主题会随面板的浅色／深色模式切换，涵盖侧栏、标头、按钮、表单、表格和对话框。它可像其他文件一样编辑、移动、导出或删除；你也可以将自己的覆写档放在它下面。主题的英数字使用 Host Grotesk，简体中文使用 Noto Sans SC（思源黑体简体）；无法加载字型时会改用系统字型。

更新程序时，若已保存的内建主题仍与旧版默认内容完全相同，系统会使用新版主题并保留原本的开关、名称及顺序。自行修改过的内容和已删除的文件不会被覆盖或还原。

内建主题的深色与浅色模式都使用一致的圆角；开关保留易于辨识的胶囊形外观。

内建主题的颜色、圆角与阴影都集中在文件开头的 `--design-*` 变量，`:root` 为浅色、`html.dark` 为深色。面板原本的青绿强调色（`primary`）与冷灰色（`gray`、`dark`）utility 都会对应到这些变量，因此整个面板只会出现一种强调色与一组中性色。要调整配色时，建议在主题下方新增一个文件，只覆写需要的变量：

```css
:root { --design-accent: #0f766e; --design-accent-text: #0f766e; --design-accent-soft: #e6f4f2; --design-accent-line: #a7d8d1; }
html.dark { --design-accent: #5eead4; --design-accent-text: #5eead4; --design-accent-soft: #10201f; --design-accent-line: #2f5f59; }
```

| 变量 | 用途 |
| --- | --- |
| `--design-bg`、`--design-surface`、`--design-raised`、`--design-hover` | 页面底色、次要底色（表头、分标签页）、卡片与输入框、hover 与选取底色 |
| `--design-text`、`--design-secondary`、`--design-muted`、`--design-faint` | 主要文字、次要文字、说明文字、停用与最次要的提示 |
| `--design-line`、`--design-line-strong` | 一般边框与分隔线、hover 时的边框 |
| `--design-accent`、`--design-accent-text`、`--design-accent-soft`、`--design-accent-line`、`--design-action-text` | 主要按钮与进度条、链接与图示、选取与强调底色、强调边框、主要按钮文字 |
| `--design-focus` | 键盘焦点外框与焦点环 |
| `--design-danger`、`--design-success`、`--design-warning` | 危险、成功、警告按钮与输入错误边框 |
| `--design-card-radius`、`--design-control-radius`、`--design-shadow` | 卡片与面板圆角、按钮与输入框圆角、浮动元素阴影 |

卡片、面板与弹窗统一使用 `--design-card-radius`（`rounded-full` 的胶囊与头像不受影响）；一般版面元素不带阴影，只有菜单、提示和弹窗这类浮动元素使用 `--design-shadow`。

## 文件顺序与优先级

样式档由列表最上方开始依序加载，越下面越晚加载。当选择器的权重相同时，后加载的规则会覆盖先前的规则。CSS 原本的权重规则仍然适用：较精确的选择器或 `!important` 可能盖过后加载的规则。

例如可把基础主题放在第一个文件，个人覆写放在第二个文件：

```css
/* 01-theme.css */
.btn-primary { background: #2e5bff; }
```

```css
/* 02-overrides.css：与上方选择器权重相同，因此会显示绿色 */
.btn-primary { background: #0f766e; }
```

每个文件独立加载，可各自使用置于文件开头的 `@import`。外部资源仍受站台的内容安全政策与浏览器限制。

编辑器下方会显示救援链接，网址包含 `disable_custom_css=1`。如果已保存的样式把导览或按钮藏起来，请开启这个链接，再停用或修改样式。

## 选择器怎么写

优先使用 Sub2API 已有的共用 class、语意属性和本功能提供的页面标记。服务管理页使用 `data-panel="service-management"`，各分页使用 `data-panel-section`：

```css
/* 应用程序外框 */
.sidebar { background: #101827; }
.sidebar-link-active { color: #7dd3fc; }

/* 共用控制项 */
.btn-primary { border-radius: 999px; }
.input { border-radius: 0.75rem; }

/* 服务管理与服务中心 */
[data-panel="service-management"] {
  max-width: 1280px;
  margin-inline: auto;
}

[data-panel-section="appearance"] .input {
  font-family: ui-monospace, monospace;
}
```

使用页面或元件标记，比依赖深层 DOM 结构稳定。不要依赖 Vue 产生的属性、元素顺序或画面上的文字位置；如果缺少稳定标记，应先提出需求再写长期主题。

## 修改或隐藏控制项

可以用 `display: none` 隐藏非必要控制项，但要确认不会让用户失去必要操作：

```css
/* 隐藏页首的文件链接 */
header a[href*="docs"] {
  display: none !important;
}
```

Tailwind utility 的优先权较高时才使用 `!important`，并且只加在需要覆写的宣告上。

## 浅色与深色主题

深色模式会在根元素加上 `dark` class。建议使用 CSS 变量，同时定义两种模式：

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

## 安全与兼容性

自定义 CSS 会以 `text/css` 响应，不会当成 HTML 或 JavaScript 执行。不要贴上 `<style>`、`<script>` 或 JavaScript。样式是全站套用，保存前请同时检查用户页面和管理员页面。

更新 Sub2API 后，请检查路由、页面标记和共用 class 是否仍存在。自定义 CSS 只改变面板呈现，不会改变后端权限，也不会从 API 响应中删除数据。
