package digest

import (
	"eve/internal/conversation"
	"testing"
)

func TestOverlappingEvidenceIsNotLater(t *testing.T) {
	messages := []conversation.Message{{Role: "user", Text: "alpha bravo charlie"}, {Role: "user", Text: "bravo charlie delta"}, {Role: "user", Text: "delta echo"}, {Role: "user", Text: "alpha bravo charlie"}}
	positions := []EvidencePosition{{Message: 0, Offset: 0}, {Message: 0, Offset: 6}, {Message: 0, Offset: 20}, {Message: 1, Offset: 0}}
	_, refs := ReferenceMessagesAt(messages, positions, 1)
	for _, tc := range []struct {
		id   string
		want bool
	}{{"W1M2", false}, {"W1M3", true}, {"W1M4", true}} {
		if got := refs.MessageFollowsAllEvidence("", "W1M1", tc.id); got != tc.want {
			t.Errorf("%s: %v", tc.id, got)
		}
	}
	for _, p := range refs.LaterPassages("", "W1M1", "bravo charlie", 10) {
		if p.ID == "W1M2" {
			t.Fatalf("overlap returned: %#v", p)
		}
	}
}
