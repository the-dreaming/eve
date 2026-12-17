package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eve/internal/conversation"
	"eve/internal/transcript"
)

type failedCapture struct{ err error }

func (capture failedCapture) Submit(context.Context, transcript.CaptureRequest, func(conversation.Conversation) error) error {
	return capture.err
}

func TestDigestReportsCaptureFailures(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		code int
	}{
		{name: "capacity", err: transcript.ErrCaptureCapacity, code: http.StatusServiceUnavailable},
		{name: "waiting timeout", err: context.DeadlineExceeded, code: http.StatusRequestTimeout},
		{name: "invalid transcript", err: transcript.ReadError{Err: errors.New("invalid transcript")}, code: http.StatusBadRequest},
		{name: "read timeout", err: transcript.ReadError{Err: context.DeadlineExceeded}, code: http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := New("secret", Dependencies{Capture: failedCapture{err: test.err}})
			input := strings.NewReader(`{"source":"codex","session_id":"s","transcript_path":"test.jsonl"}`)
			request := httptest.NewRequest(http.MethodPost, "/digest", input)
			request.Header.Set("Authorization", "Bearer secret")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.code || strings.TrimSpace(response.Body.String()) != test.err.Error() {
				t.Fatalf("got %d %q, want %d %q", response.Code, response.Body.String(), test.code, test.err)
			}
		})
	}
}
