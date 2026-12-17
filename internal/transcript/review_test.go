package transcript

import (
	"testing"
	"time"
)

func TestMixedCodexRepresentationsAndRepetitions(t *testing.T) {
	data := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"standing instruction"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"standing instruction"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"standing instruction"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"standing instruction"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"settled choice and durable self-contained state"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"settled choice and durable self-contained state"}]}}
{"type":"event_msg","timestamp":"2030-01-01T00:00:00Z","payload":{"type":"tool_call"}}`
	c, err := ParseTranscript([]byte(data), "codex", "s", "p", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Messages) != 3 {
		t.Fatalf("messages: %#v", c.Messages)
	}
	if !c.SourceTime.Equal(time.Unix(1, 0)) {
		t.Fatalf("tool affected chronology: %v", c.SourceTime)
	}
}
