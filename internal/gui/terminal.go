package gui

import (
	"fmt"
	"os"
	"slices"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/shellenv"
)

type shell struct {
	id    int
	term  *terminal.Terminal
	focus ui.Handle
}

type closeTermRequest struct {
	ch    *chat
	terms []*shell
	label string
}

func (a *App) toggleTerminal() { a.togglePanel(termPanel) }

func (a *App) newTerminal(ch *chat) { a.newTerminalWith(ch, nil, nil) }

func (a *App) newTerminalWith(ch *chat, command []string, extraEnv map[string]string) {
	a.shells++
	if a.worktreeBlocked(ch.cwd) || a.wt.recoveries[ch.id].Root != "" {
		ch.termErr = "工作树不可用，请恢复后再打开终端"
		return
	}
	if info, err := os.Stat(ch.cwd); err != nil || !info.IsDir() {
		ch.termErr = "工作目录不可用，请先恢复工作目录"
		return
	}
	opts := terminal.Options{
		Dir:              ch.cwd,
		Font:             termFont,
		Theme:            termTheme(activeScheme.light, activeScheme.lightANSI),
		DarkTheme:        termTheme(activeScheme.dark, activeScheme.darkANSI),
		MinimumContrast:  termContrast,
		ShellIntegration: true,
		OnTitle:          func(string) { a.win.Invalidate() },
		OnExit:           func(int) { a.win.Update(ch.pruneTerms) },
	}
	if len(command) > 0 {
		env := shellenv.Merge(extraEnv)
		bin, err := shellenv.LookPath(command[0], env)
		if err != nil {
			ch.termErr = fmt.Sprintf("找不到登录命令 %q：%v", command[0], err)
			return
		}
		opts.Command = append([]string{bin}, command[1:]...)
		opts.Env = env
		opts.ShellIntegration = false
	}
	term, err := terminal.New(opts)
	if err != nil {
		ch.termErr = err.Error()
		return
	}
	sh := &shell{id: a.shells, term: term}
	ch.termErr = ""
	ch.terms = append(ch.terms, sh)
	ch.termTab, ch.termBar.reveal = len(ch.terms)-1, sh.id
	ch.focusTerm()
}

func (ch *chat) focusTerm() {
	if len(ch.terms) > 0 && ch.termTab >= 0 && ch.termTab < len(ch.terms) {
		ch.terms[ch.termTab].focus.Focus()
	}
}

var termFont = terminal.Font{Family: monoFamily, Size: codeSize}

const termContrast = 3

func termTheme(p palette, ansi [16]ui.Color) *terminal.Theme {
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
	for _, ch := range a.chats {
		for _, sh := range ch.terms {
			sh.term.SetTheme(light, dark)
		}
	}
	if a.chats[a.current.id] != a.current {
		for _, sh := range a.current.terms {
			sh.term.SetTheme(light, dark)
		}
	}
}

func (ch *chat) moveTerm(from, gap int) {
	if from < 0 || from >= len(ch.terms) || gap < 0 || gap > len(ch.terms) ||
		gap == from || gap == from+1 {
		return
	}
	active := ch.terms[ch.termTab]
	sh := ch.terms[from]
	if gap > from {
		gap--
	}
	ch.terms = slices.Delete(ch.terms, from, from+1)
	ch.terms = slices.Insert(ch.terms, gap, sh)
	ch.termTab = slices.Index(ch.terms, active)
}

func (a *App) requestCloseTerms(ch *chat, terms []*shell) {
	if len(terms) == 0 {
		return
	}
	if !slices.ContainsFunc(terms, (*shell).running) {
		ch.closeSelectedTerms(terms)
		return
	}
	label := fmt.Sprintf("%d 个终端", len(terms))
	if len(terms) == 1 {
		label = termTabLabel(max(0, slices.Index(ch.terms, terms[0])), terms[0])
	}
	a.closeTermConfirm = &closeTermRequest{ch: ch, terms: slices.Clone(terms), label: label}
}

// MyGo 不公开前台进程状态，终端仍运行时由用户确认是否关闭。
func (sh *shell) running() bool {
	select {
	case <-sh.term.Done():
		return false
	default:
		return true
	}
}

func (ch *chat) closeSelectedTerms(terms []*shell) {
	for i, sh := range slices.Backward(ch.terms) {
		if slices.Contains(terms, sh) {
			ch.closeTerm(i)
		}
	}
	if ch.panelOpen(termPanel) {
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
	ch.closePanel(termPanel)
}
