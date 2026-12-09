import { describe, expect, it } from 'vitest'
import {
  applyCodexExecutorMode,
  effectiveCodexExecutor,
  isCodexExecutorEligible,
  resolveCodexExecutorMode
} from '../codexExecutor'

describe('codexExecutor', () => {
  it('resolves account mode with inherit fallback', () => {
    expect(resolveCodexExecutorMode(undefined)).toBe('inherit')
    expect(resolveCodexExecutorMode({ codex_executor: 'CLIProxyAPI' })).toBe('cliproxyapi')
    expect(resolveCodexExecutorMode({ codex_executor: 'native' })).toBe('native')
    expect(resolveCodexExecutorMode({ codex_executor: 'bogus' })).toBe('inherit')
    expect(resolveCodexExecutorMode({ codex_executor: true })).toBe('inherit')
  })

  it('does not persist inherit', () => {
    const extra: Record<string, unknown> = { codex_executor: 'native' }
    applyCodexExecutorMode(extra, 'inherit')
    expect(extra).not.toHaveProperty('codex_executor')
    applyCodexExecutorMode(extra, 'cliproxyapi')
    expect(extra.codex_executor).toBe('cliproxyapi')
  })

  it('only OpenAI OAuth / setup-token accounts are eligible', () => {
    expect(isCodexExecutorEligible('openai', 'oauth')).toBe(true)
    expect(isCodexExecutorEligible('openai', 'setup-token')).toBe(true)
    expect(isCodexExecutorEligible('openai', 'apikey')).toBe(false)
    expect(isCodexExecutorEligible('anthropic', 'oauth')).toBe(false)
  })

  it('computes effective executor with account override, global default and kill switch', () => {
    const on = { default: 'native', cliproxyapi_enabled: true }
    const off = { default: 'cliproxyapi', cliproxyapi_enabled: false }
    expect(effectiveCodexExecutor('openai', 'oauth', {}, on)).toBe('native')
    expect(effectiveCodexExecutor('openai', 'oauth', { codex_executor: 'cliproxyapi' }, on)).toBe('cliproxyapi')
    expect(effectiveCodexExecutor('openai', 'oauth', {}, { default: 'cliproxyapi', cliproxyapi_enabled: true })).toBe('cliproxyapi')
    expect(effectiveCodexExecutor('openai', 'oauth', { codex_executor: 'cliproxyapi' }, off)).toBe('native')
    expect(effectiveCodexExecutor('openai', 'apikey', { codex_executor: 'cliproxyapi' }, on)).toBeNull()
  })
})
