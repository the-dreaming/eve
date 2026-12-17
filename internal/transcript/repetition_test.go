package transcript

import (
	"testing"
	"time"
)

func TestCodexRepetitionsAcrossToolsAndUntrustedIDs(t *testing.T) {
	data := `{"type":"response_item","timestamp":"2024-01-01T00:00:00Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"continue"}],"id":"same"}}
{"type":"response_item","timestamp":"2030-01-01T00:00:00Z","payload":{"type":"function_call","name":"tool"}}
{"type":"response_item","timestamp":"2024-01-02T00:00:00Z","payload":{"type":"message","id":"same","role":"assistant","content":[{"type":"output_text","text":"continue"}]}}
{"type":"response_item","timestamp":"2024-01-03T00:00:00Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"continue"}],"id":"same"}}
{"type":"response_item","timestamp":"2024-01-04T00:00:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}],"id":"same"}}`
	c, err := ParseTranscript([]byte(data), "codex", "s", "p", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Messages) != 4 {
		t.Fatalf("messages: %#v", c.Messages)
	}
	for i, message := range c.Messages {
		if message.Text != "continue" || (i < 3 && message.Role != "assistant") || (i == 3 && message.Role != "user") {
			t.Fatalf("message %d: %#v", i, message)
		}
	}
	want := time.Date(2024, 1, 4, 0, 0, 0, 0, time.UTC)
	if !c.SourceTime.Equal(want) {
		t.Fatalf("source time = %v, want %v", c.SourceTime, want)
	}
}
