import { buildApiUrl } from '@/api/url'

const linkId = 'panel-custom-css'
const previewId = 'panel-custom-css-preview'
const pendingId = 'panel-custom-css-pending'

function bypassCustomCss(): boolean {
  return new URLSearchParams(window.location.search).get('disable_custom_css') === '1'
}

/** Load after the application stylesheet so administrator rules can override it. */
export function loadPanelCustomCss(): void {
  if (bypassCustomCss() || document.getElementById(linkId)) return
  const link = document.createElement('link')
  link.id = linkId
  link.rel = 'stylesheet'
  link.href = buildApiUrl('/settings/custom.css')
  document.head.appendChild(link)
}

/** Preview only in this browser; no other visitor sees an unsaved draft. */
export function previewPanelCustomCss(css: string | string[]): void {
  const link = document.getElementById(linkId) as HTMLLinkElement | null
  if (link) link.disabled = true
  document.querySelectorAll(`[data-${previewId}]`).forEach(element => element.remove())
  for (const [index, content] of (Array.isArray(css) ? css : [css]).entries()) {
    const style = document.createElement('style')
    if (index === 0) style.id = previewId
    style.setAttribute(`data-${previewId}`, '')
    style.textContent = content
    document.head.appendChild(style)
  }
}

export function stopPanelCustomCssPreview(): void {
  document.querySelectorAll(`[data-${previewId}]`).forEach(element => element.remove())
  const link = document.getElementById(linkId) as HTMLLinkElement | null
  if (link) link.disabled = false
}

/** Fetch the freshly saved stylesheet without reloading the page. */
export function reloadPanelCustomCss(): void {
  stopPanelCustomCssPreview()
  if (bypassCustomCss()) return
  document.getElementById(pendingId)?.remove()
  const old = document.getElementById(linkId)
  const link = document.createElement('link')
  link.id = pendingId
  link.rel = 'stylesheet'
  link.href = `${buildApiUrl('/settings/custom.css')}?v=${Date.now()}`
  link.addEventListener('load', () => {
    old?.remove()
    link.id = linkId
  }, { once: true })
  link.addEventListener('error', () => link.remove(), { once: true })
  document.head.appendChild(link)
}
