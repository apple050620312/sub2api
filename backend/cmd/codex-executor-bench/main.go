package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"
)

// 安全上限：避免誤用而耗盡正式帳號額度。
const (
	hardMaxRequestsPerTarget = 200
	minInterval              = time.Second
	hardMaxOutputTokens      = 512
)

func main() {
	var (
		targetsFile  = flag.String("targets", "", "JSON 檔：[{name, base_url, path, api_key_env}]（API Key 只從環境變數讀取）")
		model        = flag.String("model", "gpt-5.5", "所有目標使用相同模型")
		prompt       = flag.String("prompt", "Reply with the single word: pong", "所有目標使用相同提示")
		maxOutput    = flag.Int("max-output-tokens", 32, "每次請求的 max_output_tokens（上限 512）")
		stream       = flag.Bool("stream", true, "使用 SSE 串流")
		requests     = flag.Int("requests", 10, "每個目標的請求數（上限 200）")
		interval     = flag.Duration("interval", 3*time.Second, "相鄰請求最小間隔（下限 1s）")
		timeout      = flag.Duration("timeout", 3*time.Minute, "單次請求逾時")
		stopAfter    = flag.Int("stop-after-consecutive-errors", 5, "單一目標連續錯誤達此數即停止該目標（0 表示不停止）")
		adminURL     = flag.String("admin-url", "", "選填：Sub2API 位址，用於讀取 executor 首次／最終指標差分")
		adminHeader  = flag.String("admin-auth-header", "x-api-key", "管理端認證 Header 名稱")
		adminAuthEnv = flag.String("admin-auth-env", "BENCH_ADMIN_AUTH", "管理端認證值所在的環境變數")
		output       = flag.String("output", "codex-executor-bench.json", "JSON 報告輸出路徑")
		dryRun       = flag.Bool("dry-run", false, "只驗證設定，不發送請求")
	)
	flag.Parse()

	if err := run(*targetsFile, Options{
		Model:                     *model,
		Prompt:                    *prompt,
		MaxOutputTokens:           *maxOutput,
		Stream:                    *stream,
		RequestsPerTarget:         *requests,
		Interval:                  *interval,
		RequestTimeout:            *timeout,
		StopAfterConsecutiveError: *stopAfter,
	}, *adminURL, *adminHeader, *adminAuthEnv, *output, *dryRun); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func loadTargets(path string) ([]Target, error) {
	if path == "" {
		return nil, fmt.Errorf("-targets is required")
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- operator-provided local config path
	if err != nil {
		return nil, err
	}
	var targets []Target
	if err := json.Unmarshal(raw, &targets); err != nil {
		return nil, fmt.Errorf("parse targets: %w", err)
	}
	for i := range targets {
		t := &targets[i]
		if t.Name == "" || t.BaseURL == "" || t.APIKeyEnv == "" {
			return nil, fmt.Errorf("target %d: name, base_url and api_key_env are required", i)
		}
		t.apiKey = strings.TrimSpace(os.Getenv(t.APIKeyEnv))
		if t.apiKey == "" {
			return nil, fmt.Errorf("target %q: environment variable %s is empty", t.Name, t.APIKeyEnv)
		}
	}
	return targets, nil
}

func validateOptions(opts *Options) error {
	if opts.RequestsPerTarget < 1 || opts.RequestsPerTarget > hardMaxRequestsPerTarget {
		return fmt.Errorf("-requests must be within [1,%d]", hardMaxRequestsPerTarget)
	}
	if opts.Interval < minInterval {
		return fmt.Errorf("-interval must be at least %s", minInterval)
	}
	if opts.MaxOutputTokens < 16 || opts.MaxOutputTokens > hardMaxOutputTokens {
		return fmt.Errorf("-max-output-tokens must be within [16,%d]", hardMaxOutputTokens)
	}
	if strings.TrimSpace(opts.Model) == "" {
		return fmt.Errorf("-model is required")
	}
	return nil
}

func run(targetsFile string, opts Options, adminURL, adminHeader, adminAuthEnv, output string, dryRun bool) error {
	targets, err := loadTargets(targetsFile)
	if err != nil {
		return err
	}
	if err := validateOptions(&opts); err != nil {
		return err
	}
	fmt.Printf("targets=%d requests/target=%d interval=%s model=%s max_output_tokens=%d (最多 %d 次請求)\n",
		len(targets), opts.RequestsPerTarget, opts.Interval, opts.Model, opts.MaxOutputTokens, len(targets)*opts.RequestsPerTarget)
	if dryRun {
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	client := &http.Client{}

	var before *AdminSnapshot
	adminAuth := strings.TrimSpace(os.Getenv(adminAuthEnv))
	if adminURL != "" && adminAuth != "" {
		if before, err = FetchAdminSnapshot(ctx, client, adminURL, adminHeader, adminAuth); err != nil {
			fmt.Fprintln(os.Stderr, "warning: admin snapshot before:", err)
		}
	}

	samples, runErr := Run(ctx, client, targets, opts, time.Sleep)

	var after *AdminSnapshot
	if before != nil {
		if after, err = FetchAdminSnapshot(context.Background(), client, adminURL, adminHeader, adminAuth); err != nil {
			fmt.Fprintln(os.Stderr, "warning: admin snapshot after:", err)
		}
	}

	report := map[string]any{
		"generated_at":         time.Now().UTC().Format(time.RFC3339),
		"options":              opts,
		"client_summary":       Summarize(samples),
		"server_executor_diff": DiffSnapshots(before, after),
		"samples":              samples,
	}
	if b, err := json.MarshalIndent(report, "", "  "); err == nil {
		if err := os.WriteFile(output, b, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "warning: write report:", err)
		}
	}
	printSummary(Summarize(samples), DiffSnapshots(before, after))
	return runErr
}

func printSummary(summaries []TargetSummary, deltas []ExecutorDelta) {
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "TARGET\tREQ\tSUCCESS\tFINAL_503\tSTREAM_DONE\tIN_STREAM_ERR\tTTFB_AVG\tTTFB_P95\tTTFT_AVG\tTTFT_P95\tSTATUS")
	for _, s := range summaries {
		status, _ := json.Marshal(s.StatusCounts)
		fmt.Fprintf(w, "%s\t%d\t%.1f%%\t%.1f%%\t%.1f%%\t%d\t%.0f\t%.0f\t%.0f\t%.0f\t%s\n",
			s.Target, s.Requests, s.SuccessRate*100, s.Final503Rate*100, s.CompletionRate*100, s.InStreamErrors,
			s.TTFBAvgMs, s.TTFBP95Ms, s.TTFTAvgMs, s.TTFTP95Ms, status)
	}
	_ = w.Flush()
	if len(deltas) == 0 {
		fmt.Println("\n（未提供管理端憑證：無伺服端首次／最終指標差分）")
		return
	}
	fmt.Println("\nSub2API executor 伺服端差分（首次上游嘗試 vs 最終客戶端結果）：")
	w = tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "EXECUTOR\tFIRST_TOTAL\tFIRST_503\tFIRST_503_RATE\tFINAL_TOTAL\tFINAL_503\tFINAL_503_RATE\tATTEMPTS")
	for _, d := range deltas {
		fmt.Fprintf(w, "%s\t%d\t%d\t%.1f%%\t%d\t%d\t%.1f%%\t%d\n", d.Executor,
			d.FirstAttempts["total"], d.FirstAttempts["status_503"], d.FirstAttempt503Rate*100,
			d.Final["total"], d.Final["status_503"], d.Final503Rate*100, d.Attempts["total"])
	}
	_ = w.Flush()
}
