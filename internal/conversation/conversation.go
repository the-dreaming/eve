package conversation

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const MaxSnapshotBytes = 8 << 20

// Conversation is a snapshot independent of the originating client and its files.
type Conversation struct {
	ID          string
	SessionID   string
	Origin      string
	Project     string
	ContentHash string
	SourceTime  time.Time
	Messages    []Message
}

type Message struct {
	Role      string
	Text      string
	Timestamp time.Time
}

func (c Conversation) CanonicalContent() string {
	type canonicalMessage struct {
		Role      string
		Text      string
		Timestamp *time.Time `json:",omitempty"`
	}
	var messages []canonicalMessage
	if c.Messages != nil {
		messages = make([]canonicalMessage, 0, len(c.Messages))
	}
	for _, message := range c.Messages {
		entry := canonicalMessage{Role: message.Role, Text: message.Text}
		if !message.Timestamp.IsZero() {
			entry.Timestamp = &message.Timestamp
		}
		messages = append(messages, entry)
	}
	data, _ := json.Marshal(messages)
	return string(data)
}

func (c Conversation) Spine() string {
	parts := make([]string, 0, len(c.Messages))
	for _, message := range c.Messages {
		parts = append(parts, strings.ToUpper(message.Role)+": "+message.Text)
	}
	return strings.Join(parts, "\n\n")
}

func (captured Conversation) Validate() error {
	if captured.ID == "" || captured.SessionID == "" || captured.Origin == "" || captured.ContentHash == "" {
		return errors.New("conversation identity, origin and content hash are required")
	}
	if captured.SourceTime.IsZero() {
		return errors.New("conversation source time is required")
	}
	size := len(captured.ID) + len(captured.SessionID) + len(captured.Origin) + len(captured.Project) + len(captured.ContentHash)
	if size > MaxSnapshotBytes {
		return errors.New("conversation snapshot exceeds size limit")
	}
	for _, message := range captured.Messages {
		size += len(message.Role) + len(message.Text) + 64
		if size > MaxSnapshotBytes {
			return errors.New("conversation snapshot exceeds size limit")
		}
		if message.Role != "user" && message.Role != "assistant" {
			return errors.New("invalid conversation role")
		}
	}
	return nil
}

func (captured Conversation) Clone() Conversation {
	captured.ID = strings.Clone(captured.ID)
	captured.SessionID = strings.Clone(captured.SessionID)
	captured.Origin = strings.Clone(captured.Origin)
	captured.Project = strings.Clone(captured.Project)
	captured.ContentHash = strings.Clone(captured.ContentHash)
	captured.Messages = append([]Message(nil), captured.Messages...)
	for i := range captured.Messages {
		captured.Messages[i].Role = strings.Clone(captured.Messages[i].Role)
		captured.Messages[i].Text = strings.Clone(captured.Messages[i].Text)
	}
	return captured
}
