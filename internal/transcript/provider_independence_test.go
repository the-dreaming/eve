package transcript

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestDecoderDeterminesRecognitionNotOrigin(t *testing.T) {
	claudeEmpty := `{"type":"user","message":{"content":"<system-reminder>private</system-reminder>"}}`
	codexEmpty := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"  "}]}}`
	legacy := `{"type":"event_msg","payload":{"type":"user_message","message":"private"}}`
	for _, tt := range []struct {
		name, origin, data, wantError string
		decode                        LineDecoder
	}{
		{"claude with codex origin", "codex", claudeEmpty, "", DecodeClaude},
		{"codex with claude origin", "claude", codexEmpty, "unrecognized claude transcript format", DecodeCodex},
		{"codex legacy with another origin", "other", legacy + "\n" + codexEmpty, "unsupported codex transcript format", DecodeCodex},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := parseTranscript(strings.NewReader(tt.data), CaptureRequest{Origin: tt.origin}, time.Time{}, tt.decode)
			if tt.wantError == "" {
				if err != nil || len(c.Messages) != 0 {
					t.Fatalf("conversation=%#v error=%v", c, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("error=%v, want %q", err, tt.wantError)
			}
		})
	}
}

func TestSharedDecoderAcceptsStringsRegardlessOfOrigin(t *testing.T) {
	line := []byte(`{"type":"user","message":{"content":"hello"}}`)
	record, err := decodeMessageLine(line, "codex", claudeMessage, stripClaudeContext)
	if err != nil || record.Message.Text != "hello" {
		t.Fatalf("record=%#v error=%v", record, err)
	}
}

func TestCodexDiagnosticsArePerCapture(t *testing.T) {
	legacy := `{"type":"event_msg","payload":{"type":"user_message","message":"private"}}`
	var calls int
	decode := func(line []byte) (MessageRecord, error) {
		record, err := DecodeCodex(line)
		if record.notice != nil {
			record.notice.report = func() { calls++ }
		}
		return record, err
	}
	for i := 0; i < 2; i++ {
		_, err := parseTranscript(bytes.NewBufferString(legacy+"\n"+legacy), CaptureRequest{Origin: "codex"}, time.Time{}, decode)
		if err == nil || !strings.Contains(err.Error(), "unsupported codex transcript format") {
			t.Fatalf("error=%v", err)
		}
	}
	if calls != 2 {
		t.Fatalf("diagnostics=%d, want one per capture", calls)
	}
}
