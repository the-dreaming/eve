package eveclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"eve/internal/conversation"
	"eve/internal/httpapi"
	"eve/internal/knowledge"
	"eve/internal/memory"
	"eve/internal/transcript"
)

// Exercise the actual HTTP boundary without any native hook envelope.
func TestClientOperations(t *testing.T) {
	memory := &testMemory{}
	queue := &testQueue{}
	capture := transcript.NewCapture(func(_ context.Context, r transcript.CaptureRequest) (conversation.Conversation, error) {
		return snapshot(r.Origin, r.SessionID), nil
	})
	server := httptest.NewServer(httpapi.New("secret", httpapi.Dependencies{Memory: memory, Conversations: queue, Capture: capture}))
	defer server.Close()
	client := Client{Address: server.Listener.Addr().String(), Token: "secret", HTTP: server.Client()}
	req := Request{Source: "extension", SessionID: "s", Project: "p", Prompt: "a long enough prompt", TranscriptPath: "file"}
	bootstrap, err := client.Bootstrap(context.Background(), req)
	if err != nil || !strings.Contains(bootstrap, "bootstrap content") {
		t.Fatalf("bootstrap = %q, %v", bootstrap, err)
	}
	recall, err := client.Recall(context.Background(), req)
	if err != nil || !strings.Contains(recall, "recall content") {
		t.Fatalf("recall = %q, %v", recall, err)
	}
	if err := client.Reset(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if err := client.Digest(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if err := client.SubmitSnapshot(context.Background(), snapshot("extension", "s")); err != nil {
		t.Fatal(err)
	}
	if queue.count != 2 || memory.resets != 3 {
		t.Fatalf("queue %d resets %d", queue.count, memory.resets)
	}
	client.Token = "bad"
	if err := client.Reset(context.Background(), req); err == nil {
		t.Fatal("expected auth error")
	}
}

func TestSnapshotRejectsInvalidUTF8BeforeSubmission(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer server.Close()
	client := Client{Address: server.Listener.Addr().String(), HTTP: server.Client()}
	for _, field := range []string{"id", "session", "origin", "project", "hash", "role", "text"} {
		s := snapshot("provider", "session")
		s.Messages = []conversation.Message{{Role: "user", Text: "text"}}
		switch field {
		case "id":
			s.ID = "\xff"
		case "session":
			s.SessionID = "\xff"
		case "origin":
			s.Origin = "\xff"
		case "project":
			s.Project = "\xff"
		case "hash":
			s.ContentHash = "\xff"
		case "role":
			s.Messages[0].Role = "\xff"
		case "text":
			s.Messages[0].Text = "\xff"
		}
		if err := client.SubmitSnapshot(context.Background(), s); err == nil {
			t.Fatalf("%s accepted", field)
		}
	}
	if calls != 0 {
		t.Fatalf("submitted %d requests", calls)
	}
}

type testMemory struct{ resets int }

func (*testMemory) Bootstrap(context.Context, memory.ContextRequest) memory.BootstrapResult {
	return memory.BootstrapResult{Entries: []memory.ContextEntry{{Document: knowledge.Document{Content: "bootstrap content"}}}}
}
func (*testMemory) Recall(context.Context, memory.ContextRequest, memory.RecallPolicy) (memory.RecallResult, bool) {
	return memory.RecallResult{Hits: []knowledge.Hit{{Doc: knowledge.Document{Content: "recall content"}}}}, true
}
func (m *testMemory) ResetContext(knowledge.SessionKey) { m.resets++ }

type testQueue struct{ count int }

func (q *testQueue) EnqueueConversation(conversation.Conversation) error { q.count++; return nil }
func (*testQueue) PendingConversations() int                             { return 0 }
func snapshot(origin, id string) conversation.Conversation {
	return conversation.Conversation{ID: id, SessionID: id, Origin: origin, ContentHash: "hash", SourceTime: time.Now()}
}
