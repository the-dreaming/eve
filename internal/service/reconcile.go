package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"eve/internal/knowledge"
	"eve/internal/reconciliation"
)

const (
	reconciliationSimilarity        = 0.72
	maximumReconciliationCandidates = 4
)

type scoredDocument struct {
	document knowledge.Document
	score    float64
}

func (service *Service) deduplicateSourceDocuments(ctx context.Context, documents []knowledge.Document, source knowledge.Source) ([]knowledge.Document, error) {
	if len(documents) < 2 {
		return documents, nil
	}
	sort.SliceStable(documents, func(firstIndex, secondIndex int) bool {
		firstClaim, _, _ := strings.Cut(documents[firstIndex].Content, "\n")
		secondClaim, _, _ := strings.Cut(documents[secondIndex].Content, "\n")
		return len(firstClaim) > len(secondClaim)
	})
	uniqueDocuments := documents[:0]
	for _, candidate := range documents {
		duplicate, err := duplicateOfRetainedDocument(ctx, service.reconciler, source, candidate, uniqueDocuments)
		if err != nil {
			return nil, err
		}
		if !duplicate {
			uniqueDocuments = append(uniqueDocuments, candidate)
		}
	}
	if removed := len(documents) - len(uniqueDocuments); removed > 0 {
		log.Printf("source %s: removed %d duplicate records from the same source", source.ID, removed)
	}
	return uniqueDocuments, nil
}

func duplicateOfRetainedDocument(ctx context.Context, reconciler reconciliation.Reconciler, source knowledge.Source, candidate knowledge.Document, retainedDocuments []knowledge.Document) (bool, error) {
	for _, retained := range retainedDocuments {
		if candidate.Kind != retained.Kind || candidate.Scope != retained.Scope || candidate.Project != retained.Project {
			continue
		}
		if candidate.SourceID == retained.SourceID {
			return true, nil
		}
		// Compare problem reports even when translations use different wording and evidence.
		if candidate.Kind != "problem" && !sharesEvidence(candidate, retained) && vectorSimilarity(candidate.Vector, retained.Vector) < reconciliationSimilarity {
			continue
		}
		actions, err := reconciler.Reconcile(ctx, reconciliation.Request{
			SessionID: source.ID, Provider: source.Provider, Project: source.Project, WithinSource: true,
			New: []knowledge.Document{candidate}, Existing: []knowledge.Document{retained},
		})
		if err != nil {
			return false, fmt.Errorf("compare extracted records from the same source: %w", err)
		}
		for _, action := range actions {
			if action.Relation == reconciliation.RelationDuplicate && action.NewSourceID == candidate.SourceID && action.ExistingSourceID == retained.SourceID {
				return true, nil
			}
		}
	}
	return false, nil
}

func sharesEvidence(first, second knowledge.Document) bool {
	firstEvidence := metadataString(first.Metadata, "evidence")
	secondEvidence := metadataString(second.Metadata, "evidence")
	return firstEvidence != "" && secondEvidence != "" &&
		(strings.Contains(firstEvidence, secondEvidence) || strings.Contains(secondEvidence, firstEvidence))
}

func reconciliationCandidates(newDocuments, stored []knowledge.Document, source knowledge.Source) ([]knowledge.Document, map[reconciliation.Pair]bool) {
	replaced := make(map[string]bool)
	for _, document := range stored {
		if sameSourceLineage(document, source) {
			replaced[document.SourceID] = true
		}
	}
	selected := make(map[string]knowledge.Document)
	allowedPairs := make(map[reconciliation.Pair]bool)
	for _, incoming := range newDocuments {
		if incoming.Kind == "problem" {
			continue
		}
		var scored []scoredDocument
		for _, existing := range stored {
			if existing.Source != "transcripts" || sameSourceLineage(existing, source) || existing.Kind == "problem" {
				continue
			}
			active := existing.Status == "" || existing.Status == knowledge.StatusActive || replaced[existing.SupersededBy]
			if !active || incoming.Kind != existing.Kind || incoming.Scope != existing.Scope || incoming.Project != existing.Project {
				continue
			}
			score := vectorSimilarity(incoming.Vector, existing.Vector)
			if score >= reconciliationSimilarity {
				scored = append(scored, scoredDocument{document: existing, score: score})
			}
		}
		sort.Slice(scored, func(first, second int) bool { return scored[first].score > scored[second].score })
		for _, candidate := range scored[:min(len(scored), maximumReconciliationCandidates)] {
			selected[candidate.document.SourceID] = candidate.document
			allowedPairs[reconciliation.Pair{NewSourceID: incoming.SourceID, ExistingSourceID: candidate.document.SourceID}] = true
		}
	}
	result := make([]knowledge.Document, 0, len(selected))
	for _, document := range selected {
		result = append(result, document)
	}
	sort.Slice(result, func(first, second int) bool { return result[first].SourceID < result[second].SourceID })
	return result, allowedPairs
}

func sameSourceLineage(document knowledge.Document, source knowledge.Source) bool {
	key := metadataString(document.Metadata, "source_key")
	if key == "" {
		sessionID := metadataString(document.Metadata, "session_id")
		key = sessionID
	}
	if source.Kind == "session" {
		provider := metadataString(document.Metadata, "agent_source")
		return provider == source.Provider && (key == source.Key || key == strings.TrimPrefix(source.Title, "Session "))
	}
	return key == source.Key && metadataString(document.Metadata, "origin_project") == source.Project
}

func resolveSupersessions(actions []reconciliation.Action, newDocuments, existingDocuments []knowledge.Document) []knowledge.Supersession {
	newByID := documentsBySourceID(newDocuments)
	existingByID := documentsBySourceID(existingDocuments)
	resolved := make(map[string]knowledge.Supersession)
	winnerTimes := make(map[string]time.Time)
	for _, action := range actions {
		incoming, incomingExists := newByID[action.NewSourceID]
		existing, existingExists := existingByID[action.ExistingSourceID]
		if !incomingExists || !existingExists {
			continue
		}
		if incoming.Kind == "problem" || incoming.Kind != existing.Kind || incoming.Scope != existing.Scope || incoming.Project != existing.Project || vectorSimilarity(incoming.Vector, existing.Vector) < reconciliationSimilarity {
			continue
		}
		incomingTime, incomingErr := time.Parse(time.RFC3339Nano, incoming.TS)
		existingTime, existingErr := time.Parse(time.RFC3339Nano, existing.TS)
		loser, winner := existing, incoming
		winnerTime := incomingTime
		if incomingErr != nil || existingErr == nil && !incomingTime.After(existingTime) {
			loser, winner = incoming, existing
			winnerTime = existingTime
		}
		if currentTime, exists := winnerTimes[loser.SourceID]; exists && !winnerTime.After(currentTime) {
			continue
		}
		winnerTimes[loser.SourceID] = winnerTime
		resolved[loser.SourceID] = knowledge.Supersession{LoserSourceID: loser.SourceID, WinnerSourceID: winner.SourceID, Reason: string(action.Relation)}
	}
	result := make([]knowledge.Supersession, 0, len(resolved))
	for _, supersession := range resolved {
		result = append(result, supersession)
	}
	sort.Slice(result, func(first, second int) bool { return result[first].LoserSourceID < result[second].LoserSourceID })
	return result
}

func documentsBySourceID(documents []knowledge.Document) map[string]knowledge.Document {
	result := make(map[string]knowledge.Document, len(documents))
	for _, document := range documents {
		result[document.SourceID] = document
	}
	return result
}

func metadataString(metadata map[string]any, key string) string {
	value, _ := metadata[key].(string)
	return value
}

func vectorSimilarity(first, second []float32) float64 {
	if len(first) == 0 || len(first) != len(second) {
		return 0
	}
	var dot, firstMagnitude, secondMagnitude float64
	for index := range first {
		left, right := float64(first[index]), float64(second[index])
		dot += left * right
		firstMagnitude += left * left
		secondMagnitude += right * right
	}
	if firstMagnitude == 0 || secondMagnitude == 0 {
		return 0
	}
	return dot / (math.Sqrt(firstMagnitude) * math.Sqrt(secondMagnitude))
}
