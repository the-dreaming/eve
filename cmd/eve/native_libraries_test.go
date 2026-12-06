package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeLibraryDirectory(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "eve")
	if got := nativeLibraryDirectory(executable); got != "" {
		t.Fatalf("missing library directory: got %q", got)
	}
	directory := filepath.Join(root, "eve-libs-b12910")
	if err := os.Mkdir(directory, 0755); err != nil {
		t.Fatal(err)
	}
	if got := nativeLibraryDirectory(executable); got != directory {
		t.Fatalf("library directory = %q, want %q", got, directory)
	}
}

func TestConfigureNativeLibrariesPreservesOverride(t *testing.T) {
	t.Setenv("LUCIEN_LLAMA_LIB", "/custom/libraries")
	configureNativeLibraries()
	if got := os.Getenv("LUCIEN_LLAMA_LIB"); got != "/custom/libraries" {
		t.Fatalf("library override = %q", got)
	}
}
