// Package codexadapter exposes the unmodified CLIProxyAPI Codex executor to an
// embedding host (Sub2API) that owns credential selection, OAuth refresh,
// scheduling, retries, and billing.
//
// Sub2API patch (see third_party/cliproxyapi/SUB2API_PATCHES.md, patch 0002).
//
// The adapter injects, per execution:
//   - the credential the host already selected (no CLIProxyAPI auth manager,
//     auth store, refresh loop, or scheduler is created);
//   - a host-owned exclusive http.RoundTripper (standard TLS, host proxy);
//   - the real downstream client headers.
//
// Everything else - request building, protocol translation, payload
// normalization, SSE processing, bootstrap buffering, compact, and error
// classification - runs through the original executor code paths.
package codexadapter

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/httptransport"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"

	// Registers the built-in protocol translators (openai-response <-> codex).
	_ "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator/builtin"
)

// UpstreamCommit is the pinned CLIProxyAPI upstream commit this adapter targets.
const UpstreamCommit = "44c9b4e06f50259502dde8ff106c9614b35180b4"

// UpstreamVersion is the CLIProxyAPI release tag of UpstreamCommit.
const UpstreamVersion = "v8.1.19"

// DefaultBaseURL is the ChatGPT Codex backend used by the original executor.
const DefaultBaseURL = "https://chatgpt.com/backend-api/codex"

// Options configures the executor behaviour that CLIProxyAPI exposes through
// its own config file. Identity cloaking and image tool injection are always
// disabled: the host forwards real client identity and owns image policy.
type Options struct {
	// StreamBootstrapBuffering enables the original pre-output bootstrap buffer
	// that turns an in-stream overload rejection into a status error before the
	// response is committed (codex.stream-bootstrap-buffering).
	StreamBootstrapBuffering bool
	// StreamBootstrapTimeout bounds the bootstrap buffer (codex.stream-bootstrap-timeout).
	StreamBootstrapTimeout time.Duration
	// UpstreamRequestCompression enables zstd request bodies (codex.upstream-request-compression).
	UpstreamRequestCompression bool
}

// Executor wraps one CLIProxyAPI CodexExecutor instance.
type Executor struct {
	cfg  *config.Config
	http *executor.CodexExecutor
}

// New builds an executor with an isolated, in-memory CLIProxyAPI config.
// No files are read, no auth directory is created, and no background
// refresh, model updater, or usage persistence is started.
func New(opts Options) *Executor {
	cfg := &config.Config{}
	cfg.Codex.DisableCodexCloaking = true
	cfg.Codex.StreamBootstrapBuffering = opts.StreamBootstrapBuffering
	if opts.StreamBootstrapTimeout > 0 {
		cfg.Codex.StreamBootstrapTimeout = opts.StreamBootstrapTimeout.String()
	}
	cfg.Codex.UpstreamRequestCompression = opts.UpstreamRequestCompression
	// Never inject or strip image_generation tools: the host enforces image
	// permissions and billing before the request reaches the executor.
	cfg.DisableImageGeneration = config.DisableImageGenerationPassthrough
	return &Executor{cfg: cfg, http: executor.NewCodexExecutor(cfg)}
}

// Credential is the host-selected credential for exactly one execution.
type Credential struct {
	// ID is the host account identifier (used only for executor-local state keys).
	ID string
	// Label is a non-secret display label.
	Label string
	// AccessToken is the currently valid OAuth access token owned by the host.
	AccessToken string
	// ChatGPTAccountID is the ChatGPT workspace/account id (Chatgpt-Account-Id).
	ChatGPTAccountID string
	// BaseURL overrides DefaultBaseURL (tests only in production deployments).
	BaseURL string
}

// Request describes one Responses execution in the downstream OpenAI
// Responses format; the executor performs its own Codex translation.
type Request struct {
	Credential Credential
	// Model is the upstream model after host business model mapping.
	Model string
	// RequestedModel is the model the client asked for.
	RequestedModel string
	// Payload is the downstream Responses request body after host business
	// processing (model mapping, policy filters) and before any native-executor
	// Codex transformation.
	Payload []byte
	// Stream reports whether the downstream client expects SSE.
	Stream bool
	// Compact routes to /responses/compact (non-streaming).
	Compact bool
	// Headers are the real downstream client headers.
	Headers http.Header
	// RoundTripper is the host-owned transport (required).
	RoundTripper http.RoundTripper
	// RequestID is the host request identifier.
	RequestID string
	// RequestPath is the inbound path (e.g. /v1/responses).
	RequestPath string
}

// Response is a non-streaming result in the Responses format.
type Response struct {
	Payload    []byte
	Headers    http.Header
	Incomplete bool
}

// Chunk is one streaming unit: a Responses SSE frame (including its trailing
// newline) or a terminal error.
type Chunk struct {
	Payload    []byte
	Incomplete bool
	Err        error
}

// StreamResult carries upstream headers and the chunk channel.
type StreamResult struct {
	Headers http.Header
	Chunks  <-chan Chunk
}

// ErrMissingTransport is returned when the host did not inject a transport.
var ErrMissingTransport = errors.New("codexadapter: host RoundTripper is required")

// ErrMissingCredential is returned when the host did not provide an access token.
var ErrMissingCredential = errors.New("codexadapter: access token is required")

func (e *Executor) prepare(ctx context.Context, in Request) (context.Context, *cliproxyauth.Auth, cliproxyexecutor.Request, cliproxyexecutor.Options, error) {
	if in.RoundTripper == nil {
		return ctx, nil, cliproxyexecutor.Request{}, cliproxyexecutor.Options{}, ErrMissingTransport
	}
	if strings.TrimSpace(in.Credential.AccessToken) == "" {
		return ctx, nil, cliproxyexecutor.Request{}, cliproxyexecutor.Options{}, ErrMissingCredential
	}
	ctx = httptransport.WithExclusiveRoundTripper(ctx, in.RoundTripper)
	auth := &cliproxyauth.Auth{
		ID:       "sub2api:" + strings.TrimSpace(in.Credential.ID),
		Provider: "codex",
		Label:    in.Credential.Label,
		Status:   cliproxyauth.StatusActive,
		Attributes: map[string]string{
			cliproxyauth.AttributeAuthKind: cliproxyauth.AuthKindOAuth,
		},
		Metadata: map[string]any{
			"type":         "codex",
			"access_token": in.Credential.AccessToken,
		},
	}
	if accountID := strings.TrimSpace(in.Credential.ChatGPTAccountID); accountID != "" {
		auth.Metadata["account_id"] = accountID
	}
	if baseURL := strings.TrimSpace(in.Credential.BaseURL); baseURL != "" {
		auth.Attributes["base_url"] = baseURL
	}

	headers := in.Headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	// The host owns authentication; never forward a downstream credential.
	for _, key := range []string{"Authorization", "Cookie", "X-Api-Key", "Api-Key", "Proxy-Authorization"} {
		headers.Del(key)
	}

	metadata := map[string]any{
		cliproxyexecutor.RequestedModelMetadataKey: firstNonEmpty(in.RequestedModel, in.Model),
	}
	if in.RequestID != "" {
		metadata[cliproxyexecutor.RequestIDMetadataKey] = in.RequestID
	}
	if in.RequestPath != "" {
		metadata[cliproxyexecutor.RequestPathMetadataKey] = in.RequestPath
	}
	req := cliproxyexecutor.Request{
		Model:    in.Model,
		Payload:  in.Payload,
		Format:   sdktranslator.FormatOpenAIResponse,
		Metadata: metadata,
	}
	opts := cliproxyexecutor.Options{
		Stream:          in.Stream && !in.Compact,
		Headers:         headers,
		OriginalRequest: in.Payload,
		SourceFormat:    sdktranslator.FormatOpenAIResponse,
		ResponseFormat:  sdktranslator.FormatOpenAIResponse,
		Metadata:        metadata,
	}
	if in.Compact {
		opts.Alt = "responses/compact"
	}
	return ctx, auth, req, opts, nil
}

// Execute runs a non-streaming execution (aggregated Responses JSON) or a
// compact request through the original executor.
func (e *Executor) Execute(ctx context.Context, in Request) (Response, error) {
	ctx, auth, req, opts, err := e.prepare(ctx, in)
	if err != nil {
		return Response{}, err
	}
	resp, err := e.http.Execute(ctx, auth, req, opts)
	if err != nil {
		return Response{}, err
	}
	return Response{Payload: resp.Payload, Headers: resp.Headers, Incomplete: resp.Incomplete}, nil
}

// ExecuteStream runs a streaming execution through the original executor.
// The returned channel is closed when the upstream stream ends; callers must
// drain it or cancel ctx.
func (e *Executor) ExecuteStream(ctx context.Context, in Request) (*StreamResult, error) {
	ctx, auth, req, opts, err := e.prepare(ctx, in)
	if err != nil {
		return nil, err
	}
	result, err := e.http.ExecuteStream(ctx, auth, req, opts)
	if err != nil {
		return nil, err
	}
	out := make(chan Chunk)
	go func() {
		defer close(out)
		for chunk := range result.Chunks {
			select {
			case out <- Chunk{Payload: chunk.Payload, Incomplete: chunk.Incomplete, Err: chunk.Err}:
			case <-ctx.Done():
				// Drain so the executor goroutine can observe cancellation and exit.
				for range result.Chunks {
				}
				return
			}
		}
	}()
	return &StreamResult{Headers: result.Headers, Chunks: out}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
