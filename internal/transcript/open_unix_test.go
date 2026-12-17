//go:build !windows

package transcript

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCaptureRejectsFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := ReadTranscript(path, "codex", "s", "p"); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "regular") {
			t.Fatalf("error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("FIFO blocked capture")
	}
}
