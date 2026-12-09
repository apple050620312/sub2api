// Package main 實作 Codex Executor A/B Benchmark。
//
// 目的：在相同模型、相同提示、相同網路條件下，交錯（round-robin）對多個目標發送
// 有上限、低成本的 Responses 請求，分別統計：
//   - 客戶端最終結果（每個目標各自的 HTTP 狀態、串流完成率、503 比例、TTFB／TTFT）。
//   - Sub2API 伺服端 executor 指標差分（首次上游嘗試 vs 最終結果），需提供管理端憑證。
//
// 典型三組基準：
//  1. Sub2API Native（API Key 綁定只含 native 帳號的分組）
//  2. Sub2API 內整合的 CLIProxyAPI Executor（API Key 綁定只含 cliproxyapi 帳號的分組）
//  3. 獨立部署的官方 CLIProxyAPI Release（其自身的 OpenAI 相容端點）
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Target 是一個受測端點。API Key 只從環境變數讀取，不寫入設定檔。
type Target struct {
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	Path      string `json:"path"`
	APIKeyEnv string `json:"api_key_env"`
	apiKey    string
}

// Options 是一次 benchmark 的參數與安全上限。
type Options struct {
	Model                     string
	Prompt                    string
	MaxOutputTokens           int
	Stream                    bool
	RequestsPerTarget         int
	Interval                  time.Duration
	RequestTimeout            time.Duration
	StopAfterConsecutiveError int
}

// Sample 是單次請求的客戶端觀測。
type Sample struct {
	Target       string  `json:"target"`
	Index        int     `json:"index"`
	Status       int     `json:"status"`
	TransportErr string  `json:"transport_error,omitempty"`
	ErrorCode    string  `json:"error_code,omitempty"`
	TTFBMs       float64 `json:"ttfb_ms"`
	TTFTMs       float64 `json:"ttft_ms,omitempty"`
	HasTTFT      bool    `json:"has_ttft"`
	TotalMs      float64 `json:"total_ms"`
	Completed    bool    `json:"completed"`
	InStreamErr  string  `json:"in_stream_error,omitempty"`
	RequestID    string  `json:"request_id,omitempty"`
}

// TargetSummary 彙總單一目標。
type TargetSummary struct {
	Target         string         `json:"target"`
	Requests       int            `json:"requests"`
	StatusCounts   map[string]int `json:"status_counts"`
	SuccessRate    float64        `json:"success_rate"`
	Final503Rate   float64        `json:"final_503_rate"`
	CompletionRate float64        `json:"stream_completion_rate"`
	InStreamErrors int            `json:"in_stream_errors"`
	TTFBAvgMs      float64        `json:"ttfb_avg_ms"`
	TTFBP95Ms      float64        `json:"ttfb_p95_ms"`
	TTFTCount      int            `json:"ttft_count"`
	TTFTAvgMs      float64        `json:"ttft_avg_ms"`
	TTFTP95Ms      float64        `json:"ttft_p95_ms"`
	TotalAvgMs     float64        `json:"total_avg_ms"`
}

// meaningfulOutputEvents 是 TTFT 的判定事件（實質輸出，非 metadata／keepalive）。
var meaningfulOutputEvents = map[string]bool{
	"response.output_text.delta":                   true,
	"response.reasoning_summary_text.delta":        true,
	"response.reasoning_text.delta":                true,
	"response.function_call_arguments.delta":       true,
	"response.custom_tool_call_input.delta":        true,
	"response.output_item.done":                    true,
	"response.content_part.done":                   true,
	"response.refusal.delta":                       true,
	"response.image_generation_call.partial_image": true,
}

func buildPayload(opts Options) []byte {
	payload := map[string]any{
		"model":  opts.Model,
		"stream": opts.Stream,
		"input": []any{map[string]any{
			"role":    "user",
			"content": []any{map[string]any{"type": "input_text", "text": opts.Prompt}},
		}},
		"max_output_tokens": opts.MaxOutputTokens,
		"store":             false,
	}
	b, _ := json.Marshal(payload)
	return b
}

// runOnce 發送一次請求並解析 SSE／JSON。
func runOnce(ctx context.Context, client *http.Client, target Target, opts Options, index int) Sample {
	sample := Sample{Target: target.Name, Index: index}
	path := target.Path
	if path == "" {
		path = "/v1/responses"
	}
	url := strings.TrimRight(target.BaseURL, "/") + path
	reqCtx, cancel := context.WithTimeout(ctx, opts.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(buildPayload(opts)))
	if err != nil {
		sample.TransportErr = err.Error()
		return sample
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+target.apiKey)
	if opts.Stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		sample.TransportErr = err.Error()
		sample.TotalMs = msSince(start)
		return sample
	}
	defer func() { _ = resp.Body.Close() }()
	sample.TTFBMs = msSince(start)
	sample.Status = resp.StatusCode
	sample.RequestID = firstHeader(resp.Header, "x-request-id", "x-client-request-id")
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		sample.ErrorCode = extractErrorCode(body)
		sample.TotalMs = msSince(start)
		return sample
	}
	if !opts.Stream || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "event-stream") {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		var parsed struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(body, &parsed)
		sample.Completed = parsed.Status == "completed"
		sample.TotalMs = msSince(start)
		return sample
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var event struct {
			Type  string          `json:"type"`
			Code  string          `json:"code"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(data), &event) != nil {
			continue
		}
		if !sample.HasTTFT && meaningfulOutputEvents[event.Type] {
			sample.TTFTMs = msSince(start)
			sample.HasTTFT = true
		}
		switch event.Type {
		case "response.completed", "response.done":
			sample.Completed = true
		case "error", "response.failed", "response.incomplete":
			code := event.Code
			if code == "" {
				code = extractErrorCode([]byte(data))
			}
			if code == "" {
				code = event.Type
			}
			sample.InStreamErr = code
		}
	}
	if err := scanner.Err(); err != nil && sample.InStreamErr == "" {
		sample.InStreamErr = "read_error"
	}
	sample.TotalMs = msSince(start)
	return sample
}

func extractErrorCode(body []byte) string {
	var envelope struct {
		Code  any `json:"code"`
		Error struct {
			Code string `json:"code"`
			Type string `json:"type"`
		} `json:"error"`
		Response struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return ""
	}
	switch {
	case envelope.Error.Code != "":
		return envelope.Error.Code
	case envelope.Response.Error.Code != "":
		return envelope.Response.Error.Code
	case envelope.Error.Type != "":
		return envelope.Error.Type
	}
	if s, ok := envelope.Code.(string); ok {
		return s
	}
	return ""
}

// Run 以 round-robin 交錯各目標，確保各組在相同時間窗與網路條件下受測。
func Run(ctx context.Context, client *http.Client, targets []Target, opts Options, sleep func(time.Duration)) ([]Sample, error) {
	if len(targets) == 0 {
		return nil, errors.New("no targets")
	}
	consecutive := make(map[string]int, len(targets))
	stopped := make(map[string]bool, len(targets))
	var samples []Sample
	first := true
	for i := 0; i < opts.RequestsPerTarget; i++ {
		for _, target := range targets {
			if stopped[target.Name] {
				continue
			}
			if ctx.Err() != nil {
				return samples, ctx.Err()
			}
			if !first && opts.Interval > 0 {
				sleep(opts.Interval)
			}
			first = false
			s := runOnce(ctx, client, target, opts, i)
			samples = append(samples, s)
			if s.TransportErr != "" || s.Status >= 400 || s.Status == 0 {
				consecutive[target.Name]++
			} else {
				consecutive[target.Name] = 0
			}
			if opts.StopAfterConsecutiveError > 0 && consecutive[target.Name] >= opts.StopAfterConsecutiveError {
				stopped[target.Name] = true
			}
		}
	}
	return samples, nil
}

// Summarize 彙總每個目標的客戶端觀測。
func Summarize(samples []Sample) []TargetSummary {
	byTarget := map[string][]Sample{}
	var order []string
	for _, s := range samples {
		if _, ok := byTarget[s.Target]; !ok {
			order = append(order, s.Target)
		}
		byTarget[s.Target] = append(byTarget[s.Target], s)
	}
	out := make([]TargetSummary, 0, len(order))
	for _, name := range order {
		list := byTarget[name]
		sum := TargetSummary{Target: name, Requests: len(list), StatusCounts: map[string]int{}}
		var ttfb, ttft, total []float64
		ok, s503, streams, completed := 0, 0, 0, 0
		for _, s := range list {
			key := fmt.Sprintf("%d", s.Status)
			if s.TransportErr != "" {
				key = "transport_error"
			}
			sum.StatusCounts[key]++
			if s.Status == http.StatusServiceUnavailable {
				s503++
			}
			if s.Status >= 200 && s.Status < 300 {
				streams++
				if s.Completed {
					completed++
				}
				if s.Completed && s.InStreamErr == "" {
					ok++
				}
			}
			if s.InStreamErr != "" {
				sum.InStreamErrors++
			}
			if s.TTFBMs > 0 {
				ttfb = append(ttfb, s.TTFBMs)
			}
			if s.HasTTFT {
				ttft = append(ttft, s.TTFTMs)
			}
			total = append(total, s.TotalMs)
		}
		sum.SuccessRate = rate(ok, len(list))
		sum.Final503Rate = rate(s503, len(list))
		sum.CompletionRate = rate(completed, streams)
		sum.TTFBAvgMs, sum.TTFBP95Ms = avg(ttfb), p95(ttfb)
		sum.TTFTCount = len(ttft)
		sum.TTFTAvgMs, sum.TTFTP95Ms = avg(ttft), p95(ttft)
		sum.TotalAvgMs = avg(total)
		out = append(out, sum)
	}
	return out
}

func rate(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}

func avg(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var s float64
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func p95(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	idx := (len(c)*95 + 99) / 100
	if idx < 1 {
		idx = 1
	}
	return c[idx-1]
}

func msSince(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }

func firstHeader(h http.Header, names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(h.Get(n)); v != "" {
			return v
		}
	}
	return ""
}

// AdminSnapshot 是 Sub2API /api/v1/admin/ops/codex-executor 的 stats 子集。
type AdminSnapshot struct {
	Executors map[string]struct {
		Attempts      map[string]int64 `json:"attempts"`
		FirstAttempts map[string]int64 `json:"first_attempts"`
		Final         map[string]int64 `json:"final"`
	} `json:"executors"`
}

// FetchAdminSnapshot 讀取 Sub2API executor 統計；authHeader／authValue 例如
// "x-api-key: <受限管理員金鑰>" 或 "Authorization: Bearer <JWT>"。
func FetchAdminSnapshot(ctx context.Context, client *http.Client, adminURL, authHeader, authValue string) (*AdminSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(adminURL, "/")+"/api/v1/admin/ops/codex-executor", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(authHeader, authValue)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("admin stats status %d", resp.StatusCode)
	}
	var envelope struct {
		Data struct {
			Stats AdminSnapshot `json:"stats"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&envelope); err != nil {
		return nil, err
	}
	return &envelope.Data.Stats, nil
}

// ExecutorDelta 是 benchmark 期間伺服端 executor 指標差分。
type ExecutorDelta struct {
	Executor            string           `json:"executor"`
	Attempts            map[string]int64 `json:"attempts"`
	FirstAttempts       map[string]int64 `json:"first_attempts"`
	Final               map[string]int64 `json:"final"`
	FirstAttempt503Rate float64          `json:"first_attempt_503_rate"`
	Final503Rate        float64          `json:"final_503_rate"`
}

// DiffSnapshots 計算 before→after 差分（行程內計數器，期間不得重啟 Sub2API）。
func DiffSnapshots(before, after *AdminSnapshot) []ExecutorDelta {
	if before == nil || after == nil {
		return nil
	}
	diff := func(a, b map[string]int64) map[string]int64 {
		out := map[string]int64{}
		for k, v := range b {
			out[k] = v - a[k]
		}
		return out
	}
	names := make([]string, 0, len(after.Executors))
	for name := range after.Executors {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []ExecutorDelta
	for _, name := range names {
		a, b := before.Executors[name], after.Executors[name]
		d := ExecutorDelta{
			Executor:      name,
			Attempts:      diff(a.Attempts, b.Attempts),
			FirstAttempts: diff(a.FirstAttempts, b.FirstAttempts),
			Final:         diff(a.Final, b.Final),
		}
		if t := d.FirstAttempts["total"]; t > 0 {
			d.FirstAttempt503Rate = float64(d.FirstAttempts["status_503"]) / float64(t)
		}
		if t := d.Final["total"]; t > 0 {
			d.Final503Rate = float64(d.Final["status_503"]) / float64(t)
		}
		out = append(out, d)
	}
	return out
}
