package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eve/internal/agent"
)

type recordingHTTPClient struct {
	payload       map[string]any
	authorization string
	path          string
	response      string
}

func (client *recordingHTTPClient) Do(request *http.Request) (*http.Response, error) {
	client.authorization = request.Header.Get("Authorization")
	client.path = request.URL.Path
	client.payload = make(map[string]any)
	if err := json.NewDecoder(request.Body).Decode(&client.payload); err != nil {
		return nil, err
	}
	response := client.response
	if response == "" {
		response = `{}`
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response))}, nil
}

func TestWritePromptHookOutputUsesCodexJSONEnvelope(t *testing.T) {
	context := "[1] Retrieved knowledge\nDetails"
	var output bytes.Buffer
	if err := writeContextOutput(&output, "UserPromptSubmit", context); err != nil {
		t.Fatal(err)
	}

	var envelope struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(output.Bytes(), &envelope); err != nil {
		t.Fatalf("hook output is not valid JSON: %v; output=%q", err, output.String())
	}
	if envelope.HookSpecificOutput.HookEventName != "UserPromptSubmit" {
		t.Fatalf("hookEventName = %q", envelope.HookSpecificOutput.HookEventName)
	}
	if envelope.HookSpecificOutput.AdditionalContext != context {
		t.Fatalf("additionalContext = %q, want %q", envelope.HookSpecificOutput.AdditionalContext, context)
	}
}

func TestRunAddsExplicitProviderSource(t *testing.T) {
	dataDirectory := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDirectory, "token"), []byte("secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	client := &recordingHTTPClient{}
	input := strings.NewReader(`{"session_id":"s1","transcript_path":"/tmp/session.jsonl"}`)
	testAdapter("claude", "", "hook_event_name").run("digest", dataDirectory, "127.0.0.1:37841", input, &bytes.Buffer{}, client)
	if client.authorization != "Bearer secret" {
		t.Fatalf("authorization = %q", client.authorization)
	}
	if client.payload["source"] != "claude" || client.payload["session_id"] != "s1" {
		t.Fatalf("received payload = %#v", client.payload)
	}
}

func TestRunWritesSessionStartContext(t *testing.T) {
	dataDirectory := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDirectory, "token"), []byte("secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	client := &recordingHTTPClient{response: `{"context":"project context"}`}
	var output bytes.Buffer
	testAdapter("codex", "", "event").run("bootstrap", dataDirectory, "127.0.0.1:37841", strings.NewReader(`{"session_id":"s1","cwd":"/workspace/eve"}`), &output, client)
	if client.path != "/bootstrap" {
		t.Fatalf("request path = %q", client.path)
	}
	var envelope struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(output.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.HookSpecificOutput.HookEventName != "SessionStart" || envelope.HookSpecificOutput.AdditionalContext != "project context" {
		t.Fatalf("bootstrap output = %#v", envelope)
	}
}

func TestRunResetsContextBeforeCompaction(t *testing.T) {
	dataDirectory := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDirectory, "token"), []byte("secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	client := &recordingHTTPClient{response: `{"reset":true}`}
	var output bytes.Buffer
	testAdapter("codex", "", "event").run("reset", dataDirectory, "127.0.0.1:37841", strings.NewReader(`{"session_id":"s1"}`), &output, client)
	if client.path != "/context/reset" {
		t.Fatalf("request path = %q", client.path)
	}
	if output.Len() != 0 {
		t.Fatalf("reset hook output = %q", output.String())
	}
}

func TestWritePromptHookOutputIsSilentWithoutContext(t *testing.T) {
	var output bytes.Buffer
	if err := writeContextOutput(&output, "UserPromptSubmit", "  \n"); err != nil {
		t.Fatal(err)
	}
	if output.Len() != 0 {
		t.Fatalf("empty context produced output %q", output.String())
	}
}

type failingHTTPClient struct{ err error }

func (c failingHTTPClient) Do(*http.Request) (*http.Response, error) { return nil, c.err }

func TestDigestReportsTransportFailures(t *testing.T) {
	for _, failure := range []error{context.DeadlineExceeded, errors.New("connection refused")} {
		t.Run(failure.Error(), func(t *testing.T) {
			previous := os.Stderr
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			os.Stderr = w
			testAdapter("claude", "", "hook_event_name").run("digest", t.TempDir(), "localhost:1", strings.NewReader(`{"session_id":"s"}`), &bytes.Buffer{}, failingHTTPClient{failure})
			w.Close()
			os.Stderr = previous
			data, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "digest may not have been queued") || !strings.Contains(string(data), failure.Error()) {
				t.Fatalf("stderr=%q", data)
			}
		})
	}
}

func TestRunUsesHostEventWhenActionIsAbsent(t *testing.T) {
	for _, test := range []struct {
		name, eventField, input, endpoint string
	}{
		{name: "Codex", eventField: "event", input: `{"event":"SessionStart","session_id":"s1"}`, endpoint: "/bootstrap"},
		{name: "Claude", eventField: "hook_event_name", input: `{"hook_event_name":"PreCompact","session_id":"s1"}`, endpoint: "/context/reset"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &recordingHTTPClient{}
			testAdapter(strings.ToLower(test.name), "", test.eventField).run("", t.TempDir(), "127.0.0.1:37841", strings.NewReader(test.input), io.Discard, client)
			if client.path != test.endpoint || client.payload["session_id"] != "s1" {
				t.Fatalf("path = %q, payload = %#v", client.path, client.payload)
			}
			if _, exists := client.payload["event"]; exists {
				t.Fatalf("Codex event passed to daemon: %#v", client.payload)
			}
			if _, exists := client.payload["hook_event_name"]; exists {
				t.Fatalf("Claude event passed to daemon: %#v", client.payload)
			}
		})
	}
}

func TestAdapterMapsItsOwnHostEventAndResponse(t *testing.T) {
	adapter := NewAdapter(Profile{
		Source: "test-client", EventField: "custom-event",
		Bindings: []Binding{{Event: "BeforeInput", Operation: agent.Recall}},
	})
	client := &recordingHTTPClient{response: `{"context":"memory"}`}
	var output bytes.Buffer
	adapter.run("", t.TempDir(), "127.0.0.1:37841", strings.NewReader(`{"custom-event":"BeforeInput","prompt":"hello"}`), &output, client)
	if client.path != "/recall" || client.payload["source"] != "test-client" ||
		!strings.Contains(output.String(), `"hookEventName":"BeforeInput"`) || !strings.Contains(output.String(), `"additionalContext":"memory"`) {
		t.Fatalf("request = %#v, output = %s", client, output.String())
	}
	client.path = ""
	adapter.run("digest", t.TempDir(), "127.0.0.1:37841", strings.NewReader(`{}`), io.Discard, client)
	if client.path != "" {
		t.Fatalf("undeclared operation called %s", client.path)
	}
}
