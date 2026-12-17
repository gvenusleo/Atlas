package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/gvenusleo/atlas/internal/tools"
)

const cliRegistryKey = `Software\xin.liuyu.atlas`

// 设置窗口关闭后，先前发起的安装仍可能在写注册表。
var cliPathMu sync.Mutex

func detectCLIInstall() cliInstallState {
	source := tools.LocateCLI()
	state := cliInstallState{loaded: true, source: source, userPath: true}
	if source == "" {
		return state
	}
	cliPathMu.Lock()
	defer cliPathMu.Unlock()
	p, kind, err := readUserPath(registry.CURRENT_USER)
	if err != nil {
		state.err = "读取用户 PATH 失败：" + err.Error()
		return state
	}
	dir := filepath.Dir(source)
	state.target = source
	state.installed = p.includesDir(dir, kind)
	state.external = state.installed && !p.owns(dir)
	return state
}

// UninstallCLI 供 Windows 卸载程序在删除应用目录前清理用户 PATH 与归属记录。
func UninstallCLI() error {
	dir, err := bundledCLIDir()
	if err != nil {
		return err
	}
	changed, err := updateCLIPath(registry.CURRENT_USER, dir, false)
	if changed {
		notifyPathChange()
	}
	return err
}

func bundledCLIDir() (string, error) {
	if source := tools.LocateCLI(); source != "" {
		return filepath.Dir(source), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Join(filepath.Dir(exe), "bin"), nil
}

func (p cliPath) includesDir(dir string, kind uint32) bool {
	if kind == registry.EXPAND_SZ {
		if expanded, err := registry.ExpandString(p.value); err == nil {
			p.value = expanded
		}
	}
	return p.contains(dir)
}

func readUserPath(root registry.Key) (cliPath, uint32, error) {
	value, kind, err := readUserString(root, `Environment`, "Path")
	if err != nil {
		return cliPath{}, 0, err
	}
	owned, _, err := readUserString(root, cliRegistryKey, "CLIDir")
	return cliPath{value: value, owned: owned}, kind, err
}

func readUserString(root registry.Key, key, name string) (string, uint32, error) {
	k, err := registry.OpenKey(root, key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = k.Close() }()
	value, kind, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", 0, nil
	}
	return value, kind, err
}

func (s cliInstallState) setInstalled(install bool) error {
	changed, err := updateCLIPath(registry.CURRENT_USER, filepath.Dir(s.target), install)
	if changed {
		notifyPathChange()
	}
	return err
}

func updateCLIPath(root registry.Key, dir string, install bool) (bool, error) {
	if install && strings.ContainsAny(dir, ";%") {
		return false, errors.New("应用目录含有分号或百分号，无法安全加入用户 PATH")
	}
	cliPathMu.Lock()
	defer cliPathMu.Unlock()
	p, kind, err := readUserPath(root)
	if err != nil || install && p.includesDir(dir, kind) {
		return false, err
	}
	next := p.update(dir, install)
	if next == p {
		return false, nil
	}
	key, _, err := registry.CreateKey(root, cliRegistryKey,
		registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	changed := next.value != p.value
	if changed {
		if err := writeUserPath(root, p.value, kind, next.value); err != nil {
			_ = key.Close()
			return false, err
		}
	}
	if next.owned == "" {
		err = key.DeleteValue("CLIDir")
		if errors.Is(err, registry.ErrNotExist) {
			err = nil
		}
	} else {
		err = key.SetStringValue("CLIDir", next.owned)
	}
	removeEmptyKey := false
	if err == nil && next.owned == "" {
		if info, statErr := key.Stat(); statErr == nil &&
			info.ValueCount == 0 && info.SubKeyCount == 0 {
			removeEmptyKey = true
		}
	}
	_ = key.Close()
	if err != nil && changed {
		return false, errors.Join(err, writeUserPath(root, next.value, kind, p.value))
	}
	if removeEmptyKey {
		_ = registry.DeleteKey(root, cliRegistryKey)
	}
	return changed, err
}

func writeUserPath(root registry.Key, before string, kind uint32, value string) error {
	k, _, err := registry.CreateKey(root, `Environment`,
		registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	current, currentKind, err := k.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if current != before || kind != 0 && currentKind != kind {
		return errors.New("用户 PATH 已更改，请重试")
	}
	if kind == registry.SZ {
		return k.SetStringValue("Path", value)
	}
	return k.SetExpandStringValue("Path", value)
}

// 通知资源管理器刷新环境，之后打开的终端才能继承新 PATH。
func notifyPathChange() {
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001a
		smtoAbortIfHung = 0x0002
	)
	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	name, _ := windows.UTF16PtrFromString("Environment")
	send.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(name)),
		smtoAbortIfHung, 1000, 0)
}
