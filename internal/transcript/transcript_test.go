package transcript

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"eve/internal/conversation"
)

func TestNormalizeProvidersAndRejectInvalid(t *testing.T) {
	tests := []struct{ origin, data string }{
		{"claude", `{"type":"user","timestamp":"2024-01-02T03:04:05Z","message":{"content":[{"type":"text","text":"hello"},{"type":"tool_result","content":"secret"}]}}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"secret"},{"type":"text","text":"answer"}]}}`},
		{"codex", `{"type":"response_item","timestamp":"2024-01-02T03:04:05Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}
{"type":"response_item","payload":{"type":"reasoning","content":"secret"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.origin, func(t *testing.T) {
			c, err := ParseTranscript([]byte(tt.data), tt.origin, "same-session", "project", time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Spine(); got != "USER: hello\n\nASSISTANT: answer" {
				t.Fatal(got)
			}
			if c.ID == c.SessionID || c.Messages[0].Timestamp.IsZero() || !c.Messages[1].Timestamp.IsZero() {
				t.Fatalf("identity/timestamps: %#v", c)
			}
		})
	}
	for _, input := range []string{`{"type":"unknown"}`, `not json`} {
		if _, err := ParseTranscript([]byte(input), "codex", "s", "p", time.Time{}); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestCodexRejectsMalformedMessageRolesAlongsideValidMessages(t *testing.T) {
	valid := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}` + "\n"
	for _, role := range []string{``, `,"role":null`, `,"role":42`, `,"role":"other"`} {
		data := valid + `{"type":"response_item","payload":{"type":"message"` + role + `,"content":"text"}}`
		if _, err := ParseTranscript([]byte(data), "codex", "s", "p", time.Time{}); err == nil {
			t.Fatalf("accepted malformed role %s", role)
		}
	}
	data := valid + `{"type":"response_item","payload":{"type":"message","role":"developer","content":"private"}}`
	c, err := ParseTranscript([]byte(data), "codex", "s", "p", time.Time{})
	if err != nil || len(c.Messages) != 1 {
		t.Fatalf("messages=%#v err=%v", c.Messages, err)
	}
}

func TestCodexInjectedBlocksAreNotEvidence(t *testing.T) {
	data := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>secret env</environment_context>\n<user_instructions>secret instructions</user_instructions>\nReal question"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /repo\n\n<INSTRUCTIONS>secret rules</INSTRUCTIONS>"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<developer_instructions>secret developer</developer_instructions>"}]}}`
	c, err := ParseTranscript([]byte(data), "codex", "s", "p", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Messages) != 1 || c.Messages[0].Text != "Real question" {
		t.Fatalf("messages=%#v", c.Messages)
	}
}

func TestClaudeInjectedRemindersAreNotEvidence(t *testing.T) {
	data := `{"type":"user","message":{"content":"<system-reminder>private instruction</system-reminder>"}}
{"type":"user","message":{"content":[{"type":"text","text":"<system-reminder>secret</system-reminder>\nafter"}]}}`
	c, err := ParseTranscript([]byte(data), "claude", "s", "p", time.Time{})
	if err != nil || len(c.Messages) != 1 || c.Messages[0].Text != "after" {
		t.Fatalf("messages=%#v err=%v", c.Messages, err)
	}
}

func TestCaptureHonorsCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcript")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadTranscriptContext(ctx, path, "codex", "s", "p"); err != context.Canceled {
		t.Fatalf("error=%v", err)
	}
	r := &captureReader{ctx: ctx, reader: strings.NewReader("data")}
	if _, err := r.Read(make([]byte, 4)); err != context.Canceled {
		t.Fatalf("error=%v", err)
	}
}

func TestCaptureIsSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversation.jsonl")
	data := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"before"}]}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := ReadTranscript(path, "codex", "s", "p")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(data, "before", "after")), 0600); err != nil {
		t.Fatal(err)
	}
	if c.Spine() != "USER: before" {
		t.Fatal(c.Spine())
	}
}

func TestRejectUnsupportedAndMalformedBlocks(t *testing.T) {
	for _, content := range []string{`[{"type":"future","text":"x"}]`, `[{"type":"text"}]`, `[42]`, `[]`} {
		data := []byte(`{"type":"user","message":{"content":` + content + `}}`)
		if _, err := ParseTranscript(data, "claude", "s", "p", time.Time{}); err == nil {
			t.Fatalf("accepted %s", content)
		}
	}
	data := []byte(`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"private"},{"type":"tool_use","id":"x"}]}}`)
	c, err := ParseTranscript(data, "claude", "s", "p", time.Time{})
	if err != nil || len(c.Messages) != 0 {
		t.Fatalf("conversation=%#v err=%v", c, err)
	}
}

func TestReadTranscriptRejectsOversize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.jsonl")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", maxTranscriptLineBytes+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadTranscript(path, "codex", "s", "p"); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("error=%v", err)
	}
}

func TestLargeRawTranscriptStreamsAndFiltersProviderTools(t *testing.T) {
	line := `{"type":"user","message":{"content":[{"type":"tool_result","content":"` + strings.Repeat("x", 1024) + `"}]}}` + "\n"
	data := strings.Repeat(line, 9000) + `{"type":"assistant","message":{"content":[{"type":"server_tool_use"},{"type":"web_search_tool_result"},{"type":"text","text":"answer"}]}}`
	path := filepath.Join(t.TempDir(), "large.jsonl")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := ReadTranscript(path, "claude", "s", "p")
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(data))
	if c.ContentHash != hex.EncodeToString(hash[:]) || c.Spine() != "ASSISTANT: answer" {
		t.Fatalf("bad result %#v", c)
	}
}

func TestNormalizedSnapshotLimit(t *testing.T) {
	line := `{"type":"user","message":{"content":"` + strings.Repeat("x", 1024) + `"}}` + "\n"
	_, err := ParseTranscript([]byte(strings.Repeat(line, 9000)), "claude", "s", "p", time.Time{})
	if err == nil || !strings.Contains(err.Error(), "normalized snapshot exceeds") {
		t.Fatalf("error=%v", err)
	}
}

func TestLiteralTagsRemainEvidence(t *testing.T) {
	for _, origin := range []string{"codex", "claude"} {
		for _, text := range []string{
			"Explain <instructions>text</instructions> please",
			"Unclosed <instructions>",
			"Use <system-reminder> literally",
			"Before\n<environment_context>literal</environment_context>\nafter",
			"```xml\n<instructions>example</instructions>\n<system-reminder>\n```",
			"<instructions>not closed",
			"<system-reminder>not closed\n<system-reminder>example</system-reminder>\nuser content",
			"<system-reminder>outer\n<system-reminder>inner</system-reminder>\n</system-reminder>\nuser content",
		} {
			var row any
			if origin == "codex" {
				row = map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": text}}}}
			} else {
				row = map[string]any{"type": "user", "message": map[string]any{"content": text}}
			}
			data, _ := json.Marshal(row)
			c, err := ParseTranscript(data, origin, "s", "p", time.Time{})
			if err != nil || len(c.Messages) != 1 || c.Messages[0].Text != text {
				t.Fatalf("%s %q: %#v %v", origin, text, c.Messages, err)
			}
		}
	}
}

func transcriptDecoder(origin string) LineDecoder {
	switch origin {
	case "codex":
		return DecodeCodex
	case "claude":
		return DecodeClaude
	default:
		return func([]byte) (MessageRecord, error) {
			return MessageRecord{}, fmt.Errorf("unsupported transcript origin %q", origin)
		}
	}
}

func ParseTranscript(data []byte, origin, sessionID, project string, fallback time.Time) (conversation.Conversation, error) {
	request := CaptureRequest{Origin: origin, SessionID: sessionID, Project: project}
	return parseTranscript(bytes.NewReader(data), request, fallback, transcriptDecoder(origin))
}

func ReadTranscript(path, origin, sessionID, project string) (conversation.Conversation, error) {
	return ReadTranscriptContext(context.Background(), path, origin, sessionID, project)
}

func ReadTranscriptContext(ctx context.Context, path, origin, sessionID, project string) (conversation.Conversation, error) {
	request := CaptureRequest{Path: path, Origin: origin, SessionID: sessionID, Project: project}
	return ReadJSONLines(ctx, request, transcriptDecoder(origin))
}

func TestTranscriptChronologyUsesMessageTimestamp(t *testing.T) {
	data := []byte("{\"type\":\"response_item\",\"timestamp\":\"2026-01-02T12:00:00Z\",\"payload\":{\"type\":\"message\",\"role\":\"user\",\"content\":[{\"type\":\"input_text\",\"text\":\"hello\"}],\"timestamp\":\"2026-01-03T12:00:00Z\"}}\n")
	captured, err := ParseTranscript(data, "codex", "s", "p", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	got := captured.SourceTime
	if want := "2026-01-03T12:00:00Z"; got.Format(time.RFC3339) != want {
		t.Fatalf("timestamp=%s want=%s", got, want)
	}
}
