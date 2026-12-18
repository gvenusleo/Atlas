package desktop

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
)

func (f *providerSettingsForm) title() string {
	if f.orig == "" {
		return "添加服务"
	}
	return "连接设置"
}

func (f *modelSettingsForm) title() string {
	if f.origID == "" {
		return "添加模型"
	}
	return "编辑模型"
}

func (a *App) drawProviderForm(f *providerSettingsForm) {
	saveDisabled := func() bool { return f.orig != "" && !f.dirty() }
	trySave := func() {
		if !a.settingsDialogOpen() && !saveDisabled() {
			a.saveProvider()
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, trySave)
	ui.Shortcut(ui.Cmd, ui.KeyEnter, trySave)

	ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		settingsScroll(a.settings.models.formScroll, func() {
			a.drawProviderFields(f)
			ui.Show(func() bool {
				return f.orig != "" && f.orig != strings.TrimSpace(f.name.Get()) &&
					a.countModelTasks(f.orig, "") > 0
			}, func() {
				drawModelFormMessage(s.Palette.Warning, "修改服务名称后，引用此服务的定时任务需重新选择模型")
			})
		})
		var remove func()
		if f.orig != "" {
			remove = a.requestProviderDeletion
		}
		label := "保存"
		if f.orig == "" {
			label = "添加服务"
		}
		settingsFormActions(label, "删除服务…", func() string {
			_ = f.rev.Get()
			_ = a.settingsRev.Get()
			return cmp.Or(f.err, a.settings.models.saveErr)
		}, saveDisabled, remove, a.goBackModelSettings, a.saveProvider)
	})
}

func (a *App) drawProviderFields(f *providerSettingsForm) {
	clearErr := func(fieldErr *string) func() {
		return func() {
			if fieldErr != nil {
				*fieldErr = ""
			}
			f.err, a.settings.models.saveErr = "", ""
			bump(f.rev)
		}
	}
	settingCard(func() {
		ui.Column().Style(s.Gap(space3), s.Padding(space3, space4)).Children(func() {
			settingFormField("服务名称", func() string {
				_ = f.rev.Get()
				return f.nameErr
			}, func() {
				uiTextField("provider-name", f.name, "例如：OpenAI", func() bool {
					_ = f.rev.Get()
					return f.nameErr != ""
				}).Label("服务名称").AutoFocus().Style(s.Grow(1), s.MinWidth(0)).
					OnChange(clearErr(&f.nameErr))
			})
			if len(f.apis) > 1 {
				uiFormRow("接口协议", func() {
					fieldSelect("provider-api", "接口协议", f.api,
						func() []config.WireAPI { return f.apis },
						wireAPIName, false, clearErr(nil))
				})
			}
			settingFormField("接口地址", func() string {
				_ = f.rev.Get()
				return f.urlErr
			}, func() {
				uiTextField("provider-url", f.baseURL, "", func() bool {
					_ = f.rev.Get()
					return f.urlErr != ""
				}).Placeholder(func() string {
					return wireAPIDefaultURL(f.api.Get())
				}).Label("接口地址").Style(s.Grow(1), s.MinWidth(0)).
					OnChange(clearErr(&f.urlErr))
			})
			settingFormField("API Key", func() string {
				_ = f.rev.Get()
				return f.keyErr
			}, func() {
				drawProviderKey(f, clearErr(&f.keyErr))
			})
		})
	})
}

func drawProviderKey(f *providerSettingsForm, onChange func()) {
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1)).Children(func() {
		uiTextField("provider-key", f.key, "输入 API Key", func() bool {
			_ = f.rev.Get()
			return f.keyErr != ""
		}).Password(func() bool { return !f.showKey.Get() }).
			Label("API Key").Style(s.Grow(1), s.MinWidth(0)).OnChange(onChange)
		uiIconButton(
			func() *ui.SVG {
				if f.showKey.Get() {
					return eyeOffIcon
				}
				return eyeIcon
			},
			func() string {
				if f.showKey.Get() {
					return "隐藏 API Key"
				}
				return "显示 API Key"
			},
			controlHeightMD, f.showKey, false,
			func() { f.showKey.Set(!f.showKey.Peek()) },
		).Style(s.NoShrink(true))
	})
}

func (a *App) drawModelForm(f *modelSettingsForm) {
	saveDisabled := func() bool { return f.origID != "" && !f.dirty() }
	trySave := func() {
		if !a.settingsDialogOpen() && !saveDisabled() {
			a.saveModel()
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, trySave)
	ui.Shortcut(ui.Cmd, ui.KeyEnter, trySave)

	clearErr := func(fieldErr *string) func() {
		return func() {
			if fieldErr != nil {
				*fieldErr = ""
			}
			f.err, a.settings.models.saveErr = "", ""
			bump(f.rev)
		}
	}
	ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		settingsScroll(a.settings.models.formScroll, func() {
			drawModelIdentityFields(f, clearErr)
			drawModelCapabilities(f, clearErr)
			ui.Show(func() bool {
				return f.origID != "" && f.origID != strings.TrimSpace(f.id.Get()) &&
					a.countModelTasks(f.provider, f.origID) > 0
			}, func() {
				drawModelFormMessage(s.Palette.Warning, "修改模型 ID 后，引用此模型的定时任务需重新选择模型")
			})
		})
		var remove func()
		if f.origID != "" {
			remove = a.requestModelDeletion
		}
		deleteLabel := func() string {
			if f.origID != "" && (a.modelDeletionImpact(f.provider, f.origID) != "" || f.dirty()) {
				return "删除模型…"
			}
			return "删除模型"
		}
		label := "保存"
		if f.origID == "" {
			label = "添加模型"
		}
		settingsFormActions(label, deleteLabel, func() string {
			_ = f.rev.Get()
			_ = a.settingsRev.Get()
			return cmp.Or(f.err, a.settings.models.saveErr)
		}, saveDisabled, remove, a.goBackModelSettings, a.saveModel)
	})
}

func drawModelIdentityFields(
	f *modelSettingsForm, clearErr func(*string) func(),
) {
	settingCard(func() {
		ui.Column().Style(s.Gap(space3), s.Padding(space3, space4)).Children(func() {
			settingFormField("模型 ID", func() string {
				_ = f.rev.Get()
				return f.idErr
			}, func() {
				uiTextField("model-id", f.id, "例如：gpt-5", func() bool {
					_ = f.rev.Get()
					return f.idErr != ""
				}).Label("模型 ID").AutoFocus().Style(s.Grow(1), s.MinWidth(0)).
					OnChange(clearErr(&f.idErr))
			})
			uiFormRow("显示名称", func() {
				uiTextField("model-name", f.name, "留空则使用模型 ID", false).
					Label("显示名称").Style(s.Grow(1), s.MinWidth(0)).OnChange(clearErr(nil))
			})
		})
	})
}

func drawModelCapabilities(
	f *modelSettingsForm, clearErr func(*string) func(),
) {
	settingCollapsibleCard("capabilities", f.capabilitiesOpen,
		"模型能力", f.capabilitiesSummary, func() {
			uiFormRow("图片输入", func() {
				ui.Switch(f.images, "").Key("model-images").Label("图片输入").
					OnChange(clearErr(nil))
			})
			drawThinkingFields(f, clearErr)
			drawTokenField("model-context", "上下文窗口", "留空则不预设窗口",
				f.rev, &f.contextErr, f.context, clearErr(&f.contextErr))
			drawTokenField("model-output", "输出上限", "留空则由服务端决定",
				f.rev, &f.outputErr, f.output, clearErr(&f.outputErr))
		})
}

func drawThinkingFields(
	f *modelSettingsForm, clearErr func(*string) func(),
) {
	uiFormRow("思考控制", func() {
		segmented("model-thinking", "思考控制", f.kind, len(thinkingKinds), 0,
			clearErr(&f.levelsErr),
			func(i int) {
				ui.Text(thinkingKindName(thinkingKinds[i])).Style(s.FontSize(uiSize), s.SingleLine(true))
			},
			func(i int) string { return thinkingKindName(thinkingKinds[i]) })
	})
	ui.Show(func() bool { return f.kind.Get() == thinkingEffort }, func() {
		settingFormField("思考档位", func() string {
			_ = f.rev.Get()
			return f.levelsErr
		}, func() {
			toggleGroup("thinking-levels", "思考档位", f.levels,
				clearErr(&f.levelsErr),
				func(i int) string { return thinkingDisplayName(thinkingLevels[i]) })
		})
	})
}

func drawTokenField(
	key, label, hint string, rev *ui.Signal[int], errMsg *string, value *ui.Signal[string],
	onChange func(),
) {
	settingFormField(label, func() string {
		_ = rev.Get()
		return *errMsg
	}, func() {
		uiTextField(key, value, hint, func() bool {
			_ = rev.Get()
			return *errMsg != ""
		}).Label(label).Style(s.Grow(1), s.MinWidth(0)).OnChange(onChange)
	})
}

func drawModelFormMessage(color s.Color, message string) {
	ui.Text(message).Style(s.FontSize(captionSize), s.TextColor(color)).Selectable()
}

func (a *App) confirmModelSettingsAction() {
	p := &a.settings.models
	confirmDialog("leave-model-form", p.leaveOpen,
		"放弃未保存的更改？", "离开此页会丢弃当前表单的修改", "放弃更改", true,
		func() { a.finishLeavingModelSettings(p.nextCategory, p.nextProvider) },
	)
	confirmDialog("delete-model-or-service", p.deleteOpen,
		func() string {
			_ = a.settingsRev.Get()
			if f := p.providerForm; f != nil {
				return "删除服务“" + f.orig + "”？"
			}
			if f := p.modelForm; f != nil {
				return "删除模型“" + cmp.Or(f.orig.Name, f.origID) + "”？"
			}
			return ""
		},
		func() string {
			_ = a.settingsRev.Get()
			if f := p.providerForm; f != nil {
				return a.providerDeletionMessage(p, f)
			}
			if f := p.modelForm; f != nil {
				return a.modelDeletionMessage(f)
			}
			return ""
		},
		func() string {
			_ = a.settingsRev.Get()
			if p.providerForm != nil {
				return "删除服务"
			}
			return "删除模型"
		},
		true,
		func() {
			if f := p.providerForm; f != nil {
				a.deleteProvider(f)
			} else if f := p.modelForm; f != nil {
				a.deleteModel(f.provider, f.origID)
			}
		},
	)
}

func (a *App) providerDeletionMessage(p *modelsPage, f *providerSettingsForm) string {
	prov := p.cfg.Providers[f.orig]
	message := fmt.Sprintf("此服务下的 %d 个模型将一并删除", len(prov.Models))
	if _, stored := f.keys[f.orig]; stored || prov.APIKey != "" {
		message += "。此服务的 API Key 也将删除"
	}
	if impact := a.modelDeletionImpact(f.orig, ""); impact != "" {
		message += "。" + impact
	}
	return message
}

func (a *App) modelDeletionMessage(f *modelSettingsForm) string {
	var details []string
	if impact := a.modelDeletionImpact(f.provider, f.origID); impact != "" {
		details = append(details, impact)
	}
	if f.dirty() {
		details = append(details, "当前表单中未保存的修改也将一并丢弃")
	}
	return strings.Join(details, "。")
}
