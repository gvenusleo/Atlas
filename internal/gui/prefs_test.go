package gui

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// 偏好文件缺失、整文件损坏或单项损坏时回退默认值，其余有效字段正常读出并无损往返。
func TestPrefsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, prefsFile)
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := loadPrefs(dir); !reflect.DeepEqual(got, prefs{}) {
		t.Errorf("文件缺失时 = %+v，期望默认值", got)
	}
	write("{坏的")
	if got := loadPrefs(dir); !reflect.DeepEqual(got, prefs{}) {
		t.Errorf("文件损坏时 = %+v，期望默认值", got)
	}
	write(`{"theme":"sepia","code_font":"Menlo","diff":"bad","session_group_collapsed":"bad"}`)
	if got := loadPrefs(dir); !reflect.DeepEqual(got, prefs{CodeFont: "Menlo"}) {
		t.Errorf("单项损坏时 = %+v，期望仅保留有效字段", got)
	}

	want := prefs{
		Theme: mygo.ThemeDark, Palette: "claude", UIFont: "Inter",
		CodeFont: "Menlo", HideTray: true, WorktreeDir: filepath.Join(dir, "worktrees"),
		SessionGroupOrder: []string{filepath.Join(dir, "B"), filepath.Join(dir, "A")},
		Diff:              diffPrefs{Split: true, AllFiles: true, FlatList: true, NoWrap: true},
	}
	if err := savePrefs(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir); !reflect.DeepEqual(got, want) {
		t.Errorf("读回 = %+v，期望 %+v", got, want)
	}
	// 去除重复和相对路径的目录组项。
	dup := append(slices.Clone(want.SessionGroupOrder), want.SessionGroupOrder[0], "relative")
	data, err := json.Marshal(struct {
		Paths []string `json:"session_group_order"`
	}{dup})
	if err != nil {
		t.Fatal(err)
	}
	write(string(data))
	if got := loadPrefs(dir).SessionGroupOrder; !slices.Equal(got, want.SessionGroupOrder) {
		t.Errorf("去除重复和无效目录后 = %v，期望 %v", got, want.SessionGroupOrder)
	}
}

// TestSaveSessionGroupPaths 覆盖局部写入分组偏好时保留未知字段并拒绝改写损坏文件。
func TestSaveSessionGroupPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, prefsFile)
	cwd := filepath.Join(dir, "A")
	order := []string{cwd}
	if err := saveSessionGroupPaths(dir, map[string][]string{groupOrderKey: order}); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir).SessionGroupOrder; !slices.Equal(got, order) {
		t.Fatalf("首次写入后的排序 = %v，期望 %v", got, order)
	}
	for _, content := range []string{
		`{"code_font":"Menlo","session_group_order":"bad"}`,
		`{"code_font":"Menlo",`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := saveSessionGroupPaths(dir, map[string][]string{groupOrderKey: order}); err == nil {
			t.Errorf("无效偏好 %s 的自动写入成功", content)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != content {
			t.Fatalf("无效偏好被改写为 %s，读取错误 %v", got, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"code_font":"Menlo","other":{"value":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, collapsed := range [][]string{{cwd}, nil} {
		if err := saveSessionGroupPaths(dir, map[string][]string{
			groupOrderKey: order, groupCollapsedKey: collapsed,
		}); err != nil {
			t.Fatal(err)
		}
		got := loadPrefs(dir)
		if got.CodeFont != "Menlo" || !slices.Equal(got.SessionGroupOrder, order) ||
			!slices.Equal(got.SessionGroupCollapsed, collapsed) {
			t.Fatalf("更新分组偏好 %v 后读取到 %+v", collapsed, got)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if got := string(fields["other"]); got != `{"value":1}` {
		t.Errorf("未知偏好 = %q，期望保留原值", got)
	}
}

// TestSessionGroupPreferencesMigration 验证旧目录组的顺序和收起状态在同一次写入中迁移。
func TestSessionGroupPreferencesMigration(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "项目")
	key := repositoryGroupPrefix + filepath.Join(main, ".git")
	alias := filepath.Join(dir, "主工作树别名")
	worktree := filepath.Join(dir, "工作树")
	other := filepath.Join(dir, "其他")
	absent := filepath.Join(dir, "暂无会话")
	groups := []group{
		{key: key, cwd: main, main: main, infos: []protocol.SessionInfo{
			{Cwd: worktree}, {Cwd: alias},
		}},
		{key: other, cwd: other},
	}
	cases := []struct {
		name       string
		order      []string
		collapsed  []string
		wantOrder  []string
		wantFolded []string
	}{
		{
			name:  "沿用主工作树组",
			order: []string{worktree, other, main, absent}, collapsed: []string{worktree},
			wantOrder: []string{other, key, absent},
		},
		{
			name:  "沿用主工作树的符号链接组",
			order: []string{worktree, other, alias, absent}, collapsed: []string{alias},
			wantOrder: []string{other, key, absent}, wantFolded: []string{key},
		},
		{
			name:  "沿用关联工作树组",
			order: []string{worktree, other, absent}, collapsed: []string{worktree},
			wantOrder: []string{key, other, absent}, wantFolded: []string{key},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			old := prefs{CodeFont: "Menlo", SessionGroupOrder: test.order,
				SessionGroupCollapsed: test.collapsed}
			if err := savePrefs(dir, old); err != nil {
				t.Fatal(err)
			}
			a := &App{prefs: loadPrefs(dir)}
			list := sessionList{groups: groups, realCwds: map[string]string{alias: main}}
			if !a.applySessionList(list, nil) {
				t.Fatal("迁移后应保存偏好")
			}
			if err := saveSessionGroupPaths(dir, map[string][]string{
				groupOrderKey:     a.prefs.SessionGroupOrder,
				groupCollapsedKey: a.prefs.SessionGroupCollapsed,
			}); err != nil {
				t.Fatal(err)
			}
			a.prefs = loadPrefs(dir)
			if a.prefs.CodeFont != "Menlo" || !slices.Equal(a.prefs.SessionGroupOrder, test.wantOrder) ||
				!slices.Equal(a.prefs.SessionGroupCollapsed, test.wantFolded) {
				t.Fatalf("迁移后读取到 %+v", a.prefs)
			}
			if a.applySessionList(list, nil) {
				t.Fatal("重新加载后不应再次迁移")
			}
		})
	}
}
