package gui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// 验证 CLI 卸载拒绝删除第三方软链，以及悬空/过期软链可被识别并原子替换。
func TestCLIInstallSafetyAndDanglingRepair(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("符号链接安全测试针对 Unix")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	otherBin := filepath.Join(dir, "other-atlas")
	if err := os.WriteFile(otherBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sourceDir := filepath.Join(dir, "Atlas.app", "Contents", "Resources", "bin")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(sourceDir, "atlas")
	if err := os.WriteFile(source, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(binDir, "atlas")

	// 1. 第三方软链（含其他应用的 Contents/Resources/bin/atlas）必须标记为 conflict 并拒绝覆盖与删除。
	otherAppBin := filepath.Join(dir, "OtherApp.app", "Contents", "Resources", "bin", "atlas")
	if err := os.MkdirAll(filepath.Dir(otherAppBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherAppBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, thirdParty := range []string{otherBin, otherAppBin} {
		if err := os.Symlink(thirdParty, target); err != nil {
			t.Fatal(err)
		}
		state := detectCLIInstallAt(source, target, []string{"PATH=/usr/bin", "PATH=" + binDir})
		if !state.loaded || !state.conflict || state.installed || !state.inPath {
			t.Fatalf("第三方软链 %s 状态异常：%+v", thirdParty, state)
		}
		if err := linkCLI(source, target); err == nil {
			t.Fatalf("linkCLI 不得覆盖指向 %s 的符号链接", thirdParty)
		}
		if err := unlinkCLI(target, source); err == nil {
			t.Fatalf("unlinkCLI 不得删除指向 %s 的符号链接", thirdParty)
		}
		if _, err := os.Lstat(target); err != nil {
			t.Fatalf("拒绝删除后软链应仍存在：%v", err)
		}
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
	}

	// 2. 指向已移走 Atlas.app 的悬空软链应报告为未安装且无冲突，可由 linkCLI 原子修复。
	dangling := filepath.Join(dir, "Old", "Atlas.app", "Contents", "Resources", "bin", "atlas")
	if err := os.Symlink(dangling, target); err != nil {
		t.Fatal(err)
	}
	state := detectCLIInstallAt(source, target, []string{"PATH=" + binDir, "PATH=/usr/bin"})
	if state.installed || state.conflict || state.inPath {
		t.Fatalf("悬空软链或末尾 PATH 检测异常：%+v", state)
	}
	if err := linkCLI(source, target); err != nil {
		t.Fatalf("原子替换悬空软链失败：%v", err)
	}
	state = detectCLIInstallAt(source, target, []string{"PATH=" + binDir})
	if !state.installed || state.conflict || !state.inPath {
		t.Fatalf("修复后状态应为已安装且在 PATH 中：%+v", state)
	}
	if err := unlinkCLI(target, source); err != nil {
		t.Fatalf("卸载 Atlas 软链失败：%v", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("卸载后软链应已移除：%v", err)
	}
}
