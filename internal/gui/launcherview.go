package gui

import "github.com/egoist/mygo/ui"

const (
	launcherWidth       = 560
	launcherHeight      = 360
	launcherListReserve = 120 // 为输入框、按键提示和面板下方的留白预留空间
)

// launcherDialog 在启动器打开时画它：顶部是输入框，其下是结果，底部是按键提示。
func (a *App) launcherDialog(c *ui.Context, t *ui.Theme) {
	l := &a.launch
	if !l.open {
		return
	}
	width, height := c.Size()
	top := height * 0.12
	ui.DialogBase(c.Key("launcher-dialog"), &l.open, func(backdrop, panel ui.Element) {
		backdrop.Justify(ui.Start).Padding(top, 0, 0)
		modalPanel(c, backdrop, panel).Width(min(launcherWidth, width-2*gutter))
		if l.query != l.shownQuery {
			l.index, l.shownQuery = 0, l.query
		}
		l.results = a.launcherResults()
		input := a.launcherInput(c, t)
		list, selected := a.launcherList(c, t, min(launcherHeight, height-top-launcherListReserve))
		if l.sessionErr != "" {
			ui.Text(c, l.sessionErr).FontSize(captionSize).TextColor(t.Warning).Padding(0, space4)
		}
		input.Expanded(len(l.results) > 0).Controls(list).ActiveDescendant(selected)
		launcherHelp(c, t)
	})
}

func (a *App) launcherInput(c *ui.Context, t *ui.Theme) ui.Element {
	var input ui.Element
	ui.Row(c).AlignItems(ui.Center).Gap(space3).Padding(space3, space4).
		BorderWidth(0, 0, 1, 0).BorderColor(borderSubtle(t)).Children(func() {
		ui.Icon(c, searchIcon).FontSize(iconMD).TextColor(t.TextMuted).Shrink(0)
		input = ui.TextInputBase(c.Key("launcher-input"), &a.launch.query).AutoFocus().
			Placeholder("搜索会话、操作和文件").Label("搜索").Role(ui.RoleComboBox).
			AutoComplete(ui.AutoCompleteList).Grow(1).MinWidth(0).OnTextKey(a.launcherKey)
	})
	return input
}

// launcherKey 处理输入框里的按键：↑↓ 与 Ctrl+N/P 移动高亮，Enter 执行高亮的一项。
func (a *App) launcherKey(k ui.TextKey) bool {
	l := &a.launch
	n := len(l.results)
	if n == 0 {
		return false
	}
	i := l.row(n)
	switch {
	case k.Mods == 0 && k.Key == ui.KeyUp, k.Mods == ui.Ctrl && k.Key == ui.KeyP:
		l.index, l.moved = (i+n-1)%n, true
	case k.Mods == 0 && k.Key == ui.KeyDown, k.Mods == ui.Ctrl && k.Key == ui.KeyN:
		l.index, l.moved = (i+1)%n, true
	case k.Mods == 0 && k.Key == ui.KeyEnter:
		a.chooseResult(l.results[i])
	default:
		return false
	}
	return true
}

func (a *App) launcherList(
	c *ui.Context, t *ui.Theme, maxHeight float32,
) (list, highlighted ui.Element) {
	l := &a.launch
	if len(l.results) == 0 {
		ui.Text(c, "没有匹配").TextColor(t.TextMuted).FontSize(uiSize).Padding(space6).
			TextAlign(ui.Center)
		return list, highlighted
	}
	selected := l.row(len(l.results))
	ui.Scroll(c).MaxHeight(maxHeight).Children(func() {
		list = ui.Column(c).Padding(space2).Role(ui.RoleListBox).Label("结果")
		list.Children(func() {
			group := ""
			for i, r := range l.results {
				if r.group != group {
					group = r.group
					ui.Text(c.Key("group-"+group), group).FontSize(captionSize).
						TextColor(t.TextMuted).Padding(space2, space2, space1)
				}
				row := launcherRow(c.Key([2]string{r.group, r.id}), t, r,
					func() { a.chooseResult(r) })
				if x, y, over := row.PointerPosition(); over {
					b := row.Bounds()
					l.pointerTo([2]float32{b.X + x, b.Y + y}, i)
				}
				row.AccessSelected(i == selected)
				if i == selected {
					highlighted = row
					row.Background(fillHover(t))
					if l.moved {
						row.ScrollIntoView()
					}
				}
			}
		})
	})
	l.moved = false
	return list, highlighted
}

func launcherRow(c *ui.Context, t *ui.Theme, r result, choose func()) ui.Element {
	row := popupItem(ui.ButtonBase(c), t).Justify(ui.Start).AlignItems(ui.Center).Gap(space3).
		Label(r.name).Role(ui.RoleOption).KeepFocus()
	row.OnClick(choose)
	row.Children(func() {
		if r.fileIcon {
			renderFileIcon(c, t, r.icon)
		} else if r.icon != nil {
			ui.Icon(c, r.icon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		}
		ui.Text(c, r.name).FontSize(uiSize).SingleLine().MinWidth(0)
		ui.Text(c, r.hint).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().
			Grow(1).MinWidth(0)
		ui.Text(c, r.trail).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Shrink(0)
	})
	return row
}

func launcherHelp(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Gap(space4).Padding(space2, space4).BorderWidth(1, 0, 0, 0).
		BorderColor(borderSubtle(t)).Children(func() {
		for _, tip := range []string{"↑↓ 选择", "↵ 打开", "esc 关闭"} {
			ui.Text(c, tip).FontSize(captionSize).TextColor(t.TextMuted)
		}
	})
}
