package desktop

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) drawTerminalPanel(ch *chat) {
	card := ui.Column().Key("term-card").Style(s.Grow(1), s.MinHeight(0)).Focusable()
	card.OnShortcut(ui.Cmd, ui.KeyT, func() { a.newTerminal(ch) }).
		OnShortcut(ui.Cmd, ui.KeyF, func() {
			if len(ch.terms) > 0 && ch.termTab >= 0 && ch.termTab < len(ch.terms) {
				sh := ch.terms[ch.termTab]
				openFindBar(sh.findOpen, &sh.findField)
			}
		}).
		OnShortcut(ui.Cmd, ui.KeyW, func() {
			if len(ch.terms) > 0 && ch.termTab >= 0 && ch.termTab < len(ch.terms) {
				a.requestCloseTerms(ch, []*shell{ch.terms[ch.termTab]})
			}
		}).
		OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft, func() { stepTermTab(ch, -1) }).
		OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight, func() { stepTermTab(ch, 1) })

	card.Children(func() {
		a.drawTerminalTabs(ch)
		activeShell := func() *shell {
			list := ch.termTabsSig.Get()
			idx := ch.termActiveSig.Get()
			if idx >= 0 && idx < len(list) {
				return list[idx]
			}
			return nil
		}
		ui.DynamicOn(activeShell, func(sh *shell) {
			if sh != nil {
				drawTerminalPane(sh)
				return
			}
			ui.Show(func() bool { return ch.termErrSig.Get() != "" }, func() {
				panelError("无法启动终端", ch.termErrSig, "重试", func() {
					setSig(ch.termErrSig, "")
					a.newTerminal(ch)
				})
			})
		})
	})
}

func drawTerminalPane(sh *shell) {
	ui.Watch(sh.findOpen.Get, func(open, _ bool) {
		if !open {
			sh.term.EndSearch()
			if sh.el != (ui.Element{}) {
				sh.el.Focus()
			}
		} else if q := sh.findQuery.Peek(); q != "" {
			sh.term.Search(q)
		}
	})
	ui.Watch(sh.findQuery.Get, func(q, _ string) {
		if sh.findOpen.Peek() {
			sh.term.Search(q)
		}
	})
	ui.Watch(sh.findCurrent.Get, func(cur, prev int) {
		if cur == sh.findSynced || !sh.findOpen.Peek() {
			return
		}
		n := sh.findTotal.Peek()
		if n <= 1 {
			return
		}
		sh.findSynced = cur
		if (prev+1)%n == cur {
			sh.term.SearchNext()
		} else {
			sh.term.SearchPrevious()
		}
	})
	ui.Column().Key(sh.id).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		atlasFindBar(sh.findOpen, sh.findQuery, &sh.findField, sh.findTotal.Get, sh.findCurrent)
		terminal.View(sh.term).Ref(&sh.el).
			Style(s.Grow(1), s.MinHeight(0), s.Padding(space2, space3, space3, space3))
	})
}

func stepTermTab(ch *chat, delta int) {
	if len(ch.terms) < 2 {
		return
	}
	n := len(ch.terms)
	ch.termTab = (ch.termTab + delta%n + n) % n
	ch.syncTerms()
	ui.Flush()
	ch.focusTerm()
}

func termTabLabel(ch *chat, sh *shell) string {
	if title := strings.TrimSpace(sh.titleSig.Get()); title != "" {
		return truncate(title, 20)
	}
	dir := sh.dirSig.Get()
	if dir == "" {
		dir = sh.term.Dir()
	}
	if base := filepath.Base(dir); base != "" && base != "." {
		return base
	}
	idx := slices.Index(ch.termTabsSig.Get(), sh)
	return "终端 " + strconv.Itoa(max(idx, 0)+1)
}

func (a *App) drawTerminalTabs(ch *chat) {
	ui.Row().Style(
		tabBarHeightAttr(), s.NoShrink(true), s.Align(s.Center),
		s.Gap(space1/2), s.Padding(0, tabInset),
	).DragWindow().Children(func() {
		tabStrip("term", ch.termTabsSig, ch.termActiveSig, tabSpec[*shell]{
			id:         func(sh *shell) int { return sh.id },
			label:      func(sh *shell) string { return termTabLabel(ch, sh) },
			statusDot:  termStatusColor,
			closeLabel: "关闭终端",
			onPick: func(idx int) {
				ch.termTab = idx
				ui.Flush()
				ch.focusTerm()
			},
			onClose: func(idx int) {
				if idx >= 0 && idx < len(ch.terms) {
					a.requestCloseTerms(ch, []*shell{ch.terms[idx]})
				}
			},
			onReorder: ch.moveTerm,
			menu: func(sh *shell) func(*ui.Menu) {
				return func(m *ui.Menu) { a.buildTerminalTabMenu(m, ch, sh) }
			},
		})
		iconButton(plusIcon, "新建终端 (⌘T)", barButton, func() {
			a.newTerminal(ch)
		}).Key("new-term")
		ui.Box().Style(s.Grow(1), s.MinWidth(0))
		a.inspectorActions(ch)
	})
}

func termStatusColor(sh *shell) (s.Color, bool) {
	if sh == nil || sh.statusSig == nil {
		return s.Color{}, false
	}
	switch sh.statusSig.Get() {
	case terminal.ProgramBlocked:
		return s.Palette.Warning, true
	case terminal.ProgramError:
		return s.Palette.Danger, true
	case terminal.ProgramWorking:
		return s.Palette.Accent, true
	default:
		return s.Color{}, false
	}
}

func (a *App) buildTerminalContextMenu(m *ui.Menu, ch *chat, sh *shell) {
	m.Separator()
	m.Item("查找…").Shortcut(ui.Cmd, ui.KeyF).OnClick(func() {
		openFindBar(sh.findOpen, &sh.findField)
	})
	m.Item("新建终端").Shortcut(ui.Cmd, ui.KeyT).OnClick(func() {
		a.newTerminal(ch)
	})
	m.Item("关闭终端").Shortcut(ui.Cmd, ui.KeyW).OnClick(func() {
		a.requestCloseTerms(ch, []*shell{sh})
	})
}

func (a *App) buildTerminalTabMenu(m *ui.Menu, ch *chat, sh *shell) {
	m.Item("清屏").Shortcut(ui.Cmd, ui.KeyK).OnClick(func() {
		sh.term.ClearScreen()
		sh.term.ClearScrollback()
	})
	m.Item("关闭").Shortcut(ui.Cmd, ui.KeyW).OnClick(func() {
		a.requestCloseTerms(ch, []*shell{sh})
	})
	m.Item("关闭其他终端").Disabled(len(ch.terms) < 2).OnClick(func() {
		others := slices.DeleteFunc(slices.Clone(ch.terms), func(other *shell) bool {
			return other == sh
		})
		a.requestCloseTerms(ch, others)
	})
	m.Item("关闭全部终端").OnClick(func() {
		a.requestCloseTerms(ch, slices.Clone(ch.terms))
	})
}

func (a *App) termCloseDialog() {
	tc := &a.termClose
	ui.Watch(tc.open.Get, func(open, prev bool) {
		if prev && !open {
			tc.ch, tc.terms, tc.running = nil, nil, 0
		}
	})
	title := func() string {
		tc.rev.Get()
		if len(tc.terms) <= 1 {
			return "关闭正在运行的终端？"
		}
		return fmt.Sprintf("关闭 %d 个终端？", len(tc.terms))
	}
	msg := func() string {
		tc.rev.Get()
		if len(tc.terms) <= 1 {
			return "该终端仍有命令正在运行，关闭将中断当前进程"
		}
		return fmt.Sprintf("其中 %d 个终端仍有命令正在运行，关闭将中断当前进程", tc.running)
	}
	action := func() string {
		tc.rev.Get()
		if len(tc.terms) <= 1 {
			return "关闭终端"
		}
		return "全部关闭"
	}
	confirmDialog("close-terminal", tc.open, title, msg, action, true, a.confirmCloseTerms)
}
