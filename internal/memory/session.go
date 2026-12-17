package memory

import (
	"strings"

	"eve/internal/knowledge"
)

func contextKey(document knowledge.Document) string {
	return document.Source + "\x00" + document.SourceID
}

func (service *Service) replaceSessionContext(sessionID string, keys []string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	service.contextLock.Lock()
	defer service.contextLock.Unlock()
	if len(keys) == 0 {
		delete(service.contextSeen, sessionID)
		return
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
	}
	service.contextSeen[sessionID] = seen
}

func (service *Service) claimRecallHits(sessionID string, hits []knowledge.Hit) ([]knowledge.Hit, map[string]bool) {
	sessionID = strings.TrimSpace(sessionID)
	service.contextLock.Lock()
	defer service.contextLock.Unlock()
	seen := service.contextSeen[sessionID]
	if seen == nil {
		seen = make(map[string]bool)
		service.contextSeen[sessionID] = seen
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

func (service *Service) ResetContext(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	service.contextLock.Lock()
	delete(service.contextSeen, sessionID)
	service.contextLock.Unlock()
}
