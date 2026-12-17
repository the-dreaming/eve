package service

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eve/internal/api"
	"eve/internal/knowledge"
)

func TestProviderSessionsWithSameIDStayIndependent(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	if err := repo.Upsert(ctx, knowledge.Document{
		Source: "manual", SourceID: "cache", Scope: knowledge.ScopeGlobal, Vector: []float32{1, 0},
		Title: "Go cache", Content: "Keep the Go cache outside the checkout.",
	}); err != nil {
		t.Fatal(err)
	}

	application := newTestService(repo, repo, &fakeModelEngine{}, 2)
	handler := application.Routes("secret")
	var codex, claude api.HookPayload
	codex = api.HookPayload{Source: "codex", SessionID: "same", Prompt: "Where should I keep the Go cache?"}
	claude = codex
	claude.Source = "claude"

	checkRecall := func(payload api.HookPayload, wantContext bool) {
		t.Helper()
		response := requestJSON(t, handler, http.MethodPost, "/recall", "secret", payload)
		var result api.RecallResponse
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil ||
			strings.Contains(result.Context, "outside the checkout") != wantContext {
			t.Fatalf("recall for %s, want context %t: %d %s", payload.Source, wantContext, response.Code, response.Body)
		}
	}

	checkRecall(codex, true)
	checkRecall(claude, true)
	checkRecall(codex, false)
	checkRecall(claude, false)

	reset := requestJSON(t, handler, http.MethodPost, "/context/reset", "secret", codex)
	if reset.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", reset.Code, reset.Body)
	}
	checkRecall(codex, true)
	checkRecall(claude, false)

	work := t.TempDir()
	codex.Transcript = filepath.Join(work, "codex.jsonl")
	claude.Transcript = filepath.Join(work, "claude.jsonl")
	writeCodexTranscript(t, codex.Transcript, "Codex capture")
	if err := os.WriteFile(claude.Transcript, []byte(`{"type":"user","message":{"content":"Claude capture"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []api.HookPayload{codex, claude} {
		response := requestJSON(t, handler, http.MethodPost, "/digest", "secret", payload)
		if response.Code != http.StatusOK {
			t.Fatalf("digest for %s = %d %s", payload.Source, response.Code, response.Body)
		}
		select {
		case snapshot := <-application.queue:
			if err := application.Digest(ctx, snapshot); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("%s snapshot was not queued", payload.Source)
		}
		if payload.Source == "codex" {
			checkRecall(codex, true)
			checkRecall(claude, false)
		}
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		ambiguous := requestJSON(t, handler, method, "/sessions/same", "secret", nil)
		if ambiguous.Code != http.StatusConflict {
			t.Fatalf("%s unqualified = %d %s", method, ambiguous.Code, ambiguous.Body)
		}
	}
	for _, payload := range []api.HookPayload{codex, claude} {
		response := requestJSON(t, handler, http.MethodGet, "/sessions/same?provider="+payload.Source, "secret", nil)
		var session knowledge.Session
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &session) != nil ||
			session.Provider != payload.Source || len(session.Sources) != 1 || session.Sources[0].Provider != payload.Source {
			t.Fatalf("show for %s = %d %s", payload.Source, response.Code, response.Body)
		}
	}
	duplicateProvider := requestJSON(t, handler, http.MethodDelete, "/sessions/same?provider=codex&provider=claude", "secret", nil)
	if duplicateProvider.Code != http.StatusBadRequest {
		t.Fatalf("duplicate provider = %d %s", duplicateProvider.Code, duplicateProvider.Body)
	}

	response := requestJSON(t, handler, http.MethodDelete, "/sessions/same?provider=codex", "secret", nil)
	var forgotten knowledge.ForgetResult
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &forgotten) != nil ||
		forgotten.Provider != "codex" || forgotten.RemovedSources != 1 || forgotten.RemovedRecalls != 4 {
		t.Fatalf("qualified forget = %d %s", response.Code, response.Body)
	}
	remaining, err := repo.Session(ctx, knowledge.SessionSelection{ID: "same"})
	if err != nil || remaining.Provider != "claude" || len(remaining.Sources) != 1 {
		t.Fatalf("remaining session = %#v, %v", remaining, err)
	}
	events, err := repo.RecallEvents(ctx)
	if err != nil || len(events) != 4 {
		t.Fatalf("remaining audit = %#v, %v", events, err)
	}
	for _, event := range events {
		if event.Source != "claude" {
			t.Fatalf("remaining event = %#v", event)
		}
	}
}
