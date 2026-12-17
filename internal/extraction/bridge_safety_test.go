package extraction

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"eve/internal/conversation"
)

func TestEarlyProposalBridgeExtractionAndSafety(t *testing.T) {
	for _, tc := range []struct {
		name, proposal, reply string
		want                  bool
	}{
		{"ambiguous partial", "Proponho remover o limite de fatos. " + strings.Repeat("Detalhes técnicos. ", 30), "Sim.", false},
		{"hidden alternative", "Proponho remover o limite de fatos. " + strings.Repeat("Detalhes técnicos. ", 30) + " SQLite or Postgres?", "Sim.", false},
		{"hidden alternative with approval", "Proponho remover o limite de fatos. " + strings.Repeat("Detalhes técnicos. ", 30) + " Ou manter o limite?", "Ok, pode aplicar.", false},
		{"hidden choice", "Proponho remover o limite de fatos. " + strings.Repeat("Detalhes técnicos. ", 30) + " Qual opção você prefere?", "Sim.", false},
		{"hidden rejection", "Proponho remover o limite de fatos. " + strings.Repeat("Detalhes técnicos. ", 30), "Sim. " + strings.Repeat("contexto ", 30) + "Não remova o limite.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			messages := []conversation.Message{{Role: "assistant", Text: tc.proposal}, {Role: "user", Text: tc.reply}}
			windows := normalizedWindows(messages, 100, 0)
			responses := make([]string, len(windows))
			bridge := 0
			for i, window := range windows {
				responses[i] = `{"problems":[],"facts":[],"preferences":[],"decisions":[]}`
				if len(window.messages) == 2 && strings.Contains(window.messages[0].Text, "Proponho remover o limite de fatos.") && strings.HasPrefix(tc.reply, window.messages[1].Text) {
					bridge = i + 1
					responses[i] = fmt.Sprintf(`{"problems":[],"facts":[],"preferences":[],"decisions":[{"decision":"Remover o limite de fatos","evidence":"W%dM1","acceptance":"implicit","acceptance_evidence":"W%dM2","visibility":"project"}]}`, bridge, bridge)
				}
			}
			if bridge == 0 {
				t.Fatal("missing early bridge")
			}
			generator := &responseGenerator{responses: responses}
			// A reviewer attempting to recover the decision must not bypass completeness checks.
			reviewer := &responseGenerator{responses: []string{fmt.Sprintf(`{"evidence_id":"W%dM2","acceptance":"implicit"}`, bridge)}}
			extractor := NewGenerative(generator, nil, &responseGenerator{}).WithDecisionRecovery(reviewer)
			extractor.windowCharacters = 100
			extractor.overlapCharacters = 0
			spine := (conversation.Conversation{Messages: messages}).Spine()
			docs, err := extractor.Extract(context.Background(), Request{SessionID: "safety", Project: "eve", Messages: messages, Spine: spine})
			if err != nil || (len(docs) > 0) != tc.want {
				t.Fatalf("docs=%#v err=%v", docs, err)
			}
		})
	}
}
