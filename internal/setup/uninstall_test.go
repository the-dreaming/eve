package setup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallPreservesExecutableAndDataWhenServiceStopFails(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("EVE_HOME", directory)
	executable := filepath.Join(directory, "eve")
	data := filepath.Join(directory, "memory.sqlite")
	for _, path := range []string{executable, data} {
		if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stopErr := errors.New("service could not be stopped")
	err := uninstallAfterServiceStopped(executable, true, func() error { return stopErr })
	if !errors.Is(err, stopErr) {
		t.Fatalf("uninstall error = %v, want %v", err, stopErr)
	}
	for _, path := range []string{executable, data} {
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != "preserve" {
			t.Fatalf("file %s changed after stop failed: %q, %v", path, contents, err)
		}
	}
}
