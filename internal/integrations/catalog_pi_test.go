package integrations

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"eve/internal/transcript"
)

func TestPiCatalogAndConfiguration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, "custom"))
	entry, ok := find("pi")
	if !ok || entry.Executable != "pi" || entry.Installer == nil || entry.commandHook != nil || entry.readTranscript != nil {
		t.Fatalf("entry: %+v", entry)
	}
	if err := RunHook("recall", "pi", "", "", bytes.NewReader(nil), &bytes.Buffer{}); err == nil {
		t.Fatal("Pi unexpectedly supports command hooks")
	}
	if _, err := ReadTranscript(context.Background(), transcript.CaptureRequest{Origin: "pi"}); err == nil {
		t.Fatal("Pi unexpectedly supports transcript paths")
	}
	if err := Configure("", []string{"pi"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "custom", "extensions", "eve", "index.js")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := Configure("", []string{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("extension still exists: %v", err)
	}
}
