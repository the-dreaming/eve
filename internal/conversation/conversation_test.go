package conversation

import (
	"strings"
	"testing"
	"time"
)

func TestCanonicalContentOmitsOnlyUnavailableTimestamps(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	c := Conversation{Messages: []Message{{Role: "user", Text: "hello"}, {Role: "assistant", Text: "answer", Timestamp: at}}}
	content := c.CanonicalContent()
	if content != `[{"Role":"user","Text":"hello"},{"Role":"assistant","Text":"answer","Timestamp":"2026-01-02T03:04:05Z"}]` || strings.Contains(content, "0001-01-01") {
		t.Fatalf("canonical content=%s", content)
	}
}

func TestCanonicalContentDistinguishesMessageBoundaries(t *testing.T) {
	one := Conversation{Messages: []Message{{Role: "user", Text: "hello\n\nASSISTANT: answer"}}}
	two := Conversation{Messages: []Message{{Role: "user", Text: "hello"}, {Role: "assistant", Text: "answer"}}}
	if one.Spine() != two.Spine() {
		t.Fatal("test requires identical display spines")
	}
	if one.CanonicalContent() == two.CanonicalContent() {
		t.Fatal("distinct message boundaries have identical canonical content")
	}
}
