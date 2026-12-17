package transcript

import "fmt"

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
