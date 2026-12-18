package desktop

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	if source := p.Theme; source != a.prefs.Theme && a.win != nil {
		a.post(func() { mygo.Theme.SetSource(source) })
	}
	if p.HideTray != a.prefs.HideTray && a.win != nil {
		a.post(a.syncTray)
	}
	a.prefs = p
	a.applyFonts()
	a.syncThemeConfig()
	a.savePrefs()
	a.bumpSettings()
}

// cycleTheme 在浅色、深色、跟随系统之间循环切换主题。
func (a *App) cycleTheme() {
	idx := themeIndex(a.prefs.Theme)
	next := themeChoices[(idx+1)%len(themeChoices)].source
	p := a.prefs
	p.Theme = next
	a.setPrefs(p)
	if a.settingsWin != nil && a.settings.theme != nil {
		a.settings.theme.Set(themeIndex(next))
	}
}

func (a *App) savePrefs() {
	dir, err := config.Dir()
	if err == nil {
		err = savePrefs(dir, a.prefs)
	}
	if err != nil {
		a.showToast("保存偏好失败：" + err.Error())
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
		a.showToast("保存侧栏分组偏好失败：" + err.Error())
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
		a.post(func() {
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
	if a.settingsCtx != nil {
		a.settingsCtx.AddToast(ui.Toast{
			ID: title, Title: title, Timeout: 5 * time.Second,
		})
		return
	}
	a.showToast(title)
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
	text        *ui.Signal[string]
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
	category           *ui.Signal[int]
	navCategory        *ui.Signal[int] // 左侧导航请求的分类，切换前可能需要确认
	theme              *ui.Signal[int] // 外观模式在 themeChoices 中的索引
	palette            *ui.Signal[string]
	loginOn            *ui.Signal[bool]
	loginErr           string
	menuBar            *ui.Signal[bool]
	diffLayout         *ui.Signal[int] // 0: 合并, 1: 并排
	diffBrowse         *ui.Signal[int] // 0: 单文件, 1: 连续滚动
	diffList           *ui.Signal[int] // 0: 目录树, 1: 平铺
	diffWrap           *ui.Signal[bool]
	remoteOn           *ui.Signal[bool]
	remoteAdvanced     *ui.Signal[bool]
	remotePort         *ui.Signal[string]
	cli                cliInstallState
	global             globalInstructions
	models             modelsPage
	agents             agentsPage
	uiFont, codeFont   *ui.Signal[string]
	uiFonts, codeFonts []string
	generalScroll      *ui.ScrollState
	appearanceScroll   *ui.ScrollState
	gitScroll          *ui.ScrollState
	remoteScroll       *ui.ScrollState

	closeConfirmOpen *ui.Signal[bool]
	confirmQuit      bool
	forceClose       bool
}

func (s *settingsPage) currentCategory() int { return peekSig(s.category) }

func (s *settingsPage) setCategory(cat int) {
	if s.category == nil {
		s.category = ui.NewSignal(cat)
		s.navCategory = ui.NewSignal(cat)
		return
	}
	s.category.Set(cat)
	setSig(s.navCategory, cat)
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
		gen:              s.gen + 1,
		category:         ui.NewSignal(categoryGeneral),
		navCategory:      ui.NewSignal(categoryGeneral),
		theme:            ui.NewSignal(themeIndex(a.prefs.Theme)),
		palette:          ui.NewSignal(schemeChoices[schemeIndex(a.prefs.Palette)].ID),
		loginOn:          ui.NewSignal(mygo.App.OpenAtLogin()),
		menuBar:          ui.NewSignal(!a.prefs.HideTray),
		diffLayout:       ui.NewSignal(boolIndex(a.prefs.Diff.Split)),
		diffBrowse:       ui.NewSignal(boolIndex(a.prefs.Diff.AllFiles)),
		diffList:         ui.NewSignal(boolIndex(a.prefs.Diff.FlatList)),
		diffWrap:         ui.NewSignal(!a.prefs.Diff.NoWrap),
		remoteOn:         ui.NewSignal(a.prefs.Remote.Enabled),
		remoteAdvanced:   ui.NewSignal(false),
		remotePort:       ui.NewSignal(strconv.Itoa(a.prefs.Remote.effectivePort())),
		global:           globalInstructions{text: ui.NewSignal("")},
		models:           newModelsPage(),
		agents:           newAgentsPage(),
		uiFont:           ui.NewSignal(fontLabel(a.prefs.UIFont)),
		codeFont:         ui.NewSignal(fontLabel(a.prefs.CodeFont)),
		uiFonts:          []string{defaultFont},
		codeFonts:        []string{defaultFont},
		generalScroll:    ui.NewScrollState(),
		appearanceScroll: ui.NewScrollState(),
		gitScroll:        ui.NewScrollState(),
		remoteScroll:     ui.NewScrollState(),
		closeConfirmOpen: ui.NewSignal(false),
	}
	a.loadFonts(s.gen)
	a.refreshCLIStatus(s.gen)
	a.loadInstructions()
	a.loadModels()
	a.loadAgentSettings()
	if s.models.cfg != nil && len(s.models.cfg.Providers) == 0 && !a.hasExternalAgents() {
		s.setCategory(categoryModels)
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
	if e.Quitting || s.forceClose || !a.settingsHasUnsaved() {
		return
	}
	e.PreventDefault()
	if s.global.saving {
		a.toastSettingsError("正在保存全局指令，请稍候")
		return
	}
	for _, dlg := range []*ui.Signal[bool]{
		s.models.leaveOpen, s.models.deleteOpen,
		s.agents.leaveOpen, s.agents.deleteOpen,
	} {
		if dlg != nil {
			dlg.Set(false)
		}
	}
	if s.closeConfirmOpen != nil {
		s.closeConfirmOpen.Set(true)
	}
	a.bumpSettings()
}

func (a *App) clearSettingsWindow() {
	s := &a.settings
	if s.global.timer != nil {
		s.global.timer.Stop()
		s.global.timer = nil
	}
	if s.closeConfirmOpen != nil {
		s.closeConfirmOpen.Set(false)
	}
	s.forceClose = false
	s.confirmQuit = false
	a.settingsWin = nil
	a.settingsCtx = nil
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
	if g.text == nil {
		g.text = ui.NewSignal("")
	}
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
		a.bumpSettings()
		return
	}
	text, info, err := tools.ReadText(context.Background(), path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		g.text.Set("")
		g.stat, g.ready = fileStat{}, true
	case err != nil:
		g.ready = false
		g.err = "读取全局指令失败：" + err.Error()
	default:
		g.text.Set(text)
		g.stat, g.ready = fileStat{info.ModTime(), info.Size()}, true
	}
	a.bumpSettings()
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
	a.bumpSettings()
	g.timer = time.AfterFunc(instructionsSaveGap, func() {
		a.post(func() {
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
	confirmOpen := a.settings.closeConfirmOpen != nil && a.settings.closeConfirmOpen.Peek()
	if g.saving || !g.dirty || a.settings.forceClose || confirmOpen ||
		g.conflict && !force {
		return
	}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	text := ""
	if g.text != nil {
		text = g.text.Peek()
	}
	expected := g.stat
	gen, windowGen := g.debounceGen, a.settings.gen
	g.saving = true
	g.savedNotice = false
	g.err = ""
	a.bumpSettings()
	go func() {
		st, err := saveInstructions(text, expected, force)
		a.post(func() { a.finishInstructionSave(windowGen, gen, st, err) })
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
	a.bumpSettings()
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
		a.post(func() {
			if s := &a.settings; s.gen == gen {
				s.uiFonts = slices.Concat([]string{defaultFont}, all)
				s.codeFonts = slices.Concat([]string{defaultFont}, mono)
				a.bumpSettings()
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
	if a.settings.uiFont != nil {
		p.UIFont = fontPref(a.settings.uiFont.Peek())
	}
	if a.settings.codeFont != nil {
		p.CodeFont = fontPref(a.settings.codeFont.Peek())
	}
	a.setPrefs(p)
}

func (a *App) resetFonts() {
	if a.settings.uiFont != nil {
		a.settings.uiFont.Set(defaultFont)
	}
	if a.settings.codeFont != nil {
		a.settings.codeFont.Set(defaultFont)
	}
	a.chooseFonts()
}

func (a *App) revealConfigDir() { a.revealConfigFile("") }

func (a *App) revealConfigFile(name string) {
	dir, err := config.Dir()
	if err != nil {
		a.reportRevealErr(err, true)
		return
	}
	target := dir
	if name != "" {
		target = filepath.Join(dir, name)
	}
	a.revealSettingsItem(target)
}

func (a *App) revealInstructions() {
	path, err := instructionsPath()
	if err != nil {
		a.reportRevealErr(err, true)
		return
	}
	go func() {
		target := path
		if _, statErr := os.Stat(path); statErr != nil {
			dir, dirErr := config.Dir()
			if dirErr != nil {
				a.post(func() { a.reportRevealErr(dirErr, true) })
				return
			}
			target = dir
		}
		a.revealPathSync(target, true)
	}()
}

func (a *App) setOpenAtLogin(on bool) {
	s := &a.settings
	s.loginErr = ""
	if err := mygo.App.SetOpenAtLogin(on); err != nil {
		s.loginErr = "设置登录时打开失败：" + err.Error()
	}
	if s.loginOn != nil {
		s.loginOn.Set(mygo.App.OpenAtLogin())
	}
	a.bumpSettings()
}
