package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCodexExecutorConfigDefaultsKeepNative(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, CodexExecutorNative, cfg.Gateway.CodexExecutor.NormalizedDefault())
	require.False(t, cfg.Gateway.CodexExecutor.CLIProxyAPI.Enabled, "upgrades must not enable CLIProxyAPI")
	require.False(t, cfg.Gateway.CodexExecutor.CLIProxyAPI.StreamBootstrapBuffering)
	require.Zero(t, cfg.Gateway.CodexExecutor.CLIProxyAPI.StreamBootstrapTimeoutSeconds)
}

func TestCodexExecutorConfigEnvironmentOverrides(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("GATEWAY_CODEX_EXECUTOR_DEFAULT", "cliproxyapi")
	t.Setenv("GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_ENABLED", "true")
	t.Setenv("GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_STREAM_BOOTSTRAP_BUFFERING", "true")
	t.Setenv("GATEWAY_CODEX_EXECUTOR_CLIPROXYAPI_STREAM_BOOTSTRAP_TIMEOUT_SECONDS", "20")
	cfg, err := Load()
	require.NoError(t, err)
	require.Equal(t, CodexExecutorCLIProxyAPI, cfg.Gateway.CodexExecutor.NormalizedDefault())
	require.True(t, cfg.Gateway.CodexExecutor.CLIProxyAPI.Enabled)
	require.True(t, cfg.Gateway.CodexExecutor.CLIProxyAPI.StreamBootstrapBuffering)
	require.Equal(t, 20, cfg.Gateway.CodexExecutor.CLIProxyAPI.StreamBootstrapTimeoutSeconds)
}

func TestCodexExecutorConfigValidation(t *testing.T) {
	resetViperWithJWTSecret(t)
	cfg, err := Load()
	require.NoError(t, err)
	cfg.Gateway.CodexExecutor.Default = "bogus"
	require.EqualError(t, cfg.Validate(), "gateway.codex_executor.default must be one of native|cliproxyapi")
	cfg.Gateway.CodexExecutor.Default = "native"
	cfg.Gateway.CodexExecutor.CLIProxyAPI.StreamBootstrapTimeoutSeconds = -1
	require.EqualError(t, cfg.Validate(), "gateway.codex_executor.cliproxyapi.stream_bootstrap_timeout_seconds must be non-negative")
}
