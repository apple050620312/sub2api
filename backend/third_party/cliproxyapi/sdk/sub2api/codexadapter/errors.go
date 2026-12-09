package codexadapter

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
)

// UpstreamError is the host-facing view of an error produced by the original
// executor. Classification flags are read from the executor's own error
// interfaces; the adapter never reclassifies.
type UpstreamError struct {
	// Status is the HTTP-like status the executor assigned (0 for transport errors).
	Status int
	// Body is the executor error message; for upstream failures it is the
	// classified OpenAI-style error JSON.
	Body []byte
	// RetryAfter is the executor-derived retry hint, if any.
	RetryAfter *time.Duration
	// Code is error.code extracted from Body when present.
	Code string
	// Type is error.type extracted from Body when present.
	Type string

	RequestScoped      bool
	CredentialScoped   bool
	StreamTruncated    bool
	TransientRateLimit bool
	Canceled           bool
	Transport          bool

	Err error
}

func (e *UpstreamError) Error() string {
	if e == nil || e.Err == nil {
		return "codexadapter: upstream error"
	}
	return e.Err.Error()
}

func (e *UpstreamError) Unwrap() error { return e.Err }

// ClassifyError converts an executor error into an UpstreamError.
func ClassifyError(err error) *UpstreamError {
	if err == nil {
		return nil
	}
	out := &UpstreamError{Err: err}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		out.Canceled = true
		return out
	}
	var status interface{ StatusCode() int }
	if errors.As(err, &status) {
		out.Status = status.StatusCode()
	}
	if out.Status == 0 {
		out.Transport = true
		return out
	}
	out.Body = []byte(err.Error())
	var retry interface{ RetryAfter() *time.Duration }
	if errors.As(err, &retry) {
		if d := retry.RetryAfter(); d != nil {
			v := *d
			out.RetryAfter = &v
		}
	}
	var requestScoped interface{ IsRequestScoped() bool }
	if errors.As(err, &requestScoped) {
		out.RequestScoped = requestScoped.IsRequestScoped()
	}
	var credentialScoped interface{ IsCredentialScoped() bool }
	if errors.As(err, &credentialScoped) {
		out.CredentialScoped = credentialScoped.IsCredentialScoped()
	}
	var truncated interface{ IsStreamTruncated() bool }
	if errors.As(err, &truncated) {
		out.StreamTruncated = truncated.IsStreamTruncated()
	}
	var transient interface{ IsTransientRateLimit() bool }
	if errors.As(err, &transient) {
		out.TransientRateLimit = transient.IsTransientRateLimit()
	}
	if ojson.ValidBytes(out.Body) {
		out.Code = strings.TrimSpace(ojson.GetBytes(out.Body, "error.code").String())
		out.Type = strings.TrimSpace(ojson.GetBytes(out.Body, "error.type").String())
	} else {
		// Plain-text executor messages are wrapped so hosts always see JSON.
		doc := ojson.NewDocString(`{"error":{}}`)
		_ = doc.Set("error.message", strings.TrimSpace(string(out.Body)))
		_ = doc.Set("error.type", errorTypeForStatus(out.Status))
		out.Body = doc.Bytes()
		out.Type = errorTypeForStatus(out.Status)
	}
	return out
}

func errorTypeForStatus(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusForbidden:
		return "permission_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= 500:
		return "upstream_error"
	default:
		return "invalid_request_error"
	}
}
