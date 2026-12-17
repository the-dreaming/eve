package memory

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"eve/internal/knowledge"
)

const (
	maximumBootstrapContentLength = 6000
	bootstrapContextFooter        = "\n---\nKB PROJECT CONTEXT: Active project knowledge loaded at session start. Use only when relevant."
)

func boundedBootstrap(documents []knowledge.Document) BootstrapResult {
	var result BootstrapResult
	remaining := maximumBootstrapContentLength - utf8.RuneCountInString(bootstrapContextFooter)
	for index, document := range documents {
		if remaining <= 0 {
			break
		}
		prefix := entryPrefix(index)
		length := utf8.RuneCountInString(prefix) + utf8.RuneCountInString(document.Title) + utf8.RuneCountInString(document.Content) + 3
		if length > remaining {
			result.Entries = append(result.Entries, partialEntry(document, prefix, remaining))
			break
		}
		result.Entries = append(result.Entries, ContextEntry{Document: document})
		remaining -= length
	}
	return result
}

func partialEntry(document knowledge.Document, prefix string, remaining int) ContextEntry {
	bodyRunes := remaining - utf8.RuneCountInString(prefix)
	document.Title = truncateRunes(document.Title, bodyRunes)
	document.Content = truncateRunes(document.Content, bodyRunes-utf8.RuneCountInString(document.Title)-1)
	return ContextEntry{Document: document, Partial: true, RenderRunes: remaining}
}

func entryPrefix(index int) string {
	return fmt.Sprintf("[%d] ", index+1)
}

func formatEntries(entries []ContextEntry) string {
	var text strings.Builder
	for i, entry := range entries {
		formatted := entryPrefix(i) + entry.Document.Title + "\n" + entry.Document.Content + "\n\n"
		if entry.Partial {
			formatted = truncateRunes(formatted, entry.RenderRunes)
		}
		text.WriteString(formatted)
	}
	return text.String()
}

func FormatBootstrap(result BootstrapResult) string {
	text := formatEntries(result.Entries)
	if text != "" {
		text += bootstrapContextFooter
	}
	return text
}

func FormatRecall(result RecallResult, hook bool) string {
	entries := make([]ContextEntry, 0, len(result.Hits))
	for _, hit := range result.Hits {
		entries = append(entries, ContextEntry{Document: hit.Doc})
	}
	text := formatEntries(entries)
	if text != "" && hook {
		text += "\n---\nKB RECALL: Retrieved from your local knowledge base. Use only when relevant."
	}
	return text
}

func truncateRunes(text string, maximumLength int) string {
	if maximumLength <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= maximumLength {
		return text
	}
	return string(runes[:maximumLength])
}
