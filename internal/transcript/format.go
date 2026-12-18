package transcript

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"eve/internal/conversation"
)

func decodeMessageLine(line []byte, origin string, parse func(record) (string, any, error), cleanUserText func(string) string) (MessageRecord, error) {
	record, err := decodeRecordLine(line)
	if err != nil {
		return MessageRecord{}, err
	}
	return normalizeMessageRecord(record, origin, parse, cleanUserText)
}

func decodeRecordLine(line []byte) (record, error) {
	var row map[string]any
	if err := json.Unmarshal(line, &row); err != nil {
		return record{}, fmt.Errorf("invalid transcript JSON: %w", err)
	}
	return decodeRecord(row), nil
}

func normalizeMessageRecord(record record, origin string, parse func(record) (string, any, error), cleanUserText func(string) string) (MessageRecord, error) {
	role, content, err := parse(record)
	if err != nil || (role != "user" && role != "assistant") {
		return MessageRecord{}, err
	}
	text, err := textContent(content)
	if err != nil {
		return MessageRecord{}, fmt.Errorf("invalid %s message content: %w", origin, err)
	}
	if role == "user" {
		text = cleanUserText(text)
	}
	at, newest := record.timestamps()
	return MessageRecord{
		Message:    conversation.Message{Role: role, Text: strings.TrimSpace(text), Timestamp: at},
		SourceTime: newest,
	}, nil
}

type record struct {
	fields, message, payload map[string]any
	kind                     string
}

func decodeRecord(fields map[string]any) record {
	kind, _ := fields["type"].(string)
	message, _ := fields["message"].(map[string]any)
	payload, _ := fields["payload"].(map[string]any)
	return record{fields: fields, message: message, payload: payload, kind: kind}
}

func (record record) timestamps() (first, newest time.Time) {
	for _, fields := range []map[string]any{record.fields, record.message, record.payload} {
		for _, key := range []string{"timestamp", "created_at", "time"} {
			if at, ok := timestamp(fields[key]); ok {
				if first.IsZero() {
					first = at
				}
				if at.After(newest) {
					newest = at
				}
			}
		}
	}
	return first, newest
}

func textContent(v any) (string, error) {
	if s, ok := v.(string); ok {
		return s, nil
	}
	blocks, ok := v.([]any)
	if !ok || len(blocks) == 0 {
		return "", fmt.Errorf("expected nonempty content blocks or text")
	}
	var parts []string
	for _, raw := range blocks {
		block, ok := raw.(map[string]any)
		if !ok {
			return "", fmt.Errorf("invalid content block")
		}
		kind, _ := block["type"].(string)
		switch kind {
		case "text", "input_text", "output_text":
			s, ok := block["text"].(string)
			if !ok {
				return "", fmt.Errorf("invalid %s block text", kind)
			}
			parts = append(parts, s)
		case "tool_use", "tool_result", "server_tool_use", "web_search_tool_result", "web_fetch_tool_result", "code_execution_tool_result", "bash_code_execution_tool_result", "text_editor_code_execution_tool_result", "mcp_tool_use", "mcp_tool_result", "tool_search_tool_result", "container_upload", "document", "search_result", "thinking", "redacted_thinking", "image", "input_image", "refusal":
		default:
			return "", fmt.Errorf("unsupported content block type %q", kind)
		}
	}
	return strings.Join(parts, "\n"), nil
}
