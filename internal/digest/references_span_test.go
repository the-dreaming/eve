package digest

import (
	"testing"

	"eve/internal/conversation"
)

func TestResolvedPartialEvidenceCoversWholeOriginalMessage(t *testing.T) {
	original := []conversation.Message{{Role: "user", Text: "first section; later section"}, {Role: "user", Text: "a later turn"}}
	_, first := ReferenceMessagesWithOriginal([]conversation.Message{{Role: "user", Text: "first section"}}, []EvidencePosition{{Message: 0, Offset: 0}}, original, 1)
	_, later := ReferenceMessagesWithOriginal([]conversation.Message{{Role: "user", Text: "section; later"}, {Role: "user", Text: "later section"}, original[1]}, []EvidencePosition{{Message: 0, Offset: 6}, {Message: 0, Offset: 15}, {Message: 1}}, original, 2)
	for id, ref := range later {
		first[id] = ref
	}
	if text, ok := first.Resolve("W1M1"); !ok || text != original[0].Text {
		t.Fatalf("resolved %q, %v", text, ok)
	}
	for _, id := range []string{"W2M1", "W2M2"} {
		if first.MessageFollowsAllEvidence("", "W1M1", id) {
			t.Fatalf("%s is inside resolved evidence", id)
		}
	}
	if !first.MessageFollowsAllEvidence("", "W1M1", "W2M3") {
		t.Fatal("subsequent turn must follow evidence")
	}
}
