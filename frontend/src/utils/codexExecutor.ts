// Codex Executor（native / cliproxyapi）帳號級設定工具。
// 後端欄位：accounts.extra.codex_executor，取值 inherit（缺省）| native | cliproxyapi。

export type CodexExecutorMode = 'inherit' | 'native' | 'cliproxyapi'

export const CODEX_EXECUTOR_EXTRA_KEY = 'codex_executor'

const VALID_MODES: readonly CodexExecutorMode[] = ['inherit', 'native', 'cliproxyapi']

export function resolveCodexExecutorMode(extra?: Record<string, unknown> | null): CodexExecutorMode {
  const raw = extra?.[CODEX_EXECUTOR_EXTRA_KEY]
  if (typeof raw !== 'string') return 'inherit'
  const value = raw.trim().toLowerCase() as CodexExecutorMode
  return VALID_MODES.includes(value) ? value : 'inherit'
}

// inherit 不落鍵，避免既有帳號因編輯而產生多餘欄位。
export function applyCodexExecutorMode(extra: Record<string, unknown>, mode: CodexExecutorMode): void {
  if (mode === 'native' || mode === 'cliproxyapi') {
    extra[CODEX_EXECUTOR_EXTRA_KEY] = mode
  } else {
    delete extra[CODEX_EXECUTOR_EXTRA_KEY]
  }
}

export function isCodexExecutorEligible(platform?: string, type?: string): boolean {
  return platform === 'openai' && (type === 'oauth' || type === 'setup-token')
}

export interface CodexExecutorGlobalSettings {
  default: string
  cliproxyapi_enabled: boolean
}

// 依「帳號覆寫 → 全域預設 → native」與總開關計算實際使用的 executor。
export function effectiveCodexExecutor(
  platform: string | undefined,
  type: string | undefined,
  extra: Record<string, unknown> | null | undefined,
  global: CodexExecutorGlobalSettings | null | undefined
): 'native' | 'cliproxyapi' | null {
  if (!isCodexExecutorEligible(platform, type)) return null
  const mode = resolveCodexExecutorMode(extra)
  const requested = mode === 'inherit' ? (global?.default === 'cliproxyapi' ? 'cliproxyapi' : 'native') : mode
  if (requested === 'cliproxyapi' && !global?.cliproxyapi_enabled) return 'native'
  return requested
}

type Translate = (key: string) => string

export function buildCodexExecutorModeOptions(t: Translate) {
  return [
    { value: 'inherit' as CodexExecutorMode, label: t('admin.accounts.openai.codexExecutorInherit') },
    { value: 'native' as CodexExecutorMode, label: t('admin.accounts.openai.codexExecutorNative') },
    { value: 'cliproxyapi' as CodexExecutorMode, label: t('admin.accounts.openai.codexExecutorCLIProxyAPI') }
  ]
}
