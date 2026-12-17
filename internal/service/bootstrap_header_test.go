package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"eve/internal/knowledge"
)

func TestBootstrapPartialHeaderMatchesStructuredFields(t *testing.T) {
	for _, remaining := range []int{1, 3, 4, 5, 7, 9, 10, 11, 12} {
		t.Run(fmt.Sprint(remaining), func(t *testing.T) {
			ctx := context.Background()
			repo := openTestRepository(t)
			budget := maximumBootstrapContentLength - utf8.RuneCountInString(bootstrapContextFooter)
			first := knowledge.Document{Source: "test", SourceID: "first", TS: "2026-02-01", Title: "A", Content: strings.Repeat("x", budget-remaining-len("[1] A\n\n\n")), Scope: knowledge.ScopeProject, Project: "eve"}
			second := knowledge.Document{Source: "test", SourceID: "second", TS: "2026-01-01", Title: "éclair", Content: "content", Scope: knowledge.ScopeProject, Project: "eve"}
			for _, doc := range []knowledge.Document{first, second} {
				if err := repo.Upsert(ctx, doc); err != nil {
					t.Fatal(err)
				}
			}
			s := newTestService(repo, repo, &fakeModelEngine{}, 1)
			result := s.Bootstrap(ctx, ContextRequest{Project: "eve", SessionID: "s"})
			if len(result.Entries) != 2 || !result.Entries[1].Partial {
				t.Fatalf("entries %#v", result.Entries)
			}
			entry := result.Entries[1]
			visible := truncateRunes(fmt.Sprintf("[2] %s\n%s\n\n", second.Title, second.Content), remaining)
			if formatEntries(result.Entries[1:]) == "" {
				t.Fatal("missing partial entry")
			}
			prefixLen := len("[2] ")
			title := truncateRunes(second.Title, max(0, remaining-prefixLen))
			content := truncateRunes(second.Content, max(0, remaining-prefixLen-utf8.RuneCountInString(title)-1))
			if entry.Document.Title != title || entry.Document.Content != content {
				t.Fatalf("visible=%q entry=%#v", visible, entry)
			}
			full := formatBootstrap(result)
			if !strings.HasSuffix(strings.TrimSuffix(full, bootstrapContextFooter), visible) || utf8.RuneCountInString(full) > maximumBootstrapContentLength {
				t.Fatalf("incorrect rendered boundary %q", visible)
			}
			claimed, _ := s.claimRecallHits("s", []knowledge.Hit{{Doc: first}, {Doc: second}})
			if len(claimed) != 1 || claimed[0].Doc.SourceID != "second" {
				t.Fatalf("claims %#v", claimed)
			}
		})
	}
}
