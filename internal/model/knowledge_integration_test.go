package model_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"eve/internal/config"
	"eve/internal/extraction"
	"eve/internal/knowledge"
	"eve/internal/model"
	"eve/internal/retrieval"
)

func integrationEngine(t *testing.T, generation bool) (context.Context, *model.Llama) {
	t.Helper()
	cache := os.Getenv("EVE_TEST_MODEL_CACHE")
	if cache == "" {
		t.Skip("set EVE_TEST_MODEL_CACHE and LUCIEN_LLAMA_LIB to test real local models")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	cfg := config.Default()
	if generation {
		settings := config.DefaultGenerationConfig()
		settings.Threads = 2
		settings.AdaptiveResources = true
		cfg.Generation = &settings
	}
	engine, err := model.NewLlamaWithConfig(ctx, cache, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	return ctx, engine
}

func TestKnowledgeExtractionIntegration(t *testing.T) {
	ctx, engine := integrationEngine(t, true)
	extractor := extraction.NewGenerative(engine, nil, nil)
	for _, tc := range []struct {
		name, text, term string
		empty            bool
	}{
		{name: "fact-en", text: "The Atlas project currently stores all persistent application data in SQLite.", term: "sqlite"},
		{name: "fact-pt", text: "O projeto Atlas atualmente usa PostgreSQL como banco de dados principal.", term: "postgresql"},
		{name: "no-knowledge", text: "Hello! Good morning. Thanks, goodbye!", empty: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := time.Now()
			documents, err := extractor.Extract(ctx, extraction.Request{SessionID: "integration-" + tc.name, Project: "atlas", Kind: "text", Title: "Project notes", Spine: tc.text})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("duration=%s records=%d documents=%+v", time.Since(started), len(documents), documents)
			if tc.empty {
				if len(documents) != 0 {
					t.Fatalf("greeting produced durable knowledge: %+v", documents)
				}
				return
			}
			for _, document := range documents {
				if document.Kind == "fact" && strings.Contains(strings.ToLower(document.Title+" "+document.Content), tc.term) {
					return
				}
			}
			t.Fatalf("expected grounded fact about %s, got %+v", tc.term, documents)
		})
	}
}

type integrationCorpus []knowledge.Document

func (corpus integrationCorpus) SearchableDocuments(context.Context) ([]knowledge.Document, error) {
	return corpus, nil
}

func TestSemanticRetrievalIntegration(t *testing.T) {
	ctx, engine := integrationEngine(t, false)
	corpus := integrationCorpus{
		{SourceID: "storage", Title: "Persistence", Content: "Atlas stores durable application records in a SQLite database.", Scope: knowledge.ScopeProject, Project: "atlas"},
		{SourceID: "ui", Title: "Appearance", Content: "The interface uses a dark color palette and rounded buttons.", Scope: knowledge.ScopeGlobal},
		{SourceID: "private", Title: "Other project storage", Content: "Application records are stored in PostgreSQL.", Scope: knowledge.ScopeProject, Project: "other"},
	}
	texts := make([]string, len(corpus))
	for i, document := range corpus {
		texts[i] = document.Title + "\n" + document.Content
	}
	vectors, err := engine.Embed(ctx, texts)
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != len(corpus) {
		t.Fatalf("got %d embeddings, want %d", len(vectors), len(corpus))
	}
	for i := range corpus {
		corpus[i].Vector = vectors[i]
	}
	retriever := retrieval.NewHybrid(corpus)
	for _, query := range []string{"Where is information saved between restarts?", "Onde ficam os dados persistidos da aplicação?"} {
		t.Run(query, func(t *testing.T) {
			vector, err := engine.EmbedQuery(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			hits, err := retriever.Search(ctx, retrieval.Query{Text: query, Vector: vector, Project: "atlas", Limit: 3})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("query=%q hits=%+v", query, hits)
			if len(hits) == 0 || hits[0].Doc.SourceID != "storage" {
				t.Fatalf("expected storage as top result, got %+v", hits)
			}
			for _, hit := range hits {
				if hit.Doc.SourceID == "private" {
					t.Fatal("knowledge from another project leaked")
				}
			}
		})
	}
}
