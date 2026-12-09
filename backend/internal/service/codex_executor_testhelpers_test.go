//go:build unit

package service

// setCLIProxyAPICodexExecutor 替換 CLIProxyAPI executor（測試用）。
func (s *OpenAIGatewayService) setCLIProxyAPICodexExecutor(executor CodexExecutor) {
	codexExecutorRegistryMu.Lock()
	defer codexExecutorRegistryMu.Unlock()
	s.codexExecutors = &codexExecutorRegistry{cliproxyapi: executor}
}

// resetCodexExecutorMetricsForTest 重置統計（僅測試）。
func resetCodexExecutorMetricsForTest() {
	codexExecutorMetrics = newCodexExecutorMetricsRegistry()
}
