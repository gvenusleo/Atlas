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

	if got := loadPrefs(dir); !reflect.DeepEqual(got, prefs{}) {
		t.Errorf("文件缺失时 = %+v，期望默认值", got)
	}
	write("{坏的")
	if got := loadPrefs(dir); !reflect.DeepEqual(got, prefs{}) {
		t.Errorf("文件损坏时 = %+v，期望默认值", got)
	}
	write(`{"theme": "sepia", "code_font": "Menlo"}`)
	if got := loadPrefs(dir); !reflect.DeepEqual(got, prefs{CodeFont: "Menlo"}) {
		t.Errorf("主题不认识时 = %+v，期望只有代码字体", got)
	}

	for _, content := range []string{
		`{"code_font":"Menlo"}`,
		`{"code_font":"Menlo","side_panel_layout":"tile"}`,
		`{"code_font":"Menlo","side_panel_layout":"switch"}`,
		`{"code_font":"Menlo","side_panel_layout":"unknown"}`,
	} {
		write(content)
		if got := loadPrefs(dir); !reflect.DeepEqual(got, prefs{CodeFont: "Menlo"}) {
			t.Errorf("读取 %s 得到 %+v，期望忽略旧布局字段并保留代码字体", content, got)
		}
	}

	want := prefs{
		Theme: mygo.ThemeDark, Palette: "claude", UIFont: "Inter",
		CodeFont: "Menlo", HideTray: true, WorktreeDir: filepath.Join(dir, "worktrees"),
		SessionGroupOrder: []string{filepath.Join(dir, "B"), filepath.Join(dir, "A")},
	}
	if err := savePrefs(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir); !reflect.DeepEqual(got, want) {
		t.Errorf("读回 = %+v，期望 %+v", got, want)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var order struct {
		Paths []string `json:"session_group_order"`
	}
	if err := json.Unmarshal(stored, &order); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order.Paths, want.SessionGroupOrder) {
		t.Fatalf("文件中的目录顺序 = %v，期望 %v", order.Paths, want.SessionGroupOrder)
	}
	order.Paths = append(slices.Clone(order.Paths), order.Paths[0], "relative")
	data, err := json.Marshal(order)
	if err != nil {
		t.Fatal(err)
	}
	write(string(data))
	if got := loadPrefs(dir).SessionGroupOrder; !slices.Equal(got, want.SessionGroupOrder) {
		t.Errorf("去除重复和无效目录后 = %v，期望 %v", got, want.SessionGroupOrder)
	}
}

// TestSaveSessionGroupOrder 覆盖自动写入所用的文件格式及原文件保留行为。
func TestSaveSessionGroupOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, prefsFile)
	order := []string{filepath.Join(dir, "A")}
	paths := map[string][]string{groupOrderKey: order}
	if err := saveSessionGroupPaths(dir, paths); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir).SessionGroupOrder; !slices.Equal(got, order) {
		t.Fatalf("首次写入后的排序 = %v，期望 %v", got, order)
	}
	for _, content := range []string{
		`{"code_font":"Menlo","hide_tray":true,"session_group_order":"bad edit"}`,
		`{"code_font":"Menlo",`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := saveSessionGroupPaths(dir, paths); err == nil {
			t.Errorf("无效偏好 %s 的自动写入成功", content)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Fatalf("无效偏好被改写为 %s，读取错误 %v", got, err)
		}
	}
	content := `{"code_font":"Menlo","hide_tray":true,"other":{"value":1}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveSessionGroupPaths(dir, paths); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir); got.CodeFont != "Menlo" || !got.HideTray ||
		!slices.Equal(got.SessionGroupOrder, order) {
		t.Fatalf("更新排序后的偏好 = %+v", got)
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
		t.Errorf("其他偏好 = %q，期望保留原值", got)
	}
}

func TestSaveSessionGroupCollapsed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, prefsFile)
	cwd := filepath.Join(dir, "A")
	want := prefs{CodeFont: "Menlo", SessionGroupOrder: []string{cwd}}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	fields["other"] = jsontext.Value(`true`)
	fields[groupCollapsedKey] = jsontext.Value(`"损坏的状态"`)
	data, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("收起记录损坏时读取到 %+v，期望 %+v", got, want)
	}

	for _, collapsed := range [][]string{{cwd}, nil} {
		paths := map[string][]string{groupCollapsedKey: collapsed}
		if err := saveSessionGroupPaths(dir, paths); err != nil {
			t.Fatal(err)
		}
		got := loadPrefs(dir)
		if !slices.Equal(got.SessionGroupCollapsed, collapsed) ||
			!slices.Equal(got.SessionGroupOrder, want.SessionGroupOrder) ||
			got.CodeFont != want.CodeFont {
			t.Fatalf("保存收起记录 %v 后读取到 %+v", collapsed, got)
		}
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fields = nil
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if got := string(fields["other"]); got != `true` {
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

func TestDiffPrefsPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, prefsFile)
	want := prefs{
		CodeFont: "Menlo",
		Diff: diffPrefs{
			Split:    true,
			AllFiles: true,
			FlatList: true,
			NoWrap:   true,
		},
	}
	if err := savePrefs(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("读回偏好 = %+v，期望 %+v", got, want)
	}
	// diff 字段损坏时不应影响其余字段。
	if err := os.WriteFile(path, []byte(`{"code_font":"Menlo","diff":"bad"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadPrefs(dir); got.CodeFont != "Menlo" || got.Diff != (diffPrefs{}) {
		t.Fatalf("diff 损坏时读取到 %+v", got)
	}
}
