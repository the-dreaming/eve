package transcript

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

func TestCodexModernAndLegacyFormats(t *testing.T) {
	modern := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"question"},{"type":"input_image","image_url":"private"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"private"}}
{"type":"response_item","payload":{"type":"message","role":"tool","content":"private"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"thinking","thinking":"private"},{"type":"output_text","text":"answer"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}}
{"type":"item_completed","item":{"type":"message","role":"assistant","content":"private"}}`
	legacy := `{"type":"event_msg","payload":{"type":"user_message","message":"private user"}}
{"type":"event_msg","payload":{"type":"user_message","message":"private user"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"private agent"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"private agent"}}`
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)

	for _, data := range []string{modern, legacy + "\n" + modern} {
		logs.Reset()
		c, err := ParseTranscript([]byte(data), "codex", "private-session", "private-project", time.Time{})
		if err != nil || c.Spine() != "USER: question\n\nASSISTANT: answer\n\nASSISTANT: answer" {
			t.Fatalf("messages=%#v err=%v", c.Messages, err)
		}
		if data == modern && logs.Len() != 0 {
			t.Fatalf("unexpected log: %s", logs.String())
		}
		if data != modern {
			for _, kind := range []string{"user_message", "agent_message"} {
				if strings.Count(logs.String(), kind) != 1 {
					t.Fatalf("missing or repeated diagnostic: %s", logs.String())
				}
			}
			if strings.Contains(logs.String(), "private") {
				t.Fatalf("sensitive log: %s", logs.String())
			}
		}
	}
	logs.Reset()
	_, err := ParseTranscript([]byte(legacy), "codex", "private-session", "private-project", time.Time{})
	if err == nil || !strings.Contains(err.Error(), "unsupported codex transcript format") || strings.Contains(err.Error(), "private") {
		t.Fatalf("error=%v", err)
	}
	if strings.Count(logs.String(), "user_message") != 1 || strings.Count(logs.String(), "agent_message") != 1 || strings.Contains(logs.String(), "private") {
		t.Fatalf("diagnostics: %s", logs.String())
	}
}

func TestCodexStringContentIsNotConversational(t *testing.T) {
	bare := `{"type":"response_item","payload":{"type":"message","role":"user","content":"private string"}}`
	legacy := `{"type":"event_msg","payload":{"type":"user_message","message":"private legacy"}}`
	modern := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"valid"}]}}`
	if _, err := ParseTranscript([]byte(bare), "codex", "s", "p", time.Time{}); err == nil {
		t.Fatal("accepted string-only transcript")
	}
	if _, err := ParseTranscript([]byte(legacy+"\n"+bare), "codex", "s", "p", time.Time{}); err == nil || !strings.Contains(err.Error(), "unsupported codex transcript format") {
		t.Fatalf("legacy and string content: %v", err)
	}
	c, err := ParseTranscript([]byte(bare+"\n"+modern), "codex", "s", "p", time.Time{})
	if err != nil || c.Spine() != "ASSISTANT: valid" {
		t.Fatalf("messages=%#v err=%v", c.Messages, err)
	}
}

func TestCodexRequiresNonemptyConversationAfterFiltering(t *testing.T) {
	contextOnly := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>private</environment_context>"}]}}`
	empty := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"  "}]}}`
	valid := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}`
	for _, data := range []string{contextOnly, empty, contextOnly + "\n" + empty} {
		if _, err := ParseTranscript([]byte(data), "codex", "s", "p", time.Time{}); err == nil {
			t.Fatal("accepted empty conversation")
		}
		c, err := ParseTranscript([]byte(data+"\n"+valid), "codex", "s", "p", time.Time{})
		if err != nil || c.Spine() != "USER: hello" {
			t.Fatalf("messages=%#v err=%v", c.Messages, err)
		}
	}
	claude := `{"type":"user","message":{"content":"<system-reminder>private</system-reminder>"}}`
	c, err := ParseTranscript([]byte(claude), "claude", "s", "p", time.Time{})
	if err != nil || len(c.Messages) != 0 {
		t.Fatalf("Claude behavior changed: messages=%#v err=%v", c.Messages, err)
	}
}

func TestCodexToolOnlyIsNotConversational(t *testing.T) {
	data := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"tool_use","id":"x"}]}}`
	if _, err := ParseTranscript([]byte(data), "codex", "s", "p", time.Time{}); err == nil {
		t.Fatal("accepted tool-only transcript")
	}
}
