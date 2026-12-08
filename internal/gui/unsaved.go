package gui

import (
	"fmt"
	"maps"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type unsavedAsk struct {
	ch   *chat
	tabs []*fileTab
	open bool
}

func (a *App) closeFileTab(ch *chat, tb *fileTab) {
	a.closeFileTabs(ch, func(tab *fileTab) bool { return tab == tb })
}

func (a *App) closeFileTabs(ch *chat, match func(*fileTab) bool) {
	if a.unsaved.ch != nil {
		return
	}
	a.unsaved.ch = ch
	for _, tb := range ch.files.tabs {
		if match(tb) {
			a.unsaved.tabs = append(a.unsaved.tabs, tb)
		}
	}
	a.continueClosingTabs()
}

func (a *App) continueClosingTabs() {
	p := &a.unsaved
	for len(p.tabs) != 0 {
		tb := p.tabs[0]
		if tb.saving {
			a.finishClosingTab("文件正在保存，请保存完成后重试")
			return
		}
		if tb.dirty() {
			p.open = true
			return
		}
		p.ch.files.removeTab(tb)
		p.tabs = p.tabs[1:]
	}
	if p.ch != nil && p.ch.filesOpen() {
		p.ch.files.focus.Focus()
	}
	*p = unsavedAsk{}
}

func (a *App) finishClosingTab(message string) {
	p := &a.unsaved
	if message != "" {
		a.toast = relOrAbs(p.ch.cwd, p.tabs[0].path) + "：" + message
	}
	if message != "" || a.current != p.ch || a.showTasks {
		*p = unsavedAsk{}
		return
	}
	p.ch.files.removeTab(p.tabs[0])
	p.tabs = p.tabs[1:]
	a.continueClosingTabs()
}

func (a *App) unsavedDialog(c *ui.Context) {
	p := &a.unsaved
	if !p.open {
		return
	}
	if a.current != p.ch || a.showTasks {
		*p = unsavedAsk{}
		return
	}
	t := c.Theme()
	tb := p.tabs[0]
	compactModal(c, "unsaved-file", &p.open, func() {
		if !p.open {
			return
		}
		name := relOrAbs(p.ch.cwd, tb.path)
		ui.Text(c, "要保存“"+name+"”的修改吗？").FontSize(headingSize).Bold()
		ui.Text(c, "不保存的话，这些修改会丢掉").FontSize(uiSize).TextColor(t.TextMuted)
		ui.Row(c).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", false, func() { *p = unsavedAsk{} }).
				AutoFocus()
			uiButton(c, t, btnDanger, nil, "不保存", false, func() { a.finishClosingTab("") })
			uiButton(c, t, btnPrimary, nil, "保存", false, func() {
				p.open = false
				a.saveTab(p.ch, tb, a.finishClosingTab)
			})
		})
	})
	if !p.open {
		*p = unsavedAsk{}
	}
}

func (a *App) allOpenChats() []*chat {
	chats := slices.Collect(maps.Values(a.chats))
	if a.current != nil && !slices.Contains(chats, a.current) {
		chats = append(chats, a.current)
	}
	return chats
}

func (a *App) dirtyTabs() int {
	n := 0
	for _, ch := range a.allOpenChats() {
		n += ch.dirtyTabs()
	}
	return n
}

func (a *App) confirmQuit(e *mygo.QuitEvent) {
	if e.SessionEnding {
		return
	}
	if n := a.dirtyTabs(); n > 0 && !a.discardOK {
		e.PreventDefault()
		a.win.Update(func() {
			a.quitDirty = n
			a.reveal()
		})
		return
	}
	if win := a.settingsWin; win != nil && !a.settings.forceClose && a.settingsHasUnsaved() {
		e.PreventDefault()
		win.Show()
		win.Focus()
		if a.settings.global.saving {
			a.discardOK = false
			a.toastSettingsError("正在保存全局指令，请稍候再退出")
			return
		}
		a.settings.closeConfirmOpen, a.settings.confirmQuit = true, true
		win.Invalidate()
	}
}

func (a *App) quitDialog(c *ui.Context) {
	if a.quitDirty == 0 {
		return
	}
	t := c.Theme()
	open := true
	compactModal(c, "quit-unsaved", &open, func() {
		title := fmt.Sprintf("有 %d 个文件的修改还没保存", a.quitDirty)
		ui.Text(c, title).FontSize(headingSize).Bold()
		ui.Text(c, "退出前可以全部保存，或直接丢弃未保存的修改").
			FontSize(uiSize).TextColor(t.TextMuted)
		ui.Row(c).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", false, func() { a.quitDirty = 0 }).
				AutoFocus()
			uiButton(c, t, btnDanger, nil, "丢弃修改并退出", false, func() {
				a.quitDirty = 0
				a.discardOK = true
				mygo.App.Quit()
			})
			uiButton(c, t, btnPrimary, nil, "全部保存并退出", false, func() {
				a.saveAllAndQuit()
			})
		})
	})
	if !open {
		a.quitDirty = 0
	}
}

func (a *App) saveAllAndQuit() {
	type target struct {
		ch *chat
		tb *fileTab
	}
	var pending []target
	for _, ch := range a.allOpenChats() {
		if ch.files == nil {
			continue
		}
		for _, tb := range ch.files.tabs {
			if tb.dirty() {
				pending = append(pending, target{ch: ch, tb: tb})
			}
		}
	}
	if len(pending) == 0 {
		a.quitDirty = 0
		mygo.App.Quit()
		return
	}
	left := len(pending)
	failed := false
	for _, item := range pending {
		a.saveTab(item.ch, item.tb, func(msg string) {
			left--
			if msg != "" {
				failed = true
			}
			if left == 0 {
				if failed || a.dirtyTabs() > 0 {
					a.quitDirty = 0
					a.toast = "部分文件未能保存，请先处理冲突或错误"
					return
				}
				a.quitDirty = 0
				mygo.App.Quit()
			}
		})
	}
}
