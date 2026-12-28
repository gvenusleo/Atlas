package desktop

import (
	"fmt"
	"maps"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type unsavedAsk struct {
	ch   *chat
	tabs []*fileTab
	open *ui.Signal[bool]
	rev  *ui.Signal[int]
}

func newUnsavedAsk() unsavedAsk {
	return unsavedAsk{
		open: ui.NewSignal(false),
		rev:  ui.NewSignal(0),
	}
}

func (p *unsavedAsk) reset() {
	p.ch = nil
	p.tabs = nil
	if p.open != nil {
		p.open.Set(false)
	}
	bump(p.rev)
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
			if p.open != nil {
				p.open.Set(true)
			}
			bump(p.rev)
			return
		}
		p.ch.files.removeTab(tb)
		p.tabs = p.tabs[1:]
	}
	if p.ch != nil && p.ch.files != nil && len(p.ch.files.tabs) > 0 && p.ch.filesOpen() {
		a.syncTab(p.ch.files.tabs[p.ch.files.active])
	}
	if p.ch != nil && p.ch.filesOpen() {
		p.ch.files.focus.Focus()
	}
	p.reset()
}

func (a *App) finishClosingTab(message string) {
	p := &a.unsaved
	if message != "" {
		a.showToast(relOrAbs(p.ch.cwd, p.tabs[0].path) + "：" + message)
	}
	if message != "" || a.current != p.ch || a.showTasks {
		p.reset()
		return
	}
	p.ch.files.removeTab(p.tabs[0])
	p.tabs = p.tabs[1:]
	a.continueClosingTabs()
}

func (a *App) unsavedDialog() {
	p := &a.unsaved
	ui.Watch(func() bool {
		p.rev.Get()
		return p.open.Get() && (a.currentSig.Get() != p.ch || a.showTasksSig.Get())
	}, func(left, _ bool) {
		if left && p.open.Peek() {
			p.reset()
		}
	})
	ui.Watch(p.open.Get, func(open, prev bool) {
		if prev && !open && p.ch != nil && len(p.tabs) > 0 && !p.tabs[0].saving {
			p.reset()
		}
	})
	compactModal("unsaved-file", p.open, func(_ ui.Element) {
		lastTitle := ""
		ui.Text(func() string {
			p.rev.Get()
			if p.ch != nil && len(p.tabs) > 0 {
				lastTitle = "要保存“" + relOrAbs(p.ch.cwd, p.tabs[0].path) + "”的修改吗？"
			}
			return lastTitle
		}).Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		ui.Text("不保存的话，这些修改会丢掉").Style(s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, func() { p.reset() }).
				AutoFocus()
			uiButton(btnDanger, nil, "不保存", false, func() { a.finishClosingTab("") })
			uiButton(btnPrimary, nil, "保存", false, func() {
				if p.ch == nil || len(p.tabs) == 0 {
					return
				}
				ch, tb := p.ch, p.tabs[0]
				p.open.Set(false)
				a.saveTab(ch, tb, a.finishClosingTab)
			})
		})
	})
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

func (a *App) setQuitDirty(n int) {
	if a.quitDirtySig != nil {
		a.quitDirtySig.Set(n)
	}
}

func (a *App) confirmQuit(e *mygo.QuitEvent) {
	if e.SessionEnding {
		return
	}
	if n := a.dirtyTabs(); n > 0 && !a.discardOK {
		e.PreventDefault()
		a.post(func() {
			a.setQuitDirty(n)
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
		a.settings.confirmQuit = true
		if a.settings.closeConfirmOpen != nil {
			a.settings.closeConfirmOpen.Set(true)
		}
		a.bumpSettings()
	}
}

func (a *App) quitDialog() {
	open := ui.NewSignal(false)
	ui.Watch(a.quitDirtySig.Get, func(n, _ int) { open.Set(n > 0) })
	ui.Watch(open.Get, func(v, prev bool) {
		if prev && !v && a.quitDirtySig.Peek() != 0 {
			a.setQuitDirty(0)
		}
	})
	compactModal("quit-unsaved", open, func(_ ui.Element) {
		lastCount := 0
		ui.Text(func() string {
			if n := a.quitDirtySig.Get(); n > 0 {
				lastCount = n
			}
			return fmt.Sprintf("有 %d 个文件的修改还没保存", lastCount)
		}).Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		ui.Text("退出前可以全部保存，或直接丢弃未保存的修改").
			Style(s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, func() { a.setQuitDirty(0) }).
				AutoFocus()
			uiButton(btnDanger, nil, "丢弃修改并退出", false, func() {
				a.setQuitDirty(0)
				a.discardOK = true
				mygo.App.Quit()
			})
			uiButton(btnPrimary, nil, "全部保存并退出", false, func() {
				a.saveAllAndQuit()
			})
		})
	})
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
		a.setQuitDirty(0)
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
					a.setQuitDirty(0)
					a.showToast("部分文件未能保存，请先处理冲突或错误")
					return
				}
				a.setQuitDirty(0)
				mygo.App.Quit()
			}
		})
	}
}
