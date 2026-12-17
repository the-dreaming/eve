package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"eve/internal/agent"
	"eve/internal/api"
)

type Profile struct {
	Source, ConfigPath, EventField string
	DefaultOperation               agent.Operation
	Bindings                       []Binding
}

type Adapter struct {
	source, configPath, eventField string
	defaultOperation               agent.Operation
	bindings                       []Binding
}

func NewAdapter(profile Profile) *Adapter {
	return &Adapter{
		source: profile.Source, configPath: profile.ConfigPath, eventField: profile.EventField,
		defaultOperation: profile.DefaultOperation, bindings: slices.Clone(profile.Bindings),
	}
}

type httpDoer interface {
	Do(*http.Request) (*http.Response, error)
}

func (adapter *Adapter) Run(action, dataDirectory, listenAddress string, input io.Reader, output io.Writer) {
	adapter.run(action, dataDirectory, listenAddress, input, output, nil)
}

func (adapter *Adapter) run(action, dataDirectory, listenAddress string, input io.Reader, output io.Writer, client httpDoer) {
	payload, event, err := adapter.decode(input)
	if err != nil {
		return
	}
	binding, found := adapter.selectBinding(action, event)
	if !found {
		return
	}
	route, supported := routes[binding.Operation]
	if !supported {
		return
	}
	token, _ := os.ReadFile(filepath.Join(dataDirectory, "token"))
	request, err := newRequest(listenAddress, route.endpoint, string(token), payload)
	if err != nil {
		return
	}
	if client == nil {
		// Leave time for the hook process to exit before the host deadline.
		client = &http.Client{Timeout: binding.RequestTimeout}
	}
	response, err := client.Do(request)
	if err != nil {
		if binding.Operation == agent.Digest {
			fmt.Fprintf(os.Stderr, "eve hook digest: request failed (%v); digest may not have been queued\n", err)
		}
		return
	}
	defer response.Body.Close()
	writeResponse(output, binding, route, response)
}

func (adapter *Adapter) decode(input io.Reader) (api.HookPayload, string, error) {
	var payload api.HookPayload
	inputBytes, err := io.ReadAll(io.LimitReader(input, 4<<20))
	if err != nil {
		return payload, "", err
	}
	if err := json.Unmarshal(inputBytes, &payload); err != nil {
		return payload, "", err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(inputBytes, &fields); err != nil {
		return payload, "", err
	}
	var event string
	if field, exists := fields[adapter.eventField]; exists {
		if err := json.Unmarshal(field, &event); err != nil {
			return payload, "", err
		}
	}
	payload.Source = adapter.source
	return payload, event, nil
}

func newRequest(address, endpoint, token string, payload api.HookPayload) (*http.Request, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequest(http.MethodPost, "http://"+address+endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func writeResponse(output io.Writer, binding Binding, route operationRoute, response *http.Response) {
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		fmt.Fprintf(os.Stderr, "eve hook %s: service returned %s: %s\n", binding.Operation, response.Status, strings.TrimSpace(string(body)))
		return
	}
	if !route.writesContext {
		return
	}
	var result api.RecallResponse
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result) == nil {
		_ = writeContextOutput(output, binding.Event, result.Context)
	}
}

func writeContextOutput(writer io.Writer, eventName, contextText string) error {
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
