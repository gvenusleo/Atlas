//go:build !darwin && !linux && !windows

package desktop

import "errors"

func renameWithoutReplace(_, _ string) error {
	return errors.New("当前平台不支持安全重命名")
}
