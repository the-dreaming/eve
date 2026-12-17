package memory

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"eve/internal/knowledge"
	"eve/internal/retrieval"
)

const maximumBootstrapRecords = 6

type Repository interface {
	ProjectContext(context.Context, string, int) ([]knowledge.Document, error)
	RecordRecall(context.Context, knowledge.RecallEvent) error
}

type QueryEmbedder interface {
	EmbedQuery(context.Context, string) ([]float32, error)
}

type Explainer interface {
	Explain(context.Context, retrieval.Query) (retrieval.Explanation, error)
}

type Service struct {
	repository  Repository
	embedder    QueryEmbedder
	retriever   Explainer
	contextLock sync.Mutex
	contextSeen map[knowledge.SessionKey]map[string]bool
}

func New(repository Repository, embedder QueryEmbedder, retriever Explainer) *Service {
	return &Service{
		repository:  repository,
		embedder:    embedder,
		retriever:   retriever,
		contextSeen: make(map[knowledge.SessionKey]map[string]bool),
	}
}

type ContextRequest struct {
	SessionID, Source, Project, CWD, Prompt string
}

func (request ContextRequest) sessionKey() knowledge.SessionKey {
	return knowledge.SessionKey{ID: request.SessionID, Provider: request.Source}
}

type ContextEntry struct {
	Document knowledge.Document
	// A partial entry leaves the full document eligible for later recall.
	Partial     bool
	RenderRunes int
}

type BootstrapResult struct{ Entries []ContextEntry }
type RecallResult struct{ Hits []knowledge.Hit }

type RecallPolicy struct {
	MinimumQueryBytes int
	Timeout           time.Duration
	Deduplicate       bool
	Audit             bool
}

func (service *Service) Bootstrap(parent context.Context, payload ContextRequest) BootstrapResult {
	session := payload.sessionKey()
	service.ResetContext(session)
	project := ResolveProject(payload.Project, payload.CWD)
	if project == "unknown" {
		return BootstrapResult{}
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	documents, err := service.repository.ProjectContext(ctx, project, maximumBootstrapRecords)
	if err != nil {
		log.Printf("project bootstrap %s: %v", project, err)
		return BootstrapResult{}
	}
	result := boundedBootstrap(documents)
	injectedKeys := make([]string, 0, len(result.Entries))
	for _, entry := range result.Entries {
		if !entry.Partial {
			injectedKeys = append(injectedKeys, contextKey(entry.Document))
		}
	}
	service.replaceSessionContext(session, injectedKeys)
	return result
}

func (service *Service) Recall(parent context.Context, payload ContextRequest, policy RecallPolicy) (RecallResult, bool) {
	query := strings.TrimSpace(payload.Prompt)
	if len(query) < policy.MinimumQueryBytes {
		return RecallResult{}, false
	}
	query = truncate(query, 1600)
	ctx, cancel := context.WithTimeout(parent, policy.Timeout)
	defer cancel()
	embeddingStarted := time.Now()
	queryVector, err := service.embedder.EmbedQuery(ctx, query)
	embeddingElapsed := time.Since(embeddingStarted).Round(time.Millisecond)
	if err != nil {
		log.Printf("recall embedding: duration=%s error=%v", embeddingElapsed, err)
		return RecallResult{}, false
	}
	project := ResolveProject(payload.Project, payload.CWD)
	searchStarted := time.Now()
	explanation, err := service.retriever.Explain(ctx, retrieval.Query{Text: query, Vector: queryVector, Limit: 4, Project: project})
	if err != nil {
		log.Printf("recall search: embedding=%s search=%s error=%v", embeddingElapsed, time.Since(searchStarted).Round(time.Millisecond), err)
		return RecallResult{}, false
	}
	hits := explanation.Selected
	suppressed := make(map[string]bool)
	if policy.Deduplicate && strings.TrimSpace(payload.SessionID) != "" {
		hits, suppressed = service.claimRecallHits(payload.sessionKey(), hits)
	}
	if policy.Audit && strings.TrimSpace(payload.SessionID) != "" {
		service.recordRecall(ctx, payload, query, project, explanation, hits, suppressed)
	}
	return RecallResult{Hits: hits}, true
}

func ResolveProject(explicitProject, workingDirectory string) string {
	if project := strings.TrimSpace(explicitProject); project != "" {
		return project
	}
	if strings.TrimSpace(workingDirectory) == "" {
		return "unknown"
	}
	project := filepath.Base(filepath.Clean(workingDirectory))
	if project == "." || project == string(filepath.Separator) || project == "" {
		return "unknown"
	}
	return project
}

func truncate(text string, maximumLength int) string {
	if len(text) <= maximumLength {
		return text
	}
	for maximumLength > 0 && maximumLength < len(text) && !utf8.RuneStart(text[maximumLength]) {
		maximumLength--
	}
	return text[:maximumLength]
}
