package httpapi

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"eve/internal/conversation"
	"eve/internal/transcript"
)

func TestSnapshotDecoderRejectsMessagesBeforeAccumulating(t *testing.T) {
	small := `{"messages":[{},{}]}`
	large := `{"messages":[` + strings.Repeat(`{},`, 500000) + `{}]}`
	allocations := func(data string) float64 {
		return testing.AllocsPerRun(3, func() {
			if _, err := decodeSnapshot([]byte(data)); err == nil {
				t.Fatal("expected invalid message")
			}
		})
	}
	// Exclude the conversion to []byte from comparison: its allocation count is constant.
	if a, b := allocations(small), allocations(large); b > a+5 {
		t.Fatalf("allocations scale with invalid messages: small=%v large=%v", a, b)
	}
}

func TestSnapshotDecoderBoundsValidMessageCount(t *testing.T) {
	body := `{"messages":[` + strings.Repeat(`{"role":"user"},`, conversation.MaxSnapshotBytes/68+1) + `{"role":"user"}]}`
	if _, err := decodeSnapshot([]byte(body)); err == nil {
		t.Fatal("expected normalized size rejection")
	}
}

type canceledBody struct{ cancel context.CancelFunc }

func (b canceledBody) Read([]byte) (int, error) { b.cancel(); return 0, context.Canceled }
func (canceledBody) Close() error               { return nil }

var _ io.ReadCloser = canceledBody{}

func TestSnapshotCancellationDuringBodyRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("POST", "/digest/snapshot", nil).WithContext(ctx)
	r.Body = canceledBody{cancel}
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	New("secret", Dependencies{Capture: transcript.NewCapture(nil)}).ServeHTTP(w, r)
	if w.Code != 408 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
}
