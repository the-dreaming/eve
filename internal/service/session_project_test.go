package service

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"eve/internal/api"
	"eve/internal/knowledge"
)

func TestSessionRoutesUseExplicitProject(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	for _, document := range []knowledge.Document{
		{Source: "manual", SourceID: "chosen-cache", Title: "Chosen project cache", Content: "The cache lives in a temporary directory.", Scope: knowledge.ScopeProject, Project: "chosen-project", Vector: []float32{1, 0}},
		{Source: "manual", SourceID: "checkout-cache", Title: "Checkout project cache", Content: "The cache lives in the checkout.", Scope: knowledge.ScopeProject, Project: "checkout", Vector: []float32{1, 0}},
	} {
		if err := repo.Upsert(ctx, document); err != nil {
			t.Fatal(err)
		}
	}

	application := newTestService(repo, repo, &fakeModelEngine{}, 1)
	handler := application.Routes("secret")
	payload := api.HookPayload{
		Source: "codex", SessionID: "explicit-project", Prompt: "Where does the project cache live?",
		Project: "  chosen-project  ", CWD: filepath.Join(t.TempDir(), "checkout"),
		Transcript: filepath.Join(t.TempDir(), "session.jsonl"),
	}
	for _, route := range []string{"/recall", "/bootstrap"} {
		response := requestJSON(t, handler, http.MethodPost, route, "secret", payload)
		var result api.RecallResponse
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil ||
			!strings.Contains(result.Context, "Chosen project cache") || strings.Contains(result.Context, "Checkout project cache") {
			t.Fatalf("%s returned %d %s", route, response.Code, response.Body)
		}
	}

	writeCodexTranscript(t, payload.Transcript, "Where does the project cache live?")
	response := requestJSON(t, handler, http.MethodPost, "/digest", "secret", payload)
	if response.Code != http.StatusOK {
		t.Fatalf("digest returned %d %s", response.Code, response.Body)
	}
	select {
	case snapshot := <-application.queue:
		if snapshot.Project != "chosen-project" {
			t.Fatalf("snapshot project = %q", snapshot.Project)
		}
		if err := application.Digest(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("digest did not enqueue a snapshot")
	}
	session, err := repo.Session(ctx, knowledge.SessionSelection{ID: payload.SessionID, Provider: &payload.Source})
	if err != nil || session.Project != "chosen-project" || len(session.Sources) != 1 || session.Sources[0].Project != "chosen-project" {
		t.Fatalf("session = %#v, error = %v", session, err)
	}
}
