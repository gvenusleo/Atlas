package desktop

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/schedule"
)

const taskFormWidth = 560

var taskFieldBtnStyle = s.Of(
	s.Align(s.Center), s.Height(controlHeightMD), s.Padding(0, space3), s.Radius(radiusSM),
	s.Background(tokenFillSubtle), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	s.Hover(s.Background(tokenFillHover)),
	s.Pressed(s.Background(tokenFillPressed)),
)

func (a *App) taskFormDialog() {
	c := ui.Current()
	size := c.Size()
	p := &a.tasks
	ui.DynamicOn(func() *taskForm {
		_ = a.tasksRev.Get()
		return p.form
	}, func(f *taskForm) {
		if f == nil {
			return
		}
		modalOpen := ui.NewSignal(true)
		closeReq := func() {
			if f.dirty() {
				f.discardOpen.Set(true)
				return
			}
			p.form = nil
			a.bumpTasks()
		}
		ui.Watch(modalOpen.Get, func(open, prev bool) {
			if !prev || open {
				return
			}
			if f.dirty() {
				modalOpen.Set(true)
				f.discardOpen.Set(true)
				return
			}
			p.form = nil
			a.bumpTasks()
		})
		title := "新建定时任务"
		if f.id != "" {
			title = "编辑定时任务"
		}
		showModal("task-form", modalOpen, func(panel ui.Element) {
			panel.Style(
				s.Width(func() s.Length { return s.Px(min(taskFormWidth, size.Get().Width-2*gutter)) }),
				s.MaxHeight(func() s.Length { return s.Px(size.Get().Height - 2*gutter) }),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(space3, 0, 0)).Children(func() {
					dialogHeader(title, closeReq)
					ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
						a.taskFormFields(f)
					})
					dialogButtons(f.err, nil, closeReq, a.saveForm)
				})
			})
		})
		confirmDialog("task-discard-confirm", f.discardOpen,
			"放弃未保存的任务更改？", "关闭后会丢弃当前尚未保存的任务内容", "放弃修改", true,
			func() {
				p.form = nil
				a.bumpTasks()
			},
		)
	})
}

func (a *App) taskFormFields(f *taskForm) {
	ui.Column().Style(s.Gap(space3), s.Padding(space4, settingsPad, settingsPad)).Children(func() {
		uiFormRow("名称", func() {
			uiTextField("task-name", f.name, "例如：每日整理待办", false).
				AutoFocus().Style(s.Grow(1), s.MinWidth(0))
		})
		uiFormBlock("发送内容", func() {
			uiTextArea("task-prompt", f.prompt, "到点发送给 Agent 的内容", false).
				Lines(4, 10)
		})
		uiFormRow("工作目录", func() { a.taskDirButton(f) })
		a.triggerRows(f)
		a.drawTaskModelField(f)
	})
}

func (a *App) triggerRows(f *taskForm) {
	uiFormRow("触发方式", func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			fieldSelect("task-kind", "触发方式", f.kind, func() []int { return kindChoices },
				kindName, false, nil)
			ui.DynamicOn(f.kind.Get, func(idx int) {
				switch ruleKinds[idx].kind {
				case schedule.Interval:
					uiTextField("task-every", f.every, "分钟", false).Style(s.Width(72))
					ui.Text("分钟").Style(s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted))
				case schedule.Daily:
					timeField(f)
				case schedule.Weekly:
					fieldSelect("task-weekday", "星期", f.weekday,
						func() []time.Weekday { return weekOrder },
						weekdayName, false, nil)
					timeField(f)
				case schedule.Once:
					dateField(f)
					timeField(f)
				}
			})
		})
	})
}

func timeField(f *taskForm) {
	ti := ui.TimeInput(f.at).
		Label("时刻").
		Style(
			s.Height(controlHeightMD), s.Padding(0, space2), s.Radius(radiusSM),
			s.Background(s.Transparent), s.BorderColor(s.Palette.Border),
			s.FocusWithin(s.BorderColor(s.Palette.Focus)),
		).
		SegmentStyle(
			s.FontSize(uiSize), s.Radius(radiusXS), s.Padding(0, space1/2),
			s.Focused(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText)),
		).
		SeparatorStyle(
			s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
		)
	ti.Key("task-at")
}

var kindChoices = func() []int {
	choices := make([]int, len(ruleKinds))
	for i := range choices {
		choices[i] = i
	}
	return choices
}()

func kindName(i int) string { return ruleKinds[i].label }

func dateField(f *taskForm) {
	c := ui.Current()
	trigger := ui.ButtonBase().Key("task-date").Style(taskFieldBtnStyle).Label("日期")
	trigger.OnClick(func() { f.dateOpen.Set(!f.dateOpen.Peek()) })
	trigger.Children(func() {
		ui.Text(func() string { return f.at.Get().Format("2006/01/02") }).
			Style(s.FontSize(uiSize), s.SingleLine(true))
	})
	ui.PopoverBase(trigger, f.dateOpen, func(panel ui.Element) {
		popupPanel(panel)
		ui.Themed(func() *ui.Theme {
			local := *c.Theme()
			local.FontSize = uiSize
			return &local
		}).Key("calendar-theme").Style(s.Background(s.Transparent)).Children(func() {
			ui.Calendar(f.at).Key("calendar").OnChange(func() {
				f.dateOpen.Set(false)
			})
		})
	}, ui.Placement{Offset: space1 + 2})
}

func (a *App) taskDirButton(f *taskForm) {
	btn := ui.ButtonBase().Style(
		taskFieldBtnStyle, s.Gap(space1+2), s.NoShrink(false), s.Shrink(1), s.MinWidth(0),
	).Label("选择工作目录").OnClick(func() { a.pickTaskDirectory(f) })
	btn.Children(func() {
		ui.Icon(folderIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		ui.Text(func() string {
			if cwd := f.cwd.Get(); cwd != "" {
				return shortPath(cwd)
			}
			return "选择…"
		}).Style(s.FontSize(uiSize), s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
	})
}

func (a *App) drawTaskModelField(f *taskForm) {
	uiFormRow("模型", func() {
		choices := func() []modelChoice {
			_ = a.tasksRev.Get()
			return a.taskModelChoices(f.model.Get(), f.thinking.Get())
		}
		summary := func() string {
			return summarizeModelChoice(choices(), f.model.Get(), "默认", f.thinking.Get())
		}
		modelThinkingPicker("task-model", "模型", summary,
			true, false, choices, f.model.Get, f.thinking.Get,
			func(model, thinking string) {
				f.model.Set(model)
				f.thinking.Set(thinking)
			})
	})
}
