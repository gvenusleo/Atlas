package desktop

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
				a.post(func() {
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
					a.post(a.openSettings)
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
					{Label: "关闭", Accelerator: "Cmd+W", Click: a.handleMenuClose},
				},
			}
		case mygo.RoleViewMenu:
			a.menuChanges = &mygo.MenuItem{
				Label: "更改", Accelerator: "Cmd+Shift+G", Click: onMain(a.toggleChanges),
			}
			a.menuOutline = &mygo.MenuItem{
				Label: "会话大纲", Accelerator: "Cmd+Shift+O",
				Click: onMain(func() {
					if !a.showTasks && a.current != nil {
						a.current.toggleOutline()
					}
				}),
			}
			a.menuSideChat = &mygo.MenuItem{
				Label: "旁白", Accelerator: "Cmd+;", Click: onMain(a.toggleSideChat),
			}
			viewItems := []*mygo.MenuItem{
				{Label: "搜索…", Click: onMain(a.openLauncher)},
				mygo.Separator(),
				{Label: "切换侧栏", Accelerator: "Cmd+B", Click: onMain(a.toggleSidebar)},
				a.menuChanges,
				{Label: "文件", Accelerator: "Cmd+Shift+E", Click: onMain(a.toggleFiles)},
				{Label: "终端", Accelerator: "Ctrl+`", Click: onMain(a.toggleTerminal)},
				a.menuOutline,
				a.menuSideChat,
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

func (a *App) syncMenuState(ch *chat) {
	if a.menuChanges != nil {
		enabled := a.hasRepos(ch)
		if a.menuChanges.IsEnabled() != enabled {
			a.menuChanges.SetEnabled(enabled)
		}
	}
	if a.menuOutline != nil {
		enabled := !a.showTasks && ch.hasOutline()
		if a.menuOutline.IsEnabled() != enabled {
			a.menuOutline.SetEnabled(enabled)
		}
	}
	if a.menuSideChat != nil {
		enabled := !a.showTasks && a.canSideChat(ch)
		if a.menuSideChat.IsEnabled() != enabled {
			a.menuSideChat.SetEnabled(enabled)
		}
	}
}

func (a *App) handleMenuClose(_ *mygo.MenuItem, win *mygo.Window) {
	if win == nil {
		return
	}
	if win != a.win {
		win.Close()
		return
	}
	a.post(a.closeActiveOrWindow)
}

func (a *App) closeActiveOrWindow() {
	if !a.showTasks && a.inspectorFocused() && a.closeActiveInspectorTab(a.current) {
		return
	}
	a.win.Close()
}

func (a *App) closeActiveInspectorTab(ch *chat) bool {
	if ch == nil {
		return false
	}
	switch {
	case ch.panelOpen(filesPanel) && ch.files != nil && len(ch.files.tabs) > 0:
		if a.unsaved.ch == nil {
			a.closeFileTab(ch, ch.files.tabs[ch.files.active])
			if a.unsaved.open == nil || !a.unsaved.open.Peek() {
				ch.files.focus.Focus()
			}
		}
		return true
	case ch.panelOpen(termPanel) && len(ch.terms) > 0:
		a.requestCloseTerms(ch, []*shell{ch.terms[ch.termTab]})
		return true
	default:
		return false
	}
}
