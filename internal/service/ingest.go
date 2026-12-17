package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

func (service *Service) IngestPath(ctx context.Context, path, project string) (int, error) {
	project = strings.TrimSpace(project)
	absoluteRoot, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	provider := "cli"
	storedCount := 0
	err = filepath.WalkDir(absoluteRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		extension := strings.ToLower(filepath.Ext(path))
		if extension != ".md" && extension != ".txt" && extension != ".rst" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > 40<<20 {
			return nil
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		body := strings.TrimSpace(string(contents))
		if body == "" {
			return nil
		}
		title := strings.TrimSpace(strings.TrimSuffix(filepath.Base(path), extension))
		source := newKnowledgeSource("file", path, provider, project, title, body, info.ModTime())
		count, err := service.processSource(ctx, source)
		storedCount += count
		return err
	})
	if err != nil {
		return storedCount, err
	}
	return storedCount, nil
}

func (service *Service) IngestText(ctx context.Context, text, title, project string) (int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, errors.New("text is required")
	}
	project = strings.TrimSpace(project)
	title = strings.TrimSpace(title)
	key := title
	if title == "" {
		title = manualMemoryTitle(text)
		key = sourceHash([]byte(text))
	}
	return service.processSource(ctx, newKnowledgeSource("manual", key, "cli", project, title, text, time.Now()))
}

func manualMemoryTitle(text string) string {
	firstLine, _, _ := strings.Cut(text, "\n")
	firstLine = strings.TrimSpace(firstLine)
	if utf8.RuneCountInString(firstLine) <= 80 {
		return firstLine
	}
	runes := []rune(firstLine)
	return strings.TrimSpace(string(runes[:77])) + "..."
}
