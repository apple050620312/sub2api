//go:build unit

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBenchRunInterleavesTargetsAndSummarizes(t *testing.T) {
	var order []string
	mk := func(name string, handler http.HandlerFunc) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			order = append(order, name)
			require.Equal(t, "Bearer key-"+name, r.Header.Get("Authorization"))
			handler(w, r)
		}))
	}
	okSrv := mk("a", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.created\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"pong\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
	})
	defer okSrv.Close()
	var n atomic.Int64
	flakySrv := mk("b", func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":"server_is_overloaded"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.created\"}\n\ndata: {\"type\":\"error\",\"code\":\"server_is_overloaded\"}\n\n")
	})
	defer flakySrv.Close()

	targets := []Target{{Name: "a", BaseURL: okSrv.URL, apiKey: "key-a"}, {Name: "b", BaseURL: flakySrv.URL, apiKey: "key-b"}}
	opts := Options{Model: "m", Prompt: "p", MaxOutputTokens: 16, Stream: true, RequestsPerTarget: 2, Interval: time.Second, RequestTimeout: 5 * time.Second}
	var slept int
	samples, err := Run(context.Background(), http.DefaultClient, targets, opts, func(time.Duration) { slept++ })
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b", "a", "b"}, order, "round-robin interleaving")
	require.Equal(t, 3, slept)

	sum := Summarize(samples)
	require.Len(t, sum, 2)
	require.Equal(t, 1.0, sum[0].SuccessRate)
	require.Equal(t, 1.0, sum[0].CompletionRate)
	require.Equal(t, 2, sum[0].TTFTCount, "TTFT recorded even when the local mock responds within timer resolution")
	require.Equal(t, 0.0, sum[1].SuccessRate)
	require.Equal(t, 0.5, sum[1].Final503Rate)
	require.Equal(t, 1, sum[1].InStreamErrors)
	require.Equal(t, "server_is_overloaded", samples[1].ErrorCode)
}

func TestBenchStopsAfterConsecutiveErrors(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	opts := Options{Model: "m", Prompt: "p", MaxOutputTokens: 16, Stream: true, RequestsPerTarget: 10, Interval: time.Second, RequestTimeout: time.Second, StopAfterConsecutiveError: 3}
	_, err := Run(context.Background(), http.DefaultClient, []Target{{Name: "x", BaseURL: srv.URL, apiKey: "k"}}, opts, func(time.Duration) {})
	require.NoError(t, err)
	require.Equal(t, int64(3), hits.Load())
}

func TestBenchValidateOptionsEnforcesSafetyLimits(t *testing.T) {
	base := Options{Model: "m", MaxOutputTokens: 32, RequestsPerTarget: 10, Interval: time.Second}
	require.NoError(t, validateOptions(&base))
	tooMany := base
	tooMany.RequestsPerTarget = 1000
	require.Error(t, validateOptions(&tooMany))
	tooFast := base
	tooFast.Interval = 10 * time.Millisecond
	require.Error(t, validateOptions(&tooFast))
	tooLong := base
	tooLong.MaxOutputTokens = 4096
	require.Error(t, validateOptions(&tooLong))
}

func TestBenchDiffSnapshots(t *testing.T) {
	before := &AdminSnapshot{}
	before.Executors = map[string]struct {
		Attempts      map[string]int64 `json:"attempts"`
		FirstAttempts map[string]int64 `json:"first_attempts"`
		Final         map[string]int64 `json:"final"`
	}{"cliproxyapi": {FirstAttempts: map[string]int64{"total": 10, "status_503": 2}, Final: map[string]int64{"total": 10}}}
	after := &AdminSnapshot{Executors: map[string]struct {
		Attempts      map[string]int64 `json:"attempts"`
		FirstAttempts map[string]int64 `json:"first_attempts"`
		Final         map[string]int64 `json:"final"`
	}{"cliproxyapi": {FirstAttempts: map[string]int64{"total": 20, "status_503": 6}, Final: map[string]int64{"total": 20, "status_503": 1}}}}
	d := DiffSnapshots(before, after)
	require.Len(t, d, 1)
	require.InDelta(t, 0.4, d[0].FirstAttempt503Rate, 1e-9)
	require.InDelta(t, 0.1, d[0].Final503Rate, 1e-9)
}
