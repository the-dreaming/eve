package service

import (
	"context"
	"log"
	"time"

	"eve/internal/conversation"
	"eve/internal/extraction"
	"eve/internal/knowledge"
	"eve/internal/observability"
	"eve/internal/reconciliation"
)

const minimumSpineBytes = 500

func (service *Service) Digest(ctx context.Context, captured conversation.Conversation) error {
	service.digestLock.Lock()
	defer service.digestLock.Unlock()
	sessionID := captured.SessionID
	project := captured.Project
	source := newKnowledgeSource("session", captured.ID, captured.Origin, project, "Session "+sessionID, captured.CanonicalContent(), captured.SourceTime)
	commit := knowledge.SessionCommit{
		ConversationID: captured.ID, SessionID: sessionID,
		TranscriptHash: captured.ContentHash, Source: source,
	}
	alreadyDigested, err := service.repository.HasConversationSource(ctx, captured.Origin, captured.ID, source.ID)
	if err != nil {
		return err
	}
	if alreadyDigested {
		log.Printf("digest %s: skipped unchanged conversation source=%s", sessionID, captured.Origin)
		commit.CaptureOnly = true
		return service.repository.CommitSession(ctx, commit)
	}
	spine := captured.Spine()
	ctx = observability.WithSession(ctx, sessionID)
	if len(spine) < minimumSpineBytes {
		log.Printf("digest %s: skipped extraction spine_characters=%d minimum=%d stored=0", sessionID, len(spine), minimumSpineBytes)
		return service.repository.CommitSession(ctx, commit)
	}
	return service.digestKnowledge(ctx, captured, spine, commit)
}

func (service *Service) digestKnowledge(ctx context.Context, captured conversation.Conversation, spine string, commit knowledge.SessionCommit) error {
	sessionID := captured.SessionID
	source := commit.Source
	extract := observability.Stage(sessionID, "extraction")
	documents, err := service.extractor.Extract(ctx, extraction.Request{SessionID: sessionID, Provider: captured.Origin, Project: captured.Project, Spine: spine, Messages: captured.Messages, DatabasePath: service.runtime.DatabasePath, ServiceLogPath: service.runtime.ServiceLogPath})
	extract(err)
	if err != nil {
		return err
	}
	log.Printf("digest %s: stage=embeddings event=start records=%d", sessionID, len(documents))
	embeddings := observability.Stage(sessionID, "embeddings")
	embeddingStarted := time.Now()
	if err := service.prepareDocuments(ctx, documents, source); err != nil {
		embeddings(err)
		return err
	}
	embeddingDuration := time.Since(embeddingStarted)
	embeddings(nil)
	log.Printf("digest %s: stage=deduplication event=start records=%d", sessionID, len(documents))
	deduplication := observability.Stage(sessionID, "deduplication")
	deduplicationStarted := time.Now()
	documents, err = service.deduplicateSourceDocuments(observability.WithStage(ctx, "deduplication"), documents, source)
	if err != nil {
		deduplication(err)
		return err
	}
	deduplicationDuration := time.Since(deduplicationStarted)
	deduplication(nil)
	for index := range documents {
		documents[index].Metadata["transcript_hash"] = captured.ContentHash
		documents[index].Metadata["session_id"] = sessionID
		documents[index].Metadata["conversation_id"] = captured.ID
	}
	stored, err := service.repository.Documents(ctx)
	if err != nil {
		return err
	}
	candidates, allowedPairs := reconciliationCandidates(documents, stored, source)
	log.Printf("digest %s: stage=reconciliation event=start records=%d candidates=%d", sessionID, len(documents), len(candidates))
	reconcileStage := observability.Stage(sessionID, "reconciliation")
	reconciliationStarted := time.Now()
	actions, err := service.reconciler.Reconcile(observability.WithStage(ctx, "reconciliation"), reconciliation.Request{SessionID: sessionID, Provider: captured.Origin, Project: captured.Project, New: documents, Existing: candidates, AllowedPairs: allowedPairs})
	if err != nil {
		reconcileStage(err)
		return err
	}
	reconciliationDuration := time.Since(reconciliationStarted)
	reconcileStage(nil)
	supersessions := resolveSupersessions(actions, documents, candidates)
	log.Printf("digest %s: stage=commit event=start records=%d", sessionID, len(documents))
	commit.Documents = documents
	commit.Supersessions = supersessions
	commitStage := observability.Stage(sessionID, "commit")
	err = service.repository.CommitSession(ctx, commit)
	commitStage(err)
	if err != nil {
		return err
	}
	log.Printf("digest %s: stored=%d reconciliation_candidates=%d superseded=%d embeddings=%s deduplication=%s reconciliation=%s", sessionID, len(documents), len(candidates), len(supersessions), embeddingDuration.Round(time.Millisecond), deduplicationDuration.Round(time.Millisecond), reconciliationDuration.Round(time.Millisecond))
	return nil
}
