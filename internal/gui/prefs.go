package gui

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
)

// 这个文件只管偏好的内容与它在磁盘上的格式；偏好怎样生效、怎样改，见 settings.go。

// prefsFile 是界面偏好的文件名，在配置目录下。
const prefsFile = "gui.json"

const sideLayoutSwitch = "switch"
const groupOrderKey = "session_group_order"

// prefs 是界面偏好，只有 gui 读写；空串表示默认：主题跟随系统，配色用 GitHub，
// 界面字体用系统的，代码字体用 monoFamily，右侧面板平铺，菜单栏显示托盘图标。
type prefs struct {
	Theme             mygo.ThemeSource `json:"theme,omitempty"`
	Palette           string           `json:"palette,omitempty"`
	UIFont            string           `json:"ui_font,omitempty"`
	CodeFont          string           `json:"code_font,omitempty"`
	HideTray          bool             `json:"hide_tray,omitzero"`
	WorktreeDir       string           `json:"worktree_dir,omitempty"`
	SidePanelLayout   string           `json:"side_panel_layout,omitempty"`
	SessionGroupOrder []string         `json:"session_group_order,omitempty"`
}

// loadPrefs 读取 dir 下的偏好。文件缺失、损坏或值不认识时用默认值，不阻止启动。
func loadPrefs(dir string) prefs {
	data, err := os.ReadFile(filepath.Join(dir, prefsFile))
	if err != nil {
		return prefs{}
	}
	var p prefs
	if json.Unmarshal(data, &p) != nil {
		// 顺序可由会话列表重建，单项损坏时仍读取其他偏好。
		var fields map[string]jsontext.Value
		if json.Unmarshal(data, &fields) != nil || len(fields[groupOrderKey]) == 0 {
			return prefs{}
		}
		delete(fields, groupOrderKey)
		data, err = json.Marshal(fields)
		p = prefs{}
		if err != nil || json.Unmarshal(data, &p) != nil {
			return prefs{}
		}
	}
	if p.Theme != mygo.ThemeLight && p.Theme != mygo.ThemeDark {
		p.Theme = ""
	}
	if p.SidePanelLayout != sideLayoutSwitch {
		p.SidePanelLayout = ""
	}
	seen := make(map[string]bool, len(p.SessionGroupOrder))
	p.SessionGroupOrder = slices.DeleteFunc(p.SessionGroupOrder, func(cwd string) bool {
		if seen[cwd] || !filepath.IsAbs(cwd) {
			return true
		}
		seen[cwd] = true
		return false
	})
	return p
}

// savePrefs 把偏好写进 dir。
func savePrefs(dir string, p prefs) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writePrefs(dir, data)
}

// saveSessionGroupOrder 只更新顺序，避免自动写入覆盖其他偏好或损坏的原文件。
func saveSessionGroupOrder(dir string, order []string) error {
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
	value, err := json.Marshal(order)
	if err != nil {
		return err
	}
	if previous := fields[groupOrderKey]; len(previous) != 0 {
		var saved []string
		if err := json.Unmarshal(previous, &saved); err != nil {
			return fmt.Errorf("无法读取 %s 中的目录组顺序：%w", path, err)
		}
		if slices.Equal(saved, order) {
			return nil
		}
	}
	fields[groupOrderKey] = value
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
