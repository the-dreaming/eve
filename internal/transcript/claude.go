package transcript

func DecodeClaude(line []byte) (MessageRecord, error) {
	return decodeMessageLine(line, "claude", claudeMessage, stripClaudeContext)
}

func claudeMessage(record record) (string, any, error) {
	switch record.kind {
	case "user", "assistant":
		return record.kind, record.message["content"], nil
	default:
		return "", nil, nil
	}
}

func stripClaudeContext(text string) string {
	return stripLeadingContext(text, func(prefix string) (string, bool) {
		return unwrapContextBlock(prefix, "system-reminder")
	})
}
