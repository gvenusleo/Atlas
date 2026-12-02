package gui

import (
	"fmt"
	"path/filepath"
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
)

// group 是侧栏中同一工作目录下的会话。
type group struct {
	cwd   string
	title string
	infos []protocol.SessionInfo
}

// groupByDir 按工作目录分组，目录名为组名；组与组内会话都保持 infos 的顺序（最近更新在前）。
// 同名的不同目录用上一级目录区分。
func groupByDir(infos []protocol.SessionInfo) []group {
	var groups []group
	index := map[string]int{}
	for _, info := range infos {
		i, ok := index[info.Cwd]
		if !ok {
			i = len(groups)
			index[info.Cwd] = i
			groups = append(groups, group{cwd: info.Cwd, title: filepath.Base(info.Cwd)})
		}
		groups[i].infos = append(groups[i].infos, info)
	}
	names := map[string]int{}
	for _, g := range groups {
		names[g.title]++
	}
	for i, g := range groups {
		if names[g.title] > 1 {
			groups[i].title = filepath.Base(filepath.Dir(g.cwd)) + "/" + g.title
		}
	}
	return groups
}

// sidebar 构建左栏：顶部是搜索框与入口，其下按工作目录分组列出会话；
// 选择与键盘操作由 ui.Sidebar 负责。
func (a *App) sidebar(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Background(t.Surface).Children(func() {
		// 顶部留给窗口控件，同时可以拖动窗口。
		ui.Row(c).Height(titleBarHeight(c)).DragWindow()
		a.entries(c, t)
		// 尚未创建的新对话不在列表里，此时列表中没有选中项。
		selected := a.current.id
		if a.showTasks {
			selected = "" // 主区显示的是定时任务视图，没有哪个会话被选中
		}
		if a.listed && len(a.infos) == 0 {
			emptySessions(c, t)
		} else if a.sessionGroups(c, t, selected) {
			a.win.Update(a.saveSessionGroupOrder)
		}
		if a.err != "" {
			ui.Text(c, a.err).FontSize(smallSize).TextColor(t.Danger).Selectable().Padding(8)
		}
		ui.Row(c).Padding(8).Gap(4).Children(func() {
			iconButton(c.Key("settings"), t, settingsIcon, "设置", barButton, a.openSettings)
			if a.hasUpdate {
				iconButton(c.Key("update"), t, downloadIcon, "查看更新", barButton,
					updater.CheckForUpdates)
			}
		})
	})
}

// emptySessions 在还没有任何会话时占住列表的位置，说明会话从哪里来、会列在哪里。
func emptySessions(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(4).Padding(24, 16).
		Children(func() {
			ui.Text(c, "没有会话").FontSize(textSize)
			ui.Text(c, "发送消息后，会话会列在这里").FontSize(smallSize).
				TextColor(t.TextMuted).TextAlign(ui.Center)
		})
}

// entries 画列表上方不随之滚动的部分：新建、搜索（打开启动器）与定时任务（把主区换成定时任务视图）
// 三个入口。
func (a *App) entries(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Padding(0, 8, 4).Gap(2).Children(func() {
		entry(c, t, entrySpec{icon: plusIcon, label: "新建", primary: true, click: a.newChat})
		entry(c, t, entrySpec{icon: searchIcon, label: "搜索", click: a.openLauncher})
		entry(c, t, entrySpec{icon: clockIcon, label: "定时任务", active: a.showTasks,
			dot: a.tasksNeedLook(), click: a.openTasks})
	})
}

// entrySpec 是侧栏一个入口的样子：primary 的图标放在圆形底色里，突出它是主要操作；
// active 表示主区正显示它；dot 在行尾画状态点，提示里面有要看的东西。
type entrySpec struct {
	icon                 *ui.SVG
	label                string
	primary, active, dot bool
	click                func()
}

// entry 画一个入口：图标加文字，外观与会话行一致，选中时与选中的会话行一样。
func entry(c *ui.Context, t *ui.Theme, e entrySpec) {
	btn := ui.ButtonBase(c).Justify(ui.Start).AlignItems(ui.Center).Gap(8).Padding(4, 8).
		Radius(controlRound).Label(e.label)
	switch {
	case e.active:
		btn.Background(selectedFill(t))
	case btn.Hovered():
		btn.Background(t.SurfaceHover)
	}
	btn.OnClick(e.click)
	btn.Children(func() {
		slot := ui.Row(c).Size(20, 20).Shrink(0).Radius(10).Justify(ui.Center).AlignItems(ui.Center)
		size, color := float32(iconSize), t.TextMuted
		if e.primary {
			slot.Background(buttonFill(t))
			size, color = smallIconSize, t.Text
		}
		slot.Children(func() { ui.Icon(c, e.icon).FontSize(size).TextColor(color) })
		ui.Text(c, e.label).SingleLine().Grow(1)
		if e.dot {
			statusDot(c, accentFg(t))
		}
	})
}

// statusDot 画一个小圆点，放在与运行中指示器同大的方框里居中，两者的中心对齐。
func statusDot(c *ui.Context, color ui.Color) {
	ui.Row(c).Size(runningSize, runningSize).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).
		Children(func() { ui.Row(c).Size(4, 4).Radius(2).Background(color) })
}

// group 构建一个目录分组：标题可折叠，折叠后标题尾部显示会话数；
// 默认列出最近的会话和当前会话，其余收在“显示更多”之后。
// 悬停标题显示完整路径，右键菜单提供目录和会话操作。
func (a *App) group(
	c *ui.Context, t *ui.Theme, g group, selected string, first, canDrag bool,
) (ui.Element, bool, bool) {
	tree := ui.TreeBase(c.Key(g.cwd))
	section := tree.Root.Role(ui.RoleNone).FocusGroup(0).Gap(t.Space(0.5)).Shrink(0)
	dragging, folding := false, false
	section.Children(func() {
		wasOpen := !slices.Contains(a.prefs.SessionGroupCollapsed, g.cwd)
		open := wasOpen
		// 方向键和无障碍操作由目录标题的树节点处理。
		header := tree.Item(&open).Row.TabStop(false)
		if open != wasOpen {
			a.setGroupOpen(g.cwd, open)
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
	section.Tooltip(g.cwd).ContextMenu(func(m *ui.Menu) {
		if m.Item("在此目录新建对话").Chosen() {
			a.cwd = g.cwd
			a.newChat()
		}
		m.Separator()
		dirItems(m, g.cwd)
		m.Separator()
		if m.Item("删除此目录所有会话").Disabled(g.cwd == "" || a.groupDelete.cwd != "").Chosen() {
			a.askDeleteGroup(g.cwd)
		}
	})
	return section, dragging, folding
}

func (a *App) setGroupOpen(cwd string, open bool) {
	collapsed := a.prefs.SessionGroupCollapsed
	i := slices.Index(collapsed, cwd)
	if open == (i < 0) {
		return
	}
	if open {
		a.prefs.SessionGroupCollapsed = slices.Delete(collapsed, i, i+1)
	} else {
		a.prefs.SessionGroupCollapsed = append(collapsed, cwd)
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
		rows := ui.Column(c).Shrink(0).Gap(t.Space(0.5)).AccessHidden(!open)
		rows.Children(func() {
			shown := a.visible(g, selected)
			for _, info := range shown {
				a.session(c, t, info, selected)
			}
			if hidden := len(g.infos) - len(shown); hidden > 0 {
				showMore(c, t, hidden, t.SurfaceHover, func() { a.more[g.cwd] = true })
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
		KeepFocus().OnClick(func() { a.setGroupOpen(g.cwd, !open) })
	if canDrag && g.cwd != "" && a.groupDrag.drop == nil {
		header.Drag(groupDragValue{g.cwd})
		dragging = header.Dragging()
		if dragging && a.groupDrag.cwd == "" {
			a.groupDrag.cwd = g.cwd
		}
	}
	dragged := a.groupDrag.cwd != "" && a.groupDrag.cwd == g.cwd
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
		header.Background(pressFill(t)).Opacity(0)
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
	ui.Text(c, title).FontSize(t.FontSize - 1).Bold().TextColor(t.TextMuted).Grow(1).SingleLine()
	glyph, turn := chevronIcon, float32(90)
	if c.Direction() == ui.RightToLeft {
		glyph, turn = chevronLeftIcon, -turn
	}
	arrow := ui.Icon(c, glyph).Size(12, 12).Shrink(0).TextColor(t.TextMuted).Rotate(turn * progress)
	if !showArrow {
		arrow.Opacity(0)
	}
}

// visible 保留最近的会话和选中的旧会话。“显示更多”展开其余会话。
func (a *App) visible(g group, selected string) []protocol.SessionInfo {
	if len(g.infos) <= groupLimit || a.more[g.cwd] {
		return g.infos
	}
	if selected == "" || a.chats[selected] != nil && a.chats[selected].cwd != g.cwd {
		return g.infos[:groupLimit]
	}
	for _, info := range g.infos[groupLimit:] {
		if info.SessionID == selected {
			return append(slices.Clone(g.infos[:groupLimit]), info)
		}
	}
	return g.infos[:groupLimit]
}

// showMore 画列表末尾的“显示更多”，hidden 是还没列出的个数，不知道有多少时为 0，点一下调用
// click；hover 是悬停的底色，随所在的底色而定。
func showMore(c *ui.Context, t *ui.Theme, hidden int, hover ui.Color, click func()) {
	btn := ui.ButtonBase(c).Justify(ui.Start).Padding(4, 8).Radius(controlRound).
		Label("显示更多")
	if btn.Hovered() {
		btn.Background(hover)
	}
	btn.OnClick(click)
	btn.Children(func() {
		text := "显示更多"
		if hidden > 0 {
			text = fmt.Sprintf("显示更多（%d）", hidden)
		}
		ui.Text(c, text).FontSize(textSize).TextColor(t.TextMuted)
	})
}

// sidebarItem 构建一个侧栏项，外观换成 Atlas 的：行更紧凑，选中时是浅色底而不是强调色。
func sidebarItem(c *ui.Context, t *ui.Theme, id, label, selected string) ui.Element {
	row := ui.SidebarItem(c, id, nil, label).Level(2).Padding(4, 8)
	if id == selected {
		row.Background(selectedFill(t)).TextColor(t.Text)
	}
	return row
}

// session 构建一个会话项：标题之后是行尾；行尾平时是相对时间，运行中是脉动的指示器，
// 出错或运行结束还没看过时是一个状态点，悬停时换成 ⋯ 菜单。右键菜单与 ⋯ 相同；
// 悬停提示给出完整标题、目录与更新时间。
func (a *App) session(c *ui.Context, t *ui.Theme, info protocol.SessionInfo, selected string) {
	label := info.Title
	if label == "" {
		label = "新会话"
	}
	menu := a.sessionMenu(info)
	tip := label + "\n" + info.Cwd + "\n" + info.UpdatedAt.Local().Format("2006-01-02 15:04")
	row := sidebarItem(c, t, info.SessionID, label, selected).ContextMenu(menu).Tooltip(tip)
	hovered := row.Hovered()
	ch := a.chats[info.SessionID]
	row.Children(func() { trail(c, t, info.UpdatedAt, ch, hovered, menu) })
}

// dotColor 是会话行尾状态点的颜色：出错是红点，运行结束但还没看过是蓝点；没有状态点时
// ok 为假。运行中由行尾的指示器表示，不在这里。
func dotColor(t *ui.Theme, ch *chat) (color ui.Color, ok bool) {
	switch {
	case ch == nil:
	case ch.err != "":
		return t.Danger, true
	case ch.unread:
		return accentFg(t), true
	}
	return ui.Color{}, false
}

// trail 画行尾：定宽的槽里平时是相对时间，运行中换成脉动的指示器，出错或未看过换成状态点，
// 悬停时换成 ⋯ 按钮。状态点放在与指示器同大的方框里居中，两者的中心对齐。
// 按钮始终存在，不悬停时只是零尺寸且禁用：菜单的选择要在它所在的下一帧回报，
// 那时指针已在菜单上，悬停的状态可能已经没了。它用固定的键标识，因为它前面的时间、
// 指示器或状态点时有时无，按位置算的标识会变，选择就找不到它了。
func trail(
	c *ui.Context, t *ui.Theme, updated time.Time, ch *chat, hovered bool, menu func(*ui.Menu),
) {
	ui.Row(c).Width(timeWidth).Height(moreSize).Shrink(0).Justify(ui.End).AlignItems(ui.Center).
		Children(func() {
			size := float32(0)
			dot, hasDot := dotColor(t, ch)
			switch {
			case hovered:
				size = moreSize
			case ch != nil && ch.run.Running:
				pulse := loading.Options{Size: runningSize, Color: t.TextMuted}
				loading.Pulse(c, pulse).Label("运行中")
			case hasDot:
				statusDot(c, dot)
			default:
				ui.Text(c, ago(updated)).FontSize(smallSize).TextColor(t.TextMuted).SingleLine()
			}
			more := ui.ButtonBase(c.Key("more")).Size(size, size).Shrink(0).Radius(controlRound).
				Label("更多").Disabled(!hovered)
			if hovered && more.Hovered() {
				more.Background(buttonFill(t))
			}
			more.Menu(menu)
			if hovered {
				more.Children(func() {
					ui.Icon(c, moreIcon).FontSize(iconSize).TextColor(t.TextMuted)
				})
			}
		})
}

// ago 把过去的时刻说成简短的相对时间，用在会话行的行尾。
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
func (a *App) sessionMenu(info protocol.SessionInfo) func(*ui.Menu) {
	return func(m *ui.Menu) {
		if m.Item("重命名…").Chosen() {
			a.renameID, a.renameText, a.renameOpen = info.SessionID, info.Title, true
		}
		m.Separator()
		dirItems(m, info.Cwd)
		m.Separator()
		if m.Item("删除").Chosen() {
			a.deleteID, a.deleteOpen = info.SessionID, true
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
