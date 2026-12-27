package mobile

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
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

// workspaceSheet 渲染独立工作目录选择面板：固定顶栏 + 圆角单选列表 + 条件搜索 + 平滑折叠自定义路径。
func (a *App) workspaceSheet() {
	uimobile.Sheet(a.workspaceOpen, uimobile.SheetOptions{
		Detents: []float32{0.62, 0.88},
		Label:   "工作目录",
	}, func() {
		sheetScaffold("工作目录", nil, func() {
			sheetDoneButton("完成", func() { a.workspaceOpen.Set(false) })
		}, func() {
			ui.Show(func() bool {
				a.sessionsRev.Get()
				return len(a.workspaces) >= workspaceSearchThreshold
			}, func() {
				mSearchField(a.workspaceQuery, "筛选工作目录", "筛选工作目录")
			})
			ui.Dynamic(a.workspaceListSection)
			a.workspaceCustomPathSection()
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
		kit.PanelEmpty(kit.FolderIcon, msg, "", mIconLG, mUISize, mCaptionSize, nil)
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
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1)).Children(func() {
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
		co := ui.CollapsibleBase(a.workspaceCustomOpen)
		co.Trigger.Label("输入其他路径").Style(mSheetRowStyle).Children(func() {
			ui.Icon(kit.PlusIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			ui.Text("输入其他路径").Style(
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
		co.Panel(func(panel ui.Element) {
			panel.Style(kit.CollapsiblePanelAttr)
			ui.Divider()
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Center),
			).Children(func() {
				applyDisabled := func() bool {
					return strings.TrimSpace(a.workspaceInput.Get()) == ""
				}
				mTextField("m-ws-custom", a.workspaceInput, "输入绝对路径", false).
					Keyboard(ui.KeyboardASCII).
					Autocorrect(false).
					Capitalize(ui.CapitalizeNone).
					ReturnKey(ui.ReturnDone).
					OnSubmit(func() { a.selectWorkspace(a.workspaceInput.Peek()) }).
					AutoFocus().
					Style(s.Grow(1), s.MinWidth(0))
				mButton(kit.BtnPrimary, nil, "应用", applyDisabled, func() {
					a.selectWorkspace(a.workspaceInput.Peek())
				}).Style(s.NoShrink(true))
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
		sheetScaffold("选择 Agent", nil, func() {
			sheetDoneButton("完成", func() { a.agentPickerOpen.Set(false) })
		}, func() {
			ui.Dynamic(a.agentPickerList)
		})
	})
}

func (a *App) agentPickerList() {
	a.sessionsRev.Get()
	if len(a.agents) == 0 {
		kit.PanelEmpty(kit.PlugIcon, "暂无可用 Agent", "", mIconLG, mUISize, mCaptionSize, nil)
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
					kit.InlineStatusDot(s.Palette.Danger)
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
		sheetScaffold("模型与思考深度", nil, func() {
			sheetDoneButton("完成", func() { a.modelPickerOpen.Set(false) })
		}, func() {
			ui.DynamicOn(a.currentSig.Get, a.modelPickerBody)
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
		mSearchField(a.modelQuery, "筛选模型或服务商", "筛选模型")
	})
	ui.Dynamic(func() {
		ch.rev.Get()
		a.renderModelGroups(ch, a.modelQuery.Get())
	})
}

type thinkingSegmentKey struct {
	model  string
	values string
}

func (a *App) modelThinkingSegmentSection(ch *chatSession) {
	ui.DynamicOn(func() thinkingSegmentKey {
		return modelThinkingKey(ch)
	}, func(k thinkingSegmentKey) {
		if k.values == "" {
			return
		}
		a.renderModelThinkingSegment(ch)
	})
}

func modelThinkingKey(ch *chatSession) thinkingSegmentKey {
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

func (a *App) renderModelThinkingSegment(ch *chatSession) {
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
				segWidth, mSegmentHeight, func(int) bool { return disabled() }, onChange,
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
}

func (a *App) renderModelGroups(ch *chatSession, query string) {
	modelOpt, ok := ch.option(protocol.ConfigModel)
	if !ok || len(modelOpt.Options) == 0 {
		kit.PanelEmpty(kit.PackageIcon, "暂无可用模型", "", mIconLG, mUISize, mCaptionSize, nil)
		return
	}
	curThinking := ""
	if thinkOpt, hasThink := ch.option(protocol.ConfigThinking); hasThink {
		curThinking = thinkOpt.CurrentValue
	}
	groups := kit.FilterModelGroups(modelOpt, query)
	if len(groups) == 0 {
		kit.PanelEmpty(kit.SearchIcon, "没有匹配的模型", "", mIconLG, mUISize, mCaptionSize, nil)
		return
	}
	disabled := ch.choosing || !ch.ready
	for gi, grp := range groups {
		ui.Column().Key(fmt.Sprintf("m-model-grp-%d-%s", gi, grp.Title)).
			Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
			if grp.Title != "" {
				ui.Text(grp.Title).Style(mSectionTitleStyle)
			}
			ui.Column().Style(mCardGroupStyle).Children(func() {
				for i, v := range grp.Values {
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

// configPickerSheet 渲染外部会话单项配置选择或溢出「更多配置」面板。
func (a *App) configPickerSheet() {
	uimobile.Sheet(a.configPickerOpen, uimobile.SheetOptions{
		Detents: []float32{0.58, 0.86},
		Label:   "会话配置",
	}, func() {
		titleFn := func() string {
			a.configPickerRev.Get()
			if a.configPickerID == "" {
				return "更多配置"
			}
			if ch := a.currentSig.Get(); ch != nil {
				ch.rev.Get()
				if opt, ok := ch.option(a.configPickerID); ok {
					return cmp.Or(opt.Name, opt.ID)
				}
			}
			return "会话配置"
		}
		sheetScaffold(titleFn, nil, func() {
			sheetDoneButton("完成", func() { a.configPickerOpen.Set(false) })
		}, func() {
			ui.Dynamic(a.configPickerBody)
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
		a.renderExternalConfigOption(ch, opt, true)
		return
	}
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
	kit.PanelEmpty(kit.SettingsIcon, msg, "", mIconLG, mUISize, mCaptionSize, func() {
		mCompactButton(kit.BtnSecondary, nil, "关闭", false, func() {
			a.configPickerOpen.Set(false)
		})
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
	groups := kit.GroupOptionValues(opt)
	disabled := ch.choosing || !ch.ready
	ui.Column().Key("m-ext-sel-"+opt.ID).Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		if !closeOnPick {
			ui.Text(title).Style(mSectionTitleStyle)
		}
		for gi, grp := range groups {
			ui.Column().Key(fmt.Sprintf("%s-g%d", opt.ID, gi)).
				Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
				if grp.Title != "" {
					ui.Text(grp.Title).Style(mSectionTitleStyle)
				}
				ui.Column().Style(mCardGroupStyle).Children(func() {
					for i, v := range grp.Values {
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
			s.Width(s.Fill), s.MinHeight(mRowHeight), s.Padding(kit.Space1, kit.Space4),
			s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(kit.Space3),
		).Children(func() {
			ui.ButtonBase().Label(title).Disabled(disabled).
				OnClick(func() {
					mygo.Haptics.Light()
					val := !sig.Peek()
					sig.Set(val)
					a.setConfigOption(ch, opt.ID, "", new(val))
				}).
				Style(
					s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
					s.MinHeight(mRowHeight-kit.Space2),
					s.Direction(s.Vertical), s.Justify(s.Center), s.Align(s.Start),
					s.Gap(kit.Space1),
				).Children(func() {
				ui.Text(title).Style(s.FontSize(mUISize), s.SingleLine(true))
				if opt.Description != "" {
					ui.Text(opt.Description).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					)
				}
			})
			mSwitch(sig, "切换 "+title, disabled, func() {
				a.setConfigOption(ch, opt.ID, "", new(sig.Peek()))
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
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1)).Children(func() {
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
