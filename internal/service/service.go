package service

import (
	"context"
	"sync"

	"eve/internal/conversation"
	"eve/internal/extraction"
	"eve/internal/knowledge"
	"eve/internal/model"
	"eve/internal/reconciliation"
)

const defaultQueueCapacity = 32

type Repository interface {
	HasSource(context.Context, string) (bool, error)
	HasConversationSource(ctx context.Context, provider, conversationID, sourceID string) (bool, error)
	Documents(context.Context) ([]knowledge.Document, error)
	CommitSource(context.Context, knowledge.SourceCommit) error
	CommitSession(context.Context, knowledge.SessionCommit) error
}

type Service struct {
	repository  Repository
	embedder    model.Embedder
	extractor   extraction.Extractor
	reconciler  reconciliation.Reconciler
	queue       chan conversation.Conversation
	enqueueLock sync.Mutex
	digestLock  sync.Mutex
	workerOnce  sync.Once
	runtime     RuntimeInfo
}
type RuntimeInfo struct {
	DatabasePath   string
	ServiceLogPath string
}

type Dependencies struct {
	Repository Repository
	Embedder   model.Embedder
	Extractor  extraction.Extractor
	Reconciler reconciliation.Reconciler
	Runtime    RuntimeInfo
}

func New(dependencies Dependencies) *Service {
	return NewWithQueueCapacity(dependencies, defaultQueueCapacity)
}

func NewWithQueueCapacity(dependencies Dependencies, queueCapacity int) *Service {
	reconciler := dependencies.Reconciler
	if reconciler == nil {
		reconciler = reconciliation.None{}
	}
	return &Service{
		repository: dependencies.Repository,
		embedder:   dependencies.Embedder,
		extractor:  dependencies.Extractor,
		reconciler: reconciler,
		queue:      make(chan conversation.Conversation, queueCapacity),
		runtime:    dependencies.Runtime,
	}
}

func (service *Service) StartWorker(ctx context.Context) {
	service.workerOnce.Do(func() { go service.worker(ctx) })
}

func (service *Service) PendingConversations() int { return len(service.queue) }
