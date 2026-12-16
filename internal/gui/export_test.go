package gui

import "github.com/gvenusleo/atlas/internal/protocol"

// New 创建连接后端服务的无头桌面界面实例，仅在 go test 期间编译，供 gui_test 挂载到 ui.NewTester。
func New(connect func(protocol.Subscriber) protocol.Service) *App {
	a := newApp()
	a.service = connect(a)
	return a
}

// View 返回主窗口根视图函数；挂载到测试宿主后再调用 Start 启动会话与任务同步。
func (a *App) View() func() { return a.view }

// Start 在主线程上启动会话列表、Agent 状态、当前会话与定时任务检查。
func (a *App) Start() {
	a.mermaid.update = a.post
	a.refresh()
	a.refreshAgents()
	a.start(a.current)
	a.checkTasks()
}

// Close 释放所有面板与监视器资源。
func (a *App) Close() { a.closeAllPanels() }

// SetPalette 在无头测试中通过正常偏好入口切换配色，用于验证跨配色热更新。
func (a *App) SetPalette(id string) { a.choosePalette(id) }
