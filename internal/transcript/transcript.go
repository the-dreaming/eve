package transcript

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"eve/internal/conversation"
	"fmt"
	"io"
	"strings"
	"time"
)

const maxTranscriptLineBytes = 8 << 20
const maxTranscriptBytes = 128 << 20

// ReadTranscript captures a provider transcript before it is queued.
func ReadTranscript(path, origin, sessionID, project string) (conversation.Conversation, error) {
	return ReadTranscriptContext(context.Background(), path, origin, sessionID, project)
}

func ReadTranscriptContext(ctx context.Context, path, origin, sessionID, project string) (conversation.Conversation, error) {
	if err := ctx.Err(); err != nil {
		return conversation.Conversation{}, err
	}
	file, err := openCaptureFile(path)
	if err != nil {
		return conversation.Conversation{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return conversation.Conversation{}, err
	}
	if !info.Mode().IsRegular() {
		return conversation.Conversation{}, fmt.Errorf("transcript is not a regular file")
	}
	if info.Size() > maxTranscriptBytes {
		return conversation.Conversation{}, fmt.Errorf("transcript exceeds size limit")
	}
	return parseTranscript(&captureReader{ctx: ctx, reader: file}, origin, sessionID, project, info.ModTime())
}

type captureReader struct {
	ctx    context.Context
	reader io.Reader
	read   int64
}

func (r *captureReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.read > maxTranscriptBytes {
		return 0, fmt.Errorf("transcript exceeds size limit")
	}
	if int64(len(p)) > maxTranscriptBytes+1-r.read {
		p = p[:maxTranscriptBytes+1-r.read]
	}
	n, err := r.reader.Read(p)
	r.read += int64(n)
	if r.read > maxTranscriptBytes {
		return n, fmt.Errorf("transcript exceeds size limit")
	}
	return n, err
}

func ParseTranscript(data []byte, origin, sessionID, project string, fallback time.Time) (conversation.Conversation, error) {
	return parseTranscript(bytes.NewReader(data), origin, sessionID, project, fallback)
}

func parseTranscript(reader io.Reader, origin, sessionID, project string, fallback time.Time) (conversation.Conversation, error) {
	if origin != "codex" && origin != "claude" {
		return conversation.Conversation{}, fmt.Errorf("unsupported transcript origin %q", origin)
	}
	hash := sha256.New()
	c := conversation.Conversation{SessionID: sessionID, Origin: origin, Project: project}
	scanner := bufio.NewScanner(io.TeeReader(reader, hash))
	scanner.Buffer(make([]byte, 64*1024), maxTranscriptLineBytes)
	snapshotBytes := 0
	recognized := false
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal(line, &row); err != nil {
			return conversation.Conversation{}, fmt.Errorf("invalid transcript JSON: %w", err)
		}
		kind, _ := row["type"].(string)
		var role string
		var content any
		message, _ := row["message"].(map[string]any)
		payload, _ := row["payload"].(map[string]any)
		if origin == "claude" && (kind == "user" || kind == "assistant") {
			role = kind
			content = message["content"]
		}
		if origin == "codex" && kind == "response_item" {
			if payload["type"] == "message" {
				role, _ = payload["role"].(string)
				switch role {
				case "user", "assistant":
					content = payload["content"]
				case "system", "developer", "tool":
				default:
					return conversation.Conversation{}, fmt.Errorf("invalid codex message role %q", role)
				}
			}
		}
		if origin == "codex" && kind == "event_msg" {
			switch payload["type"] {
			case "user_message":
				role = "user"
				content = payload["message"]
			case "agent_message":
				role = "assistant"
				content = payload["message"]
			}
		}
		if role != "user" && role != "assistant" {
			continue
		}
		text, err := textContent(content)
		if err != nil {
			return conversation.Conversation{}, fmt.Errorf("invalid %s message content: %w", origin, err)
		}
		recognized = true
		if role == "user" {
			if origin == "codex" {
				text, err = stripCodexContext(text)
			} else {
				text, err = stripInjectedBlocks(text, origin, []string{"system-reminder"})
			}
			if err != nil {
				return conversation.Conversation{}, err
			}
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		var at time.Time
		for _, container := range []map[string]any{row, message, payload} {
			for _, key := range []string{"timestamp", "created_at", "time"} {
				if t, ok := timestamp(container[key]); ok {
					if at.IsZero() {
						at = t
					}
					if t.After(c.SourceTime) {
						c.SourceTime = t
					}
				}
			}
		}
		snapshotBytes += len(text) + len(role) + 64
		if snapshotBytes > conversation.MaxSnapshotBytes {
			return conversation.Conversation{}, fmt.Errorf("normalized snapshot exceeds %d bytes", conversation.MaxSnapshotBytes)
		}
		c.Messages = append(c.Messages, conversation.Message{Role: role, Text: text, Timestamp: at})
	}
	if err := scanner.Err(); err != nil {
		return conversation.Conversation{}, err
	}
	if !recognized {
		return conversation.Conversation{}, fmt.Errorf("unrecognized %s transcript format", origin)
	}
	c.ContentHash = hex.EncodeToString(hash.Sum(nil))
	if c.SessionID == "" {
		c.SessionID = c.ContentHash
	}
	identity := sha256.Sum256([]byte(origin + "\x00" + c.SessionID))
	c.ID = hex.EncodeToString(identity[:])
	if c.SourceTime.IsZero() {
		c.SourceTime = fallback
	}
	c.SourceTime = c.SourceTime.UTC()
	return c, nil
}

func stripCodexContext(text string) (string, error) {
	return stripInjectedBlocks(text, "codex", []string{"environment_context", "user_instructions", "developer_instructions", "instructions", "INSTRUCTIONS", "collaboration_mode", "personality", "permissions_instructions", "app-context", "system-reminder"})
}

// Only leading, complete wrappers are recognizable. A literal message with the
// same standalone prefix is indistinguishable from runtime context and is removed.
func stripInjectedBlocks(text, origin string, tags []string) (string, error) {
	for {
		candidate := strings.TrimLeft(text, " \t\r\n")
		heading := false
		if origin == "codex" && strings.HasPrefix(candidate, "# AGENTS.md instructions for ") {
			if newline := strings.IndexByte(candidate, '\n'); newline >= 0 {
				candidate = strings.TrimLeft(candidate[newline+1:], " \t\r\n")
				heading = true
			}
		}
		removed := false
		for _, tag := range tags {
			if heading && tag != "INSTRUCTIONS" || !heading && tag == "INSTRUCTIONS" {
				continue
			}
			open, close := "<"+tag+">", "</"+tag+">"
			if !strings.HasPrefix(candidate, open) {
				continue
			}
			end := strings.Index(candidate[len(open):], close)
			if end < 0 {
				break
			}
			// Nested wrappers are ambiguous; preserve them rather than remove a partial block.
			if strings.Contains(candidate[len(open):len(open)+end], open) {
				return text, nil
			}
			rest := candidate[len(open)+end+len(close):]
			if rest != "" && !strings.HasPrefix(rest, "\n") && !strings.HasPrefix(rest, "\r\n") {
				break
			}
			text = rest
			removed = true
			break
		}
		if !removed {
			return text, nil
		}
	}
}

func timestamp(v any) (time.Time, bool) {
	switch value := v.(type) {
	case string:
		t, err := time.Parse(time.RFC3339Nano, value)
		return t, err == nil
	case float64:
		sec := int64(value)
		ns := int64((value - float64(sec)) * float64(time.Second))
		if sec > 1_000_000_000_000 {
			sec, ns = sec/1000, sec%1000*int64(time.Millisecond)
		}
		if sec > 0 {
			return time.Unix(sec, ns), true
		}
	}
	return time.Time{}, false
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
