package gui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/schedule"
)

var (
	dayNames  = []string{"日", "一", "二", "三", "四", "五", "六"}
	weekOrder = []time.Weekday{1, 2, 3, 4, 5, 6, 0}
)

func weekdayName(d time.Weekday) string { return "周" + dayNames[d] }

var taskTabs = []string{"任务", "历史"}

const taskPanelInfoWidth = 260

func (a *App) openedTask() (task schedule.Task, ok bool) {
	p := &a.tasks
	i := slices.IndexFunc(p.list, func(t schedule.Task) bool { return t.ID == p.detail })
	if p.detail == "" || i < 0 {
		return schedule.Task{}, false
	}
	return p.list[i], true
}

func (a *App) tasksView(c *ui.Context, t *ui.Theme) {
	task, open := a.openedTask()
	ui.Column(c.Key("tasks")).Fill().Background(surfaceCanvas(t)).Children(func() {
		a.tasksBar(c, t, open)
		if !open {
			column(c, 0, func() { a.tasksHeader(c, t) })
		}
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			column(c, 0, func() {
				switch {
				case open:
					a.taskPanel(c, t, task)
				case a.tasks.tab == 0:
					a.taskCards(c, t)
				default:
					a.history(c, t)
				}
			})
		})
	})
}

func (a *App) tasksBar(c *ui.Context, t *ui.Theme, open bool) {
	bar := c.TitleBar()
	left := gutter + (1-a.nav.shown)*max(bar.Left+40-gutter, 0)
	ui.Row(c).Height(titleBarHeight(c)).AlignItems(ui.Center).
		Padding(0, bar.Right+barInset, 0, left).DragWindow().Children(func() {
		if !open {
			return
		}
		task, _ := a.openedTask()
		if a.crumbs(c, "定时任务", task.Name) == 0 {
			a.closeTask()
		}
	})
}

func (a *App) runCrumbs(c *ui.Context, title string) {
	path := []string{"定时任务"}
	if task, ok := a.openedTask(); ok {
		path = append(path, task.Name)
	}
	path = append(path, cmp.Or(title, "任务会话"))
	switch a.crumbs(c, path...) {
	case 0:
		if a.current != nil {
			a.current.usageOpen = false
		}
		a.showTasks, a.fromTasks = true, false
		a.closeTask()
	case 1:
		if a.current != nil {
			a.current.usageOpen = false
		}
		a.showTasks, a.fromTasks = true, false
		a.refreshHistory()
	}
}

func (a *App) crumbs(c *ui.Context, path ...string) int {
	if ui.Breadcrumbs(c, path, &a.crumb).Label("路径").Changed() {
		return a.crumb
	}
	return -1
}

func (a *App) tasksHeader(c *ui.Context, t *ui.Theme) {
	p := &a.tasks
	ui.Column(c).Gap(space4).Padding(space3, 0, 0).Children(func() {
		ui.Text(c, "定时任务").FontSize(titleSize)
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			segmented(c, t, "tasks-tab", "定时任务", &p.tab, len(taskTabs), 0, func() {},
				func(i int, color ui.Color) {
					ui.Text(c, taskTabs[i]).FontSize(uiSize).TextColor(color)
				},
				func(i int) string { return taskTabs[i] })
			ui.Box(c).Grow(1)
			uiButton(c, t, btnSecondary, plusIcon, "新建任务", false, func() {
				a.openTaskForm(newTaskForm(a.cwd, time.Now()))
			})
		})
	})
}

func (a *App) taskCards(c *ui.Context, t *ui.Theme) {
	p := &a.tasks
	if len(p.list) == 0 {
		panelEmpty(c, t, clockIcon, "还没有定时任务", "到点自动新建会话，发出你写好的消息", "", nil)
		return
	}
	now := time.Now()
	ui.Column(c).Gap(space2+2).Padding(space4, 0, space6+space2).Children(func() {
		for _, task := range p.list {
			a.taskCard(c, t, task, now)
		}
	})
}

func (a *App) taskCard(c *ui.Context, t *ui.Theme, task schedule.Task, now time.Time) {
	nameColor := t.Text
	if !task.Enabled {
		nameColor = t.TextMuted
	}
	row := ui.Row(c.Key(task.ID)).AlignItems(ui.Start).Gap(space2).
		Padding(space3, space3+2).Radius(radiusMD).Border(1, borderSubtle(t))
	if row.Hovered() {
		row.Background(fillSubtle(t))
	}
	row.Children(func() {
		btn := ui.ButtonBase(c.Key("open")).Grow(1).MinWidth(0).Justify(ui.Start).
			AlignItems(ui.Start).Label(task.Name).OnClick(func() { a.openTask(task.ID) })
		btn.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(space1).Children(func() {
				ui.Text(c, task.Name).FontSize(bodySize).TextColor(nameColor).SingleLine()
				first, _, _ := strings.Cut(strings.TrimSpace(task.Prompt), "\n")
				ui.Text(c, first).FontSize(uiSize).TextColor(t.TextMuted).SingleLine()
				var parts []string
				if next, ok := task.Next(now); ok && task.Enabled {
					parts = append(parts, "下次运行："+whenText(next, now))
				} else if task.Rule.Kind == schedule.Once && !task.LastRun.IsZero() {
					parts = append(parts, "已完成")
				}
				parts = append(parts, ruleText(task.Rule, now), shortPath(task.Cwd))
				ui.Text(c, strings.Join(parts, " · ")).FontSize(captionSize).
					TextColor(t.TextMuted).SingleLine()
				if text, color := a.taskAlert(t, task, now); text != "" {
					ui.Text(c, text).FontSize(captionSize).TextColor(color).SingleLine()
				}
			})
		})
		enabled := task.Enabled
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Shrink(0).Children(func() {
			ui.Switch(c.Key("enabled"), &enabled).Label("启用 " + task.Name).
				OnClick(func() { a.setEnabled(task.ID, enabled) })
			a.taskMenu(c, t, task, false)
		})
	})
}

func (a *App) taskMenu(c *ui.Context, t *ui.Theme, task schedule.Task, panel bool) {
	p := &a.tasks
	more := ui.ButtonBase(c.Key("more-"+task.ID)).Size(barButton, barButton).Shrink(0).
		Radius(radiusSM).Justify(ui.Center).AlignItems(ui.Center).Label("更多")
	if panel {
		more.Size(controlHeightMD, controlHeightMD).Background(fillSubtle(t))
	}
	switch {
	case more.Pressed():
		more.Background(fillPressed(t))
	case more.Hovered():
		more.Background(fillHover(t))
	}
	more.Menu(func(m *ui.Menu) {
		if !panel {
			if m.Item("立即运行").Chosen() {
				a.runTaskNow(task)
			}
			if m.Item("编辑…").Chosen() {
				a.openTaskForm(formOf(task, time.Now()))
			}
		}
		toggle := "停用"
		if !task.Enabled {
			toggle = "启用"
		}
		if m.Item(toggle).Chosen() {
			a.setEnabled(task.ID, !task.Enabled)
		}
		m.Separator()
		if m.Item("删除…").Chosen() {
			p.deleteID, p.deleteOpen = task.ID, true
		}
	})
	more.Children(func() { ui.Icon(c, moreIcon).FontSize(iconMD).TextColor(t.TextMuted) })
}

func (a *App) taskPanel(c *ui.Context, t *ui.Theme, task schedule.Task) {
	now := time.Now()
	ui.Column(c).Gap(space4).Padding(space3, 0, space6+space2).Children(func() {
		ui.Column(c).Gap(space1 + 2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
				ui.Text(c, task.Name).FontSize(titleSize).SingleLine().Grow(1).MinWidth(0)
				uiButton(c, t, btnSecondary, nil, "立即运行", false, func() { a.runTaskNow(task) })
				uiButton(c, t, btnSecondary, nil, "编辑…", false, func() {
					a.openTaskForm(formOf(task, time.Now()))
				})
				a.taskMenu(c, t, task, true)
			})
			ui.Text(c, taskSummary(task, now)).FontSize(uiSize).TextColor(t.TextMuted)
			if text, color := a.taskAlert(t, task, now); text != "" {
				ui.Text(c, text).FontSize(uiSize).TextColor(color)
			}
		})
		ui.Divider(c)
		ui.Row(c).Gap(space6 + space4).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(space2 + 2).Children(func() {
				ui.Text(c, "历史记录").FontSize(bodySize).Bold()
				switch {
				case a.tasks.historyLoading && len(a.tasks.history) == 0:
					panelLoading(c, t, "正在读取运行记录…")
				case len(a.tasks.history) == 0:
					ui.Text(c, "还没有运行记录").FontSize(uiSize).TextColor(t.TextMuted)
				default:
					a.historyRows(c, t, false)
				}
			})
			a.taskInfo(c, t, task, now)
		})
	})
}

func (a *App) taskInfo(c *ui.Context, t *ui.Theme, task schedule.Task, now time.Time) {
	section := func(title, text string) {
		ui.Column(c).Gap(space1).Children(func() {
			ui.Text(c, title).FontSize(uiSize).Bold()
			ui.Text(c, text).FontSize(uiSize).TextColor(t.TextMuted).Selectable()
		})
	}
	ui.Column(c).Width(taskPanelInfoWidth).Shrink(0).Gap(space5).Children(func() {
		section("发送内容", task.Prompt)
		section("工作目录", shortPath(task.Cwd))
		section("触发方式", ruleText(task.Rule, now))
		choices := a.taskModelChoices(task.Model, task.Thinking)
		section("模型", summarizeModelChoice(choices, task.Model, "默认", task.Thinking))
	})
}

func (a *App) history(c *ui.Context, t *ui.Theme) {
	if a.tasks.historyLoading && len(a.tasks.history) == 0 {
		panelLoading(c, t, "正在读取运行记录…")
		return
	}
	if len(a.tasks.history) == 0 {
		panelEmpty(c, t, clockIcon, "还没有运行记录", "任务到点运行之后，会话会出现在这里", "", nil)
		return
	}
	ui.Column(c).Padding(space4, 0, space6+space2).Children(func() { a.historyRows(c, t, true) })
}

func (a *App) historyRows(c *ui.Context, t *ui.Theme, showTask bool) {
	p := &a.tasks
	shown := p.history[:min(len(p.history), p.historyShown)]
	ui.Column(c).Gap(space1 / 2).Children(func() {
		for _, info := range shown {
			a.historyRow(c, t, info, showTask)
		}
		if hidden := len(p.history) - len(shown); hidden > 0 || p.historyNext != "" {
			showMore(c, t, hidden, false, a.showMoreHistory)
		}
	})
}

func (a *App) historyRow(c *ui.Context, t *ui.Theme, info protocol.SessionInfo, showTask bool) {
	when := cmp.Or(info.Title, "任务会话")
	ch := a.chats[info.SessionID]
	row := ui.ButtonBase(c.Key(info.SessionID)).Justify(ui.Start).AlignItems(ui.Center).
		Gap(space2).Padding(space1, space2).Radius(radiusSM).Label(when)
	hovered := row.Hovered() || row.Focused()
	if hovered {
		row.Background(fillHover(t))
	}
	row.OnClick(func() { a.openRun(info) })
	menu := func(m *ui.Menu) {
		if m.Item("删除…").Chosen() {
			a.askDeleteSession(info.SessionID, false)
		}
	}
	row.Children(func() {
		if showTask {
			ui.Text(c, a.taskName(info.OwnerID)).FontSize(uiSize).SingleLine()
			ui.Text(c, when).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Grow(1).
				MinWidth(0)
		} else {
			ui.Text(c, when).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
		}
		a.trail(c, t, info.SessionID, info.UpdatedAt, ch, hovered, menu)
	})
}

func (a *App) taskName(id string) string {
	i := slices.IndexFunc(a.tasks.list, func(t schedule.Task) bool { return t.ID == id })
	if i < 0 {
		return "已删除的任务"
	}
	return a.tasks.list[i].Name
}

func taskState(task schedule.Task) string {
	switch {
	case task.Enabled:
		return "已启用"
	case task.Rule.Kind == schedule.Once && !task.LastRun.IsZero():
		return "已完成"
	}
	return "已停用"
}

func taskSummary(task schedule.Task, now time.Time) string {
	state := taskState(task)
	if next, ok := task.Next(now); ok && task.Enabled {
		return state + " · 下次运行：" + whenText(next, now)
	}
	return state
}

func (a *App) taskAlert(t *ui.Theme, task schedule.Task, now time.Time) (string, ui.Color) {
	if reason := a.tasks.errs[task.ID]; reason != "" {
		return "触发失败：" + reason, t.Danger
	}
	if at, fire := task.Due(now); !at.IsZero() && !fire {
		return "错过了 " + whenText(at, now), t.Warning
	}
	return "", t.TextMuted
}

func ruleText(r schedule.Rule, now time.Time) string {
	switch r.Kind {
	case schedule.Interval:
		if r.Every%60 == 0 {
			return "每隔 " + strconv.Itoa(r.Every/60) + " 小时"
		}
		return "每隔 " + strconv.Itoa(r.Every) + " 分钟"
	case schedule.Daily:
		return "每天 " + r.At
	case schedule.Weekly:
		return "每周" + dayNames[r.Day] + " " + r.At
	case schedule.Once:
		return "仅一次 " + whenText(r.Time, now)
	}
	return ""
}

func whenText(at, now time.Time) string {
	clock := at.Format("15:04")
	switch {
	case sameDay(at, now):
		return "今天 " + clock
	case sameDay(at, now.AddDate(0, 0, 1)):
		return "明天 " + clock
	case at.Year() != now.Year():
		return at.Format("2006-01-02 ") + clock
	}
	return at.Format("01-02 ") + clock
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func (a *App) taskDialogs(c *ui.Context) {
	p := &a.tasks
	const message = "删除后无法恢复，它的任务会话也会一起删除"
	if confirmDialog(c, "delete-task", &p.deleteOpen,
		"删除这个定时任务？", message, "删除任务", true) {
		id := p.deleteID
		p.deleteID = ""
		a.removeTask(id)
	} else if !p.deleteOpen {
		p.deleteID = ""
	}
}
