//go:build !windows

package transcript

import (
	"os"
	"syscall"
)

func openCaptureFile(path string) (*os.File, error) {
	// Nonblocking open prevents a FIFO from blocking before its type can be checked.
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
