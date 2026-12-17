package desktop

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	narrowConfigCutoff = 540 // 对话区窄于此宽度时减少内联动态配置项数量
	configMenuMinW     = 180
	configMenuMaxW     = 300
)

var (
	boolConfigStyle = s.Of(
		s.Height(controlHeightSM), s.Padding(0, space2), s.Radius(radiusSM),
		s.Align(s.Center), s.Gap(space1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	overflowConfigTriggerStyle = s.Of(
		s.Width(controlHeightSM), s.Height(controlHeightSM), s.Radius(radiusSM),
		s.Justify(s.Center), s.Align(s.Center),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	folderRowStyle = s.Of(
		s.Height(controlHeightSM), s.Gap(space1), s.Align(s.Center),
		s.Padding(0, space2), s.Radius(radiusSM), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
	)
	folderBtnStyle = s.Of(
		folderRowStyle,
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
)

// statusRow 是输入框下方的一行：左端是工作目录与分支胶囊，右端放 Agent 选择器（新建页条件出现）、
// 配置项选择器与上下文占用环。
func (a *App) statusRow(ch *chat) {
	ui.Row().Style(s.Align(s.Center), s.Gap(space1), s.Padding(0, space1+2)).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1)).Children(func() {
			a.folder(ch)
			a.drawBranchPicker(ch)
		})
		a.agentPicker(ch)
		a.configPickers(ch)
		a.contextUsageButton(ch)
	})
}

func (a *App) agentPicker(ch *chat) {
	show := func() bool {
		ch.stateRev.Get()
		a.agentsRev.Get()
		return ch.fresh() && a.hasExternalAgents()
	}
	ui.Show(show, func() {
		open := ui.NewSignal(false)
		disabled := func() bool {
			ch.stateRev.Get()
			return ch.choosing || ch.refreshingOptions != 0
		}
		ui.Watch(disabled, func(dis, _ bool) {
			if dis {
				open.Set(false)
			}
		})
		name := func() string {
			ch.stateRev.Get()
			a.agentsRev.Get()
			return cmp.Or(ch.agentName, a.agentDisplayName(ch.agentID))
		}
		iconFn := func() *ui.SVG {
			ch.stateRev.Get()
			a.agentsRev.Get()
			return a.agentIconByID(ch.agentID, ch.agentName)
		}
		ui.Box().Key("agent-picker").Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
			m := ui.MenuBase(open)
			styleSelectTrigger(m.Trigger, "选择 Agent", nil, name, false, disabled)
			m.Trigger.Children(func() {
				ui.Icon(iconFn).Style(
					s.Order(-1), s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted),
					s.NoShrink(true),
				)
			})
			m.Popup(func(panel ui.Element) {
				popupPanel(panel).Style(
					s.MinWidth(sidebarMin), s.MaxWidth(agentPopoverW),
				)
				ui.Dynamic(func() {
					a.agentsRev.Get()
					ch.stateRev.Get()
					a.renderAgentMenuItems(m, open, ch)
				})
			})
		})
	})
}

func (a *App) renderAgentMenuItems(m *ui.MenuParts, open *ui.Signal[bool], ch *chat) {
	for i, ag := range a.agents {
		if i == 1 {
			ui.Divider().Key("ext-agent-sep").Style(s.Margin(space1, space2))
		}
		id, label := ag.ID, ag.Name
		if ag.Kind == protocol.AgentBuiltin {
			label = "Atlas（内置）"
		}
		item := popupItem(m.Item()).Key("ag-"+cmp.Or(id, "builtin")).
			Style(s.Align(s.Center), s.Gap(space2)).Label(label)
		item.OnClick(func() {
			open.Set(false)
			a.setAgent(ch, id)
		})
		item.Children(func() {
			agentIconSlot(a.agentIconByID(id, ag.Name), iconSM, iconXS)
			ui.Text(label).Style(s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if ag.Status == protocol.AgentDisconnected || ag.Status == protocol.AgentError {
				ui.Row().Style(
					s.Width(statusDotSize), s.Height(statusDotSize),
					s.Radius(radiusXS), s.Background(s.Palette.Danger),
				)
			}
			if id == ch.agentID {
				ui.Icon(checkIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Accent))
			}
		})
	}
	ui.Divider().Key("manage-agent-sep").Style(s.Margin(space1, space2))
	manage := popupItem(m.Item()).Key("manage-agents").
		Style(s.Align(s.Center), s.Gap(space2)).Label("管理外部 Agent…")
	manage.OnClick(func() {
		open.Set(false)
		a.openAgentSettings()
	})
	manage.Children(func() {
		ui.Icon(settingsIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted))
		ui.Text("管理外部 Agent…").Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
	})
}

func (a *App) configPickers(ch *chat) {
	narrow := ui.NewMemo(func() bool {
		if ch.mainBox == (ui.Element{}) {
			return false
		}
		w := ch.mainBox.Size().Get().Width
		return w > 0 && w < narrowConfigCutoff
	})
	type barKey struct {
		mode    uint8 // 0=connecting, 1=builtin, 2=connectBtn, 3=empty, 4=options
		inline  string
		hasOver bool
	}
	keyFn := func() barKey {
		ch.stateRev.Get()
		if ch.starting && ch.agentID != "" && len(ch.options) == 0 {
			return barKey{mode: 0}
		}
		if ch.agentID == "" {
			return barKey{mode: 1}
		}
		ordered := orderedConfigOptions(ch.options)
		if len(ordered) == 0 {
			if ch.canConnect() {
				return barKey{mode: 2}
			}
			return barKey{mode: 3}
		}
		maxInline := 3
		if narrow.Get() {
			maxInline = 2
		}
		n := min(len(ordered), maxInline)
		var b strings.Builder
		for i := range n {
			if i > 0 {
				b.WriteByte('\x00')
			}
			b.WriteString(ordered[i].ID)
			b.WriteByte(':')
			b.WriteString(string(ordered[i].Type))
		}
		return barKey{mode: 4, inline: b.String(), hasOver: len(ordered) > maxInline}
	}
	ui.DynamicOn(keyFn, func(k barKey) {
		switch k.mode {
		case 0:
			ui.Row().Key("agent-connecting").Style(
				s.Align(s.Center), s.Gap(space1), s.Padding(0, space2),
			).Children(func() {
				loading.Ring(loading.Options{Size: iconXS, Color: s.Palette.TextMuted})
				ui.Text("连接中…").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
		case 1:
			a.modelPicker(ch)
		case 2:
			uiTextButton("连接", "连接外部 Agent 以加载模型与配置项",
				func() bool {
					a.wtRev.Get()
					return a.worktreeBlocked(ch.cwd)
				}, func() { a.restartNow(ch) })
		case 4:
			maxInline := 3
			if narrow.Peek() {
				maxInline = 2
			}
			ordered := orderedConfigOptions(ch.options)
			for i := range min(len(ordered), maxInline) {
				a.drawDynamicConfigOption(ch, ordered[i].ID, ordered[i].Type)
			}
			if k.hasOver {
				a.drawOverflowConfigMenu(ch, maxInline)
			}
		}
	})
}

func findConfigOption(ch *chat, id string) (protocol.ConfigOption, bool) {
	for _, opt := range ch.options {
		if opt.ID == id {
			return opt, true
		}
	}
	return protocol.ConfigOption{}, false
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

func (a *App) drawDynamicConfigOption(ch *chat, id, typ string) {
	disabled := func() bool {
		ch.stateRev.Get()
		return !ch.ready || ch.choosing || ch.refreshingOptions != 0
	}
	if typ == protocol.ConfigTypeBoolean {
		a.drawBooleanConfigOption(ch, id, disabled)
		return
	}
	open := ui.NewSignal(false)
	ui.Watch(disabled, func(off, _ bool) {
		if off {
			open.Set(false)
		}
	})
	nameFn := func() string {
		ch.stateRev.Get()
		opt, _ := findConfigOption(ch, id)
		return opt.Name
	}
	curLabel := func() string {
		ch.stateRev.Get()
		opt, ok := findConfigOption(ch, id)
		if !ok {
			return ""
		}
		return currentOptionLabel(opt)
	}
	ui.Box().Key("cfg-sel-"+id).Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
		m := ui.MenuBase(open)
		styleSelectTrigger(m.Trigger, nameFn, nil, curLabel, false, disabled)
		m.Popup(func(panel ui.Element) {
			popupPanel(panel).Style(
				s.MinWidth(configMenuMinW), s.MaxWidth(configMenuMaxW),
			)
			ui.ScrollView().Style(s.MaxHeight(dropdownMaxHeight)).Children(func() {
				ui.Dynamic(func() {
					ch.stateRev.Get()
					opt, ok := findConfigOption(ch, id)
					if !ok {
						return
					}
					modelMenuHeader(opt.Name)
					a.renderSelectConfigItems(m, open, ch, opt)
				})
			})
		})
	})
}

func (a *App) drawBooleanConfigOption(ch *chat, id string, disabled func() bool) {
	optFn := func() protocol.ConfigOption {
		ch.stateRev.Get()
		opt, _ := findConfigOption(ch, id)
		return opt
	}
	btn := ui.ButtonBase().Key("cfg-bool-" + id).Style(boolConfigStyle).
		Style(s.When(func() bool { return optFn().BoolValue && !disabled() }, activeFillStyle)).
		Label(func() string { return optFn().Name }).
		Tooltip(func() string {
			opt := optFn()
			return cmp.Or(opt.Description, opt.Name)
		}).Disabled(disabled).
		OnClick(func() {
			if disabled() {
				return
			}
			if opt, ok := findConfigOption(ch, id); ok {
				a.chooseBool(ch, id, !opt.BoolValue)
			}
		})
	btn.Children(func() {
		ui.Text(func() string { return optFn().Name }).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.When(func() bool { return optFn().BoolValue }, s.TextColor(s.Palette.Accent)),
			s.SingleLine(true), s.MinWidth(0),
		)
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
	m *ui.MenuParts, open *ui.Signal[bool], ch *chat, opt protocol.ConfigOption,
) {
	lastGroup := ""
	for _, v := range opt.Options {
		if v.Group != "" && v.Group != lastGroup {
			if lastGroup != "" {
				ui.Divider().Key("grp-sep-" + opt.ID + "-" + v.Group).Style(s.Margin(space1, space2))
			}
			modelMenuHeader(v.Group)
			lastGroup = v.Group
		}
		val, id := v.Value, opt.ID
		label := cmp.Or(v.Name, v.Value)
		item := popupItem(m.Item()).Key("opt-"+id+"-"+val).
			Style(s.Align(s.Center), s.Gap(space2)).Label(label)
		item.OnClick(func() {
			open.Set(false)
			if val != opt.CurrentValue {
				a.choose(ch, id, val, "")
			}
		})
		item.Children(func() {
			ui.Text(label).Style(s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if val == opt.CurrentValue {
				ui.Icon(checkIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Accent))
			}
		})
	}
}

func (a *App) drawOverflowConfigMenu(ch *chat, maxInline int) {
	disabled := func() bool {
		ch.stateRev.Get()
		return !ch.ready || ch.choosing || ch.refreshingOptions != 0
	}
	open := ui.NewSignal(false)
	ui.Watch(disabled, func(off, _ bool) {
		if off {
			open.Set(false)
		}
	})
	ui.Box().Key("cfg-overflow").Children(func() {
		m := ui.MenuBase(open)
		m.Trigger.Style(overflowConfigTriggerStyle).
			Label("更多配置项").Tooltip("更多配置项").Disabled(disabled).
			Children(func() {
				ui.Icon(moreIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted))
			})
		m.Popup(func(panel ui.Element) {
			popupPanel(panel).Style(
				s.MinWidth(cascadeMenuMinWidth), s.MaxWidth(configMenuMaxW),
			)
			ui.ScrollView().Style(s.MaxHeight(dropdownMaxHeight)).Children(func() {
				ui.Dynamic(func() {
					ch.stateRev.Get()
					ordered := orderedConfigOptions(ch.options)
					if len(ordered) <= maxInline {
						return
					}
					for i, opt := range ordered[maxInline:] {
						if i > 0 {
							ui.Divider().Key("ov-sep-" + opt.ID).Style(s.Margin(space1, space2))
						}
						if opt.Type == protocol.ConfigTypeBoolean {
							a.renderOverflowBoolItem(m, open, ch, opt)
							continue
						}
						modelMenuHeader(opt.Name)
						a.renderSelectConfigItems(m, open, ch, opt)
					}
				})
			})
		})
	})
}

func (a *App) renderOverflowBoolItem(
	m *ui.MenuParts, open *ui.Signal[bool], ch *chat, opt protocol.ConfigOption,
) {
	id, next := opt.ID, !opt.BoolValue
	item := popupItem(m.Item()).Key("ov-bool-"+id).
		Style(s.Align(s.Center), s.Gap(space2)).Label(opt.Name)
	item.OnClick(func() {
		open.Set(false)
		a.chooseBool(ch, id, next)
	})
	item.Children(func() {
		ui.Text(opt.Name).Style(s.FontSize(uiSize), s.SingleLine(true), s.Grow(1))
		if opt.BoolValue {
			ui.Icon(checkIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Accent))
		}
	})
}

// folder 显示输入区下方的工作目录；工作树入口也用于查看同一仓库的其他检出。
func (a *App) folder(ch *chat) {
	type folderMode int
	const (
		folderPlain folderMode = iota
		folderFresh
		folderGit
	)
	mode := func() folderMode {
		ch.stateRev.Get()
		if !ch.cwdGone && a.inRepo(ch) {
			return folderGit
		}
		if ch.fresh() {
			return folderFresh
		}
		return folderPlain
	}
	cwdShort := func() string {
		ch.stateRev.Get()
		return shortPath(ch.cwd)
	}
	ui.DynamicOn(mode, func(m folderMode) {
		var row ui.Element
		switch m {
		case folderGit:
			label := func() string {
				ch.stateRev.Get()
				if ch.fresh() {
					return "选择工作目录"
				}
				return "工作树"
			}
			row = ui.ButtonBase().Key("worktree-folder").Style(folderBtnStyle).
				Label(label).Tooltip(func() string {
				ch.stateRev.Get()
				return ch.cwd + "\n点击切换或管理工作树"
			}).OnClick(func() { a.openWorktrees(ch) })
		case folderFresh:
			row = ui.ButtonBase().Key("plain-folder").Style(folderBtnStyle).
				Label("更换工作目录").Tooltip(func() string {
				ch.stateRev.Get()
				return ch.cwd + "\n点击更换工作目录"
			}).OnClick(func() { a.pickDir(ch) })
		default:
			row = ui.Row().Style(folderRowStyle).Tooltip(func() string {
				ch.stateRev.Get()
				return ch.cwd
			})
		}
		row.Children(func() {
			ui.Icon(folderIcon).Style(
				s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			ui.Text(cwdShort).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.MinWidth(0),
			)
		})
		if m == folderGit {
			a.worktreeMenu(ch, row)
		}
	})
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

func (a *App) modelPicker(ch *chat) {
	hasModel := func() bool {
		ch.stateRev.Get()
		modelOpt, ok := ch.option(protocol.ConfigModel)
		return ok && len(modelOpt.Options) > 0
	}
	ui.Show(hasModel, func() {
		choices := func() []modelChoice {
			modelOpt, ok := ch.option(protocol.ConfigModel)
			if !ok {
				return nil
			}
			out := make([]modelChoice, len(modelOpt.Options))
			for i, v := range modelOpt.Options {
				out[i] = modelChoice{
					value: v.Value, label: v.Name, thinking: protocolModelThinking(v.Thinking),
				}
			}
			return out
		}
		selectedModel := func() string {
			modelOpt, _ := ch.option(protocol.ConfigModel)
			return modelOpt.CurrentValue
		}
		selectedThinking := func() string {
			if thinkingOpt, ok := ch.option(protocol.ConfigThinking); ok {
				return thinkingOpt.CurrentValue
			}
			return ""
		}
		label := func() string {
			ch.stateRev.Get()
			modelOpt, _ := ch.option(protocol.ConfigModel)
			return cmp.Or(modelOpt.Name, "模型")
		}
		triggerText := func() string {
			ch.stateRev.Get()
			cur := selectedModel()
			return summarizeModelChoice(choices(), cur, cur, selectedThinking())
		}
		disabled := func() bool {
			ch.stateRev.Get()
			return !ch.ready || ch.choosing || ch.refreshingOptions != 0
		}
		modelThinkingPicker(protocol.ConfigModel, label, triggerText, false, disabled,
			choices, selectedModel, selectedThinking,
			func(model, thinking string) {
				curModel, curThinking := selectedModel(), selectedThinking()
				if model == curModel && thinking == curThinking {
					return
				}
				if model == curModel {
					a.choose(ch, protocol.ConfigThinking, thinking, "")
					return
				}
				a.choose(ch, protocol.ConfigModel, model, thinking)
			})
	})
}
