package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
	"unicode/utf8"

	"eve/internal/conversation"
)

// Decode the exact wire schema and validate each message before retaining it.
// The wire limit alone does not bound the memory needed for decoded objects.
func decodeSnapshot(data []byte) (conversation.Conversation, error) {
	if !utf8.Valid(data) || !validSurrogateEscapes(data) {
		return conversation.Conversation{}, errors.New("invalid Unicode")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var snapshot conversation.Conversation
	size := 0
	err := decodeObject(decoder, func(key string) error {
		if key == "messages" {
			if err := expectDelimiter(decoder, '['); err != nil {
				return err
			}
			for decoder.More() {
				var message conversation.Message
				err := decodeObject(decoder, func(key string) error {
					value, err := stringToken(decoder)
					if err != nil {
						return err
					}
					switch key {
					case "role":
						message.Role = value
					case "text":
						message.Text = value
					case "timestamp":
						message.Timestamp, err = time.Parse(time.RFC3339, value)
					default:
						return errors.New("unknown message field")
					}
					return err
				})
				if err != nil {
					return err
				}
				if message.Role != "user" && message.Role != "assistant" {
					return errors.New("invalid conversation role")
				}
				size += len(message.Role) + len(message.Text) + 64
				if size > conversation.MaxSnapshotBytes {
					return errors.New("conversation snapshot exceeds size limit")
				}
				snapshot.Messages = append(snapshot.Messages, message)
			}
			if snapshot.Messages == nil {
				snapshot.Messages = []conversation.Message{}
			}
			return expectDelimiter(decoder, ']')
		}
		value, err := stringToken(decoder)
		if err != nil {
			return err
		}
		switch key {
		case "id":
			snapshot.ID = value
		case "session_id":
			snapshot.SessionID = value
		case "origin":
			snapshot.Origin = value
		case "project":
			snapshot.Project = value
		case "content_hash":
			snapshot.ContentHash = value
		case "source_time":
			snapshot.SourceTime, err = time.Parse(time.RFC3339, value)
			return err
		default:
			return errors.New("unknown snapshot field")
		}
		size += len(value)
		if size > conversation.MaxSnapshotBytes {
			return errors.New("conversation snapshot exceeds size limit")
		}
		return nil
	})
	if err != nil {
		return conversation.Conversation{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return conversation.Conversation{}, errors.New("trailing JSON")
	}
	return snapshot, nil
}

// encoding/json replaces unpaired surrogates with U+FFFD, which would change
// identities silently. Check escapes in strings before handing them to it.
func validSurrogateEscapes(data []byte) bool {
	inString := false
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '"':
			inString = !inString
		case '\\':
			if !inString || i+1 >= len(data) {
				continue
			}
			i++
			if data[i] != 'u' {
				continue
			}
			value, ok := unicodeEscape(data[i+1:])
			if !ok {
				return false
			}
			i += 4
			if value >= 0xdc00 && value <= 0xdfff {
				return false
			}
			if value >= 0xd800 && value <= 0xdbff {
				if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
					return false
				}
				low, ok := unicodeEscape(data[i+3:])
				if !ok || low < 0xdc00 || low > 0xdfff {
					return false
				}
				i += 6
			}
		}
	}
	return true
}

func unicodeEscape(data []byte) (uint16, bool) {
	if len(data) < 4 {
		return 0, false
	}
	var value uint16
	for _, digit := range data[:4] {
		value <<= 4
		switch {
		case digit >= '0' && digit <= '9':
			value += uint16(digit - '0')
		case digit >= 'a' && digit <= 'f':
			value += uint16(digit-'a') + 10
		case digit >= 'A' && digit <= 'F':
			value += uint16(digit-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

func decodeObject(decoder *json.Decoder, field func(string) error) error {
	if err := expectDelimiter(decoder, '{'); err != nil {
		return err
	}
	seen := map[string]bool{}
	for decoder.More() {
		key, err := stringToken(decoder)
		if err != nil || seen[key] {
			return errors.New("invalid or duplicate field")
		}
		seen[key] = true
		if err := field(key); err != nil {
			return err
		}
	}
	return expectDelimiter(decoder, '}')
}

func expectDelimiter(decoder *json.Decoder, expected json.Delim) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != expected {
		return errors.New("unexpected JSON value")
	}
	return nil
}

func stringToken(decoder *json.Decoder) (string, error) {
	token, err := decoder.Token()
	if err != nil {
		return "", err
	}
	value, ok := token.(string)
	if !ok {
		return "", errors.New("expected string")
	}
	return value, nil
}
