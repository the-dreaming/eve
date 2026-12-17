package extraction

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"eve/internal/conversation"
)

func TestLongUserMessageExplicitExtraction(t *testing.T) {
	text := strings.Repeat("Contexto anterior. ", 20) + "Prefiro nomes descritivos em funções. Remova o limite de fatos. " + strings.Repeat("Contexto posterior. ", 20)
	messages := []conversation.Message{{Role: "user", Text: text}}
	windows := normalizedWindows(messages, 120, 40)
	responses := make([]string, len(windows))
	found := false
	for i, w := range windows {
		responses[i] = `{"problems":[],"facts":[],"preferences":[],"decisions":[]}`
		if strings.Contains(w.messages[0].Text, "Prefiro nomes descritivos em funções. Remova o limite de fatos.") && !found {
			found = true
			responses[i] = fmt.Sprintf(`{"problems":[],"facts":[],"preferences":[{"preference":"Prefiro nomes descritivos em funções","evidence":"W%dM1","acceptance":"explicit","visibility":"global"}],"decisions":[{"decision":"Remova o limite de fatos","evidence":"W%dM1","acceptance":"explicit","visibility":"project"}]}`, i+1, i+1)
		}
	}
	if !found {
		t.Fatal("missing directive window")
	}
	extractor := NewGenerative(&responseGenerator{responses: responses}, nil, nil)
	extractor.windowCharacters, extractor.overlapCharacters = 120, 40
	docs, err := extractor.Extract(context.Background(), Request{SessionID: "long-user", Project: "eve", Messages: messages, Spine: (conversation.Conversation{Messages: messages}).Spine()})
	if err != nil || len(docs) != 2 {
		t.Fatalf("docs=%#v err=%v", docs, err)
	}
	for _, doc := range docs {
		if doc.Metadata["evidence"] != strings.TrimSpace(text) {
			t.Fatalf("missing original context: %#v", doc.Metadata)
		}
	}
}
