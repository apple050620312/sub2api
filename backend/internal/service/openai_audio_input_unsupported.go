package service

import (
	"encoding/json"
	"net/http"
	"strings"
)

// OpenAIAudioInputUnsupportedReason marks an account that refused voice input
// which other accounts accept (observed on a Plus subscription while Team
// accounts take the same request).
const OpenAIAudioInputUnsupportedReason GatewayFailureReason = "openai_audio_input_unsupported"

const openAIAudioInputUnsupportedMarker = "audio input is not supported"

// newOpenAIAudioInputUnsupportedFailover returns nil unless the upstream error
// says this account cannot take audio input. The failover is scoped to the
// request: the account keeps serving everything else.
func newOpenAIAudioInputUnsupportedFailover(message string) *UpstreamFailoverError {
	message = strings.TrimSpace(message)
	if !strings.Contains(strings.ToLower(message), openAIAudioInputUnsupportedMarker) {
		return nil
	}
	body, _ := json.Marshal(map[string]any{
		"error": map[string]string{"type": "invalid_request_error", "message": message},
	})
	return &UpstreamFailoverError{
		StatusCode:        http.StatusBadRequest,
		ResponseBody:      body,
		Stage:             GatewayFailureStageRequestCompatibility,
		Scope:             GatewayFailureScopeRequest,
		Reason:            OpenAIAudioInputUnsupportedReason,
		NextAccountAction: NextAccountRetry,
		ClientStatusCode:  http.StatusBadRequest,
		ClientMessage:     message,
	}
}
