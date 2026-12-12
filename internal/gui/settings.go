package gui

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/tools"
)

// defaultFont 是字体下拉框里代表跟随系统默认字体的选项，对应 gui.json 里的空串。
const (
	defaultFont         = "跟随系统"
	instructionsSaveGap = 400 * time.Millisecond
)

// themeChoice 是外观模式分段控件的一项，跟随系统对应空主题源。
type themeChoice struct {
	label  string
	icon   *ui.SVG
	source mygo.ThemeSource
}

// 空主题源由 MyGo 解析为系统当前的外观。
var themeChoices = []themeChoice{
	{"跟随系统", monitorIcon, ""},
	{"浅色", sunIcon, mygo.ThemeLight},
	{"深色", moonIcon, mygo.ThemeDark},
}

// themeIndex 是主题 source 在 themeChoices 里的位置，找不到时退回首项。
func themeIndex(source mygo.ThemeSource) int {
	return max(slices.IndexFunc(themeChoices, func(c themeChoice) bool {
		return c.source == source
	}), 0)
}

// loadAppPrefs 读取配置目录下的偏好；找不到配置目录时用默认值。
func loadAppPrefs() prefs {
	dir, err := config.Dir()
	if err != nil {
		return prefs{}
	}
	return loadPrefs(dir)
}

// setPrefs 换上新的偏好并立即生效，随后保存；保存失败只提示，偏好在本次运行里仍有效。
func (a *App) setPrefs(p prefs) {
	if source := p.Theme; source != a.prefs.Theme {
		a.win.Update(func() { mygo.Theme.SetSource(source) })
	}
	if p.Palette != a.prefs.Palette {
		useScheme(p.Palette)
		a.rethemeTerminals()
	}
	if p.HideTray != a.prefs.HideTray {
		a.win.Update(a.syncTray)
	}
	a.prefs = p
	a.applyFonts()
	a.savePrefs()
	if a.win != nil {
		a.win.Invalidate()
	}
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}

// cycleTheme 在浅色、深色、跟随系统之间循环切换主题。
func (a *App) cycleTheme() {
	idx := themeIndex(a.prefs.Theme)
	next := themeChoices[(idx+1)%len(themeChoices)].source
	p := a.prefs
	p.Theme = next
	a.setPrefs(p)
	if a.settingsWin != nil {
		a.settings.theme = themeIndex(next)
	}
}

func (a *App) savePrefs() {
	dir, err := config.Dir()
	if err == nil {
		err = savePrefs(dir, a.prefs)
	}
	if err != nil {
		a.toast = "保存偏好失败：" + err.Error()
	}
}

func (a *App) saveSessionGroups() {
	if a.nav.groupSaveRetry = !a.saveSessionGroupPaths(map[string][]string{
		groupOrderKey:     a.prefs.SessionGroupOrder,
		groupCollapsedKey: a.prefs.SessionGroupCollapsed,
	}); !a.nav.groupSaveRetry {
		a.nav.foldSaveRetry = false
	}
}

func (a *App) saveSessionGroupCollapsed() {
	a.nav.foldSaveRetry = !a.saveSessionGroupPaths(map[string][]string{
		groupCollapsedKey: a.prefs.SessionGroupCollapsed,
	})
}

func (a *App) saveSessionGroupPaths(paths map[string][]string) bool {
	dir, err := config.Dir()
	if err == nil {
		err = saveSessionGroupPaths(dir, paths)
	}
	if err != nil {
		a.toast = "保存侧栏分组偏好失败：" + err.Error()
	}
	return err == nil
}

func (p prefs) worktreeDirectory() (string, error) {
	if filepath.IsAbs(p.WorktreeDir) {
		return filepath.Clean(p.WorktreeDir), nil
	}
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "worktrees"), nil
}

func (a *App) settingsParentWindow() *mygo.Window {
	if a.settingsWin != nil {
		return a.settingsWin
	}
	return a.win
}

func (a *App) pickWorktreeDirectory() {
	cwd, _ := a.prefs.worktreeDirectory()
	if _, err := os.Stat(cwd); err != nil {
		cwd, _ = config.Dir()
	}
	parent := a.settingsParentWindow()
	options := mygo.OpenDialogOptions{
		Parent: parent, Title: "选择工作树目录", DefaultPath: cwd, Directory: true,
	}
	gen := a.settings.gen
	go func() {
		paths, err := mygo.Dialog.Open(options)
		a.win.Update(func() {
			if a.settings.gen != gen || a.settingsWin == nil {
				return
			}
			if err != nil {
				a.toastSettingsError("选择工作树目录失败：" + err.Error())
			} else if len(paths) > 0 {
				a.setWorktreeDirectory(paths[0])
			}
		})
	}()
}

func (a *App) toastSettingsError(title string) {
	if a.settingsWin != nil {
		a.settingsToasts = append(a.settingsToasts, ui.Toast{
			ID: title, Title: title, Timeout: 5 * time.Second,
		})
		a.settingsWin.Invalidate()
		return
	}
	a.toast = title
}

func (a *App) setWorktreeDirectory(cwd string) {
	p := a.prefs
	p.WorktreeDir = cwd
	a.setPrefs(p)
}

// applyFonts 换上代码字体。
func (a *App) applyFonts() {
	codeFont.Family = a.prefs.codeFamily()
	termFont.Family = codeFont.Family
	for _, theme := range []*markdown.Theme{a.md.Theme, a.mdNote.Theme} {
		theme.CodeFont = codeFont.Family
	}
}

// globalInstructions 是“全局指令”文本框的状态。
type globalInstructions struct {
	text        string
	stat        fileStat
	ready       bool
	err         string
	dirty       bool
	saving      bool
	savedNotice bool
	conflict    bool
	debounceGen int
	timer       *time.Timer
}

// settingsPage 是独立设置窗口的界面状态。
type settingsPage struct {
	gen                int // 打开的次数，后台取系统字体的结果据此作废
	category           int // 当前显示的分类
	navCategory        int // 左侧导航请求的分类，切换前可能需要确认
	theme              int // 外观模式在 themeChoices 中的索引
	palette            string
	loginOn            bool
	loginErr           string
	menuBar            bool
	diffLayout         int // 0: 合并, 1: 并排
	diffBrowse         int // 0: 单文件, 1: 连续滚动
	diffList           int // 0: 目录树, 1: 平铺
	diffWrap           bool
	cli                cliInstallState
	global             globalInstructions
	models             modelsPage
	agents             agentsPage
	uiFont, codeFont   string
	uiFonts, codeFonts []string
	generalScroll      ui.ScrollState
	appearanceScroll   ui.ScrollState
	gitScroll          ui.ScrollState

	closeConfirmOpen bool
	confirmQuit      bool
	forceClose       bool
}

func (a *App) settingsHasUnsaved() bool {
	s := &a.settings
	return s.models.hasDraft() || s.agents.hasDraft() || s.global.dirty || s.global.saving
}

// openSettings 打开或聚焦非阻塞的独立设置窗口；窗口已打开时不覆盖未保存的表单状态。
func (a *App) openSettings() {
	if a.settingsWin != nil {
		if a.settingsWin.IsMinimized() {
			a.settingsWin.Restore()
		}
		a.settingsWin.Show()
		a.settingsWin.Focus()
		return
	}
	s := &a.settings
	if s.global.timer != nil {
		s.global.timer.Stop()
	}
	*s = settingsPage{
		gen:        s.gen + 1,
		theme:      themeIndex(a.prefs.Theme),
		palette:    schemeChoices[schemeIndex(a.prefs.Palette)].id,
		loginOn:    mygo.App.OpenAtLogin(),
		menuBar:    !a.prefs.HideTray,
		diffLayout: boolIndex(a.prefs.Diff.Split),
		diffBrowse: boolIndex(a.prefs.Diff.AllFiles),
		diffList:   boolIndex(a.prefs.Diff.FlatList),
		diffWrap:   !a.prefs.Diff.NoWrap,
		uiFont:     fontLabel(a.prefs.UIFont),
		codeFont:   fontLabel(a.prefs.CodeFont),
		uiFonts:    []string{defaultFont},
		codeFonts:  []string{defaultFont},
	}
	a.loadFonts(s.gen)
	a.refreshCLIStatus(s.gen)
	a.loadInstructions()
	a.loadModels()
	a.loadAgentSettings()
	if s.models.cfg != nil && len(s.models.cfg.Providers) == 0 && !a.hasExternalAgents() {
		s.category, s.navCategory = categoryModels, categoryModels
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:                "设置",
		Width:                780,
		Height:               560,
		MinWidth:             680,
		MinHeight:            460,
		StateKey:             "settings",
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 16},
		DisableMaximize:      true,
		DisableFullScreen:    true,
		Content:              ui.View(a.settingsView),
	})
	a.settingsWin = win
	win.OnClose(a.confirmSettingsClose)
	win.OnClosed(a.clearSettingsWindow)
	win.Show()
	win.Focus()
}

func (a *App) confirmSettingsClose(e *mygo.CloseEvent) {
	s := &a.settings
	if a.quitting || s.forceClose || !a.settingsHasUnsaved() {
		return
	}
	e.PreventDefault()
	if s.global.saving {
		a.toastSettingsError("正在保存全局指令，请稍候")
		return
	}
	s.closeConfirmOpen = true
	a.settingsWin.Invalidate()
}

func (a *App) clearSettingsWindow() {
	s := &a.settings
	if s.global.timer != nil {
		s.global.timer.Stop()
	}
	s.forceClose = false
	s.closeConfirmOpen = false
	s.confirmQuit = false
	a.settingsWin = nil
}

// instructionsPath 是全局指令的文件 ~/.atlas/AGENTS.md。
func instructionsPath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "AGENTS.md"), nil
}

// loadInstructions 读入全局指令，文件不存在时为空。
func (a *App) loadInstructions() {
	g := &a.settings.global
	if g.saving {
		return
	}
	g.debounceGen++
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	g.dirty, g.savedNotice, g.conflict, g.err = false, false, false, ""
	path, err := instructionsPath()
	if err != nil {
		g.ready = false
		g.err = "读取全局指令失败：" + err.Error()
		return
	}
	text, info, err := tools.ReadText(context.Background(), path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		g.text, g.stat, g.ready = "", fileStat{}, true
	case err != nil:
		g.ready = false
		g.err = "读取全局指令失败：" + err.Error()
	default:
		g.text, g.stat, g.ready = text, fileStat{info.ModTime(), info.Size()}, true
	}
}

func (a *App) scheduleSaveInstructions() {
	g := &a.settings.global
	g.dirty = true
	g.savedNotice = false
	g.err = ""
	g.debounceGen++
	gen, windowGen := g.debounceGen, a.settings.gen
	if g.timer != nil {
		g.timer.Stop()
	}
	g.timer = time.AfterFunc(instructionsSaveGap, func() {
		a.win.Update(func() {
			if a.settingsWin != nil && a.settings.gen == windowGen &&
				a.settings.global.debounceGen == gen {
				a.settings.global.timer = nil
				a.flushInstructions(false)
			}
		})
	})
}

func (a *App) flushInstructions(force bool) {
	g := &a.settings.global
	if g.saving || !g.dirty || a.settings.forceClose || a.settings.closeConfirmOpen ||
		g.conflict && !force {
		return
	}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	text, expected := g.text, g.stat
	gen, windowGen := g.debounceGen, a.settings.gen
	g.saving = true
	g.savedNotice = false
	g.err = ""
	go func() {
		st, err := saveInstructions(text, expected, force)
		a.win.Update(func() { a.finishInstructionSave(windowGen, gen, st, err) })
	}()
}

func saveInstructions(text string, expected fileStat, force bool) (fileStat, error) {
	path, err := instructionsPath()
	if err != nil {
		return fileStat{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fileStat{}, err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if force {
		switch info, err := os.Stat(path); {
		case err == nil:
			expected = fileStat{info.ModTime(), info.Size()}
		case errors.Is(err, fs.ErrNotExist):
			expected = fileStat{}
		default:
			return fileStat{}, err
		}
	}
	return writeFileSnapshot(path, editor.NewBuffer(text).Snapshot(), expected, true)
}

func (a *App) finishInstructionSave(windowGen, gen int, stat fileStat, err error) {
	if a.settingsWin == nil || a.settings.gen != windowGen {
		return
	}
	g := &a.settings.global
	g.saving = false
	switch {
	case errors.Is(err, errChanged):
		g.conflict = true
		g.err = "磁盘上的 ~/.atlas/AGENTS.md 已被外部修改"
	case err != nil:
		g.err = "保存失败：" + err.Error()
	default:
		g.stat, g.conflict, g.err = stat, false, ""
		if g.debounceGen == gen {
			g.dirty, g.savedNotice = false, true
		}
	}
	if g.debounceGen != gen && g.timer == nil {
		a.flushInstructions(false)
	}
	a.settingsWin.Invalidate()
}

func (a *App) reloadInstructions() {
	a.loadInstructions()
}

func (a *App) overwriteInstructions() {
	a.flushInstructions(true)
}

// loadFonts 在后台列出系统字体：界面字体可选全部，代码字体仅限等宽字体。
func (a *App) loadFonts(gen int) {
	go func() {
		var all, mono []string
		for _, f := range ui.FontFamilies() {
			all = append(all, f.Name)
			if f.Monospaced {
				mono = append(mono, f.Name)
			}
		}
		a.win.Update(func() {
			if s := &a.settings; s.gen == gen {
				s.uiFonts = slices.Concat([]string{defaultFont}, all)
				s.codeFonts = slices.Concat([]string{defaultFont}, mono)
				if a.settingsWin != nil {
					a.settingsWin.Invalidate()
				}
			}
		})
	}()
}

func fontLabel(name string) string {
	if name == "" {
		return defaultFont
	}
	return name
}

func fontPref(label string) string {
	if label == defaultFont {
		return ""
	}
	return label
}

func (a *App) chooseTheme(i int) {
	p := a.prefs
	p.Theme = themeChoices[i].source
	a.setPrefs(p)
}

func (a *App) choosePalette(id string) {
	p := a.prefs
	p.Palette = id
	a.setPrefs(p)
}

func (a *App) chooseFonts() {
	p := a.prefs
	p.UIFont = fontPref(a.settings.uiFont)
	p.CodeFont = fontPref(a.settings.codeFont)
	a.setPrefs(p)
}

func (a *App) resetFonts() {
	a.settings.uiFont = defaultFont
	a.settings.codeFont = defaultFont
	a.chooseFonts()
}

func (a *App) revealConfigDir() {
	if dir, err := config.Dir(); err == nil {
		mygo.Shell.ShowItemInFolder(dir)
	}
}

func (a *App) revealInstructions() {
	path, err := instructionsPath()
	if err != nil {
		return
	}
	go func() {
		target := path
		if _, statErr := os.Stat(path); statErr != nil {
			dir, dirErr := config.Dir()
			if dirErr != nil {
				return
			}
			target = dir
		}
		mygo.Shell.ShowItemInFolder(target)
	}()
}

func (a *App) setOpenAtLogin(on bool) {
	s := &a.settings
	s.loginErr = ""
	if err := mygo.App.SetOpenAtLogin(on); err != nil {
		s.loginErr = "设置登录时打开失败：" + err.Error()
	}
	s.loginOn = mygo.App.OpenAtLogin()
}
