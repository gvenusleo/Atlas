package gui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/shellenv"
)

type shell struct {
	id          int
	term        *terminal.Terminal
	titleSig    *ui.Signal[string]
	dirSig      *ui.Signal[string]
	findOpen    *ui.Signal[bool]
	findQuery   *ui.Signal[string]
	findCurrent *ui.Signal[int]
	findTotal   *ui.Signal[int]
	findSynced  int // 上次由 Ghostty OnSearch 同步的 0-based 序号，避免回调与 Watch 互触发
	el          ui.Element
}

func (a *App) toggleTerminal() { a.togglePanel(termPanel) }

func (a *App) newTerminal(ch *chat) { a.newTerminalWith(ch, nil, nil) }

func (a *App) newTerminalWith(ch *chat, command []string, extraEnv map[string]string) {
	a.shells++
	if a.worktreeBlocked(ch.cwd) || a.wt.recoveries[ch.id].Root != "" {
		setSig(ch.termErrSig, "工作树不可用，请恢复后再打开终端")
		return
	}
	if info, err := os.Stat(ch.cwd); err != nil || !info.IsDir() {
		setSig(ch.termErrSig, "工作目录不可用，请先恢复工作目录")
		return
	}
	sh := &shell{
		id:          a.shells,
		titleSig:    ui.NewSignal(""),
		dirSig:      ui.NewSignal(ch.cwd),
		findOpen:    ui.NewSignal(false),
		findQuery:   ui.NewSignal(""),
		findCurrent: ui.NewSignal(0),
		findTotal:   ui.NewSignal(0),
	}
	opts := terminal.Options{
		Dir:              ch.cwd,
		Font:             termFont,
		Theme:            termTheme(activeScheme.light, activeScheme.lightANSI),
		DarkTheme:        termTheme(activeScheme.dark, activeScheme.darkANSI),
		MinimumContrast:  termContrast,
		ShellIntegration: true,
		OnTitle: func(title string) {
			a.win.Update(func() { sh.titleSig.Set(title) })
		},
		OnDirChange: func(dir string) {
			a.win.Update(func() { sh.dirSig.Set(dir) })
		},
		OnSearch: func(st terminal.SearchStatus) {
			a.win.Update(func() {
				sh.findTotal.Set(st.Total)
				idx := max(st.Selected-1, 0)
				sh.findSynced = idx
				sh.findCurrent.Set(idx)
			})
		},
		OnExit: func(int) { a.win.Update(ch.pruneTerms) },
		// 1.0 中终端按键先于全局 Shortcut 派发给 PTY，须在 OnKey 中抢先拦截应用级快捷键。
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			return a.handleTerminalKey(ch, sh, mods, key)
		},
		// ⌘+点击（非 macOS 为 Ctrl+点击）终端里的文件路径时，直接在右侧文件面板定位打开。
		OpenLink: func(link string) bool {
			return a.openTerminalLink(ch, sh, link)
		},
	}
	if len(command) > 0 {
		env := shellenv.Merge(extraEnv)
		bin, err := shellenv.LookPath(command[0], env)
		if err != nil {
			setSig(ch.termErrSig, fmt.Sprintf("找不到登录命令 %q：%v", command[0], err))
			return
		}
		opts.Command = append([]string{bin}, command[1:]...)
		opts.Env = env
		opts.ShellIntegration = false
	}
	term, err := terminal.New(opts)
	if err != nil {
		setSig(ch.termErrSig, err.Error())
		return
	}
	sh.term = term
	setSig(ch.termErrSig, "")
	ch.terms = append(ch.terms, sh)
	ch.termTab = len(ch.terms) - 1
	ch.syncTerms()
	ui.Flush()
	ch.focusTerm()
}

func (a *App) handleTerminalKey(ch *chat, sh *shell, mods ui.Modifiers, key ui.Key) bool {
	switch {
	case mods == ui.Cmd && key == ui.KeyF:
		sh.findOpen.Set(true)
		return true
	case mods == ui.Ctrl && key == ui.KeyBackquote:
		a.toggleTerminal()
		return true
	case mods == ui.Cmd|ui.Shift && key == ui.KeyBracketLeft:
		stepTermTab(ch, -1)
		return true
	case mods == ui.Cmd|ui.Shift && key == ui.KeyBracketRight:
		stepTermTab(ch, 1)
		return true
	}
	return false
}

// openTerminalLink 拦截终端里的本地文件路径链接（含 :line:col）并在文件面板打开；
// 非本地路径经 ui.SafeToOpen 校验，仅允许安全协议交还系统浏览器，阻止不可信 OSC 8 协议唤起任意程序。
func (a *App) openTerminalLink(ch *chat, sh *shell, link string) bool {
	if link == "" {
		return false
	}
	candidate := link
	if strings.HasPrefix(candidate, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			candidate = filepath.Join(home, candidate[2:])
		}
	}
	bases := []string{ch.cwd}
	if sh.term != nil {
		if dir := sh.term.Dir(); dir != "" && dir != ch.cwd {
			bases = []string{dir, ch.cwd}
		}
	}
	for _, base := range bases {
		p, line, col, heading, ok := linkTarget(base, candidate)
		if !ok {
			break
		}
		if _, err := os.Stat(p); err == nil {
			a.openLinkPath(p, line, col, heading)
			return true
		}
	}
	if !ui.SafeToOpen(link) {
		a.showToast("不支持打开这类链接：" + link)
		return true
	}
	return false
}

func (ch *chat) syncTerms() {
	setSig(ch.termTabsSig, slices.Clone(ch.terms))
	setSig(ch.termActiveSig, ch.termTab)
}

func (ch *chat) focusTerm() {
	if len(ch.terms) > 0 && ch.termTab >= 0 && ch.termTab < len(ch.terms) {
		el := ch.terms[ch.termTab].el
		if el != (ui.Element{}) {
			el.Focus()
		}
	}
}

var termFont = terminal.Font{Family: monoFamily, Size: codeSize}

const termContrast = 3

func termTheme(p palette, ansi [16]s.Color) *terminal.Theme {
	return &terminal.Theme{
		Foreground:         p.text,
		Background:         p.canvas,
		Cursor:             p.text,
		CursorText:         p.canvas,
		Selection:          p.accent.Alpha(0.25),
		Search:             p.running.Alpha(0.35),
		SearchText:         p.text,
		SearchSelected:     p.accent.Alpha(0.55),
		SearchSelectedText: p.text,
		Palette:            ansi,
	}
}

func (a *App) rethemeTerminals() {
	light := termTheme(activeScheme.light, activeScheme.lightANSI)
	dark := termTheme(activeScheme.dark, activeScheme.darkANSI)
	for _, ch := range a.allOpenChats() {
		for _, sh := range ch.terms {
			sh.term.SetTheme(light, dark)
		}
	}
}

func (ch *chat) moveTerm(from, to int) {
	if from < 0 || from >= len(ch.terms) || to < 0 || to > len(ch.terms) ||
		to == from || to == from+1 {
		return
	}
	active := ch.terms[ch.termTab]
	ch.terms = ui.MoveItems(slices.Clone(ch.terms), []int{from}, to)
	ch.termTab = slices.Index(ch.terms, active)
	ch.syncTerms()
}

func (ch *chat) closeSelectedTerms(terms []*shell) {
	for i, sh := range slices.Backward(ch.terms) {
		if slices.Contains(terms, sh) {
			ch.closeTerm(i)
		}
	}
	if ch.panelOpen(termPanel) {
		ui.Flush()
		ch.focusTerm()
	}
}

func (ch *chat) closeTerm(i int) {
	ch.terms[i].term.Close()
	ch.terms = slices.Delete(ch.terms, i, i+1)
	if i < ch.termTab {
		ch.termTab--
	}
	ch.fitTab()
	ch.syncTerms()
}

func (ch *chat) pruneTerms() {
	ch.terms = slices.DeleteFunc(ch.terms, func(sh *shell) bool {
		select {
		case <-sh.term.Done():
			sh.term.Close()
			return true
		default:
			return false
		}
	})
	ch.fitTab()
	ch.syncTerms()
}

func (ch *chat) fitTab() {
	ch.termTab = max(min(ch.termTab, len(ch.terms)-1), 0)
	if len(ch.terms) == 0 {
		ch.closePanel(termPanel)
	}
}

func (ch *chat) closeTerms() {
	for _, sh := range ch.terms {
		sh.term.Close()
	}
	ch.terms, ch.termTab = nil, 0
	ch.syncTerms()
	ch.closePanel(termPanel)
}
