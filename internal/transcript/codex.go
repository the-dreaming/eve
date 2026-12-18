package transcript

import (
	"fmt"
	"log"
	"strings"
)

func DecodeCodex(line []byte) (MessageRecord, error) {
	record, err := decodeRecordLine(line)
	if err != nil {
		return MessageRecord{}, err
	}
	if record.kind == "event_msg" {
		kind, _ := record.payload["type"].(string)
		switch kind {
		case "user_message", "agent_message":
			return MessageRecord{notice: &captureNotice{
				key: kind,
				report: func() {
					log.Printf("codex transcript: ignored legacy event_msg.%s (unsupported conversational format)", kind)
				},
				unrecognized: fmt.Errorf("unsupported codex transcript format: legacy event_msg messages without valid response_item messages"),
			}}, nil
		}
	}
	message, err := normalizeMessageRecord(record, "codex", codexMessage, stripCodexContext)
	if message.Message.Text == "" {
		return MessageRecord{}, err
	}
	return message, err
}

func codexMessage(record record) (string, any, error) {
	switch record.kind {
	case "response_item":
		if record.payload["type"] != "message" {
			break
		}
		role, _ := record.payload["role"].(string)
		switch role {
		case "user", "assistant":
			content := record.payload["content"]
			if _, ok := content.(string); ok {
				return "", nil, nil
			}
			return role, content, nil
		case "system", "developer", "tool":
		default:
			return "", nil, fmt.Errorf("invalid codex message role %q", role)
		}
	}
	return "", nil, nil
}

func stripCodexContext(text string) string {
	return stripLeadingContext(text, unwrapCodexContext)
}

func unwrapCodexContext(text string) (string, bool) {
	if strings.HasPrefix(text, "# AGENTS.md instructions for ") {
		if _, body, found := strings.Cut(text, "\n"); found {
			return unwrapContextBlock(strings.TrimLeft(body, " \t\r\n"), "INSTRUCTIONS")
		}
	}
	return unwrapContextBlock(text, "environment_context", "user_instructions", "developer_instructions", "instructions",
		"collaboration_mode", "personality", "permissions_instructions", "app-context", "system-reminder")
}
