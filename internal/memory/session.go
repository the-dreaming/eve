package memory

import (
	"strings"

	"eve/internal/knowledge"
)

func contextKey(document knowledge.Document) string {
	return document.Source + "\x00" + document.SourceID
}

func (service *Service) replaceSessionContext(session knowledge.SessionKey, keys []string) {
	if strings.TrimSpace(session.ID) == "" {
		return
	}
	service.contextLock.Lock()
	defer service.contextLock.Unlock()
	if len(keys) == 0 {
		delete(service.contextSeen, session)
		return
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
	}
	service.contextSeen[session] = seen
}

func (service *Service) claimRecallHits(session knowledge.SessionKey, hits []knowledge.Hit) ([]knowledge.Hit, map[string]bool) {
	service.contextLock.Lock()
	defer service.contextLock.Unlock()
	seen := service.contextSeen[session]
	if seen == nil {
		seen = make(map[string]bool)
		service.contextSeen[session] = seen
	}
	injected := make([]knowledge.Hit, 0, len(hits))
	suppressed := make(map[string]bool)
	for _, hit := range hits {
		key := contextKey(hit.Doc)
		if seen[key] {
			suppressed[key] = true
			continue
		}
		seen[key] = true
		injected = append(injected, hit)
	}
	return injected, suppressed
}

func (service *Service) ResetContext(session knowledge.SessionKey) {
	if strings.TrimSpace(session.ID) == "" {
		return
	}
	service.contextLock.Lock()
	delete(service.contextSeen, session)
	service.contextLock.Unlock()
}
