package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"eve/internal/knowledge"
	"eve/internal/retrieval"
	"eve/internal/storage/sqlite"
)

func TestStructuredRecallPolicyControlsAuditAndDedupRegardlessOfSource(t *testing.T) {
	ctx := context.Background()
	hookPolicy := RecallPolicy{MinimumQueryBytes: 12, Timeout: 2500 * time.Millisecond, Deduplicate: true, Audit: true}
	repo := openTestRepository(t)
	doc := knowledge.Document{Source: "test", SourceID: "one", Title: "Cache", Content: "Go cache design", Scope: knowledge.ScopeGlobal, Vector: []float32{1, 0}}
	if err := repo.Upsert(ctx, doc); err != nil {
		t.Fatal(err)
	}
	s := newTestService(repo)
	req := ContextRequest{SessionID: "s", Source: "cli", Prompt: "Go cache design"}
	first, ok := s.Recall(ctx, req, hookPolicy)
	if !ok || len(first.Hits) != 1 {
		t.Fatalf("first: %#v", first)
	}
	second, ok := s.Recall(ctx, req, hookPolicy)
	if !ok || len(second.Hits) != 0 {
		t.Fatalf("dedup: %#v", second)
	}
	events, err := repo.RecallEvents(ctx)
	if err != nil || len(events) != 2 {
		t.Fatalf("audits: %#v %v", events, err)
	}
	detail, err := repo.RecallEvent(ctx, events[0].ID)
	if err != nil || detail.Source != "cli" {
		t.Fatalf("provenance: %#v %v", detail, err)
	}
	req.Source = "codex"
	third, ok := s.Recall(ctx, req, RecallPolicy{Timeout: 35 * time.Second})
	if !ok || len(third.Hits) != 1 {
		t.Fatalf("non-dedup: %#v", third)
	}
	events, err = repo.RecallEvents(ctx)
	if err != nil || len(events) != 2 {
		t.Fatalf("unexpected audit: %#v %v", events, err)
	}
}

func TestStructuredBootstrapExposesBoundedPartialDocument(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	docs := []knowledge.Document{
		{Source: "test", SourceID: "complete", TS: "2026-02-01", Title: "Complete", Content: "one", Scope: knowledge.ScopeProject, Project: "eve"},
		{Source: "test", SourceID: "partial", TS: "2026-01-01", Title: "Partial", Content: strings.Repeat("é", 7000), Scope: knowledge.ScopeProject, Project: "eve"},
		{Source: "test", SourceID: "omitted", TS: "2025-01-01", Title: "Omitted", Content: "three", Scope: knowledge.ScopeProject, Project: "eve"},
	}
	for _, d := range docs {
		if err := repo.Upsert(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	s := newTestService(repo)
	result := s.Bootstrap(ctx, ContextRequest{Project: "eve", SessionID: "s"})
	if len(result.Entries) != 2 || !result.Entries[1].Partial || result.Entries[1].Document.SourceID != "partial" || result.Entries[1].Document.Title != "Partial" || result.Entries[1].Document.Content == "" || len(result.Entries[1].Document.Content) >= len(docs[1].Content) {
		t.Fatalf("entries: %#v", result.Entries)
	}
	if utf8.RuneCountInString(FormatBootstrap(result)) > maximumBootstrapContentLength {
		t.Fatal("limit exceeded")
	}
	hits := []knowledge.Hit{{Doc: docs[0]}, {Doc: docs[1]}, {Doc: docs[2]}}
	claimed, suppressed := s.claimRecallHits(knowledge.SessionKey{ID: "s"}, hits)
	if len(claimed) != 2 || !suppressed[contextKey(docs[0])] || suppressed[contextKey(docs[1])] || suppressed[contextKey(docs[2])] {
		t.Fatalf("claims %#v suppressed %#v", claimed, suppressed)
	}
}

func openTestRepository(t *testing.T) *sqlite.Repository {
	t.Helper()
	repo, err := sqlite.Open(sqlite.Config{Path: filepath.Join(t.TempDir(), "memory.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	return repo
}

type fixedEmbedder struct{}

func (fixedEmbedder) EmbedQuery(context.Context, string) ([]float32, error) {
	return []float32{1, 0}, nil
}

func newTestService(repo *sqlite.Repository) *Service {
	return New(repo, fixedEmbedder{}, retrieval.NewHybrid(repo))
}
