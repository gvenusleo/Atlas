//go:build !unix

package ws_test

import "errors"

func makeTestFIFO(string) error { return errors.ErrUnsupported }
