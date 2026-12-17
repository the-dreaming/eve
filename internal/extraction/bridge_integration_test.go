package extraction

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"eve/internal/conversation"
)

func TestBridgeDecisionExtractionAndReview(t *testing.T) {
	for _, tc := range []struct {
		name, reply, review, grounding string
		accepted                       bool
		production                     bool
	}{
		{"approved", "Ok, pode aplicar.", "implicit", `{"rejections":[]}`, true, false},
		{"production-sized proposal", "Ok, pode aplicar.", "implicit", `{"rejections":[]}`, true, true},
		{"production qualification rejected", "Sim", "implicit", `{"rejections":[{"id":"decision-recovered-1","reason":"unsupported_claim","passage_id":"","quote":""}]}`, false, true},
		{"short portuguese approval", "Sim", "implicit", `{"rejections":[]}`, true, false},
		{"short english approval", "go ahead", "implicit", `{"rejections":[]}`, true, false},
		{"short approval rejected by review", "Sim", "none", `{"rejections":[]}`, false, false},
		{"qualification rejected by grounding", "Sim", "implicit", `{"rejections":[{"id":"decision-recovered-1","reason":"unsupported_claim","passage_id":"","quote":""}]}`, false, false},
		{"question", "É isso mesmo?", "none", `{"rejections":[]}`, false, false},
		{"review rejects", "Ok, pode aplicar.", "none", `{"rejections":[]}`, false, false},
		{"grounding fails", "Ok, pode aplicar.", "implicit", `invalid`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			windowSize, repeats := 100, 110
			if tc.production {
				windowSize, repeats = defaultWindowBytes, 1300
			}
			proposal := "Proponho remover o limite de quatro fatos por categoria. " + strings.Repeat("contexto técnico. ", repeats)
			if strings.Contains(tc.name, "qualification") {
				proposal += "Ressalva: somente para projetos locais."
			}
			proposal = strings.TrimSpace(proposal)
			messages := []conversation.Message{{Role: "assistant", Text: proposal}, {Role: "user", Text: tc.reply}}
			windows := normalizedWindows(messages, windowSize, 0)
			responses := make([]string, len(windows))
			id := 0
			for i, w := range windows {
				responses[i] = `{"problems":[],"facts":[],"preferences":[],"decisions":[]}`
				if len(w.messages) == 2 && strings.Contains(w.messages[0].Text, "Proponho remover o limite de quatro fatos por categoria.") && w.messages[1].Text == tc.reply {
					id = i + 1
					responses[i] = fmt.Sprintf(`{"problems":[],"facts":[],"preferences":[],"decisions":[{"decision":"Remover o limite de quatro fatos por categoria","evidence":"W%dM1","acceptance":"implicit","acceptance_evidence":"W%dM2","visibility":"project"}]}`, id, id)
				}
			}
			if id == 0 {
				t.Fatal("missing bridge")
			}
			generator := &responseGenerator{responses: responses}
			reviewer := &responseGenerator{responses: []string{fmt.Sprintf(`{"evidence_id":"W%dM2","acceptance":"%s"}`, id, tc.review)}}
			verifier := &responseGenerator{responses: []string{tc.grounding, tc.grounding}}
			extractor := NewGenerative(generator, nil, verifier).WithDecisionRecovery(reviewer)
			extractor.windowCharacters = windowSize
			extractor.overlapCharacters = 0
			spine := (conversation.Conversation{Messages: messages}).Spine()
			docs, err := extractor.Extract(context.Background(), Request{SessionID: "bridge", Project: "eve", Messages: messages, Spine: spine})
			if err != nil || (len(docs) == 1) != tc.accepted {
				t.Fatalf("docs=%#v err=%v reviewer calls=%d", docs, err, reviewer.calls)
			}
			if tc.review == "implicit" && (reviewer.calls != 1 || !strings.Contains(reviewer.prompts[0], proposal) || !strings.Contains(reviewer.prompts[0], tc.reply) || verifier.calls == 0 || !strings.Contains(verifier.prompts[0], proposal)) {
				t.Fatal("complete proposal and reply must be reviewed, and complete proposal grounded")
			}
			if tc.accepted && docs[0].Metadata["evidence"] != proposal {
				t.Fatalf("complete proposal missing from evidence: %#v", docs[0].Metadata)
			}
		})
	}
}
