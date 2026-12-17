package extraction

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"

	"eve/internal/conversation"
	"eve/internal/digest"
	"eve/internal/knowledge"
	"eve/internal/model"
	"eve/internal/observability"
)

type Generative struct {
	generator         model.Generator
	windowCharacters  int
	overlapCharacters int
	reviewer          model.Generator
	verifier          model.Generator
	decisionReviewer  model.Generator
}

const (
	defaultWindowBytes  = 20_000
	defaultOverlapBytes = 2_000
)

var _ Extractor = (*Generative)(nil)

func NewGenerative(generator, reviewer, verifier model.Generator) *Generative {
	return &Generative{generator: observability.Generator(generator, "extraction"), reviewer: observability.Generator(reviewer, "review"), verifier: observability.Generator(verifier, "grounding"), windowCharacters: defaultWindowBytes, overlapCharacters: defaultOverlapBytes}
}

func (extractor *Generative) WithDecisionRecovery(generator model.Generator) *Generative {
	extractor.decisionReviewer = observability.Generator(generator, "decision_recovery")
	return extractor
}

func (extractor *Generative) Extract(ctx context.Context, request Request) (_ []knowledge.Document, err error) {
	wholeExtraction := observability.Stage(request.SessionID, "extractor")
	defer func() { wholeExtraction(err) }()
	ctx = observability.WithSession(ctx, request.SessionID)
	windows := extractor.extractionWindows(request)
	var messageWindows []normalizedWindow
	if isSession(request) && request.Messages != nil {
		messageWindows = normalizedWindows(request.Messages, extractor.windowCharacters, extractor.overlapCharacters)
		if messageWindows == nil {
			return nil, fmt.Errorf("extraction window byte budget cannot fit a message rune and role")
		}
		windows = make([]string, len(messageWindows))
		for i, window := range messageWindows {
			windows[i] = (conversation.Conversation{Messages: window.messages}).Spine()
		}
	}
	log.Printf("digest %s: stage=extraction windows=%d spine_bytes=%d", request.SessionID, len(windows), len(request.Spine))
	responses := make([]string, 0, len(windows))
	var references digest.EvidenceReferences
	var windowResponses []digest.WindowResponse
	if isSession(request) {
		references = make(digest.EvidenceReferences)
	}
	for index, window := range windows {
		label := fmt.Sprintf("window %d/%d", index+1, len(windows))
		prompt := extractor.extractionPrompt(request, window)
		parse := digest.ParseRecordsWithAudit
		var windowReferences digest.EvidenceReferences
		if references != nil {
			var numbered string
			if messageWindows != nil {
				numbered, windowReferences = digest.ReferenceMessagesWithOriginal(messageWindows[index].messages, messageWindows[index].positions, request.Messages, index+1)
			} else {
				numbered, windowReferences = digest.ReferenceWindow(window, index+1)
			}
			maps.Copy(references, windowReferences)
			prompt = extractionGuidance + "\n\n" + digest.ReferencedPrompt(request.Project, numbered)
			parse = windowReferences.Parse
		}
		log.Printf("digest %s: stage=extraction_window event=start window=%d total=%d window_bytes=%d", request.SessionID, index+1, len(windows), len(window))
		windowStage := observability.Stage(request.SessionID, fmt.Sprintf("extraction_window_%d_of_%d", index+1, len(windows)))
		windowCtx := observability.WithStage(ctx, fmt.Sprintf("extraction_window_%d_of_%d", index+1, len(windows)))
		response, err := extractor.generateJSON(windowCtx, request.SessionID, label, prompt, window, parse)
		windowStage(err)
		if err != nil {
			return nil, err
		}
		log.Printf("digest %s: stage=extraction_window event=complete window=%d total=%d", request.SessionID, index+1, len(windows))
		if references != nil {
			windowResponses = append(windowResponses, digest.WindowResponse{Text: response, References: windowReferences})
		} else {
			responses = append(responses, response)
		}
	}

	ctx = observability.WithStage(ctx, "merge_and_review")
	log.Printf("digest %s: stage=merge_and_review event=start", request.SessionID)
	mergeAndReview := observability.Stage(request.SessionID, "merge_and_review")
	defer func() { mergeAndReview(err) }()
	var documents []knowledge.Document
	var audit digest.Audit
	if references != nil {
		log.Printf("digest %s: merging extraction windows=%d", request.SessionID, len(windows))
		documents, audit, err = digest.MergeWindowResponses(windowResponses, request.Spine)
	} else {
		response := responses[0]
		if len(responses) > 1 {
			log.Printf("digest %s: consolidating extraction provider=%s windows=%d spine_characters=%d", request.SessionID, request.Provider, len(windows), len(request.Spine))
			response, err = extractor.consolidate(observability.WithStage(ctx, "consolidation"), request, responses)
			if err != nil {
				return nil, err
			}
		}
		documents, audit, err = digest.ParseRecordsWithAudit(response, request.Spine)
	}
	if err != nil {
		return nil, fmt.Errorf("validate final digest response: %w", err)
	}
	if references != nil {
		log.Printf("digest %s: stage=fact_review event=start records=%d", request.SessionID, len(documents))
		documents, err = extractor.reviewCurrentFacts(observability.WithStage(ctx, "fact_review"), request, documents, references, &audit)
		if err != nil {
			return nil, err
		}
		if extractor.verifier != nil {
			documents = checkRuntimeClaims(request, documents, references, &audit)
			if extractor.decisionReviewer != nil {
				log.Printf("digest %s: stage=decision_recovery event=start", request.SessionID)
				documents, err = extractor.recoverDecisions(observability.WithStage(ctx, "decision_recovery"), request, documents, references, &audit)
				if err != nil {
					return nil, err
				}
			}
			log.Printf("digest %s: stage=grounding event=start records=%d", request.SessionID, len(documents))
			documents, err = extractor.verifyGrounding(observability.WithStage(ctx, "grounding"), request, documents, references, &audit)
			if err != nil {
				return nil, err
			}
		}
		documents = audit.DeduplicateReviewedFacts(documents)
	}
	assignProjectScope(documents, request.Project, audit.AcceptedScopes)
	log.Printf("digest %s: extraction provider=%s windows=%d %s", request.SessionID, request.Provider, len(windows), audit.Summary())
	for _, discard := range audit.Discards {
		candidate, err := json.Marshal(discard.Candidate)
		if err != nil {
			log.Printf("digest %s: could not encode discarded candidate: %v", request.SessionID, err)
			continue
		}
		log.Printf("digest %s: discarded kind=%s position=%d reason=%s candidate=%s", request.SessionID, discard.Kind, discard.Position, discard.Reason, candidate)
	}
	return documents, nil
}

type normalizedWindow struct {
	messages  []conversation.Message
	positions []digest.EvidencePosition
}

type messageChunk struct {
	message  conversation.Message
	position digest.EvidencePosition
}

func normalizedWindows(messages []conversation.Message, maxBytes, overlap int) []normalizedWindow {
	if maxBytes <= 0 {
		maxBytes = defaultWindowBytes
	}
	if overlap < 0 {
		overlap = 0
	}
	var chunks []messageChunk
	for position, message := range messages {
		text := message.Text
		offset := 0
		chunkLimit := maxBytes - len(message.Role) - 4
		if chunkLimit <= 0 {
			return nil
		}
		for len(text) > chunkLimit {
			end := chunkLimit
			for end > 0 && !utf8.RuneStart(text[end]) {
				end--
			}
			if end == 0 {
				return nil
			}
			part := message
			part.Text = text[:end]
			chunks = append(chunks, messageChunk{message: part, position: digest.EvidencePosition{Message: position, Offset: offset}})
			start := end - min(overlap, end/2)
			for start > 0 && !utf8.RuneStart(text[start]) {
				start--
			}
			if start == 0 {
				start = end
			}
			text = text[start:]
			offset += start
		}
		message.Text = text
		chunks = append(chunks, messageChunk{message: message, position: digest.EvidencePosition{Message: position, Offset: offset}})
	}
	if len(chunks) == 0 {
		return []normalizedWindow{{}}
	}
	var windows []normalizedWindow
	bridge := func(left, right messageChunk) {
		if left.position.Message+1 != right.position.Message || right.position.Offset != 0 {
			return
		}
		left.message = messages[left.position.Message]
		budget := maxBytes - len(left.message.Role) - len(right.message.Role) - 8
		if budget < 2*utf8.UTFMax {
			return
		}
		rightSize := min(len(right.message.Text), budget/2)
		for rightSize > 0 && rightSize < len(right.message.Text) && !utf8.RuneStart(right.message.Text[rightSize]) {
			rightSize--
		}
		right.message.Text = right.message.Text[:rightSize]
		leftBudget := budget - rightSize
		text := left.message.Text
		for start := 0; start < len(text) && rightSize > 0; {
			end := min(len(text), start+leftBudget)
			for end < len(text) && end > start && !utf8.RuneStart(text[end]) {
				end--
			}
			if end == start {
				break
			}
			part := left.message
			part.Text = text[start:end]
			position := left.position
			position.Offset = start
			windows = append(windows, normalizedWindow{messages: []conversation.Message{part, right.message}, positions: []digest.EvidencePosition{position, right.position}})
			if end == len(text) {
				break
			}
			next := start + max(1, (end-start)/2)
			if len(text)-next < leftBudget {
				next = max(start+1, len(text)-leftBudget)
			}
			for next < end && !utf8.RuneStart(text[next]) {
				next++
			}
			start = next
		}
	}
	for start := 0; start < len(chunks); {
		end, size := start, 0
		for end < len(chunks) {
			n := len(chunks[end].message.Text) + len(chunks[end].message.Role) + 4
			if end > start && size+n > maxBytes {
				break
			}
			size += n
			end++
		}
		var window normalizedWindow
		for _, chunk := range chunks[start:end] {
			window.messages = append(window.messages, chunk.message)
			window.positions = append(window.positions, chunk.position)
		}
		windows = append(windows, window)
		for i := start + 1; i < end; i++ {
			if chunks[i-1].position.Offset > 0 {
				bridge(chunks[i-1], chunks[i])
			}
		}
		if end == len(chunks) {
			break
		}
		bridge(chunks[end-1], chunks[end])
		next, used := end, 0
		for next > start+1 && (used < overlap || next == end) {
			next--
			used += len(chunks[next].message.Text) + 4
		}
		start = next
	}
	return windows
}

func (extractor *Generative) extractionWindows(request Request) []string {
	windows := digest.TranscriptWindows(request.Spine, extractor.windowCharacters, extractor.overlapCharacters)
	var boundedWindows []string
	for _, window := range windows {
		boundedWindows = append(boundedWindows, splitWindow(window, isSession(request))...)
	}
	return boundedWindows
}

func (extractor *Generative) extractionPrompt(request Request, window string) string {
	var prompt string
	if isSession(request) {
		prompt = digest.Prompt(request.Project, window)
	} else {
		prompt = digest.SourcePrompt(request.Project, request.Kind, request.Title, window)
	}
	return extractionGuidance + "\n\n" + prompt
}

func isSession(request Request) bool {
	return request.Kind == "" || request.Kind == "session"
}

func assignProjectScope(documents []knowledge.Document, project string, scopeCounts map[string]int) {
	if project == "" {
		return
	}
	for index := range documents {
		document := &documents[index]
		if document.Kind == "fact" && document.Scope == knowledge.ScopeGlobal && factNamesProject(*document, project) {
			document.Scope = knowledge.ScopeProject
			scopeCounts[string(knowledge.ScopeGlobal)]--
			scopeCounts[string(knowledge.ScopeProject)]++
		}
	}
}

const extractionGuidance = `Determine visibility from what the claim applies to. An implementation detail tied to the source project is project-scoped even if the technology is reusable. A convention intended to apply across projects is global.
Capture explicit user choices about architecture, dependencies, and defaults as decisions. Do not repeat a choice as a fact. Combine paraphrases of one claim into one record with its strongest evidence.`

func factNamesProject(document knowledge.Document, project string) bool {
	claim, _, _ := strings.Cut(document.Content, "\n")
	project = strings.ToLower(project)
	words := func(value string) []string {
		return strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
		})
	}
	for _, word := range words(claim) {
		if word == project {
			return true
		}
	}
	evidence, _ := document.Metadata["evidence"].(string)
	subject := strings.TrimLeft(strings.ToLower(strings.TrimSpace(evidence)), "`")
	for _, article := range []string{"the ", "o ", "a "} {
		subject = strings.TrimPrefix(subject, article)
	}
	tokens := words(subject)
	return len(tokens) > 0 && tokens[0] == project
}

type responseParser func(string, string) ([]knowledge.Document, digest.Audit, error)

func (extractor *Generative) consolidate(ctx context.Context, request Request, responses []string) (string, error) {
	prompt := digest.ConsolidationPrompt(request.Project, responses)
	if len(prompt) <= defaultWindowBytes {
		return extractor.generateJSON(ctx, request.SessionID, "consolidation", prompt, request.Spine, digest.ParseRecordsWithAudit)
	}
	combined := responses[0]
	for _, next := range responses[1:] {
		prompt := digest.ConsolidationPrompt(request.Project, []string{combined, next})
		var err error
		combined, err = extractor.generateJSON(ctx, request.SessionID, "consolidation", prompt, request.Spine, digest.ParseRecordsWithAudit)
		if err != nil {
			return "", err
		}
	}
	return combined, nil
}

func splitWindow(window string, transcript bool) []string {
	var speaker string
	if transcript {
		for _, prefix := range []string{"USER: ", "ASSISTANT: "} {
			if strings.HasPrefix(window, prefix) {
				speaker = prefix
				break
			}
		}
	}
	var parts []string
	for len(window) > defaultWindowBytes {
		end := defaultWindowBytes
		for end > defaultWindowBytes-utf8.UTFMax+1 && !utf8.RuneStart(window[end]) {
			end--
		}
		parts = append(parts, window[:end])
		overlap := end - defaultOverlapBytes
		start := overlap
		for start > overlap-utf8.UTFMax+1 && !utf8.RuneStart(window[start]) {
			start--
		}
		window = speaker + window[start:]
	}
	return append(parts, window)
}

func (extractor *Generative) generateJSON(ctx context.Context, sessionID, label, prompt, evidenceSpine string, parse responseParser) (string, error) {
	response, err := extractor.generator.Generate(ctx, prompt)
	if err != nil {
		return "", err
	}
	if _, _, err = parse(response, evidenceSpine); err == nil {
		return response, nil
	}

	log.Printf("digest %s: invalid structured response in %s (%v); retrying once with strict JSON instructions", sessionID, label, err)
	retryPrompt := "Return one valid JSON object only. It must start with { and end with }. Do not add analysis, explanations, or markdown.\n\n" + prompt
	response, err = extractor.generator.Generate(ctx, retryPrompt)
	if err != nil {
		return "", err
	}
	if _, _, err = parse(response, evidenceSpine); err != nil {
		return "", fmt.Errorf("digest model response for %s did not contain valid JSON after retry: %w", label, err)
	}
	return response, nil
}
