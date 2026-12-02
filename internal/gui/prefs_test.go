package gui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

// 偏好文件缺失或损坏时使用默认值，未知的单项取默认，其余仍可读取。
func TestPrefsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, prefsFile)
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := loadPrefs(dir); got != (prefs{}) {
		t.Errorf("文件缺失时 = %+v，期望默认值", got)
	}
	write("{坏的")
	if got := loadPrefs(dir); got != (prefs{}) {
		t.Errorf("文件损坏时 = %+v，期望默认值", got)
	}
	write(`{"theme": "sepia", "code_font": "Menlo"}`)
	if got := loadPrefs(dir); got != (prefs{CodeFont: "Menlo"}) {
		t.Errorf("主题不认识时 = %+v，期望只有代码字体", got)
	}

	for _, content := range []string{
		`{"code_font":"Menlo"}`,
		`{"code_font":"Menlo","side_panel_layout":"tile"}`,
		`{"code_font":"Menlo","side_panel_layout":"unknown"}`,
	} {
		write(content)
		if got := loadPrefs(dir); got != (prefs{CodeFont: "Menlo"}) {
			t.Errorf("读取 %s 得到 %+v，期望保留代码字体并使用平铺布局", content, got)
		}
	}

	want := prefs{
		Theme: mygo.ThemeDark, Palette: "claude", UIFont: "Inter",
		CodeFont: "Menlo", HideTray: true, WorktreeDir: filepath.Join(dir, "worktrees"),
		SidePanelLayout: sideLayoutSwitch,
	}
	if err := savePrefs(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir); got != want {
		t.Errorf("读回 = %+v，期望 %+v", got, want)
	}
}
