package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"time"

	"eve/internal/extraction"
	"eve/internal/knowledge"
	"eve/internal/reconciliation"
)

func newKnowledgeSource(kind, key, provider, project, title, content string, createdAt time.Time) knowledge.Source {
	contentHash := sourceHash([]byte(content))
	return knowledge.Source{
		ID:          sourceHash([]byte(kind + "\x00" + key + "\x00" + provider + "\x00" + project + "\x00" + contentHash)),
		Kind:        kind,
		Key:         key,
		Provider:    provider,
		Project:     project,
		Title:       title,
		Content:     content,
		ContentHash: contentHash,
		CreatedAt:   createdAt.UTC().Format(time.RFC3339Nano),
	}
}

func (service *Service) processSource(ctx context.Context, source knowledge.Source) (int, error) {
	alreadyProcessed, err := service.repository.HasSource(ctx, source.ID)
	if err != nil || alreadyProcessed {
		return 0, err
	}
	documents, err := service.extractor.Extract(ctx, extraction.Request{SessionID: source.ID, Provider: source.Provider, Project: source.Project, Spine: source.Content, Kind: source.Kind, Title: source.Title})
	if err != nil {
		return 0, err
	}
	if err := service.prepareDocuments(ctx, documents, source); err != nil {
		return 0, err
	}
	documents, err = service.deduplicateSourceDocuments(ctx, documents, source)
	if err != nil {
		return 0, err
	}
	stored, err := service.repository.Documents(ctx)
	if err != nil {
		return 0, err
	}
	candidates, allowedPairs := reconciliationCandidates(documents, stored, source)
	actions, err := service.reconciler.Reconcile(ctx, reconciliation.Request{SessionID: source.ID, Provider: source.Provider, Project: source.Project, New: documents, Existing: candidates, AllowedPairs: allowedPairs})
	if err != nil {
		return 0, err
	}
	supersessions := resolveSupersessions(actions, documents, candidates)
	if err := service.repository.CommitSource(ctx, knowledge.SourceCommit{Source: source, Documents: documents, Supersessions: supersessions}); err != nil {
		return 0, err
	}
	log.Printf("ingest %s: source=%s stored=%d reconciliation_candidates=%d superseded=%d", source.ID, source.Kind, len(documents), len(candidates), len(supersessions))
	return len(documents), nil
}

func (service *Service) prepareDocuments(ctx context.Context, documents []knowledge.Document, source knowledge.Source) error {
	if len(documents) == 0 {
		return nil
	}
	texts := make([]string, len(documents))
	for index, document := range documents {
		texts[index] = document.Title + "\n" + document.Content
	}
	vectors, err := service.embedder.Embed(ctx, texts)
	if err != nil {
		return err
	}
	if len(vectors) != len(documents) {
		return fmt.Errorf("expected %d embeddings, got %d", len(documents), len(vectors))
	}
	for index := range documents {
		document := &documents[index]
		document.Vector = vectors[index]
		document.TS = source.CreatedAt
		document.Status = knowledge.StatusActive
		document.OriginID = source.ID
		if document.Metadata == nil {
			document.Metadata = make(map[string]any)
		}
		document.Metadata["origin_kind"] = source.Kind
		document.Metadata["origin_project"] = source.Project
		document.Metadata["source_key"] = source.Key
		document.Metadata["content_hash"] = source.ContentHash
		document.Metadata["agent_source"] = source.Provider
		if source.Kind == "file" {
			document.Metadata["path"] = source.Key
		}
		if source.Kind == "manual" {
			document.Metadata["origin"] = "cli"
		}
		if source.Kind == "session" {
			document.Metadata["session_id"] = source.Key
			document.Metadata["transcript_hash"] = source.ContentHash
		}
		if document.Scope == knowledge.ScopeProject {
			document.Project = source.Project
		} else {
			document.Project = ""
		}
		document.SourceID = sourceHash([]byte(source.ID + "\n" + string(document.Scope) + "\n" + document.Project + "\n" + document.Kind + "\n" + document.Content))
	}
	return nil
}

func sourceHash(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
