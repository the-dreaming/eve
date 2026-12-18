package hook

import (
	"context"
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
	"eve/internal/eveclient"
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
	token, _ := os.ReadFile(filepath.Join(dataDirectory, "token"))
	if client == nil {
		client = &http.Client{Timeout: binding.RequestTimeout}
	}
	eve := eveclient.Client{Address: listenAddress, Token: string(token), HTTP: client}
	request := eveclient.Request{Source: payload.Source, SessionID: payload.SessionID, Project: payload.Project, CWD: payload.CWD, Prompt: payload.Prompt, TranscriptPath: payload.Transcript}
	var text string
	switch binding.Operation {
	case agent.Bootstrap:
		text, err = eve.Bootstrap(context.Background(), request)
	case agent.Recall:
		text, err = eve.Recall(context.Background(), request)
	case agent.Reset:
		err = eve.Reset(context.Background(), request)
	case agent.Digest:
		err = eve.Digest(context.Background(), request)
	default:
		return
	}
	if err != nil {
		if binding.Operation == agent.Digest {
			fmt.Fprintf(os.Stderr, "eve hook digest: request failed (%v); digest may not have been queued\n", err)
		} else {
			fmt.Fprintf(os.Stderr, "eve hook %s: %v\n", binding.Operation, err)
		}
		return
	}
	_ = writeContextOutput(output, binding.Event, text)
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
