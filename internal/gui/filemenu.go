package gui

import (
	"path"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func pathItems(m *ui.Menu, cwd, rel string, exists bool) {
	abs := filepath.Join(cwd, rel)
	m.Submenu("复制", func(m *ui.Menu) {
		if m.Item("文件名").Chosen() {
			mygo.Clipboard.WriteText(path.Base(rel))
		}
		if m.Item("相对路径").Chosen() {
			mygo.Clipboard.WriteText(rel)
		}
		if m.Item("绝对路径").Chosen() {
			mygo.Clipboard.WriteText(abs)
		}
	})
	if m.Item(revealLabel()).Disabled(!exists).Chosen() {
		mygo.Shell.ShowItemInFolder(abs)
	}
}

func (a *App) pathMenu(ch *chat, rel string) func(*ui.Menu) {
	return func(m *ui.Menu) {
		dir := rel
		if !ch.files.isDir[rel] {
			dir = path.Dir(rel)
		}
		a.createItems(m, ch, dir)
		m.Separator()
		pathItems(m, ch.cwd, rel, true)
		m.Separator()
		if m.Item("重命名…").Shortcut(ui.Cmd, ui.KeyR).Chosen() {
			a.beginFileRename(ch, rel)
		}
		if m.Item("删除…").Shortcut(ui.Cmd, ui.KeyBackspace).Chosen() {
			a.beginFileDelete(ch, rel)
		}
	}
}

func (a *App) createItems(m *ui.Menu, ch *chat, dir string) {
	if m.Item("新建目录…").Chosen() {
		a.beginFileCreate(ch, dir, true)
	}
	if m.Item("新建文本文件…").Chosen() {
		a.beginFileCreate(ch, dir, false)
	}
}

func (a *App) trash(ch *chat, rel string) {
	abs := filepath.Join(ch.cwd, rel)
	if a.wt.recoveries[ch.id].Root != "" || a.worktreeBlocked(abs) {
		a.toast = "工作树不可用，请稍后再试或先恢复工作树"
		return
	}
	if err := mygo.Shell.TrashItem(abs); err != nil {
		a.toast = "删除失败：" + err.Error()
		return
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	if ch.files != nil {
		a.readDir(ch, dir)
	}
	a.loadPaths(ch)
	a.toast = "已将“" + path.Base(rel) + "”移入废纸篓"
}
