package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"eve/internal/api"
)

func Run(action, source, dataDirectory, listenAddress string, input io.Reader, output io.Writer) {
	// Leave time for the hook process to exit before the host deadline.
	timeout := selectEvent(action, "", "").requestTimeout
	run(action, source, dataDirectory, listenAddress, input, output, &http.Client{Timeout: timeout})
}

type httpDoer interface {
	Do(*http.Request) (*http.Response, error)
}

type hookInput struct {
	api.HookPayload
	ClaudeEvent string `json:"hook_event_name"`
	CodexEvent  string `json:"event"`
}

func run(action, source, dataDirectory, listenAddress string, input io.Reader, output io.Writer, client httpDoer) {
	inputBytes, err := io.ReadAll(io.LimitReader(input, 4<<20))
	if err != nil {
		return
	}
	var invocation hookInput
	if json.Unmarshal(inputBytes, &invocation) != nil {
		return
	}
	invocation.Source = source
	event := selectEvent(action, invocation.ClaudeEvent, invocation.CodexEvent)
	token, _ := os.ReadFile(filepath.Join(dataDirectory, "token"))
	request, err := newRequest(listenAddress, event, string(token), invocation.HookPayload)
	if err != nil {
		return
	}
	response, err := client.Do(request)
	if err != nil {
		if event == sessionEnd {
			fmt.Fprintf(os.Stderr, "eve hook digest: request failed (%v); digest may not have been queued\n", err)
		}
		return
	}
	defer response.Body.Close()
	writeResponse(output, action, event, response)
}

func newRequest(address string, event hookEvent, token string, payload api.HookPayload) (*http.Request, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequest(http.MethodPost, "http://"+address+event.endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func writeResponse(output io.Writer, action string, event hookEvent, response *http.Response) {
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		fmt.Fprintf(os.Stderr, "eve hook %s: service returned %s: %s\n", action, response.Status, strings.TrimSpace(string(body)))
		return
	}
	if !event.writesContext {
		return
	}
	var result api.RecallResponse
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result) == nil {
		_ = WriteContextOutput(output, event.name, result.Context)
	}
}

func WritePromptOutput(writer io.Writer, contextText string) error {
	return WriteContextOutput(writer, promptSubmit.name, contextText)
}

func WriteContextOutput(writer io.Writer, eventName, contextText string) error {
	if strings.TrimSpace(contextText) == "" {
		return nil
	}
	return json.NewEncoder(writer).Encode(map[string]any{
		"hookSpecificOutput": map[string]string{
			"hookEventName":     eventName,
			"additionalContext": contextText,
		},
	})
}
