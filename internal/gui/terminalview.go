package gui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func (a *App) drawTerminalPanel(c *ui.Context, t *ui.Theme, ch *chat) {
	ui.Column(c.Key("term-card")).Grow(1).MinHeight(0).Focusable().Children(func() {
		a.terminalShortcuts(c, ch)
		a.drawTerminalTabs(c, t, ch)
		switch {
		case len(ch.terms) > 0:
			sh := ch.terms[ch.termTab]
			terminal.View(c.Key(sh.id), sh.term).Bind(&sh.focus).
				Grow(1).Padding(space2, space3, space3)
		case ch.termErr != "":
			panelError(c, t, "无法启动终端", ch.termErr, "重试", func() {
				ch.termErr = ""
				a.newTerminal(ch)
			})
		}
	})
}

func (a *App) terminalShortcuts(c *ui.Context, ch *chat) {
	c.OnShortcut(ui.Cmd, ui.KeyT, func() { a.newTerminal(ch) })
	c.OnShortcut(ui.Cmd, ui.KeyW, func() {
		if len(ch.terms) > 0 && a.closeTermConfirm == nil {
			a.requestCloseTerms(ch, []*shell{ch.terms[ch.termTab]})
		}
	})
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft, func() { stepTermTab(ch, -1) })
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight, func() { stepTermTab(ch, 1) })
}

func stepTermTab(ch *chat, delta int) {
	if len(ch.terms) < 2 {
		return
	}
	n := len(ch.terms)
	ch.termTab = (ch.termTab + delta%n + n) % n
	ch.termBar.reveal = ch.terms[ch.termTab].id
	ch.focusTerm()
}

func termTabLabel(i int, sh *shell) string {
	if title := strings.TrimSpace(sh.term.Title()); title != "" {
		return truncate(title, 20)
	}
	if base := filepath.Base(sh.term.Dir()); base != "" && base != "." {
		return base
	}
	return "终端 " + strconv.Itoa(i+1)
}

func (a *App) drawTerminalTabs(c *ui.Context, t *ui.Theme, ch *chat) {
	items := make([]tabItem, len(ch.terms))
	for i, sh := range ch.terms {
		items[i] = tabItem{
			id: sh.id, label: termTabLabel(i, sh),
			closeLabel: "关闭终端",
			pick: func() {
				ch.termTab, ch.termBar.reveal = i, sh.id
				ch.focusTerm()
			},
			close: func() { a.requestCloseTerms(ch, []*shell{sh}) },
			menu:  func(m *ui.Menu) func() { return a.buildTerminalTabMenu(m, ch, sh) },
		}
	}
	ui.Row(c).Height(tabBarHeight(c)).Shrink(0).AlignItems(ui.Center).Gap(space1/2).
		Padding(0, tabInset).DragWindow().
		Children(func() {
			a.tabStrip(c, t, "term", items, ch.termTab, &ch.termBar, ch.moveTerm)
			iconButton(c.Key("new-terminal"), t, plusIcon, "新建终端 (⌘T)", barButton,
				func() { a.newTerminal(ch) })
			ui.Box(c).Grow(1).MinWidth(0)
			a.inspectorActions(c, t, ch)
		})
}

func (a *App) buildTerminalTabMenu(m *ui.Menu, ch *chat, sh *shell) func() {
	switch {
	case m.Item("清屏").Shortcut(ui.Cmd, ui.KeyK).Chosen():
		return func() {
			sh.term.ClearScreen()
			sh.term.ClearScrollback()
		}
	case m.Item("关闭").Shortcut(ui.Cmd, ui.KeyW).Chosen():
		return func() { a.requestCloseTerms(ch, []*shell{sh}) }
	case m.Item("关闭其他终端").Disabled(len(ch.terms) < 2).Chosen():
		return func() {
			others := slices.DeleteFunc(slices.Clone(ch.terms), func(other *shell) bool {
				return other == sh
			})
			a.requestCloseTerms(ch, others)
		}
	case m.Item("关闭全部终端").Chosen():
		return func() { a.requestCloseTerms(ch, ch.terms) }
	}
	return nil
}

func (a *App) drawCloseTerminalDialog(c *ui.Context) {
	req := a.closeTermConfirm
	if req == nil {
		return
	}
	open := true
	if confirmDialog(c, "close-term-confirm", &open,
		"关闭 "+req.label+"？", "关闭后会终止该终端内仍在运行的进程", "关闭终端", true) {
		req.ch.closeSelectedTerms(req.terms)
	}
	if !open {
		a.closeTermConfirm = nil
	}
}
