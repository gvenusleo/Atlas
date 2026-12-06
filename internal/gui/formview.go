package gui

import "github.com/egoist/mygo/ui"

// 这个文件是表单与模态对话框共用的布局控件：标题栏与底部操作区。

// dialogHeader 画对话框的标题与右上角的关闭。
func dialogHeader(c *ui.Context, t *ui.Theme, title string, closeDialog func()) {
	ui.Row(c).Height(controlHeightMD).AlignItems(ui.Center).
		Padding(0, space3, 0, settingsPad).Children(func() {
		ui.Text(c, title).FontSize(headingSize).Bold().Grow(1).MinWidth(0)
		iconButton(c, t, closeIcon, "关闭", barButton, closeDialog)
	})
}

// dialogButtons 画对话框底部：左边是 extra 画的内容（可为空），其后是校验错误，右边是取消与保存。
func dialogButtons(c *ui.Context, t *ui.Theme, err string, extra, cancel, save func()) {
	dialogActions(c, t, err, "保存", extra, cancel, save)
}

// dialogActions 画对话框底部，主确认按钮文案可按新建或编辑场景指定。
func dialogActions(
	c *ui.Context, t *ui.Theme, err, saveLabel string, extra, cancel, save func(),
) {
	ui.Row(c).Gap(space2).AlignItems(ui.Center).Padding(space3, settingsPad).
		BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t)).Children(func() {
		if extra != nil {
			extra()
		}
		ui.Text(c, err).FontSize(captionSize).TextColor(t.Danger).Grow(1).MinWidth(0)
		uiButton(c, t, btnSecondary, nil, "取消", false, cancel)
		uiButton(c, t, btnPrimary, nil, saveLabel, false, save)
	})
}
