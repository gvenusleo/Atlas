package gui

import (
	"cmp"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

type agentViewKey struct {
	hasCfg bool
	form   *agentSettingsForm
	empty  bool
}

func (a *App) drawAgentSettingsTitle() {
	c := ui.Current()
	p := &a.settings.agents
	settingsSubTitle("agents-title", "外部 Agent 路径",
		func() []string {
			_ = a.settingsRev.Get()
			path := []string{"外部 Agent"}
			if p.form != nil {
				path = append(path, fitBreadcrumb(c, p.form.title(), settingsBreadcrumbRoom(c)))
			}
			return path
		},
		func() string {
			_ = a.settingsRev.Get()
			if p.form != nil {
				raw := p.form.title()
				if fitBreadcrumb(c, raw, settingsBreadcrumbRoom(c)) != raw {
					return raw
				}
			}
			return ""
		},
		func(crumb int) {
			if crumb == 0 {
				a.goBackAgentSettings()
			}
		},
	)
}

func (a *App) drawAgentSettings() {
	p := &a.settings.agents
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !a.settingsDialogOpen() && p.form != nil {
			a.goBackAgentSettings()
		}
	})
	ui.DynamicOn(func() agentViewKey {
		_ = a.settingsRev.Get()
		return agentViewKey{
			hasCfg: p.cfg != nil,
			form:   p.form,
			empty:  p.cfg != nil && len(p.cfg.Agents) == 0,
		}
	}, func(k agentViewKey) {
		switch {
		case !k.hasCfg:
			panelError("无法读取外部 Agent 配置", func() string {
				_ = a.settingsRev.Get()
				return p.loadErr
			}, "重新读取", a.loadAgentSettings)
			ui.Row().Style(s.Justify(s.Center), s.Padding(0, settingsPad, settingsPad)).Children(func() {
				uiButton(btnSecondary, folderIcon, revealLabel(), false, func() {
					if dir, err := config.Dir(); err == nil {
						mygo.Shell.ShowItemInFolder(filepath.Join(dir, config.AgentsFile))
					}
				})
			})
		case k.form != nil:
			a.drawAgentForm(k.form)
		default:
			a.drawAgentList(p, k.empty)
		}
	})
}

func (a *App) drawAgentList(p *agentsPage, empty bool) {
	if empty {
		ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			panelEmptyActions(plugIcon, "尚未添加外部 Agent",
				"通过 ACP 协议接入其他 Agent，复用 Atlas 的工作区与检查器", func() {
					a.drawPresetMenuButton(p, btnPrimary)
					uiButton(btnSecondary, plusIcon, "自定义添加…", false,
						func() { a.newAgentForm(nil) })
				})
		})
		return
	}
	settingsScroll(p.scroll, func() {
		ui.Show(func() bool {
			_ = a.settingsRev.Get()
			return p.hasEnabledExternal()
		}, func() {
			a.drawDefaultAgentSection(p)
		})
		settingSectionWith("Agent 列表", func() {
			a.drawPresetMenuButton(p, btnSecondary)
			uiButton(btnSecondary, plusIcon, "添加 Agent…", false,
				func() { a.newAgentForm(nil) })
		}, func() {
			ids := ui.NewMemoFunc(func() []string {
				_ = a.settingsRev.Get()
				out := make([]string, len(p.cfg.Agents))
				for i, ag := range p.cfg.Agents {
					out[i] = ag.ID
				}
				return out
			}, nil)
			ui.Column().Style(settingsCardStyle).Children(func() {
				ui.For(ids, func(id string) string { return id }, func(id string) {
					wrap := ui.Column().Key(id).Style(s.When(func() bool {
						list := ids.Get()
						return len(list) > 0 && list[0] != id
					}, topSubtleBorderStyle))
					wrap.Children(func() { a.drawAgentRowByID(p, id) })
				})
			})
		})
		ui.Show(func() bool {
			_ = a.settingsRev.Get()
			return p.saveErr != ""
		}, func() {
			ui.Text(func() string {
				_ = a.settingsRev.Get()
				return p.saveErr
			}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger)).Selectable()
		})
	})
}

func (a *App) drawDefaultAgentSection(p *agentsPage) {
	settingSection("默认引擎", func() {
		settingCard(func() {
			settingItem("默认 Agent", "", func() {
				fieldSelect("settings-default-agent", "默认 Agent", p.pickDefault,
					func() []string {
						_ = a.settingsRev.Get()
						options := []string{""}
						for _, ag := range p.cfg.Agents {
							if ag.Enabled {
								options = append(options, ag.ID)
							}
						}
						return options
					},
					func(id string) string {
						if id == "" {
							return "Atlas（内置）"
						}
						return p.agentName(id)
					},
					false,
					func() { a.chooseDefaultAgent(p.pickDefault.Peek()) })
			})
		})
	})
}

func (a *App) drawPresetMenuButton(p *agentsPage, variant btnVariant) {
	open := ui.NewSignal(false)
	m := ui.MenuBase(open)
	chevronColor := s.Palette.TextMuted
	if variant == btnPrimary {
		chevronColor = s.Palette.AccentText
	}
	m.Trigger.Key("preset-menu-trigger").
		Style(btnBaseStyle, btnVariantStyles[variant], s.Gap(space1)).
		Label("从预设添加").Children(func() {
		ui.Text("从预设添加").Style(s.FontSize(uiSize), s.SingleLine(true))
		ui.Icon(chevronDownIcon).Style(s.FontSize(iconSM), s.TextColor(chevronColor))
	})
	m.Popup(func(panel ui.Element) {
		popupPanel(panel).Style(s.MinWidth(sidebarMin))
		for _, preset := range agentPresets {
			added := p.hasPreset(preset)
			item := popupItem(m.Item()).Key(preset.id).
				Style(s.Align(s.Center), s.Gap(space2)).Label(preset.name)
			item.OnClick(func() {
				open.Set(false)
				a.newAgentForm(&preset)
			})
			item.Children(func() {
				agentIconSlot(agentPresetIcon(preset), iconSM, iconXS)
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(preset.name).Style(s.FontSize(uiSize), s.SingleLine(true))
					cmdLine := strings.TrimSpace(preset.command + " " +
						strings.Join(preset.args, " "))
					ui.Text(cmdLine).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true),
					)
				})
				if added {
					ui.Text("已添加").Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.NoShrink(true),
					)
				}
			})
		}
	})
}

func (a *App) drawAgentRowByID(p *agentsPage, id string) {
	find := func() (config.AgentConfig, bool) {
		if p.cfg == nil {
			return config.AgentConfig{}, false
		}
		for _, ag := range p.cfg.Agents {
			if ag.ID == id {
				return ag, true
			}
		}
		return config.AgentConfig{}, false
	}
	initAg, ok := find()
	if !ok {
		return
	}
	enabled := ui.NewSignal(initAg.Enabled)
	ui.Watch(func() bool {
		_ = a.settingsRev.Get()
		cur, ok := find()
		return ok && cur.Enabled
	}, func(v, _ bool) {
		if enabled.Peek() != v {
			enabled.Set(v)
		}
	})
	nameFn := func() string {
		_ = a.settingsRev.Get()
		ag, _ := find()
		return ag.Name
	}
	cmdFn := func() string {
		_ = a.settingsRev.Get()
		ag, _ := find()
		return strings.TrimSpace(ag.Command + " " + strings.Join(ag.Args, " "))
	}
	tipFn := func() string {
		name, cmd := nameFn(), cmdFn()
		if cmd != "" {
			return name + " · " + cmd
		}
		return name
	}
	iconFn := func() *ui.SVG {
		_ = a.settingsRev.Get()
		ag, ok := find()
		if !ok {
			return acpAgentIcon
		}
		return agentConfigIcon(ag)
	}
	row := ui.ButtonBase().Style(modelSettingsRowStyle).
		Label(nameFn).Tooltip(tipFn).OnClick(func() { a.editAgentForm(id) })
	row.Children(func() {
		agentIconSlot(iconFn, iconMD, iconSM)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space1/2)).Children(func() {
			ui.Text(nameFn).Style(s.FontSize(uiSize), s.SingleLine(true))
			ui.Show(func() bool { return cmdFn() != "" }, func() {
				ui.Text(cmdFn).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
		})
		ui.Show(enabled, func() {
			a.drawAgentStatusTag(id, true)
		})
		ui.Switch(enabled, "").Key("enable-" + id).Label(func() string { return "启用 " + nameFn() }).
			OnChange(func() { a.toggleAgentEnabled(id, enabled.Peek()) })
		ui.Icon(chevronIcon).Style(
			s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
	})
}

func (a *App) drawAgentStatusTag(id string, enabled bool) {
	if !enabled {
		return
	}
	ui.Dynamic(func() {
		_ = a.agentsRev.Get()
		info, ok := a.agentInfo(id)
		if !ok {
			return
		}
		var text string
		var color s.Color
		switch info.Status {
		case protocol.AgentReady:
			text, color = "运行中", s.Palette.Success
		case protocol.AgentStarting:
			text, color = "连接中", s.Palette.TextMuted
		case protocol.AgentAuthRequired:
			text, color = "需登录", s.Palette.Warning
		case protocol.AgentDisconnected, protocol.AgentError:
			text, color = "连接异常", s.Palette.Danger
		default:
			return
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(space1), s.NoShrink(true)).Children(func() {
			ui.Row().Style(
				s.Width(statusDotSize), s.Height(statusDotSize),
				s.Radius(statusDotSize/2), s.Background(color),
			)
			ui.Text(text).Style(
				s.FontSize(captionSize), s.TextColor(color), s.SingleLine(true),
			)
		})
	})
}

func (a *App) drawAgentForm(f *agentSettingsForm) {
	saveDisabled := func() bool { return f.editing && !f.dirty() }
	trySave := func() {
		if !a.settingsDialogOpen() && !saveDisabled() {
			a.saveAgentForm()
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, trySave)
	ui.Shortcut(ui.Cmd, ui.KeyEnter, trySave)

	ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		settingsScroll(a.settings.agents.formScroll, func() {
			a.drawAgentBasicFields(f)
			a.drawAgentEnvSection(f)
			a.drawAgentTestSection(f)
		})
		var remove func()
		if f.editing {
			remove = func() { a.askDeleteAgent(f.originalID) }
		}
		saveLabel := "保存"
		if !f.editing {
			saveLabel = "添加 Agent"
		}
		settingsFormActions(saveLabel, "删除 Agent…", func() string {
			_ = f.rev.Get()
			_ = a.settingsRev.Get()
			return cmp.Or(f.err, a.settings.agents.saveErr)
		}, saveDisabled, remove, a.goBackAgentSettings, a.saveAgentForm)
	})
}

func (a *App) drawAgentBasicFields(f *agentSettingsForm) {
	settingCard(func() {
		ui.Column().Style(s.Padding(space3, space4), s.Gap(space3)).Children(func() {
			settingFormField("名称", func() string {
				_ = f.rev.Get()
				return f.nameErr
			}, func() {
				uiTextField("agent-name", f.name, "例如：Claude Code", func() bool {
					_ = f.rev.Get()
					return f.nameErr != ""
				}).Label("名称").AutoFocus().Style(s.Grow(1), s.MinWidth(0)).OnChange(func() {
					f.nameErr, f.err = "", ""
					bump(f.rev)
					a.syncAgentFormID()
				})
			})
			settingFormField("标识", func() string {
				_ = f.rev.Get()
				return f.idErr
			}, func() {
				field := uiTextField("agent-id", f.id, "小写字母、数字、- 或 _", func() bool {
					_ = f.rev.Get()
					return f.idErr != ""
				}).Label("标识").Style(s.Grow(1), s.MinWidth(0)).Disabled(f.editing)
				if !f.editing {
					field.OnChange(func() {
						f.idEdited = true
						f.idErr, f.err = "", ""
						bump(f.rev)
					})
				}
			})
			settingFormField("启动命令", func() string {
				_ = f.rev.Get()
				return f.cmdErr
			}, func() {
				uiTextField("agent-cmd", f.command, "例如：npx 或 agy", func() bool {
					_ = f.rev.Get()
					return f.cmdErr != ""
				}).Label("启动命令").Style(s.Grow(1), s.MinWidth(0)).OnChange(func() {
					f.cmdErr, f.err = "", ""
					bump(f.rev)
				})
			})
			settingFormFieldTop("启动参数", func() string {
				_ = f.rev.Get()
				return f.argsErr
			}, func() {
				uiTextArea("agent-args", f.argsText,
					"-y\n@agentclientprotocol/claude-agent-acp", func() bool {
						_ = f.rev.Get()
						return f.argsErr != ""
					}).Lines(2, 5).Label("启动参数").
					Style(s.Padding(space1+1, space2)).OnChange(func() {
					f.argsErr, f.err = "", ""
					bump(f.rev)
				})
				ui.Text("每行一个").Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

func (a *App) drawAgentEnvSection(f *agentSettingsForm) {
	settingCollapsibleCard("agent-env", f.envOpen, "环境变量", f.envSummary, func() {
		ui.For(f.env, func(e *envEntry) int { return e.id }, func(row *envEntry) {
			rowID := row.id
			keyInvalid := func() bool {
				_ = f.rev.Get()
				if f.envErr == "" {
					return false
				}
				k := strings.TrimSpace(row.key.Get())
				return k == "" && row.value.Get() != "" || strings.ContainsAny(k, "=\x00")
			}
			valInvalid := func() bool {
				_ = f.rev.Get()
				return f.envErr != "" && strings.ContainsRune(row.value.Get(), 0)
			}
			ui.Row().Key(rowID).Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
				uiTextField("env-k", row.key, "变量名", keyInvalid).
					Label("环境变量名").Style(s.Width(agentEnvKeyW)).OnChange(func() {
					f.envErr, f.err = "", ""
					bump(f.rev)
				})
				uiTextField("env-v", row.value, "变量值", valInvalid).
					Password(func() bool { return !row.visible.Get() }).
					Label("环境变量值").Style(s.Grow(1), s.MinWidth(0)).OnChange(func() {
					f.envErr, f.err = "", ""
					bump(f.rev)
				})
				uiIconButton(
					func() *ui.SVG {
						if row.visible.Get() {
							return eyeOffIcon
						}
						return eyeIcon
					},
					func() string {
						if row.visible.Get() {
							return "隐藏变量值"
						}
						return "显示变量值"
					},
					controlHeightMD, row.visible, false,
					func() { row.visible.Set(!row.visible.Peek()) },
				)
				iconButton(trashIcon, "删除环境变量", controlHeightMD, func() {
					f.removeEnvRow(rowID)
					f.envErr, f.err = "", ""
					bump(f.rev)
				})
			})
		})
		ui.Show(func() bool {
			_ = f.rev.Get()
			return f.envErr != ""
		}, func() {
			ui.Text(func() string {
				_ = f.rev.Get()
				return f.envErr
			}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
		})
		ui.Row().Children(func() {
			uiButton(btnSecondary, plusIcon, "添加环境变量", false,
				func() { f.addEnvRow("", "") })
		})
	})
}

func (a *App) drawAgentTestSection(f *agentSettingsForm) {
	settingCard(func() {
		settingItemWith(func() {
			ui.Text("连接状态").Style(s.FontSize(uiSize))
			ui.Dynamic(func() {
				_ = f.rev.Get()
				switch {
				case f.test.running:
					ui.Row().Style(s.Align(s.Center), s.Gap(space1)).Children(func() {
						loading.Ring(loading.Options{Size: iconXS, Color: s.Palette.TextMuted})
						ui.Text("正在探测…").Style(
							s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
						)
					})
				case f.test.ok && f.test.summary != "":
					ui.Text(f.test.summary).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.Success),
					).Selectable()
				case f.test.errText != "":
					ui.Text(f.test.errText).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
					).Selectable()
				}
			})
		}, func() {
			uiButton(btnSecondary, nil, func() string {
				_ = f.rev.Get()
				switch {
				case f.test.running:
					return "测试中…"
				case f.test.ok || f.test.errText != "":
					return "重新测试"
				default:
					return "测试连接"
				}
			}, func() bool {
				_ = f.rev.Get()
				return f.test.running
			}, a.testAgentForm).Style(s.NoShrink(true))
		})
	})
}

func (a *App) confirmAgentSettingsAction() {
	p := &a.settings.agents
	confirmDialog("agents-leave-confirm", p.leaveOpen,
		"放弃未保存的更改？", "离开当前表单将丢弃尚未保存的外部 Agent 配置",
		"放弃更改", true,
		func() {
			p.form = nil
			a.settings.setCategory(p.nextCategory)
			a.bumpSettings()
		},
	)
	confirmDialog("agents-delete-confirm", p.deleteOpen,
		func() string {
			_ = a.settingsRev.Get()
			return "删除外部 Agent“" + p.agentName(p.deleteID) + "”？"
		},
		func() string {
			_ = a.settingsRev.Get()
			if p.cfg != nil && p.cfg.DefaultAgent == p.deleteID {
				return "该 Agent 当前为默认 Agent，删除后默认 Agent 将回退为内置 Atlas"
			}
			return "删除后将停止该 Agent 进程，已有外部会话记录不再显示"
		},
		"删除 Agent", true,
		func() { a.deleteAgent(p.deleteID) },
	)
}

// agentIconSlot 在定宽居中槽内绘制单色 Agent 图标，以便与同列 Lucide 图标对齐且体量一致。
func agentIconSlot[V ui.SVGValue](svg V, slot, glyph float32) {
	ui.Row().Style(
		s.Width(slot), s.Height(slot), s.NoShrink(true),
		s.Justify(s.Center), s.Align(s.Center),
	).Children(func() {
		ui.Icon(svg).Style(s.FontSize(glyph), s.TextColor(s.Palette.TextMuted))
	})
}
