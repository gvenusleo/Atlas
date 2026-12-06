package gui

import (
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
)

// installAppMenu 在 macOS 上定制应用菜单，镜像文件与视图里的核心快捷键。
func (a *App) installAppMenu() {
	if runtime.GOOS != "darwin" {
		return
	}
	items := mygo.App.Menu().Items()
	app := slices.IndexFunc(items, func(item *mygo.MenuItem) bool {
		return item.Role == mygo.RoleAppMenu
	})
	if app < 0 {
		return
	}
	onMain := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if a.win != nil {
				a.win.Update(func() {
					a.reveal()
					fn()
				})
			}
		}
	}
	submenu := slices.Clone(items[app].Submenu)
	about := slices.IndexFunc(submenu, func(item *mygo.MenuItem) bool {
		return item.Role == mygo.RoleAbout
	})
	if about >= 0 {
		settings := &mygo.MenuItem{
			Label: "设置…", Accelerator: "Cmd+,",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if a.win != nil {
					a.win.Update(a.openSettings)
				}
			},
		}
		submenu = slices.Insert(submenu, about+1, updater.MenuItem(), mygo.Separator(), settings)
		items[app] = &mygo.MenuItem{Role: mygo.RoleAppMenu, Submenu: submenu}
	}
	for i, item := range items {
		switch item.Role {
		case mygo.RoleFileMenu:
			items[i] = &mygo.MenuItem{
				Role: mygo.RoleFileMenu,
				Submenu: []*mygo.MenuItem{
					{Label: "新建会话", Accelerator: "Cmd+N", Click: onMain(a.newChat)},
					mygo.Separator(),
					{Role: mygo.RoleClose},
				},
			}
		case mygo.RoleViewMenu:
			viewItems := []*mygo.MenuItem{
				{Label: "搜索…", Accelerator: "Cmd+K", Click: onMain(a.openLauncher)},
				mygo.Separator(),
				{Label: "切换侧栏", Accelerator: "Cmd+B", Click: onMain(a.toggleSidebar)},
				{Label: "更改", Accelerator: "Cmd+Shift+G", Click: onMain(a.toggleChanges)},
				{Label: "文件", Accelerator: "Cmd+Shift+E", Click: onMain(a.toggleFiles)},
				{Label: "终端", Accelerator: "Ctrl+`", Click: onMain(a.toggleTerminal)},
				{Label: "定时任务", Click: onMain(a.openTasks)},
				mygo.Separator(),
				{Role: mygo.RoleToggleFullScreen},
			}
			if mygo.IsDev() {
				viewItems = append(viewItems, mygo.Separator(), &mygo.MenuItem{
					Role: mygo.RoleToggleDevTools,
				})
			}
			items[i] = &mygo.MenuItem{Role: mygo.RoleViewMenu, Submenu: viewItems}
		}
	}
	mygo.App.SetMenu(mygo.NewMenu(items))
}
