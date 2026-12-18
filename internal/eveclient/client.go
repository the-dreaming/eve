// Package eveclient provides provider-neutral operations against Eve's local HTTP service.
package eveclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"eve/internal/api"
	"eve/internal/conversation"
)

type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

type Client struct {
	Address, Token string
	HTTP           Doer
}

type Request struct{ Source, SessionID, Project, CWD, Prompt, TranscriptPath string }

func (r Request) payload() api.HookPayload {
	return api.HookPayload{Source: r.Source, SessionID: r.SessionID, Project: r.Project, CWD: r.CWD, Prompt: r.Prompt, Transcript: r.TranscriptPath}
}

func (c Client) post(ctx context.Context, path string, input, output any) error {
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+c.Address+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.Token))
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return fmt.Errorf("service returned %s: %s", res.Status, strings.TrimSpace(string(body)))
	}
	if output != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(output)
	}
	return nil
}
func (c Client) Bootstrap(ctx context.Context, r Request) (string, error) {
	var out api.RecallResponse
	err := c.post(ctx, "/bootstrap", r.payload(), &out)
	return out.Context, err
}
func (c Client) Recall(ctx context.Context, r Request) (string, error) {
	var out api.RecallResponse
	err := c.post(ctx, "/recall", r.payload(), &out)
	return out.Context, err
}
func (c Client) Reset(ctx context.Context, r Request) error {
	return c.post(ctx, "/context/reset", r.payload(), nil)
}
func (c Client) Digest(ctx context.Context, r Request) error {
	return c.post(ctx, "/digest", r.payload(), nil)
}
func (c Client) SubmitSnapshot(ctx context.Context, snapshot conversation.Conversation) error {
	if err := snapshot.ValidateStrings(); err != nil {
		return err
	}
	if snapshot.Messages == nil {
		snapshot.Messages = []conversation.Message{}
	}
	return c.post(ctx, "/digest/snapshot", snapshot, nil)
}
