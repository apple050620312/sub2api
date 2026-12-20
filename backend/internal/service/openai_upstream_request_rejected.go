package service

import (
	"net/http"
	"strings"
)

// OpenAIUpstreamRequestRejectedError reports that the upstream refused the
// request content itself (an invalid_request error event such as oversized or
// unsupported audio input). The account is healthy and another account would
// reject the same body, so callers must relay the reason to the client and must
// not fail over or count it against the account.
type OpenAIUpstreamRequestRejectedError struct {
	StatusCode int
	ErrType    string
	Code       string
	Message    string
}

func (e *OpenAIUpstreamRequestRejectedError) Error() string {
	return "openai ws error event: " + e.Message
}

// newOpenAIUpstreamRequestRejectedError returns nil unless the error event maps
// to a 400 request rejection.
func newOpenAIUpstreamRequestRejectedError(codeRaw, errTypeRaw, message string) *OpenAIUpstreamRequestRejectedError {
	if openAIWSErrorHTTPStatusFromRaw(codeRaw, errTypeRaw) != http.StatusBadRequest {
		return nil
	}
	errType := strings.TrimSpace(errTypeRaw)
	if errType == "" {
		errType = "invalid_request_error"
	}
	return &OpenAIUpstreamRequestRejectedError{
		StatusCode: http.StatusBadRequest,
		ErrType:    errType,
		Code:       strings.TrimSpace(codeRaw),
		Message:    strings.TrimSpace(message),
	}
}
