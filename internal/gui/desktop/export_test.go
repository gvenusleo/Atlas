package desktop

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/ws"
)

// New 创建连接后端服务的无头桌面界面实例，仅在 go test 期间编译，供 gui_test 挂载到 ui.NewTester。
func New(connect func(protocol.Subscriber) protocol.Service) *App {
	a := newApp()
	a.service = connect(a)
	return a
}

// AttachRemote 在无头测试中绑定真实 WebSocket 服务端。
func (a *App) AttachRemote(srv *ws.Server) { a.attachRemote(srv) }

// SettingsView 初始化设置页信号并返回设置窗口根视图，供无头端到端测试驱动。
func (a *App) SettingsView() func() {
	s := &a.settings
	*s = settingsPage{
		gen:              s.gen + 1,
		category:         ui.NewSignal(categoryGeneral),
		navCategory:      ui.NewSignal(categoryGeneral),
		theme:            ui.NewSignal(themeIndex(a.prefs.Theme)),
		palette:          ui.NewSignal(schemeChoices[schemeIndex(a.prefs.Palette)].ID),
		loginOn:          ui.NewSignal(false),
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
	return a.settingsView
}

// View 返回主窗口根视图函数；挂载到测试宿主后再调用 Start 启动会话与任务同步。
func (a *App) View() func() { return a.view }

// Start 在主线程上启动会话列表、Agent 状态、当前会话与定时任务检查。
func (a *App) Start() {
	a.mermaid.Update = a.post
	a.refresh()
	a.refreshAgents()
	a.start(a.current)
	a.checkTasks()
}

// Close 释放所有面板与监视器资源。
func (a *App) Close() {
	if a.remoteUnsub != nil {
		a.remoteUnsub()
		a.remoteUnsub = nil
	}
	a.closeAllPanels()
}

// SetPalette 在无头测试中通过正常偏好入口切换配色，用于验证跨配色热更新。
func (a *App) SetPalette(id string) { a.choosePalette(id) }

// SetOpenImageDialog 注入系统图片选择对话框接缝，供无头端到端测试控制选图时机与返回路径。
func (a *App) SetOpenImageDialog(fn func() ([]string, error)) { a.openImageDialog = fn }

// SetClock 注入可控时钟，供无头端到端测试确定性推进空闲与隐藏窗口超时。
func (a *App) SetClock(fn func() time.Time) { a.nowFn = fn }

// SetRolledBackFunc 注入启动前更新回滚版本号读取接缝，供无头端到端测试验证延迟消费与单次提示。
func (a *App) SetRolledBackFunc(fn func() string) { a.rolledBackFn = fn }

// SimulateHideWindow 模拟用户关闭主窗口并隐藏到托盘。
func (a *App) SimulateHideWindow() { a.onWindowHide() }

// SimulateRevealWindow 模拟从托盘或 Dock 恢复显示主窗口。
func (a *App) SimulateRevealWindow() { a.onWindowReveal() }

// MountedChatCount 返回当前在主区保持挂载的会话视图数，供端到端测试断言视图淘汰。
func (a *App) MountedChatCount() int { return len(a.mountedChats) }

// HasActiveFileWatch 报告指定会话当前是否挂载着工作目录文件监视器。
func (a *App) HasActiveFileWatch(sessionID string) bool {
	if ch := a.chats[sessionID]; ch != nil {
		return ch.unwatch != nil
	}
	return false
}
