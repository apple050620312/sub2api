package codexadapter

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingTransport proves every upstream call goes through the host transport.
type countingTransport struct {
	base  http.RoundTripper
	calls atomic.Int64
}

func (t *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.calls.Add(1)
	return t.base.RoundTrip(r)
}

type captured struct {
	path    string
	headers http.Header
	body    string
}

func newUpstream(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, chan captured) {
	t.Helper()
	seen := make(chan captured, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen <- captured{path: r.URL.Path, headers: r.Header.Clone(), body: string(b)}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

func sse(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, f := range frames {
		_, _ = io.WriteString(w, "data: "+f+"\n\n")
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}
}

const completedFrame = `{"type":"response.completed","response":{"id":"resp_1","object":"response","status":"completed","model":"gpt-5.5","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}}`

func baseRequest(baseURL string, rt http.RoundTripper, stream bool) Request {
	headers := http.Header{}
	headers.Set("User-Agent", "codex_cli_rs/0.200.0 (Linux; x86_64) real-client")
	headers.Set("Originator", "codex_cli_rs")
	headers.Set("Authorization", "Bearer downstream-api-key-must-not-leak")
	return Request{
		Credential:   Credential{ID: "42", AccessToken: "host-access-token", ChatGPTAccountID: "ws-123", BaseURL: baseURL},
		Model:        "gpt-5.5",
		Payload:      []byte(`{"model":"gpt-5.5","stream":true,"instructions":"x","input":[{"role":"user","content":[{"type":"input_text","text":"hello"}]}]}`),
		Stream:       stream,
		Headers:      headers,
		RoundTripper: rt,
	}
}

func TestExecuteStream_UsesHostTransportCredentialAndRealIdentity(t *testing.T) {
	srv, seen := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `{"type":"response.created","response":{"id":"resp_1"}}`,
			`{"type":"response.output_text.delta","delta":"hi"}`, completedFrame)
	})
	rt := &countingTransport{base: http.DefaultTransport}
	exec := New(Options{})
	res, err := exec.ExecuteStream(context.Background(), baseRequest(srv.URL, rt, true))
	if err != nil {
		t.Fatalf("ExecuteStream error: %v", err)
	}
	var out strings.Builder
	for chunk := range res.Chunks {
		if chunk.Err != nil {
			t.Fatalf("chunk error: %v", chunk.Err)
		}
		out.Write(FrameChunk(chunk.Payload))
	}
	if rt.calls.Load() != 1 {
		t.Fatalf("host transport calls = %d, want 1", rt.calls.Load())
	}
	got := <-seen
	if got.path != "/responses" {
		t.Fatalf("path = %q", got.path)
	}
	if auth := got.headers.Get("Authorization"); auth != "Bearer host-access-token" {
		t.Fatalf("Authorization = %q, want host token", auth)
	}
	if id := got.headers.Get("Chatgpt-Account-Id"); id != "ws-123" {
		t.Fatalf("Chatgpt-Account-Id = %q", id)
	}
	if ua := got.headers.Get("User-Agent"); !strings.Contains(ua, "real-client") {
		t.Fatalf("User-Agent = %q, want the real client UA (cloaking must stay disabled)", ua)
	}
	if strings.Contains(got.body, "downstream-api-key") {
		t.Fatal("downstream credential leaked into upstream body")
	}
	if !strings.Contains(out.String(), "response.completed") {
		t.Fatalf("stream output missing completion: %s", out.String())
	}
}

func TestExecuteStream_BootstrapBufferingTurnsInStreamOverloadIntoStatus(t *testing.T) {
	srv, _ := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `{"type":"response.created","response":{"id":"resp_1"}}`,
			`{"type":"response.in_progress","response":{"id":"resp_1"}}`,
			`{"type":"response.metadata","metadata":{"x":1}}`,
			`{"type":"error","code":"server_is_overloaded","message":"Our servers are currently overloaded."}`)
	})
	exec := New(Options{StreamBootstrapBuffering: true, StreamBootstrapTimeout: 20 * time.Second})
	_, err := exec.ExecuteStream(context.Background(), baseRequest(srv.URL, http.DefaultTransport, true))
	if err == nil {
		t.Fatal("expected bootstrap overload error")
	}
	ue := ClassifyError(err)
	if ue.Status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", ue.Status, ue.Body)
	}
}

func TestExecuteStream_WithoutBootstrapDeliversInStreamError(t *testing.T) {
	srv, _ := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `{"type":"response.created","response":{"id":"resp_1"}}`,
			`{"type":"error","code":"server_is_overloaded","message":"Our servers are currently overloaded."}`)
	})
	exec := New(Options{})
	res, err := exec.ExecuteStream(context.Background(), baseRequest(srv.URL, http.DefaultTransport, true))
	if err != nil {
		t.Fatalf("unexpected pre-stream error: %v", err)
	}
	var sawErr error
	for chunk := range res.Chunks {
		if chunk.Err != nil {
			sawErr = chunk.Err
		}
	}
	if sawErr == nil {
		t.Fatal("expected in-stream terminal error")
	}
	if frame := string(StreamErrorFrame(sawErr, true, 1)); !strings.Contains(frame, "response.failed") {
		t.Fatalf("codex client error frame = %s", frame)
	}
}

func TestExecute_HTTPErrorKeepsRetryAfter(t *testing.T) {
	srv, _ := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"slow down"}}`)
	})
	exec := New(Options{})
	_, err := exec.Execute(context.Background(), baseRequest(srv.URL, http.DefaultTransport, false))
	ue := ClassifyError(err)
	if ue == nil || ue.Status != http.StatusTooManyRequests {
		t.Fatalf("classified = %+v", ue)
	}
	if ue.RetryAfter == nil || *ue.RetryAfter != 7*time.Second {
		t.Fatalf("RetryAfter = %v, want 7s", ue.RetryAfter)
	}
}

func TestExecute_RequiresHostTransportAndToken(t *testing.T) {
	exec := New(Options{})
	req := baseRequest("http://127.0.0.1:1", nil, false)
	if _, err := exec.Execute(context.Background(), req); err != ErrMissingTransport {
		t.Fatalf("err = %v, want ErrMissingTransport", err)
	}
	req = baseRequest("http://127.0.0.1:1", http.DefaultTransport, false)
	req.Credential.AccessToken = ""
	if _, err := exec.Execute(context.Background(), req); err != ErrMissingCredential {
		t.Fatalf("err = %v, want ErrMissingCredential", err)
	}
}

func TestExecuteCompact_UsesCompactEndpoint(t *testing.T) {
	srv, seen := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"cmp_1","object":"response.compaction","output":[{"type":"compaction","encrypted_content":"abc"}],"usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}`)
	})
	exec := New(Options{})
	req := baseRequest(srv.URL, http.DefaultTransport, false)
	req.Compact = true
	resp, err := exec.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("compact error: %v", err)
	}
	if got := <-seen; got.path != "/responses/compact" {
		t.Fatalf("path = %q", got.path)
	}
	if !strings.Contains(string(resp.Payload), "compaction") {
		t.Fatalf("payload = %s", resp.Payload)
	}
}
