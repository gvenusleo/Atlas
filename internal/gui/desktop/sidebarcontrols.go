package desktop

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

func (a *App) sidebarControls() {
	ui.Watch(func() string {
		a.clockTick.Get()
		return a.now().Format(time.DateOnly)
	}, func(_, _ string) {
		if a.prefs.Sidebar.Mode == kit.ByTime {
			a.bumpNav()
		}
	})
	view := ui.NewMemo(func() kit.SidebarView {
		a.nav.rev.Get()
		return a.prefs.Sidebar
	})
	ui.Row().Style(s.Align(s.Center), s.Gap(space1), s.Padding(0, sidebarInset)).Children(func() {
		quietButton("会话视图", nil).Style(selectTriggerCompactStyle).
			Tooltip("会话视图").Menu(a.sidebarMenu).Children(func() {
			ui.Text(func() string { return view.Get().ModeLabel() }).Style(
				s.FontSize(uiSize), s.SingleLine(true), s.TextColor(s.Palette.TextMuted),
			)
			ui.Icon(chevronDownIcon).Style(s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted))
		})
		ui.Box().Style(s.Grow(1))
		ui.DynamicOn(func() string { return view.Get().Filter }, func(filter string) {
			if filter != "" {
				if filter != kit.FilterRunning {
					ui.DynamicOn(func() int {
						a.nav.rev.Get()
						return kit.RunningCount(a.nav.infos)
					}, func(n int) {
						if n > 0 {
							label := "运行中 " + compactCount(n)
							quietButton(label, func() {
								a.filterSessions(kit.FilterRunning)
							}).Tooltip("只看运行中的会话").Style(
								textBtnStyle, s.Gap(space1),
							).Children(func() {
								loading.Pulse(loading.Options{
									Size: runningSize, Color: s.Palette.TextMuted,
								})
								ui.Text(compactCount(n)).Style(
									s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
								)
							})
						}
					})
				}
				clearFilter := func() { a.filterSessions("") }
				quietButton("清除筛选", clearFilter).Tooltip("清除筛选").Style(
					textBtnStyle, s.Gap(space1), s.Background(tokenFillSelected),
				).Children(func() {
					ui.Text(a.prefs.Sidebar.FilterLabel()).Style(s.FontSize(captionSize))
					ui.Icon(closeIcon).Style(s.FontSize(iconXS))
				})
				return
			}
			ui.DynamicOn(func() int {
				a.nav.rev.Get()
				return kit.RunningCount(a.nav.infos)
			}, func(n int) {
				if n > 0 {
					textButton("运行中 "+compactCount(n), "只看运行中的会话", func() {
						a.filterSessions(kit.FilterRunning)
					})
				}
			})
		})
	})
}

func (a *App) sidebarMenu(m *ui.Menu) {
	v := a.prefs.Sidebar
	for _, mode := range kit.SidebarModes(a.nav.infos, v.Mode) {
		label := kit.SidebarView{Mode: mode}.ModeLabel()
		m.Item(label).Radio(v.Mode == mode).OnClick(func() {
			v.Mode = mode
			a.setSidebarView(v)
		})
	}
	m.Separator()
	if v.Mode == kit.ByProject {
		m.Submenu("项目排序", func(m *ui.Menu) {
			for i, label := range []string{"手动排序", "最近更新"} {
				m.Item(label).Radio(v.RecentProjects == (i == 1)).OnClick(func() {
					v.RecentProjects = i == 1
					a.setSidebarView(v)
				})
			}
		})
	}
	m.Submenu("筛选", func(m *ui.Menu) {
		for _, filter := range kit.SidebarFilters() {
			if filter == kit.FilterArchived {
				m.Separator()
			}
			label := kit.SidebarView{Filter: filter}.FilterLabel()
			m.Item(label).Radio(v.Filter == filter).OnClick(func() { a.filterSessions(filter) })
		}
	})
	m.Separator()
	m.Item("紧凑").Radio(!v.IsDetailed()).OnClick(func() {
		v.Density = kit.Compact
		a.setSidebarView(v)
	})
	m.Item("详细").Radio(v.IsDetailed()).OnClick(func() {
		v.Density = kit.Detailed
		a.setSidebarView(v)
	})
	var keys []string
	for _, g := range a.nav.sections {
		if g.Title != "" {
			keys = append(keys, g.Key)
		}
	}
	if len(keys) > 0 {
		m.Separator()
		m.Item("全部折叠").OnClick(func() { a.setGroupsOpen(keys, false) })
		m.Item("全部展开").OnClick(func() { a.setGroupsOpen(keys, true) })
	}
}

func (a *App) filterSessions(filter string) {
	v := a.prefs.Sidebar
	v.Filter = filter
	a.setSidebarView(v)
}

func (a *App) setSidebarView(v kit.SidebarView) {
	prev := a.prefs.Sidebar
	if prev == v {
		return
	}
	a.prefs.Sidebar = v
	if prev.Filter != v.Filter || prev.Mode != v.Mode {
		a.nav.scroll.ScrollTo(0, 0)
		a.nav.collapsed.Clear()
		a.syncCollapsedSet()
	}
	a.bumpNav()
	if prev.Filter == v.Filter {
		a.savePrefs()
	}
}

// 筛选时临时展开匹配分组，退出后恢复本地折叠偏好。
func (a *App) syncCollapsedSet() {
	if a.prefs.Sidebar.Filter != "" {
		return
	}
	keys := slices.Clone(a.prefs.SessionGroupCollapsed)
	for i, key := range keys {
		keys[i] = strings.TrimPrefix(key, viewFoldPrefix)
	}
	a.nav.collapsed.Replace(keys...)
}

func (a *App) setGroupsOpen(keys []string, open bool) {
	for _, key := range keys {
		a.nav.collapsed.Set(key, !open)
	}
	if a.prefs.Sidebar.Filter != "" {
		return
	}
	folded := a.nav.collapsed.PeekKeys()
	for i, key := range folded {
		if g, ok := a.findGroupByKey(key); ok && !g.Project {
			folded[i] = viewFoldPrefix + key
		} else if slices.Contains(a.prefs.SessionGroupCollapsed, viewFoldPrefix+key) {
			folded[i] = viewFoldPrefix + key
		}
	}
	slices.Sort(folded)
	a.prefs.SessionGroupCollapsed = folded
	a.post(a.saveSessionGroupCollapsed)
}
