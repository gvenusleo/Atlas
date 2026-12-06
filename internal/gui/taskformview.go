package gui

import (
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/schedule"
)

const taskFormWidth = 560

func (a *App) taskFormDialog(c *ui.Context, t *ui.Theme) {
	p := &a.tasks
	f := p.form
	open := f != nil
	if !open {
		return
	}
	width, height := c.Size()
	closeReq := func() {
		if f.dirty() {
			f.discardOpen = true
			return
		}
		p.form = nil
	}
	modalOpen := true
	showModal(c, "task-form", &modalOpen, func() {
		ui.Column(c).Grow(1).MinHeight(0).Padding(space3, 0, 0).Children(func() {
			title := "新建定时任务"
			if f.id != "" {
				title = "编辑定时任务"
			}
			dialogHeader(c, t, title, closeReq)
			ui.Scroll(c).Grow(1).MinHeight(0).Children(func() { a.taskFormFields(c, t) })
			dialogButtons(c, t, f.err, nil, closeReq, a.saveForm)
		})
	}).Width(min(taskFormWidth, width-2*gutter)).MaxHeight(height - 2*gutter).Clip()
	if !modalOpen {
		if f.dirty() {
			f.discardOpen = true
		} else {
			p.form = nil
		}
	}
	if confirmDialog(c, "task-discard-confirm", &f.discardOpen,
		"放弃未保存的任务更改？", "关闭后会丢弃当前尚未保存的任务内容", "放弃修改", true) {
		p.form = nil
	}
}

func (a *App) taskFormFields(c *ui.Context, t *ui.Theme) {
	f := a.tasks.form
	ui.Column(c).Gap(space3).Padding(space4, settingsPad, settingsPad).Children(func() {
		uiFormRow(c, "名称", func() {
			uiTextField(c, t, "task-name", &f.name, "例如：每日整理待办", false).
				AutoFocus().Grow(1).MinWidth(0)
		})
		uiFormBlock(c, "发送内容", func() {
			uiTextArea(c, t, "task-prompt", &f.prompt, "到点发送给 Agent 的内容", false).
				Lines(4, 10)
		})
		uiFormRow(c, "工作目录", func() { a.taskDirButton(c, t, f) })
		a.triggerRows(c, t, f)
		a.drawTaskModelField(c, t, f)
	})
}

func (a *App) triggerRows(c *ui.Context, t *ui.Theme, f *taskForm) {
	uiFormRow(c, "触发方式", func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			fieldSelect(c, t, "task-kind", "触发方式", &f.kind, kindChoices, kindName, false, nil)
			switch ruleKinds[f.kind].kind {
			case schedule.Interval:
				uiTextField(c, t, "task-every", &f.every, "分钟", false).Width(72)
				ui.Text(c, "分钟").FontSize(uiSize).TextColor(t.TextMuted)
			case schedule.Daily:
				timeField(c, t, f)
			case schedule.Weekly:
				fieldSelect(c, t, "task-weekday", "星期", &f.weekday, weekOrder,
					weekdayName, false, nil)
				timeField(c, t, f)
			case schedule.Once:
				dateField(c, t, f)
				timeField(c, t, f)
			}
		})
	})
}

func timeField(c *ui.Context, t *ui.Theme, f *taskForm) {
	ui.TimeInput(c.Key("task-at"), &f.at).Label("时刻").Height(controlHeightMD).
		Background(ui.Transparent).Border(1, borderDefault(t))
}

var kindChoices = func() []int {
	choices := make([]int, len(ruleKinds))
	for i := range choices {
		choices[i] = i
	}
	return choices
}()

func kindName(i int) string { return ruleKinds[i].label }

func dateField(c *ui.Context, t *ui.Theme, f *taskForm) {
	trigger := ui.ButtonBase(c.Key("task-date")).AlignItems(ui.Center).
		Height(controlHeightMD).Padding(0, space3).Radius(radiusSM).
		Background(fillSubtle(t)).Border(1, borderDefault(t)).Label("日期")
	switch {
	case trigger.Pressed():
		trigger.Background(fillPressed(t))
	case trigger.Hovered():
		trigger.Background(fillHover(t))
	}
	trigger.OnClick(func() { f.dateOpen = !f.dateOpen })
	trigger.Children(func() {
		ui.Text(c, f.at.Format("2006/01/02")).FontSize(uiSize).SingleLine()
	})
	ui.PopoverBase(c, trigger, &f.dateOpen, func(panel ui.Element) {
		popupPanel(panel, t).Margin(space1+2, 0, 0, 0)
		local := *t
		local.FontSize = uiSize
		ui.Themed(c.Key("calendar-theme"), &local).Background(ui.Transparent).Children(func() {
			if ui.Calendar(c.Key("calendar"), &f.at).Changed() {
				f.dateOpen = false
			}
		})
	})
}

func (a *App) taskDirButton(c *ui.Context, t *ui.Theme, f *taskForm) {
	btn := ui.ButtonBase(c).AlignItems(ui.Center).Gap(space1+2).Height(controlHeightMD).
		Padding(0, space3).Radius(radiusSM).Background(fillSubtle(t)).
		Border(1, borderDefault(t)).Label("选择工作目录")
	switch {
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() { a.pickTaskDirectory(f) })
	btn.Children(func() {
		ui.Icon(c, folderIcon).FontSize(iconSM).TextColor(t.TextMuted)
		text := "选择…"
		if f.cwd != "" {
			text = shortPath(f.cwd)
		}
		ui.Text(c, text).FontSize(uiSize).SingleLine()
	})
}

func (a *App) drawTaskModelField(c *ui.Context, t *ui.Theme, f *taskForm) {
	choices := a.taskModelChoices(f.model, f.thinking)
	summary := summarizeModelChoice(choices, f.model, "默认", f.thinking)
	uiFormRow(c, "模型", func() {
		modelThinkingPicker(c, t, "task-model", "模型", summary,
			true, false, choices, f.model, f.thinking, func(model, thinking string) {
				f.model, f.thinking = model, thinking
			})
	})
}
