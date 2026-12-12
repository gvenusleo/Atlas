package gui

import (
	"cmp"
	"slices"
	"strings"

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
func modelThinkingPicker(
	c *ui.Context, t *ui.Theme, key, label, triggerText string, boxed, disabled bool,
	choices []modelChoice, selectedModel, selectedThinking string,
	onPick func(model, thinking string),
) {
	host := ui.Box(c.Key(key)).MinWidth(0).Shrink(1)
	open := ui.Local(host, "open", func() bool { return false })
	if disabled {
		*open = false
	}
	host.Children(func() {
		m := ui.MenuBase(c, open)
		styleSelectTrigger(c, t, m.Trigger, label, nil, triggerText, boxed, disabled)
		if disabled {
			return
		}
		m.Popup(func(panel ui.Element) {
			minW := float32(cascadeMenuMinWidth)
			if boxed {
				minW = min(max(m.Trigger.Bounds().W, cascadeMenuMinWidth), cascadeMenuMaxWidth)
			}
			popupPanel(panel, t).Margin(space1, 0, 0, 0).
				MinWidth(minW).MaxWidth(cascadeMenuMaxWidth).MaxHeight(dropdownMaxHeight)
			renderModelMenuItems(c, t, m, choices, selectedModel, selectedThinking, onPick)
		})
	})
}

func renderModelMenuItems(
	c *ui.Context, t *ui.Theme, m ui.MenuParts, choices []modelChoice,
	selectedModel, selectedThinking string, onPick func(model, thinking string),
) {
	providers := modelMenuProviders(choices)
	hasAuto := len(choices) > 0 && choices[0].value == ""
	start := 0
	if len(providers) <= 1 {
		modelMenuHeader(c, t, "模型")
		for i, ch := range choices {
			if i == 1 && hasAuto {
				ui.Divider(c.Key("default-sep")).Margin(space1, space2)
			}
			modelMenuChoice(c, t, m, ch, ch.value == selectedModel, selectedThinking, onPick)
		}
		return
	}
	if hasAuto {
		modelMenuChoice(c, t, m, choices[0], selectedModel == "", selectedThinking, onPick)
		ui.Divider(c.Key("default-sep")).Margin(space1, space2)
		start = 1
	}
	for i, prov := range providers {
		if i > 0 {
			ui.Divider(c.Key("prov-sep-"+prov)).Margin(space1, space2)
		}
		modelMenuHeader(c, t, prov)
		for _, ch := range choices[start:] {
			if modelProvider(ch.value) == prov {
				modelMenuChoice(c, t, m, ch, ch.value == selectedModel, selectedThinking, onPick)
			}
		}
	}
	otherStarted := false
	for _, ch := range choices[start:] {
		if modelProvider(ch.value) != "" {
			continue
		}
		if !otherStarted {
			ui.Divider(c.Key("other-sep")).Margin(space1, space2)
			otherStarted = true
		}
		modelMenuChoice(c, t, m, ch, ch.value == selectedModel, selectedThinking, onPick)
	}
}

func modelMenuHeader(c *ui.Context, t *ui.Theme, title string) {
	ui.Text(c, title).FontSize(captionSize).TextColor(t.TextMuted).Padding(space1, space2)
}

func modelMenuChoice(
	c *ui.Context, t *ui.Theme, m ui.MenuParts, ch modelChoice,
	isSelected bool, selectedThinking string, onPick func(model, thinking string),
) {
	c.Key(ch.value)
	if len(ch.thinking) == 0 {
		row := popupItem(m.RadioItem(isSelected), t).AlignItems(ui.Center).
			Gap(space2).Label(ch.label)
		if row.Clicked() && onPick != nil {
			onPick(ch.value, "")
		}
		row.Children(func() {
			menuChoiceText(c, t, ch.label, isSelected)
			menuCheckSlot(c, t, isSelected)
		})
		return
	}
	row := popupItem(m.SubmenuItem(), t).AlignItems(ui.Center).Gap(space2).Label(ch.label)
	currentThinking := ""
	if isSelected {
		if i := slices.IndexFunc(ch.thinking, func(th thinkingChoice) bool {
			return th.value == selectedThinking
		}); i >= 0 && ch.thinking[i].value != "" {
			currentThinking = ch.thinking[i].label
		}
	}
	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1 + 2).Children(func() {
			txt := ui.Text(c, ch.label).FontSize(uiSize).SingleLine().MinWidth(0).Shrink(1)
			if isSelected {
				txt.TextColor(accentFg(t))
			}
			if currentThinking != "" {
				ui.Text(c, currentThinking).FontSize(captionSize).TextColor(t.TextMuted).
					SingleLine().Shrink(0)
			}
		})
		ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
	})
	m.Submenu(row, func(sub ui.Element) {
		// 抵消父面板单侧 padding(space1) 与 1px 边框，使左右展开时面板外缘间均留出 space1 缝隙。
		submenuPanel(sub, t).Margin(0, 0, 0, space2+1).MinWidth(cascadeSubmenuMinWidth).
			MaxHeight(dropdownMaxHeight)
		modelMenuHeader(c, t, "思考深度")
		for _, th := range ch.thinking {
			c.Key(th.value)
			checked := isSelected && th.value == selectedThinking
			subRow := popupItem(m.RadioItem(checked), t).AlignItems(ui.Center).
				Gap(space2).Label(th.label)
			if subRow.Clicked() && onPick != nil {
				onPick(ch.value, th.value)
			}
			subRow.Children(func() {
				menuChoiceText(c, t, th.label, checked)
				menuCheckSlot(c, t, checked)
			})
		}
	})
}

func menuChoiceText(c *ui.Context, t *ui.Theme, text string, active bool) {
	txt := ui.Text(c, text).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
	if active {
		txt.TextColor(accentFg(t))
	}
}

func menuCheckSlot(c *ui.Context, t *ui.Theme, checked bool) {
	if checked {
		ui.Icon(c, checkIcon).FontSize(iconSM).TextColor(accentFg(t)).Shrink(0)
		return
	}
	ui.Box(c).Size(iconSM, iconSM).Shrink(0)
}
