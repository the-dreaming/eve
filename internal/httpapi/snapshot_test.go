package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eve/internal/conversation"
	"eve/internal/knowledge"
	"eve/internal/memory"
	"eve/internal/transcript"
)

type snapshotMemory struct{ resets []knowledge.SessionKey }

func (*snapshotMemory) Bootstrap(context.Context, memory.ContextRequest) memory.BootstrapResult {
	return memory.BootstrapResult{}
}
func (*snapshotMemory) Recall(context.Context, memory.ContextRequest, memory.RecallPolicy) (memory.RecallResult, bool) {
	return memory.RecallResult{}, false
}
func (m *snapshotMemory) ResetContext(k knowledge.SessionKey) { m.resets = append(m.resets, k) }

type snapshotQueue struct {
	snapshots []conversation.Conversation
	err       error
}

func (q *snapshotQueue) EnqueueConversation(c conversation.Conversation) error {
	if q.err != nil {
		return q.err
	}
	q.snapshots = append(q.snapshots, c.Clone())
	return nil
}
func (*snapshotQueue) PendingConversations() int { return 0 }

const validSnapshot = `{"id":"c","session_id":"s","origin":"other","project":"p","content_hash":"h","source_time":"2025-01-01T00:00:00Z","messages":[{"role":"user","text":"hello"}]}`

func TestSnapshotHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, body, token string
		code              int
		queueError        bool
	}{
		{"success", validSnapshot, "secret", 200, false},
		{"omitted messages", strings.Replace(validSnapshot, `,"messages":[{"role":"user","text":"hello"}]`, "", 1), "secret", 200, false},
		{"null messages", strings.Replace(validSnapshot, `[{"role":"user","text":"hello"}]`, `null`, 1), "secret", 400, false},
		{"auth", validSnapshot, "wrong", 401, false},
		{"unknown", strings.Replace(validSnapshot, `"id":`, `"extra":1,"id":`, 1), "secret", 400, false},
		{"invalid role", strings.Replace(validSnapshot, `"user"`, `"tool"`, 1), "secret", 400, false},
		{"NUL origin isolation", strings.Replace(validSnapshot, `"origin":"other"`, `"origin":"a\u0000b"`, 1), "secret", 400, false},
		{"NUL ID isolation", strings.Replace(strings.Replace(validSnapshot, `"id":"c"`, `"id":"c\u0000a"`, 1), `"origin":"other"`, `"origin":"b"`, 1), "secret", 400, false},
		{"NUL project isolation", strings.Replace(validSnapshot, `"project":"p"`, `"project":"p\u0000x"`, 1), "secret", 400, false},
		{"invalid UTF-8 identity", strings.Replace(validSnapshot, `"session_id":"s"`, "\"session_id\":\"\xff\"", 1), "secret", 400, false},
		{"invalid UTF-8 message", strings.Replace(validSnapshot, `hello`, "\xff", 1), "secret", 400, false},
		{"unpaired high surrogate identity", strings.Replace(validSnapshot, `"session_id":"s"`, `"session_id":"\ud800"`, 1), "secret", 400, false},
		{"unpaired low surrogate identity", strings.Replace(validSnapshot, `"origin":"other"`, `"origin":"\udfff"`, 1), "secret", 400, false},
		{"unpaired high surrogate message", strings.Replace(validSnapshot, `hello`, `\ud800x`, 1), "secret", 400, false},
		{"unpaired low surrogate message", strings.Replace(validSnapshot, `hello`, `\udc00`, 1), "secret", 400, false},
		{"wrong surrogate pair", strings.Replace(validSnapshot, `hello`, `\ud800\ud800`, 1), "secret", 400, false},
		{"high surrogate followed by escaped backslash", strings.Replace(validSnapshot, `hello`, `\ud800\\udc00`, 1), "secret", 400, false},
		{"unpaired surrogate field name", strings.Replace(validSnapshot, `"id":`, `"\ud800":`, 1), "secret", 400, false},
		{"valid surrogate pair", strings.Replace(validSnapshot, `hello`, `\ud83d\ude00`, 1), "secret", 200, false},
		{"literal surrogate escape", strings.Replace(validSnapshot, `hello`, `\\ud800`, 1), "secret", 200, false},
		{"escaped quote and surrogate pair", strings.Replace(validSnapshot, `hello`, `\"\ud83d\ude00`, 1), "secret", 200, false},
		{"trailing", validSnapshot + ` {}`, "secret", 400, false}, {"null", `null`, "secret", 400, false},
		{"duplicate", strings.Replace(validSnapshot, `"id":`, `"id":"another","id":`, 1), "secret", 400, false},
		{"case mismatch", strings.Replace(validSnapshot, `"id":`, `"ID":`, 1), "secret", 400, false},
		{"null field", strings.Replace(validSnapshot, `"project":"p"`, `"project":null`, 1), "secret", 400, false},
		{"oversize", `{"id":"` + strings.Repeat("x", 16<<20) + `"}`, "secret", 413, false},
		{"normalized oversize", strings.Replace(validSnapshot, `"hello"`, `"`+strings.Repeat("x", conversation.MaxSnapshotBytes)+`"`, 1), "secret", 400, false},
		{"many invalid messages", strings.Replace(validSnapshot, `[{"role":"user","text":"hello"}]`, `[`+strings.Repeat(`{},`, 100000)+`{}]`, 1), "secret", 400, false},
		{"invalid timestamp", strings.Replace(validSnapshot, `"text":"hello"`, `"text":"hello","timestamp":"invalid"`, 1), "secret", 400, false},
		{"queue full", validSnapshot, "secret", 503, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &snapshotMemory{}
			q := &snapshotQueue{}
			if tc.queueError {
				q.err = errors.New("queue full")
			}
			h := New("secret", Dependencies{Memory: m, Conversations: q, Capture: transcript.NewCapture(nil)})
			r := httptest.NewRequest(http.MethodPost, "/digest/snapshot", strings.NewReader(tc.body))
			r.Header.Set("Authorization", "Bearer "+tc.token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.code {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if tc.code == 200 {
				if len(q.snapshots) != 1 || len(m.resets) != 1 || m.resets[0] != (knowledge.SessionKey{ID: "s", Provider: "other"}) {
					t.Fatalf("queue=%v resets=%v", q.snapshots, m.resets)
				}
			} else if !tc.queueError && (len(m.resets) != 0 || len(q.snapshots) != 0) {
				t.Fatalf("rejected request reset context or enqueued: resets=%v snapshots=%v", m.resets, q.snapshots)
			}
		})
	}
}
