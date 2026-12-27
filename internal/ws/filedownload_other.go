//go:build !unix

package ws

import "os"

func openFileNonBlocking(target string) (*os.File, error) {
	return os.Open(target)
}
