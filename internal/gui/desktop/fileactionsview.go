package desktop

import (
	"path"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) fileCreateDialog() {
	open := ui.NewSignal(false)
	ui.Watch(func() bool {
		a.fileDlgRev.Get()
		cur := a.currentSig.Get()
		return a.fileCreate != nil && a.fileCreate.matchesChat(cur)
	}, func(want, _ bool) {
		open.Set(want)
	})
	ui.Watch(open.Get, func(v, prev bool) {
		if prev && !v {
			f := a.fileCreate
			if f == nil || !f.creating || !f.matchesChat(a.current) {
				a.fileCreate = nil
				a.bumpFileDlg()
			} else {
				open.Set(true)
			}
		}
	})
	compactModal("file-create", open, func(_ ui.Element) {
		f := a.fileCreate
		if f == nil {
			return
		}
		title, hint := "新建文本文件", "例如：notes.md 或 docs/readme.md"
		if f.dir {
			title, hint = "新建目录", "例如：components 或 pkg/util"
		}
		ui.Text(title).Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		ui.Text("创建到："+shortPath(filepath.Join(f.cwd, f.parent))).Style(
			s.Width(340), s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
		)
		create := func() { a.createEntry(f) }
		busy := func() bool {
			a.fileDlgRev.Get()
			return f.creating
		}
		hasErr := func() bool {
			a.fileDlgRev.Get()
			return f.err != ""
		}
		in := uiTextField("create-name", f.nameSig, hint, hasErr).OnSubmit(create)
		in.AutoFocus().Style(s.Width(340)).Disabled(busy)
		ui.Text("输入相对路径，可用 / 自动创建父目录").Style(
			s.Width(340), s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
		)
		ui.Show(hasErr, func() {
			ui.Text(func() string {
				a.fileDlgRev.Get()
				return f.err
			}).Style(s.Width(340), s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Key("actions").Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", busy, func() {
				a.fileCreate = nil
				a.bumpFileDlg()
			})
			label := func() string {
				a.fileDlgRev.Get()
				if f.creating {
					return "正在创建…"
				}
				return "创建"
			}
			uiButton(btnPrimary, nil, label, busy, create)
		})
	})
}

func (a *App) fileRenameDialog() {
	open := ui.NewSignal(false)
	ui.Watch(func() bool {
		a.fileDlgRev.Get()
		cur := a.currentSig.Get()
		return a.fileRename != nil && a.fileRename.matchesChat(cur)
	}, func(want, _ bool) {
		open.Set(want)
	})
	ui.Watch(open.Get, func(v, prev bool) {
		if prev && !v {
			f := a.fileRename
			if f == nil || !f.busy || !f.matchesChat(a.current) {
				a.fileRename = nil
				a.bumpFileDlg()
			} else {
				open.Set(true)
			}
		}
	})
	compactModal("file-rename", open, func(_ ui.Element) {
		f := a.fileRename
		if f == nil {
			return
		}
		ui.Text("重命名").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		ui.Text(shortPath(filepath.Join(f.cwd, f.rel))).Style(
			s.Width(340), s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
		)
		rename := func() { a.renameEntry(f) }
		busy := func() bool {
			a.fileDlgRev.Get()
			return f.busy
		}
		hasErr := func() bool {
			a.fileDlgRev.Get()
			return f.err != ""
		}
		in := uiTextField("rename-entry", f.nameSig, "输入新名称", hasErr).OnSubmit(rename)
		in.AutoFocus().Style(s.Width(340)).Disabled(busy)
		ui.Show(hasErr, func() {
			ui.Text(func() string {
				a.fileDlgRev.Get()
				return f.err
			}).Style(s.Width(340), s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Key("actions").Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", busy, func() {
				a.fileRename = nil
				a.bumpFileDlg()
			})
			label := func() string {
				a.fileDlgRev.Get()
				if f.busy {
					return "重命名中…"
				}
				return "保存"
			}
			uiButton(btnPrimary, nil, label, busy, rename)
		})
	})
}

func (a *App) fileDeleteDialog() {
	open := ui.NewSignal(false)
	ui.Watch(func() bool {
		a.fileDlgRev.Get()
		cur := a.currentSig.Get()
		return a.fileDelete != nil && a.fileDelete.matchesChat(cur)
	}, func(want, _ bool) {
		open.Set(want)
		if !want && a.fileDelete != nil {
			a.fileDelete = nil
		}
	})
	ui.Watch(open.Get, func(v, prev bool) {
		if prev && !v && a.fileDelete != nil {
			a.fileDelete = nil
			a.bumpFileDlg()
		}
	})
	title := func() string {
		a.fileDlgRev.Get()
		d := a.fileDelete
		if d == nil {
			return ""
		}
		kind := "文件"
		if d.isDir {
			kind = "目录"
		}
		return "删除" + kind + "“" + path.Base(d.rel) + "”？"
	}
	msg := func() string {
		a.fileDlgRev.Get()
		if a.fileDelete == nil {
			return ""
		}
		return "“" + a.fileDelete.rel + "”将被移入废纸篓"
	}
	confirmDialog("file-delete-confirm", open, title, msg, "移入废纸篓", true, func() {
		d := a.fileDelete
		if d != nil {
			a.fileDelete = nil
			a.bumpFileDlg()
			a.trash(d.ch, d.rel)
		}
	})
}
