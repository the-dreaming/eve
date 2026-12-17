package transcript

import (
	"fmt"
	"strings"
)

func DecodeCodex(line []byte) (MessageRecord, error) {
	return decodeMessageLine(line, "codex", codexMessage, stripCodexContext)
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
			return role, record.payload["content"], nil
		case "system", "developer", "tool":
		default:
			return "", nil, fmt.Errorf("invalid codex message role %q", role)
		}
	case "event_msg":
		switch record.payload["type"] {
		case "user_message":
			return "user", record.payload["message"], nil
		case "agent_message":
			return "assistant", record.payload["message"], nil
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
