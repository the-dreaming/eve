package transcript

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"time"

	"eve/internal/conversation"
)

const maxTranscriptLineBytes = 8 << 20
const maxTranscriptBytes = 128 << 20

type LineDecoder func([]byte) (MessageRecord, error)

type MessageRecord struct {
	Message          conversation.Message
	SourceTime       time.Time
	legacyCodexEvent string
}

func ReadJSONLines(ctx context.Context, request CaptureRequest, decode LineDecoder) (conversation.Conversation, error) {
	if err := ctx.Err(); err != nil {
		return conversation.Conversation{}, err
	}
	file, err := openCaptureFile(request.Path)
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
	return parseTranscript(&captureReader{ctx: ctx, reader: file}, request, info.ModTime(), decode)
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

func parseTranscript(reader io.Reader, request CaptureRequest, fallback time.Time, decode LineDecoder) (conversation.Conversation, error) {
	hash := sha256.New()
	c := conversation.Conversation{SessionID: request.SessionID, Origin: request.Origin, Project: request.Project}
	scanner := bufio.NewScanner(io.TeeReader(reader, hash))
	scanner.Buffer(make([]byte, 64*1024), maxTranscriptLineBytes)
	snapshotBytes := 0
	recognized := false
	legacyEvents := make(map[string]bool)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		record, err := decode(line)
		if err != nil {
			return conversation.Conversation{}, err
		}
		if kind := record.legacyCodexEvent; kind != "" && !legacyEvents[kind] {
			legacyEvents[kind] = true
			log.Printf("codex transcript: ignored legacy event_msg.%s (unsupported conversational format)", kind)
		}
		message := record.Message
		if message.Role != "user" && message.Role != "assistant" {
			continue
		}
		if request.Origin != "codex" {
			recognized = true
		}
		if message.Text == "" {
			continue
		}
		recognized = true
		if record.SourceTime.After(c.SourceTime) {
			c.SourceTime = record.SourceTime
		}
		snapshotBytes += len(message.Text) + len(message.Role) + 64
		if snapshotBytes > conversation.MaxSnapshotBytes {
			return conversation.Conversation{}, fmt.Errorf("normalized snapshot exceeds %d bytes", conversation.MaxSnapshotBytes)
		}
		c.Messages = append(c.Messages, message)
	}
	if err := scanner.Err(); err != nil {
		return conversation.Conversation{}, err
	}
	if !recognized {
		if len(legacyEvents) > 0 {
			return conversation.Conversation{}, fmt.Errorf("unsupported codex transcript format: legacy event_msg messages without valid response_item messages")
		}
		return conversation.Conversation{}, fmt.Errorf("unrecognized %s transcript format", request.Origin)
	}
	c.ContentHash = hex.EncodeToString(hash.Sum(nil))
	if c.SessionID == "" {
		c.SessionID = c.ContentHash
	}
	identity := sha256.Sum256([]byte(request.Origin + "\x00" + c.SessionID))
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
