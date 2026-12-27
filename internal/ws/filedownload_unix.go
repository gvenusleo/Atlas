//go:build unix

package ws

import (
	"os"
	"syscall"
)

// openFileNonBlocking 以非阻塞标志只读打开路径，防止指向 FIFO 或阻塞设备节点时在内核态无限挂起。
func openFileNonBlocking(target string) (*os.File, error) {
	return os.OpenFile(target, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
