package transcript

import (
	"context"
	"errors"
	"eve/internal/conversation"
	"testing"
	"time"
)

func TestEmptySessionFileCaptureBlocksEffectiveSessionSnapshot(t *testing.T) {
	started, unblock := make(chan struct{}), make(chan struct{})
	c := NewCapture(func(ctx context.Context, r CaptureRequest) (conversation.Conversation, error) {
		close(started)
		<-unblock
		return conversation.Conversation{Origin: r.Origin, SessionID: "hash", ContentHash: "file"}, nil
	})
	accepted := make(chan string, 2)
	done := make(chan error, 2)
	accept := func(s conversation.Conversation) error { accepted <- s.ContentHash; return nil }
	go func() { done <- c.Submit(context.Background(), CaptureRequest{Origin: "p"}, accept) }()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.SubmitSnapshot(ctx, conversation.Conversation{Origin: "p", SessionID: "hash"}, accept); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	go func() {
		done <- c.SubmitSnapshot(context.Background(), conversation.Conversation{Origin: "p", SessionID: "hash", ContentHash: "snapshot"}, accept)
	}()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		refs := c.origins["p"].refs
		c.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("snapshot did not wait for unknown identity")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case got := <-accepted:
		t.Fatalf("accepted while reading: %s", got)
	default:
	}
	close(unblock)
	for _, want := range []string{"file", "snapshot"} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := <-accepted; got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
}

func TestFileAdmissionBoundsOriginGateWaiters(t *testing.T) {
	started, unblock := make(chan struct{}), make(chan struct{})
	c := NewCapture(func(ctx context.Context, r CaptureRequest) (conversation.Conversation, error) {
		close(started)
		<-unblock
		return conversation.Conversation{}, nil
	})
	accept := func(conversation.Conversation) error { return nil }
	done := make(chan error, 2)
	go func() { done <- c.Submit(context.Background(), CaptureRequest{Origin: "p"}, accept) }()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { done <- c.Submit(ctx, CaptureRequest{Origin: "p", SessionID: "other"}, accept) }()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		refs := c.origins["p"].refs
		c.mu.Unlock()
		if refs == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("file did not wait on origin gate")
		}
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < 20; i++ {
		if err := c.Submit(context.Background(), CaptureRequest{Origin: "p", SessionID: "extra"}, accept); !errors.Is(err, ErrCaptureCapacity) {
			t.Fatalf("expected capacity error, got %v", err)
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	close(unblock)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotSharesFileCaptureGate(t *testing.T) {
	started, unblock := make(chan struct{}), make(chan struct{})
	c := NewCapture(func(ctx context.Context, r CaptureRequest) (conversation.Conversation, error) {
		close(started)
		<-unblock
		return conversation.Conversation{ContentHash: "file"}, nil
	})
	accepted := make(chan string, 2)
	done := make(chan error, 2)
	accept := func(s conversation.Conversation) error { accepted <- s.ContentHash; return nil }
	go func() { done <- c.Submit(context.Background(), CaptureRequest{Origin: "p", SessionID: "s"}, accept) }()
	<-started
	go func() {
		done <- c.SubmitSnapshot(context.Background(), conversation.Conversation{Origin: "p", SessionID: "s", ContentHash: "snapshot"}, accept)
	}()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		gate := c.gates[captureSession{origin: "p", sessionID: "s"}]
		n := len(gate.waiters)
		c.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("snapshot did not wait")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.SubmitSnapshot(ctx, conversation.Conversation{Origin: "p", SessionID: "s"}, accept); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	close(unblock)
	for _, want := range []string{"file", "snapshot"} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := <-accepted; got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
}
