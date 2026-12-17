package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 这个文件是表单与模态对话框共用的布局控件：标题栏与底部操作区。

// dialogHeader 画对话框的标题与右上角的关闭。
func dialogHeader[V ui.StringValue](title V, closeDialog func()) {
	ui.Row().Style(
		s.Height(controlHeightMD), s.Align(s.Center), s.Padding(0, space3, 0, settingsPad),
	).Children(func() {
		ui.Text(title).Style(
			s.FontSize(headingSize), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0),
		)
		iconButton(closeIcon, "关闭", barButton, closeDialog)
	})
}

// dialogButtons 画对话框底部：左边是 extra 画的内容（可为空），其后是校验错误，右边是取消与保存。
func dialogButtons[V ui.StringValue](err V, extra, cancel, save func()) {
	dialogActions(err, "保存", extra, cancel, save)
}

// dialogActions 画对话框底部，主确认按钮文案可按新建或编辑场景指定。
func dialogActions[E, S ui.StringValue](
	err E, saveLabel S, extra, cancel, save func(),
) {
	ui.Row().Style(
		s.Gap(space2), s.Align(s.Center), s.Padding(space3, settingsPad),
		s.BorderColor(tokenBorderSubtle), s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		if extra != nil {
			extra()
		}
		ui.Text(err).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0),
		)
		uiButton(btnSecondary, nil, "取消", false, cancel)
		uiButton(btnPrimary, nil, saveLabel, false, save)
	})
}
