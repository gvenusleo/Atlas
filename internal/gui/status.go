package gui

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	narrowConfigCutoff = 540 // 对话区窄于此宽度时减少内联动态配置项数量
	configMenuMinW     = 180
	configMenuMaxW     = 300
)

// statusRow 是输入框下方的一行：左端是工作目录与分支胶囊，右端放 Agent 选择器（新建页条件出现）、
// 配置项选择器与上下文占用环。
func (a *App) statusRow(c *ui.Context, t *ui.Theme, ch *chat) {
	ui.Row(c).AlignItems(ui.Center).Gap(space1).Padding(0, space1+2).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1).Children(func() {
			a.folder(c, t, ch)
			a.drawBranchPicker(c, t, ch)
		})
		a.agentPicker(c, t, ch)
		a.configPickers(c, t, ch)
		a.contextRing(c, t, ch)
	})
}

func (a *App) agentPicker(c *ui.Context, t *ui.Theme, ch *chat) {
	if !ch.fresh() || !a.hasExternalAgents() {
		return
	}
	host := ui.Box(c.Key("agent-picker")).MinWidth(0).Shrink(1)
	open := ui.Local(host, "open", func() bool { return false })
	disabled := ch.choosing || ch.refreshingOptions != 0
	if disabled {
		*open = false
	}
	name := cmp.Or(ch.agentName, a.agentDisplayName(ch.agentID))
	host.Children(func() {
		m := ui.MenuBase(c, open)
		styleSelectTrigger(c, t, m.Trigger, "选择 Agent", plugIcon, name, false, disabled)
		if disabled {
			return
		}
		m.Popup(func(panel ui.Element) {
			popupPanel(panel, t).Margin(space1, 0, 0, 0).
				MinWidth(sidebarMin).MaxWidth(agentPopoverW)
			a.renderAgentMenuItems(c, t, m, open, ch)
		})
	})
}

func (a *App) renderAgentMenuItems(
	c *ui.Context, t *ui.Theme, m ui.MenuParts, open *bool, ch *chat,
) {
	for i, ag := range a.agents {
		if i == 1 {
			ui.Divider(c.Key("ext-agent-sep")).Margin(space1, space2)
		}
		id, label := ag.ID, ag.Name
		if ag.Kind == protocol.AgentBuiltin {
			label = "Atlas（内置）"
		}
		c.Key("ag-" + cmp.Or(id, "builtin"))
		item := popupItem(m.Item(), t).AlignItems(ui.Center).Gap(space2).Label(label)
		item.OnClick(func() {
			*open = false
			a.setAgent(ch, id)
		})
		item.Children(func() {
			ui.Text(c, label).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
			if ag.Status == protocol.AgentDisconnected || ag.Status == protocol.AgentError {
				ui.Row(c).Size(statusDotSize, statusDotSize).Radius(radiusXS).Background(t.Danger)
			}
			if id == ch.agentID {
				ui.Icon(c, checkIcon).FontSize(iconSM).TextColor(accentFg(t))
			}
		})
	}
	ui.Divider(c.Key("manage-agent-sep")).Margin(space1, space2)
	c.Key("manage-agents")
	manage := popupItem(m.Item(), t).AlignItems(ui.Center).Gap(space2).Label("管理外部 Agent…")
	manage.OnClick(func() {
		*open = false
		a.openAgentSettings()
	})
	manage.Children(func() {
		ui.Icon(c, settingsIcon).FontSize(iconSM).TextColor(t.TextMuted)
		ui.Text(c, "管理外部 Agent…").FontSize(uiSize).TextColor(t.TextMuted).SingleLine()
	})
}

func (a *App) configPickers(c *ui.Context, t *ui.Theme, ch *chat) {
	if ch.starting && ch.agentID != "" && len(ch.options) == 0 {
		ui.Row(c.Key("agent-connecting")).AlignItems(ui.Center).Gap(space1).
			Padding(0, space2).Children(func() {
			loading.Ring(c, loading.Options{Size: iconXS, Color: t.TextMuted})
			ui.Text(c, "连接中…").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		})
		return
	}
	if ch.agentID == "" {
		a.modelPicker(c, t, ch)
		return
	}
	ordered := orderedConfigOptions(ch.options)
	if len(ordered) == 0 {
		if ch.canConnect() {
			uiTextButton(c.Key("agent-connect"), t, "连接", "连接外部 Agent 以加载模型与配置项",
				a.worktreeBlocked(ch.cwd), func() { a.restartNow(ch) })
		}
		return
	}
	maxInline := 3
	if w := a.mainBox.Bounds(c).W; w > 0 && w < narrowConfigCutoff {
		maxInline = 2
	}
	inline := ordered
	var overflow []protocol.ConfigOption
	if len(ordered) > maxInline {
		inline, overflow = ordered[:maxInline], ordered[maxInline:]
	}
	for _, opt := range inline {
		a.drawDynamicConfigOption(c, t, ch, opt)
	}
	if len(overflow) > 0 {
		a.drawOverflowConfigMenu(c, t, ch, overflow)
	}
}

func orderedConfigOptions(opts []protocol.ConfigOption) []protocol.ConfigOption {
	var out []protocol.ConfigOption
	for _, opt := range opts {
		if opt.Type == protocol.ConfigTypeBoolean || len(opt.Options) > 0 {
			out = append(out, opt)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.ConfigOption) int {
		return cmp.Compare(configCategoryRank(a.Category), configCategoryRank(b.Category))
	})
	return out
}

func configCategoryRank(cat string) int {
	switch cat {
	case protocol.ConfigCategoryMode:
		return 0
	case protocol.ConfigCategoryModel:
		return 1
	case protocol.ConfigCategoryThoughtLevel:
		return 2
	case protocol.ConfigCategorySpeed:
		return 3
	case protocol.ConfigCategoryModelConfig:
		return 4
	default:
		return 5
	}
}

func (a *App) drawDynamicConfigOption(
	c *ui.Context, t *ui.Theme, ch *chat, opt protocol.ConfigOption,
) {
	disabled := !ch.ready || ch.choosing || ch.refreshingOptions != 0
	if opt.Type == protocol.ConfigTypeBoolean {
		a.drawBooleanConfigOption(c, t, ch, opt, disabled)
		return
	}
	host := ui.Box(c.Key("cfg-sel-" + opt.ID)).MinWidth(0).Shrink(1)
	open := ui.Local(host, "open", func() bool { return false })
	if disabled {
		*open = false
	}
	curLabel := currentOptionLabel(opt)
	host.Children(func() {
		m := ui.MenuBase(c, open)
		styleSelectTrigger(c, t, m.Trigger, opt.Name, nil, curLabel, false, disabled)
		if disabled {
			return
		}
		m.Popup(func(panel ui.Element) {
			popupPanel(panel, t).Margin(space1, 0, 0, 0).
				MinWidth(configMenuMinW).MaxWidth(configMenuMaxW).MaxHeight(dropdownMaxHeight)
			modelMenuHeader(c, t, opt.Name)
			a.renderSelectConfigItems(c, t, m, open, ch, opt)
		})
	})
}

func (a *App) drawBooleanConfigOption(
	c *ui.Context, t *ui.Theme, ch *chat, opt protocol.ConfigOption, disabled bool,
) {
	btn := ui.ButtonBase(c.Key("cfg-bool-"+opt.ID)).Height(controlHeightSM).
		Padding(0, space2).Radius(radiusSM).AlignItems(ui.Center).Gap(space1).
		MinWidth(0).Shrink(1).Label(opt.Name).
		Tooltip(cmp.Or(opt.Description, opt.Name)).Disabled(disabled)
	switch {
	case disabled:
		btn.Opacity(disabledAlpha)
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case opt.BoolValue && btn.Hovered():
		btn.Background(fillActiveHover(t))
	case opt.BoolValue:
		btn.Background(fillActive(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	if !disabled {
		id, next := opt.ID, !opt.BoolValue
		btn.OnClick(func() { a.chooseBool(ch, id, next) })
	}
	fg := t.TextMuted
	if opt.BoolValue {
		fg = accentFg(t)
	}
	btn.Children(func() {
		ui.Text(c, opt.Name).FontSize(captionSize).TextColor(fg).SingleLine().MinWidth(0)
	})
}

func currentOptionLabel(opt protocol.ConfigOption) string {
	for _, v := range opt.Options {
		if v.Value == opt.CurrentValue {
			return cmp.Or(v.Name, v.Value)
		}
	}
	return cmp.Or(opt.CurrentValue, opt.Name)
}

func (a *App) renderSelectConfigItems(
	c *ui.Context, t *ui.Theme, m ui.MenuParts, open *bool,
	ch *chat, opt protocol.ConfigOption,
) {
	lastGroup := ""
	for _, v := range opt.Options {
		if v.Group != "" && v.Group != lastGroup {
			if lastGroup != "" {
				ui.Divider(c.Key("grp-sep-"+opt.ID+"-"+v.Group)).Margin(space1, space2)
			}
			modelMenuHeader(c, t, v.Group)
			lastGroup = v.Group
		}
		val, id := v.Value, opt.ID
		label := cmp.Or(v.Name, v.Value)
		c.Key("opt-" + id + "-" + val)
		item := popupItem(m.Item(), t).AlignItems(ui.Center).Gap(space2).Label(label)
		item.OnClick(func() {
			*open = false
			if val != opt.CurrentValue {
				a.choose(ch, id, val, "")
			}
		})
		item.Children(func() {
			ui.Text(c, label).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
			if val == opt.CurrentValue {
				ui.Icon(c, checkIcon).FontSize(iconSM).TextColor(accentFg(t))
			}
		})
	}
}

func (a *App) drawOverflowConfigMenu(
	c *ui.Context, t *ui.Theme, ch *chat, opts []protocol.ConfigOption,
) {
	disabled := !ch.ready || ch.choosing || ch.refreshingOptions != 0
	host := ui.Box(c.Key("cfg-overflow"))
	open := ui.Local(host, "open", func() bool { return false })
	if disabled {
		*open = false
	}
	host.Children(func() {
		m := ui.MenuBase(c, open)
		tr := m.Trigger.Size(controlHeightSM, controlHeightSM).Radius(radiusSM).
			Justify(ui.Center).AlignItems(ui.Center).
			Label("更多配置项").Tooltip("更多配置项").Disabled(disabled)
		switch {
		case disabled:
			tr.Opacity(disabledAlpha)
		case tr.Pressed():
			tr.Background(fillPressed(t))
		case tr.Hovered():
			tr.Background(fillHover(t))
		}
		tr.Children(func() {
			ui.Icon(c, moreIcon).FontSize(iconSM).TextColor(t.TextMuted)
		})
		if disabled {
			return
		}
		m.Popup(func(panel ui.Element) {
			popupPanel(panel, t).Margin(space1, 0, 0, 0).
				MinWidth(cascadeMenuMinWidth).MaxWidth(configMenuMaxW).MaxHeight(dropdownMaxHeight)
			for i, opt := range opts {
				if i > 0 {
					ui.Divider(c.Key("ov-sep-"+opt.ID)).Margin(space1, space2)
				}
				if opt.Type == protocol.ConfigTypeBoolean {
					a.renderOverflowBoolItem(c, t, m, open, ch, opt)
					continue
				}
				modelMenuHeader(c, t, opt.Name)
				a.renderSelectConfigItems(c, t, m, open, ch, opt)
			}
		})
	})
}

func (a *App) renderOverflowBoolItem(
	c *ui.Context, t *ui.Theme, m ui.MenuParts, open *bool,
	ch *chat, opt protocol.ConfigOption,
) {
	id, next := opt.ID, !opt.BoolValue
	c.Key("ov-bool-" + id)
	item := popupItem(m.Item(), t).AlignItems(ui.Center).Gap(space2).Label(opt.Name)
	item.OnClick(func() {
		*open = false
		a.chooseBool(ch, id, next)
	})
	item.Children(func() {
		ui.Text(c, opt.Name).FontSize(uiSize).SingleLine().Grow(1)
		if opt.BoolValue {
			ui.Icon(c, checkIcon).FontSize(iconSM).TextColor(accentFg(t))
		}
	})
}

// folder 显示输入区下方的工作目录；工作树入口也用于查看同一仓库的其他检出。
func (a *App) folder(c *ui.Context, t *ui.Theme, ch *chat) {
	var row ui.Element
	git := !ch.cwdGone && ch.inRepo()
	clickable := ch.fresh() || git
	switch {
	case git:
		label := "工作树"
		if ch.fresh() {
			label = "选择工作目录"
		}
		row = ui.ButtonBase(c.Key("worktree-folder")).Label(label).
			Tooltip(ch.cwd + "\n点击切换或管理工作树").OnClick(func() { a.openWorktrees(ch) })
	case ch.fresh():
		row = ui.ButtonBase(c.Key("plain-folder")).Label("更换工作目录").
			Tooltip(ch.cwd + "\n点击更换工作目录").OnClick(func() { a.pickDir(ch) })
	default:
		row = ui.Row(c).Tooltip(ch.cwd)
	}
	if clickable {
		switch {
		case row.Pressed():
			row.Background(fillPressed(t))
		case row.Hovered():
			row.Background(fillHover(t))
		}
	}
	row.Height(controlHeightSM).Gap(space1).AlignItems(ui.Center).Padding(0, space2).
		Radius(radiusSM).MinWidth(0).Shrink(1)
	row.Children(func() {
		ui.Icon(c, folderIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		ui.Text(c, shortPath(ch.cwd)).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().
			MinWidth(0)
	})
	if git {
		a.worktreeMenu(c, t, ch, row)
	}
}

func shortPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		if rel == "." {
			return "~"
		}
		return filepath.Join("~", rel)
	}
	return path
}

func (a *App) modelPicker(c *ui.Context, t *ui.Theme, ch *chat) {
	modelOpt, ok := ch.option(protocol.ConfigModel)
	if !ok || len(modelOpt.Options) == 0 {
		return
	}
	thinkingOpt, hasThinking := ch.option(protocol.ConfigThinking)
	selectedThinking := ""
	if hasThinking {
		selectedThinking = thinkingOpt.CurrentValue
	}
	choices := make([]modelChoice, len(modelOpt.Options))
	for i, v := range modelOpt.Options {
		choices[i] = modelChoice{
			value: v.Value, label: v.Name, thinking: protocolModelThinking(v.Thinking),
		}
	}
	triggerText := summarizeModelChoice(choices, modelOpt.CurrentValue, modelOpt.CurrentValue,
		selectedThinking)
	disabled := !ch.ready || ch.choosing || ch.refreshingOptions != 0
	modelThinkingPicker(c, t, protocol.ConfigModel, modelOpt.Name, triggerText, false, disabled,
		choices, modelOpt.CurrentValue, selectedThinking, func(model, thinking string) {
			if model == modelOpt.CurrentValue && thinking == selectedThinking {
				return
			}
			if model == modelOpt.CurrentValue {
				a.choose(ch, protocol.ConfigThinking, thinking, "")
				return
			}
			a.choose(ch, protocol.ConfigModel, model, thinking)
		})
}

func (a *App) contextRing(c *ui.Context, t *ui.Theme, ch *chat) {
	if ch.usage.ContextWindow <= 0 {
		return
	}
	used := min(float32(ch.usage.Used)/float32(ch.usage.ContextWindow), 1)
	tip := fmt.Sprintf("上下文已用 %.0f%%（%s / %s）",
		used*100, tokens(ch.usage.Used), tokens(ch.usage.ContextWindow))
	color := usageColor(t, used)
	ui.Box(c).Size(iconMD, iconMD).Margin(0, 0, 0, space1+2).Rotate(-90).Label(tip).Tooltip(tip).
		Draw(func(p *ui.Painter, r ui.Rect) {
			cx, cy, radius := r.X+r.W/2, r.Y+r.H/2, r.W/2-1.5
			p.StrokePath((&ui.Path{}).Circle(cx, cy, radius), 2, fillHover(t))
			if used > 0 {
				p.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Trim(0, used), 2, color)
			}
		})
}

func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}
