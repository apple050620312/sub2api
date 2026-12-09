# Sub2API patches on top of CLIProxyAPI

This directory is a `git subtree` of
<https://github.com/router-for-me/CLIProxyAPI>, pinned to release **v8.1.19**,
commit `44c9b4e06f50259502dde8ff106c9614b35180b4`.

Sub2API embeds the original CLIProxyAPI Codex executor
(`internal/runtime/executor.CodexExecutor`) in-process. Only the packages
reachable from `sdk/sub2api/codexadapter` are compiled into Sub2API; no other
upstream file is deleted or rewritten, so `git subtree pull` stays cheap.

Upstream license: MIT (see `LICENSE` in this directory). All upstream copyright
notices are preserved unchanged.

## Patch list

| ID | Files | Kind | Why |
|----|-------|------|-----|
| 0001 | `sdk/httptransport/exclusive.go` (new), `internal/runtime/executor/helps/utls_client.go`, `internal/runtime/executor/helps/proxy_helpers.go` | Small behavioural hook (2 early returns) | Lets the host inject an *exclusive* `http.RoundTripper`. When present it wins over uTLS fingerprinting, per-credential proxy pools, the global proxy and the direct-connection fallback. Sub2API uses it to send traffic through a standard `crypto/tls` transport bound to the account's own proxy; an invalid proxy fails the request instead of falling back to a direct connection. Without the context value, upstream behaviour is unchanged. |
| 0002 | `sdk/sub2api/codexadapter/*` (new package) | Public adapter | Exposes the internal Codex executor to a host that owns credential selection, OAuth refresh, scheduling, retries and billing. It builds a per-execution `cliproxyauth.Auth` from the host-selected credential (no auth manager, store, refresh loop or scheduler is created), forces `disable-codex-cloaking: true` and `disable-image-generation: passthrough`, strips downstream credential headers, and maps executor errors to a structured `UpstreamError` using the executor's own error interfaces. |
| 0003 | `SUB2API_PATCHES.md` (this file) | Docs | Patch inventory. |

## Updating to a newer upstream

```bash
# from the Sub2API repository root
git fetch cliproxyapi <tag-or-commit>
git subtree pull --prefix=backend/third_party/cliproxyapi cliproxyapi <commit> --squash
# then update UpstreamCommit / UpstreamVersion in sdk/sub2api/codexadapter/adapter.go
cd backend/third_party/cliproxyapi
go test ./sdk/sub2api/... ./sdk/httptransport/ ./internal/runtime/executor/helps/
go test -run Codex ./internal/runtime/executor/
cd ../..   # backend
go mod tidy && go build ./...
go test -tags=unit ./internal/pkg/cliproxyexec/ ./internal/service/ -run 'CodexExecutor|CLIProxyAPI|CapacityShed'
```

If a patch conflicts, re-apply it by hand: patch 0001 is two early returns
guarded by `httptransport.ExclusiveRoundTripper(ctx)`; patch 0002 only adds
files.
