package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	launcherWidth       = 560
	launcherHeight      = 360
	launcherListReserve = 120 // 为输入框、按键提示和面板下方的留白预留空间
)

// launcherDialog 在启动器打开时画它：顶部是输入框，其下是结果，底部是按键提示。
func (a *App) launcherDialog() {
	c := ui.Current()
	size := c.Size()
	l := &a.launch

	modalDialog("launcher-dialog", l.open, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Justify(s.Start),
			s.Padding(func() s.Edges { return s.Edges{Top: size.Get().Height * 0.12} }),
		)
		panel.Style(
			s.Origin(0.5, 0.25),
			s.Width(func() s.Length { return s.Px(min(launcherWidth, size.Get().Width-2*gutter)) }),
		)
		results := ui.NewMemoFunc(func() []result {
			_ = l.rev.Get()
			if a.nav.rev != nil {
				_ = a.nav.rev.Get()
			}
			if a.agentsRev != nil {
				_ = a.agentsRev.Get()
			}
			if ch := a.currentSig.Get(); ch != nil && ch.stateRev != nil {
				_ = ch.stateRev.Get()
			}
			return a.launcherResults(l.query.Get())
		}, equalResults)
		ui.Watch(l.query.Get, func(_, _ string) {
			l.moved = false
			l.selIdx.Set(0)
		})
		clampedSel := ui.NewMemo(func() int {
			n := len(results.Get())
			if n == 0 {
				return -1
			}
			return min(max(0, l.selIdx.Get()), n-1)
		})
		isSel := ui.NewSelector(clampedSel)

		input := a.launcherInput(results)
		a.launcherList(size, results, isSel, input)
		ui.Show(func() bool {
			_ = l.rev.Get()
			return l.sessionErr != ""
		}, func() {
			ui.Text(func() string {
				_ = l.rev.Get()
				return l.sessionErr
			}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Warning), s.Padding(0, space4))
		})
		input.Expanded(func() bool { return len(results.Get()) > 0 })
		launcherHelp()
	})
}

func (a *App) launcherInput(results *ui.Memo[[]result]) ui.Element {
	var input ui.Element
	ui.Row().Style(
		s.Align(s.Center), s.Gap(space3), s.Padding(space3, space4),
		s.BorderColor(tokenBorderSubtle), s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Icon(searchIcon).Style(
			s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
		input = ui.TextInputBase(a.launch.query).
			Placeholder("搜索会话、操作和文件").
			AutoComplete(ui.AutoCompleteList).
			OnTextKey(func(k ui.TextKey) bool { return a.launcherKey(k, results.Peek()) }).
			Key("launcher-input").AutoFocus().
			Label("搜索").Role(ui.RoleComboBox).
			Style(s.Grow(1), s.MinWidth(0))
	})
	return input
}

// launcherKey 处理输入框里的按键：↑↓ 与 Ctrl+N/P 移动高亮，Enter 执行高亮的一项。
func (a *App) launcherKey(k ui.TextKey, results []result) bool {
	l := &a.launch
	n := len(results)
	if n == 0 {
		return false
	}
	i := min(max(0, l.selIdx.Peek()), n-1)
	switch {
	case k.Mods == 0 && k.Key == ui.KeyUp, k.Mods == ui.Ctrl && k.Key == ui.KeyP:
		l.moved = true
		l.selIdx.Set((i + n - 1) % n)
	case k.Mods == 0 && k.Key == ui.KeyDown, k.Mods == ui.Ctrl && k.Key == ui.KeyN:
		l.moved = true
		l.selIdx.Set((i + 1) % n)
	case k.Mods == 0 && k.Key == ui.KeyEnter:
		a.chooseResult(results[i])
	default:
		return false
	}
	return true
}

func (a *App) launcherList(
	size ui.Reader[ui.Size], results *ui.Memo[[]result], isSel *ui.Selector[int], input ui.Element,
) {
	l := &a.launch
	ui.Show(func() bool { return len(results.Get()) == 0 }, func() {
		ui.Text("没有匹配").Style(
			s.TextColor(s.Palette.TextMuted), s.FontSize(uiSize),
			s.Padding(space6), s.TextAlign(s.Center),
		)
	}, func() {
		ui.ScrollView().Style(
			s.MaxHeight(func() s.Length {
				h := size.Get().Height
				return s.Px(min(launcherHeight, h-h*0.12-launcherListReserve))
			}),
		).Children(func() {
			list := ui.Column().Style(s.Padding(space2)).Role(ui.RoleListBox).Label("结果")
			input.Controls(list)
			list.Children(func() {
				ui.Dynamic(func() {
					items := results.Get()
					group := ""
					for i, r := range items {
						if r.group != group {
							group = r.group
							ui.Text(group).Key("group-"+group).Style(
								s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
								s.Padding(space2, space2, space1),
							)
						}
						selected := func() bool { return isSel.Is(i) }
						row := launcherRow(r, selected, func() { a.chooseResult(r) })
						row.OnPointerMove(func(_, _ float32) {
							if l.selIdx.Peek() != i {
								l.moved = false
								l.selIdx.Set(i)
							}
						})
						ui.Effect(func() {
							if isSel.Is(i) {
								input.ActiveDescendant(row)
								if l.moved {
									l.moved = false
									row.ScrollIntoView(ui.ScrollIntoViewOptions{})
								}
							}
						})
					}
				})
			})
		})
	})
}

func launcherRow(r result, selected func() bool, choose func()) ui.Element {
	row := ui.ButtonBase().Key(r.group+":"+r.id).Style(
		popupRowBaseStyle,
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space3),
		s.When(selected, s.Background(tokenFillHover)),
	).Label(r.name).Role(ui.RoleOption).AccessSelected(selected).KeepFocus()
	row.OnClick(choose)
	row.Children(func() {
		if r.fileIcon {
			renderFileIcon(r.icon)
		} else if r.agentIcon && r.icon != nil {
			agentIconSlot(r.icon, iconSM, iconXS)
		} else if r.icon != nil {
			ui.Icon(r.icon).Style(
				s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		}
		ui.Text(r.name).Style(s.FontSize(uiSize), s.SingleLine(true), s.MinWidth(0))
		ui.Text(r.hint).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		ui.Text(r.trail).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoShrink(true),
		)
	})
	return row
}

func equalResults(a, b []result) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].group != b[i].group || a[i].id != b[i].id ||
			a[i].name != b[i].name || a[i].hint != b[i].hint ||
			a[i].trail != b[i].trail || a[i].icon != b[i].icon ||
			a[i].fileIcon != b[i].fileIcon || a[i].agentIcon != b[i].agentIcon {
			return false
		}
	}
	return true
}

func launcherHelp() {
	ui.Row().Style(
		s.Gap(space4), s.Padding(space2, space4),
		s.BorderColor(tokenBorderSubtle), s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		for _, tip := range []string{"↑↓ 选择", "↵ 打开", "esc 关闭"} {
			ui.Text(tip).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
		}
	})
}
