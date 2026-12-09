package httptransport

// Sub2API patch (see third_party/cliproxyapi/SUB2API_PATCHES.md, patch 0001).
//
// An exclusive RoundTripper is supplied by an embedding host that owns the
// complete transport policy for an execution: connection pooling, TLS, and
// proxy selection. When present it takes precedence over every executor
// transport choice (uTLS fingerprints, per-credential proxy pools, and the
// global proxy), so the executor never falls back to a transport the host did
// not approve, including a direct connection when the host's proxy fails.

import (
	"context"
	"net/http"
)

type exclusiveRoundTripperContextKey struct{}

// WithExclusiveRoundTripper returns a context whose executor HTTP clients must
// use rt for every upstream request. A nil rt leaves ctx unchanged.
func WithExclusiveRoundTripper(ctx context.Context, rt http.RoundTripper) context.Context {
	if rt == nil {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, exclusiveRoundTripperContextKey{}, rt)
}

// ExclusiveRoundTripper returns the host-owned RoundTripper carried by ctx.
func ExclusiveRoundTripper(ctx context.Context) (http.RoundTripper, bool) {
	if ctx == nil {
		return nil, false
	}
	rt, ok := ctx.Value(exclusiveRoundTripperContextKey{}).(http.RoundTripper)
	return rt, ok && rt != nil
}
