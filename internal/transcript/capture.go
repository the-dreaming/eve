package transcript

import (
	"context"
	"errors"
	"sync"

	"eve/internal/conversation"
)

var ErrCaptureCapacity = errors.New("digest capture capacity exhausted")

type ReadError struct{ Err error }

func (failure ReadError) Error() string { return failure.Err.Error() }
func (failure ReadError) Unwrap() error { return failure.Err }

type CaptureRequest struct {
	Path, Origin, SessionID, Project string
}

type Reader func(context.Context, string, string, string, string) (conversation.Conversation, error)

type Capture struct {
	read  Reader
	slots chan struct{}
	mu    sync.Mutex
	gates map[captureSession]*captureGate
}

type captureSession struct{ origin, sessionID string }

type captureGate struct {
	waiters []*captureWaiter
}

type captureWaiter struct {
	ready chan struct{}
}

func NewCapture(reader Reader) *Capture {
	return &Capture{
		read:  reader,
		slots: make(chan struct{}, 2),
		gates: make(map[captureSession]*captureGate),
	}
}

// Submit holds a session's place through acceptance so snapshots cannot enter the queue out of order.
func (capture *Capture) Submit(ctx context.Context, request CaptureRequest, accept func(conversation.Conversation) error) error {
	key := captureSession{origin: request.Origin, sessionID: request.SessionID}
	release, err := capture.acquire(ctx, key)
	if err != nil {
		return err
	}
	defer release()

	select {
	case capture.slots <- struct{}{}:
		defer func() { <-capture.slots }()
	default:
		return ErrCaptureCapacity
	}
	snapshot, err := capture.read(ctx, request.Path, request.Origin, request.SessionID, request.Project)
	if err != nil {
		return ReadError{Err: err}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return accept(snapshot)
}

func (capture *Capture) acquire(ctx context.Context, key captureSession) (func(), error) {
	capture.mu.Lock()
	gate := capture.gates[key]
	if gate == nil {
		gate = &captureGate{}
		capture.gates[key] = gate
	}
	waiter := &captureWaiter{ready: make(chan struct{})}
	gate.waiters = append(gate.waiters, waiter)
	if len(gate.waiters) == 1 {
		close(waiter.ready)
	}
	capture.mu.Unlock()

	release := func() {
		capture.mu.Lock()
		defer capture.mu.Unlock()
		for i, queued := range gate.waiters {
			if queued == waiter {
				gate.waiters = append(gate.waiters[:i], gate.waiters[i+1:]...)
				if len(gate.waiters) == 0 {
					delete(capture.gates, key)
				} else if i == 0 {
					close(gate.waiters[0].ready)
				}
				return
			}
		}
	}
	select {
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	case <-waiter.ready:
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		return release, nil
	}
}
