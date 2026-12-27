//go:build !unix

package workspace_test

import "errors"

func makeTestFIFO(string) error { return errors.ErrUnsupported }
