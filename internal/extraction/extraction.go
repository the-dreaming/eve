package extraction

import (
	"context"

	"eve/internal/conversation"
	"eve/internal/knowledge"
)

type Request struct {
	SessionID      string
	Provider       string
	Project        string
	Spine          string
	Messages       []conversation.Message
	Kind           string
	Title          string
	DatabasePath   string
	ServiceLogPath string
}

type Extractor interface {
	Extract(context.Context, Request) ([]knowledge.Document, error)
}
