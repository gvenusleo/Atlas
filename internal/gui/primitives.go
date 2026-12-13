package gui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// btnVariant 区分标准按钮的五种语义外观。
type btnVariant uint8

const (
	btnPrimary btnVariant = iota
	btnSecondary
	btnGhost
	btnDanger
	btnDangerGhost
)

const (
	// selectSearchThreshold 超过该项数时为下拉选择器提供搜索过滤。
	selectSearchThreshold = 12
	// selectTriggerMaxWidth 限制带边框表单下拉触发器的最大宽度，超长文本截断并保留 Tooltip。
	selectTriggerMaxWidth = 260
	// dropdownMaxHeight 限制选项列表最大高度，选项较多时在框内滚动。
	dropdownMaxHeight = 320
)

// 标准原语的包级共享样式：驻留为单个 4 字节样式 ID，交互态由引擎零绑定驱动。
var (
	btnBaseStyle = s.Of(
		s.Align(s.Center), s.Justify(s.Center), s.Gap(space2),
		s.Height(controlHeightMD), s.Padding(0, space3), s.Radius(radiusSM),
	)
	btnVariantStyles = [5]s.Attr{
		btnPrimary: s.Of(
			s.Background(s.Palette.Accent),
			s.TextColor(s.Palette.AccentText),
			s.Hover(s.Background(s.Palette.AccentHover)),
			s.Pressed(s.Background(s.Palette.AccentPressed)),
		),
		btnSecondary: s.Of(
			s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Background(tokenFillSubtle),
			s.TextColor(s.Palette.Text),
			s.Hover(s.Background(tokenFillHover)),
			s.Pressed(s.Background(tokenFillPressed)),
		),
		btnGhost: s.Of(
			s.TextColor(s.Palette.Text),
			s.Hover(s.Background(tokenFillHover)),
			s.Pressed(s.Background(tokenFillPressed)),
		),
		btnDanger: s.Of(
			s.Background(s.Palette.Danger),
			s.TextColor(onMediaOverlayFg()),
		),
		btnDangerGhost: s.Of(
			s.TextColor(s.Palette.Danger),
			s.Hover(s.Background(tokenFillDangerSubtle)),
			s.Pressed(s.Background(tokenFillDangerHover)),
		),
	}

	quietBtnStyle = s.Of(
		s.Radius(radiusSM), s.Justify(s.Center), s.Align(s.Center),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	iconBtnStyle = s.Of(
		s.Radius(radiusSM), s.Justify(s.Center), s.Align(s.Center),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	textBtnStyle = s.Of(
		s.Height(controlHeightSM), s.Padding(0, space2), s.Radius(radiusSM),
		s.Justify(s.Center), s.Align(s.Center),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	textFieldStyle = s.Of(
		s.Padding(space1+1, space2), s.Radius(radiusSM),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Focused(s.BorderColor(s.Palette.Focus)),
		s.Invalid(s.BorderColor(s.Palette.Danger)),
	)
	textAreaStyle = s.Of(
		s.Padding(space2, space3), s.Radius(radiusSM),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Focused(s.BorderColor(s.Palette.Focus)),
		s.Invalid(s.BorderColor(s.Palette.Danger)),
	)
	selectTriggerCompactStyle = s.Of(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space1),
		s.Height(controlHeightSM), s.Padding(0, space2), s.Radius(radiusSM),
		s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	selectTriggerBoxedStyle = s.Of(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
		s.Height(controlHeightMD), s.Padding(0, space3), s.Radius(radiusSM),
		s.MinWidth(0), s.NoShrink(false), s.Shrink(1), s.MaxWidth(selectTriggerMaxWidth),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Background(tokenFillSubtle),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	popupRowBaseStyle = s.Of(
		s.Padding(space1+2, space2+2), s.Radius(radiusSM),
	)
	popupItemStyle = s.Of(
		popupRowBaseStyle,
		s.Focused(s.Background(tokenFillHover)),
	)
	popupHoverItemStyle = s.Of(
		popupRowBaseStyle,
		s.Hover(s.Background(tokenFillHover)),
		s.FocusVisible(s.Background(tokenFillHover)),
	)
)

// uiButton 构建内置 Default/Hover/Pressed/FocusVisible/Disabled 五态的标准按钮。
func uiButton[L ui.StringValue, D ui.BoolValue](
	variant btnVariant, glyph *ui.SVG, label L, disabled D, click func(),
) ui.Element {
	btn := ui.ButtonBase().
		Style(btnBaseStyle, btnVariantStyles[variant]).
		Label(label).Disabled(disabled)
	if variant == btnDanger {
		c := ui.Current()
		btn.Style(s.Dynamic(func() s.Attr {
			d := c.Theme().Danger
			black := maskOpaqueColor()
			return s.Of(
				s.Hover(s.Background(d.Mix(black, 0.1))),
				s.Pressed(s.Background(d.Mix(black, 0.2))),
			)
		}))
	}
	if click != nil {
		btn.OnClick(click)
	}
	btn.Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.FontSize(iconSM), s.NoShrink(true))
		}
		ui.Text(label).Style(s.FontSize(uiSize), s.SingleLine(true))
	})
	return btn
}

// quietButton 为工具栏与页签提供 Ghost 按钮基础样式，内置 Hover/Pressed 态。
func quietButton[L ui.StringValue](label L, click func()) ui.Element {
	btn := ui.ButtonBase().Style(quietBtnStyle).Label(label)
	if click != nil {
		btn.OnClick(click)
	}
	return btn
}

// iconButton 构建方形纯图标按钮，图标尺寸取固定 Token。
func iconButton[G ui.SVGValue, L ui.StringValue](
	glyph G, label L, size float32, click func(),
) ui.Element {
	return uiIconButton(glyph, label, size, false, false, click)
}

func uiIconButton[G ui.SVGValue, L ui.StringValue, A, D ui.BoolValue](
	glyph G, label L, size float32, active A, disabled D, click func(),
) ui.Element {
	c := ui.Current()
	btn := ui.ButtonBase().
		Style(iconBtnStyle, s.Width(size), s.Height(size), activeFillWhen(active)).
		Label(label).Tooltip(label).Disabled(disabled)
	if click != nil {
		btn.OnClick(click)
	}
	glyphSize := float32(iconMD)
	if size < controlHeightSM {
		glyphSize = iconSM
	}
	btn.Children(func() {
		ui.Icon(glyph).Style(s.FontSize(glyphSize), s.TextColor(func() s.Color {
			if evalBool(active) {
				return accentFg(c.Theme())
			}
			return s.Palette.TextMuted
		}))
	})
	return btn
}

// textButton 构建紧凑文字按钮，用于工具栏与折叠展开控制。
func textButton[L, T ui.StringValue](label L, tip T, click func()) ui.Element {
	return uiTextButton(label, tip, false, click)
}

func uiTextButton[L, T ui.StringValue, D ui.BoolValue](
	label L, tip T, disabled D, click func(),
) ui.Element {
	btn := ui.ButtonBase().Style(textBtnStyle).Label(label).Tooltip(tip).Disabled(disabled)
	if click != nil {
		btn.OnClick(click)
	}
	btn.Children(func() {
		ui.Text(label).Style(s.FontSize(captionSize), s.SingleLine(true))
	})
	return btn
}

// uiTextField 构建单行输入框，统一边框、聚焦态与错误态，返回具体类型以便调用 Password/OnSubmit。
func uiTextField[E ui.BoolValue](
	key string, value *ui.Signal[string], hint string, hasErr E,
) *ui.TextInputElement {
	in := ui.TextInputBase(value).Placeholder(hint)
	in.Key(key).FocusRing(false).Invalid(hasErr).Style(textFieldStyle)
	return in
}

// uiTextArea 构建多行输入框，统一边框、聚焦态与错误态，返回具体类型以便调用 Lines。
func uiTextArea[E ui.BoolValue](
	key string, value *ui.Signal[string], hint string, hasErr E,
) *ui.TextAreaElement {
	in := ui.TextAreaBase(value).Placeholder(hint)
	in.Key(key).FocusRing(false).Invalid(hasErr).Style(textAreaStyle)
	return in
}

// uiFormRow 构建左定宽标签列、右控件列的单行表单项。
func uiFormRow(label string, control func()) {
	ui.Row().Style(s.MinHeight(formRowMinHeight), s.Align(s.Center), s.Gap(space3)).Children(func() {
		ui.Text(label).Style(s.FontSize(uiSize), s.Width(formLabelWidth), s.NoShrink(true))
		control()
	})
}

// uiFormRowTop 构建左定宽顶部对齐标签列、右多行控件列的表单项，保持表单内对齐方式一致。
func uiFormRowTop(label string, control func()) {
	ui.Row().Style(s.MinHeight(formRowMinHeight), s.Align(s.Start), s.Gap(space3)).Children(func() {
		ui.Text(label).Style(
			s.FontSize(uiSize), s.Width(formLabelWidth), s.NoShrink(true),
			s.Padding(space1, 0, 0),
		)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space1)).Children(control)
	})
}

// uiFormBlock 构建顶部标签配全宽多行输入区的表单项。
func uiFormBlock(label string, control func()) {
	ui.Column().Style(s.Gap(space1)).Children(func() {
		ui.Text(label).Style(s.FontSize(uiSize))
		control()
	})
}

// fieldSelect 构建表单内带边框的选择器；选项超过阈值时自动附带搜索过滤。
func fieldSelect[T comparable, D ui.BoolValue](
	key, label string, value *ui.Signal[T], options func() []T,
	name func(T) string, disabled D, onChange func(),
) {
	ui.DynamicOn(func() bool { return len(options()) > selectSearchThreshold }, func(searchable bool) {
		if searchable {
			searchableSelect(key, label, nil, true, value, options, name, nil, disabled, onChange)
			return
		}
		sel := ui.SelectBase(value)
		sel.Trigger.Key(key)
		styleSelectTrigger(sel.Trigger, label, nil, func() string { return name(value.Get()) }, true, disabled)
		if onChange != nil {
			sel.Trigger.OnChange(onChange)
		}
		dropdownOptions(sel, value, options, name, nil)
	})
}

func styleSelectTrigger[L, V ui.StringValue, D ui.BoolValue](
	trigger ui.Element, label L, glyph *ui.SVG,
	text V, boxed bool, disabled D,
) ui.Element {
	base := selectTriggerCompactStyle
	fontSize := float32(captionSize)
	textColor := s.Palette.TextMuted
	if boxed {
		base = selectTriggerBoxedStyle
		fontSize = uiSize
		textColor = s.Palette.Text
	}
	trigger.Style(base).Label(label).Tooltip(text).Disabled(disabled)
	trigger.Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		}
		ui.Text(text).Style(
			s.FontSize(fontSize), s.TextColor(textColor),
			s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
		)
		if boxed {
			ui.Icon(chevronDownIcon).Style(
				s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		}
	})
	return trigger
}

func searchableSelect[T comparable, D ui.BoolValue](
	key, label string, glyph *ui.SVG, boxed bool,
	value *ui.Signal[T], options func() []T, name func(T) string, separate func(T, T) bool,
	disabled D, onChange func(),
) {
	open := ui.NewSignal(false)
	query := ui.NewSignal("")
	selIdx := ui.NewSignal(0)
	var keyNav bool
	scroll := ui.NewScrollState()

	btn := ui.ButtonBase().Key(key)
	styleSelectTrigger(btn, label, glyph, func() string { return name(value.Get()) }, boxed, disabled)
	btn.OnClick(func() {
		if evalBool(disabled) {
			return
		}
		next := !open.Peek()
		if next {
			query.Set("")
			keyNav = false
			selIdx.Set(0)
		}
		open.Set(next)
	})
	if _, isConst := any(disabled).(bool); !isConst {
		ui.Watch(func() bool { return evalBool(disabled) }, func(off, _ bool) {
			if off {
				open.Set(false)
			}
		})
	}

	btnSize := btn.Size()
	ui.PopoverBase(btn, open, func(panel ui.Element) {
		filtered := ui.NewMemoFunc(func() []T {
			return filterSelectOptions(options(), query.Get(), name)
		}, nil)
		ui.Watch(query.Get, func(_, _ string) {
			keyNav = false
			selIdx.Set(0)
		})

		pick := func(opt T) {
			open.Set(false)
			if value.Peek() != opt {
				value.Set(opt)
				if onChange != nil {
					onChange()
				}
			}
		}

		popupPanel(panel).Style(
			s.MinWidth(func() s.Length { return s.Px(max(btnSize.Get().Width, 240)) }),
			s.MaxWidth(340),
		)
		ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.Padding(space1, space2)).Children(func() {
			ui.Icon(searchIcon).Style(
				s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			in := ui.TextInputBase(query).Placeholder("搜索…").OnTextKey(func(k ui.TextKey) bool {
				return handleSearchSelectKey(k, open, selIdx, &keyNav, filtered.Peek(), pick)
			})
			in.Key("search").AutoFocus().Style(s.Grow(1), s.MinWidth(0))
		})
		ui.Divider().Style(s.Margin(space1, space1))
		renderSearchableOptions(scroll, filtered, selIdx, &keyNav, value, name, separate, pick)
	}, ui.Placement{Offset: space1})
}

func filterSelectOptions[T any](options []T, query string, name func(T) string) []T {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return options
	}
	var out []T
	for _, opt := range options {
		if matchAll(strings.ToLower(name(opt)), terms) {
			out = append(out, opt)
		}
	}
	return out
}

func handleSearchSelectKey[T any](
	k ui.TextKey, open *ui.Signal[bool], selIdx *ui.Signal[int], keyNav *bool,
	filtered []T, pick func(T),
) bool {
	if k.Mods == 0 && k.Key == ui.KeyEscape {
		open.Set(false)
		return true
	}
	n := len(filtered)
	if n == 0 {
		return false
	}
	i := min(max(0, selIdx.Peek()), n-1)
	switch {
	case k.Mods == 0 && k.Key == ui.KeyUp, k.Mods == ui.Ctrl && k.Key == ui.KeyP:
		*keyNav = true
		selIdx.Set((i + n - 1) % n)
	case k.Mods == 0 && k.Key == ui.KeyDown, k.Mods == ui.Ctrl && k.Key == ui.KeyN:
		*keyNav = true
		selIdx.Set((i + 1) % n)
	case k.Mods == 0 && k.Key == ui.KeyEnter:
		pick(filtered[i])
	default:
		return false
	}
	return true
}

func renderSearchableOptions[T comparable](
	scroll *ui.ScrollState, filtered *ui.Memo[[]T], selIdx *ui.Signal[int], keyNav *bool,
	current ui.Reader[T], name func(T) string, separate func(T, T) bool, pick func(T),
) {
	isSel := ui.NewSelector(selIdx)
	isCur := ui.NewSelector(current)
	ui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
		ui.Text("没有匹配项").Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.Padding(space3), s.TextAlign(s.Center),
		)
	}, func() {
		ui.ScrollView().TrackScroll(scroll).Style(s.MaxHeight(dropdownMaxHeight)).Children(func() {
			ui.Dynamic(func() {
				items := filtered.Get()
				for i, opt := range items {
					if separate != nil && i > 0 && separate(items[i-1], opt) {
						ui.Divider().Style(s.Margin(space1, space2))
					}
					row := ui.ButtonBase().Style(
						popupRowBaseStyle,
						s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
						s.When(func() bool { return isSel.Is(i) }, s.Background(tokenFillHover)),
					).Label(name(opt)).KeepFocus()
					row.OnPointerMove(func(_, _ float32) {
						*keyNav = false
						if selIdx.Peek() != i {
							selIdx.Set(i)
						}
					})
					row.OnClick(func() { pick(opt) })
					ui.Effect(func() {
						if isSel.Is(i) && *keyNav {
							row.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
					row.Children(func() {
						checked := func() bool { return isCur.Is(opt) }
						menuChoiceText(name(opt), checked)
						menuCheckSlot(checked)
					})
				}
			})
		})
	})
}

// dropdownOptions 画标准下拉选项列表，当前项用强调色。
func dropdownOptions[T comparable](
	sel *ui.SelectParts[T], value *ui.Signal[T], options func() []T, name func(T) string,
	separate func(T, T) bool,
) {
	c := ui.Current()
	isCur := ui.NewSelector(value)
	sel.Popup(func(panel ui.Element) {
		popupPanel(panel).Children(func() {
			ui.ScrollView().Style(s.MaxHeight(dropdownMaxHeight)).Children(func() {
				ui.Dynamic(func() {
					opts := options()
					for i, option := range opts {
						if separate != nil && i > 0 && separate(opts[i-1], option) {
							ui.Divider().Style(s.Margin(space1, space2))
						}
						item := popupItem(sel.Item(option))
						item.Children(func() {
							ui.Text(name(option)).Style(
								s.FontSize(uiSize), s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									if isCur.Is(option) {
										return s.TextColor(accentFg(c.Theme()))
									}
									return s.Attr{}
								}),
							)
						})
					}
				})
			})
		})
	})
}

// popupItem 统一 MenuBase/SelectBase 选项内边距、圆角与焦点高亮态（避免与悬停叠加双高亮）。
func popupItem(item ui.Element) ui.Element {
	return item.Style(popupItemStyle)
}

// popupHoverItem 统一独立 Popover 列表项内边距、圆角与悬停/键盘焦点高亮态。
func popupHoverItem(item ui.Element) ui.Element {
	return item.Style(popupHoverItemStyle)
}

// confirmDialog 统一破坏性或重要操作确认框：安全项「取消」默认聚焦，危险操作使用实心危险色。
func confirmDialog[T, M, A ui.StringValue](
	key string, open *ui.Signal[bool], title T, message M, action A,
	danger bool, onConfirm func(),
) {
	c := ui.Current()
	size := c.Size()
	modalAlert(key, open, func(backdrop, panel ui.Element) {
		backdrop.OverlayShortcut(0, ui.KeyEscape, func() {
			if evalString(action) != "" {
				open.Set(false)
			}
		})
		panel.Label(title).Description(message).Style(
			s.Width(func() s.Length {
				t := c.Theme()
				return s.Px(min(t.Space(100), size.Get().Width-t.Space(10)))
			}),
			s.Padding(space5), s.Gap(space3),
		).Children(func() {
			ui.Text(title).Style(s.FontSize(headingSize), s.FontWeight(s.Bold), s.NoShrink(true))
			ui.Show(func() bool { return evalString(message) != "" }, func() {
				ui.ScrollView().Style(s.MinHeight(0), s.Shrink(1)).Children(func() {
					ui.Text(message).Style(
						s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
					)
				})
			})
			ui.Show(func() bool { return evalString(action) != "" }, func() {
				variant := btnPrimary
				if danger {
					variant = btnDanger
				}
				ui.Row().Style(
					s.Wrap(true), s.Gap(space2), s.Justify(s.End), s.NoShrink(true),
				).Children(func() {
					uiButton(btnSecondary, nil, "取消", false, func() {
						open.Set(false)
					}).AutoFocus()
					uiButton(variant, nil, action, false, func() {
						open.Set(false)
						if onConfirm != nil {
							onConfirm()
						}
					})
				})
			})
		})
	})
}

// panelLoading 渲染异步面板统一的加载中状态。
func panelLoading(label string) {
	panelLoadingSpinner(label, loading.Ring)
}

func panelLoadingSpinner(label string, spinner func(...loading.Options) ui.Element) {
	ui.Column().Style(
		s.Grow(1), s.Justify(s.Center), s.Align(s.Center), s.Gap(space2), s.Padding(space6),
	).Children(func() {
		spinner(loading.Options{Color: s.Palette.TextMuted})
		if label != "" {
			ui.Text(label).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
		}
	})
}

// panelError 渲染异步面板统一的错误状态，提供可选恢复按钮。
func panelError[T, D ui.StringValue](title T, detail D, retryLabel string, retry func()) {
	ui.Column().Style(
		s.Grow(1), s.Justify(s.Center), s.Align(s.Center), s.Gap(space2), s.Padding(space6),
	).Children(func() {
		ui.Text(title).Style(
			s.FontSize(bodySize), s.TextColor(s.Palette.Danger), s.TextAlign(s.Center),
		)
		ui.Show(func() bool { return evalString(detail) != "" }, func() {
			ui.Text(detail).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
			).Selectable()
		})
		if retry != nil && retryLabel != "" {
			uiButton(btnSecondary, rotateCCWIcon, retryLabel, false, retry)
		}
	})
}

// panelEmpty 渲染空状态：图标、标题、辅助说明与可选主动作。
func panelEmpty(glyph *ui.SVG, title, hint, actionLabel string, action func()) {
	var actions func()
	if action != nil && actionLabel != "" {
		actions = func() {
			uiButton(btnSecondary, nil, actionLabel, false, action)
		}
	}
	panelEmptyActions(glyph, title, hint, actions)
}

// panelEmptyActions 渲染空状态，并在说明下方水平排布一组操作按钮。
func panelEmptyActions(glyph *ui.SVG, title, hint string, actions func()) {
	ui.Column().Style(
		s.Grow(1), s.Justify(s.Center), s.Align(s.Center), s.Gap(space2), s.Padding(space6),
	).Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.FontSize(iconLG), s.TextColor(s.Palette.TextMuted))
		}
		ui.Text(title).Style(
			s.FontSize(bodySize), s.TextColor(s.Palette.Text), s.TextAlign(s.Center),
		)
		if hint != "" {
			ui.Text(hint).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
			)
		}
		if actions != nil {
			ui.Row().Style(
				s.Align(s.Center), s.Justify(s.Center), s.Wrap(true),
				s.Gap(space2), s.Margin(space1, 0, 0),
			).Children(actions)
		}
	})
}

// atlasFindBar 为检查器窄面板（Markdown、CSV、终端）提供紧凑的中文查找栏，避免宽按钮在小宽度下裁切。
func atlasFindBar(open *ui.Signal[bool], query *ui.Signal[string], matches func() int, current *ui.Signal[int]) {
	ui.Show(open, func() {
		count := ui.NewMemo(matches)
		ui.Watch(func() [2]int { return [2]int{count.Get(), current.Get()} }, func(ni, _ [2]int) {
			if n, i := ni[0], ni[1]; i >= n && i > 0 || i < 0 {
				current.Set(max(0, min(i, n-1)))
			}
		})
		step := func(delta int) {
			if n := count.Peek(); n > 0 {
				current.Set((current.Peek() + delta + n) % n)
			}
		}
		noMatches := func() bool { return count.Get() == 0 }
		ui.Row().Role(ui.RoleToolbar).Label("查找").Style(
			s.Align(s.Center), s.Gap(space1), s.NoShrink(true),
			s.Padding(space1+1, space2), s.Background(s.Palette.Surface),
			s.BorderColor(tokenBorderSubtle), s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Shortcut(ui.Cmd, ui.KeyG, func() { step(1) })
			ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyG, func() { step(-1) })
			ui.Shortcut(0, ui.KeyEscape, func() { open.Set(false) })
			in := ui.TextInput(query).Placeholder("查找…").OnSubmit(func() { step(1) })
			in.Label("查找").AutoFocus().Style(
				textFieldStyle, s.FontSize(captionSize), s.Padding(space1, space2),
				s.Grow(1), s.MinWidth(60), s.Shrink(1),
			)
			ui.Text(func() string {
				if query.Get() == "" {
					return ""
				}
				n := count.Get()
				if n == 0 {
					return "无匹配"
				}
				return fmt.Sprintf("%d/%d", current.Get()+1, n)
			}).Role(ui.RoleStatus).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoShrink(true), s.Padding(0, space1),
			)
			uiIconButton(arrowUpIcon, "上一处", controlHeightSM, false, noMatches, func() { step(-1) }).
				Tooltip("上一处 (⇧⌘G)").Style(s.NoShrink(true))
			uiIconButton(arrowDownIcon, "下一处", controlHeightSM, false, noMatches, func() { step(1) }).
				Tooltip("下一处 (⌘G)").Style(s.NoShrink(true))
			iconButton(closeIcon, "关闭", controlHeightSM, func() { open.Set(false) }).
				Tooltip("关闭 (Esc)").Style(s.NoShrink(true))
		})
	})
}

// evalBool 读取任意 ui.BoolValue 的当前值（可在绑定或 handler 中复用）。
func evalBool[V ui.BoolValue](v V) bool {
	switch x := any(v).(type) {
	case bool:
		return x
	case func() bool:
		return x()
	case *ui.Signal[bool]:
		return x.Get()
	case *ui.Memo[bool]:
		return x.Get()
	default:
		return false
	}
}

// evalString 读取任意 ui.StringValue 的当前值。
func evalString[V ui.StringValue](v V) string {
	switch x := any(v).(type) {
	case string:
		return x
	case func() string:
		return x()
	case *ui.Signal[string]:
		return x.Get()
	case *ui.Memo[string]:
		return x.Get()
	default:
		return ""
	}
}
