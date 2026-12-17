package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRenameWithoutReplaceKeepsExistingDestination(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("平台不提供排他重命名")
	}
	dir := t.TempDir()
	from, to := filepath.Join(dir, "source"), filepath.Join(dir, "destination")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("读取 %s 得到 %q，期望 %q，错误：%v", path, data, want, err)
		}
	}
	write(from, "源内容")
	write(to, "目标内容")
	if err := renameWithoutReplace(from, to); !errors.Is(err, os.ErrExist) {
		t.Fatalf("遇到已存在的目标时返回 %v", err)
	}
	check(from, "源内容")
	check(to, "目标内容")
	absent := filepath.Join(dir, "new-name")
	if err := renameWithoutReplace(from, absent); err != nil {
		t.Fatal(err)
	}
	check(absent, "源内容")
}
