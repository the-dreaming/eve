package status

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"eve/internal/agent"
	"eve/internal/knowledge"
	"eve/internal/platform"
)

func TestWriteReportsActionBeforeSetup(t *testing.T) {
	var output bytes.Buffer
	if err := Write(&output, Report{Version: "0.2.0", Binary: "/usr/local/bin/eve", DataDirectory: "/data"}, false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Not configured") || !strings.Contains(output.String(), "eve setup") {
		t.Fatalf("status output = %q", output.String())
	}
}

func TestWriteReportsHealthyRuntimeAndKnowledge(t *testing.T) {
	report := Report{
		Version:    "0.2.0",
		Configured: true,
		Healthy:    true,
		Ready:      true,
		Service:    platform.ServiceState{Registered: true, Running: true},
		Health: Health{
			OK:        true,
			StartedAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
			Knowledge: knowledge.Statistics{ActiveRecords: 4, SupersededRecords: 2, DigestedSessions: 3, Projects: 1},
		},
		Model:        Model{Name: "embedding.gguf", Cached: true, Size: 10 << 20, Pooling: "last"},
		Integrations: []Integration{{Name: "codex", Selected: true, Ready: true, ExecutableOK: true, HookExecutableOK: true, SessionBootstrap: true, ContextReset: true, PromptRecall: true, SessionDigest: true}},
	}
	var output bytes.Buffer
	if err := Write(&output, report, false, false); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"Running and healthy", "embedding.gguf", "Codex", "Active records       4", "Everything is ready"} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("status output missing %q: %q", expected, output.String())
		}
	}
}

func TestVerboseStatusAddsDiagnosticPaths(t *testing.T) {
	report := Report{
		Version:        "0.2.0",
		Configured:     true,
		Binary:         "/usr/local/bin/eve",
		DataDirectory:  "/data",
		ConfigPath:     "/data/config.json",
		ServiceAddress: "127.0.0.1:37841",
		Model:          Model{Name: "embedding.gguf", URI: "hf://models/embedding.gguf", Path: "/data/models/embedding.gguf", Pooling: "last"},
		Integrations:   []Integration{{Name: "codex", Selected: true, Executable: "/usr/bin/codex", HookPath: "/home/user/.codex/hooks.json", HookExecutable: "/usr/local/bin/eve"}},
	}
	var normal bytes.Buffer
	var verbose bytes.Buffer
	if err := Write(&normal, report, false, false); err != nil {
		t.Fatal(err)
	}
	if err := Write(&verbose, report, false, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(normal.String(), report.ConfigPath) || !strings.Contains(verbose.String(), report.ConfigPath) || !strings.Contains(verbose.String(), report.ServiceAddress) || !strings.Contains(verbose.String(), report.Integrations[0].HookExecutable) {
		t.Fatalf("normal=%q verbose=%q", normal.String(), verbose.String())
	}
}

func TestGenerationCacheAndReadiness(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models", "nested", "generation.gguf")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("model"), 0600); err != nil {
		t.Fatal(err)
	}
	model := inspectModel(dir, "generation.gguf", "hf://model/generation.gguf", "")
	if !model.Cached || model.Path != path || model.Size != 5 {
		t.Fatalf("model=%#v", model)
	}
	report := Report{Configured: true, Healthy: true, Service: platform.ServiceState{Registered: true, Running: true}, Model: Model{Cached: true}, GenerationModel: model}
	if !ready(report) {
		t.Fatal("expected ready")
	}
	report.GenerationModel.Cached = false
	if ready(report) {
		t.Fatal("missing generation must not be ready")
	}
	var out bytes.Buffer
	if err := Write(&out, report, false, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Generation") || !strings.Contains(out.String(), "generation.gguf") {
		t.Fatal(out.String())
	}
}

type inspectedInstallation struct{ state agent.Installation }

func (installer inspectedInstallation) Inspect(string) (agent.Installation, error) {
	return installer.state, nil
}

func (inspectedInstallation) Install(string, string) (string, error) {
	return "", nil
}

func (inspectedInstallation) Remove(string, string) (string, error) {
	return "", nil
}

func TestReadinessFollowsInstallerWithSubsetOfOperations(t *testing.T) {
	definition := agent.Definition{
		Name: "test-client",
		Installer: inspectedInstallation{state: agent.Installation{
			Ready:      true,
			Operations: map[agent.Operation]bool{agent.Recall: true},
		}},
	}
	integration := inspectIntegration(definition, true)
	report := Report{
		Configured: true, Healthy: true,
		Service: platform.ServiceState{Registered: true, Running: true},
		Model:   Model{Cached: true}, GenerationModel: Model{Cached: true},
		Integrations: []Integration{integration},
	}
	if !ready(report) || !integration.PromptRecall || integration.ContextReset || integration.SessionBootstrap || integration.SessionDigest {
		t.Fatalf("unexpected readiness: %#v", integration)
	}
}
