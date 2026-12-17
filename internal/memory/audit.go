package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"time"

	"eve/internal/knowledge"
	"eve/internal/retrieval"
)

func (service *Service) recordRecall(ctx context.Context, request ContextRequest, query, project string, explanation retrieval.Explanation, hits []knowledge.Hit, suppressed map[string]bool) {
	now := time.Now().UTC()
	event := knowledge.RecallEvent{
		ID:            recallID(request.sessionKey(), query, now),
		SessionID:     request.SessionID,
		Source:        request.Source,
		Project:       project,
		Prompt:        query,
		CreatedAt:     now.Format(time.RFC3339Nano),
		ScoreCutoff:   explanation.ScoreCutoff,
		LexicalCutoff: explanation.LexicalCutoff,
	}
	for _, candidate := range explanation.Candidates {
		hit := candidate.Hit
		status := candidate.Status
		selectedRank := candidate.SelectedRank
		if status == retrieval.CandidateSelected {
			key := contextKey(hit.Doc)
			if suppressed[key] {
				status = retrieval.CandidateAlreadyPresent
				selectedRank = 0
			} else {
				for index, injected := range hits {
					if contextKey(injected.Doc) == key {
						selectedRank = index + 1
						break
					}
				}
			}
		}
		event.Results = append(event.Results, knowledge.RecallResult{
			Rank: candidate.Rank, SelectedRank: selectedRank, Status: status,
			SourceID: hit.Doc.SourceID, Title: hit.Doc.Title, Content: hit.Doc.Content,
			Kind: hit.Doc.Kind, Scope: hit.Doc.Scope, Project: hit.Doc.Project, Score: hit.Score,
			SemanticScore: hit.SemanticScore, LexicalScore: hit.LexicalScore, ProjectBoost: hit.ProjectBoost,
		})
	}
	event.ResultCount = len(hits)
	event.CandidateCount = len(event.Results)
	if err := service.repository.RecordRecall(ctx, event); err != nil {
		log.Printf("recall audit session=%s: %v", request.SessionID, err)
	}
}

func recallID(session knowledge.SessionKey, query string, at time.Time) string {
	hash := sha256.Sum256([]byte(session.Provider + "\x00" + session.ID + "\x00" + query + "\x00" + at.Format(time.RFC3339Nano)))
	return hex.EncodeToString(hash[:])
}
