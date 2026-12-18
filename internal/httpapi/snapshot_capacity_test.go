package httpapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"eve/internal/conversation"
	"eve/internal/transcript"
)

type blockedSnapshotCapture struct {
	started chan struct{}
	release chan struct{}
}

func (c blockedSnapshotCapture) Submit(context.Context, transcript.CaptureRequest, func(conversation.Conversation) error) error {
	return nil
}
func (c blockedSnapshotCapture) SubmitSnapshot(ctx context.Context, _ conversation.Conversation, _ func(conversation.Conversation) error) error {
	c.started <- struct{}{}
	select {
	case <-c.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// The production HTTP server sets ReadTimeout; exercise that deadline over real
// connections so clients cannot retain snapshot slots by withholding the body.
func TestStalledSnapshotBodiesReleaseCapacity(t *testing.T) {
	c := blockedSnapshotCapture{started: make(chan struct{}, 1024), release: make(chan struct{})}
	close(c.release)
	s := httptest.NewUnstartedServer(New("secret", Dependencies{Capture: c}))
	s.Config.ReadTimeout = time.Second
	s.Start()
	defer s.Close()
	for i := 0; i < 2; i++ {
		conn, err := net.Dial("tcp", s.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_, err = fmt.Fprintf(conn, "POST /digest/snapshot HTTP/1.1\r\nHost: localhost\r\nAuthorization: Bearer secret\r\nContent-Length: 1000\r\n\r\n{")
		if err != nil {
			t.Fatal(err)
		}
	}
	client := &http.Client{Timeout: 2 * time.Second}
	send := func() int {
		req, _ := http.NewRequest("POST", s.URL+"/digest/snapshot", strings.NewReader(validSnapshot))
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	deadline := time.Now().Add(3 * time.Second)
	for send() != http.StatusServiceUnavailable {
		if time.Now().After(deadline) {
			t.Fatal("stalled bodies did not occupy both slots")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for send() != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("stalled bodies did not release capacity")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSnapshotRequestCapacity(t *testing.T) {
	c := blockedSnapshotCapture{started: make(chan struct{}, 2), release: make(chan struct{})}
	h := New("secret", Dependencies{Capture: c})
	send := func() int {
		r := httptest.NewRequest("POST", "/digest/snapshot", strings.NewReader(validSnapshot))
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	done := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() { done <- send() }()
	}
	<-c.started
	<-c.started
	if got := send(); got != 503 {
		t.Errorf("capacity status %d", got)
	}
	close(c.release)
	for i := 0; i < 2; i++ {
		if got := <-done; got != 200 {
			t.Errorf("accepted status %d", got)
		}
	}
}
