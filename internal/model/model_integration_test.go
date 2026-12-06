package model

import (
	"context"
	"math"
	"os"
	"regexp"
	"testing"
	"time"

	"eve/internal/config"
)

func TestLocalInferenceIntegration(t *testing.T) {
	cache := os.Getenv("EVE_TEST_MODEL_CACHE")
	if cache == "" {
		t.Skip("set EVE_TEST_MODEL_CACHE and LUCIEN_LLAMA_LIB to test real local inference")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cfg := config.Default()
	generation := config.DefaultGenerationConfig()
	generation.Threads = 2
	generation.AdaptiveResources = true
	cfg.Generation = &generation
	engine, err := NewLlamaWithConfig(ctx, cache, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	vectors, err := engine.Embed(ctx, []string{"Eve stores durable project knowledge."})
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 1 || len(vectors[0]) != 1024 {
		t.Fatalf("unexpected embedding dimensions: %v", vectors)
	}
	var norm float64
	for _, value := range vectors[0] {
		norm += float64(value) * float64(value)
	}
	if math.IsNaN(norm) || math.IsInf(norm, 0) || math.Abs(norm-1) > 0.00001 {
		t.Fatalf("unexpected squared embedding norm: %g", norm)
	}
	generator, err := engine.WithOutputGrammar(`^\{"ok":(true|false)\}$`)
	if err != nil {
		t.Fatal(err)
	}
	text, err := generator.Generate(ctx, "Return a JSON object with ok=true.")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\{"ok":(true|false)\}$`).MatchString(text) {
		t.Fatalf("invalid structured output: %q", text)
	}
	t.Logf("embedding dimensions=1024, squared norm=%g, structured output=%s", norm, text)
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Embed(ctx, []string{"closed"}); err == nil {
		t.Fatal("embedding after Close succeeded")
	}
}
