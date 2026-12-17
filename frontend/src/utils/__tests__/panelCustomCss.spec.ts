import { afterEach, describe, expect, it } from 'vitest'
import { loadPanelCustomCss, previewPanelCustomCss, reloadPanelCustomCss, stopPanelCustomCssPreview } from '../panelCustomCss'

afterEach(() => {
  document.querySelectorAll('#panel-custom-css, #panel-custom-css-pending, [data-panel-custom-css-preview]').forEach(element => element.remove())
  window.history.replaceState({}, '', '/')
})

describe('panel custom CSS', () => {
  it('previews a draft locally and restores the published stylesheet', () => {
    loadPanelCustomCss()
    const published = document.getElementById('panel-custom-css') as HTMLLinkElement
    expect(published.href).toContain('/api/v1/settings/custom.css')
    previewPanelCustomCss('.card { color: red }')
    expect(published.disabled).toBe(true)
    expect(document.getElementById('panel-custom-css-preview')?.textContent).toContain('color: red')
    stopPanelCustomCssPreview()
    expect(published.disabled).toBe(false)
    expect(document.getElementById('panel-custom-css-preview')).toBeNull()
  })

  it('keeps the previous stylesheet when a reload fails and replaces it after success', () => {
    loadPanelCustomCss()
    const published = document.getElementById('panel-custom-css')
    reloadPanelCustomCss()
    document.getElementById('panel-custom-css-pending')!.dispatchEvent(new Event('error'))
    expect(document.getElementById('panel-custom-css')).toBe(published)
    reloadPanelCustomCss()
    const replacement = document.getElementById('panel-custom-css-pending')!
    replacement.dispatchEvent(new Event('load'))
    expect(document.getElementById('panel-custom-css')).toBe(replacement)
    expect(published?.isConnected).toBe(false)
  })

  it('previews multiple stylesheets in order, with each import at the start of its own sheet', () => {
    loadPanelCustomCss()
    previewPanelCustomCss(['.card { color: blue }', '@import url("theme.css"); .card { color: red }'])
    const previews = [...document.querySelectorAll('[data-panel-custom-css-preview]')]
    expect(previews.map(element => element.textContent)).toEqual(['.card { color: blue }', '@import url("theme.css"); .card { color: red }'])
    stopPanelCustomCssPreview()
    expect(document.querySelectorAll('[data-panel-custom-css-preview]')).toHaveLength(0)
  })

  it('does not load saved CSS when using the recovery link', () => {
    window.history.replaceState({}, '', '/admin/service-center?disable_custom_css=1')
    loadPanelCustomCss()
    reloadPanelCustomCss()
    expect(document.getElementById('panel-custom-css')).toBeNull()
    expect(document.getElementById('panel-custom-css-pending')).toBeNull()
  })
})
