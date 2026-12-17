package transcript

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"eve/internal/conversation"
)

const maxTranscriptLineBytes = 8 << 20
const maxTranscriptBytes = 128 << 20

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
	format, err := lookupFormat(origin)
	if err != nil {
		return conversation.Conversation{}, err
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
		record := decodeRecord(row)
		role, content, err := format.message(record)
		if err != nil {
			return conversation.Conversation{}, err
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
			text = format.cleanUserText(text)
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		at, newest := record.timestamps()
		if newest.After(c.SourceTime) {
			c.SourceTime = newest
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
