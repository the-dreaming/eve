package transcript

import "strings"

// A literal message beginning with a complete runtime wrapper is indistinguishable from injected context.
func stripLeadingContext(text string, unwrap func(string) (string, bool)) string {
	for {
		rest, removed := unwrap(strings.TrimLeft(text, " \t\r\n"))
		if !removed {
			return text
		}
		text = rest
	}
}

func unwrapContextBlock(text string, tags ...string) (string, bool) {
	for _, tag := range tags {
		open, close := "<"+tag+">", "</"+tag+">"
		body, found := strings.CutPrefix(text, open)
		if !found {
			continue
		}
		content, rest, complete := strings.Cut(body, close)
		// Nested wrappers are ambiguous; preserve them rather than remove a partial block.
		if !complete || strings.Contains(content, open) {
			return "", false
		}
		if rest != "" && !strings.HasPrefix(rest, "\n") && !strings.HasPrefix(rest, "\r\n") {
			return "", false
		}
		return rest, true
	}
	return "", false
}
