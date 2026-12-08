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
	if p.form == nil {
		ui.Text(c, "外部 Agent").FontSize(headingSize).Bold()
		return
	}
	width, _ := c.Size()
	room := (width - settingsNavW - 2*settingsPad) / 2
	path := []string{"外部 Agent", fitModelBreadcrumb(c, p.form.title(), room)}
	ui.Breadcrumbs(c.Key("agents-title"), path, &p.crumb).MarginStart(-c.Theme().Space(1.5)).
		Label("外部 Agent 路径").Tooltip(p.form.title()).FontSize(headingSize).Bold().
		OnChange(func() {
			if p.crumb == 0 {
				a.goBackAgentSettings()
			}
		})
}

func (a *App) drawAgentSettings(c *ui.Context, t *ui.Theme) {
	p := &a.settings.agents
	if p.form != nil {
		c.OnShortcut(0, ui.KeyEscape, func() {
			if !p.leaveOpen && !p.deleteOpen && !a.settings.closeConfirmOpen {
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
	modelSettingsScroll(c, &p.scroll, func() {
		a.drawDefaultAgentCard(c, t, p)
		if len(p.cfg.Agents) == 0 {
			panelEmptyActions(c, t, plugIcon, "尚未添加外部 Agent",
				"通过 ACP 协议接入其他 Agent，复用 Atlas 的工作区与检查器", func() {
					a.drawPresetMenuButton(c, t)
					uiButton(c.Key("add-agent"), t, btnSecondary, plusIcon, "添加 Agent…", false,
						func() { a.newAgentForm(nil) })
				})
		} else {
			ui.Column(c.Key("agent-items")).Gap(space2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(0, space1).Children(func() {
					ui.Text(c, "Agent 列表").FontSize(captionSize).TextColor(t.TextMuted).Grow(1)
					a.drawPresetMenuButton(c, t)
					uiButton(c.Key("add-agent"), t, btnSecondary, plusIcon, "添加 Agent…", false,
						func() { a.newAgentForm(nil) })
				})
				settingCard(c, t, func() {
					for i, ag := range p.cfg.Agents {
						if i > 0 {
							ui.Divider(c.Key([2]string{"before-agent", ag.ID}))
						}
						a.drawAgentRow(c, t, ag)
					}
				})
			})
		}
		if p.saveErr != "" {
			ui.Text(c, p.saveErr).FontSize(captionSize).TextColor(t.Danger).Selectable()
		}
	})
}

func (a *App) drawDefaultAgentCard(c *ui.Context, t *ui.Theme, p *agentsPage) {
	options := []string{""}
	names := map[string]string{"": "Atlas（内置）"}
	for _, ag := range p.cfg.Agents {
		if ag.Enabled {
			options = append(options, ag.ID)
			names[ag.ID] = ag.Name
		}
	}
	settingCard(c.Key("default-agent-card"), t, func() {
		settingItem(c, t, "默认 Agent", "新建会话时默认选用的 Agent", func() {
			fieldSelect(c, t, "settings-default-agent", "默认 Agent", &p.pickDefault,
				options, func(id string) string { return cmp.Or(names[id], id) }, false,
				func() { a.chooseDefaultAgent(p.pickDefault) })
		})
	})
}

func (a *App) drawPresetMenuButton(c *ui.Context, t *ui.Theme) {
	host := ui.Box(c.Key("preset-menu-host"))
	open := ui.Local(host, "open", func() bool { return false })
	host.Children(func() {
		m := ui.MenuBase(c, open)
		tr := m.Trigger.Height(controlHeightMD).Padding(0, space3).Radius(radiusSM).
			AlignItems(ui.Center).Gap(space1).Label("从预设添加").
			Background(fillSubtle(t)).Border(1, borderDefault(t))
		if tr.Pressed() {
			tr.Background(fillPressed(t))
		} else if tr.Hovered() {
			tr.Background(fillHover(t))
		}
		tr.Children(func() {
			ui.Text(c, "从预设添加").FontSize(uiSize).SingleLine()
			ui.Icon(c, chevronDownIcon).FontSize(iconSM).TextColor(t.TextMuted)
		})
		m.Popup(func(panel ui.Element) {
			popupPanel(panel, t).Margin(space1, 0, 0, 0).MinWidth(sidebarMin)
			for _, preset := range agentPresets {
				p := preset
				c.Key(p.id)
				item := popupItem(m.Item(), t).AlignItems(ui.Center).Gap(space2).Label(p.name)
				item.OnClick(func() {
					*open = false
					a.newAgentForm(&p)
				})
				item.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, p.name).FontSize(uiSize).SingleLine()
						cmdLine := strings.TrimSpace(p.command + " " + strings.Join(p.args, " "))
						ui.Text(c, cmdLine).FontSize(captionSize).
							TextColor(t.TextMuted).SingleLine()
					})
				})
			}
		})
	})
}

func (a *App) drawAgentRow(c *ui.Context, t *ui.Theme, ag config.AgentConfig) {
	cmdSummary := strings.TrimSpace(ag.Command + " " + strings.Join(ag.Args, " "))
	ui.Row(c.Key("agent-row-"+ag.ID)).AlignItems(ui.Center).Gap(space2).
		Padding(0, space4, 0, 0).MinHeight(formRowMinHeight).Children(func() {
		btn := quietButton(c.Key("open"), t, ag.Name, func() { a.editAgentForm(ag.ID) }).
			Grow(1).MinWidth(0).Justify(ui.Start).
			Padding(space2, space2, space2, space4).Gap(space2)
		btn.Children(func() {
			drawModelRowTitle(c, ag.Name, cmdSummary)
			a.drawAgentStatusTag(c, t, ag.ID, ag.Enabled)
			ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		})
		enabled := ag.Enabled
		ui.Switch(c.Key("enable-"+ag.ID), &enabled).Label("启用 " + ag.Name).
			OnChange(func() { a.toggleAgentEnabled(ag.ID, enabled) })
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
		ui.Row(c).Size(statusDotSize, statusDotSize).Radius(radiusXS).Background(color)
		ui.Text(c, text).FontSize(captionSize).TextColor(color).SingleLine()
	})
}

func (a *App) drawAgentForm(c *ui.Context, t *ui.Theme, f *agentSettingsForm) {
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		modelSettingsScroll(c, nil, func() {
			settingCard(c, t, func() {
				ui.Column(c).Padding(space3, space4).Gap(space3).Children(func() {
					uiFormRow(c, "名称", func() {
						uiTextField(c, t, "agent-name", &f.name, "例如：Claude Code", false).
							Label("名称").AutoFocus().Grow(1).MinWidth(0).OnChange(func() {
							f.err = ""
							a.syncAgentFormID()
						})
					})
					uiFormRow(c, "标识", func() {
						field := uiTextField(c, t, "agent-id", &f.id,
							"小写字母、数字、- 或 _", false).
							Label("标识").Grow(1).MinWidth(0).Disabled(f.editing)
						if !f.editing {
							field.OnChange(func() {
								f.idEdited = true
								f.err = ""
							})
						}
					})
					uiFormRow(c, "命令", func() {
						uiTextField(c, t, "agent-cmd", &f.command,
							"例如：npx 或 agy", false).
							Label("命令").Grow(1).MinWidth(0).OnChange(func() { f.err = "" })
					})
					uiFormBlock(c, "参数（每行一个）", func() {
						uiTextArea(c, t, "agent-args", &f.argsText,
							"-y\n@agentclientprotocol/claude-agent-acp", false).
							Label("参数").Lines(2, 5).OnChange(func() { f.err = "" })
					})
				})
			})
			a.drawAgentEnvSection(c, t, f)
			a.drawAgentTestSection(c, t, f)
		})
		var extra func()
		if f.editing {
			extra = func() {
				uiButton(c.Key("delete-agent"), t, btnGhost, trashIcon, "删除 Agent…", false,
					func() { a.askDeleteAgent(f.originalID) })
			}
		}
		errMsg := cmp.Or(f.err, a.settings.agents.saveErr)
		dialogActions(c, t, errMsg, "保存", extra, a.goBackAgentSettings, a.saveAgentForm)
	})
}

func (a *App) drawAgentEnvSection(c *ui.Context, t *ui.Theme, f *agentSettingsForm) {
	settingCard(c.Key("agent-env-card"), t, func() {
		p := ui.CollapsibleBase(c.Key("agent-env-collapse"), &f.envOpen)
		tr := p.Trigger.AlignItems(ui.Center).Gap(space2).Padding(space3, space4).Label("环境变量")
		if tr.Hovered() {
			tr.Background(fillHover(t))
		}
		tr.Children(func() {
			ui.Text(c, "环境变量").FontSize(uiSize).Grow(1)
			ui.Text(c, "在登录 shell 基础上追加或覆盖").FontSize(captionSize).TextColor(t.TextMuted)
			ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).
				Rotate(90 * p.Progress())
		})
		p.Panel(func() {
			ui.Column(c).Padding(0, space4, space3).Gap(space2).Children(func() {
				for i := range f.env {
					row := &f.env[i]
					rowID := row.id
					ui.Row(c.Key(rowID)).AlignItems(ui.Center).Gap(space2).Children(func() {
						uiTextField(c, t, "env-k", &row.key, "变量名", false).
							Label("环境变量名").Width(agentEnvKeyW)
						valField := uiTextField(c, t, "env-v", &row.value, "变量值", false).
							Label("环境变量值").Grow(1).MinWidth(0)
						if !row.visible {
							valField.Password()
						}
						glyph, tip := eyeIcon, "显示变量值"
						if row.visible {
							glyph, tip = eyeOffIcon, "隐藏变量值"
						}
						iconButton(c.Key("toggle-vis"), t, glyph, tip, controlHeightMD, func() {
							row.visible = !row.visible
						})
						iconButton(c.Key("del-env"), t, trashIcon, "删除环境变量",
							controlHeightMD, func() { f.removeEnvRow(rowID) })
					})
				}
				ui.Row(c).Children(func() {
					uiButton(c.Key("add-env"), t, btnSecondary, plusIcon, "添加环境变量", false,
						func() { f.addEnvRow("", "") })
				})
			})
		})
	})
}

func (a *App) drawAgentTestSection(c *ui.Context, t *ui.Theme, f *agentSettingsForm) {
	ui.Row(c.Key("agent-test-row")).AlignItems(ui.Center).Gap(space3).Padding(0, space1).
		Children(func() {
			uiButton(c.Key("test-agent"), t, btnSecondary, plugIcon, "测试连接",
				f.test.running, a.testAgentForm)
			switch {
			case f.test.running:
				loading.Ring(c, loading.Options{Size: iconSM, Color: t.TextMuted})
				ui.Text(c, "正在探测 ACP 能力…").FontSize(captionSize).TextColor(t.TextMuted)
			case f.test.ok && f.test.summary != "":
				ui.Text(c, f.test.summary).FontSize(captionSize).TextColor(t.Success).
					Grow(1).MinWidth(0).Selectable()
			case f.test.errText != "":
				ui.Text(c, f.test.errText).FontSize(captionSize).TextColor(t.Danger).
					Grow(1).MinWidth(0).Selectable()
			}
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
		if confirmDialog(c, "agents-delete-confirm", &p.deleteOpen,
			"删除这个外部 Agent？", msg, "删除 Agent", true) {
			a.deleteAgent(p.deleteID)
		}
	}
}
