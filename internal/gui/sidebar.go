package gui

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	// groupLimit 是每组默认显示的会话数，其余收在“显示更多”之后。
	groupLimit = 8
	// moreSize 是行尾 ⋯ 按钮的边长，同时作为行尾槽最小宽度以防悬停时跳动。
	moreSize = 20
	// runningSize 是行尾运行中指示器的边长。
	runningSize = 16
	// 侧栏入口和底部按钮使用相同的内边距，以便左缘对齐。
	sidebarInset = space2
)

var (
	sidebarEntryStyle = s.Of(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
		s.Padding(space1, space2), s.Radius(radiusSM),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	sidebarEntryActiveStyle = s.Of(
		s.Background(tokenFillSelected),
		s.Hover(s.Background(tokenFillSelected)),
	)
	sidebarGroupHeadStyle = s.Of(
		s.Align(s.Center), s.Padding(space1, space2), s.Radius(radiusSM),
		s.Hover(s.Background(tokenFillHover)),
	)
	sidebarGroupArrowStyle = s.Of(
		s.FontSize(iconSM), s.NoShrink(true), s.TextColor(s.Palette.TextMuted),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
	)
	sidebarShowMoreStyle = s.Of(
		s.Justify(s.Start), s.Padding(space1, space2), s.Radius(radiusSM),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	sidebarItemBaseStyle = s.Of(
		s.Padding(space1, space2),
		s.Gap(space1+2),
		s.Hover(s.Background(tokenFillHover)),
	)
	sidebarItemSelectedStyle = s.Of(
		s.Background(tokenFillSelected),
		s.TextColor(s.Palette.Text),
		s.Hover(s.Background(tokenFillSelected)),
	)
	sidebarTrailNormalStyle = s.Of(
		s.Align(s.Center), s.Justify(s.End),
		s.GroupHover(s.Opacity(0)), s.GroupFocusWithin(s.Opacity(0)),
	)
	sidebarTrailMoreStyle = s.Of(
		s.Position(s.Absolute), s.Right(0), s.Top(0),
		s.Width(moreSize), s.Height(moreSize), s.NoShrink(true), s.Radius(radiusSM),
		s.Justify(s.Center), s.Align(s.Center),
		s.Invisible(true),
		s.GroupHover(s.Invisible(false)), s.GroupFocusWithin(s.Invisible(false)),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
)

// sidebarState 集中管理侧栏会话列表、分组拖动、展开动画与布局状态。
type sidebarState struct {
	infos          []protocol.SessionInfo // 侧栏会话，按更新时间倒序
	groups         []group                // 侧栏分组，按保存的顺序排列
	listed         bool                   // 会话列表至少读到过一次；之前列表为空不说明没有会话
	reading        bool
	readAgain      bool
	duringDrag     *sessionList // 拖动期间最新的查询结果
	scroll         *ui.ScrollState
	drag           groupDragState
	dragKey        *ui.Signal[string]
	dragOverKey    *ui.Signal[string]
	dragOverAfter  *ui.Signal[bool]
	groupSaveRetry bool // 分组偏好上次保存失败，刷新后重试
	foldSaveRetry  bool
	collapsed      *ui.Set[string] // 已折叠的目录分组键
	more           *ui.Set[string] // 已点“显示更多”的目录分组
	widthSig       *ui.Signal[float32]
	hiddenSig      *ui.Signal[bool]
	selectedSig    *ui.Signal[string]
	rev            *ui.Signal[int]
	listEl         ui.Element // 侧栏列表元素，用于检查键盘导航状态
}

func newSidebarState() sidebarState {
	return sidebarState{
		scroll:        ui.NewScrollState(),
		dragKey:       ui.NewSignal(""),
		dragOverKey:   ui.NewSignal(""),
		dragOverAfter: ui.NewSignal(false),
		collapsed:     ui.NewSet[string](),
		more:          ui.NewSet[string](),
		widthSig:      ui.NewSignal[float32](sidebarDefault),
		hiddenSig:     ui.NewSignal(false),
		selectedSig:   ui.NewSignal(""),
		rev:           ui.NewSignal(0),
	}
}

func (a *App) sidebarKeyNav() bool {
	return a.nav.listEl != (ui.Element{}) && a.nav.listEl.FocusVisible()
}

func (a *App) syncCollapsedSet() {
	if a.nav.collapsed == nil {
		return
	}
	a.nav.collapsed.Replace(a.prefs.SessionGroupCollapsed...)
}

// sidebar 构建左栏，底部工具栏在会话列表滚动时保持可见。
func (a *App) sidebar() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		// 顶部留给窗口控件，同时可以拖动窗口。
		ui.Row().Style(titleBarHeightAttr()).DragWindow()
		a.entries()
		a.sidebarBody()
		a.sidebarFooter()
	})
}

func (a *App) sidebarBody() {
	type bodyMode int
	const (
		modeError bodyMode = iota
		modeLoading
		modeEmpty
		modeList
	)
	mode := func() bodyMode {
		a.nav.rev.Get()
		err := a.errSig.Get()
		switch {
		case !a.nav.listed && err != "":
			return modeError
		case !a.nav.listed:
			return modeLoading
		case len(a.nav.infos) == 0 && err != "":
			return modeError
		case len(a.nav.infos) == 0:
			return modeEmpty
		default:
			return modeList
		}
	}
	ui.DynamicOn(mode, func(m bodyMode) {
		switch m {
		case modeError:
			panelError("读取会话失败", a.errSig, "重试", a.refresh)
		case modeLoading:
			panelLoading("正在读取会话…")
		case modeEmpty:
			panelEmpty(nil, "没有会话", "发送消息后，会话会列在这里", "", nil)
		case modeList:
			a.sessionGroups()
			ui.Show(func() bool { return a.errSig.Get() != "" }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.Padding(space1, sidebarInset)).
					Children(func() {
						ui.Text(a.errSig).Style(
							s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
							s.Grow(1), s.MinWidth(0),
						).Selectable()
						textButton("重试", "重新读取会话列表", a.refresh)
					})
			})
		}
	})
}

func (a *App) sidebarFooter() {
	ui.Row().Style(s.Padding(sidebarInset), s.Gap(space1), s.Align(s.Center)).Children(func() {
		iconButton(settingsIcon, "设置", barButton, a.openSettings).Key("sidebar-settings")
		ui.Show(a.hasUpdateSig, func() {
			uiIconButton(downloadIcon, "查看更新", barButton,
				true, false, updater.CheckForUpdates).Key("sidebar-update")
		})
	})
}

// entries 画列表上方不随之滚动的固定入口：新建会话、搜索（启动器）与定时任务。
func (a *App) entries() {
	ui.Column().Style(s.Padding(0, sidebarInset, space1, sidebarInset), s.Gap(space1/2)).Children(func() {
		newBtn := entry(entrySpec{
			icon: plusIcon, label: "新建会话", primary: true, click: a.newChat,
		})
		newBtn.ContextMenu(func(m *ui.Menu) {
			if a.hasExternalAgents() {
				a.newAgentMenu(a.newCwd)(m)
			}
		})
		entry(entrySpec{icon: searchIcon, label: "搜索", click: a.openLauncher})
		entry(entrySpec{
			icon:   clockIcon,
			label:  "定时任务",
			active: a.showTasksSig.Get,
			dot: func() bool {
				a.tasksRev.Get()
				return a.tasksNeedLook()
			},
			click: a.openTasks,
		})
	})
}

func (a *App) newAgentMenu(cwd string) func(*ui.Menu) {
	return func(m *ui.Menu) {
		m.Item("用 Atlas（内置）新建会话").OnClick(func() {
			a.newChatWithAgent(cwd, "")
		})
		m.Separator()
		for _, ag := range a.externalAgents() {
			id := ag.ID
			m.Item("用 " + ag.Name + " 新建会话").OnClick(func() {
				a.newChatWithAgent(cwd, id)
			})
		}
	}
}

// entrySpec 是侧栏一个入口的样子：primary 的图标放在圆形底色里，突出它是主要操作；
// active 表示主区正显示它；dot 在行尾画状态点。
type entrySpec struct {
	icon    *ui.SVG
	label   string
	primary bool
	active  func() bool
	dot     func() bool
	click   func()
}

// entry 画一个入口：图标加文字，外观与会话行一致，选中时与选中的会话行一样。
func entry(e entrySpec) ui.Element {
	btn := ui.ButtonBase().Style(sidebarEntryStyle).Label(e.label).OnClick(e.click)
	if e.active != nil {
		btn.Style(s.When(e.active, sidebarEntryActiveStyle))
	}
	btn.Children(func() {
		slotStyle := s.Of(
			s.Width(space5), s.Height(space5), s.NoShrink(true),
			s.Radius(radiusMD), s.Justify(s.Center), s.Align(s.Center),
		)
		size := float32(iconMD)
		color := s.Palette.TextMuted
		if e.primary {
			slotStyle = s.Of(slotStyle, s.Background(tokenFillHover))
			size, color = iconSM, s.Palette.Text
		}
		ui.Row().Style(slotStyle).Children(func() {
			ui.Icon(e.icon).Style(s.FontSize(size), s.TextColor(color))
		})
		ui.Text(e.label).Style(s.FontSize(uiSize), s.SingleLine(true), s.Grow(1))
		if e.dot != nil {
			ui.Show(e.dot, func() {
				statusDotAccent()
			})
		}
	})
	return btn
}

// statusDot 画一个小圆点，放在与运行中指示器同大的方框里居中，两者的中心对齐。
func statusDot(color s.Color) {
	ui.Row().Style(
		s.Width(runningSize), s.Height(runningSize), s.NoShrink(true),
		s.Justify(s.Center), s.Align(s.Center),
	).Children(func() {
		ui.Row().Style(s.Width(space1), s.Height(space1), s.Radius(radiusXS), s.Background(color))
	})
}

func statusDotAccent() {
	ui.Row().Style(
		s.Width(runningSize), s.Height(runningSize), s.NoShrink(true),
		s.Justify(s.Center), s.Align(s.Center),
	).Children(func() {
		ui.Row().Style(s.Width(space1), s.Height(space1), s.Radius(radiusXS), accentFgBgAttr())
	})
}

// groupView 构建一个目录分组：标题可折叠，折叠后标题尾部显示会话数；
// 默认列出最近的会话和当前会话，其余收在“显示更多”之后。
func (a *App) groupView(groupKey string, selectedSel *ui.Selector[string]) {
	findGroup := func() (group, int, bool) {
		for i, g := range a.nav.groups {
			if g.key == groupKey {
				return g, i, true
			}
		}
		return group{}, -1, false
	}
	open := ui.NewSignal(!a.nav.collapsed.PeekHas(groupKey))
	ui.Watch(func() bool {
		return !a.nav.collapsed.Has(groupKey) && a.nav.dragKey.Get() != groupKey
	}, func(want, _ bool) {
		open.Set(want)
	})

	section := ui.Column().Key(groupKey).Style(
		s.Gap(space1/2), s.NoShrink(true),
		s.Margin(func() s.Edges {
			a.nav.rev.Get()
			if _, idx, ok := findGroup(); ok && idx > 0 {
				return s.Pad(space1+2, 0, 0, 0)
			}
			return s.Edges{}
		}),
	)
	// 拖拽落点指示线：不改 BorderWidth，用 DrawOver 绘制以免触发布局抖动。
	section.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if a.nav.dragKey.Peek() == "" || a.nav.dragOverKey.Peek() != groupKey {
			return
		}
		y := r.Y
		if a.nav.dragOverAfter.Peek() {
			y = r.Y + r.H - 2
		}
		p.Fill(ui.Rect{X: r.X + space1, Y: y, W: max(r.W-space2, 2), H: 2}, s.Palette.Accent, 1)
	})
	ui.Effect(func() {
		a.nav.dragKey.Get()
		a.nav.dragOverKey.Get()
		a.nav.dragOverAfter.Get()
		section.Repaint()
	})
	if groupKey != "" {
		a.bindGroupDrop(section, groupKey)
	}

	section.Children(func() {
		co := ui.CollapsibleBase(open)
		title := func() string {
			a.nav.rev.Get()
			g, _, ok := findGroup()
			if !ok {
				return ""
			}
			if a.nav.collapsed.Has(groupKey) {
				return g.title + " · " + strconv.Itoa(len(g.infos))
			}
			return g.title
		}
		tooltip := func() string {
			a.nav.rev.Get()
			g, _, _ := findGroup()
			return g.cwd
		}
		header := co.Trigger.Group().TabStop(false).Style(sidebarGroupHeadStyle).
			Label(title).Tooltip(tooltip).KeepFocus().ContextMenu(func(m *ui.Menu) {
			if g, _, ok := findGroup(); ok {
				a.groupMenu(g)(m)
			}
		})
		header.OnChange(func() {
			a.setGroupOpen(groupKey, open.Peek())
		})
		if groupKey != "" {
			header.DragFrom(func() any {
				if len(a.nav.groups) <= 1 || a.nav.hiddenSig.Peek() {
					return nil
				}
				return groupDragValue{groupKey}
			}).OnDragging(func(dragging bool) {
				if dragging {
					a.nav.drag.key = groupKey
					a.nav.dragKey.Set(groupKey)
					return
				}
				if a.nav.drag.key == groupKey {
					if a.endGroupDrag() {
						a.saveSessionGroups()
					}
				}
			})
		}
		header.Style(s.When(func() bool { return a.nav.dragKey.Get() == groupKey },
			s.Opacity(0.45), s.Background(tokenFillPressed), s.Hover(s.Background(tokenFillPressed)),
		))
		header.Children(func() {
			ui.Text(title).Style(
				s.FontSize(captionSize), s.FontWeight(s.Bold),
				s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true),
			)
			c := ui.Current()
			ui.Icon(func() *ui.SVG {
				if c.Direction() == ui.RightToLeft {
					return chevronLeftIcon
				}
				return chevronIcon
			}).Style(sidebarGroupArrowStyle, chevronAnimAttr, s.Rotate(func() float32 {
				if !open.Get() {
					return 0
				}
				if c.Direction() == ui.RightToLeft {
					return -90
				}
				return 90
			}))
		})
		co.Panel(func(panel ui.Element) {
			panel.Style(s.NoShrink(true), s.Gap(space1/2), collapsiblePanelAttr)
			a.groupSessions(groupKey, selectedSel)
		})
	})
}

func (a *App) groupMenu(g group) func(*ui.Menu) {
	return func(m *ui.Menu) {
		if g.cwd != "" {
			m.Item("在此组内新建会话").OnClick(func() {
				a.newChatAt(g.cwd)
			})
			if a.hasExternalAgents() {
				if a.defaultAgentID() != "" {
					m.Item("在此组内用 Atlas（内置）新建会话").OnClick(func() {
						a.newChatWithAgent(g.cwd, "")
					})
				}
				for _, ag := range a.externalAgents() {
					id := ag.ID
					m.Item("在此组内用 " + ag.Name + " 新建会话").OnClick(func() {
						a.newChatWithAgent(g.cwd, id)
					})
				}
			}
			m.Separator()
			dirItems(m, g.cwd)
			m.Separator()
		}
		m.Item("删除组内所有会话…").Disabled(len(a.dialog.groupDelete.ids) > 0).OnClick(func() {
			a.askDeleteGroup(g)
		})
	}
}

func (a *App) setGroupOpen(key string, open bool) {
	collapsed := a.prefs.SessionGroupCollapsed
	i := slices.Index(collapsed, key)
	if open == (i < 0) {
		return
	}
	if open {
		a.prefs.SessionGroupCollapsed = slices.Delete(collapsed, i, i+1)
	} else {
		a.prefs.SessionGroupCollapsed = append(collapsed, key)
	}
	a.syncCollapsedSet()
	a.post(a.saveSessionGroupCollapsed)
}

func (a *App) findGroupByKey(key string) (group, bool) {
	for _, g := range a.nav.groups {
		if g.key == key {
			return g, true
		}
	}
	return group{}, false
}

func (a *App) findSessionInfo(id string) (protocol.SessionInfo, bool) {
	for _, info := range a.nav.infos {
		if info.SessionID == id {
			return info, true
		}
	}
	return protocol.SessionInfo{}, false
}

func (a *App) groupSessions(groupKey string, selectedSel *ui.Selector[string]) {
	visibleIDs := ui.NewMemoFunc(func() []string {
		a.nav.rev.Get()
		g, ok := a.findGroupByKey(groupKey)
		if !ok {
			return nil
		}
		list := a.visible(g, a.nav.selectedSig.Get(), a.nav.more.Has(groupKey))
		ids := make([]string, len(list))
		for i, info := range list {
			ids[i] = info.SessionID
		}
		return ids
	}, slices.Equal)
	ui.For(visibleIDs, func(id string) string { return id }, func(id string) {
		a.session(id, groupKey, selectedSel)
	})
	ui.Show(func() bool {
		a.nav.rev.Get()
		g, ok := a.findGroupByKey(groupKey)
		if !ok {
			return false
		}
		shown := len(visibleIDs.Get())
		return len(g.infos)-shown > 0 || (len(g.infos) > groupLimit && a.nav.more.Has(groupKey))
	}, func() {
		expanded := func() bool { return a.nav.more.Has(groupKey) }
		label := func() string {
			a.nav.rev.Get()
			if expanded() {
				return "收起"
			}
			g, ok := a.findGroupByKey(groupKey)
			if !ok {
				return "显示更多"
			}
			hidden := len(g.infos) - len(visibleIDs.Get())
			if hidden > 0 {
				return fmt.Sprintf("显示更多（%d）", hidden)
			}
			return "显示更多"
		}
		ui.ButtonBase().Style(sidebarShowMoreStyle).Label(label).OnClick(func() {
			if a.nav.more.Has(groupKey) {
				a.nav.more.Delete(groupKey)
			} else {
				a.nav.more.Add(groupKey)
			}
		}).Children(func() {
			ui.Text(label).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// visible 保留最近的会话和选中的旧会话。“显示更多”展开其余会话。
func (a *App) visible(g group, selected string, showAll bool) []protocol.SessionInfo {
	if len(g.infos) <= groupLimit || showAll {
		return g.infos
	}
	if selected == "" {
		return g.infos[:groupLimit]
	}
	for _, info := range g.infos[groupLimit:] {
		if info.SessionID == selected {
			return append(slices.Clone(g.infos[:groupLimit]), info)
		}
	}
	return g.infos[:groupLimit]
}

// session 构建一个会话项：启用外部 Agent 或列表含外部会话时在标题左侧显示单色 Agent 图标，
// 标题之后是行尾；行尾平时是相对时间，运行中是脉动的指示器，出错或运行结束还没看过时是一个状态点，
// 悬停或键盘聚焦时换成 ⋯ 菜单。右键菜单与 ⋯ 相同；悬停提示给出完整标题、目录与更新时间。
func (a *App) session(id, groupKey string, selectedSel *ui.Selector[string]) {
	type rowMeta struct {
		label string
		icon  *ui.SVG
		cwd   string
	}
	metaFn := func() rowMeta {
		a.nav.rev.Get()
		a.agentsRev.Get()
		info, ok := a.findSessionInfo(id)
		if !ok {
			return rowMeta{}
		}
		label := info.Title
		if label == "" {
			label = "新会话"
		}
		var svg *ui.SVG
		if a.showSidebarAgentIcons() {
			svg = a.sessionAgentIcon(info)
		}
		return rowMeta{label: label, icon: svg, cwd: info.Cwd}
	}
	ui.DynamicOn(metaFn, func(meta rowMeta) {
		if meta.label == "" {
			return
		}
		menu := func(m *ui.Menu) {
			if info, ok := a.findSessionInfo(id); ok {
				g, _ := a.findGroupByKey(groupKey)
				a.sessionMenu(info, g.cwd)(m)
			}
		}
		tipFn := func() string {
			a.nav.rev.Get()
			info, ok := a.findSessionInfo(id)
			if !ok {
				return meta.label
			}
			if info.AgentID != "" {
				return meta.label + "\nAgent：" + a.sessionAgentName(info) + "\n" + info.Cwd + "\n" +
					info.UpdatedAt.Local().Format("2006-01-02 15:04")
			}
			return meta.label + "\n" + info.Cwd + "\n" +
				info.UpdatedAt.Local().Format("2006-01-02 15:04")
		}
		updatedFn := func() time.Time {
			a.nav.rev.Get()
			if info, ok := a.findSessionInfo(id); ok {
				return info.UpdatedAt
			}
			return time.Time{}
		}
		selectedFn := func() bool { return selectedSel.Is(id) }
		row := ui.SidebarItem(id, nil, meta.label).Key(id).Group().
			Style(sidebarItemBaseStyle).
			Style(s.When(selectedFn, sidebarItemSelectedStyle)).
			ContextMenu(menu).Tooltip(tipFn)
		row.Children(func() {
			if meta.icon != nil {
				sidebarAgentIcon(meta.icon, selectedFn)
			}
			a.trail(id, updatedFn, menu)
		})
	})
}

func (a *App) showSidebarAgentIcons() bool {
	if a.hasExternalAgents() {
		return true
	}
	return slices.ContainsFunc(a.nav.infos, func(info protocol.SessionInfo) bool {
		return info.AgentID != ""
	})
}

func (a *App) sessionAgentName(info protocol.SessionInfo) string {
	if info.AgentName != "" {
		return info.AgentName
	}
	return a.agentDisplayName(info.AgentID)
}

// sidebarAgentIcon 在会话标题左侧画单色 Agent 图标，通过 Order(-1) 排在 SidebarItem 标题之前。
func sidebarAgentIcon(svg *ui.SVG, selected func() bool) {
	ui.Row().Style(
		s.Order(-1), s.Width(iconXS), s.Height(iconXS), s.NoShrink(true),
		s.Justify(s.Center), s.Align(s.Center),
	).Children(func() {
		ui.Icon(svg).Style(
			s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted),
			s.GroupHover(s.TextColor(s.Palette.Text)),
			s.GroupFocusWithin(s.TextColor(s.Palette.Text)),
			s.When(selected, s.TextColor(s.Palette.Text)),
		)
	})
}

// trail 画行尾：平时是相对时间、运行中脉动或状态点，悬停或聚焦整行时由 Group 样式切换为 ⋯ 按钮。
func (a *App) trail(id string, updatedFn func() time.Time, menu func(*ui.Menu)) {
	ui.Row().Style(
		s.MinWidth(moreSize), s.Height(moreSize), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.End),
	).Children(func() {
		ui.Row().Style(s.Height(s.Fill), sidebarTrailNormalStyle).Children(func() {
			type trailKind int
			const (
				trailTime trailKind = iota
				trailRunning
				trailError
				trailUnread
			)
			kind := func() trailKind {
				a.nav.rev.Get()
				ch := a.chats[id]
				if ch != nil {
					ch.runSig.Get()
					ch.stateRev.Get()
					if ch.run.Running {
						return trailRunning
					}
					if ch.err != "" {
						return trailError
					}
					if ch.unread {
						return trailUnread
					}
					return trailTime
				}
				b := a.badges[id]
				if b.err != "" {
					return trailError
				}
				if b.unread {
					return trailUnread
				}
				return trailTime
			}
			ui.DynamicOn(kind, func(k trailKind) {
				switch k {
				case trailRunning:
					loading.Pulse(loading.Options{Size: runningSize, Color: s.Palette.TextMuted}).Label("运行中")
				case trailError:
					statusDot(s.Palette.Danger)
				case trailUnread:
					statusDotAccent()
				default:
					ui.Text(func() string {
						a.clockTick.Get()
						return ago(updatedFn())
					}).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
				}
			})
		})
		ui.ButtonBase().Key("more").Style(sidebarTrailMoreStyle).
			Label("更多").Menu(menu).Children(func() {
			ui.Icon(moreIcon).Style(s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// ago 把过去的时刻格式化为紧凑的相对时间。
func ago(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dw", int(d.Hours()/(7*24)))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d.Hours()/(30*24)))
	}
	return fmt.Sprintf("%dy", int(d.Hours()/(365*24)))
}

// sessionMenu 是会话的菜单，右键与行尾的 ⋯ 共用。
func (a *App) sessionMenu(info protocol.SessionInfo, groupCwd string) func(*ui.Menu) {
	canRename := info.AgentID == "" || info.Capabilities.Rename
	canDelete := info.AgentID == "" || info.Capabilities.Delete
	return func(m *ui.Menu) {
		hasAbove := false
		if canRename {
			hasAbove = true
			m.Item("重命名…").Shortcut(ui.Cmd, ui.KeyR).OnClick(func() {
				a.dialog.renameID = info.SessionID
				a.dialog.renameText.Set(info.Title)
				a.dialog.renameOpen.Set(true)
			})
		}
		if info.Cwd != "" && info.Cwd != groupCwd {
			if hasAbove {
				m.Separator()
			}
			hasAbove = true
			dirItems(m, info.Cwd)
		}
		if hasAbove {
			m.Separator()
		}
		deleteLabel := "删除此会话…"
		if !canDelete {
			deleteLabel = "从列表移除…"
		}
		m.Item(deleteLabel).Shortcut(ui.Cmd, ui.KeyBackspace).OnClick(func() {
			a.askDeleteSession(info.SessionID, !canDelete)
		})
	}
}

// dirItems 是针对一个目录的菜单项：在文件管理器中显示，复制路径。
func dirItems(m *ui.Menu, dir string) {
	m.Item(revealLabel()).OnClick(func() {
		mygo.Shell.ShowItemInFolder(dir)
	})
	m.Item("复制目录路径").OnClick(func() {
		mygo.Clipboard.WriteText(dir)
	})
}

// revealLabel 是“在文件管理器中显示”在当前平台上的叫法。
func revealLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "在访达中显示"
	case "windows":
		return "在资源管理器中显示"
	}
	return "在文件管理器中显示"
}
