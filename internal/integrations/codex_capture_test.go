package integrations

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eve/internal/conversation"
	"eve/internal/transcript"
)

func TestLegacyCodexCaptureDoesNotReachAcceptance(t *testing.T) {
	legacy := `{"type":"event_msg","payload":{"type":"user_message","message":"private"}}`
	for name, extra := range map[string]string{
		"legacy only": "",
		"injected context only": `
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>private</environment_context>"}]}}`,
		"empty text only": `
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"  "}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(path, []byte(legacy+extra), 0600); err != nil {
				t.Fatal(err)
			}
			capture := transcript.NewCapture(ReadTranscript)
			accepted := false
			err := capture.Submit(context.Background(), transcript.CaptureRequest{Path: path, Origin: "codex", SessionID: "s"}, func(conversation.Conversation) error {
				accepted = true
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), "unsupported codex transcript format") || accepted {
				t.Fatalf("err=%v accepted=%t", err, accepted)
			}
		})
	}
}
