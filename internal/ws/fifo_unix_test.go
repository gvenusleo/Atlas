//go:build unix

package ws_test

import "syscall"

func makeTestFIFO(path string) error {
	return syscall.Mkfifo(path, 0o644)
}
