package retrieval

import (
	"context"

	"eve/internal/knowledge"
)

type Corpus interface {
	SearchableDocuments(context.Context) ([]knowledge.Document, error)
}
