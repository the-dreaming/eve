package conversation

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxSnapshotBytes = 8 << 20

// Conversation is a snapshot independent of the originating client and its files.
type Conversation struct {
	ID          string    `json:"id"`
	SessionID   string    `json:"session_id"`
	Origin      string    `json:"origin"`
	Project     string    `json:"project"`
	ContentHash string    `json:"content_hash"`
	SourceTime  time.Time `json:"source_time"`
	Messages    []Message `json:"messages"`
}

type Message struct {
	Role      string    `json:"role"`
	Text      string    `json:"text"`
	Timestamp time.Time `json:"timestamp,omitempty"`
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

func (captured Conversation) ValidateStrings() error {
	for _, value := range []string{captured.ID, captured.SessionID, captured.Origin, captured.Project, captured.ContentHash} {
		if !utf8.ValidString(value) {
			return errors.New("invalid UTF-8 in conversation")
		}
	}
	for _, message := range captured.Messages {
		if !utf8.ValidString(message.Role) || !utf8.ValidString(message.Text) {
			return errors.New("invalid UTF-8 in conversation")
		}
	}
	return nil
}

func (captured Conversation) Validate() error {
	if err := captured.ValidateStrings(); err != nil {
		return err
	}
	for _, value := range []string{captured.ID, captured.SessionID, captured.Origin, captured.Project, captured.ContentHash} {
		if strings.ContainsRune(value, '\x00') {
			return errors.New("NUL in conversation identity")
		}
	}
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
