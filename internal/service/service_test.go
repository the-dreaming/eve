package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"eve/internal/api"
	"eve/internal/conversation"
	"eve/internal/extraction"
	"eve/internal/knowledge"
	"eve/internal/reconciliation"
	"eve/internal/retrieval"
	"eve/internal/storage/sqlite"
	transcriptadapter "eve/internal/transcript"
)

const testEmbeddingVersion = "test-model-v1"

type fakeModelEngine struct {
	mu            sync.Mutex
	generated     []string
	generateCalls int
	embedCalls    int
	generateErr   error
	embedErr      error
}

type fakeReconciler struct {
	requests []reconciliation.Request
	relation reconciliation.Relation
	err      error
}

func (f *fakeReconciler) Reconcile(_ context.Context, request reconciliation.Request) ([]reconciliation.Action, error) {
	f.requests = append(f.requests, request)
	if f.err != nil || len(request.New) == 0 || len(request.Existing) == 0 {
		return nil, f.err
	}
	if f.relation == "" {
		return nil, nil
	}
	return []reconciliation.Action{{NewSourceID: request.New[0].SourceID, ExistingSourceID: request.Existing[0].SourceID, Relation: f.relation}}, nil
}

func (f *fakeModelEngine) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.embedCalls++
	if f.embedErr != nil {
		return nil, f.embedErr
	}
	vectors := make([][]float32, len(texts))
	for i := range texts {
		vectors[i] = []float32{1, 0}
	}
	return vectors, nil
}

func (f *fakeModelEngine) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	vectors, err := f.Embed(ctx, []string{query})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (f *fakeModelEngine) Generate(_ context.Context, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := f.generateCalls
	f.generateCalls++
	if f.generateErr != nil {
		return "", f.generateErr
	}
	if call >= len(f.generated) {
		return "", fmt.Errorf("unexpected Generate call %d", call+1)
	}
	return f.generated[call], nil
}

func (f *fakeModelEngine) Close() error { return nil }

func openTestRepository(t *testing.T) *sqlite.Repository {
	t.Helper()
	repository, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "memory.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repository.Close() })
	return repository
}

func newTestService(repository knowledge.Repository, corpus retrieval.Corpus, models *fakeModelEngine, queueCapacity int) *Service {
	return NewWithQueueCapacity(Dependencies{
		Repository: repository,
		Embedder:   models,
		Extractor:  extraction.NewGenerative(models, models, nil),
		Retriever:  retrieval.NewHybrid(corpus),
	}, queueCapacity)
}

func requestJSON(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &payload)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

func TestRecallPolicyIsIndependentOfSource(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	if err := repo.Upsert(ctx, knowledge.Document{Source: "test", SourceID: "one", Title: "Cache", Content: "Go cache", Scope: knowledge.ScopeGlobal, Vector: []float32{1, 0}}); err != nil {
		t.Fatal(err)
	}
	service := newTestService(repo, repo, &fakeModelEngine{}, 1)
	request := ContextRequest{Source: "cli", SessionID: "s", Prompt: "Go cache"}
	if _, ok := service.Recall(ctx, request, HookRecallPolicy); ok {
		t.Fatal("hook policy accepted short query")
	}
	result, ok := service.Recall(ctx, request, CLIRecallPolicy)
	if !ok || len(result.Hits) != 1 {
		t.Fatalf("CLI policy: %#v %v", result, ok)
	}
	request.Source = "other"
	result, ok = service.Recall(ctx, request, CLIRecallPolicy)
	if !ok || len(result.Hits) != 1 {
		t.Fatalf("source affected policy: %#v %v", result, ok)
	}
}

func TestServiceRoutesAuthenticateAndRecallKnowledge(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	if err := repo.Upsert(ctx, knowledge.Document{
		Source: "transcripts", SourceID: "persistent", Title: "Persistent daemon",
		Content: "Prompt hooks call one resident Go service.", Scope: knowledge.ScopeGlobal, Vector: []float32{1, 0},
	}); err != nil {
		t.Fatal(err)
	}
	models := &fakeModelEngine{}
	service := newTestService(repo, repo, models, 1)
	handler := service.Routes("secret")

	if got := requestJSON(t, handler, http.MethodGet, "/health", "wrong", nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized health status = %d", got.Code)
	}
	health := requestJSON(t, handler, http.MethodGet, "/health", "secret", nil)
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"ok":true`) || !strings.Contains(health.Body.String(), `"knowledge"`) {
		t.Fatalf("health response = %d %s", health.Code, health.Body.String())
	}

	recall := requestJSON(t, handler, http.MethodPost, "/recall", "secret", api.HookPayload{Prompt: "How do prompt hooks avoid model reloads?"})
	if recall.Code != http.StatusOK {
		t.Fatalf("recall status = %d: %s", recall.Code, recall.Body.String())
	}
	var response map[string]string
	if err := json.Unmarshal(recall.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(response["context"], "Persistent daemon") || !strings.Contains(response["context"], "KB RECALL") {
		t.Fatalf("unexpected recall context: %q", response["context"])
	}
	if models.embedCalls != 1 {
		t.Fatalf("embed calls = %d, want 1", models.embedCalls)
	}

	short := requestJSON(t, handler, http.MethodPost, "/recall", "secret", api.HookPayload{Prompt: "short"})
	if short.Code != http.StatusOK || short.Body.String() != "{}\n" {
		t.Fatalf("short prompt response = %d %q", short.Code, short.Body.String())
	}
}

func TestSessionBootstrapLoadsOnlyBoundedActiveProjectContext(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	documents := []knowledge.Document{
		{Source: "sessions", SourceID: "older", TS: "2026-10-01T00:00:00Z", Title: "Older project decision", Content: "older content", Kind: "decision", Scope: knowledge.ScopeProject, Project: "eve"},
		{Source: "sessions", SourceID: "newer", TS: "2026-11-01T00:00:00Z", Title: "Newer project decision", Content: "newer content", Kind: "decision", Scope: knowledge.ScopeProject, Project: "eve"},
		{Source: "sessions", SourceID: "other", TS: "2026-11-02T00:00:00Z", Title: "Other project", Content: "must not appear", Kind: "decision", Scope: knowledge.ScopeProject, Project: "other"},
		{Source: "manual", SourceID: "global", TS: "2026-11-03T00:00:00Z", Title: "Global knowledge", Content: "must not appear", Kind: "fact", Scope: knowledge.ScopeGlobal},
		{Source: "sessions", SourceID: "retired", TS: "2026-11-04T00:00:00Z", Title: "Retired project fact", Content: "must not appear", Kind: "fact", Scope: knowledge.ScopeProject, Project: "eve", Status: knowledge.StatusSuperseded},
	}
	for _, document := range documents {
		if err := repo.Upsert(ctx, document); err != nil {
			t.Fatal(err)
		}
	}
	models := &fakeModelEngine{}
	handler := newTestService(repo, repo, models, 1).Routes("secret")
	bootstrap := requestJSON(t, handler, http.MethodPost, "/bootstrap", "secret", api.HookPayload{Source: "codex", SessionID: "session", CWD: "/workspace/eve"})
	if bootstrap.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d: %s", bootstrap.Code, bootstrap.Body.String())
	}
	var response api.RecallResponse
	if err := json.Unmarshal(bootstrap.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(response.Context, "Newer project decision") || !strings.Contains(response.Context, "Older project decision") || !strings.Contains(response.Context, "KB PROJECT CONTEXT") {
		t.Fatalf("bootstrap context = %q", response.Context)
	}
	if strings.Index(response.Context, "Newer project decision") > strings.Index(response.Context, "Older project decision") {
		t.Fatalf("bootstrap context is not newest first: %q", response.Context)
	}
	for _, excluded := range []string{"Other project", "Global knowledge", "Retired project fact", "must not appear"} {
		if strings.Contains(response.Context, excluded) {
			t.Fatalf("bootstrap included %q: %q", excluded, response.Context)
		}
	}
	if models.embedCalls != 0 {
		t.Fatalf("bootstrap loaded the embedding model %d times", models.embedCalls)
	}
}

func TestSessionBootstrapBoundsContextLength(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	if err := repo.Upsert(ctx, knowledge.Document{
		Source: "manual", SourceID: "large", TS: "2026-11-01T00:00:00Z", Title: "Large project note",
		Content: strings.Repeat("á", maximumBootstrapContentLength), Kind: "fact", Scope: knowledge.ScopeProject, Project: "eve",
	}); err != nil {
		t.Fatal(err)
	}
	handler := newTestService(repo, repo, &fakeModelEngine{}, 1).Routes("secret")
	bootstrap := requestJSON(t, handler, http.MethodPost, "/bootstrap", "secret", api.HookPayload{CWD: "/workspace/eve"})
	var response api.RecallResponse
	if bootstrap.Code != http.StatusOK || json.Unmarshal(bootstrap.Body.Bytes(), &response) != nil {
		t.Fatalf("bootstrap=%d %s", bootstrap.Code, bootstrap.Body.String())
	}
	if length := utf8.RuneCountInString(response.Context); length != maximumBootstrapContentLength {
		t.Fatalf("bootstrap context length = %d, want %d", length, maximumBootstrapContentLength)
	}
	if !strings.HasSuffix(response.Context, bootstrapContextFooter) {
		t.Fatalf("bootstrap context is missing footer: %q", response.Context[len(response.Context)-200:])
	}
}

func TestRecallSuppressesSessionContextUntilCompaction(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	document := knowledge.Document{
		Source: "sessions", SourceID: "session-hook", TS: "2026-11-01T00:00:00Z", Title: "Session hook behavior",
		Content: "SessionStart loads project context before prompt recall runs.", Kind: "decision", Scope: knowledge.ScopeProject, Project: "eve", Vector: []float32{1, 0},
	}
	if err := repo.Upsert(ctx, document); err != nil {
		t.Fatal(err)
	}
	handler := newTestService(repo, repo, &fakeModelEngine{}, 1).Routes("secret")
	payload := api.HookPayload{Source: "codex", SessionID: "session-one", CWD: "/workspace/eve"}
	bootstrap := requestJSON(t, handler, http.MethodPost, "/bootstrap", "secret", payload)
	if bootstrap.Code != http.StatusOK || !strings.Contains(bootstrap.Body.String(), document.Title) {
		t.Fatalf("bootstrap=%d %s", bootstrap.Code, bootstrap.Body.String())
	}

	payload.Prompt = "How does the SessionStart project context work?"
	recall := requestJSON(t, handler, http.MethodPost, "/recall", "secret", payload)
	var response api.RecallResponse
	if recall.Code != http.StatusOK || json.Unmarshal(recall.Body.Bytes(), &response) != nil || response.Context != "" {
		t.Fatalf("deduplicated recall=%d %s", recall.Code, recall.Body.String())
	}
	events, err := repo.RecallEvents(ctx)
	if err != nil || len(events) != 1 || events[0].ResultCount != 0 {
		t.Fatalf("events=%#v err=%v", events, err)
	}
	detail, err := repo.RecallEvent(ctx, events[0].ID)
	if err != nil || len(detail.Results) != 1 || detail.Results[0].Status != retrieval.CandidateAlreadyPresent || detail.Results[0].SelectedRank != 0 {
		t.Fatalf("deduplicated detail=%#v err=%v", detail, err)
	}

	reset := requestJSON(t, handler, http.MethodPost, "/context/reset", "secret", payload)
	if reset.Code != http.StatusOK || !strings.Contains(reset.Body.String(), `"reset":true`) {
		t.Fatalf("reset=%d %s", reset.Code, reset.Body.String())
	}
	recall = requestJSON(t, handler, http.MethodPost, "/recall", "secret", payload)
	if recall.Code != http.StatusOK || json.Unmarshal(recall.Body.Bytes(), &response) != nil || !strings.Contains(response.Context, document.Title) {
		t.Fatalf("recall after reset=%d %s", recall.Code, recall.Body.String())
	}
	events, err = repo.RecallEvents(ctx)
	if err != nil || len(events) != 2 || events[0].ResultCount != 1 {
		t.Fatalf("events after reset=%#v err=%v", events, err)
	}
	recall = requestJSON(t, handler, http.MethodPost, "/recall", "secret", payload)
	if recall.Code != http.StatusOK || json.Unmarshal(recall.Body.Bytes(), &response) != nil || response.Context != "" {
		t.Fatalf("repeated recall=%d %s", recall.Code, recall.Body.String())
	}
	events, err = repo.RecallEvents(ctx)
	if err != nil || len(events) != 3 || events[0].ResultCount != 0 {
		t.Fatalf("events after repeated recall=%#v err=%v", events, err)
	}
}

func TestRecallAuditAndSessionRoutes(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	source := knowledge.Source{ID: "session-source", Kind: "session", Key: "session-one", Provider: "codex", Project: "eve", Title: "Session session-one", Content: "conversation", ContentHash: "hash", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	document := knowledge.Document{Source: "transcripts", SourceID: "remembered", Title: "Remembered fact", Content: "Eve records selected recall results.", Kind: "fact", Scope: knowledge.ScopeProject, Project: "eve", Vector: []float32{1, 0}}
	if err := repo.CommitSession(ctx, knowledge.SessionCommit{SessionID: "session-one", TranscriptHash: "hash", Source: source, Documents: []knowledge.Document{document}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, knowledge.Document{Source: "manual", SourceID: "tangential", Title: "Tangential note", Content: "An unrelated operational note.", Kind: "fact", Scope: knowledge.ScopeGlobal, Vector: []float32{0.6, 0.8}}); err != nil {
		t.Fatal(err)
	}
	service := newTestService(repo, repo, &fakeModelEngine{}, 1)
	handler := service.Routes("secret")
	recall := requestJSON(t, handler, http.MethodPost, "/recall", "secret", api.HookPayload{Source: "codex", SessionID: "session-one", Prompt: "How are selected recall results recorded?", CWD: "/workspace/eve"})
	if recall.Code != http.StatusOK || !strings.Contains(recall.Body.String(), "Remembered fact") {
		t.Fatalf("recall=%d %s", recall.Code, recall.Body.String())
	}
	list := requestJSON(t, handler, http.MethodGet, "/recalls", "secret", nil)
	var events []knowledge.RecallEvent
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &events) != nil || len(events) != 1 || events[0].SessionID != "session-one" || events[0].ResultCount != 1 || events[0].CandidateCount != 2 {
		t.Fatalf("recalls=%d %s", list.Code, list.Body.String())
	}
	detail := requestJSON(t, handler, http.MethodGet, "/recalls/"+events[0].ID, "secret", nil)
	var event knowledge.RecallEvent
	if detail.Code != http.StatusOK || json.Unmarshal(detail.Body.Bytes(), &event) != nil || len(event.Results) != 2 || event.Results[0].SourceID != "remembered" || event.Results[0].Status != "selected" || event.Results[1].Status != "cutoff" {
		t.Fatalf("recall detail=%d %s", detail.Code, detail.Body.String())
	}
	feedback := requestJSON(t, handler, http.MethodPut, "/recalls/"+events[0].ID+"/results/1/feedback", "secret", api.RecallFeedbackPayload{Feedback: "useful"})
	if feedback.Code != http.StatusOK || !strings.Contains(feedback.Body.String(), `"feedback":"useful"`) {
		t.Fatalf("feedback=%d %s", feedback.Code, feedback.Body.String())
	}
	cutFeedback := requestJSON(t, handler, http.MethodPut, "/recalls/"+events[0].ID+"/results/2/feedback", "secret", api.RecallFeedbackPayload{Feedback: "irrelevant"})
	if cutFeedback.Code != http.StatusNotFound {
		t.Fatalf("cut feedback=%d %s", cutFeedback.Code, cutFeedback.Body.String())
	}
	sessions := requestJSON(t, handler, http.MethodGet, "/sessions", "secret", nil)
	if sessions.Code != http.StatusOK || !strings.Contains(sessions.Body.String(), "session-one") {
		t.Fatalf("sessions=%d %s", sessions.Code, sessions.Body.String())
	}
	session := requestJSON(t, handler, http.MethodGet, "/sessions/session-one", "secret", nil)
	if session.Code != http.StatusOK || !strings.Contains(session.Body.String(), "remembered") {
		t.Fatalf("session=%d %s", session.Code, session.Body.String())
	}
	forgotten := requestJSON(t, handler, http.MethodDelete, "/sessions/session-one", "secret", nil)
	if forgotten.Code != http.StatusOK || !strings.Contains(forgotten.Body.String(), `"removed_records":1`) || !strings.Contains(forgotten.Body.String(), `"removed_recalls":1`) {
		t.Fatalf("forget=%d %s", forgotten.Code, forgotten.Body.String())
	}
	missing := requestJSON(t, handler, http.MethodGet, "/sessions/session-one", "secret", nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing session status=%d body=%s", missing.Code, missing.Body.String())
	}
}

func TestRecallUsesGlobalAndCurrentProjectKnowledge(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	for _, document := range []knowledge.Document{
		{Source: "transcripts", SourceID: "global", Title: "Global convention", Content: "Use meaningful names in every codebase.", Scope: knowledge.ScopeGlobal, Vector: []float32{1, 0}},
		{Source: "transcripts", SourceID: "eve", Title: "Eve design", Content: "Eve uses a resident service.", Scope: knowledge.ScopeProject, Project: "eve", Vector: []float32{1, 0}},
		{Source: "transcripts", SourceID: "other", Title: "Other design", Content: "Other uses a remote service.", Scope: knowledge.ScopeProject, Project: "other", Vector: []float32{1, 0}},
	} {
		if err := repo.Upsert(ctx, document); err != nil {
			t.Fatal(err)
		}
	}
	service := newTestService(repo, repo, &fakeModelEngine{}, 1)
	response := requestJSON(t, service.Routes("secret"), http.MethodPost, "/recall", "secret", api.HookPayload{Prompt: "What service and naming conventions should I use?", CWD: "/workspace/eve"})
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body["context"], "Global convention") || !strings.Contains(body["context"], "Eve design") || strings.Contains(body["context"], "Other design") {
		t.Fatalf("unexpected scoped recall: %q", body["context"])
	}
}

func TestCLISearchAcceptsShortQueriesWithoutHookFooter(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	if err := repo.Upsert(ctx, knowledge.Document{Source: "manual", SourceID: "cache", Title: "Go cache", Content: "Use a temporary GOCACHE in restricted environments.", Scope: knowledge.ScopeGlobal, Vector: []float32{1, 0}}); err != nil {
		t.Fatal(err)
	}
	service := newTestService(repo, repo, &fakeModelEngine{}, 1)
	response := requestJSON(t, service.Routes("secret"), http.MethodPost, "/recall", "secret", api.HookPayload{Source: "cli", Prompt: "Go cache"})
	var body api.RecallResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.Context, "Go cache") || strings.Contains(body.Context, "KB RECALL") {
		t.Fatalf("CLI recall context = %q", body.Context)
	}
}

func TestDigestEndpointQueuesWithoutWaitingAndReportsFullQueue(t *testing.T) {
	service := NewWithQueueCapacity(Dependencies{}, 1)
	handler := service.Routes("secret")
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	writeCodexTranscript(t, path, "hello")
	payload := api.HookPayload{Source: "codex", SessionID: "session", Transcript: path}
	first := requestJSON(t, handler, http.MethodPost, "/digest", "secret", payload)
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), `"queued":true`) {
		t.Fatalf("first enqueue = %d %s", first.Code, first.Body.String())
	}
	writeCodexTranscript(t, path, "changed after enqueue")
	second := requestJSON(t, handler, http.MethodPost, "/digest", "secret", payload)
	if second.Code != http.StatusServiceUnavailable || !strings.Contains(second.Body.String(), "queue full") {
		t.Fatalf("full queue response = %d %s", second.Code, second.Body.String())
	}
	captured := <-service.queue
	if captured.Spine() != "USER: hello" {
		t.Fatalf("queued snapshot changed: %q", captured.Spine())
	}
}

func digestPayload(service *Service, ctx context.Context, payload api.HookPayload) error {
	origin := payload.Source
	if origin == "" {
		origin = "codex"
	}
	captured, err := transcriptadapter.ReadTranscript(payload.Transcript, origin, payload.SessionID, projectName(payload.CWD))
	if err != nil {
		return err
	}
	return service.Digest(ctx, captured)
}

func writeCodexTranscript(t *testing.T, path string, messages ...string) {
	writeCodexTranscriptAt(t, path, "", messages...)
}

func writeCodexTranscriptAt(t *testing.T, path, timestamp string, messages ...string) {
	t.Helper()
	var lines []string
	for _, message := range messages {
		row := map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": message}}
		if timestamp != "" {
			row["timestamp"] = timestamp
		}
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(encoded))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func digestFactAt(t *testing.T, service *Service, path, sessionID, project, timestamp, evidence string) {
	t.Helper()
	writeCodexTranscriptAt(t, path, timestamp, evidence, strings.Repeat("Durable implementation context. ", 25))
	if err := digestPayload(service, context.Background(), api.HookPayload{SessionID: sessionID, Source: "codex", Transcript: path, CWD: "/workspace/" + project}); err != nil {
		t.Fatal(err)
	}
}

func groundedFactJSON(fact, evidence string) string {
	return fmt.Sprintf(`{"problems":[],"facts":[{"fact":%q,"area":"runtime","status":"current","evidence":%q,"visibility":"project"}],"preferences":[],"decisions":[]}`, fact, evidence)
}

func groundedGlobalFactJSON(fact, evidence string) string {
	return fmt.Sprintf(`{"problems":[],"facts":[{"fact":%q,"area":"runtime","status":"current","evidence":%q,"visibility":"global"}],"preferences":[],"decisions":[]}`, fact, evidence)
}

func TestDigestEndToEndDeduplicatesAndReplacesSessionKnowledge(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	firstEvidence := "Eve runs as a persistent local Go daemon for prompt hooks."
	secondEvidence := "Eve stores its local knowledge in a SQLite repository."
	models := &fakeModelEngine{generated: []string{
		groundedFactJSON(firstEvidence, "W1M1"),
		groundedFactJSON(secondEvidence, "W1M3"),
	}}
	service := newTestService(repo, repo, models, 1)
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	filler := strings.Repeat("The implementation discussion contains durable technical context. ", 12)
	writeCodexTranscript(t, transcript, firstEvidence, filler)
	payload := api.HookPayload{SessionID: "session-1", Source: "codex", Transcript: transcript, CWD: "/workspace/eve"}

	if err := digestPayload(service, ctx, payload); err != nil {
		t.Fatal(err)
	}
	if err := digestPayload(service, ctx, payload); err != nil {
		t.Fatal(err)
	}
	if models.generateCalls != 1 {
		t.Fatalf("unchanged transcript generated %d times, want 1", models.generateCalls)
	}

	writeCodexTranscript(t, transcript, firstEvidence, filler, secondEvidence)
	if err := digestPayload(service, ctx, payload); err != nil {
		t.Fatal(err)
	}
	docs, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].Status != knowledge.StatusSuperseded || docs[1].Status != knowledge.StatusActive || !strings.Contains(docs[1].Content, "SQLite repository") {
		t.Fatalf("session knowledge was not replaced: %#v", docs)
	}
	if docs[1].Scope != knowledge.ScopeProject || docs[1].Project != "eve" || docs[1].Metadata["session_id"] != "session-1" || docs[1].Metadata["origin_project"] != "eve" || docs[1].Metadata["agent_source"] != "codex" || docs[1].Metadata["evidence"] != secondEvidence {
		t.Fatalf("missing digest metadata: %#v", docs[1].Metadata)
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 2 || sources[0].Kind != "session" || !strings.Contains(sources[1].Content, secondEvidence) {
		t.Fatalf("session sources were not preserved: %#v err=%v", sources, err)
	}
}

func TestDigestStoresGlobalKnowledgeWithoutProjectRestriction(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	evidence := "Sempre use métodos atômicos e nomes significativos em qualquer projeto."
	response := fmt.Sprintf(`{"problems":[],"facts":[],"preferences":[{"preference":"Usar métodos atômicos e nomes significativos.","why":"","applies_to":"qualquer projeto","evidence":%q,"acceptance":"explicit","acceptance_evidence":"","visibility":"global"}],"decisions":[]}`, "W1M1")
	service := newTestService(repo, repo, &fakeModelEngine{generated: []string{response}}, 1)
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	writeCodexTranscript(t, transcript, evidence, strings.Repeat("Additional durable engineering context. ", 20))
	if err := digestPayload(service, ctx, api.HookPayload{SessionID: "global", Source: "codex", Transcript: transcript, CWD: "/workspace/eve"}); err != nil {
		t.Fatal(err)
	}
	documents, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 1 || documents[0].Scope != knowledge.ScopeGlobal || documents[0].Project != "" || documents[0].Metadata["origin_project"] != "eve" {
		t.Fatalf("documents=%#v", documents)
	}
}

func TestDigestSupersedesOlderKnowledgeAcrossSessions(t *testing.T) {
	repo := openTestRepository(t)
	oldFact := "Eve stores durable knowledge in an embedded file database."
	newFact := "Eve stores durable knowledge in the PostgreSQL service."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(oldFact, "W1M1"), groundedFactJSON(newFact, "W1M1")}}
	reconciler := &fakeReconciler{relation: reconciliation.RelationSupersedes}
	service := newTestService(repo, repo, models, 1)
	service.reconciler = reconciler
	directory := t.TempDir()
	digestFactAt(t, service, filepath.Join(directory, "old.jsonl"), "old", "eve", "2026-01-02T12:00:00Z", oldFact)
	digestFactAt(t, service, filepath.Join(directory, "new.jsonl"), "new", "eve", "2026-02-02T12:00:00Z", newFact)

	documents, err := repo.Documents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 2 {
		t.Fatalf("documents=%#v", documents)
	}
	var active, superseded knowledge.Document
	for _, document := range documents {
		if document.Status == knowledge.StatusActive {
			active = document
		} else {
			superseded = document
		}
	}
	if !strings.Contains(active.Content, "PostgreSQL") || superseded.Status != knowledge.StatusSuperseded || superseded.SupersededBy != active.SourceID || superseded.ConsolidationReason != "supersedes" {
		t.Fatalf("unexpected consolidation: active=%#v superseded=%#v", active, superseded)
	}
	hits, err := retrieval.NewHybrid(repo).Search(context.Background(), retrieval.Query{Text: "Where does Eve store durable knowledge?", Vector: []float32{1, 0}, Limit: 4, Project: "eve"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Doc.SourceID != active.SourceID {
		t.Fatalf("superseded knowledge was searchable: %#v", hits)
	}
}

func TestDigestDoesNotLetLateProcessedOldSessionWin(t *testing.T) {
	repo := openTestRepository(t)
	newFact := "Eve stores durable knowledge in the PostgreSQL service."
	oldFact := "Eve stores durable knowledge in an embedded file database."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(newFact, "W1M1"), groundedFactJSON(oldFact, "W1M1")}}
	reconciler := &fakeReconciler{relation: reconciliation.RelationSupersedes}
	service := newTestService(repo, repo, models, 1)
	service.reconciler = reconciler
	directory := t.TempDir()
	digestFactAt(t, service, filepath.Join(directory, "new.jsonl"), "new", "eve", "2026-02-02T12:00:00Z", newFact)
	digestFactAt(t, service, filepath.Join(directory, "old.jsonl"), "old", "eve", "2026-01-02T12:00:00Z", oldFact)

	documents, err := repo.Documents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, document := range documents {
		if strings.Contains(document.Content, "PostgreSQL") && document.Status != knowledge.StatusActive {
			t.Fatalf("newer knowledge was superseded: %#v", documents)
		}
		if strings.Contains(document.Content, "embedded file") && (document.Status != knowledge.StatusSuperseded || document.ConsolidationReason != "supersedes") {
			t.Fatalf("late old knowledge remained active: %#v", documents)
		}
	}
}

func TestDigestUnifiesDuplicateKnowledgeAndPreservesBothRecords(t *testing.T) {
	repo := openTestRepository(t)
	fact := "Eve uses a persistent Go service for prompt hooks."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(fact, "W1M1"), groundedFactJSON(fact, "W1M1")}}
	reconciler := &fakeReconciler{relation: reconciliation.RelationDuplicate}
	service := newTestService(repo, repo, models, 1)
	service.reconciler = reconciler
	directory := t.TempDir()
	digestFactAt(t, service, filepath.Join(directory, "first.jsonl"), "first", "eve", "2026-01-02T12:00:00Z", fact)
	digestFactAt(t, service, filepath.Join(directory, "second.jsonl"), "second", "eve", "2026-02-02T12:00:00Z", fact)

	documents, err := repo.Documents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	active, superseded := 0, 0
	for _, document := range documents {
		switch document.Status {
		case knowledge.StatusActive:
			active++
		case knowledge.StatusSuperseded:
			superseded++
			if document.ConsolidationReason != "duplicate" || document.SupersededBy == "" {
				t.Fatalf("duplicate provenance missing: %#v", document)
			}
		}
	}
	if len(documents) != 2 || active != 1 || superseded != 1 {
		t.Fatalf("duplicates were not unified: %#v", documents)
	}
}

func TestDigestIgnoresFilteredTranscriptChanges(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	fact := "Eve runs as a persistent local Go daemon for prompt hooks."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(fact, "W1M1"), `{"facts":[]}`}}
	svc := newTestService(repo, repo, models, 1)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeCodexTranscript(t, path, fact, strings.Repeat("Durable context. ", 40))
	payload := api.HookPayload{SessionID: "filtered", Source: "codex", Transcript: path, CWD: "/workspace/eve"}
	if err := digestPayload(svc, ctx, payload); err != nil {
		t.Fatal(err)
	}
	before, err := repo.Documents(ctx)
	if err != nil || len(before) != 1 {
		t.Fatalf("initial documents=%#v err=%v", before, err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"changed"}}` + "\n"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := digestPayload(svc, ctx, payload); err != nil {
		t.Fatal(err)
	}
	after, err := repo.Documents(ctx)
	if err != nil || len(after) != 1 || after[0].SourceID != before[0].SourceID || after[0].Status != knowledge.StatusActive || models.generateCalls != 1 {
		t.Fatalf("filtered change reprocessed: documents=%#v calls=%d err=%v", after, models.generateCalls, err)
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 1 || strings.Contains(sources[0].Content, "0001-01-01") || strings.Contains(sources[0].Content, "Timestamp") {
		t.Fatalf("unexpected persisted timestamps: sources=%#v err=%v", sources, err)
	}
}

func TestDigestReconciliationFailurePreservesSessionState(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	first := "Eve uses a persistent Go service for prompt hooks."
	second := "Eve uses a supervised worker service for prompt hooks."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(first, "W1M1"), groundedFactJSON(second, "W1M1")}}
	reconciler := &fakeReconciler{}
	service := newTestService(repo, repo, models, 1)
	service.reconciler = reconciler
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	digestFactAt(t, service, transcript, "session", "eve", "2026-01-02T12:00:00Z", first)
	firstData, err := os.ReadFile(transcript)
	if err != nil {
		t.Fatal(err)
	}
	reconciler.err = errors.New("reconciliation unavailable")
	writeCodexTranscriptAt(t, transcript, "2026-02-02T12:00:00Z", second, strings.Repeat("Durable implementation context. ", 25))
	if err := digestPayload(service, ctx, api.HookPayload{SessionID: "session", Source: "codex", Transcript: transcript, CWD: "/workspace/eve"}); err == nil {
		t.Fatal("digest succeeded while reconciliation failed")
	}
	documents, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 1 || !strings.Contains(documents[0].Content, "persistent Go service") {
		t.Fatalf("failed reconciliation replaced prior knowledge: %#v", documents)
	}
	firstConversation, err := transcriptadapter.ParseTranscript(firstData, "codex", "session", "eve", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if done, err := repo.HasSession(ctx, firstConversation.ID, SHA256Hex(firstData)); err != nil || !done {
		t.Fatalf("previous transcript hash was not preserved: done=%v err=%v", done, err)
	}
}

func TestDigestKeepsAmbiguousAndCrossProjectKnowledgeActive(t *testing.T) {
	repo := openTestRepository(t)
	first := "Eve stores project configuration in a local repository."
	second := "Another project stores configuration in a remote repository."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(first, "W1M1"), groundedFactJSON(second, "W1M1")}}
	reconciler := &fakeReconciler{relation: reconciliation.RelationSupersedes}
	service := newTestService(repo, repo, models, 1)
	service.reconciler = reconciler
	directory := t.TempDir()
	digestFactAt(t, service, filepath.Join(directory, "eve.jsonl"), "eve-session", "eve", "2026-01-02T12:00:00Z", first)
	digestFactAt(t, service, filepath.Join(directory, "other.jsonl"), "other-session", "other", "2026-02-02T12:00:00Z", second)

	documents, err := repo.Documents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 2 || documents[0].Status != knowledge.StatusActive || documents[1].Status != knowledge.StatusActive || len(reconciler.requests[1].Existing) != 0 {
		t.Fatalf("cross-project knowledge was reconciled: documents=%#v request=%#v", documents, reconciler.requests[1])
	}

	// An empty reconciliation result represents an ambiguous or complementary pair.
	third := "Eve stores configuration and operational metadata locally."
	models.generated = append(models.generated, groundedFactJSON(third, "W1M1"))
	reconciler.relation = ""
	digestFactAt(t, service, filepath.Join(directory, "ambiguous.jsonl"), "ambiguous", "eve", "2026-03-02T12:00:00Z", third)
	documents, err = repo.Documents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	active := 0
	for _, document := range documents {
		if document.Status == knowledge.StatusActive {
			active++
		}
	}
	if active != 3 {
		t.Fatalf("ambiguous knowledge was superseded: %#v", documents)
	}
}

func TestTranscriptChronologyUsesMessageTimestamp(t *testing.T) {
	data := []byte("{\"type\":\"event_msg\",\"timestamp\":\"2026-01-02T12:00:00Z\",\"payload\":{\"type\":\"user_message\",\"message\":\"hello\",\"timestamp\":\"2026-01-03T12:00:00Z\"}}\n")
	captured, err := transcriptadapter.ParseTranscript(data, "codex", "s", "p", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	got := captured.SourceTime
	if want := "2026-01-03T12:00:00Z"; got.Format(time.RFC3339) != want {
		t.Fatalf("timestamp=%s want=%s", got, want)
	}
}

func TestDigestFailurePreservesPreviouslyStoredKnowledge(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	evidence := "Eve runs as a persistent local Go daemon for prompt hooks."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(evidence, "W1M1"), `{`, `still not JSON`}}
	service := newTestService(repo, repo, models, 1)
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	writeCodexTranscript(t, transcript, evidence, strings.Repeat("Durable context. ", 40))
	payload := api.HookPayload{SessionID: "session-1", Transcript: transcript, CWD: "/workspace/eve"}
	if err := digestPayload(service, ctx, payload); err != nil {
		t.Fatal(err)
	}

	writeCodexTranscript(t, transcript, evidence, strings.Repeat("Changed context. ", 40))
	if err := digestPayload(service, ctx, payload); err == nil {
		t.Fatal("digest accepted two invalid model responses")
	}
	docs, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || !strings.Contains(docs[0].Content, "persistent local Go daemon") {
		t.Fatalf("previous knowledge was lost after failed digest: %#v", docs)
	}
}

func TestDigestRetriesOnceAfterTruncatedModelJSON(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	evidence := "Eve uses a local SQLite repository for durable knowledge."
	models := &fakeModelEngine{generated: []string{`{"problems":[],"facts":[`, groundedFactJSON(evidence, "W1M1")}}
	service := newTestService(repo, repo, models, 1)
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	writeCodexTranscript(t, transcript, evidence, strings.Repeat("Technical discussion. ", 35))
	if err := digestPayload(service, ctx, api.HookPayload{SessionID: "retry", Transcript: transcript, CWD: "/workspace/eve"}); err != nil {
		t.Fatal(err)
	}
	if models.generateCalls != 2 {
		t.Fatalf("generate calls = %d, want 2", models.generateCalls)
	}
}

func TestDigestShortTranscriptClearsOldSessionWithoutLoadingModel(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	if err := repo.Upsert(ctx, knowledge.Document{
		Source: "transcripts", SourceID: "old", Title: "old", Content: "old session knowledge",
		Scope: knowledge.ScopeProject, Project: "eve", Metadata: map[string]any{"session_id": "short-session"}, Vector: []float32{1, 0},
	}); err != nil {
		t.Fatal(err)
	}
	models := &fakeModelEngine{}
	service := newTestService(repo, repo, models, 1)
	transcript := filepath.Join(t.TempDir(), "short.jsonl")
	writeCodexTranscript(t, transcript, "Short session with no durable knowledge.")
	data, err := os.ReadFile(transcript)
	if err != nil {
		t.Fatal(err)
	}
	if err := digestPayload(service, ctx, api.HookPayload{SessionID: "short-session", Transcript: transcript, CWD: "/workspace/eve"}); err != nil {
		t.Fatal(err)
	}
	if models.generateCalls != 0 || models.embedCalls != 0 {
		t.Fatalf("short transcript loaded models: generate=%d embed=%d", models.generateCalls, models.embedCalls)
	}
	docs, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].Status != knowledge.StatusSuperseded {
		t.Fatalf("old session knowledge was not retired: %#v", docs)
	}
	shortConversation, err := transcriptadapter.ParseTranscript(data, "codex", "short-session", "eve", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if done, err := repo.HasSession(ctx, shortConversation.ID, SHA256Hex(data)); err != nil || !done {
		t.Fatalf("short session not marked: done=%v err=%v", done, err)
	}
}

func TestHTTPHandlersRejectInvalidPayloads(t *testing.T) {
	repository := openTestRepository(t)
	service := newTestService(repository, repository, &fakeModelEngine{}, 1)
	handler := service.Routes("secret")
	for _, path := range []string{"/digest", "/ingest"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"broken"`))
		req.Header.Set("Authorization", "Bearer secret")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s invalid payload status = %d", path, response.Code)
		}
	}
}

func TestIngestPathReadsSupportedFilesAndStoresChunks(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	evidence := "Eve documentation paragraph."
	models := &fakeModelEngine{generated: []string{groundedGlobalFactJSON("Eve has durable documentation.", evidence)}}
	service := newTestService(repo, repo, models, defaultQueueCapacity)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(strings.Repeat("Eve documentation paragraph. ", 60)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored.go"), []byte("package ignored"), 0600); err != nil {
		t.Fatal(err)
	}
	count, err := service.IngestPath(ctx, api.IngestPayload{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("ingested %d records, want 1", count)
	}
	docs, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != count {
		t.Fatalf("stored %d documents, count=%d", len(docs), count)
	}
	for _, doc := range docs {
		if doc.Scope != knowledge.ScopeGlobal || doc.Project != "" || doc.Metadata["path"] != filepath.Join(root, "README.md") || doc.Metadata["origin_kind"] != "file" {
			t.Fatalf("unexpected ingested document: %#v", doc)
		}
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 1 || sources[0].Title != "README" || !strings.Contains(sources[0].Content, evidence) {
		t.Fatalf("file source was not preserved: %#v err=%v", sources, err)
	}
}

func TestIngestPathCanRestrictDocumentsToProject(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	evidence := "Project-specific architecture and implementation details."
	service := newTestService(repo, repo, &fakeModelEngine{generated: []string{groundedFactJSON(evidence, evidence)}}, defaultQueueCapacity)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "architecture.md"), []byte("Project-specific architecture and implementation details."), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.IngestPath(ctx, api.IngestPayload{Path: root, Project: " eve "}); err != nil {
		t.Fatal(err)
	}
	documents, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 1 || documents[0].Scope != knowledge.ScopeProject || documents[0].Project != "eve" {
		t.Fatalf("documents=%#v", documents)
	}
}

func TestIngestTextStoresManualProjectMemory(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	service := newTestService(repo, repo, &fakeModelEngine{generated: []string{groundedFactJSON("Production uses PostgreSQL 17.", "Production uses PostgreSQL 17.")}}, defaultQueueCapacity)
	payload := api.IngestPayload{Text: "Production uses PostgreSQL 17.", Title: "Production database", Project: " eve "}
	count, err := service.IngestText(ctx, payload)
	if err != nil {
		t.Fatal(err)
	}
	documents, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || len(documents) != 1 {
		t.Fatalf("count=%d documents=%#v", count, documents)
	}
	document := documents[0]
	if document.Source != "transcripts" || !strings.Contains(document.Content, payload.Text) || document.Scope != knowledge.ScopeProject || document.Project != "eve" || document.Metadata["origin_kind"] != "manual" {
		t.Fatalf("manual document = %#v", document)
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 1 || sources[0].Title != "Production database" || sources[0].Content != payload.Text {
		t.Fatalf("manual source was not preserved: %#v err=%v", sources, err)
	}
}

func TestIngestTextIsIdempotentAndPreservesChangedSourceVersions(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	first := "Production uses PostgreSQL 17."
	second := "Production uses PostgreSQL 18."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(first, first), groundedFactJSON(second, second)}}
	service := newTestService(repo, repo, models, defaultQueueCapacity)

	request := api.IngestPayload{Text: first, Title: "Production database", Project: "eve"}
	if count, err := service.IngestText(ctx, request); err != nil || count != 1 {
		t.Fatalf("first ingest count=%d err=%v", count, err)
	}
	if count, err := service.IngestText(ctx, request); err != nil || count != 0 {
		t.Fatalf("unchanged ingest count=%d err=%v", count, err)
	}
	request.Text = second
	if count, err := service.IngestText(ctx, request); err != nil || count != 1 {
		t.Fatalf("changed ingest count=%d err=%v", count, err)
	}
	if models.generateCalls != 2 {
		t.Fatalf("generate calls=%d, want 2", models.generateCalls)
	}

	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 2 || sources[0].Content != first || sources[1].Content != second {
		t.Fatalf("preserved sources=%#v err=%v", sources, err)
	}
	documents, err := repo.Documents(ctx)
	if err != nil || len(documents) != 2 || documents[0].Status != knowledge.StatusSuperseded || documents[1].Status != knowledge.StatusActive {
		t.Fatalf("versioned documents=%#v err=%v", documents, err)
	}
	hits, err := retrieval.NewHybrid(repo).Search(ctx, retrieval.Query{Text: "PostgreSQL", Vector: []float32{1, 0}, Limit: 4, Project: "eve"})
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Doc.Content, "18") {
		t.Fatalf("search hits=%#v err=%v", hits, err)
	}
}

func TestRefreshEmbeddingsRebuildsOnlyForChangedModel(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	if err := repo.Upsert(ctx, knowledge.Document{Source: "documents", SourceID: "one", Title: "One", Content: "content", Scope: knowledge.ScopeGlobal, Vector: []float32{0, 1}}); err != nil {
		t.Fatal(err)
	}
	models := &fakeModelEngine{}
	if err := RefreshEmbeddings(ctx, repo, models, testEmbeddingVersion); err != nil {
		t.Fatal(err)
	}
	if models.embedCalls != 2 {
		t.Fatalf("first refresh embed calls = %d, want validation plus rebuild", models.embedCalls)
	}
	if err := RefreshEmbeddings(ctx, repo, models, testEmbeddingVersion); err != nil {
		t.Fatal(err)
	}
	if models.embedCalls != 3 {
		t.Fatalf("second refresh should only validate; calls=%d", models.embedCalls)
	}
}

func TestRecallReturnsEmptyContextWhenEmbeddingFails(t *testing.T) {
	repository := openTestRepository(t)
	service := newTestService(repository, repository, &fakeModelEngine{embedErr: errors.New("embedding unavailable")}, 1)
	response := requestJSON(t, service.Routes("secret"), http.MethodPost, "/recall", "secret", api.HookPayload{Prompt: "A sufficiently long recall query"})
	if response.Code != http.StatusOK || response.Body.String() != "{}\n" {
		t.Fatalf("embedding failure response = %d %q", response.Code, response.Body.String())
	}
}

func TestLocalDigestKeepsOneProjectFactAndExplicitDecision(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	const (
		evidence   = "O Eve reaproveita o gerador llama.cpp e o cache dos embeddings para extrair e reconciliar conhecimento."
		decision   = "O modelo padrão sugerido no setup deve ser qwen3:4b-instruct-2507-q8_0."
		distinct   = "A configuração usa agent por padrão nas instalações existentes."
		preference = "Prefiro respostas curtas em todos os projetos."
	)
	response := fmt.Sprintf(`{"problems":[],"facts":[
		{"fact":"O Eve usa llama.cpp e o cache GGUF para extração e reconciliação no modo local.","evidence":%q,"visibility":"global"},
		{"fact":"A extração local chama diretamente o runtime llama.cpp com o cache GGUF.","evidence":%q,"visibility":"global"},
		{"fact":%q,"evidence":%q,"visibility":"project"}],
		"preferences":[{"preference":%q,"evidence":%q,"acceptance":"explicit","visibility":"global"}],
		"decisions":[{"decision":%q,"evidence":%q,"acceptance":"explicit","visibility":"project"}]}`,
		"W1M2", "W1M2",
		distinct, "W1M2", preference, "W1M1", decision, "W1M1")
	models := &fakeModelEngine{generated: []string{response}}
	service := New(Dependencies{
		Repository: repo, Embedder: models, Extractor: extraction.NewGenerative(models, models, nil),
		Reconciler: sourceRegressionReconciler{},
	})
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	writeCodexTranscript(t, transcript, decision+" "+preference, evidence+" "+distinct+" "+strings.Repeat("Additional context. ", 20))
	if err := digestPayload(service, ctx, api.HookPayload{SessionID: "local-regression", Source: "codex", Transcript: transcript, CWD: "/workspace/eve"}); err != nil {
		t.Fatal(err)
	}
	documents, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 4 {
		t.Fatalf("expected two distinct facts, one decision and one preference, got %d", len(documents))
	}
	var hasDecision bool
	for _, document := range documents {
		hasDecision = hasDecision || document.Kind == "decision" && strings.Contains(document.Content, decision)
		switch {
		case document.Kind == "preference":
			if document.Scope != knowledge.ScopeGlobal || document.Project != "" {
				t.Fatalf("preference scope = %s, project = %q", document.Scope, document.Project)
			}
		case document.Scope != knowledge.ScopeProject || document.Project != "eve":
			t.Fatalf("record escaped project scope: %s", document.Content)
		case strings.HasPrefix(document.Content, "A extração local"):
			t.Fatalf("stored redundant paraphrase: %s", document.Content)
		}
	}
	if !hasDecision {
		t.Fatal("explicit model choice was not saved as a decision")
	}
}

type sourceRegressionReconciler struct{}

func (sourceRegressionReconciler) Reconcile(_ context.Context, request reconciliation.Request) ([]reconciliation.Action, error) {
	if !request.WithinSource {
		return nil, nil
	}
	first := request.New[0]
	second := request.Existing[0]
	if strings.Contains(first.Content, "llama.cpp") && strings.Contains(second.Content, "llama.cpp") {
		return []reconciliation.Action{{NewSourceID: first.SourceID, ExistingSourceID: second.SourceID, Relation: reconciliation.RelationDuplicate}}, nil
	}
	return nil, nil
}

func TestDeduplicateSourceComparesTranslatedProblems(t *testing.T) {
	service := &Service{reconciler: reconciliation.NewGenerative(&fakeModelEngine{generated: []string{
		`{"actions":[{"new_source_id":"N1","existing_source_id":"E1","relation":"duplicate"}]}`,
		`{"actions":[]}`,
	}})}
	documents := []knowledge.Document{
		{SourceID: "portuguese", Kind: "problem", Scope: knowledge.ScopeProject, Content: "O hook de recuperação excedeu o limite de quatro segundos"},
		{SourceID: "english", Kind: "problem", Scope: knowledge.ScopeProject, Content: "The recall hook timed out"},
		{SourceID: "distinct", Kind: "problem", Scope: knowledge.ScopeProject, Content: "Build failed"},
	}
	result, err := service.deduplicateSourceDocuments(context.Background(), documents, knowledge.Source{})
	if err != nil || len(result) != 2 || result[0].SourceID != "portuguese" || result[1].SourceID != "distinct" {
		t.Fatalf("expected original and distinct incident, got %#v, error %v", result, err)
	}
}

func TestDigestDistinctNormalizedConversationsInOneSession(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	svc := newTestService(repo, repo, &fakeModelEngine{}, 2)
	a := conversation.Conversation{ID: "conversation-a", SessionID: "shared", Origin: "future", Project: "eve", ContentHash: "same", Messages: []conversation.Message{{Role: "user", Text: "first"}}}
	b := a
	b.ID = "conversation-b"
	if err := svc.Digest(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := svc.Digest(ctx, b); err != nil {
		t.Fatal(err)
	}
	session, err := repo.Session(ctx, "shared")
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Sources) != 2 {
		t.Fatalf("sources: %#v", session.Sources)
	}
	a.ContentHash = "changed"
	a.Messages = append(a.Messages, conversation.Message{Role: "assistant", Text: "changed"})
	if err := svc.Digest(ctx, a); err != nil {
		t.Fatal(err)
	}
	session, err = repo.Session(ctx, "shared")
	if err != nil || len(session.Sources) != 3 {
		t.Fatalf("session=%#v err=%v", session, err)
	}
	for _, id := range []string{"conversation-a", "conversation-b"} {
		hash := "same"
		if id == "conversation-a" {
			hash = "changed"
		}
		ok, err := repo.HasSession(ctx, id, hash)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", id, ok, err)
		}
	}
	if _, err := repo.ForgetSession(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 0 {
		t.Fatalf("sources=%v err=%v", sources, err)
	}
}

func TestDigestNormalizedConversationsKeepIndependentKnowledge(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	first := "Eve uses SQLite to store project knowledge."
	second := "Eve displays diagnostics in its status command."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(first, "W1M1"), groundedFactJSON(second, "W1M1")}}
	svc := newTestService(repo, repo, models, 2)
	a := conversation.Conversation{ID: "a", SessionID: "session", Origin: "future", Project: "eve", ContentHash: "identical", Messages: []conversation.Message{{Role: "user", Text: first + " " + strings.Repeat("Additional technical context. ", 30)}}}
	b := a
	b.ID = "b"
	b.Messages = []conversation.Message{{Role: "user", Text: second + " " + strings.Repeat("Additional technical context. ", 30)}}
	for _, c := range []conversation.Conversation{a, b, b} {
		if err := svc.Digest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	docs, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].Status != knowledge.StatusActive || docs[1].Status != knowledge.StatusActive || models.generateCalls != 2 {
		t.Fatalf("docs=%#v calls=%d", docs, models.generateCalls)
	}
	for _, d := range docs {
		if d.Metadata["session_id"] != "session" {
			t.Fatalf("provenance: %#v", d.Metadata)
		}
	}
}

func TestDigestRevertedTimestampLessConversationUpdatesSourceChronology(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	svc := New(Dependencies{Repository: repo})
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, text := range []string{"A", "B", "A"} {
		c := conversation.Conversation{ID: "id", SessionID: "session", Origin: "codex", ContentHash: text, SourceTime: base.Add(time.Duration(i) * time.Hour), Messages: []conversation.Message{{Role: "user", Text: text}}}
		if err := svc.Digest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 2 {
		t.Fatalf("sources=%v err=%v", sources, err)
	}
	for _, source := range sources {
		if strings.Contains(source.Content, `"Text":"A"`) && source.CreatedAt != base.Add(2*time.Hour).Format(time.RFC3339Nano) {
			t.Fatalf("reverted source chronology: %#v", source)
		}
	}
}

func TestDigestPersistsOnlyAvailableMessageTimestamps(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	svc := New(Dependencies{Repository: repo})
	timestamp := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	captured := conversation.Conversation{ID: "id", SessionID: "session", Origin: "codex", ContentHash: "hash", Messages: []conversation.Message{
		{Role: "user", Text: "without timestamp"},
		{Role: "assistant", Text: "with timestamp", Timestamp: timestamp},
	}}
	if err := svc.Digest(ctx, captured); err != nil {
		t.Fatal(err)
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 1 {
		t.Fatalf("sources=%v err=%v", sources, err)
	}
	var messages []map[string]any
	if err := json.Unmarshal([]byte(sources[0].Content), &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages=%v", messages)
	}
	if _, exists := messages[0]["Timestamp"]; exists || messages[1]["Timestamp"] != "2024-01-02T03:04:05Z" {
		t.Fatalf("persisted timestamps: %v", messages)
	}
}

func TestDigestCapturesSameSessionInOrder(t *testing.T) {
	svc := NewWithQueueCapacity(Dependencies{}, 3)
	started, unblock := make(chan struct{}), make(chan struct{})
	svc.readTranscript = func(ctx context.Context, path, origin, session, project string) (conversation.Conversation, error) {
		if path == "old" {
			close(started)
			<-unblock
		}
		return conversation.Conversation{ID: "id", Origin: origin, SessionID: session, ContentHash: path, SourceTime: time.Now()}, nil
	}
	done := make(chan int, 3)
	request := func(path string) {
		body := fmt.Sprintf(`{"session_id":"s","source":"codex","transcript_path":%q}`, path)
		response := httptest.NewRecorder()
		svc.handleDigest(response, httptest.NewRequest("POST", "/digest", strings.NewReader(body)))
		done <- response.Code
	}
	go request("old")
	<-started
	waitForCount := func(count int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			svc.captureLock.Lock()
			gate := svc.captures["codex\x00s"]
			waiting := gate != nil && len(gate.waiters) == count
			svc.captureLock.Unlock()
			if waiting {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("capture count did not reach %d", count)
			default:
				time.Sleep(time.Millisecond)
			}
		}
	}
	go request("middle")
	waitForCount(2)
	go request("new")
	waitForCount(3)
	close(unblock)
	for i := 0; i < 3; i++ {
		if code := <-done; code != http.StatusOK {
			t.Fatalf("status=%d", code)
		}
	}
	if old, middle, newer := <-svc.queue, <-svc.queue, <-svc.queue; old.ContentHash != "old" || middle.ContentHash != "middle" || newer.ContentHash != "new" {
		t.Fatalf("queue order: %s, %s, %s", old.ContentHash, middle.ContentHash, newer.ContentHash)
	}
	ctx, cancel := context.WithCancel(context.Background())
	release, err := svc.lockCapture(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := svc.lockCapture(ctx, "key"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	release()
}

func TestEnqueueConversationRequiresSourceTime(t *testing.T) {
	svc := New(Dependencies{})
	c := conversation.Conversation{ID: "id", SessionID: "s", Origin: "x", ContentHash: "h", Messages: []conversation.Message{{Role: "user", Text: "hello"}}}
	if err := svc.EnqueueConversation(c); err == nil || !strings.Contains(err.Error(), "source time") {
		t.Fatalf("missing source time error: %v", err)
	}
	if len(svc.queue) != 0 {
		t.Fatal("invalid snapshot was queued")
	}
	c.SourceTime = time.Now()
	if err := svc.EnqueueConversation(c); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
}

func TestCaptureGateCanceledWaiterDoesNotBlockNext(t *testing.T) {
	svc := New(Dependencies{})
	release, err := svc.lockCapture(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	canceled := make(chan error, 1)
	go func() {
		_, err := svc.lockCapture(ctx, "key")
		canceled <- err
	}()
	deadline := time.After(time.Second)
	for {
		svc.captureLock.Lock()
		count := len(svc.captures["key"].waiters)
		svc.captureLock.Unlock()
		if count == 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not register")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	if err := <-canceled; !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	release()
	next, err := svc.lockCapture(context.Background(), "key")
	if err != nil {
		t.Fatal(err)
	}
	next()
	svc.captureLock.Lock()
	defer svc.captureLock.Unlock()
	if len(svc.captures) != 0 {
		t.Fatalf("capture gates leaked: %v", svc.captures)
	}
}

func TestDigestCaptureLimits(t *testing.T) {
	svc := newTestService(openTestRepository(t), openTestRepository(t), &fakeModelEngine{}, 1)
	svc.captureSlots <- struct{}{}
	svc.captureSlots <- struct{}{}
	request := httptest.NewRequest("POST", "/digest", strings.NewReader(`{"session_id":"s","source":"codex","transcript_path":"missing"}`))
	response := httptest.NewRecorder()
	svc.handleDigest(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("capture limit status=%d", response.Code)
	}
	c := conversation.Conversation{ID: "id", SessionID: "s", Origin: "x", ContentHash: "h", SourceTime: time.Now(), Messages: []conversation.Message{{Role: "user", Text: strings.Repeat("x", conversation.MaxSnapshotBytes)}}}
	if err := svc.EnqueueConversation(c); err == nil {
		t.Fatal("oversized snapshot accepted")
	}
}
