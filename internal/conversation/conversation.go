package conversation

import (
	"encoding/json"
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

// CanonicalContent preserves message boundaries, roles and available timestamps for source versioning.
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
