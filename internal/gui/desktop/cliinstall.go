//go:build !windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/gvenusleo/atlas/internal/shellenv"
	"github.com/gvenusleo/atlas/internal/tools"
)

func defaultCLITarget() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin", tools.CLIBinaryName()), nil
}

func detectCLIInstall() cliInstallState {
	source := tools.LocateCLI()
	target, err := defaultCLITarget()
	if err != nil {
		return cliInstallState{
			loaded: true,
			source: source,
			err:    "定位用户目录失败：" + err.Error(),
		}
	}
	return detectCLIInstallAt(source, target, shellenv.Environ())
}

func detectCLIInstallAt(source, target string, env []string) cliInstallState {
	state := cliInstallState{loaded: true, source: source, target: target}
	state.inPath = dirInPathEnv(filepath.Dir(target), env)
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return state
	}
	if err != nil {
		state.err = "检查命令行工具状态失败：" + err.Error()
		return state
	}
	if info.Mode()&os.ModeSymlink == 0 {
		state.conflict = true
		return state
	}
	dest, err := os.Readlink(target)
	if err != nil || !isAtlasCLITarget(dest, target, source) {
		state.conflict = true
		return state
	}
	// 失效链接或指向旧版本路径时视为未安装，允许用户点击“安装”原地修复。
	if _, err := os.Stat(target); err != nil {
		return state
	}
	if source != "" && !sameCLIPath(resolveLinkDest(dest, target), source) {
		return state
	}
	state.installed = true
	return state
}

func resolveLinkDest(dest, target string) string {
	if !filepath.IsAbs(dest) && target != "" {
		dest = filepath.Join(filepath.Dir(target), dest)
	}
	return filepath.Clean(dest)
}

func sameCLIPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func isAtlasCLITarget(dest, target, source string) bool {
	resolved := resolveLinkDest(dest, target)
	if source != "" && sameCLIPath(resolved, source) {
		return true
	}
	slashed := filepath.ToSlash(resolved)
	return strings.HasSuffix(slashed, "/Atlas.app/Contents/Resources/bin/atlas") ||
		strings.HasSuffix(slashed, "/Atlas Dev.app/Contents/Resources/bin/atlas") ||
		slashed == "/opt/atlas/bin/atlas"
}

func dirInPathEnv(dir string, env []string) bool {
	want := filepath.Clean(dir)
	var lastVal string
	found := false
	for _, kv := range env {
		key, val, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if key != "PATH" {
			continue
		}
		lastVal = val
		found = true
	}
	if !found {
		return false
	}
	return slices.ContainsFunc(filepath.SplitList(lastVal), func(p string) bool {
		return p != "" && sameCLIPath(p, want)
	})
}

func (s cliInstallState) setInstalled(install bool) error {
	if install {
		return linkCLI(s.source, s.target)
	}
	return unlinkCLI(s.target, s.source)
}

// UninstallCLI 仅在 Windows 卸载程序中使用，其他平台无操作。
func UninstallCLI() error { return nil }

func linkCLI(source, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	info, err := os.Lstat(target)
	if err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return errors.New("目标位置已有非符号链接文件")
		}
		dest, readErr := os.Readlink(target)
		if readErr != nil || !isAtlasCLITarget(dest, target, source) {
			return errors.New("目标位置已有其他命令行程序")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return replaceSymlinkAtomic(source, target)
}

func replaceSymlinkAtomic(source, target string) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".atlas-cli-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	if err := os.Remove(tmpPath); err != nil {
		return err
	}
	if err := os.Symlink(source, tmpPath); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func unlinkCLI(target, source string) error {
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return errors.New("目标位置不是符号链接，已跳过删除")
	}
	dest, err := os.Readlink(target)
	if err != nil || !isAtlasCLITarget(dest, target, source) {
		return errors.New("目标位置指向其他程序，已跳过删除")
	}
	return os.Remove(target)
}
