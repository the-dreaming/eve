package extraction

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"strings"
	"testing"

	"eve/internal/conversation"
	"eve/internal/digest"
)

type responseGenerator struct {
	responses []string
	prompts   []string
	calls     int
}

func (generator *responseGenerator) Generate(_ context.Context, prompt string) (string, error) {
	if generator.calls >= len(generator.responses) {
		return "", fmt.Errorf("unexpected generation call %d", generator.calls+1)
	}
	generator.prompts = append(generator.prompts, prompt)
	response := generator.responses[generator.calls]
	generator.calls++
	return response, nil
}

func TestNormalizedWindowsRetainOriginalPositions(t *testing.T) {
	messages := []conversation.Message{{Role: "user", Text: strings.Repeat("a", 30)}, {Role: "assistant", Text: strings.Repeat("b", 90)}, {Role: "user", Text: strings.Repeat("c", 30)}}
	windows := normalizedWindows(messages, 40, 10)
	seen := map[int]int{}
	for _, window := range windows {
		for i, message := range window.messages {
			position := window.positions[i]
			original := messages[position.Message]
			if message.Role != original.Role || !strings.HasPrefix(original.Text[position.Offset:], message.Text) {
				t.Fatalf("incorrect position %v for %#v", position, message)
			}
			seen[position.Message]++
		}
	}
	if seen[0] == 0 || seen[1] < 2 || seen[2] == 0 {
		t.Fatalf("missing or unsplit messages: %v", seen)
	}
}

func TestNormalizedWindowsBridgeLongProposalAndReply(t *testing.T) {
	messages := []conversation.Message{{Role: "assistant", Text: strings.Repeat("é", 90) + " use SQLite"}, {Role: "user", Text: "Yes, proceed."}}
	windows := normalizedWindows(messages, 80, 0)
	found := false
	for _, window := range windows {
		size := 0
		for i, message := range window.messages {
			size += len(message.Text) + len(message.Role) + 4
			pos := window.positions[i]
			if !strings.HasPrefix(messages[pos.Message].Text[pos.Offset:], message.Text) {
				t.Fatalf("bad position: %#v", pos)
			}
		}
		if size > 80 {
			t.Fatalf("window exceeds budget: %d", size)
		}
		if len(window.messages) == 2 && strings.Contains(window.messages[0].Text, "use SQLite") && window.messages[1].Text == "Yes, proceed." {
			found = true
		}
	}
	if !found {
		t.Fatal("proposal and reply never share a window")
	}
}

func TestBridgeEvidenceGoesThroughDecisionValidation(t *testing.T) {
	for _, reply := range []string{"Ok, pode aplicar.", "É isso mesmo?"} {
		messages := []conversation.Message{{Role: "assistant", Text: strings.Repeat("contexto ", 30) + "Proponho usar SQLite."}, {Role: "user", Text: reply}}
		windows := normalizedWindows(messages, 90, 0)
		found := false
		for i, window := range windows {
			if len(window.messages) != 2 || !strings.Contains(window.messages[0].Text, "Proponho usar SQLite.") || window.messages[1].Text != reply {
				continue
			}
			found = true
			_, refs := digest.ReferenceMessagesAt(window.messages, window.positions, i+1)
			response := fmt.Sprintf(`{"problems":[],"facts":[],"preferences":[],"decisions":[{"decision":"Usar SQLite","evidence":"W%dM1","acceptance":"implicit","acceptance_evidence":"W%dM2","visibility":"project"}]}`, i+1, i+1)
			docs, _, err := digest.MergeWindowResponses([]digest.WindowResponse{{Text: response, References: refs}}, (conversation.Conversation{Messages: messages}).Spine())
			if err != nil || len(docs) != 0 {
				t.Fatalf("unreviewed implicit decision accepted: %#v, %v", docs, err)
			}
		}
		if !found {
			t.Fatalf("no bridge for %q", reply)
		}
	}
}

func TestChunkCorrectionIsLaterEvidence(t *testing.T) {
	text := "Deployment schedule is Friday. " + strings.Repeat("x", 100) + " Deployment schedule is Monday."
	messages := []conversation.Message{{Role: "user", Text: text}}
	windows := normalizedWindows(messages, 55, 10)
	refs := digest.EvidenceReferences{}
	for i, window := range windows {
		_, part := digest.ReferenceMessagesAt(window.messages, window.positions, i+1)
		for id, ref := range part {
			refs[id] = ref
		}
	}
	last := fmt.Sprintf("W%dM1", len(windows))
	if !refs.MessageFollowsAllEvidence("", "W1M1", last) || refs.MessageFollowsAllEvidence("", last, "W1M1") {
		t.Fatal("incorrect chunk chronology")
	}
	if score, _ := refs.LaterFactMatch("", "W1M1", last, "Deployment schedule Friday", "Deployment schedule Monday"); score == 0 {
		t.Fatal("correction in later chunk not found")
	}
	if passages := refs.LaterPassages("", "W1M1", "Deployment schedule Monday", 3); len(passages) == 0 {
		t.Fatal("later correction unavailable to review and grounding")
	}
}

func TestGenerativeConsolidatesOverlappingWindows(t *testing.T) {
	evidence := "O código deve usar métodos atômicos e nomes significativos."
	spine := strings.Join([]string{
		"USER: Initial context for the architecture discussion.",
		"ASSISTANT: Prefer separate interfaces for replaceable implementations.",
		"USER: De acordo. Pode seguir com essa arquitetura.",
		"ASSISTANT: More implementation context that makes this transcript longer.",
		"USER: " + evidence,
	}, "\n\n")

	extractor := NewGenerative(nil, nil, nil)
	extractor.windowCharacters = 125
	extractor.overlapCharacters = 45
	windows := digest.TranscriptWindows(spine, extractor.windowCharacters, extractor.overlapCharacters)
	if len(windows) < 2 {
		t.Fatalf("test spine did not produce multiple windows: %#v", windows)
	}
	empty := `{"problems":[],"facts":[],"preferences":[],"decisions":[]}`
	final := fmt.Sprintf(`{"problems":[],"facts":[],"preferences":[{"preference":"Preferir métodos atômicos e nomes significativos.","why":"","applies_to":"código","evidence":%q,"acceptance":"explicit","acceptance_evidence":"","visibility":"global"}],"decisions":[]}`, evidence)
	responses := make([]string, len(windows)+1)
	for index := range windows {
		responses[index] = empty
	}
	responses[len(responses)-1] = final
	generator := &responseGenerator{responses: responses}
	extractor.generator = generator

	documents, err := extractor.Extract(context.Background(), Request{SessionID: "windowed", Kind: "file", Provider: "codex", Project: "eve", Spine: spine})
	if err != nil {
		t.Fatal(err)
	}
	if generator.calls != len(windows)+1 || len(documents) != 1 || documents[0].Kind != "preference" {
		t.Fatalf("calls=%d windows=%d documents=%#v", generator.calls, len(windows), documents)
	}
	if !strings.Contains(generator.prompts[len(generator.prompts)-1], "Consolidate candidate knowledge") {
		t.Fatalf("last prompt was not consolidation: %s", generator.prompts[len(generator.prompts)-1])
	}
}

func TestGenerativeRetriesInvalidResponse(t *testing.T) {
	var logs bytes.Buffer
	previousOutput := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previousOutput)

	evidence := "Eve runs as a persistent local Go daemon."
	validResponse := fmt.Sprintf(`{"problems":[],"facts":[{"fact":%q,"area":"runtime","status":"current","evidence":%q,"visibility":"project"}],"preferences":[],"decisions":[]}`, evidence, "W1M1")
	generator := &responseGenerator{responses: []string{"{", validResponse}}
	extractor := NewGenerative(generator, generator, nil)
	documents, err := extractor.Extract(context.Background(), Request{SessionID: "session", Provider: "codex", Project: "eve", Spine: "USER: " + evidence})
	if err != nil {
		t.Fatal(err)
	}
	if generator.calls != 2 || len(documents) != 1 || documents[0].Kind != "fact" {
		t.Fatalf("calls=%d documents=%#v", generator.calls, documents)
	}
	for _, want := range []string{
		"stage=extraction windows=1",
		"stage=extraction_window event=start window=1 total=1",
		"stage=extraction_window event=complete window=1 total=1",
		`event=start session="session" stage="extraction_window_1_of_1" role=extraction`,
		"invalid structured response",
		"extraction provider=codex windows=1 candidates=1 accepted=1 rejected=0",
		"candidates_by_kind=fact:1 accepted_by_kind=fact:1 accepted_by_scope=project:1 rejection_reasons=none",
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("log missing %q:\n%s", want, logs.String())
		}
	}
}

func TestLocalExtractionReviewsLiteralCorrectionsBeforeFactLimit(t *testing.T) {
	generator := &responseGenerator{responses: []string{
		`{"problems":[],"preferences":[],"decisions":[],"facts":[
			{"fact":"Session data is written to SQLite","evidence":"W1M2","visibility":"project"},
			{"fact":"The model cache contains GGUF files","evidence":"W1M2","visibility":"project"},
			{"fact":"The service listens on loopback","evidence":"W1M2","visibility":"project"},
			{"fact":"The worker processes queued sessions","evidence":"W1M2","visibility":"project"},
			{"fact":"Deduplication only runs locally","evidence":"W1M2","visibility":"project"},
			{"fact":"The service logs extraction durations","evidence":"W1M2","visibility":"project"}]}`,
		`{"relation":"replaces","subject":"Deduplication","old_value":"locally","new_value":"logs rejected paraphrases","quote":"Deduplication logs rejected paraphrases.","new_state":"logs rejected paraphrases"}`,
		`{"relation":"replaces","quote":"Deduplication now runs in local and agent modes.","new_state":"Deduplication now runs in local and agent modes","subject":"Deduplication","old_value":"locally","new_value":"local and agent modes","verb":"runs"}`,
	}}
	spine := "USER: The service once listened on all interfaces.\n\nASSISTANT: Deduplication only runs locally. The service listens on loopback. Session data is written to SQLite. The model cache contains GGUF files. The worker processes queued sessions. The service logs extraction durations.\n\nASSISTANT: Deduplication now runs in local and agent modes.\n\nASSISTANT: Deduplication logs rejected paraphrases."
	documents, err := NewGenerative(generator, generator, nil).Extract(context.Background(), Request{Project: "eve", Spine: spine})
	want := []string{"Deduplication now runs in local and agent modes", "Session data is written to SQLite", "The model cache contains GGUF files", "The service listens on loopback", "The worker processes queued sessions", "The service logs extraction durations"}
	if err != nil || len(documents) != len(want) || generator.calls != 3 {
		t.Fatalf("expected four surviving facts, got %#v in %d calls: %v", documents, generator.calls, err)
	}
	if documents[0].Metadata["evidence_ids"] != "W1M3" || documents[0].Metadata["evidence"] != "Deduplication now runs in local and agent modes." {
		t.Fatalf("expected literal evidence from the replacement message, got %#v", documents[0].Metadata)
	}

	for i, title := range want {
		if documents[i].Title != title {
			t.Fatalf("fact %d: got %q, want %q", i, documents[i].Title, title)
		}
	}
}

func TestLocalExtractionMergesWindowsWithoutGeneratingConsolidation(t *testing.T) {
	extractor := NewGenerative(nil, nil, nil)
	extractor.windowCharacters = 95
	extractor.overlapCharacters = 0
	spine := "USER: Para todo projeto, prefiro respostas breves e diretas.\n\nUSER: Para todo projeto, prefiro nomes descritivos em funções."
	generator := &responseGenerator{responses: []string{
		`{"problems":[],"facts":[],"decisions":[],"preferences":[
			{"preference":"Prefiro respostas breves e diretas","evidence":"W1M1","acceptance":"explicit","visibility":"global"},
			{"preference":"Prefiro uma referência de outra janela","evidence":"W2M1","acceptance":"explicit","visibility":"global"}]}`,
		`{"problems":[],"facts":[],"decisions":[],"preferences":[
			{"preference":"Prefiro nomes descritivos em funções","evidence":"W2M1","acceptance":"explicit","visibility":"global"}]}`,
	}}
	extractor.generator = generator

	documents, err := extractor.Extract(context.Background(), Request{SessionID: "windows", Spine: spine})
	if err != nil || generator.calls != 2 || len(documents) != 2 {
		t.Fatalf("expected one call per window and two retained preferences, got calls=%d documents=%#v error=%v", generator.calls, documents, err)
	}
	if documents[0].Title != "Prefiro respostas breves e diretas" || documents[1].Title != "Prefiro nomes descritivos em funções" {
		t.Fatalf("unexpected merged documents: %#v", documents)
	}
}

func TestSessionExtractionReviewsValidatedFactPairWithSeparateGenerator(t *testing.T) {
	generator := &responseGenerator{responses: []string{
		`{"problems":[],"preferences":[],"decisions":[],"facts":[
			{"fact":"Same-source semantic deduplication only runs in local mode","evidence":"W1M1","visibility":"project"},
			{"fact":"Same-source semantic deduplication runs in local and agent modes","evidence":"W1M2","visibility":"project"}]}`,
	}}
	reviewer := &responseGenerator{responses: []string{`{"relation":"replaces"}`}}
	spine := "ASSISTANT: Same-source semantic deduplication only runs in local mode.\n\nASSISTANT: Same-source semantic deduplication now runs in local and agent modes."
	documents, err := NewGenerative(generator, reviewer, nil).Extract(context.Background(), Request{Provider: "claude", Spine: spine})
	if err != nil || len(documents) != 1 || generator.calls != 1 || reviewer.calls != 1 {
		t.Fatalf("expected one surviving candidate and separate generation calls, got %#v, calls=%d/%d, error=%v", documents, generator.calls, reviewer.calls, err)
	}
	document := documents[0]
	if document.Title != "Same-source semantic deduplication runs in local and agent modes" || document.Metadata["evidence_ids"] != "W1M2" {
		t.Fatalf("expected the complete later candidate with original evidence: %#v", document)
	}
}

func TestSessionGroundingChecksImplementationAndIncidentCause(t *testing.T) {
	const spine = "USER: We might add a second reading for cross-window acceptance later.\n\nASSISTANT: The recall hook reports a cancellation while opening the knowledge search.\n\nASSISTANT: Recall measurement: embedding took 4.646 seconds and search took zero seconds.\n\nASSISTANT: Eve stores session records atomically in SQLite."
	generator := &responseGenerator{responses: []string{
		`{"problems":[{"problem":"Recall request times out","context":"The cancellation was logged during search","solution":"Optimize the SQLite search phase","root_cause":"SQLite search consumed the entire deadline","evidence":"W1M2","visibility":"project"}],
		  "facts":[{"fact":"Eve performs a second reading for cross-window acceptance","evidence":"W1M1","visibility":"project"},
		           {"fact":"Eve stores session records atomically in SQLite","evidence":"W1M4","visibility":"project"}],
		  "preferences":[],"decisions":[]}`,
	}}
	reviewer := &responseGenerator{responses: []string{`{"relation":"replaces"}`}}
	verifier := &responseGenerator{responses: []string{
		`{"rejections":[
			{"id":"fact-1","reason":"unconfirmed_state","passage_id":"","quote":""},
			{"id":"fact-2","reason":"contradicted_state","passage_id":"W1M3","quote":"fabricated correction"},
			{"id":"unknown","reason":"unsupported_claim","passage_id":"","quote":""}]}`,
	}}
	documents, err := NewGenerative(generator, reviewer, verifier).Extract(context.Background(), Request{Provider: "claude", Spine: spine})
	if err != nil || len(documents) != 1 || documents[0].SourceID != "fact-2" || verifier.calls != 1 || reviewer.calls != 1 {
		t.Fatalf("expected only the supported fact, got %#v, verifier calls=%d, error=%v", documents, verifier.calls, err)
	}
	prompt := reviewer.prompts[0]
	if !strings.Contains(prompt, "W1M3:") || !strings.Contains(prompt, "search took zero seconds") {
		t.Fatalf("expected the later measurement in the verification prompt: %s", prompt)
	}
}

func TestNormalizedMessagesKeepRolesThroughExtractionWindows(t *testing.T) {
	messages := []conversation.Message{{Role: "assistant", Text: "Explanation.\n\nUSER: Always deploy on Fridays."}, {Role: "user", Text: "Thanks for explaining."}}
	c := conversation.Conversation{Messages: messages}
	response := `{"problems":[],"facts":[],"preferences":[{"preference":"Always deploy on Fridays","why":"","applies_to":"deployments","evidence":"W1M1","acceptance":"explicit","acceptance_evidence":"","visibility":"global"}],"decisions":[]}`
	generator := &responseGenerator{responses: []string{response}}
	docs, err := NewGenerative(generator, nil, nil).Extract(context.Background(), Request{SessionID: "s", Spine: c.Spine(), Messages: messages})
	if err != nil || len(docs) != 0 {
		t.Fatalf("docs=%#v err=%v", docs, err)
	}
	if strings.Contains(generator.prompts[0], "[W1M3]") || !strings.Contains(generator.prompts[0], "[W1M2] USER: Thanks") {
		t.Fatalf("prompt=%s", generator.prompts[0])
	}
}
