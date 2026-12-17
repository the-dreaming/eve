package extraction

import (
	"strings"
	"testing"
	"unicode/utf8"

	"eve/internal/conversation"
)

func TestWindowSmallBudgetsProgressAndBound(t *testing.T) {
	messages := []conversation.Message{{Role: "user", Text: strings.Repeat("😀é", 20)}}
	for budget := 1; budget <= 24; budget++ {
		for overlap := 0; overlap <= 24; overlap++ {
			windows := normalizedWindows(messages, budget, overlap)
			for _, window := range windows {
				size := 0
				for _, message := range window.messages {
					if !utf8.ValidString(message.Text) {
						t.Fatalf("invalid UTF-8 budget %d", budget)
					}
					size += len(message.Role) + 4 + len(message.Text)
				}
				if size > budget {
					t.Fatalf("budget %d size %d", budget, size)
				}
			}
		}
	}
}

func TestBridgeUsesOriginalAcrossChunkBoundary(t *testing.T) {
	messages := []conversation.Message{{Role: "assistant", Text: strings.Repeat("x", 58) + " Proponho usar SQLite."}, {Role: "user", Text: "Sim."}}
	windows := normalizedWindows(messages, 80, 0)
	for _, w := range windows {
		if len(w.messages) == 2 && strings.Contains(w.messages[0].Text, "Proponho usar SQLite.") && w.messages[1].Text == "Sim." {
			return
		}
	}
	t.Fatal("proposal spanning chunks not included in bridge")
}
