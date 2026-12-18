package setup

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	appconfig "eve/internal/config"
)

func TestSetupAcceptsCustomModelAndCodexOnly(t *testing.T) {
	input := strings.NewReader("https://example.com/embedding.gguf\n1\n")
	var output bytes.Buffer
	result, err := askConfiguration(input, &output, appconfig.Default())
	if err != nil {
		t.Fatal(err)
	}
	if result.Embedding.URI != "https://example.com/embedding.gguf" || result.Embedding.Pooling != "auto" || result.Embedding.QueryInstruction != "" {
		t.Fatalf("custom embedding = %#v", result.Embedding)
	}
	if len(result.Integrations) != 1 || result.Integrations[0] != "codex" {
		t.Fatalf("integrations = %#v", result.Integrations)
	}
	if !strings.Contains(output.String(), "[x] 1. Codex") || !strings.Contains(output.String(), "[x] 2. Claude Code") {
		t.Fatalf("setup did not render checkboxes: %q", output.String())
	}
}

func TestSetupKeepsDefaultsOnBlankInput(t *testing.T) {
	defaults := appconfig.Default()
	result, err := askConfiguration(strings.NewReader("\n\n"), &bytes.Buffer{}, defaults)
	if err != nil {
		t.Fatal(err)
	}
	if result.Embedding.URI != appconfig.DefaultEmbeddingURI || !slices.Equal(result.Integrations, defaults.Integrations) || result.Generation == nil {
		t.Fatalf("defaults were not preserved: %#v", result)
	}
}

func TestSetupPiSelectionAndDefault(t *testing.T) {
	var output bytes.Buffer
	defaults := appconfig.Default()
	result, err := askConfiguration(strings.NewReader("\n\n"), &output, defaults)
	if err != nil || !result.Enabled("pi") || !strings.Contains(output.String(), "[x] 3. Pi") {
		t.Fatalf("default selection: %+v, %v; output %s", result, err, output.String())
	}
	result, err = askConfiguration(strings.NewReader("\npi\n"), &bytes.Buffer{}, defaults)
	if err != nil || len(result.Integrations) != 1 || !result.Enabled("pi") {
		t.Fatalf("Pi selection: %+v, %v", result, err)
	}
	result, err = askConfiguration(strings.NewReader("\n\n"), &bytes.Buffer{}, result)
	if err != nil || len(result.Integrations) != 1 || !result.Enabled("pi") {
		t.Fatalf("saved selection: %+v, %v", result, err)
	}
	result, err = askConfiguration(strings.NewReader("\n1\n"), &bytes.Buffer{}, defaults)
	if err != nil {
		t.Fatal(err)
	}
	result, err = askConfiguration(strings.NewReader("\n\n"), &bytes.Buffer{}, result)
	if err != nil || len(result.Integrations) != 1 || result.Enabled("pi") {
		t.Fatalf("saved selection excluding Pi: %+v, %v", result, err)
	}
}

func TestSetupSelectsAndRetainsLocalGeneration(t *testing.T) {
	var output bytes.Buffer
	result, err := askConfiguration(strings.NewReader("\n\n\n\n"), &output, appconfig.Default())
	if err != nil {
		t.Fatal(err)
	}
	if result.Generation == nil || *result.Generation != appconfig.DefaultGenerationConfig() {
		t.Fatalf("default local model = %#v", result.Generation)
	}
	if !strings.Contains(output.String(), "Generation model URI ["+appconfig.DefaultGenerationURI+"]: ") {
		t.Fatal("setup did not display the default generation model URI")
	}
	custom, err := askConfiguration(strings.NewReader("\n\nhf://example/model/custom.gguf\n"), &output, result)
	if err != nil || custom.Generation == nil || custom.Generation.Name() != "custom.gguf" {
		t.Fatalf("custom local model = %#v, error = %v", custom.Generation, err)
	}

}

func TestSetupLocalResourceValues(t *testing.T) {
	configured, err := askConfiguration(strings.NewReader("\n\n\n2\n0\n256\nyes\n"), &bytes.Buffer{}, appconfig.Default())
	if err != nil {
		t.Fatal(err)
	}
	kept, err := askConfiguration(strings.NewReader("\n\n\n\n\n\n\n"), &bytes.Buffer{}, configured)
	if err != nil {
		t.Fatal(err)
	}
	generation := kept.Generation
	if generation.Threads != 2 || generation.GPULayers == nil || *generation.GPULayers != 0 || generation.MicroBatchSize != 256 || !generation.AdaptiveResources {
		t.Fatalf("local resource values = %#v", generation)
	}
	reset, err := askConfiguration(strings.NewReader("\n\n\n0\n-1\n0\nno\n"), &bytes.Buffer{}, kept)
	if err != nil {
		t.Fatal(err)
	}
	if *reset.Generation != appconfig.DefaultGenerationConfig() {
		t.Fatalf("reset generation = %#v", reset.Generation)
	}
}
