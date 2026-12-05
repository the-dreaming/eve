package model

import (
	"context"

	appconfig "eve/internal/config"
	lucienconfig "github.com/the-dreaming/lucien/config"
	lucienmodel "github.com/the-dreaming/lucien/model"
)

type Embedder = lucienmodel.Embedder
type Generator = lucienmodel.Generator
type Llama = lucienmodel.Llama

var ErrOutputBudget = lucienmodel.ErrOutputBudget

func NewLlamaWithConfig(ctx context.Context, directory string, cfg appconfig.Config) (*Llama, error) {
	embedding := lucienconfig.EmbeddingConfig{URI: cfg.Embedding.URI, SHA256: cfg.Embedding.SHA256, Pooling: cfg.Embedding.Pooling, QueryInstruction: cfg.Embedding.QueryInstruction}
	converted := lucienconfig.Config{Version: cfg.Version, Embedding: embedding}
	if cfg.Generation != nil {
		generation := cfg.Generation
		converted.Generation = &lucienconfig.GenerationConfig{URI: generation.URI, SHA256: generation.SHA256, Threads: generation.Threads, GPULayers: generation.GPULayers, MicroBatchSize: generation.MicroBatchSize, AdaptiveResources: generation.AdaptiveResources}
	}
	return lucienmodel.NewLlamaWithConfig(ctx, directory, converted)
}
