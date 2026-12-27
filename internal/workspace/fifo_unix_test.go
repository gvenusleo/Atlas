//go:build unix

package workspace_test

import "syscall"

func makeTestFIFO(path string) error {
	return syscall.Mkfifo(path, 0o644)
}
