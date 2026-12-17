package service

import (
	"context"
	"eve/internal/conversation"
	"eve/internal/knowledge"
	"strings"
	"testing"
	"time"
)

func TestDigestRefreshesRawCaptureWithoutExtractionOrChronologyChange(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	fact := "Eve uses SQLite to store project knowledge."
	models := &fakeModelEngine{generated: []string{groundedFactJSON(fact, "W1M1")}}
	svc := newTestService(repo, repo, models, 2)
	c := conversation.Conversation{ID: "c", SessionID: "s", Origin: "codex", Project: "eve", ContentHash: "raw1", SourceTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), Messages: []conversation.Message{{Role: "user", Text: fact + strings.Repeat(" context details", 50)}}}
	if err := svc.Digest(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.ContentHash = "raw2"
	c.SourceTime = c.SourceTime.Add(time.Hour)
	if err := svc.Digest(ctx, c); err != nil {
		t.Fatal(err)
	}
	s, err := repo.Session(ctx, knowledge.SessionSelection{ID: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if models.generateCalls != 1 || s.TranscriptHash != "raw2" || len(s.Sources) != 1 || s.Sources[0].CreatedAt != "2024-01-01T00:00:00Z" || len(s.Documents) != 1 || s.Documents[0].Metadata["transcript_hash"] != "raw2" {
		t.Fatalf("session=%#v calls=%d", s, models.generateCalls)
	}
}
