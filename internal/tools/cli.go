package tools

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
)

const atlasModuleLine = "module github.com/gvenusleo/atlas"

// CLIBinaryName 返回独立命令行工具的可执行文件名。
func CLIBinaryName() string {
	if runtime.GOOS == "windows" {
		return "atlas.exe"
	}
	return "atlas"
}

// LocateCLI 查找随桌面应用分发或开发构建生成的独立 atlas 命令行工具路径，找不到时返回空串。
// 注意避免在 macOS 大小写不敏感文件系统上把 Contents/MacOS/Atlas 误认为 atlas，
// 且不扫描任意当前工作目录，防止加载项目目录中的不可信可执行文件。
func LocateCLI() string {
	name := CLIBinaryName()
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	exeDir := filepath.Dir(exe)
	var candidates []string
	if runtime.GOOS == "darwin" {
		candidates = append(candidates,
			filepath.Join(exeDir, "..", "Resources", "bin", name),
		)
	}
	candidates = append(candidates, filepath.Join(exeDir, "bin", name))
	candidates = appendDevCLICandidates(candidates, exeDir, name)
	for _, p := range candidates {
		if isExecutableFile(p) {
			return filepath.Clean(p)
		}
	}
	return ""
}

func appendDevCLICandidates(list []string, startDir, name string) []string {
	dir := filepath.Clean(startDir)
	plat := runtime.GOOS + "-" + runtime.GOARCH
	for range 6 {
		if isAtlasRepoRoot(dir) {
			return append(list, filepath.Join(dir, "resources", plat, "bin", name))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return list
}

func isAtlasRepoRoot(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if string(bytes.TrimSpace(line)) == atlasModuleLine {
			return true
		}
	}
	return false
}

// isExecutableFile 使用 Lstat 校验常规可执行文件，拒绝符号链接。
func isExecutableFile(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}
