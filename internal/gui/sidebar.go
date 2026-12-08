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
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	// groupLimit 是每组默认显示的会话数，其余收在“显示更多”之后。
	groupLimit = 8
	// timeWidth 是行尾时间的槽宽：宽度固定，各行标题截断在同一处，悬停换成按钮时也不跳动。
	timeWidth = 44
	// moreSize 是行尾 ⋯ 按钮的边长。
	moreSize = 20
	// runningSize 是行尾运行中指示器的边长。
	runningSize = 16
	// 侧栏入口和底部按钮使用相同的内边距，以便左缘对齐。
	sidebarInset = space2
)

// sidebarState 集中管理侧栏会话列表、分组拖动、展开动画与布局状态。
type sidebarState struct {
	infos          []protocol.SessionInfo // 侧栏会话，按更新时间倒序
	groups         []group                // 侧栏分组，按保存的顺序排列
	listed         bool                   // 会话列表至少读到过一次；之前列表为空不说明没有会话
	reading        bool
	readAgain      bool
	duringDrag     *sessionList // 拖动期间最新的查询结果
	scroll         ui.ScrollState
	drag           groupDragState
	groupSaveRetry bool // 分组偏好上次保存失败，刷新后重试
	foldSaveRetry  bool
	more           map[string]bool // 已点“显示更多”的目录分组
	width          float32
	shown          float32 // 侧栏展开程度：1 完全展开，0 完全收起，动画中取中间值
	hidden         bool
	keyNav         bool // 侧栏正在用键盘操作：切换会话时输入框不抢走焦点
}

// sidebar 构建左栏，底部工具栏在会话列表滚动时保持可见。
func (a *App) sidebar(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Background(surfaceSidebar(t)).Children(func() {
		// 顶部留给窗口控件，同时可以拖动窗口。
		ui.Row(c).Height(titleBarHeight(c)).DragWindow()
		a.entries(c, t)
		// 尚未创建的新会话不在列表里，此时列表中没有选中项。
		selected := a.current.id
		if a.showTasks {
			selected = "" // 主区显示的是定时任务视图，没有哪个会话被选中
		}
		a.sidebarBody(c, t, selected)
		a.sidebarFooter(c, t)
	})
}

func (a *App) sidebarBody(c *ui.Context, t *ui.Theme, selected string) {
	switch {
	case !a.nav.listed && a.err != "":
		panelError(c, t, "读取会话失败", a.err, "重试", a.refresh)
	case !a.nav.listed:
		panelLoading(c, t, "正在读取会话…")
	case len(a.nav.infos) == 0 && a.err != "":
		panelError(c, t, "读取会话失败", a.err, "重试", a.refresh)
	case len(a.nav.infos) == 0:
		panelEmpty(c, t, nil, "没有会话", "发送消息后，会话会列在这里", "", nil)
	default:
		if a.sessionGroups(c, t, selected) {
			a.win.Update(a.saveSessionGroups)
		}
		if a.err != "" {
			ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(space1, sidebarInset).
				Children(func() {
					ui.Text(c, a.err).FontSize(captionSize).TextColor(t.Danger).
						Grow(1).MinWidth(0).Selectable()
					textButton(c, t, "重试", "重新读取会话列表", a.refresh)
				})
		}
	}
}

func (a *App) sidebarFooter(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Padding(sidebarInset).Gap(space1).AlignItems(ui.Center).Children(func() {
		iconButton(c.Key("settings"), t, settingsIcon, "设置", barButton, a.openSettings)
		if a.hasUpdate {
			uiIconButton(c.Key("update"), t, downloadIcon, "查看更新", barButton,
				true, false, updater.CheckForUpdates)
		}
	})
}

// entries 画列表上方不随之滚动的固定入口：新建会话、搜索（启动器）与定时任务。
func (a *App) entries(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Padding(0, sidebarInset, space1).Gap(space1 / 2).Children(func() {
		newBtn := entry(c, t, entrySpec{
			icon: plusIcon, label: "新建会话", primary: true, click: a.newChat,
		})
		if a.hasExternalAgents() {
			newBtn.ContextMenu(a.newAgentMenu(a.newCwd))
		}
		entry(c, t, entrySpec{icon: searchIcon, label: "搜索", click: a.openLauncher})
		entry(c, t, entrySpec{
			icon: clockIcon, label: "定时任务", active: a.showTasks,
			dot: a.tasksNeedLook(), click: a.openTasks,
		})
	})
}

func (a *App) newAgentMenu(cwd string) func(*ui.Menu) {
	return func(m *ui.Menu) {
		if m.Item("用 Atlas（内置）新建会话").Chosen() {
			a.newChatWithAgent(cwd, "")
		}
		m.Separator()
		for _, ag := range a.externalAgents() {
			id := ag.ID
			if m.Item("用 " + ag.Name + " 新建会话").Chosen() {
				a.newChatWithAgent(cwd, id)
			}
		}
	}
}

// entrySpec 是侧栏一个入口的样子：primary 的图标放在圆形底色里，突出它是主要操作；
// active 表示主区正显示它；dot 在行尾画状态点。
type entrySpec struct {
	icon            *ui.SVG
	label           string
	primary, active bool
	dot             bool
	click           func()
}

// entry 画一个入口：图标加文字，外观与会话行一致，选中时与选中的会话行一样。
func entry(c *ui.Context, t *ui.Theme, e entrySpec) ui.Element {
	btn := ui.ButtonBase(c).Justify(ui.Start).AlignItems(ui.Center).Gap(space2).
		Padding(space1, space2).Radius(radiusSM).Label(e.label)
	switch {
	case e.active:
		btn.Background(fillSelected(t))
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(e.click)
	btn.Children(func() {
		slot := ui.Row(c).Size(space5, space5).Shrink(0).Radius(radiusMD).
			Justify(ui.Center).AlignItems(ui.Center)
		size, color := float32(iconMD), t.TextMuted
		if e.primary {
			slot.Background(fillHover(t))
			size, color = iconSM, t.Text
		}
		slot.Children(func() { ui.Icon(c, e.icon).FontSize(size).TextColor(color) })
		ui.Text(c, e.label).FontSize(uiSize).SingleLine().Grow(1)
		if e.dot {
			statusDot(c, accentFg(t))
		}
	})
	return btn
}

// statusDot 画一个小圆点，放在与运行中指示器同大的方框里居中，两者的中心对齐。
func statusDot(c *ui.Context, color ui.Color) {
	ui.Row(c).Size(runningSize, runningSize).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).
		Children(func() { ui.Row(c).Size(space1, space1).Radius(radiusXS).Background(color) })
}

// group 构建一个目录分组：标题可折叠，折叠后标题尾部显示会话数；
// 默认列出最近的会话和当前会话，其余收在“显示更多”之后。
// 悬停标题显示目录路径，标题与会话行分别提供各自的操作。
func (a *App) group(
	c *ui.Context, t *ui.Theme, g group, selected string, first, canDrag bool,
) (ui.Element, bool, bool) {
	tree := ui.TreeBase(c.Key(g.key))
	section := tree.Root.Role(ui.RoleNone).FocusGroup(0).Gap(t.Space(0.5)).Shrink(0)
	dragging, folding := false, false
	section.Children(func() {
		wasOpen := !slices.Contains(a.prefs.SessionGroupCollapsed, g.key)
		open := wasOpen
		// 方向键和无障碍操作由目录标题的树节点处理。
		header := tree.Item(&open).Row.TabStop(false).Tooltip(g.cwd).ContextMenu(a.groupMenu(g))
		if open != wasOpen {
			a.setGroupOpen(g.key, open)
		}
		progress, displayOpen, active, closing := a.groupHeader(
			c, t, section, header, g, open, canDrag,
		)
		dragging, folding = active, closing
		a.groupSessions(c, t, g, selected, displayOpen, progress)
	})
	if !first {
		section.Margin(t.Space(1.5), 0, 0, 0)
	}
	return section, dragging, folding
}

func (a *App) groupMenu(g group) func(*ui.Menu) {
	return func(m *ui.Menu) {
		if g.cwd != "" {
			if m.Item("在此组内新建会话").Chosen() {
				a.newChatAt(g.cwd)
			}
			if a.hasExternalAgents() {
				if a.defaultAgentID() != "" && m.Item("在此组内用 Atlas（内置）新建会话").Chosen() {
					a.newChatWithAgent(g.cwd, "")
				}
				for _, ag := range a.externalAgents() {
					id := ag.ID
					if m.Item("在此组内用 " + ag.Name + " 新建会话").Chosen() {
						a.newChatWithAgent(g.cwd, id)
					}
				}
			}
			m.Separator()
			dirItems(m, g.cwd)
			m.Separator()
		}
		if m.Item("删除组内所有会话…").Disabled(len(a.dialog.groupDelete.ids) > 0).Chosen() {
			a.askDeleteGroup(g)
		}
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
	a.win.Update(a.saveSessionGroupCollapsed)
}

func (a *App) groupSessions(
	c *ui.Context, t *ui.Theme, g group, selected string, open bool, progress float32,
) {
	if !open && progress == 0 {
		return
	}
	panel := ui.Column(c.Key("sessions")).Shrink(0)
	panel.Children(func() {
		rows := ui.Column(c).Shrink(0).Gap(space1 / 2).AccessHidden(!open)
		rows.Children(func() {
			shown := a.visible(g, selected)
			for _, info := range shown {
				a.session(c, t, info, g.cwd, selected)
			}
			if hidden := len(g.infos) - len(shown); hidden > 0 {
				showMore(c, t, hidden, false, func() { a.nav.more[g.key] = true })
			} else if len(g.infos) > groupLimit && a.nav.more[g.key] {
				showMore(c, t, 0, true, func() { delete(a.nav.more, g.key) })
			}
		})
		if progress < 1 {
			panel.ClipY().Height(progress * rows.LayoutBounds().H)
		}
	})
}

func (a *App) groupHeader(
	c *ui.Context, t *ui.Theme, section, header ui.Element, g group, open, canDrag bool,
) (progress float32, displayOpen, dragging, folding bool) {
	title := g.title
	if !open {
		title += " · " + strconv.Itoa(len(g.infos))
	}
	header.Label(title).AlignItems(ui.Center).Padding(t.Space(1), t.Space(2)).Radius(t.Radius).
		KeepFocus().OnClick(func() { a.setGroupOpen(g.key, !open) })
	if canDrag && g.key != "" && a.nav.drag.drop == nil {
		header.Drag(groupDragValue{g.key})
		dragging = header.Dragging()
		if dragging && a.nav.drag.key == "" {
			a.nav.drag.key = g.key
		}
	}
	dragged := a.nav.drag.key != "" && a.nav.drag.key == g.key
	displayOpen = open && !dragged
	header.Expanded(displayOpen)
	target := float32(0)
	if displayOpen {
		target = 1
	}
	progress = header.Animate("open", target, 200*time.Millisecond)
	folding = dragged && (progress > 0 || section.LayoutBounds().H > header.LayoutBounds().H+0.5)
	if folding && progress == 0 {
		// 动画到零时，上一帧提交的高度可能仍包含会话。
		c.Services().Invalidate()
	}
	if dragging && !folding {
		header.Background(fillPressed(t)).Opacity(0)
	}
	showArrow := header.Hovered() || header.Focused()
	header.Children(func() {
		label := ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center)
		if dragging && folding {
			// 拖动副本先隐藏内容，标题留在原位等待会话收起。
			label.Opacity(0)
		}
		label.Children(func() { groupTitle(c, t, title, progress, showArrow) })
	})
	if dragging && folding {
		ui.Row(c.Key("folding-title")).Absolute().Top(0).Left(0).Right(0).
			Height(header.LayoutBounds().H).AlignItems(ui.Center).Padding(t.Space(1), t.Space(2)).
			IgnoreInput(true).AccessHidden(true).Children(func() {
			groupTitle(c, t, title, progress, showArrow)
		})
	}
	return progress, displayOpen, dragging, folding
}

func groupTitle(c *ui.Context, t *ui.Theme, title string, progress float32, showArrow bool) {
	ui.Text(c, title).FontSize(captionSize).Bold().TextColor(t.TextMuted).Grow(1).SingleLine()
	glyph, turn := chevronIcon, float32(90)
	if c.Direction() == ui.RightToLeft {
		glyph, turn = chevronLeftIcon, -turn
	}
	arrow := ui.Icon(c, glyph).FontSize(iconSM).Shrink(0).
		TextColor(t.TextMuted).Rotate(turn * progress)
	if !showArrow {
		arrow.Opacity(0)
	}
}

// visible 保留最近的会话和选中的旧会话。“显示更多”展开其余会话。
func (a *App) visible(g group, selected string) []protocol.SessionInfo {
	if len(g.infos) <= groupLimit || a.nav.more[g.key] {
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

// showMore 画列表末尾的“显示更多”或“收起”。
func showMore(c *ui.Context, t *ui.Theme, hidden int, expanded bool, click func()) {
	text := "显示更多"
	if expanded {
		text = "收起"
	} else if hidden > 0 {
		text = fmt.Sprintf("显示更多（%d）", hidden)
	}
	btn := ui.ButtonBase(c).Justify(ui.Start).Padding(space1, space2).Radius(radiusSM).Label(text)
	if btn.Hovered() {
		btn.Background(fillHover(t))
	}
	btn.OnClick(click)
	btn.Children(func() {
		ui.Text(c, text).FontSize(captionSize).TextColor(t.TextMuted)
	})
}

// sidebarItem 构建一个侧栏项，外观换成 Atlas 的：行更紧凑，选中时是浅色底而不是强调色。
func sidebarItem(c *ui.Context, t *ui.Theme, id, label, selected string) ui.Element {
	row := ui.SidebarItem(c, id, nil, label).Level(2).Padding(space1, space2)
	if id == selected {
		row.Background(fillSelected(t)).TextColor(t.Text)
	}
	return row
}

// session 构建一个会话项：标题之后是行尾；行尾平时是相对时间，运行中是脉动的指示器，
// 出错或运行结束还没看过时是一个状态点，悬停或键盘聚焦时换成 ⋯ 菜单。右键菜单与 ⋯ 相同；
// 悬停提示给出完整标题、目录与更新时间。
func (a *App) session(
	c *ui.Context, t *ui.Theme, info protocol.SessionInfo, groupCwd, selected string,
) {
	label := info.Title
	if label == "" {
		label = "新会话"
	}
	menu := a.sessionMenu(info, groupCwd)
	tip := label + "\n" + info.Cwd + "\n" + info.UpdatedAt.Local().Format("2006-01-02 15:04")
	if info.AgentID != "" {
		tip = label + "\nAgent：" + a.sessionAgentName(info) + "\n" + info.Cwd + "\n" +
			info.UpdatedAt.Local().Format("2006-01-02 15:04")
	}
	row := sidebarItem(c, t, info.SessionID, label, selected).ContextMenu(menu).Tooltip(tip)
	showMenu := row.Hovered() || row.Focused()
	ch := a.chats[info.SessionID]
	row.Children(func() {
		if info.AgentID != "" {
			agentBadge(c, t, agentShortCode(info.AgentID, a.sessionAgentName(info)))
		}
		a.trail(c, t, info.SessionID, info.UpdatedAt, ch, showMenu, menu)
	})
}

func (a *App) sessionAgentName(info protocol.SessionInfo) string {
	if info.AgentName != "" {
		return info.AgentName
	}
	return a.agentDisplayName(info.AgentID)
}

// agentBadge 画外部 Agent 会话的定宽极简代号微标，位于标题右侧、行尾槽之前。
func agentBadge(c *ui.Context, t *ui.Theme, code string) {
	ui.Row(c).Width(agentBadgeW).Shrink(0).Radius(radiusXS).Background(fillSubtle(t)).
		Padding(1, 0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
		ui.Text(c, code).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
	})
}

// trail 画行尾：定宽的槽里平时是相对时间，运行中换成脉动的指示器，出错或未看过换成状态点，
// 悬停或聚焦时换成 ⋯ 按钮。状态点放在与指示器同大的方框里居中，两者的中心对齐。
// 按钮始终存在，不显示时只是零尺寸且禁用：菜单的选择要在它所在的下一帧回报，
// 那时指针已在菜单上，悬停的状态可能已经没了。它用固定的键标识，因为它前面的时间、
// 指示器或状态点时有时无，按位置算的标识会变，选择就找不到它了。
func (a *App) trail(
	c *ui.Context, t *ui.Theme, id string, updated time.Time, ch *chat,
	showMenu bool, menu func(*ui.Menu),
) {
	ui.Row(c).Width(timeWidth).Height(moreSize).Shrink(0).Justify(ui.End).AlignItems(ui.Center).
		Children(func() {
			size := float32(0)
			dot, hasDot := a.sessionDot(t, id, ch)
			switch {
			case showMenu:
				size = moreSize
			case ch != nil && ch.run.Running:
				pulse := loading.Options{Size: runningSize, Color: t.TextMuted}
				loading.Pulse(c, pulse).Label("运行中")
			case hasDot:
				statusDot(c, dot)
			default:
				ui.Text(c, ago(updated)).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
			}
			more := ui.ButtonBase(c.Key("more")).Size(size, size).Shrink(0).Radius(radiusSM).
				Label("更多").Disabled(!showMenu)
			if showMenu && more.Hovered() {
				more.Background(fillHover(t))
			}
			more.Menu(menu)
			if showMenu {
				more.Children(func() {
					ui.Icon(c, moreIcon).FontSize(iconMD).TextColor(t.TextMuted)
				})
			}
		})
}

// ago 把过去的时刻说成简短的相对时间，用在窄槽宽的会话行尾。
func ago(at time.Time) string {
	d := time.Since(at)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%d 天", int(d.Hours()/24))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%d 周", int(d.Hours()/(7*24)))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%d 个月", int(d.Hours()/(30*24)))
	}
	return fmt.Sprintf("%d 年", int(d.Hours()/(365*24)))
}

// sessionMenu 是会话的菜单，右键与行尾的 ⋯ 共用。
func (a *App) sessionMenu(info protocol.SessionInfo, groupCwd string) func(*ui.Menu) {
	canRename := info.AgentID == "" || info.Capabilities.Rename
	canDelete := info.AgentID == "" || info.Capabilities.Delete
	return func(m *ui.Menu) {
		hasAbove := false
		if canRename {
			hasAbove = true
			if m.Item("重命名…").Shortcut(ui.Cmd, ui.KeyR).Chosen() {
				a.dialog.renameID, a.dialog.renameText, a.dialog.renameOpen =
					info.SessionID, info.Title, true
			}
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
		if m.Item(deleteLabel).Shortcut(ui.Cmd, ui.KeyBackspace).Chosen() {
			a.askDeleteSession(info.SessionID, !canDelete)
		}
	}
}

// dirItems 是针对一个目录的菜单项：在文件管理器中显示，复制路径。
func dirItems(m *ui.Menu, dir string) {
	if m.Item(revealLabel()).Chosen() {
		mygo.Shell.ShowItemInFolder(dir)
	}
	if m.Item("复制目录路径").Chosen() {
		mygo.Clipboard.WriteText(dir)
	}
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
