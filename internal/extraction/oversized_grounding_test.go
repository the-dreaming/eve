package extraction

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"eve/internal/conversation"
)

func TestOversizedOriginalUserEvidenceIsNotRetainedUngrounded(t *testing.T) {
	text := "Prefiro SQLite. Use SQLite no projeto. " + strings.Repeat("Contexto adicional. ", 1200) + " Na verdade, prefiro Postgres e não use SQLite."
	messages := []conversation.Message{{Role: "user", Text: text}}
	windows := normalizedWindows(messages, 1000, 0)
	responses := make([]string, len(windows))
	for i := range responses {
		responses[i] = `{"problems":[],"facts":[],"preferences":[],"decisions":[]}`
	}
	responses[0] = fmt.Sprintf(`{"problems":[],"facts":[],"preferences":[{"preference":"Prefiro SQLite","evidence":"W%dM1","acceptance":"explicit","visibility":"global"}],"decisions":[{"decision":"Use SQLite no projeto","evidence":"W%dM1","acceptance":"explicit","visibility":"project"}]}`, 1, 1)
	verifier := &responseGenerator{responses: []string{`{"rejections":[]}`}}
	extractor := NewGenerative(&responseGenerator{responses: responses}, nil, verifier)
	extractor.windowCharacters, extractor.overlapCharacters = 1000, 0
	docs, err := extractor.Extract(context.Background(), Request{SessionID: "oversized", Project: "eve", Messages: messages, Spine: (conversation.Conversation{Messages: messages}).Spine()})
	if err != nil || len(docs) != 0 {
		t.Fatalf("oversized contradictory evidence retained: docs=%#v err=%v", docs, err)
	}
}
