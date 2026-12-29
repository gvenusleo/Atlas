package desktop

import (
	_ "embed"
	"log"
	"runtime"
	"time"

	"github.com/egoist/mygo"
)

// 这个文件管应用在后台运行：托盘图标，以及关闭窗口只隐藏窗口。设计见设计文档的“gui”一节。

// trayIcon 是托盘的模板图标，由 cmd/icon 生成。
//
//go:embed tray.png
var trayIcon []byte

// startTray 创建托盘图标，菜单项的点击回到主线程处理。建不起来时记一条日志，a.tray 留空。
func (a *App) startTray() {
	onMain := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if a.win != nil { // 窗口还没建好就点了
				a.post(fn)
			}
		}
	}
	settings := &mygo.MenuItem{Label: "设置…", Click: onMain(func() {
		a.reveal()
		a.openSettings()
	})}
	quit := &mygo.MenuItem{
		Label: "退出 Atlas", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
	}
	if runtime.GOOS == "darwin" {
		settings.Accelerator = "Cmd+,"
		quit.Accelerator = "Cmd+Q"
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "打开 Atlas", Click: onMain(a.reveal)},
		settings,
		mygo.Separator(),
		quit,
	})
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID: "main", Icon: trayIcon, IconIsTemplate: true, ToolTip: "Atlas", Menu: menu,
	})
	if err != nil {
		log.Printf("创建托盘失败: %v", err)
		return
	}
	a.tray = tray
}

// reveal 显示并聚焦主窗口：窗口可能是隐藏的，也可能被最小化了。
func (a *App) reveal() {
	if a.win != nil {
		a.win.Show()
		if a.win.IsMinimized() {
			a.win.Restore()
		}
		a.win.Focus()
	}
	a.onWindowReveal()
}

// closeWindow 处理用户关闭窗口：只隐藏窗口，应用、核心与定时任务继续运行，有未保存修改的
// 文件也不询问；退出过程中关闭的窗口放行。回到窗口靠 Dock 图标或托盘。
func (a *App) closeWindow(e *mygo.CloseEvent) {
	if e.Quitting {
		return
	}
	e.PreventDefault()
	if a.win != nil {
		a.win.Hide()
	}
	a.onWindowHide()
}

// onWindowHide 记录主窗口隐藏到托盘的时间，停止目录与 Git 监视器并释放子代理订阅。
func (a *App) onWindowHide() {
	if !a.windowHidden {
		a.windowHidden = true
		a.hiddenAt = a.now()
	}
	if a.current != nil {
		a.closeSubagentSubscription(a.current)
	}
	for _, ch := range a.allOpenChats() {
		ch.stopWatch()
		ch.stopWatchHead()
	}
}

// onWindowReveal 清除隐藏态并为当前会话恢复目录、Git 监视器与子代理观察订阅。
func (a *App) onWindowReveal() {
	wasHidden := a.windowHidden
	a.windowHidden = false
	a.hiddenAt = time.Time{}
	if wasHidden && a.current != nil {
		a.resumeActiveChat(a.current)
		a.readCurrentActivity()
		if !a.showTasks && a.current.panelOpen(subagentPanel) && a.current.hasSubagents() {
			id := ""
			if a.current.subagentView != nil {
				id = a.current.subagentView.ActiveID
			}
			a.selectSubagent(a.current, id)
		}
	}
	a.flushRolledBackNotice()
}

// syncTray 让托盘图标与偏好一致：该显示而没有就建，不该显示而有就拆。
func (a *App) syncTray() {
	switch {
	case a.prefs.HideTray && a.tray != nil:
		a.tray.Destroy()
		a.tray = nil
	case !a.prefs.HideTray && a.tray == nil:
		a.startTray()
	}
}
