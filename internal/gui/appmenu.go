package gui

import (
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
)

// installAppMenu 在 macOS 上定制 MyGo 的默认菜单，沿用系统菜单角色。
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
	submenu := slices.Clone(items[app].Submenu)
	about := slices.IndexFunc(submenu, func(item *mygo.MenuItem) bool {
		return item.Role == mygo.RoleAbout
	})
	if about < 0 {
		return
	}
	settings := &mygo.MenuItem{
		Label: "设置…", Accelerator: "Cmd+,",
		Click: func(*mygo.MenuItem, *mygo.Window) {
			a.win.Update(func() {
				a.reveal()
				a.openSettings()
			})
		},
	}
	submenu = slices.Insert(submenu, about+1, updater.MenuItem(), mygo.Separator(), settings)
	items[app] = &mygo.MenuItem{Role: mygo.RoleAppMenu, Submenu: submenu}
	for i, item := range items {
		if item.Role == mygo.RoleViewMenu {
			// 原生界面没有可重新载入或缩放的网页。
			viewItems := []*mygo.MenuItem{{Role: mygo.RoleToggleFullScreen}}
			// 窗口默认用同一个条件启用检查器。
			if mygo.IsDev() {
				viewItems = append(viewItems, mygo.Separator(), &mygo.MenuItem{
					Role: mygo.RoleToggleDevTools,
				})
			}
			items[i] = &mygo.MenuItem{Role: mygo.RoleViewMenu, Submenu: viewItems}
			break
		}
	}
	mygo.App.SetMenu(mygo.NewMenu(items))
}
