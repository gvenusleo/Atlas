package gui

import (
	"strings"

	"github.com/egoist/mygo/plugins/loading"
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

// uiButton 构建内置 Default/Hover/Pressed/FocusVisible/Disabled 五态的标准按钮。
func uiButton(
	c *ui.Context, t *ui.Theme, variant btnVariant, glyph *ui.SVG, label string,
	disabled bool, click func(),
) ui.Element {
	btn := ui.ButtonBase(c).AlignItems(ui.Center).Justify(ui.Center).Gap(space2).
		Height(controlHeightMD).Padding(0, space3).Radius(radiusSM).Label(label).
		Disabled(disabled)
	textColor := styleButton(btn, t, variant, disabled)
	if disabled {
		btn.Opacity(disabledAlpha)
	} else {
		btn.OnClick(click)
	}
	btn.Children(func() {
		if glyph != nil {
			ui.Icon(c, glyph).FontSize(iconSM).TextColor(textColor).Shrink(0)
		}
		ui.Text(c, label).FontSize(uiSize).TextColor(textColor).SingleLine()
	})
	return btn
}

func styleButton(btn ui.Element, t *ui.Theme, variant btnVariant, disabled bool) ui.Color {
	hovered := !disabled && btn.Hovered()
	pressed := !disabled && btn.Pressed()
	switch variant {
	case btnPrimary:
		switch {
		case pressed:
			btn.Background(t.AccentPressed)
		case hovered:
			btn.Background(t.AccentHover)
		default:
			btn.Background(t.Accent)
		}
		return t.AccentText
	case btnDanger:
		black := maskOpaqueColor()
		switch {
		case pressed:
			btn.Background(t.Danger.Mix(black, 0.2))
		case hovered:
			btn.Background(t.Danger.Mix(black, 0.1))
		default:
			btn.Background(t.Danger)
		}
		return onMediaOverlayFg()
	case btnDangerGhost:
		switch {
		case pressed:
			btn.Background(fillDangerHover(t))
		case hovered:
			btn.Background(fillDangerSubtle(t))
		}
		return t.Danger
	case btnSecondary:
		btn.Border(1, borderDefault(t))
		switch {
		case pressed:
			btn.Background(fillPressed(t))
		case hovered:
			btn.Background(fillHover(t))
		default:
			btn.Background(fillSubtle(t))
		}
		return t.Text
	default:
		switch {
		case pressed:
			btn.Background(fillPressed(t))
		case hovered:
			btn.Background(fillHover(t))
		}
		return t.Text
	}
}

// quietButton 为工具栏与页签提供 Ghost 按钮基础样式，内置 Hover/Pressed/Disabled 态。
func quietButton(c *ui.Context, t *ui.Theme, label string, click func()) ui.Element {
	btn := ui.ButtonBase(c).Radius(radiusSM).Justify(ui.Center).AlignItems(ui.Center).
		Label(label)
	switch {
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(click)
	return btn
}

// iconButton 构建方形纯图标按钮，图标尺寸取固定 Token，禁用态不响应悬停并降低不透明度。
func iconButton(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, label string, size float32, click func(),
) ui.Element {
	return uiIconButton(c, t, glyph, label, size, false, false, click)
}

func uiIconButton(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, label string, size float32,
	active, disabled bool, click func(),
) ui.Element {
	btn := ui.ButtonBase(c).Size(size, size).Radius(radiusSM).Justify(ui.Center).
		AlignItems(ui.Center).Label(label).Tooltip(label).Disabled(disabled)
	iconColor := t.TextMuted
	if disabled {
		btn.Opacity(disabledAlpha)
	} else {
		switch {
		case active && btn.Hovered():
			btn.Background(fillActiveHover(t))
			iconColor = accentFg(t)
		case active:
			btn.Background(fillActive(t))
			iconColor = accentFg(t)
		case btn.Pressed():
			btn.Background(fillPressed(t))
		case btn.Hovered():
			btn.Background(fillHover(t))
		}
		btn.OnClick(click)
	}
	glyphSize := float32(iconMD)
	if size < controlHeightSM {
		glyphSize = iconSM
	}
	btn.Children(func() { ui.Icon(c, glyph).FontSize(glyphSize).TextColor(iconColor) })
	return btn
}

// textButton 构建紧凑文字按钮，用于工具栏与折叠展开控制。
func textButton(c *ui.Context, t *ui.Theme, label, tip string, click func()) ui.Element {
	return uiTextButton(c, t, label, tip, false, click)
}

func uiTextButton(
	c *ui.Context, t *ui.Theme, label, tip string, disabled bool, click func(),
) ui.Element {
	btn := ui.ButtonBase(c).Height(controlHeightSM).Padding(0, space2).Radius(radiusSM).
		Justify(ui.Center).AlignItems(ui.Center).Label(label).Tooltip(tip).Disabled(disabled)
	if disabled {
		btn.Opacity(disabledAlpha)
	} else {
		switch {
		case btn.Pressed():
			btn.Background(fillPressed(t))
		case btn.Hovered():
			btn.Background(fillHover(t))
		}
		btn.OnClick(click)
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
	})
	return btn
}

// uiTextField 构建单行输入框，统一边框、聚焦态与错误态。
func uiTextField(
	c *ui.Context, t *ui.Theme, key string, value *string, hint string, hasErr bool,
) ui.Element {
	input := ui.TextInputBase(c.Key(key), value).Padding(space1+1, space2).
		Radius(radiusSM).FocusRing(false).Placeholder(hint)
	border := borderDefault(t)
	switch {
	case hasErr:
		border = t.Danger
	case input.Focused():
		border = borderFocus(t)
	}
	return input.Border(1, border)
}

// uiTextArea 构建多行输入框，统一边框、聚焦态与错误态。
func uiTextArea(
	c *ui.Context, t *ui.Theme, key string, value *string, hint string, hasErr bool,
) ui.Element {
	input := ui.TextAreaBase(c.Key(key), value).Padding(space2, space3).
		Radius(radiusSM).FocusRing(false).Placeholder(hint)
	border := borderDefault(t)
	switch {
	case hasErr:
		border = t.Danger
	case input.Focused():
		border = borderFocus(t)
	}
	return input.Border(1, border)
}

// uiFormRow 构建左定宽标签列、右控件列的单行表单项。
func uiFormRow(c *ui.Context, label string, control func()) {
	ui.Row(c).MinHeight(formRowMinHeight).AlignItems(ui.Center).Gap(space3).Children(func() {
		ui.Text(c, label).FontSize(uiSize).Width(formLabelWidth).Shrink(0)
		control()
	})
}

// uiFormRowTop 构建左定宽顶部对齐标签列、右多行控件列的表单项，保持表单内对齐方式一致。
func uiFormRowTop(c *ui.Context, label string, control func()) {
	ui.Row(c).MinHeight(formRowMinHeight).AlignItems(ui.Start).Gap(space3).Children(func() {
		ui.Text(c, label).FontSize(uiSize).Width(formLabelWidth).Padding(space1, 0, 0).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(space1).Children(control)
	})
}

// uiFormBlock 构建顶部标签配全宽多行输入区的表单项。
func uiFormBlock(c *ui.Context, label string, control func()) {
	ui.Column(c).Gap(space1).Children(func() {
		ui.Text(c, label).FontSize(uiSize)
		control()
	})
}

type selectSearchState struct {
	open   bool
	query  string
	lastQ  string
	nav    listNav
	scroll ui.ScrollState
}

// fieldSelect 构建表单内带边框的选择器；选项超过阈值时自动附带搜索过滤。
func fieldSelect[T comparable](
	c *ui.Context, t *ui.Theme, key, label string, value *T, options []T,
	name func(T) string, disabled bool, onChange func(),
) {
	if len(options) > selectSearchThreshold {
		searchableSelect(c, t, key, label, nil, true, value, options, name, nil, disabled, onChange)
		return
	}
	sel := ui.SelectBase(c.Key(key), value)
	styleSelectTrigger(c, t, sel.Trigger, label, nil, name(*value), true, disabled).
		OnChange(onChange)
	dropdownOptions(c, t, sel, value, options, name, nil)
}

func styleSelectTrigger(
	c *ui.Context, t *ui.Theme, trigger ui.Element, label string, glyph *ui.SVG,
	text string, boxed, disabled bool,
) ui.Element {
	height, fontSize, padX, gap := float32(controlHeightSM), float32(captionSize),
		float32(space2), float32(space1)
	if boxed {
		height, fontSize, padX, gap = controlHeightMD, uiSize, space3, space2
		trigger.Border(1, borderDefault(t)).Background(fillSubtle(t)).
			MaxWidth(selectTriggerMaxWidth)
	}
	trigger.Justify(ui.Start).AlignItems(ui.Center).Gap(gap).Height(height).
		Padding(0, padX).Radius(radiusSM).MinWidth(0).Shrink(1).
		Label(label).Tooltip(text).Disabled(disabled).DimDisabled(false)
	if disabled {
		trigger.Opacity(disabledAlpha)
	} else {
		switch {
		case trigger.Pressed():
			trigger.Background(fillPressed(t))
		case trigger.Hovered():
			trigger.Background(fillHover(t))
		}
	}
	trigger.Children(func() {
		if glyph != nil {
			ui.Icon(c, glyph).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		}
		color := t.TextMuted
		if boxed {
			color = t.Text
		}
		ui.Text(c, text).FontSize(fontSize).TextColor(color).SingleLine().MinWidth(0).Shrink(1)
		if boxed {
			ui.Icon(c, chevronDownIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		}
	})
	return trigger
}

func searchableSelect[T comparable](
	c *ui.Context, t *ui.Theme, key, label string, glyph *ui.SVG, boxed bool,
	value *T, options []T, name func(T) string, separate func(T, T) bool,
	disabled bool, onChange func(),
) {
	btn := ui.ButtonBase(c.Key(key))
	st := ui.Local(btn, "select-search", func() selectSearchState {
		return selectSearchState{nav: listNav{pointer: noPointer}}
	})
	styleSelectTrigger(c, t, btn, label, glyph, name(*value), boxed, disabled)
	if !disabled {
		btn.OnClick(func() {
			st.open = !st.open
			if st.open {
				st.query, st.lastQ = "", ""
				st.nav = listNav{pointer: noPointer}
			}
		})
	}
	if !st.open || disabled {
		return
	}
	searchableSelectPopover(c, t, btn, st, value, options, name, separate, onChange)
}

func searchableSelectPopover[T comparable](
	c *ui.Context, t *ui.Theme, anchor ui.Element, st *selectSearchState,
	value *T, options []T, name func(T) string, separate func(T, T) bool, onChange func(),
) {
	ui.PopoverBase(c.Key("select-popover"), anchor, &st.open, func(panel ui.Element) {
		popupPanel(panel, t).MinWidth(max(anchor.Bounds().W, 240)).MaxWidth(340).
			Margin(space1, 0, space1, 0)
		if st.query != st.lastQ {
			st.nav.index, st.lastQ = 0, st.query
		}
		filtered := filterSelectOptions(options, st.query, name)
		pick := func(opt T) {
			st.open = false
			if *value != opt {
				*value = opt
				if onChange != nil {
					onChange()
				}
			}
		}
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(space1, space2).Children(func() {
			ui.Icon(c, searchIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
			ui.TextInputBase(c.Key("search"), &st.query).AutoFocus().Grow(1).MinWidth(0).
				Placeholder("搜索…").OnTextKey(func(k ui.TextKey) bool {
				return handleSearchSelectKey(k, st, filtered, pick)
			})
		})
		ui.Divider(c).Margin(space1, space1)
		renderSearchableOptions(c, t, st, filtered, *value, name, separate, pick)
	})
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
	k ui.TextKey, st *selectSearchState, filtered []T, pick func(T),
) bool {
	if k.Mods == 0 && k.Key == ui.KeyEscape {
		st.open = false
		return true
	}
	n := len(filtered)
	if n == 0 {
		return false
	}
	i := st.nav.row(n)
	switch {
	case k.Mods == 0 && k.Key == ui.KeyUp, k.Mods == ui.Ctrl && k.Key == ui.KeyP:
		st.nav.index, st.nav.moved = (i+n-1)%n, true
	case k.Mods == 0 && k.Key == ui.KeyDown, k.Mods == ui.Ctrl && k.Key == ui.KeyN:
		st.nav.index, st.nav.moved = (i+1)%n, true
	case k.Mods == 0 && k.Key == ui.KeyEnter:
		pick(filtered[i])
	default:
		return false
	}
	return true
}

func renderSearchableOptions[T comparable](
	c *ui.Context, t *ui.Theme, st *selectSearchState, filtered []T,
	current T, name func(T) string, separate func(T, T) bool, pick func(T),
) {
	if len(filtered) == 0 {
		ui.Text(c, "没有匹配项").FontSize(captionSize).TextColor(t.TextMuted).
			Padding(space3).TextAlign(ui.Center)
		return
	}
	sel := st.nav.row(len(filtered))
	ui.Scroll(c).TrackScroll(&st.scroll).MaxHeight(dropdownMaxHeight).Children(func() {
		for i, opt := range filtered {
			if separate != nil && i > 0 && separate(filtered[i-1], opt) {
				ui.Divider(c.Key(struct{ next T }{opt})).Margin(space1, space2)
			}
			row := popupItem(ui.ButtonBase(c.Key(opt)), t).Justify(ui.Start).
				AlignItems(ui.Center).Gap(space2).Label(name(opt)).KeepFocus()
			if x, y, over := row.PointerPosition(); over {
				b := row.Bounds()
				st.nav.pointerTo([2]float32{b.X + x, b.Y + y}, i)
			}
			if i == sel {
				row.Background(fillHover(t))
				if st.nav.moved {
					row.ScrollIntoView()
				}
			}
			row.OnClick(func() { pick(opt) })
			row.Children(func() {
				checked := opt == current
				txt := ui.Text(c, name(opt)).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
				if checked {
					txt.TextColor(accentFg(t))
				}
				menuCheckSlot(c, t, checked)
			})
		}
	})
	st.nav.moved = false
}

// dropdownOptions 画标准下拉选项列表，当前项用强调色。
func dropdownOptions[T comparable](
	c *ui.Context, t *ui.Theme, sel ui.SelectParts[T], value *T, options []T, name func(T) string,
	separate func(T, T) bool,
) {
	sel.Popup(func(panel ui.Element) {
		popupPanel(panel, t).Margin(space1, 0, space1, 0).Children(func() {
			ui.Scroll(c).MaxHeight(dropdownMaxHeight).Children(func() {
				for i, option := range options {
					if separate != nil && i > 0 && separate(options[i-1], option) {
						ui.Divider(c.Key(option)).Margin(space1, space2)
					}
					item := popupItem(sel.Item(option), t)
					item.Children(func() {
						text := ui.Text(c, name(option)).FontSize(uiSize).SingleLine()
						if option == *value {
							text.TextColor(accentFg(t))
						}
					})
				}
			})
		})
	})
}

// popupItem 统一弹出列表与补全行内边距、圆角与高亮态。
func popupItem(item ui.Element, t *ui.Theme) ui.Element {
	item.Padding(space1+2, space2+2).Radius(radiusSM)
	if item.Highlighted() {
		item.Background(fillHover(t))
	}
	return item
}

// confirmDialog 统一破坏性或重要操作确认框：安全项「取消」默认聚焦，危险操作使用实心危险色。
func confirmDialog(
	c *ui.Context, key string, open *bool, title, message, action string, danger bool,
) bool {
	if !*open {
		return false
	}
	t := c.Theme()
	width, _ := c.Size()
	confirmed := false
	modalAlert(c, key, func(backdrop, panel ui.Element) {
		if backdrop.OverlayShortcut(0, ui.KeyEscape) && action != "" {
			*open = false
		}
		panel.Label(title).Description(message).
			Width(min(t.Space(100), width-t.Space(10))).
			Padding(space5).Gap(space3).Children(func() {
			ui.Text(c, title).FontSize(headingSize).Bold().Shrink(0)
			if message != "" {
				ui.Scroll(c).MinHeight(0).Shrink(1).Children(func() {
					ui.Text(c, message).FontSize(uiSize).TextColor(t.TextMuted).Shrink(0)
				})
			}
			if action == "" {
				return
			}
			variant := btnPrimary
			if danger {
				variant = btnDanger
			}
			ui.Row(c).Wrap().Gap(space2).Justify(ui.End).Shrink(0).Children(func() {
				if uiButton(c, t, btnSecondary, nil, "取消", false, nil).
					AutoFocus().Clicked() {
					*open = false
				}
				if uiButton(c, t, variant, nil, action, false, nil).Clicked() {
					confirmed = true
					*open = false
				}
			})
		})
	})
	return confirmed
}

// panelLoading 渲染异步面板统一的加载中状态。
func panelLoading(c *ui.Context, t *ui.Theme, label string) {
	panelLoadingSpinner(c, t, label, loading.Ring)
}

func panelLoadingSpinner(
	c *ui.Context, t *ui.Theme, label string,
	spinner func(*ui.Context, ...loading.Options) ui.Element,
) {
	ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(space2).Padding(space6).
		Children(func() {
			spinner(c, loading.Options{Color: t.TextMuted})
			if label != "" {
				ui.Text(c, label).FontSize(captionSize).TextColor(t.TextMuted)
			}
		})
}

// panelError 渲染异步面板统一的错误状态，提供可选恢复按钮。
func panelError(
	c *ui.Context, t *ui.Theme, title, detail, retryLabel string, retry func(),
) {
	ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(space2).Padding(space6).
		Children(func() {
			ui.Text(c, title).FontSize(bodySize).TextColor(t.Danger).TextAlign(ui.Center)
			if detail != "" {
				ui.Text(c, detail).FontSize(captionSize).TextColor(t.TextMuted).
					TextAlign(ui.Center).Selectable()
			}
			if retry != nil && retryLabel != "" {
				uiButton(c, t, btnSecondary, rotateCCWIcon, retryLabel, false, retry)
			}
		})
}

// panelEmpty 渲染空状态：图标、标题、辅助说明与可选主动作。
func panelEmpty(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, title, hint, actionLabel string, action func(),
) {
	var actions func()
	if action != nil && actionLabel != "" {
		actions = func() {
			uiButton(c, t, btnSecondary, nil, actionLabel, false, action)
		}
	}
	panelEmptyActions(c, t, glyph, title, hint, actions)
}

// panelEmptyActions 渲染空状态，并在说明下方水平排布一组操作按钮。
func panelEmptyActions(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, title, hint string, actions func(),
) {
	ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(space2).Padding(space6).
		Children(func() {
			if glyph != nil {
				ui.Icon(c, glyph).FontSize(iconLG).TextColor(t.TextMuted)
			}
			ui.Text(c, title).FontSize(bodySize).TextColor(t.Text).TextAlign(ui.Center)
			if hint != "" {
				ui.Text(c, hint).FontSize(captionSize).TextColor(t.TextMuted).TextAlign(ui.Center)
			}
			if actions != nil {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Wrap().Gap(space2).
					Margin(space1, 0, 0).Children(actions)
			}
		})
}
