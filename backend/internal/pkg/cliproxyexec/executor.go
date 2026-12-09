package cliproxyexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/sub2api/codexadapter"
)

// UpstreamCommit 是目前固定使用的 CLIProxyAPI upstream commit。
const UpstreamCommit = codexadapter.UpstreamCommit

// UpstreamVersion 是固定 commit 對應的 CLIProxyAPI release。
const UpstreamVersion = codexadapter.UpstreamVersion

// Options 對應 CLIProxyAPI 原生 codex.* 設定中仍允許開放的部分。
type Options struct {
	StreamBootstrapBuffering   bool
	StreamBootstrapTimeout     time.Duration
	UpstreamRequestCompression bool
}

// Input 描述一次由 Sub2API 已選定帳號的 Responses 執行。
type Input struct {
	AccountID        int64
	AccountName      string
	AccessToken      string
	ChatGPTAccountID string
	ProxyURL         string
	// BaseURL 僅供測試覆寫上游位址；正式環境為空（使用 chatgpt.com Codex backend）。
	BaseURL string

	Model          string
	RequestedModel string
	// Payload 是經過 Sub2API 共用業務處理（模型映射、政策過濾），
	// 但尚未經過 Native Executor Codex 轉換的 Responses 請求。
	Payload []byte
	Stream  bool
	Compact bool
	// Headers 是真實下游客戶端 Headers；Authorization 等憑證 Header 會被 Adapter 移除。
	Headers     http.Header
	RequestID   string
	RequestPath string
	// CodexClient 表示下游是官方 Codex 客戶端，流內錯誤以 response.failed 呈現。
	CodexClient bool
}

// Outcome 描述一次執行的結構化結果，供 Sub2API 可觀測性使用。
type Outcome struct {
	// Error 是 executor 在送出回應前回報的結構化錯誤（nil 表示成功取得回應）。
	Error *codexadapter.UpstreamError
}

// Executor 是 Sub2API 宿主端對 CLIProxyAPI CodexExecutor 的封裝。
type Executor struct {
	inner *codexadapter.Executor
	pool  *TransportPool
}

// New 建立 Executor。
func New(opts Options) *Executor {
	return &Executor{
		inner: codexadapter.New(codexadapter.Options{
			StreamBootstrapBuffering:   opts.StreamBootstrapBuffering,
			StreamBootstrapTimeout:     opts.StreamBootstrapTimeout,
			UpstreamRequestCompression: opts.UpstreamRequestCompression,
		}),
		pool: NewTransportPool(),
	}
}

// Pool 回傳帳號 Transport Pool（生命週期管理用）。
func (e *Executor) Pool() *TransportPool { return e.pool }

// InvalidateAccount 清除帳號相關的連線狀態。
func (e *Executor) InvalidateAccount(accountID int64) {
	if e != nil && e.pool != nil {
		e.pool.InvalidateAccount(accountID)
	}
}

// Close 釋放所有連線。
func (e *Executor) Close() {
	if e != nil && e.pool != nil {
		e.pool.Close()
	}
}

// Do 執行請求並回傳 Sub2API 既有回應處理鏈可直接消費的 *http.Response：
//   - 成功串流：200 + text/event-stream，Body 為 CLIProxyAPI 轉譯後的 Responses SSE。
//   - 成功非串流／Compact：200 + application/json。
//   - Executor 在提交輸出前回報的上游錯誤（含 Bootstrap Buffering 攔下的流內 503）：
//     以原始分類狀態碼與 JSON 錯誤體合成回應，並帶 Retry-After，交由 Sub2API
//     既有的錯誤處理、冷卻與故障轉移流程決策。
//   - Transport 失敗與取消：回傳 Go error（與 Native 路徑語意一致）。
func (e *Executor) Do(ctx context.Context, in Input) (*http.Response, Outcome, error) {
	rt, err := e.pool.RoundTripper(in.AccountID, in.ProxyURL)
	if err != nil {
		return nil, Outcome{}, err
	}
	req := codexadapter.Request{
		Credential: codexadapter.Credential{
			ID:               strconv.FormatInt(in.AccountID, 10),
			Label:            in.AccountName,
			AccessToken:      in.AccessToken,
			ChatGPTAccountID: in.ChatGPTAccountID,
			BaseURL:          in.BaseURL,
		},
		Model:          in.Model,
		RequestedModel: in.RequestedModel,
		Payload:        in.Payload,
		Stream:         in.Stream && !in.Compact,
		Compact:        in.Compact,
		Headers:        in.Headers,
		RoundTripper:   rt,
		RequestID:      in.RequestID,
		RequestPath:    in.RequestPath,
	}

	if !req.Stream {
		resp, execErr := e.inner.Execute(ctx, req)
		if execErr != nil {
			return errorResponse(execErr)
		}
		header := sanitizeHeaders(resp.Headers)
		header.Set("Content-Type", "application/json")
		return &http.Response{
			StatusCode:    http.StatusOK,
			Status:        "200 OK",
			Header:        header,
			Body:          io.NopCloser(bytes.NewReader(resp.Payload)),
			ContentLength: int64(len(resp.Payload)),
		}, Outcome{}, nil
	}

	streamCtx, cancel := context.WithCancel(ctx)
	result, execErr := e.inner.ExecuteStream(streamCtx, req)
	if execErr != nil {
		cancel()
		return errorResponse(execErr)
	}
	header := sanitizeHeaders(result.Headers)
	header.Set("Content-Type", "text/event-stream")
	body := newStreamBody(result.Chunks, cancel, in.CodexClient)
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        header,
		Body:          body,
		ContentLength: -1,
	}, Outcome{}, nil
}

func errorResponse(execErr error) (*http.Response, Outcome, error) {
	classified := codexadapter.ClassifyError(execErr)
	if classified == nil || classified.Canceled || classified.Transport {
		return nil, Outcome{Error: classified}, execErr
	}
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	if classified.RetryAfter != nil && *classified.RetryAfter > 0 {
		header.Set("Retry-After", formatRetryAfterSeconds(*classified.RetryAfter))
	}
	return &http.Response{
		StatusCode:    classified.Status,
		Status:        strconv.Itoa(classified.Status) + " " + http.StatusText(classified.Status),
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(classified.Body)),
		ContentLength: int64(len(classified.Body)),
	}, Outcome{Error: classified}, nil
}

// sanitizeHeaders 移除與轉譯後 Body 不一致的傳輸層 Headers。
func sanitizeHeaders(in http.Header) http.Header {
	out := in.Clone()
	if out == nil {
		out = make(http.Header)
	}
	for _, key := range []string{"Content-Length", "Content-Encoding", "Transfer-Encoding", "Connection", "Keep-Alive"} {
		out.Del(key)
	}
	return out
}

// streamBody 把 executor chunk channel 轉為 io.ReadCloser。
// Close 會取消 executor context，確保上游連線與 goroutine 釋放。
type streamBody struct {
	chunks      <-chan codexadapter.Chunk
	cancel      context.CancelFunc
	codexClient bool
	buf         []byte
	done        bool
	seq         int
}

func newStreamBody(chunks <-chan codexadapter.Chunk, cancel context.CancelFunc, codexClient bool) *streamBody {
	return &streamBody{chunks: chunks, cancel: cancel, codexClient: codexClient}
}

func (b *streamBody) Read(p []byte) (int, error) {
	for len(b.buf) == 0 {
		if b.done {
			return 0, io.EOF
		}
		chunk, ok := <-b.chunks
		if !ok {
			b.done = true
			return 0, io.EOF
		}
		if chunk.Err != nil {
			// 流已提交後的錯誤：以 CLIProxyAPI 原生錯誤事件格式寫入串流並結束。
			if errors.Is(chunk.Err, context.Canceled) {
				b.done = true
				return 0, chunk.Err
			}
			b.buf = codexadapter.StreamErrorFrame(chunk.Err, b.codexClient, b.seq)
			b.done = true
			break
		}
		if len(chunk.Payload) == 0 {
			continue
		}
		b.seq++
		b.buf = codexadapter.FrameChunk(chunk.Payload)
	}
	n := copy(p, b.buf)
	b.buf = b.buf[n:]
	return n, nil
}

func (b *streamBody) Close() error {
	if b.cancel != nil {
		b.cancel()
	}
	// 排空 channel，讓 executor goroutine 可以結束。
	go func(ch <-chan codexadapter.Chunk) {
		for range ch {
		}
	}(b.chunks)
	return nil
}
