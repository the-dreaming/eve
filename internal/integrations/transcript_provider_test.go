package integrations

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"eve/internal/transcript"
)

func TestCatalogReadsProviderTranscripts(t *testing.T) {
	for _, tt := range []struct {
		origin, data, spine string
	}{
		{"codex", `{"type":"event_msg","payload":{"type":"user_message","message":"private"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}`, "USER: hello\n\nUSER: hello"},
		{"claude", `{"type":"user","message":{"content":"<system-reminder>private</system-reminder>"}}`, ""},
	} {
		t.Run(tt.origin, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			if err := os.WriteFile(path, []byte(tt.data), 0600); err != nil {
				t.Fatal(err)
			}
			c, err := ReadTranscript(context.Background(), transcript.CaptureRequest{Path: path, Origin: tt.origin, SessionID: "session"})
			if err != nil || c.Spine() != tt.spine {
				t.Fatalf("conversation=%#v error=%v", c, err)
			}
		})
	}
}
