package gui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/gvenusleo/atlas/internal/shellenv"
	"github.com/gvenusleo/atlas/internal/tools"
)

type cliInstallState struct {
	loaded    bool
	source    string
	target    string
	installed bool
	inPath    bool
	conflict  bool
	busy      bool
	err       string
}

func (a *App) refreshCLIStatus(gen int) {
	go func() {
		state := detectCLIInstall()
		a.win.Update(func() {
			if a.settings.gen != gen {
				return
			}
			a.settings.cli = state
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		})
	}()
}

func defaultCLITarget() (string, error) {
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "Atlas", "bin", tools.CLIBinaryName()), nil
		}
	}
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
	if runtime.GOOS == "windows" && info.Mode().IsRegular() {
		if source != "" && sameFileContent(target, source) {
			state.installed = true
		} else if !isAtlasManagedDir(filepath.Dir(target)) {
			state.conflict = true
		}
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
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func isAtlasManagedDir(dir string) bool {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return sameCLIPath(dir, filepath.Join(local, "Atlas", "bin"))
	}
	return false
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
		if key != "PATH" && !(runtime.GOOS == "windows" && strings.EqualFold(key, "PATH")) {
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

func (a *App) installCLI() {
	s := &a.settings
	if s.cli.busy || !s.cli.loaded || s.cli.source == "" || s.cli.target == "" || s.cli.conflict {
		return
	}
	source, target, gen := s.cli.source, s.cli.target, s.gen
	s.cli.busy, s.cli.err = true, ""
	go func() {
		err := linkCLI(source, target)
		next := detectCLIInstall()
		next.busy = false
		if err != nil {
			next.err = "安装命令行工具失败：" + err.Error()
		}
		a.win.Update(func() { a.finishCLIAction(gen, next) })
	}()
}

func (a *App) uninstallCLI() {
	s := &a.settings
	if s.cli.busy || !s.cli.installed || s.cli.target == "" {
		return
	}
	source, target, gen := s.cli.source, s.cli.target, s.gen
	s.cli.busy, s.cli.err = true, ""
	go func() {
		err := unlinkCLI(target, source)
		next := detectCLIInstall()
		next.busy = false
		if err != nil {
			next.err = "卸载命令行工具失败：" + err.Error()
		}
		a.win.Update(func() { a.finishCLIAction(gen, next) })
	}()
}

func (a *App) finishCLIAction(gen int, next cliInstallState) {
	if a.settings.gen != gen {
		return
	}
	a.settings.cli = next
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}

func linkCLI(source, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return copyCLIAtomic(source, target)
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

func copyCLIAtomic(source, target string) error {
	info, err := os.Lstat(target)
	if err == nil {
		if !info.Mode().IsRegular() ||
			(!isAtlasManagedDir(filepath.Dir(target)) && !sameFileContent(target, source)) {
			return errors.New("目标位置已有其他命令行程序")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(target), ".atlas-cli-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, copyErr := io.Copy(tmp, src)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return errors.Join(copyErr, closeErr)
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
	if runtime.GOOS == "windows" && info.Mode().IsRegular() {
		if !isAtlasManagedDir(filepath.Dir(target)) &&
			(source == "" || !sameFileContent(target, source)) {
			return errors.New("目标位置指向其他程序，已跳过删除")
		}
		return os.Remove(target)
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

func sameFileContent(a, b string) bool {
	da, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	db, err := os.ReadFile(b)
	if err != nil {
		return false
	}
	return bytes.Equal(da, db)
}
