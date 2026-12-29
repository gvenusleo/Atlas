package mobile

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// sidebarControls 渲染抽屉顶部的视图控制条：左侧切换分组视图，右侧显示当前筛选或运行中快捷筛选。
func (a *App) sidebarControls() {
	ui.Row().Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space1),
		s.Padding(0, kit.Space2, kit.Space1, kit.Space2), s.NoShrink(true),
	).Children(func() {
		ui.ButtonBase().Label("会话视图").OnClick(func() { a.sidebarOpen.Set(true) }).
			Style(mStatusPillStyle).Children(func() {
			ui.Text(func() string { return a.sidebar.Get().ModeLabel() }).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
			ui.Icon(kit.ChevronDownIcon).Style(
				s.FontSize(kit.IconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		})
		ui.Box().Style(s.Grow(1))
		ui.DynamicOn(func() string { return a.sidebar.Get().Filter }, func(filter string) {
			if filter != "" {
				if filter != kit.FilterRunning {
					a.sidebarRunningBadge()
				}
				a.sidebarFilterChip(filter)
				return
			}
			a.sidebarRunningQuickFilter()
		})
	})
}

func (a *App) sidebarFilterChip(filter string) {
	label := kit.SidebarView{Filter: filter}.FilterLabel()
	ui.ButtonBase().Label("清除筛选").OnClick(func() { a.setSidebarFilter("") }).
		Style(mStatusPillStyle, kit.SelectedFillStyle).Children(func() {
		ui.Text(label).Style(
			s.FontSize(mCaptionSize), s.TextColor(s.Palette.Text), s.SingleLine(true),
		)
		ui.Icon(kit.CloseIcon).Style(
			s.FontSize(kit.IconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
	})
}

func (a *App) sidebarRunningBadge() {
	ui.DynamicOn(func() int {
		a.sessionsRev.Get()
		return kit.RunningCount(a.sessions)
	}, func(n int) {
		if n <= 0 {
			return
		}
		countText := strconv.Itoa(n)
		ui.ButtonBase().Label("运行中 " + countText).
			OnClick(func() { a.setSidebarFilter(kit.FilterRunning) }).
			Style(mStatusPillStyle).Children(func() {
			loading.Pulse(loading.Options{Size: kit.IconSM, Color: s.Palette.TextMuted})
			ui.Text(countText).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
}

func (a *App) sidebarRunningQuickFilter() {
	ui.DynamicOn(func() int {
		a.sessionsRev.Get()
		return kit.RunningCount(a.sessions)
	}, func(n int) {
		if n <= 0 {
			return
		}
		text := "运行中 " + strconv.Itoa(n)
		ui.ButtonBase().Label(text).
			OnClick(func() { a.setSidebarFilter(kit.FilterRunning) }).
			Style(mStatusPillStyle).Children(func() {
			loading.Pulse(loading.Options{Size: kit.IconSM, Color: s.Palette.TextMuted})
			ui.Text(text).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
}

// collapsedSummary 在折叠分组标题右侧展示运行中、未读与异常计数摘要。
func collapsedSummary(g kit.SidebarGroup) {
	if g.Running == 0 && g.Unread == 0 && g.Failed == 0 {
		return
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true)).Children(func() {
		for _, stat := range []struct {
			count int
			label string
			color s.Color
		}{
			{g.Running, "运行中", s.Palette.TextMuted},
			{g.Unread, "未读", s.Palette.Accent},
			{g.Failed, "异常", s.Palette.Danger},
		} {
			if stat.count <= 0 {
				continue
			}
			countText := strconv.Itoa(stat.count)
			ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true)).
				Label(stat.label + " " + countText).Children(func() {
				if stat.label == "运行中" {
					loading.Pulse(loading.Options{Size: kit.IconSM, Color: stat.color})
				} else {
					kit.InlineStatusDot(stat.color)
				}
				ui.Text(countText).Style(s.FontSize(mCaptionSize), s.TextColor(stat.color))
			})
		}
	})
}

var (
	mSidebarChipStyle = s.Of(
		s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.Radius(kit.RadiusMD),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Gap(kit.Space1),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	)
	mSidebarChipSelectedStyle = s.Of(
		kit.SelectedFillStyle,
		s.BorderColor(s.Palette.Accent),
	)
)

// sidebarSheet 渲染移动端会话视图配置底部面板，涵盖分组方式、项目排序、筛选、密度与批量折叠。
func (a *App) sidebarSheet() {
	uimobile.Sheet(a.sidebarOpen, uimobile.SheetOptions{
		Detents: []float32{0.62, 0.86},
		Label:   "会话视图",
	}, func() {
		sheetScaffold("会话视图", nil, func() {
			sheetDoneButton("完成", func() { a.sidebarOpen.Set(false) })
		}, func() {
			ui.Dynamic(a.sidebarSheetBody)
		})
	})
}

func (a *App) sidebarSheetBody() {
	a.sessionsRev.Get()
	v := a.sidebar.Get()
	a.sidebarModeSection(v)
	if v.Mode == kit.ByProject {
		a.sidebarProjectSortSection(v)
	}
	a.sidebarFilterSection(v)
	a.sidebarDensitySection(v)
	a.sidebarFoldSection(v)
}

func (a *App) sidebarModeSection(v kit.SidebarView) {
	modes := kit.SidebarModes(a.sessions, v.Mode)
	ui.Text("分组方式").Style(mSectionTitleStyle)
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
		for _, mode := range modes {
			label := kit.SidebarView{Mode: mode}.ModeLabel()
			sidebarChip("mode-"+mode, label, v.Mode == mode, false, func() {
				next := v
				next.Mode = mode
				a.setSidebarView(next)
			})
		}
	})
}

func (a *App) sidebarProjectSortSection(v kit.SidebarView) {
	ui.Text("项目排序").Style(mSectionTitleStyle)
	ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		sidebarChip("sort-manual", "手动排序", !v.RecentProjects, true, func() {
			next := v
			next.RecentProjects = false
			a.setSidebarView(next)
		})
		sidebarChip("sort-recent", "按最近更新", v.RecentProjects, true, func() {
			next := v
			next.RecentProjects = true
			a.setSidebarView(next)
		})
	})
}

func (a *App) sidebarFilterSection(v kit.SidebarView) {
	filters := kit.SidebarFilters()
	ui.Text("筛选").Style(mSectionTitleStyle)
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
		for _, filter := range filters {
			label := kit.SidebarView{Filter: filter}.FilterLabel()
			sidebarChip("filter-"+filter, label, v.Filter == filter, false, func() {
				a.setSidebarFilter(filter)
			})
		}
	})
}

func (a *App) sidebarDensitySection(v kit.SidebarView) {
	ui.Text("显示密度").Style(mSectionTitleStyle)
	ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		sidebarChip("density-compact", "紧凑", !v.IsDetailed(), true, func() {
			next := v
			next.Density = kit.Compact
			a.setSidebarView(next)
		})
		sidebarChip("density-detailed", "详细", v.IsDetailed(), true, func() {
			next := v
			next.Density = kit.Detailed
			a.setSidebarView(next)
		})
	})
}

func (a *App) sidebarFoldSection(v kit.SidebarView) {
	hasTitled := false
	for _, g := range v.Groups(a.sessions, a.prefs.ProjectOrder, time.Now()) {
		if g.Title != "" {
			hasTitled = true
			break
		}
	}
	if !hasTitled {
		return
	}
	equalHalf := s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(false), s.Shrink(1))
	ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		mSegmentButton(kit.BtnSecondary, nil, "全部折叠", false, func() {
			a.collapseAllGroups(true)
		}).Style(equalHalf)
		mSegmentButton(kit.BtnSecondary, nil, "全部展开", false, func() {
			a.collapseAllGroups(false)
		}).Style(equalHalf)
	})
}

func sidebarChip(key, label string, selected, equal bool, onTap func()) {
	textColor := s.Palette.Text
	weight := s.Regular
	btn := ui.ButtonBase().Key(key).Label(label).OnClick(onTap).Style(mSidebarChipStyle)
	if selected {
		textColor = s.Palette.Accent
		weight = s.Medium
		btn.Style(mSidebarChipSelectedStyle)
	}
	if equal {
		btn.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(false), s.Shrink(1))
	}
	btn.Children(func() {
		ui.Text(label).Style(
			s.FontSize(mCaptionSize), s.FontWeight(weight),
			s.TextColor(textColor), s.SingleLine(true),
		)
	})
}

// groupFormSheet 渲染新建或重命名自定义组的底部表单面板。
func (a *App) groupFormSheet() {
	c := ui.Current()
	uimobile.Sheet(a.groupFormOpen, uimobile.SheetOptions{
		Detents: []float32{0.38},
		Label:   "组名",
	}, func() {
		var inputEl ui.Element
		titleFn := func() string {
			a.groupFormOpen.Get()
			if a.groupOriginal != "" {
				return "重命名组"
			}
			return "新建组"
		}
		saveDisabled := func() bool {
			a.groupFormOpen.Get()
			name := strings.TrimSpace(a.groupName.Get())
			return name == "" || name == a.groupOriginal
		}
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4, kit.Space6, kit.Space4),
			s.Gap(kit.Space3),
		).Children(func() {
			ui.Text(titleFn).Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
			mTextField("m-group-name", a.groupName, "输入组名", false).
				ReturnKey(ui.ReturnDone).
				OnSubmit(a.submitGroup).
				Style(s.Width(s.Fill)).
				Ref(&inputEl)
			mButton(kit.BtnPrimary, nil, "保存", saveDisabled, a.submitGroup).
				Style(s.Width(s.Fill))
		})
		ui.Effect(func() {
			if a.groupFormOpen.Get() {
				c.Post(func() {
					if a.groupFormOpen.Peek() && inputEl.Valid() {
						inputEl.Focus()
					}
				})
			}
		})
	})
}
