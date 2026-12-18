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

type Reader func(context.Context, CaptureRequest) (conversation.Conversation, error)

type Capture struct {
	read    Reader
	slots   chan struct{}
	mu      sync.Mutex
	gates   map[captureSession]*captureGate
	origins map[string]*originGate
}

type originGate struct {
	readers, waitingWriters, refs int
	writer                        bool
	changed                       chan struct{}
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
		read:    reader,
		slots:   make(chan struct{}, 2),
		gates:   make(map[captureSession]*captureGate),
		origins: make(map[string]*originGate),
	}
}

// Submit holds a session's place through acceptance so snapshots cannot enter the queue out of order.
func (capture *Capture) Submit(ctx context.Context, request CaptureRequest, accept func(conversation.Conversation) error) error {
	// Admission must precede all gate waits, including the origin-wide gate.
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case capture.slots <- struct{}{}:
		defer func() { <-capture.slots }()
	default:
		return ErrCaptureCapacity
	}
	// An empty native session ID is replaced by the transcript hash only after
	// reading. Exclude other captures of this origin until its identity is known.
	releaseOrigin, err := capture.acquireOrigin(ctx, request.Origin, request.SessionID == "")
	if err != nil {
		return err
	}
	defer releaseOrigin()
	key := captureSession{origin: request.Origin, sessionID: request.SessionID}
	release, err := capture.acquire(ctx, key)
	if err != nil {
		return err
	}
	defer release()

	snapshot, err := capture.read(ctx, request)
	if err != nil {
		return ReadError{Err: err}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return accept(snapshot)
}

// SubmitSnapshot shares the session gate with file captures through acceptance.
func (capture *Capture) SubmitSnapshot(ctx context.Context, snapshot conversation.Conversation, accept func(conversation.Conversation) error) error {
	releaseOrigin, err := capture.acquireOrigin(ctx, snapshot.Origin, false)
	if err != nil {
		return err
	}
	defer releaseOrigin()
	release, err := capture.acquire(ctx, captureSession{origin: snapshot.Origin, sessionID: snapshot.SessionID})
	if err != nil {
		return err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return err
	}
	return accept(snapshot)
}

func (capture *Capture) acquireOrigin(ctx context.Context, origin string, exclusive bool) (func(), error) {
	capture.mu.Lock()
	gate := capture.origins[origin]
	if gate == nil {
		gate = &originGate{changed: make(chan struct{})}
		capture.origins[origin] = gate
	}
	gate.refs++
	if exclusive {
		gate.waitingWriters++
	}
	notify := func() { close(gate.changed); gate.changed = make(chan struct{}) }
	for {
		if err := ctx.Err(); err != nil {
			if exclusive {
				gate.waitingWriters--
				notify()
			}
			gate.refs--
			if gate.refs == 0 {
				delete(capture.origins, origin)
			}
			capture.mu.Unlock()
			return nil, err
		}
		if !gate.writer && ((exclusive && gate.readers == 0) || (!exclusive && gate.waitingWriters == 0)) {
			if exclusive {
				gate.waitingWriters--
				gate.writer = true
			} else {
				gate.readers++
			}
			capture.mu.Unlock()
			return func() {
				capture.mu.Lock()
				if exclusive {
					gate.writer = false
				} else {
					gate.readers--
				}
				gate.refs--
				notify()
				if gate.refs == 0 {
					delete(capture.origins, origin)
				}
				capture.mu.Unlock()
			}, nil
		}
		changed := gate.changed
		capture.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		capture.mu.Lock()
	}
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
