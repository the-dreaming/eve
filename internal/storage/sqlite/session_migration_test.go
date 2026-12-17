package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"eve/internal/knowledge"
)

func TestMigrateSessionsWithOverlappingNativeIDs(t *testing.T) {
	ctx := context.Background()
	config := Config{Path: filepath.Join(t.TempDir(), "legacy.sqlite")}
	createLegacySessions(t, config)

	repo, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	sessions, err := repo.Sessions(ctx)
	if err != nil || len(sessions) != 3 {
		t.Fatalf("migrated sessions = %#v, %v", sessions, err)
	}
	selection := knowledge.SessionSelection{ID: "shared"}
	if _, err := repo.Session(ctx, selection); !errors.Is(err, knowledge.ErrAmbiguousSession) {
		t.Fatalf("unqualified lookup = %v", err)
	}
	if _, err := repo.ForgetSession(ctx, selection); !errors.Is(err, knowledge.ErrAmbiguousSession) {
		t.Fatalf("unqualified forget = %v", err)
	}
	for _, expected := range []struct {
		provider, hash, sourceID string
		sources, records         int
	}{
		{provider: "codex", hash: "codex-raw", sourceID: "codex-source", sources: 1, records: 1},
		{provider: "claude", hash: "claude-raw", sourceID: "claude-source", sources: 1, records: 1},
		{records: 1},
	} {
		selection.Provider = &expected.provider
		session, err := repo.Session(ctx, selection)
		if err != nil || session.Provider != expected.provider || session.TranscriptHash != expected.hash ||
			len(session.Sources) != expected.sources || len(session.Documents) != expected.records {
			t.Fatalf("session for %q = %#v, %v", expected.provider, session, err)
		}
		if session.Documents[0].OriginID != expected.sourceID {
			t.Fatalf("document for %q = %#v", expected.provider, session.Documents[0])
		}
	}

	provider := "codex"
	selection.Provider = &provider
	forgotten, err := repo.ForgetSession(ctx, selection)
	if err != nil || forgotten.Provider != provider || forgotten.RemovedSources != 1 || forgotten.RemovedRecords != 1 || forgotten.RemovedRecalls != 1 {
		t.Fatalf("forgotten = %#v, %v", forgotten, err)
	}
	event, err := repo.RecallEvent(ctx, "claude-recall")
	if err != nil || len(event.Results) != 1 || event.Results[0].Feedback != "useful" {
		t.Fatalf("Claude audit after Codex forget = %#v, %v", event, err)
	}
	if _, err := repo.RecallEvent(ctx, "codex-recall"); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("Codex recall after forget = %v", err)
	}
}

func createLegacySessions(t *testing.T, config Config) {
	t.Helper()
	database, err := sql.Open("sqlite", config.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	legacyTables := `CREATE TABLE digested_sessions (
 session_id TEXT PRIMARY KEY, transcript_hash TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE digested_conversations (
 conversation_id TEXT PRIMARY KEY, session_id TEXT NOT NULL, transcript_hash TEXT NOT NULL, source_id TEXT NOT NULL DEFAULT '');
`
	if _, err := database.Exec(strings.Replace(schema, sessionTables, legacyTables, 1)); err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`
INSERT INTO digested_sessions VALUES('shared','codex-raw','2026-01-03');
INSERT INTO digested_conversations VALUES('codex-c','shared','codex-raw','codex-source'),('claude-c','shared','claude-raw','claude-source');
INSERT INTO knowledge_sources(id,kind,source_key,provider,project,title,content,content_hash,created_at) VALUES
 ('codex-source','session','codex-c','codex','eve','codex','codex content','codex-hash','2026-01-01'),
 ('claude-source','session','claude-c','claude','eve','claude','claude content','claude-hash','2026-01-02');
INSERT INTO docs(source,source_id,origin_id,content,metadata,scope,project) VALUES
 ('transcripts','codex-doc','codex-source','codex record','{}','global',''),
 ('transcripts','claude-doc','claude-source','claude record','{}','global',''),
 ('transcripts','legacy-doc','','legacy record','{"session_id":"shared"}','global','');
INSERT INTO recall_events(id,session_id,source,prompt,created_at) VALUES
 ('codex-recall','shared','codex','prompt','2026-01-01'),('claude-recall','shared','claude','prompt','2026-01-02');
INSERT INTO recall_results(recall_id,rank,source_id,content,scope,score,semantic_score,lexical_score,project_boost,feedback) VALUES
 ('codex-recall',1,'codex-doc','codex record','global',1,1,1,0,''),('claude-recall',1,'claude-doc','claude record','global',1,1,1,0,'useful');
`)
	if err != nil {
		t.Fatal(err)
	}
}
