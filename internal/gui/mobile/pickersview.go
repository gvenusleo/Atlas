package mobile

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	workspaceSearchThreshold = 6
	modelSearchThreshold     = 8
)

// workspaceSheet 渲染独立工作目录选择面板：圆角单选列表 + 条件搜索过滤 + 收起的自定义路径入口。
func (a *App) workspaceSheet() {
	uimobile.Sheet(a.workspaceOpen, uimobile.SheetOptions{
		Detents: []float32{0.62, 0.88},
		Label:   "工作目录",
	}, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space3, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space3),
			).Children(func() {
				ui.Text("工作目录").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.Show(func() bool {
					a.sessionsRev.Get()
					return len(a.workspaces) >= workspaceSearchThreshold
				}, func() {
					ui.SearchField(a.workspaceQuery).
						Placeholder("筛选工作目录").
						Label("筛选工作目录").
						Style(
							s.Width(s.Fill), s.Height(mInputHeight),
							s.FontSize(mUISize), s.Radius(kit.RadiusMD),
						)
				})
				ui.Dynamic(a.workspaceListSection)
				a.workspaceCustomPathSection()
			})
		})
	})
}

func (a *App) workspaceListSection() {
	a.sessionsRev.Get()
	q := strings.ToLower(strings.TrimSpace(a.workspaceQuery.Get()))
	curCwd := ""
	if ch := a.currentSig.Get(); ch != nil {
		ch.rev.Get()
		curCwd = ch.cwd
	}
	var list []string
	for _, p := range a.workspaces {
		if q == "" || strings.Contains(strings.ToLower(p), q) {
			list = append(list, p)
		}
	}
	if len(list) == 0 {
		msg := "暂无可选工作目录"
		if q != "" {
			msg = "没有匹配的工作目录"
		}
		ui.Text(msg).Style(
			s.Padding(kit.Space4, 0), s.FontSize(mUISize),
			s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
		)
		return
	}
	ui.Column().Style(mCardGroupStyle).Children(func() {
		for i, wsPath := range list {
			if i > 0 {
				ui.Divider()
			}
			a.workspaceOptionRow(wsPath, wsPath == curCwd)
		}
	})
}

func (a *App) workspaceOptionRow(wsPath string, selected bool) {
	titleColor := s.Palette.Text
	if selected {
		titleColor = s.Palette.Accent
	}
	ui.ButtonBase().Key(wsPath).OnClick(func() { a.selectWorkspace(wsPath) }).
		Label(wsPath).Style(mSheetRowStyle).Children(func() {
		ui.Icon(kit.FolderIcon).Style(
			s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1/2)).Children(func() {
			ui.Text(kit.DirShortName(wsPath)).Style(
				s.FontSize(mUISize), s.FontWeight(s.Medium),
				s.TextColor(titleColor), s.SingleLine(true),
			)
			ui.Text(wsPath).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
		if selected {
			ui.Icon(kit.CheckIcon).Style(
				s.FontSize(mIconMD), s.TextColor(s.Palette.Accent), s.NoShrink(true),
			)
		}
	})
}

func (a *App) workspaceCustomPathSection() {
	ui.Column().Style(mCardGroupStyle).Children(func() {
		ui.ButtonBase().Label("输入其他路径…").
			OnClick(func() { a.workspaceCustomOpen.Set(!a.workspaceCustomOpen.Peek()) }).
			Style(mSheetRowStyle).Children(func() {
			ui.Icon(kit.PlusIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			ui.Text("输入其他路径…").Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted),
			)
			ui.Icon(kit.ChevronIcon).Style(
				s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
				kit.ChevronAnimAttr,
				s.Rotate(func() float32 {
					if a.workspaceCustomOpen.Get() {
						return 90
					}
					return 0
				}),
			)
		})
		ui.Show(a.workspaceCustomOpen, func() {
			ui.Divider()
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Center),
			).Children(func() {
				ui.TextInput(a.workspaceInput).
					Placeholder("输入绝对路径").
					OnSubmit(func() { a.selectWorkspace(a.workspaceInput.Peek()) }).
					AutoFocus().
					Style(s.Grow(1), s.MinWidth(0), s.Height(mButtonHeight), s.FontSize(mUISize))
				ui.PrimaryButton("应用").OnClick(func() {
					a.selectWorkspace(a.workspaceInput.Peek())
				}).Style(
					s.Height(mButtonHeight), s.Padding(0, kit.Space4),
					s.FontSize(mUISize), s.NoShrink(true),
				)
			})
		})
	})
}

// agentPickerSheet 渲染独立的 Agent 单选列表面板，对齐桌面端 renderAgentMenuItems。
func (a *App) agentPickerSheet() {
	uimobile.Sheet(a.agentPickerOpen, uimobile.SheetOptions{
		DetentsFunc: func() []float32 {
			a.sessionsRev.Get()
			h := float32(0.24) + float32(max(len(a.agents), 1))*0.075
			return []float32{min(max(h, 0.34), 0.72)}
		},
		Label: "选择 Agent",
	}, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space3, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space3),
			).Children(func() {
				ui.Text("选择 Agent").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.Dynamic(a.agentPickerList)
			})
		})
	})
}

func (a *App) agentPickerList() {
	a.sessionsRev.Get()
	if len(a.agents) == 0 {
		ui.Text("暂无可用 Agent").Style(
			s.Padding(kit.Space4, 0), s.FontSize(mUISize),
			s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
		)
		return
	}
	curAgent := ""
	if ch := a.currentSig.Get(); ch != nil {
		ch.rev.Get()
		curAgent = ch.agentID
	}
	ui.Column().Style(mCardGroupStyle).Children(func() {
		for i, ag := range a.agents {
			if i > 0 {
				ui.Divider()
			}
			id, label := ag.ID, ag.Name
			if ag.Kind == protocol.AgentBuiltin {
				label = "Atlas（内置）"
			}
			selected := curAgent == id
			textColor := s.Palette.Text
			if selected {
				textColor = s.Palette.Accent
			}
			ui.ButtonBase().Key("m-ag-" + cmp.Or(id, "builtin")).
				Label(label).
				OnClick(func() { a.selectAgent(id) }).
				Style(mSheetRowStyle).Children(func() {
				ui.Icon(kit.AgentIcon(id, ag.Name)).Style(
					s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				)
				ui.Text(label).Style(
					s.Grow(1), s.MinWidth(0), s.FontSize(mUISize),
					s.TextColor(textColor), s.SingleLine(true),
				)
				if ag.Status == protocol.AgentDisconnected || ag.Status == protocol.AgentError {
					ui.Box().Style(
						s.Width(kit.StatusDotSize+1), s.Height(kit.StatusDotSize+1),
						s.Radius((kit.StatusDotSize+1)/2), s.Background(s.Palette.Danger),
						s.NoShrink(true),
					)
				}
				if selected {
					ui.Icon(kit.CheckIcon).Style(
						s.FontSize(mIconMD), s.TextColor(s.Palette.Accent), s.NoShrink(true),
					)
				}
			})
		}
	})
}

// modelPickerSheet 渲染内置会话的模型与思考深度单页联动面板：
// 顶部按需展示当前模型的思考深度分段条，下方按服务商分组渲染单选模型列表。
func (a *App) modelPickerSheet() {
	uimobile.Sheet(a.modelPickerOpen, uimobile.SheetOptions{
		Detents: []float32{0.68, 0.90},
		Label:   "模型与思考深度",
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4, kit.Space2, kit.Space4),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
			).Children(func() {
				ui.Text("模型与思考深度").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.ButtonBase().Label("完成").OnClick(func() { a.modelPickerOpen.Set(false) }).Style(
					s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.Radius(kit.RadiusMD),
					s.Align(s.Center), s.Justify(s.Center),
					s.Hover(s.Background(kit.TokenFillHover)),
					s.Pressed(s.Background(kit.TokenFillPressed)),
				).Children(func() {
					ui.Text("完成").Style(
						s.FontSize(mUISize), s.FontWeight(s.Medium), s.TextColor(s.Palette.Accent),
					)
				})
			})
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Padding(kit.Space1, kit.Space4, kit.Space6, kit.Space4),
					s.Gap(kit.Space4),
				).Children(func() {
					ui.DynamicOn(a.currentSig.Get, a.modelPickerBody)
				})
			})
		})
	})
}

func (a *App) modelPickerBody(ch *chatSession) {
	if ch == nil {
		return
	}
	a.modelThinkingSegmentSection(ch)
	ui.Show(func() bool {
		ch.rev.Get()
		opt, ok := ch.option(protocol.ConfigModel)
		return ok && len(opt.Options) >= modelSearchThreshold
	}, func() {
		ui.SearchField(a.modelQuery).
			Placeholder("筛选模型或服务商").
			Label("筛选模型").
			Style(
				s.Width(s.Fill), s.Height(mInputHeight),
				s.FontSize(mUISize), s.Radius(kit.RadiusMD),
			)
	})
	ui.Dynamic(func() {
		ch.rev.Get()
		q := strings.ToLower(strings.TrimSpace(a.modelQuery.Get()))
		a.renderModelGroups(ch, q)
	})
}

type thinkingSegmentKey struct {
	model  string
	values string
}

func (a *App) modelThinkingSegmentSection(ch *chatSession) {
	keyFn := func() thinkingSegmentKey {
		ch.rev.Get()
		modelOpt, _ := ch.option(protocol.ConfigModel)
		thinkOpt, ok := ch.option(protocol.ConfigThinking)
		if !ok || len(thinkOpt.Options) == 0 {
			return thinkingSegmentKey{}
		}
		var b strings.Builder
		for i, v := range thinkOpt.Options {
			if i > 0 {
				b.WriteByte('\x00')
			}
			b.WriteString(v.Value)
		}
		return thinkingSegmentKey{model: modelOpt.CurrentValue, values: b.String()}
	}
	ui.DynamicOn(keyFn, func(k thinkingSegmentKey) {
		if k.values == "" {
			return
		}
		thinkOpt, ok := ch.option(protocol.ConfigThinking)
		if !ok || len(thinkOpt.Options) == 0 {
			return
		}
		choices := kit.ProtocolModelThinking(thinkOpt.Options)
		disabled := func() bool {
			ch.rev.Get()
			a.connRev.Get()
			return ch.choosing || !ch.ready || a.client == nil
		}
		onChange := func() {
			i := ch.thinkingIdx.Peek()
			cur, _ := ch.option(protocol.ConfigThinking)
			if i >= 0 && i < len(choices) && choices[i].Value != cur.CurrentValue {
				a.setConfigOption(ch, protocol.ConfigThinking, choices[i].Value, nil)
			}
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
			ui.Text(cmp.Or(thinkOpt.Name, "思考深度")).Style(mSectionTitleStyle)
			segWidth := kit.SegmentedFill
			renderSeg := func() {
				kit.SegmentedDisabled(
					"m-thinking-seg", "思考深度", ch.thinkingIdx, len(choices),
					segWidth, mSegmentHeight, disabled, onChange,
					func(i int) {
						ui.Text(choices[i].Label).Style(
							s.FontSize(mUISize), s.FontWeight(s.Medium), s.SingleLine(true),
						)
					},
					func(i int) string { return choices[i].Label },
				)
			}
			if len(choices) > 4 {
				segWidth = 0
				ui.ScrollView().Style(s.Width(s.Fill), s.Overflow(s.ScrollX)).Children(renderSeg)
			} else {
				renderSeg()
			}
		})
	})
}

func (a *App) renderModelGroups(ch *chatSession, query string) {
	modelOpt, ok := ch.option(protocol.ConfigModel)
	if !ok || len(modelOpt.Options) == 0 {
		ui.Text("暂无可用模型").Style(
			s.Padding(kit.Space4, 0), s.FontSize(mUISize),
			s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
		)
		return
	}
	curThinking := ""
	if thinkOpt, hasThink := ch.option(protocol.ConfigThinking); hasThink {
		curThinking = thinkOpt.CurrentValue
	}
	groups := filterModelGroups(modelOpt, query)
	if len(groups) == 0 {
		ui.Text("没有匹配的模型").Style(
			s.Padding(kit.Space4, 0), s.FontSize(mUISize),
			s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
		)
		return
	}
	disabled := ch.choosing || !ch.ready
	for gi, grp := range groups {
		ui.Column().Key(fmt.Sprintf("m-model-grp-%d-%s", gi, grp.title)).
			Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
			if grp.title != "" {
				ui.Text(grp.title).Style(mSectionTitleStyle)
			}
			ui.Column().Style(mCardGroupStyle).Children(func() {
				for i, v := range grp.values {
					if i > 0 {
						ui.Divider()
					}
					a.renderModelRow(ch, v, modelOpt.CurrentValue, curThinking, disabled)
				}
			})
		})
	}
}

func (a *App) renderModelRow(
	ch *chatSession, v protocol.ConfigValue, curModel, curThinking string, disabled bool,
) {
	val := v.Value
	label := cmp.Or(v.Name, val)
	selected := val == curModel
	thinking := kit.ProtocolModelThinking(v.Thinking)
	thinkBadge := ""
	if selected && curThinking != "" {
		if j := slices.IndexFunc(thinking, func(t kit.ThinkingChoice) bool {
			return t.Value == curThinking
		}); j >= 0 {
			thinkBadge = thinking[j].Label
		} else {
			thinkBadge = kit.ThinkingDisplayName(curThinking)
		}
	}
	textColor := s.Palette.Text
	if selected {
		textColor = s.Palette.Accent
	}
	ui.ButtonBase().Key("m-model-" + val).Label(label).Disabled(disabled).
		OnClick(func() {
			a.pickModelRow(ch, val, curModel, curThinking, thinking)
		}).Style(mSheetRowStyle).Children(func() {
		ui.Text(label).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mUISize),
			s.TextColor(textColor), s.SingleLine(true),
		)
		if thinkBadge != "" {
			ui.Text(thinkBadge).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		}
		if selected {
			ui.Icon(kit.CheckIcon).Style(
				s.FontSize(mIconMD), s.TextColor(s.Palette.Accent), s.NoShrink(true),
			)
		}
	})
}

func (a *App) pickModelRow(
	ch *chatSession, model, curModel, curThinking string, thinking []kit.ThinkingChoice,
) {
	if model == curModel {
		if len(thinking) == 0 {
			a.modelPickerOpen.Set(false)
		}
		return
	}
	nextThinking := ""
	if len(thinking) > 0 && slices.ContainsFunc(thinking, func(t kit.ThinkingChoice) bool {
		return t.Value == curThinking
	}) {
		nextThinking = curThinking
	}
	a.setModelOption(ch, model, nextThinking)
	if len(thinking) == 0 {
		a.modelPickerOpen.Set(false)
	}
}

type optionValueGroup struct {
	title  string
	values []protocol.ConfigValue
}

func filterModelGroups(opt protocol.ConfigOption, query string) []optionValueGroup {
	var providers []string
	for _, v := range opt.Options {
		if p := kit.ModelProvider(v.Value); p != "" && !slices.Contains(providers, p) {
			providers = append(providers, p)
		}
	}
	slices.Sort(providers)
	matches := func(v protocol.ConfigValue) bool {
		if query == "" {
			return true
		}
		return strings.Contains(strings.ToLower(cmp.Or(v.Name, v.Value)), query) ||
			strings.Contains(strings.ToLower(v.Value), query) ||
			strings.Contains(strings.ToLower(kit.ModelProvider(v.Value)), query)
	}
	if len(providers) <= 1 {
		var vals []protocol.ConfigValue
		for _, v := range opt.Options {
			if matches(v) {
				vals = append(vals, v)
			}
		}
		if len(vals) == 0 {
			return nil
		}
		return []optionValueGroup{{title: "模型", values: vals}}
	}
	var groups []optionValueGroup
	for _, prov := range providers {
		var vals []protocol.ConfigValue
		for _, v := range opt.Options {
			if kit.ModelProvider(v.Value) == prov && matches(v) {
				vals = append(vals, v)
			}
		}
		if len(vals) > 0 {
			groups = append(groups, optionValueGroup{title: prov, values: vals})
		}
	}
	var others []protocol.ConfigValue
	for _, v := range opt.Options {
		if kit.ModelProvider(v.Value) == "" && matches(v) {
			others = append(others, v)
		}
	}
	if len(others) > 0 {
		groups = append(groups, optionValueGroup{title: "其他", values: others})
	}
	return groups
}

// configPickerSheet 渲染外部会话单项配置选择或溢出「更多配置」面板。
func (a *App) configPickerSheet() {
	uimobile.Sheet(a.configPickerOpen, uimobile.SheetOptions{
		Detents: []float32{0.58, 0.86},
		Label:   "会话配置",
	}, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space3, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space4),
			).Children(func() {
				ui.Dynamic(a.configPickerBody)
			})
		})
	})
}

func (a *App) configPickerBody() {
	a.configPickerRev.Get()
	ch := a.currentSig.Get()
	if ch == nil {
		a.configPickerEmpty("当前会话不可用")
		return
	}
	ch.rev.Get()
	if a.configPickerID != "" {
		opt, ok := ch.option(a.configPickerID)
		if !ok || (opt.Type != protocol.ConfigTypeBoolean && len(opt.Options) == 0) {
			a.configPickerEmpty("该配置项当前不可用")
			return
		}
		ui.Text(cmp.Or(opt.Name, opt.ID)).Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
		a.renderExternalConfigOption(ch, opt, true)
		return
	}
	ui.Text("更多配置").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
	ordered := kit.OrderedConfigOptions(ch.options)
	if len(ordered) <= maxInlineExternalConfigs {
		a.configPickerEmpty("暂无更多配置项")
		return
	}
	for _, opt := range ordered[maxInlineExternalConfigs:] {
		a.renderExternalConfigOption(ch, opt, false)
	}
}

func (a *App) configPickerEmpty(msg string) {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(kit.Space4, 0), s.Align(s.Center), s.Gap(kit.Space3),
	).Children(func() {
		ui.Text(msg).Style(s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted))
		ui.Button("关闭").OnClick(func() { a.configPickerOpen.Set(false) }).
			Style(s.Height(mCompactBtnH), s.Padding(0, kit.Space4), s.FontSize(mCaptionSize))
	})
}

func (a *App) renderExternalConfigOption(
	ch *chatSession, opt protocol.ConfigOption, closeOnPick bool,
) {
	if opt.Type == protocol.ConfigTypeBoolean {
		a.renderExternalBoolOption(ch, opt)
		return
	}
	title := cmp.Or(opt.Name, opt.ID)
	groups := groupOptionValues(opt)
	disabled := ch.choosing || !ch.ready
	ui.Column().Key("m-ext-sel-"+opt.ID).Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		if !closeOnPick {
			ui.Text(title).Style(mSectionTitleStyle)
		}
		for gi, grp := range groups {
			ui.Column().Key(fmt.Sprintf("%s-g%d", opt.ID, gi)).
				Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
				if grp.title != "" {
					ui.Text(grp.title).Style(mSectionTitleStyle)
				}
				ui.Column().Style(mCardGroupStyle).Children(func() {
					for i, v := range grp.values {
						if i > 0 {
							ui.Divider()
						}
						a.renderExternalConfigValueRow(ch, opt, v, disabled, closeOnPick)
					}
				})
			})
		}
	})
}

func (a *App) renderExternalBoolOption(ch *chatSession, opt protocol.ConfigOption) {
	title := cmp.Or(opt.Name, opt.ID)
	sig := ch.boolOptionSignal(opt.ID, opt.BoolValue)
	disabled := func() bool {
		ch.rev.Get()
		return ch.choosing || !ch.ready
	}
	ui.Column().Key("m-ext-bool-" + opt.ID).Style(mCardGroupStyle).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.MinHeight(mRowHeight), s.Padding(kit.Space1, kit.Space3+2),
			s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(kit.Space3),
		).Children(func() {
			ui.ButtonBase().Label(title).Disabled(disabled).
				OnClick(func() {
					val := !sig.Peek()
					sig.Set(val)
					a.setConfigOption(ch, opt.ID, "", &val)
				}).
				Style(
					s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
					s.MinHeight(mRowHeight-kit.Space2),
					s.Direction(s.Vertical), s.Justify(s.Center), s.Align(s.Start),
					s.Gap(kit.Space1/2),
				).Children(func() {
				ui.Text(title).Style(s.FontSize(mUISize), s.SingleLine(true))
				if opt.Description != "" {
					ui.Text(opt.Description).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					)
				}
			})
			ui.Switch(sig, "").Label("切换 " + title).
				Disabled(disabled).
				OnChange(func() {
					val := sig.Peek()
					a.setConfigOption(ch, opt.ID, "", &val)
				})
		})
	})
}

func (a *App) renderExternalConfigValueRow(
	ch *chatSession, opt protocol.ConfigOption, v protocol.ConfigValue, disabled, closeOnPick bool,
) {
	val, label := v.Value, cmp.Or(v.Name, v.Value)
	selected := opt.CurrentValue == val
	textColor := s.Palette.Text
	if selected {
		textColor = s.Palette.Accent
	}
	ui.ButtonBase().Key("m-ext-val-" + opt.ID + "-" + val).Label(label).Disabled(disabled).
		OnClick(func() {
			if closeOnPick {
				a.configPickerOpen.Set(false)
			}
			if val != opt.CurrentValue {
				a.setConfigOption(ch, opt.ID, val, nil)
			}
		}).Style(mSheetRowStyle).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1/2)).Children(func() {
			ui.Text(label).Style(
				s.FontSize(mUISize), s.TextColor(textColor), s.SingleLine(true),
			)
			if v.Description != "" {
				ui.Text(v.Description).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				)
			}
		})
		if selected {
			ui.Icon(kit.CheckIcon).Style(
				s.FontSize(mIconMD), s.TextColor(s.Palette.Accent), s.NoShrink(true),
			)
		}
	})
}

func groupOptionValues(opt protocol.ConfigOption) []optionValueGroup {
	var groups []optionValueGroup
	index := make(map[string]int)
	for _, v := range opt.Options {
		g := v.Group
		i, ok := index[g]
		if !ok {
			i = len(groups)
			index[g] = i
			groups = append(groups, optionValueGroup{title: g})
		}
		groups[i].values = append(groups[i].values, v)
	}
	if len(groups) == 1 && groups[0].title != "" {
		groups[0].title = ""
	}
	return groups
}
