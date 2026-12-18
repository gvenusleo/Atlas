package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

var (
	taskCardStyle = s.Of(
		s.Align(s.Start), s.Gap(space2), s.Padding(space3, space3+2),
		s.Radius(radiusMD), s.BorderWidth(1), s.BorderColor(tokenBorderSubtle),
		s.Hover(s.Background(tokenFillSubtle)),
	)
	taskMoreBtnStyle = s.Of(
		s.Width(barButton), s.Height(barButton), s.NoShrink(true),
		s.Radius(radiusSM), s.Justify(s.Center), s.Align(s.Center),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	taskPanelMoreBtnStyle = s.Of(
		s.Width(controlHeightMD), s.Height(controlHeightMD), s.NoShrink(true),
		s.Radius(radiusSM), s.Justify(s.Center), s.Align(s.Center),
		s.Background(tokenFillSubtle),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	historyRowStyle = s.Of(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
		s.Padding(space1, space2), s.Radius(radiusSM),
		s.Hover(s.Background(tokenFillHover)),
		s.Focused(s.Background(tokenFillHover)),
	)
	showMoreBtnStyle = s.Of(
		s.Justify(s.Start), s.Padding(space1, space2), s.Radius(radiusSM),
		s.Hover(s.Background(tokenFillHover)),
	)
)

func (a *App) openedTask() (task schedule.Task, ok bool) {
	p := &a.tasks
	i := slices.IndexFunc(p.list, func(t schedule.Task) bool { return t.ID == p.detail })
	if p.detail == "" || i < 0 {
		return schedule.Task{}, false
	}
	return p.list[i], true
}

func (a *App) tasksView(navShown *ui.Animated) {
	p := &a.tasks
	hasDetail := func() bool {
		_ = a.tasksRev.Get()
		_, open := a.openedTask()
		return open
	}
	ui.Column().Key("tasks").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		a.tasksBar(navShown)
		ui.Show(func() bool { return !hasDetail() }, func() {
			column(0, func() { a.tasksHeader() })
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			column(0, func() {
				mode := func() struct {
					detail string
					tab    int
				} {
					_ = a.tasksRev.Get()
					return struct {
						detail string
						tab    int
					}{p.detail, p.tab.Get()}
				}
				ui.DynamicOn(mode, func(st struct {
					detail string
					tab    int
				}) {
					if st.detail != "" {
						ui.Dynamic(func() {
							_ = a.tasksRev.Get()
							if task, open := a.openedTask(); open {
								a.taskPanel(task)
							}
						})
						return
					}
					if st.tab == 0 {
						a.taskCards()
					} else {
						ui.Dynamic(func() {
							_ = a.tasksRev.Get()
							a.history()
						})
					}
				})
			})
		})
	})
}

func (a *App) tasksBar(navShown *ui.Animated) {
	c := ui.Current()
	bar := c.TitleBar()
	ui.Row().Style(
		titleBarHeightAttr(), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			b := bar.Get()
			left := gutter + (1-navShown.Get())*max(b.Left+40-gutter, 0)
			return s.Padding(0, b.Right+barInset, 0, left)
		}),
	).DragWindow().Children(func() {
		ui.Dynamic(func() {
			_ = a.tasksRev.Get()
			task, open := a.openedTask()
			if !open {
				return
			}
			ui.Breadcrumbs([]string{"定时任务", task.Name}, func(i int) {
				if i == 0 {
					a.closeTask()
				}
			}).Label("路径")
		})
	})
}

func (a *App) runCrumbs(ch *chat) {
	ui.Breadcrumbs(func() []string {
		_ = a.tasksRev.Get()
		path := []string{"定时任务"}
		if task, ok := a.openedTask(); ok {
			path = append(path, task.Name)
		}
		title := ""
		if ch != nil {
			title = ch.titleSig.Get()
		}
		path = append(path, cmp.Or(title, "任务会话"))
		return path
	}, func(i int) {
		switch i {
		case 0:
			if a.current != nil {
				setSig(a.current.usageOpen, false)
			}
			a.setShowTasks(true)
			setSig(a.fromTasksSig, false)
			a.closeTask()
		case 1:
			if a.current != nil {
				setSig(a.current.usageOpen, false)
			}
			a.setShowTasks(true)
			setSig(a.fromTasksSig, false)
			a.refreshHistory()
		}
	}).Label("路径")
}

func (a *App) tasksHeader() {
	p := &a.tasks
	ui.Column().Style(s.Gap(space4), s.Padding(space3, 0, 0)).Children(func() {
		ui.Text("定时任务").Style(s.FontSize(titleSize))
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			segmented("tasks-tab", "定时任务", p.tab, len(taskTabs), 0, nil,
				func(i int) {
					ui.Text(taskTabs[i]).Style(s.FontSize(uiSize))
				},
				func(i int) string { return taskTabs[i] })
			ui.Box().Style(s.Grow(1))
			uiButton(btnSecondary, plusIcon, "新建任务", false, func() {
				a.openTaskForm(newTaskForm(a.cwd, time.Now()))
			})
		})
	})
}

func (a *App) taskCards() {
	p := &a.tasks
	ids := ui.NewMemoFunc(func() []string {
		_ = a.tasksRev.Get()
		out := make([]string, len(p.list))
		for i, task := range p.list {
			out[i] = task.ID
		}
		return out
	}, nil)
	ui.Show(func() bool { return len(ids.Get()) == 0 }, func() {
		panelEmpty(clockIcon, "还没有定时任务", "到点自动新建会话，发出你写好的消息", "", nil)
	}, func() {
		ui.Column().Style(s.Gap(space2+2), s.Padding(space4, 0, space6+space2)).Children(func() {
			ui.For(ids, func(id string) string { return id }, func(id string) {
				a.taskCardByID(id)
			})
		})
	})
}

func (a *App) taskCardByID(id string) {
	find := func() (schedule.Task, bool) {
		for _, task := range a.tasks.list {
			if task.ID == id {
				return task, true
			}
		}
		return schedule.Task{}, false
	}
	initTask, ok := find()
	if !ok {
		return
	}
	enabled := ui.NewSignal(initTask.Enabled)
	ui.Watch(func() bool {
		_ = a.tasksRev.Get()
		cur, ok := find()
		return ok && cur.Enabled
	}, func(v, _ bool) {
		if enabled.Peek() != v {
			enabled.Set(v)
		}
	})
	ui.Row().Key(id).Style(taskCardStyle).Children(func() {
		btn := ui.ButtonBase().Key("open").Style(
			s.Grow(1), s.NoShrink(false), s.Shrink(1), s.MinWidth(0), s.Justify(s.Start), s.Align(s.Start),
		).Label(func() string {
			_ = a.tasksRev.Get()
			t, _ := find()
			return t.Name
		}).OnClick(func() { a.openTask(id) })
		btn.Children(func() {
			ui.Dynamic(func() {
				_ = a.tasksRev.Get()
				task, ok := find()
				if !ok {
					return
				}
				now := time.Now()
				nameColor := s.Palette.Text
				if !task.Enabled {
					nameColor = s.Palette.TextMuted
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space1)).Children(func() {
					ui.Text(task.Name).Style(
						s.FontSize(bodySize), s.TextColor(nameColor), s.SingleLine(true),
					)
					first, _, _ := strings.Cut(strings.TrimSpace(task.Prompt), "\n")
					ui.Text(first).Style(
						s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
					ui.Text(func() string {
						a.clockTick.Get()
						now := time.Now()
						var parts []string
						if next, ok := task.Next(now); ok && task.Enabled {
							parts = append(parts, "下次运行："+whenText(next, now))
						} else if task.Rule.Kind == schedule.Once && !task.LastRun.IsZero() {
							parts = append(parts, "已完成")
						}
						parts = append(parts, ruleText(task.Rule, now), shortPath(task.Cwd))
						return strings.Join(parts, " · ")
					}).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
					if text, color := a.taskAlert(task, now); text != "" {
						ui.Text(text).Style(
							s.FontSize(captionSize), s.TextColor(color), s.SingleLine(true),
						)
					}
				})
			})
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.NoShrink(true)).Children(func() {
			ui.Switch(enabled, "").Key("enabled").Label(func() string {
				_ = a.tasksRev.Get()
				t, _ := find()
				return "启用 " + t.Name
			}).OnChange(func() { a.setEnabled(id, enabled.Peek()) })
			ui.Dynamic(func() {
				_ = a.tasksRev.Get()
				if task, ok := find(); ok {
					a.taskMenu(task, false)
				}
			})
		})
	})
}

func (a *App) taskMenu(task schedule.Task, panel bool) {
	p := &a.tasks
	st := taskMoreBtnStyle
	if panel {
		st = taskPanelMoreBtnStyle
	}
	more := ui.ButtonBase().Key("more-" + task.ID).Style(st).Label("更多")
	more.Menu(func(m *ui.Menu) {
		if !panel {
			m.Item("立即运行").OnClick(func() {
				a.runTaskNow(task)
			})
			m.Item("编辑…").OnClick(func() {
				a.openTaskForm(formOf(task, time.Now()))
			})
		}
		toggle := "停用"
		if !task.Enabled {
			toggle = "启用"
		}
		m.Item(toggle).OnClick(func() {
			a.setEnabled(task.ID, !task.Enabled)
		})
		m.Separator()
		m.Item("删除…").OnClick(func() {
			p.deleteID = task.ID
			p.deleteOpen.Set(true)
			a.bumpTasks()
		})
	})
	more.Children(func() {
		ui.Icon(moreIcon).Style(s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *App) taskPanel(task schedule.Task) {
	now := time.Now()
	ui.Column().Style(s.Gap(space4), s.Padding(space3, 0, space6+space2)).Children(func() {
		ui.Column().Style(s.Gap(space1 + 2)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
				ui.Text(task.Name).Style(
					s.FontSize(titleSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				uiButton(btnSecondary, nil, "立即运行", false, func() { a.runTaskNow(task) })
				uiButton(btnSecondary, nil, "编辑…", false, func() {
					a.openTaskForm(formOf(task, time.Now()))
				})
				a.taskMenu(task, true)
			})
			ui.Text(func() string {
				a.clockTick.Get()
				return taskSummary(task, time.Now())
			}).Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
			)
			if text, color := a.taskAlert(task, now); text != "" {
				ui.Text(text).Style(s.FontSize(uiSize), s.TextColor(color))
			}
		})
		ui.Divider()
		ui.Row().Style(s.Gap(space6+space4), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space2+2)).Children(func() {
				ui.Text("历史记录").Style(s.FontSize(bodySize), s.FontWeight(s.Bold))
				switch {
				case a.tasks.historyLoading && len(a.tasks.history) == 0:
					panelLoading("正在读取运行记录…")
				case len(a.tasks.history) == 0:
					ui.Text("还没有运行记录").Style(
						s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
					)
				default:
					a.historyRows(false)
				}
			})
			a.taskInfo(task, now)
		})
	})
}

func (a *App) taskInfo(task schedule.Task, now time.Time) {
	section := func(title, text string) {
		ui.Column().Style(s.Gap(space1)).Children(func() {
			ui.Text(title).Style(s.FontSize(uiSize), s.FontWeight(s.Bold))
			ui.Text(text).Style(s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted)).Selectable()
		})
	}
	ui.Column().Style(s.Width(taskPanelInfoWidth), s.NoShrink(true), s.Gap(space5)).Children(func() {
		section("发送内容", task.Prompt)
		section("工作目录", shortPath(task.Cwd))
		section("触发方式", ruleText(task.Rule, now))
		choices := a.taskModelChoices(task.Model, task.Thinking)
		section("模型", summarizeModelChoice(choices, task.Model, "默认", task.Thinking))
	})
}

func (a *App) history() {
	if a.tasks.historyLoading && len(a.tasks.history) == 0 {
		panelLoading("正在读取运行记录…")
		return
	}
	if len(a.tasks.history) == 0 {
		panelEmpty(clockIcon, "还没有运行记录", "任务到点运行之后，会话会出现在这里", "", nil)
		return
	}
	ui.Column().Style(s.Padding(space4, 0, space6+space2)).Children(func() {
		a.historyRows(true)
	})
}

func (a *App) historyRows(showTask bool) {
	p := &a.tasks
	shown := p.history[:min(len(p.history), p.historyShown)]
	ui.Column().Style(s.Gap(space1 / 2)).Children(func() {
		for _, info := range shown {
			a.historyRow(info, showTask)
		}
		if hidden := len(p.history) - len(shown); hidden > 0 || p.historyNext != "" {
			showMoreHistoryButton(hidden, a.showMoreHistory)
		}
	})
}

func showMoreHistoryButton(hidden int, click func()) {
	text := "显示更多"
	if hidden > 0 {
		text = fmt.Sprintf("显示更多（%d）", hidden)
	}
	ui.ButtonBase().Style(showMoreBtnStyle).Label(text).OnClick(click).Children(func() {
		ui.Text(text).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *App) historyRow(info protocol.SessionInfo, showTask bool) {
	when := cmp.Or(info.Title, "任务会话")
	row := ui.ButtonBase().Key(info.SessionID).Group().Style(historyRowStyle).
		Label(when).OnClick(func() { a.openRun(info) })
	menu := func(m *ui.Menu) {
		m.Item("删除…").OnClick(func() {
			a.askDeleteSession(info.SessionID, false)
		})
	}
	row.Children(func() {
		if showTask {
			ui.Text(a.taskName(info.OwnerID)).Style(s.FontSize(uiSize), s.SingleLine(true))
			ui.Text(when).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		} else {
			ui.Text(when).Style(
				s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		}
		a.trail(info.SessionID, func() time.Time { return info.UpdatedAt }, menu)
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

func (a *App) taskAlert(task schedule.Task, now time.Time) (string, s.Color) {
	if reason := a.tasks.errs[task.ID]; reason != "" {
		return "触发失败：" + reason, s.Palette.Danger
	}
	if at, fire := task.Due(now); !at.IsZero() && !fire {
		return "错过了 " + whenText(at, now), s.Palette.Warning
	}
	return "", s.Palette.TextMuted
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

func (a *App) taskDialogs() {
	p := &a.tasks
	const message = "删除后无法恢复，它的任务会话也会一起删除"
	ui.Watch(p.deleteOpen.Get, func(open, prev bool) {
		if prev && !open {
			p.deleteID = ""
		}
	})
	confirmDialog("delete-task", p.deleteOpen,
		"删除这个定时任务？", message, "删除任务", true,
		func() {
			id := p.deleteID
			p.deleteID = ""
			if id != "" {
				a.removeTask(id)
			}
		},
	)
}
