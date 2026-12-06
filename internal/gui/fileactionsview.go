package gui

import (
	"path"
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

func (a *App) fileCreateDialog(c *ui.Context) {
	f := a.fileCreate
	open := f != nil && f.matchesChat(a.current)
	t := c.Theme()
	compactModal(c, "file-create", &open, func() {
		title := "新建文本文件"
		hint := "例如：notes.md 或 docs/readme.md"
		if f.dir {
			title = "新建目录"
			hint = "例如：components 或 pkg/util"
		}
		ui.Text(c, title).FontSize(headingSize).Bold()
		ui.Text(c, "创建到："+shortPath(filepath.Join(f.cwd, f.parent))).Width(340).
			FontSize(captionSize).TextColor(t.TextMuted)
		create := func() { a.createEntry(f) }
		uiTextField(c, t, "create-name", &f.name, hint, f.err != "").
			AutoFocus().Width(340).Disabled(f.creating).OnSubmit(create)
		ui.Text(c, "输入相对路径，可用 / 自动创建父目录").Width(340).
			FontSize(captionSize).TextColor(t.TextMuted)
		if f.err != "" {
			ui.Text(c, f.err).Width(340).FontSize(captionSize).TextColor(t.Danger)
		}
		ui.Row(c.Key("actions")).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", f.creating, func() { a.fileCreate = nil })
			label := "创建"
			if f.creating {
				label = "正在创建…"
			}
			uiButton(c, t, btnPrimary, nil, label, f.creating, create)
		})
	})
	if !open && (f == nil || !f.creating || !f.matchesChat(a.current)) {
		a.fileCreate = nil
	}
}

func (a *App) fileRenameDialog(c *ui.Context) {
	f := a.fileRename
	open := f != nil && f.matchesChat(a.current)
	t := c.Theme()
	compactModal(c, "file-rename", &open, func() {
		ui.Text(c, "重命名").FontSize(headingSize).Bold()
		ui.Text(c, shortPath(filepath.Join(f.cwd, f.rel))).Width(340).
			FontSize(captionSize).TextColor(t.TextMuted)
		rename := func() { a.renameEntry(f) }
		uiTextField(c, t, "rename-entry", &f.name, "输入新名称", f.err != "").
			AutoFocus().Width(340).Disabled(f.busy).OnSubmit(rename)
		if f.err != "" {
			ui.Text(c, f.err).Width(340).FontSize(captionSize).TextColor(t.Danger)
		}
		ui.Row(c.Key("actions")).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", f.busy, func() { a.fileRename = nil })
			label := "保存"
			if f.busy {
				label = "重命名中…"
			}
			uiButton(c, t, btnPrimary, nil, label, f.busy, rename)
		})
	})
	if !open && (f == nil || !f.busy || !f.matchesChat(a.current)) {
		a.fileRename = nil
	}
}

func (a *App) fileDeleteDialog(c *ui.Context) {
	d := a.fileDelete
	open := d != nil && d.matchesChat(a.current)
	if !open {
		a.fileDelete = nil
		return
	}
	kind := "文件"
	if d.isDir {
		kind = "目录"
	}
	title := "删除" + kind + "“" + path.Base(d.rel) + "”？"
	msg := "“" + d.rel + "”将被移入废纸篓"
	if confirmDialog(c, "file-delete-confirm", &open, title, msg, "移入废纸篓", true) {
		a.trash(d.ch, d.rel)
		a.fileDelete = nil
		return
	}
	if !open {
		a.fileDelete = nil
	}
}
