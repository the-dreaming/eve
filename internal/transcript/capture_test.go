package transcript

import (
	"context"
	"errors"
	"testing"
	"time"

	"eve/internal/conversation"
)

func TestCaptureSubmitsSnapshotsInSessionOrder(t *testing.T) {
	started, unblock := make(chan struct{}), make(chan struct{})
	capture := NewCapture(func(_ context.Context, request CaptureRequest) (conversation.Conversation, error) {
		if request.Path == "old" {
			close(started)
			<-unblock
		}
		return conversation.Conversation{ContentHash: request.Path}, nil
	})
	accepted := make(chan string, 3)
	done := make(chan error, 3)
	submit := func(path string) {
		done <- capture.Submit(context.Background(), CaptureRequest{Path: path, Origin: "codex", SessionID: "s"}, func(snapshot conversation.Conversation) error {
			accepted <- snapshot.ContentHash
			return nil
		})
	}
	go submit("old")
	<-started
	waitForCount := func(count int) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			capture.mu.Lock()
			gate := capture.gates[captureSession{origin: "codex", sessionID: "s"}]
			waiting := gate != nil && len(gate.waiters) == count
			capture.mu.Unlock()
			if waiting {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("capture count did not reach %d", count)
			default:
				time.Sleep(time.Millisecond)
			}
		}
	}
	go submit("middle")
	waitForCount(2)
	submit("new")
	if err := <-done; !errors.Is(err, ErrCaptureCapacity) {
		t.Fatalf("third submission: %v", err)
	}
	close(unblock)
	for _, expected := range []string{"old", "middle"} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := <-accepted; got != expected {
			t.Fatalf("accepted %q, want %q", got, expected)
		}
	}
}

func TestCaptureReportsExhaustedCapacity(t *testing.T) {
	capture := NewCapture(nil)
	capture.slots <- struct{}{}
	capture.slots <- struct{}{}
	err := capture.Submit(context.Background(), CaptureRequest{SessionID: "s"}, nil)
	if !errors.Is(err, ErrCaptureCapacity) {
		t.Fatalf("capture error = %v", err)
	}
}

func TestCaptureGateCanceledWaiterDoesNotBlockNext(t *testing.T) {
	capture := NewCapture(nil)
	key := captureSession{sessionID: "key"}
	release, err := capture.acquire(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	canceled := make(chan error, 1)
	go func() {
		_, err := capture.acquire(ctx, key)
		canceled <- err
	}()
	deadline := time.After(time.Second)
	for {
		capture.mu.Lock()
		count := len(capture.gates[key].waiters)
		capture.mu.Unlock()
		if count == 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not register")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	if err := <-canceled; !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	release()
	next, err := capture.acquire(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	next()
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if len(capture.gates) != 0 {
		t.Fatalf("capture gates leaked: %v", capture.gates)
	}
}
