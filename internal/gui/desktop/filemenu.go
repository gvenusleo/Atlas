package desktop

import (
	"path"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *App) pathItems(m *ui.Menu, cwd, rel string, exists bool) {
	abs := filepath.Join(cwd, rel)
	m.Submenu("复制", func(m *ui.Menu) {
		m.Item("文件名").OnClick(func() {
			mygo.Clipboard.WriteText(path.Base(rel))
		})
		m.Item("相对路径").OnClick(func() {
			mygo.Clipboard.WriteText(rel)
		})
		m.Item("绝对路径").OnClick(func() {
			mygo.Clipboard.WriteText(abs)
		})
	})
	m.Item(revealLabel()).Disabled(!exists).OnClick(func() {
		a.revealItem(abs)
	})
}

func (a *App) pathMenu(ch *chat, rel string) func(*ui.Menu) {
	return func(m *ui.Menu) {
		dir := rel
		if !ch.files.isDir[rel] {
			dir = path.Dir(rel)
		}
		a.createItems(m, ch, dir)
		m.Separator()
		a.pathItems(m, ch.cwd, rel, true)
		m.Separator()
		m.Item("重命名…").Shortcut(ui.Cmd, ui.KeyR).OnClick(func() {
			a.beginFileRename(ch, rel)
		})
		m.Item("删除…").Shortcut(ui.Cmd, ui.KeyBackspace).OnClick(func() {
			a.beginFileDelete(ch, rel)
		})
	}
}

func (a *App) createItems(m *ui.Menu, ch *chat, dir string) {
	m.Item("新建目录…").OnClick(func() {
		a.beginFileCreate(ch, dir, true)
	})
	m.Item("新建文本文件…").OnClick(func() {
		a.beginFileCreate(ch, dir, false)
	})
}

func (a *App) trash(ch *chat, rel string) {
	abs := filepath.Join(ch.cwd, rel)
	if a.wt.recoveries[ch.id].Root != "" || a.worktreeBlocked(abs) {
		a.showToast("工作树不可用，请稍后再试或先恢复工作树")
		return
	}
	if err := mygo.Shell.TrashItem(abs); err != nil {
		a.showToast("删除失败：" + err.Error())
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
	a.showToast("已将“" + path.Base(rel) + "”移入废纸篓")
}
