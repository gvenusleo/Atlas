package desktop

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

// 这个文件只管偏好的内容与它在磁盘上的格式；偏好怎样生效、怎样改，见 settings.go。

// prefsFile 是界面偏好的文件名，在配置目录下。
const prefsFile = "gui.json"

const (
	sidebarPrefsKey   = "sidebar"
	viewFoldPrefix    = "view:"
	groupOrderKey     = "session_group_order"
	groupCollapsedKey = "session_group_collapsed"
	diffPrefsKey      = "diff"
	remotePrefsKey    = "remote"
)

// remotePrefs 是桌面端远程连接偏好；零值表示关闭、使用默认端口监听局域网。
type remotePrefs struct {
	Enabled     bool     `json:"enabled,omitzero"`
	Port        int      `json:"port,omitzero"`
	CustomURLs  []string `json:"custom_urls,omitempty"`
	SelectedURL string   `json:"selected_url,omitempty"`
}

func (r remotePrefs) effectivePort() int {
	if r.Port <= 0 || r.Port > 65535 {
		return ws.DefaultPort
	}
	return r.Port
}

// diffPrefs 是设置页里更改面板的全局默认视图偏好；零值即默认行为（合并对比、
// 单文件切换、目录树、自动换行），首次打开会话的更改面板时继承，会话内调整互不影响。
type diffPrefs struct {
	Split    bool `json:"split,omitzero"`
	AllFiles bool `json:"all_files,omitzero"`
	FlatList bool `json:"flat_list,omitzero"`
	NoWrap   bool `json:"no_wrap,omitzero"`
}

// prefs 是界面偏好，只有 gui 读写；空串表示默认：主题跟随系统，配色用 Atlas，
// 界面字体用系统的，代码字体用 monoFamily，菜单栏显示托盘图标。
type prefs struct {
	Theme                 mygo.ThemeSource `json:"theme,omitempty"`
	Palette               string           `json:"palette,omitempty"`
	UIFont                string           `json:"ui_font,omitempty"`
	CodeFont              string           `json:"code_font,omitempty"`
	HideTray              bool             `json:"hide_tray,omitzero"`
	WorktreeDir           string           `json:"worktree_dir,omitempty"`
	Sidebar               kit.SidebarView  `json:"sidebar,omitzero"`
	SessionGroupOrder     []string         `json:"session_group_order,omitempty"`
	SessionGroupCollapsed []string         `json:"session_group_collapsed,omitempty"`
	Diff                  diffPrefs        `json:"diff,omitzero"`
	Remote                remotePrefs      `json:"remote,omitzero"`
}

// loadPrefs 读取 dir 下的偏好。文件缺失、损坏或值不认识时用默认值，不阻止启动。
func loadPrefs(dir string) prefs {
	data, err := os.ReadFile(filepath.Join(dir, prefsFile))
	if err != nil {
		return prefs{}
	}
	var p prefs
	if json.Unmarshal(data, &p) != nil {
		// 目录组偏好可独立恢复，单项损坏时仍读取其余字段。
		var fields map[string]jsontext.Value
		if json.Unmarshal(data, &fields) != nil {
			return prefs{}
		}
		for _, key := range []string{groupOrderKey, groupCollapsedKey} {
			var paths []string
			if value, ok := fields[key]; ok && json.Unmarshal(value, &paths) != nil {
				delete(fields, key)
			}
		}
		if value, ok := fields[sidebarPrefsKey]; ok {
			var v kit.SidebarView
			if json.Unmarshal(value, &v) != nil {
				delete(fields, sidebarPrefsKey)
			}
		}
		if value, ok := fields[diffPrefsKey]; ok {
			var d diffPrefs
			if json.Unmarshal(value, &d) != nil {
				delete(fields, diffPrefsKey)
			}
		}
		if value, ok := fields[remotePrefsKey]; ok {
			var r remotePrefs
			if json.Unmarshal(value, &r) != nil {
				delete(fields, remotePrefsKey)
			}
		}
		data, err = json.Marshal(fields)
		p = prefs{}
		if err != nil || json.Unmarshal(data, &p) != nil {
			return prefs{}
		}
	}
	if p.Theme != mygo.ThemeLight && p.Theme != mygo.ThemeDark {
		p.Theme = ""
	}
	p.SessionGroupOrder = validGroupPaths(p.SessionGroupOrder, false)
	p.SessionGroupCollapsed = validGroupPaths(p.SessionGroupCollapsed, true)
	p.Remote.CustomURLs = cleanSavedRemoteURLs(p.Remote.CustomURLs)
	p.Remote.SelectedURL = strings.TrimSpace(p.Remote.SelectedURL)
	return p
}

func cleanSavedRemoteURLs(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		norm, err := normalizeCustomRemoteURL(item)
		if err != nil || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// 非项目组只保存折叠偏好，不参与目录迁移与排序。
func validGroupPaths(paths []string, folds bool) []string {
	seen := make(map[string]bool, len(paths))
	return slices.DeleteFunc(paths, func(path string) bool {
		view := folds && strings.HasPrefix(path, viewFoldPrefix)
		if seen[path] || !view && !filepath.IsAbs(strings.TrimPrefix(path, repositoryGroupPrefix)) {
			return true
		}
		seen[path] = true
		return false
	})
}

// savePrefs 把偏好写进 dir。
func savePrefs(dir string, p prefs) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writePrefs(dir, data)
}

// saveSessionGroupPaths 同时保存分组偏好，保留其他字段和无法读取的原文件。
func saveSessionGroupPaths(dir string, pathsByKey map[string][]string) error {
	path := filepath.Join(dir, prefsFile)
	fields := make(map[string]jsontext.Value)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
			return fmt.Errorf("无法读取 %s 中的偏好", path)
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	changed := false
	for key, paths := range pathsByKey {
		if previous, ok := fields[key]; ok {
			var saved []string
			err := json.Unmarshal(previous, &saved)
			if err != nil && key == groupOrderKey {
				return fmt.Errorf("无法读取 %s 中的目录组顺序：%w", path, err)
			}
			if err == nil && slices.Equal(saved, paths) {
				continue
			}
		}
		value, err := json.Marshal(paths)
		if err != nil {
			return err
		}
		fields[key] = value
		changed = true
	}
	if !changed {
		return nil
	}
	data, err = json.Marshal(fields)
	if err != nil {
		return err
	}
	return writePrefs(dir, data)
}

// writePrefs 先写同目录的临时文件再改名，读者不会看到写了一半的文件。
func writePrefs(dir string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gui-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // 改名成功之后它已经不在了
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, prefsFile))
	}
	return err
}

// uiFamily 是界面用的字体族：选了字体就用它，缺的字形退回系统界面字体；空表示系统的。
func (p prefs) uiFamily() string {
	if p.UIFont == "" {
		return ""
	}
	return p.UIFont + ", system-ui"
}

// codeFamily 是代码用的字体族：选了字体就用它，缺的字形退回系统等宽字体。
func (p prefs) codeFamily() string {
	if p.CodeFont == "" {
		return monoFamily
	}
	return p.CodeFont + ", monospace"
}
