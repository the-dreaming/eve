package transcript

func claudeMessage(record record) (string, any, error) {
	switch record.kind {
	case "user", "assistant":
		return record.kind, record.message["content"], nil
	default:
		return "", nil, nil
	}
}

func stripClaudeContext(text string) string {
	return stripInjectedBlocks(text, false, []string{"system-reminder"})
}
