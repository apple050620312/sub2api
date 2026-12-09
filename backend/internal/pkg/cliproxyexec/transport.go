// Package cliproxyexec 是 Sub2API 端的 CLIProxyAPI Codex Executor 宿主整合層。
//
// 職責邊界：
//   - 本套件只負責「宿主注入」：帳號隔離的標準 Transport、憑證映射、
//     以及把 executor 結果轉成 Sub2API 既有回應處理鏈可消費的 *http.Response。
//   - 請求建構、協議轉換、SSE 處理、Bootstrap Buffering、Compact 與錯誤分類
//     全部由 third_party/cliproxyapi 的原始 CodexExecutor 執行
//     （經 sdk/sub2api/codexadapter 公開 Adapter）。
//   - 帳號選擇、OAuth 刷新、重試／故障轉移、計費一律由 Sub2API 負責。
package cliproxyexec

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyutil"
)

const (
	defaultDialTimeout         = 30 * time.Second
	defaultTLSHandshakeTimeout = 15 * time.Second
	defaultIdleConnTimeout     = 90 * time.Second
	defaultMaxIdleConnsPerHost = 16
	// transportIdleEvictAfter 之後未被使用的帳號 Transport 會被關閉回收。
	transportIdleEvictAfter = 10 * time.Minute
)

// ErrInvalidProxy 表示帳號 Proxy 設定無效；executor 不會退回直連。
var ErrInvalidProxy = errors.New("cliproxyexec: invalid account proxy")

type transportKey struct {
	accountID int64
	proxyURL  string
}

type transportEntry struct {
	transport *http.Transport
	lastUsed  time.Time
}

// TransportPool 為每個（帳號, Proxy）維護獨立的標準 net/http Transport。
//
// 隔離保證：不同帳號永遠不共用連線；同一帳號 Proxy 變更時改用新的 Transport，
// 舊 Transport 的閒置連線立即關閉。TLS 使用 Go 標準 crypto/tls，不做任何指紋偽裝。
type TransportPool struct {
	mu      sync.Mutex
	entries map[transportKey]*transportEntry
	now     func() time.Time
	// newTransport 允許測試替換底層 Transport 建立方式。
	newTransport func(proxyURL string) (*http.Transport, error)
}

// NewTransportPool 建立 Transport Pool。
func NewTransportPool() *TransportPool {
	return &TransportPool{
		entries:      make(map[transportKey]*transportEntry),
		now:          time.Now,
		newTransport: newStandardTransport,
	}
}

func newStandardTransport(rawProxyURL string) (*http.Transport, error) {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   defaultDialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   defaultTLSHandshakeTimeout,
		IdleConnTimeout:       defaultIdleConnTimeout,
		MaxIdleConns:          defaultMaxIdleConnsPerHost * 2,
		MaxIdleConnsPerHost:   defaultMaxIdleConnsPerHost,
		ExpectContinueTimeout: time.Second,
	}
	_, parsed, err := proxyurl.Parse(rawProxyURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidProxy, err)
	}
	if parsed != nil {
		if err := proxyutil.ConfigureTransportProxy(transport, parsed); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidProxy, err)
		}
	}
	return transport, nil
}

// RoundTripper 取得帳號專屬的 RoundTripper。Proxy 無效時回傳錯誤，絕不退回直連。
func (p *TransportPool) RoundTripper(accountID int64, proxyURL string) (http.RoundTripper, error) {
	key := transportKey{accountID: accountID, proxyURL: proxyURL}
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.entries[key]; ok {
		entry.lastUsed = now
		return entry.transport, nil
	}
	transport, err := p.newTransport(proxyURL)
	if err != nil {
		return nil, err
	}
	// 同帳號的舊 Proxy Transport 立即淘汰，避免 Proxy 變更後仍沿用舊連線。
	for k, entry := range p.entries {
		if k.accountID == accountID {
			entry.transport.CloseIdleConnections()
			delete(p.entries, k)
		}
	}
	p.entries[key] = &transportEntry{transport: transport, lastUsed: now}
	p.evictIdleLocked(now)
	return transport, nil
}

// InvalidateAccount 關閉並移除帳號的所有 Transport（帳號停用、刪除、憑證或 Proxy 更新時呼叫）。
// 進行中的請求持有的連線會在請求結束後由 Transport 自然釋放。
func (p *TransportPool) InvalidateAccount(accountID int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, entry := range p.entries {
		if k.accountID == accountID {
			entry.transport.CloseIdleConnections()
			delete(p.entries, k)
		}
	}
}

// Close 關閉所有 Transport 的閒置連線。
func (p *TransportPool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, entry := range p.entries {
		entry.transport.CloseIdleConnections()
		delete(p.entries, k)
	}
}

// Len 回傳目前持有的 Transport 數量（測試與診斷用）。
func (p *TransportPool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

func (p *TransportPool) evictIdleLocked(now time.Time) {
	for k, entry := range p.entries {
		if now.Sub(entry.lastUsed) > transportIdleEvictAfter {
			entry.transport.CloseIdleConnections()
			delete(p.entries, k)
		}
	}
}

func formatRetryAfterSeconds(d time.Duration) string {
	secs := int64(d / time.Second)
	if d%time.Second != 0 {
		secs++
	}
	if secs < 1 {
		secs = 1
	}
	return strconv.FormatInt(secs, 10)
}
