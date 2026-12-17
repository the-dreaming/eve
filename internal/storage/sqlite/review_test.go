package sqlite

import (
	"context"
	"eve/internal/knowledge"
	"testing"
)

func TestSessionProjectChangeLegacyAndCaptureUpdate(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	commit := func(id, key, session, provider, project string) knowledge.SessionCommit {
		s := testSource(id, "session", key)
		s.Provider = provider
		s.Project = project
		return knowledge.SessionCommit{ConversationID: key, SessionID: session, TranscriptHash: id, Source: s, Documents: []knowledge.Document{{Source: "transcripts", SourceID: id, Scope: knowledge.ScopeGlobal, Metadata: map[string]any{"transcript_hash": id}}}}
	}
	legacy := commit("legacy", "session", "session", "codex", "old")
	other := commit("other", "conversation", "session", "claude", "old")
	for _, c := range []knowledge.SessionCommit{legacy, other, commit("new", "conversation", "session", "codex", "new")} {
		if err := repo.CommitSession(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	next := commit("next", "conversation", "session", "codex", "third")
	if err := repo.CommitSession(ctx, next); err != nil {
		t.Fatal(err)
	}
	refresh := next
	refresh.CaptureOnly = true
	refresh.TranscriptHash = "raw-new"
	refresh.Documents = nil
	if err := repo.CommitSession(ctx, refresh); err != nil {
		t.Fatal(err)
	}
	docs, err := repo.Documents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		want := d.SourceID == "other" || d.SourceID == "next"
		if (d.Status == knowledge.StatusActive) != want {
			t.Fatalf("unexpected status: %#v", d)
		}
		if d.SourceID == "next" && d.Metadata["transcript_hash"] != "raw-new" {
			t.Fatal(d.Metadata)
		}
	}
	provider := "codex"
	s, err := repo.Session(ctx, knowledge.SessionSelection{ID: "session", Provider: &provider})
	if err != nil || s.TranscriptHash != "raw-new" {
		t.Fatalf("session=%#v err=%v", s, err)
	}
	provider = "claude"
	otherSession, err := repo.Session(ctx, knowledge.SessionSelection{ID: "session", Provider: &provider})
	if err != nil || otherSession.TranscriptHash != "other" || len(otherSession.Documents) != 1 {
		t.Fatalf("other session=%#v err=%v", otherSession, err)
	}

	refresh.Source.ID = "missing"
	if err := repo.CommitSession(ctx, refresh); err == nil {
		t.Fatal("accepted stale capture")
	}
}

func TestSessionMetadataUsesCurrentConversationSource(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t)
	commit := func(id, conversation, provider, project, at string) {
		t.Helper()
		source := testSource(id, "session", conversation)
		source.Provider, source.Project, source.CreatedAt = provider, project, at
		if err := repo.CommitSession(ctx, knowledge.SessionCommit{ConversationID: conversation, SessionID: "s", TranscriptHash: id, Source: source}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(provider, project string, versions int) {
		t.Helper()
		one, err := repo.Session(ctx, knowledge.SessionSelection{ID: "s"})
		if err != nil || one.Provider != provider || one.Project != project || one.SourceVersions != versions {
			t.Fatalf("session=%#v err=%v", one, err)
		}
		all, err := repo.Sessions(ctx)
		if err != nil || len(all) != 1 || all[0].Provider != provider || all[0].Project != project || all[0].SourceVersions != versions {
			t.Fatalf("sessions=%#v err=%v", all, err)
		}
	}
	commit("old", "a", "codex", "old", "2030-01-01T00:00:00Z")
	commit("new", "a", "codex", "new", "2020-01-01T00:00:00Z")
	check("codex", "new", 2)
	commit("other", "b", "codex", "other", "2040-01-01T00:00:00Z")
	check("codex", "new", 3)
	// Migrated databases may not have current source references.
	if _, err := repo.database.ExecContext(ctx, `UPDATE digested_conversations SET source_id='' WHERE session_id='s'`); err != nil {
		t.Fatal(err)
	}
	check("codex", "other", 3)
	result, err := repo.ForgetSession(ctx, knowledge.SessionSelection{ID: "s"})
	if err != nil || result.RemovedSources != 3 {
		t.Fatalf("forget=%#v err=%v", result, err)
	}
	sources, err := repo.Sources(ctx)
	if err != nil || len(sources) != 0 {
		t.Fatalf("sources=%#v err=%v", sources, err)
	}
}
