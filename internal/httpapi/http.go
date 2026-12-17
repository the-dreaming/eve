package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"eve/internal/api"
	"eve/internal/conversation"
	"eve/internal/knowledge"
	"eve/internal/memory"
	"eve/internal/transcript"
)

type Memory interface {
	Bootstrap(context.Context, memory.ContextRequest) memory.BootstrapResult
	Recall(context.Context, memory.ContextRequest, memory.RecallPolicy) (memory.RecallResult, bool)
	ResetContext(knowledge.SessionKey)
}

type Conversations interface {
	EnqueueConversation(conversation.Conversation) error
	PendingConversations() int
}

type Capture interface {
	Submit(context.Context, transcript.CaptureRequest, func(conversation.Conversation) error) error
}

type Ingest interface {
	IngestPath(ctx context.Context, path, project string) (int, error)
	IngestText(ctx context.Context, text, title, project string) (int, error)
}

type Repository interface {
	Statistics(context.Context) (knowledge.Statistics, error)
	Sessions(context.Context) ([]knowledge.Session, error)
	Session(context.Context, knowledge.SessionSelection) (knowledge.Session, error)
	ForgetSession(context.Context, knowledge.SessionSelection) (knowledge.ForgetResult, error)
	RecallEvents(context.Context) ([]knowledge.RecallEvent, error)
	RecallEvent(context.Context, string) (knowledge.RecallEvent, error)
	SetRecallFeedback(context.Context, string, int, string) (knowledge.RecallResult, error)
}

type HealthInfo struct {
	StartedAt               time.Time
	Version, Model, Pooling string
}

type Dependencies struct {
	Memory        Memory
	Conversations Conversations
	Capture       Capture
	Ingest        Ingest
	Repository    Repository
	Health        HealthInfo
}

type handler struct{ Dependencies }

var hookRecallPolicy = memory.RecallPolicy{MinimumQueryBytes: 12, Timeout: 2500 * time.Millisecond, Deduplicate: true, Audit: true}
var cliRecallPolicy = memory.RecallPolicy{Timeout: 35 * time.Second}

func New(token string, dependencies Dependencies) http.Handler {
	server := handler{dependencies}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", authenticate(token, func(writer http.ResponseWriter, request *http.Request) {
		statistics, err := server.Repository.Statistics(request.Context())
		if err != nil {
			log.Printf("health statistics: %v", err)
		}
		writeJSON(writer, map[string]any{
			"ok":         true,
			"queued":     server.Conversations.PendingConversations(),
			"started_at": server.Health.StartedAt.UTC().Format(time.RFC3339),
			"version":    server.Health.Version,
			"model":      server.Health.Model,
			"pooling":    server.Health.Pooling,
			"knowledge":  statistics,
		})
	}))
	mux.HandleFunc("POST /recall", authenticate(token, server.handleRecall))
	mux.HandleFunc("POST /bootstrap", authenticate(token, server.handleBootstrap))
	mux.HandleFunc("POST /context/reset", authenticate(token, server.handleContextReset))
	mux.HandleFunc("POST /digest", authenticate(token, server.handleDigest))
	mux.HandleFunc("POST /ingest", authenticate(token, server.handleIngest))
	mux.HandleFunc("GET /sessions", authenticate(token, server.handleSessions))
	mux.HandleFunc("GET /sessions/{id}", authenticate(token, server.handleSession))
	mux.HandleFunc("DELETE /sessions/{id}", authenticate(token, server.handleForgetSession))
	mux.HandleFunc("GET /recalls", authenticate(token, server.handleRecalls))
	mux.HandleFunc("GET /recalls/{id}", authenticate(token, server.handleRecallEvent))
	mux.HandleFunc("PUT /recalls/{id}/results/{rank}/feedback", authenticate(token, server.handleRecallFeedback))
	return mux
}

func authenticate(token string, next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		providedToken := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(providedToken), []byte(token)) != 1 {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(writer, request)
	}
}

func contextRequest(payload api.HookPayload) memory.ContextRequest {
	return memory.ContextRequest{SessionID: payload.SessionID, Source: payload.Source, Project: payload.Project, CWD: payload.CWD, Prompt: payload.Prompt}
}

func (server handler) handleBootstrap(writer http.ResponseWriter, request *http.Request) {
	var payload api.HookPayload
	if json.NewDecoder(io.LimitReader(request.Body, 2<<20)).Decode(&payload) != nil {
		writeJSON(writer, api.RecallResponse{})
		return
	}
	writeJSON(writer, api.RecallResponse{Context: memory.FormatBootstrap(server.Memory.Bootstrap(request.Context(), contextRequest(payload)))})
}

func (server handler) handleContextReset(writer http.ResponseWriter, request *http.Request) {
	var payload api.HookPayload
	if json.NewDecoder(io.LimitReader(request.Body, 2<<20)).Decode(&payload) != nil {
		http.Error(writer, "invalid payload", http.StatusBadRequest)
		return
	}
	server.Memory.ResetContext(knowledge.SessionKey{ID: payload.SessionID, Provider: payload.Source})
	writeJSON(writer, map[string]bool{"reset": true})
}

func (server handler) handleRecall(writer http.ResponseWriter, request *http.Request) {
	var payload api.HookPayload
	if json.NewDecoder(io.LimitReader(request.Body, 2<<20)).Decode(&payload) != nil {
		writeJSON(writer, map[string]string{})
		return
	}
	policy := hookRecallPolicy
	if payload.Source == "cli" {
		policy = cliRecallPolicy
	}
	result, ok := server.Memory.Recall(request.Context(), contextRequest(payload), policy)
	if !ok {
		writeJSON(writer, map[string]string{})
		return
	}
	writeJSON(writer, api.RecallResponse{Context: memory.FormatRecall(result, payload.Source != "cli")})
}

func (server handler) handleSessions(writer http.ResponseWriter, request *http.Request) {
	sessions, err := server.Repository.Sessions(request.Context())
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(writer, sessions)
}

func readSessionSelection(writer http.ResponseWriter, request *http.Request) (knowledge.SessionSelection, bool) {
	selection := knowledge.SessionSelection{ID: request.PathValue("id")}
	query, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil {
		http.Error(writer, "invalid session query", http.StatusBadRequest)
		return selection, false
	}
	providers := query["provider"]
	if len(providers) > 1 {
		http.Error(writer, "specify only one provider", http.StatusBadRequest)
		return selection, false
	}
	if len(providers) == 1 {
		selection.Provider = &providers[0]
	}
	return selection, true
}

func (server handler) handleSession(writer http.ResponseWriter, request *http.Request) {
	selection, ok := readSessionSelection(writer, request)
	if !ok {
		return
	}
	session, err := server.Repository.Session(request.Context(), selection)
	if err != nil {
		writeSessionError(writer, err)
		return
	}
	writeJSON(writer, session)
}

func (server handler) handleForgetSession(writer http.ResponseWriter, request *http.Request) {
	selection, ok := readSessionSelection(writer, request)
	if !ok {
		return
	}
	result, err := server.Repository.ForgetSession(request.Context(), selection)
	if err != nil {
		writeSessionError(writer, err)
		return
	}
	writeJSON(writer, result)
}

func writeSessionError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, knowledge.ErrNotFound):
		http.Error(writer, "session not found", http.StatusNotFound)
	case errors.Is(err, knowledge.ErrAmbiguousSession):
		http.Error(writer, "multiple providers use this session ID. Specify a provider.", http.StatusConflict)
	default:
		http.Error(writer, err.Error(), http.StatusInternalServerError)
	}
}

func (server handler) handleRecalls(writer http.ResponseWriter, request *http.Request) {
	events, err := server.Repository.RecallEvents(request.Context())
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(writer, events)
}

func (server handler) handleRecallEvent(writer http.ResponseWriter, request *http.Request) {
	event, err := server.Repository.RecallEvent(request.Context(), request.PathValue("id"))
	if errors.Is(err, knowledge.ErrNotFound) {
		http.Error(writer, "recall not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(writer, event)
}

func (server handler) handleRecallFeedback(writer http.ResponseWriter, request *http.Request) {
	rank, err := strconv.Atoi(request.PathValue("rank"))
	if err != nil || rank <= 0 {
		http.Error(writer, "invalid candidate rank", http.StatusBadRequest)
		return
	}
	var payload api.RecallFeedbackPayload
	if json.NewDecoder(io.LimitReader(request.Body, 1<<20)).Decode(&payload) != nil || payload.Feedback != "useful" && payload.Feedback != "irrelevant" {
		http.Error(writer, "feedback must be useful or irrelevant", http.StatusBadRequest)
		return
	}
	result, err := server.Repository.SetRecallFeedback(request.Context(), request.PathValue("id"), rank, payload.Feedback)
	if errors.Is(err, knowledge.ErrNotFound) {
		http.Error(writer, "selected recall result not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(writer, result)
}

func (server handler) handleIngest(writer http.ResponseWriter, request *http.Request) {
	var payload api.IngestPayload
	if json.NewDecoder(io.LimitReader(request.Body, 1<<20)).Decode(&payload) != nil {
		http.Error(writer, "invalid payload", http.StatusBadRequest)
		return
	}
	hasPath := strings.TrimSpace(payload.Path) != ""
	hasText := strings.TrimSpace(payload.Text) != ""
	if hasPath == hasText {
		http.Error(writer, "provide either path or text", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 30*time.Minute)
	defer cancel()
	documentCount := 0
	var err error
	if hasText {
		documentCount, err = server.Ingest.IngestText(ctx, payload.Text, payload.Title, payload.Project)
	} else {
		documentCount, err = server.Ingest.IngestPath(ctx, payload.Path, payload.Project)
	}
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(writer, map[string]int{"documents": documentCount})
}

func writeJSON(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(value)
}

func (server handler) handleDigest(writer http.ResponseWriter, request *http.Request) {
	var payload api.HookPayload
	if json.NewDecoder(io.LimitReader(request.Body, 2<<20)).Decode(&payload) != nil {
		http.Error(writer, "invalid payload", http.StatusBadRequest)
		return
	}
	capture := transcript.CaptureRequest{
		Path: payload.Transcript, Origin: payload.Source,
		SessionID: payload.SessionID, Project: memory.ResolveProject(payload.Project, payload.CWD),
	}
	err := server.Capture.Submit(request.Context(), capture, func(snapshot conversation.Conversation) error {
		server.Memory.ResetContext(knowledge.SessionKey{ID: snapshot.SessionID, Provider: snapshot.Origin})
		return server.Conversations.EnqueueConversation(snapshot)
	})
	if err != nil {
		writeDigestFailure(writer, payload, err)
		return
	}
	writeJSON(writer, map[string]bool{"queued": true})
}

func writeDigestFailure(writer http.ResponseWriter, payload api.HookPayload, err error) {
	var readError transcript.ReadError
	switch {
	case errors.As(err, &readError):
		log.Printf("digest capture session=%s source=%s: %v", payload.SessionID, payload.Source, err)
		http.Error(writer, err.Error(), http.StatusBadRequest)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		http.Error(writer, err.Error(), http.StatusRequestTimeout)
	case errors.Is(err, transcript.ErrCaptureCapacity):
		log.Printf("digest capture session=%s: %v", payload.SessionID, err)
		http.Error(writer, err.Error(), http.StatusServiceUnavailable)
	default:
		log.Printf("digest enqueue session=%s source=%s: %v", payload.SessionID, payload.Source, err)
		http.Error(writer, err.Error(), http.StatusServiceUnavailable)
	}
}
