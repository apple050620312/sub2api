package codexadapter

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
)

// FrameChunk terminates an executor stream chunk as one SSE frame. It mirrors
// writeResponsesSSEChunk in sdk/api/handlers/openai (unexported upstream), so
// the host observes the same frame boundaries CLIProxyAPI's own handler writes.
func FrameChunk(chunk []byte) []byte {
	if len(chunk) == 0 {
		return nil
	}
	if bytes.HasSuffix(chunk, []byte("\n\n")) || bytes.HasSuffix(chunk, []byte("\r\n\r\n")) {
		return chunk
	}
	suffix := []byte("\n\n")
	if bytes.HasSuffix(chunk, []byte("\r\n")) {
		suffix = []byte("\r\n")
	} else if bytes.HasSuffix(chunk, []byte("\n")) {
		suffix = []byte("\n")
	}
	out := make([]byte, 0, len(chunk)+len(suffix))
	out = append(out, chunk...)
	return append(out, suffix...)
}

// StreamErrorFrame renders an in-stream executor error with CLIProxyAPI's own
// Responses error builders: response.failed for official Codex clients and the
// legacy error event for other clients, as CLIProxyAPI's handler does.
func StreamErrorFrame(err error, codexClient bool, sequenceNumber int) []byte {
	status := http.StatusBadGateway
	message := "upstream stream failed"
	if err != nil {
		message = err.Error()
		var se interface{ StatusCode() int }
		if errors.As(err, &se) && se.StatusCode() > 0 {
			status = se.StatusCode()
		}
	}
	var payload []byte
	eventName := "error"
	if codexClient {
		payload = handlers.BuildOpenAIResponsesStreamFailedChunk(status, message, sequenceNumber)
		eventName = "response.failed"
	} else {
		payload = handlers.BuildOpenAIResponsesStreamErrorChunk(status, message, sequenceNumber)
	}
	var buf bytes.Buffer
	buf.WriteString("event: ")
	buf.WriteString(eventName)
	buf.WriteString("\ndata: ")
	buf.Write(payload)
	buf.WriteString("\n\n")
	return buf.Bytes()
}
