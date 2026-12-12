package gui

import (
	"cmp"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) drawAgentSettingsTitle(c *ui.Context) {
	p := &a.settings.agents
	path := []string{"外部 Agent"}
	tip := ""
	if p.form != nil {
		raw := p.form.title()
		fitted := fitBreadcrumb(c, raw, settingsBreadcrumbRoom(c))
		if fitted != raw {
			tip = raw
		}
		path = append(path, fitted)
	}
	settingsSubTitle(c, "agents-title", "外部 Agent 路径", path, tip, &p.crumb, func() {
		if p.crumb == 0 {
			a.goBackAgentSettings()
		}
	})
}

func (a *App) drawAgentSettings(c *ui.Context, t *ui.Theme) {
	p := &a.settings.agents
	if p.form != nil {
		c.OnWindowShortcut(0, ui.KeyEscape, func() {
			if !a.settingsDialogOpen() {
				a.goBackAgentSettings()
			}
		})
	}
	switch {
	case p.cfg == nil:
		panelError(c, t, "无法读取外部 Agent 配置", p.loadErr, "重新读取", a.loadAgentSettings)
		ui.Row(c).Justify(ui.Center).Padding(0, settingsPad, settingsPad).Children(func() {
			uiButton(c.Key("reveal-agents-config"), t, btnSecondary, folderIcon,
				revealLabel(), false, func() {
					if dir, err := config.Dir(); err == nil {
						mygo.Shell.ShowItemInFolder(filepath.Join(dir, config.AgentsFile))
					}
				})
		})
	case p.form != nil:
		a.drawAgentForm(c.Key(p.form), t, p.form)
	default:
		a.drawAgentList(c.Key("agents-list"), t, p)
	}
}

func (a *App) drawAgentList(c *ui.Context, t *ui.Theme, p *agentsPage) {
	if len(p.cfg.Agents) == 0 {
		ui.Column(c).Grow(1).MinHeight(0).Children(func() {
			panelEmptyActions(c, t, plugIcon, "尚未添加外部 Agent",
				"通过 ACP 协议接入其他 Agent，复用 Atlas 的工作区与检查器", func() {
					a.drawPresetMenuButton(c, t, p, btnPrimary)
					uiButton(c.Key("add-agent"), t, btnSecondary, plusIcon, "自定义添加…", false,
						func() { a.newAgentForm(nil) })
				})
		})
		return
	}
	settingsScroll(c, &p.scroll, func() {
		if p.hasEnabledExternal() {
			a.drawDefaultAgentSection(c, t, p)
		}
		settingSectionWith(c.Key("agent-items"), t, "Agent 列表", func() {
			a.drawPresetMenuButton(c, t, p, btnSecondary)
			uiButton(c.Key("add-agent"), t, btnSecondary, plusIcon, "添加 Agent…", false,
				func() { a.newAgentForm(nil) })
		}, func() {
			settingCardList(c, t, len(p.cfg.Agents),
				func(i int) any { return p.cfg.Agents[i].ID },
				func(i int) { a.drawAgentRow(c, t, p.cfg.Agents[i]) })
		})
		if p.saveErr != "" {
			ui.Text(c, p.saveErr).FontSize(captionSize).TextColor(t.Danger).Selectable()
		}
	})
}

func (a *App) drawDefaultAgentSection(c *ui.Context, t *ui.Theme, p *agentsPage) {
	options := []string{""}
	names := map[string]string{"": "Atlas（内置）"}
	for _, ag := range p.cfg.Agents {
		if ag.Enabled {
			options = append(options, ag.ID)
			names[ag.ID] = ag.Name
		}
	}
	settingSection(c.Key("default-agent-section"), t, "默认引擎", func() {
		settingCard(c.Key("default-agent-card"), t, func() {
			settingItem(c, t, "默认 Agent", "", func() {
				fieldSelect(c, t, "settings-default-agent", "默认 Agent", &p.pickDefault,
					options, func(id string) string { return cmp.Or(names[id], id) }, false,
					func() { a.chooseDefaultAgent(p.pickDefault) })
			})
		})
	})
}

func (a *App) drawPresetMenuButton(c *ui.Context, t *ui.Theme, p *agentsPage, variant btnVariant) {
	host := ui.Box(c.Key("preset-menu-host"))
	open := ui.Local(host, "open", func() bool { return false })
	host.Children(func() {
		m := ui.MenuBase(c, open)
		tr := m.Trigger.Height(controlHeightMD).Padding(0, space3).Radius(radiusSM).
			AlignItems(ui.Center).Gap(space1).Label("从预设添加")
		textColor := styleButton(tr, t, variant, false)
		chevronColor := t.TextMuted
		if variant == btnPrimary {
			chevronColor = textColor
		}
		tr.Children(func() {
			ui.Text(c, "从预设添加").FontSize(uiSize).TextColor(textColor).SingleLine()
			ui.Icon(c, chevronDownIcon).FontSize(iconSM).TextColor(chevronColor)
		})
		m.Popup(func(panel ui.Element) {
			popupPanel(panel, t).Margin(space1, 0, 0, 0).MinWidth(sidebarMin)
			for _, preset := range agentPresets {
				c.Key(preset.id)
				added := p.hasPreset(preset)
				item := popupItem(m.Item(), t).AlignItems(ui.Center).Gap(space2).Label(preset.name)
				item.OnClick(func() {
					*open = false
					a.newAgentForm(&preset)
				})
				item.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, preset.name).FontSize(uiSize).SingleLine()
						cmdLine := strings.TrimSpace(preset.command + " " +
							strings.Join(preset.args, " "))
						ui.Text(c, cmdLine).FontSize(captionSize).
							TextColor(t.TextMuted).SingleLine()
					})
					if added {
						ui.Text(c, "已添加").FontSize(captionSize).TextColor(t.TextMuted).
							SingleLine().Shrink(0)
					}
				})
			}
		})
	})
}

func (a *App) drawAgentRow(c *ui.Context, t *ui.Theme, ag config.AgentConfig) {
	cmdSummary := strings.TrimSpace(ag.Command + " " + strings.Join(ag.Args, " "))
	tip := ag.Name
	if cmdSummary != "" {
		tip += " · " + cmdSummary
	}
	row := modelSettingsRow(c.Key("agent-row-"+ag.ID), t, ag.Name, func() {
		a.editAgentForm(ag.ID)
	}).Tooltip(tip)
	row.Children(func() {
		drawModelRowTitle(c, ag.Name, cmdSummary)
		a.drawAgentStatusTag(c, t, ag.ID, ag.Enabled)
		enabled := ag.Enabled
		ui.Switch(c.Key("enable-"+ag.ID), &enabled).Label("启用 " + ag.Name).
			OnChange(func() { a.toggleAgentEnabled(ag.ID, enabled) })
		ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
	})
}

func (a *App) drawAgentStatusTag(c *ui.Context, t *ui.Theme, id string, enabled bool) {
	if !enabled {
		return
	}
	info, ok := a.agentInfo(id)
	if !ok {
		return
	}
	var text string
	var color ui.Color
	switch info.Status {
	case protocol.AgentReady:
		text, color = "运行中", t.Success
	case protocol.AgentStarting:
		text, color = "连接中", t.TextMuted
	case protocol.AgentAuthRequired:
		text, color = "需登录", t.Warning
	case protocol.AgentDisconnected, protocol.AgentError:
		text, color = "连接异常", t.Danger
	default:
		return
	}
	ui.Row(c).AlignItems(ui.Center).Gap(space1).Shrink(0).Children(func() {
		ui.Row(c).Size(statusDotSize, statusDotSize).Radius(statusDotSize / 2).Background(color)
		ui.Text(c, text).FontSize(captionSize).TextColor(color).SingleLine()
	})
}

func (a *App) drawAgentForm(c *ui.Context, t *ui.Theme, f *agentSettingsForm) {
	saveDisabled := f.editing && !f.dirty()
	if !a.settingsDialogOpen() && !saveDisabled {
		c.OnWindowShortcut(ui.Cmd, ui.KeyS, a.saveAgentForm)
		c.OnWindowShortcut(ui.Cmd, ui.KeyEnter, a.saveAgentForm)
	}
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		settingsScroll(c, &a.settings.agents.formScroll, func() {
			a.drawAgentBasicFields(c, t, f)
			a.drawAgentEnvSection(c, t, f)
			a.drawAgentTestSection(c, t, f)
		})
		var remove func()
		if f.editing {
			remove = func() { a.askDeleteAgent(f.originalID) }
		}
		saveLabel := "保存"
		if !f.editing {
			saveLabel = "添加 Agent"
		}
		settingsFormActions(c, t, saveLabel, "删除 Agent…",
			cmp.Or(f.err, a.settings.agents.saveErr), saveDisabled,
			remove, a.goBackAgentSettings, a.saveAgentForm)
	})
}

func (a *App) drawAgentBasicFields(c *ui.Context, t *ui.Theme, f *agentSettingsForm) {
	settingCard(c.Key("agent-fields"), t, func() {
		ui.Column(c).Padding(space3, space4).Gap(space3).Children(func() {
			settingFormField(c, t, "名称", f.nameErr, func() {
				uiTextField(c, t, "agent-name", &f.name, "例如：Claude Code", f.nameErr != "").
					Label("名称").AutoFocus().Grow(1).MinWidth(0).OnChange(func() {
					f.nameErr, f.err = "", ""
					a.syncAgentFormID()
				})
			})
			settingFormField(c, t, "标识", f.idErr, func() {
				field := uiTextField(c, t, "agent-id", &f.id,
					"小写字母、数字、- 或 _", f.idErr != "").
					Label("标识").Grow(1).MinWidth(0).Disabled(f.editing)
				if !f.editing {
					field.OnChange(func() {
						f.idEdited = true
						f.idErr, f.err = "", ""
					})
				}
			})
			settingFormField(c, t, "启动命令", f.cmdErr, func() {
				uiTextField(c, t, "agent-cmd", &f.command, "例如：npx 或 agy", f.cmdErr != "").
					Label("启动命令").Grow(1).MinWidth(0).OnChange(func() {
					f.cmdErr, f.err = "", ""
				})
			})
			settingFormFieldTop(c, t, "启动参数", f.argsErr, func() {
				uiTextArea(c, t, "agent-args", &f.argsText,
					"-y\n@agentclientprotocol/claude-agent-acp", f.argsErr != "").
					Padding(space1+1, space2).Label("启动参数").Lines(2, 5).OnChange(func() {
					f.argsErr, f.err = "", ""
				})
				ui.Text(c, "每行一个").FontSize(captionSize).TextColor(t.TextMuted)
			})
		})
	})
}

func (a *App) drawAgentEnvSection(c *ui.Context, t *ui.Theme, f *agentSettingsForm) {
	settingCollapsibleCard(c, t, "agent-env", &f.envOpen, "环境变量", f.envSummary(), func() {
		for i := range f.env {
			row := &f.env[i]
			rowID := row.id
			k := strings.TrimSpace(row.key)
			keyInvalid := f.envErr != "" &&
				(k == "" && row.value != "" || strings.ContainsAny(k, "=\x00"))
			valInvalid := f.envErr != "" && strings.ContainsRune(row.value, 0)
			ui.Row(c.Key(rowID)).AlignItems(ui.Center).Gap(space2).Children(func() {
				uiTextField(c, t, "env-k", &row.key, "变量名", keyInvalid).
					Label("环境变量名").Width(agentEnvKeyW).OnChange(func() {
					f.envErr, f.err = "", ""
				})
				valField := uiTextField(c, t, "env-v", &row.value, "变量值", valInvalid).
					Label("环境变量值").Grow(1).MinWidth(0).OnChange(func() {
					f.envErr, f.err = "", ""
				})
				if !row.visible {
					valField.Password()
				}
				glyph, tip := eyeIcon, "显示变量值"
				if row.visible {
					glyph, tip = eyeOffIcon, "隐藏变量值"
				}
				uiIconButton(c.Key("toggle-vis"), t, glyph, tip, controlHeightMD,
					row.visible, false, func() { row.visible = !row.visible })
				iconButton(c.Key("del-env"), t, trashIcon, "删除环境变量",
					controlHeightMD, func() {
						f.removeEnvRow(rowID)
						f.envErr, f.err = "", ""
					})
			})
		}
		if f.envErr != "" {
			ui.Text(c, f.envErr).FontSize(captionSize).TextColor(t.Danger)
		}
		ui.Row(c).Children(func() {
			uiButton(c.Key("add-env"), t, btnSecondary, plusIcon, "添加环境变量", false,
				func() { f.addEnvRow("", "") })
		})
	})
}

func (a *App) drawAgentTestSection(c *ui.Context, t *ui.Theme, f *agentSettingsForm) {
	settingCard(c.Key("agent-test-card"), t, func() {
		settingItemWith(c.Key("agent-test-row"), func() {
			ui.Text(c, "连接状态").FontSize(uiSize)
			switch {
			case f.test.running:
				ui.Row(c).AlignItems(ui.Center).Gap(space1).Children(func() {
					loading.Ring(c, loading.Options{Size: iconXS, Color: t.TextMuted})
					ui.Text(c, "正在探测…").FontSize(captionSize).TextColor(t.TextMuted)
				})
			case f.test.ok && f.test.summary != "":
				ui.Text(c, f.test.summary).FontSize(captionSize).TextColor(t.Success).Selectable()
			case f.test.errText != "":
				ui.Text(c, f.test.errText).FontSize(captionSize).TextColor(t.Danger).Selectable()
			}
		}, func() {
			label := "测试连接"
			switch {
			case f.test.running:
				label = "测试中…"
			case f.test.ok || f.test.errText != "":
				label = "重新测试"
			}
			uiButton(c.Key("test-agent"), t, btnSecondary, nil, label,
				f.test.running, a.testAgentForm).Shrink(0)
		})
	})
}

func (a *App) confirmAgentSettingsAction(c *ui.Context) {
	p := &a.settings.agents
	if a.settings.category != categoryAgents || a.settings.closeConfirmOpen {
		return
	}
	if p.leaveOpen {
		if confirmDialog(c, "agents-leave-confirm", &p.leaveOpen,
			"放弃未保存的更改？", "离开当前表单将丢弃尚未保存的外部 Agent 配置",
			"放弃更改", true) {
			p.form = nil
			a.settings.category, a.settings.navCategory = p.nextCategory, p.nextCategory
		}
		return
	}
	if p.deleteOpen {
		msg := "删除后将停止该 Agent 进程，已有外部会话记录不再显示"
		if p.cfg != nil && p.cfg.DefaultAgent == p.deleteID {
			msg = "该 Agent 当前为默认 Agent，删除后默认 Agent 将回退为内置 Atlas"
		}
		title := "删除外部 Agent“" + p.agentName(p.deleteID) + "”？"
		if confirmDialog(c, "agents-delete-confirm", &p.deleteOpen,
			title, msg, "删除 Agent", true) {
			a.deleteAgent(p.deleteID)
		}
	}
}
