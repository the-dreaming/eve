package service

import (
	"context"
	"errors"
	"log"
	"time"

	"eve/internal/conversation"
)

// EnqueueConversation copies the snapshot so callers can reuse their message buffers.
// Callers must submit each conversation's snapshots in version order, regardless of SourceTime.
func (service *Service) EnqueueConversation(captured conversation.Conversation) error {
	service.enqueueLock.Lock()
	defer service.enqueueLock.Unlock()
	if cap(service.queue) > 0 && len(service.queue) == cap(service.queue) {
		return errors.New("digest queue full")
	}
	if err := captured.Validate(); err != nil {
		return err
	}
	captured = captured.Clone()
	select {
	case service.queue <- captured:
		return nil
	default:
		return errors.New("digest queue full")
	}
}

func (service *Service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case captured := <-service.queue:
			started := time.Now()
			log.Printf("digest %s: processing transcript source=%s", captured.SessionID, captured.Origin)
			if err := service.Digest(ctx, captured); err != nil {
				log.Printf("digest %s: %v", captured.SessionID, err)
			} else {
				log.Printf("digest %s: completed in %s", captured.SessionID, time.Since(started).Round(time.Second))
			}
		}
	}
}
