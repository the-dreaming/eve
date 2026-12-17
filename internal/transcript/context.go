package transcript

import "strings"

func stripCodexContext(text string) string {
	return stripInjectedBlocks(text, true, []string{"environment_context", "user_instructions", "developer_instructions", "instructions", "INSTRUCTIONS", "collaboration_mode", "personality", "permissions_instructions", "app-context", "system-reminder"})
}

// Only leading, complete wrappers are recognizable. A literal message with the
// same standalone prefix is indistinguishable from runtime context and is removed.
func stripInjectedBlocks(text string, codexHeadings bool, tags []string) string {
	for {
		candidate := strings.TrimLeft(text, " \t\r\n")
		heading := false
		if codexHeadings && strings.HasPrefix(candidate, "# AGENTS.md instructions for ") {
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
				return text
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
			return text
		}
	}
}
