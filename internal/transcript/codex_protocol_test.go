package transcript

import (
	"testing"
	"time"
)

// These synthetic examples deliberately do not assume that matching text or IDs
// identify a single turn: neither field is a documented cross-record identity.
func TestCodexRepresentationAmbiguity(t *testing.T) {
	cases := []struct {
		name, data string
		count      int
	}{
		{"event only", `{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}`, 1},
		{"response only", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}`, 1},
		{"matching representations", `{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}`, 2},
		{"repeated turns", `{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}
{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}`, 2},
		{"tool between representations", `{"type":"event_msg","payload":{"type":"agent_message","message":"hello"}}
{"type":"response_item","payload":{"type":"function_call","name":"tool"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}}`, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := ParseTranscript([]byte(tc.data), "codex", "s", "p", time.Time{})
			if err != nil || len(c.Messages) != tc.count {
				t.Fatalf("messages=%#v err=%v", c.Messages, err)
			}
		})
	}
}
