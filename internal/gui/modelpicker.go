package gui

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	cascadeMenuMinWidth    = 220
	cascadeMenuMaxWidth    = 340
	cascadeSubmenuMinWidth = 148
)

type thinkingChoice struct {
	value string
	label string
}

type modelChoice struct {
	value    string
	label    string
	thinking []thinkingChoice
}

// thinkingDisplayName 统一将思考深度枚举值格式化为规范大小写文案。
func thinkingDisplayName(v string) string {
	switch v {
	case "":
		return ""
	case "xhigh":
		return "XHigh"
	default:
		return strings.ToUpper(v[:1]) + v[1:]
	}
}

func configModelThinking(m config.Model) []thinkingChoice {
	var out []thinkingChoice
	add := func(value string) {
		if slices.ContainsFunc(out, func(c thinkingChoice) bool { return c.value == value }) {
			return
		}
		out = append(out, thinkingChoice{value: value, label: thinkingDisplayName(value)})
	}
	for _, opt := range m.ReasoningOptions {
		switch opt.Type {
		case config.ReasoningTypeEffort:
			for _, value := range opt.Values {
				if value != "" && value != "on" {
					add(value)
				}
			}
		case config.ReasoningTypeToggle:
			add("on")
			add("off")
		}
	}
	return out
}

func protocolModelThinking(values []protocol.ConfigValue) []thinkingChoice {
	if len(values) == 0 {
		return nil
	}
	out := make([]thinkingChoice, len(values))
	for i, v := range values {
		out[i] = thinkingChoice{
			value: v.Value, label: cmp.Or(v.Name, thinkingDisplayName(v.Value)),
		}
	}
	return out
}

func modelProvider(ref string) string {
	provider, id, ok := strings.Cut(ref, "/")
	if !ok || provider == "" || id == "" {
		return ""
	}
	return provider
}

func summarizeModelChoice(
	choices []modelChoice, modelRef, fallbackLabel, thinking string,
) string {
	label := cmp.Or(modelRef, fallbackLabel)
	if i := slices.IndexFunc(choices, func(c modelChoice) bool {
		return c.value == modelRef
	}); i >= 0 {
		ch := choices[i]
		label = ch.label
		if prov := modelProvider(ch.value); prov != "" && slices.ContainsFunc(choices,
			func(other modelChoice) bool {
				return other.value != "" && other.value != ch.value && other.label == ch.label
			}) {
			label += " (" + prov + ")"
		}
		if thinking != "" {
			if j := slices.IndexFunc(ch.thinking, func(t thinkingChoice) bool {
				return t.value == thinking
			}); j >= 0 && ch.thinking[j].label != "" {
				return label + " " + ch.thinking[j].label
			}
			return label + " " + thinkingDisplayName(thinking)
		}
		return label
	}
	if thinking != "" {
		return label + " " + thinkingDisplayName(thinking)
	}
	return label
}

func modelMenuProviders(choices []modelChoice) []string {
	var providers []string
	for _, ch := range choices {
		if ch.value == "" {
			continue
		}
		if prov := modelProvider(ch.value); prov != "" && !slices.Contains(providers, prov) {
			providers = append(providers, prov)
		}
	}
	slices.Sort(providers)
	return providers
}

// modelThinkingPicker 构建模型与思考深度合并的两级级联选择器，供底栏与表单复用。
func modelThinkingPicker[L, V ui.StringValue, D ui.BoolValue](
	key string, label L, triggerText V, boxed bool, disabled D,
	choices func() []modelChoice, selectedModel, selectedThinking func() string,
	onPick func(model, thinking string),
) {
	open := ui.NewSignal(false)
	if _, isConst := any(disabled).(bool); !isConst {
		ui.Watch(func() bool { return evalBool(disabled) }, func(off, _ bool) {
			if off {
				open.Set(false)
			}
		})
	}
	ui.Box().Key(key).Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
		m := ui.MenuBase(open)
		styleSelectTrigger(m.Trigger, label, nil, triggerText, boxed, disabled)
		trigSize := m.Trigger.Size()
		m.Popup(func(panel ui.Element) {
			popupPanel(panel).Style(
				s.MinWidth(func() s.Length {
					if !boxed {
						return s.Px(cascadeMenuMinWidth)
					}
					return s.Px(min(max(trigSize.Get().Width, cascadeMenuMinWidth), cascadeMenuMaxWidth))
				}),
				s.MaxWidth(cascadeMenuMaxWidth),
			)
			ui.ScrollView().Style(s.MaxHeight(dropdownMaxHeight)).Children(func() {
				renderModelMenuItems(m, choices(), selectedModel(), selectedThinking(), onPick)
			})
		})
	})
}

func renderModelMenuItems(
	m *ui.MenuParts, choices []modelChoice,
	selectedModel, selectedThinking string, onPick func(model, thinking string),
) {
	providers := modelMenuProviders(choices)
	hasAuto := len(choices) > 0 && choices[0].value == ""
	start := 0
	if len(providers) <= 1 {
		modelMenuHeader("模型")
		for i, ch := range choices {
			if i == 1 && hasAuto {
				ui.Divider().Style(s.Margin(space1, space2))
			}
			modelMenuChoice(m, ch, ch.value == selectedModel, selectedThinking, onPick)
		}
		return
	}
	if hasAuto {
		modelMenuChoice(m, choices[0], selectedModel == "", selectedThinking, onPick)
		ui.Divider().Style(s.Margin(space1, space2))
		start = 1
	}
	for i, prov := range providers {
		if i > 0 {
			ui.Divider().Style(s.Margin(space1, space2))
		}
		modelMenuHeader(prov)
		for _, ch := range choices[start:] {
			if modelProvider(ch.value) == prov {
				modelMenuChoice(m, ch, ch.value == selectedModel, selectedThinking, onPick)
			}
		}
	}
	otherStarted := false
	for _, ch := range choices[start:] {
		if modelProvider(ch.value) != "" {
			continue
		}
		if !otherStarted {
			ui.Divider().Style(s.Margin(space1, space2))
			otherStarted = true
		}
		modelMenuChoice(m, ch, ch.value == selectedModel, selectedThinking, onPick)
	}
}

func modelMenuHeader(title string) {
	ui.Text(title).Style(
		s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.Padding(space1, space2),
	)
}

func modelMenuChoice(
	m *ui.MenuParts, ch modelChoice,
	isSelected bool, selectedThinking string, onPick func(model, thinking string),
) {
	if len(ch.thinking) == 0 {
		row := popupItem(m.Item()).Key(ch.value).Role(ui.RoleMenuItemRadio).
			Style(s.Align(s.Center), s.Gap(space2)).Label(ch.label).Checked(isSelected)
		if onPick != nil {
			row.OnClick(func() { onPick(ch.value, "") })
		}
		row.Children(func() {
			menuChoiceText(ch.label, isSelected)
			menuCheckSlot(isSelected)
		})
		return
	}
	sub := m.Submenu()
	row := popupItem(sub.Trigger).Key(ch.value).
		Style(s.Align(s.Center), s.Gap(space2)).Label(ch.label)
	currentThinking := ""
	if isSelected {
		if i := slices.IndexFunc(ch.thinking, func(th thinkingChoice) bool {
			return th.value == selectedThinking
		}); i >= 0 && ch.thinking[i].value != "" {
			currentThinking = ch.thinking[i].label
		}
	}
	row.Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1+2),
		).Children(func() {
			txt := ui.Text(ch.label).Style(
				s.FontSize(uiSize), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			)
			if isSelected {
				txt.Style(accentFgAttr())
			}
			if currentThinking != "" {
				ui.Text(currentThinking).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoShrink(true),
				)
			}
		})
		ui.Icon(chevronIcon).Style(
			s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
	})
	sub.Popup(func(panel ui.Element) {
		submenuPanel(panel).Style(s.MinWidth(cascadeSubmenuMinWidth))
		ui.ScrollView().Style(s.MaxHeight(dropdownMaxHeight)).Children(func() {
			modelMenuHeader("思考深度")
			for _, th := range ch.thinking {
				checked := isSelected && th.value == selectedThinking
				subRow := popupItem(sub.Item()).Key(th.value).Role(ui.RoleMenuItemRadio).
					Style(s.Align(s.Center), s.Gap(space2)).Label(th.label).Checked(checked)
				if onPick != nil {
					subRow.OnClick(func() { onPick(ch.value, th.value) })
				}
				subRow.Children(func() {
					menuChoiceText(th.label, checked)
					menuCheckSlot(checked)
				})
			}
		})
	}, ui.Placement{Side: ui.SideRight, Offset: space2 + 1})
}

func menuChoiceText[A ui.BoolValue](text string, active A) {
	c := ui.Current()
	ui.Text(text).Style(
		s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		s.Dynamic(func() s.Attr {
			if evalBool(active) {
				return s.TextColor(accentFg(c.Theme()))
			}
			return s.Attr{}
		}),
	)
}

func menuCheckSlot[C ui.BoolValue](checked C) {
	ui.Show(checked, func() {
		ui.Icon(checkIcon).Style(s.FontSize(iconSM), accentFgAttr(), s.NoShrink(true))
	}, func() {
		ui.Box().Style(s.Width(iconSM), s.Height(iconSM), s.NoShrink(true))
	})
}
