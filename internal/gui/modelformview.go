package gui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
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

func (a *App) drawProviderForm(c *ui.Context, t *ui.Theme, f *providerSettingsForm) {
	saveDisabled := f.orig != "" && !f.dirty()
	if !a.settingsDialogOpen() && !saveDisabled {
		c.OnWindowShortcut(ui.Cmd, ui.KeyS, a.saveProvider)
		c.OnWindowShortcut(ui.Cmd, ui.KeyEnter, a.saveProvider)
	}
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		settingsScroll(c.Key("fields"), &a.settings.models.formScroll, func() {
			a.drawProviderFields(c, t, f)
			if f.orig != "" && f.orig != strings.TrimSpace(f.name) &&
				a.countModelTasks(f.orig, "") > 0 {
				drawModelFormMessage(c, t.Warning, "修改服务名称后，引用此服务的定时任务需重新选择模型")
			}
		})
		var remove func()
		if f.orig != "" {
			remove = a.requestProviderDeletion
		}
		label := "保存"
		if f.orig == "" {
			label = "添加服务"
		}
		settingsFormActions(c, t, label, "删除服务…", cmp.Or(f.err, a.settings.models.saveErr),
			saveDisabled, remove, a.goBackModelSettings, a.saveProvider)
	})
}

func (a *App) drawProviderFields(c *ui.Context, t *ui.Theme, f *providerSettingsForm) {
	clearErr := func(fieldErr *string) func() {
		return func() {
			if fieldErr != nil {
				*fieldErr = ""
			}
			f.err, a.settings.models.saveErr = "", ""
		}
	}
	settingCard(c.Key("provider-fields"), t, func() {
		ui.Column(c).Gap(space3).Padding(space3, space4).Children(func() {
			settingFormField(c, t, "服务名称", f.nameErr, func() {
				uiTextField(c, t, "provider-name", &f.name, "例如：OpenAI", f.nameErr != "").
					Label("服务名称").AutoFocus().Grow(1).MinWidth(0).
					OnChange(clearErr(&f.nameErr))
			})
			if len(f.apis) > 1 {
				uiFormRow(c, "接口协议", func() {
					fieldSelect(c, t, "provider-api", "接口协议", &f.api, f.apis,
						wireAPIName, false, clearErr(nil))
				})
			}
			settingFormField(c, t, "接口地址", f.urlErr, func() {
				uiTextField(c, t, "provider-url", &f.baseURL, wireAPIDefaultURL(f.api),
					f.urlErr != "").Label("接口地址").Grow(1).MinWidth(0).
					OnChange(clearErr(&f.urlErr))
			})
			settingFormField(c, t, "API Key", f.keyErr, func() {
				drawProviderKey(c, t, f, clearErr(&f.keyErr))
			})
		})
	})
}

func drawProviderKey(c *ui.Context, t *ui.Theme, f *providerSettingsForm, onChange func()) {
	ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1).Children(func() {
		input := uiTextField(c, t, "provider-key", &f.key, "输入 API Key", f.keyErr != "").
			Label("API Key").Grow(1).MinWidth(0).OnChange(onChange)
		if !f.showKey {
			input.Password()
		}
		label, glyph := "显示 API Key", eyeIcon
		if f.showKey {
			label, glyph = "隐藏 API Key", eyeOffIcon
		}
		uiIconButton(c.Key("toggle-key"), t, glyph, label, controlHeightMD, f.showKey, false,
			func() { f.showKey = !f.showKey }).Shrink(0)
	})
}

func (a *App) drawModelForm(c *ui.Context, t *ui.Theme, f *modelSettingsForm) {
	saveDisabled := f.origID != "" && !f.dirty()
	if !a.settingsDialogOpen() && !saveDisabled {
		c.OnWindowShortcut(ui.Cmd, ui.KeyS, a.saveModel)
		c.OnWindowShortcut(ui.Cmd, ui.KeyEnter, a.saveModel)
	}
	clearErr := func(fieldErr *string) func() {
		return func() {
			if fieldErr != nil {
				*fieldErr = ""
			}
			f.err, a.settings.models.saveErr = "", ""
		}
	}
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		settingsScroll(c.Key("fields"), &a.settings.models.formScroll, func() {
			drawModelIdentityFields(c, t, f, clearErr)
			drawModelCapabilities(c, t, f, clearErr)
			if f.origID != "" && f.origID != strings.TrimSpace(f.id) &&
				a.countModelTasks(f.provider, f.origID) > 0 {
				drawModelFormMessage(c, t.Warning, "修改模型 ID 后，引用此模型的定时任务需重新选择模型")
			}
		})
		var remove func()
		deleteLabel := "删除模型"
		if f.origID != "" {
			remove = a.requestModelDeletion
			if a.modelDeletionImpact(f.provider, f.origID) != "" || f.dirty() {
				deleteLabel = "删除模型…"
			}
		}
		label := "保存"
		if f.origID == "" {
			label = "添加模型"
		}
		settingsFormActions(c, t, label, deleteLabel, cmp.Or(f.err, a.settings.models.saveErr),
			saveDisabled, remove, a.goBackModelSettings, a.saveModel)
	})
}

func drawModelIdentityFields(
	c *ui.Context, t *ui.Theme, f *modelSettingsForm, clearErr func(*string) func(),
) {
	settingCard(c.Key("model-identity"), t, func() {
		ui.Column(c).Gap(space3).Padding(space3, space4).Children(func() {
			settingFormField(c, t, "模型 ID", f.idErr, func() {
				uiTextField(c, t, "model-id", &f.id, "例如：gpt-5", f.idErr != "").
					Label("模型 ID").AutoFocus().Grow(1).MinWidth(0).OnChange(clearErr(&f.idErr))
			})
			uiFormRow(c, "显示名称", func() {
				uiTextField(c, t, "model-name", &f.name, "留空则使用模型 ID", false).
					Label("显示名称").Grow(1).MinWidth(0).OnChange(clearErr(nil))
			})
		})
	})
}

func drawModelCapabilities(
	c *ui.Context, t *ui.Theme, f *modelSettingsForm, clearErr func(*string) func(),
) {
	settingCollapsibleCard(c, t, "capabilities", &f.capabilitiesOpen,
		"模型能力", f.capabilitiesSummary(), func() {
			uiFormRow(c, "图片输入", func() {
				ui.Switch(c.Key("model-images"), &f.images).Label("图片输入").
					OnChange(clearErr(nil))
			})
			drawThinkingFields(c, t, f, clearErr)
			drawTokenField(c, t, "model-context", "上下文窗口", "留空则不预设窗口",
				&f.contextErr, &f.context, clearErr(&f.contextErr))
			drawTokenField(c, t, "model-output", "输出上限", "留空则由服务端决定",
				&f.outputErr, &f.output, clearErr(&f.outputErr))
		})
}

func drawThinkingFields(
	c *ui.Context, t *ui.Theme, f *modelSettingsForm, clearErr func(*string) func(),
) {
	uiFormRow(c, "思考控制", func() {
		segmented(c, t, "model-thinking", "思考控制", &f.kind, len(thinkingKinds), 0,
			clearErr(&f.levelsErr),
			func(i int, color ui.Color) {
				ui.Text(c, thinkingKindName(thinkingKinds[i])).FontSize(uiSize).
					TextColor(color).SingleLine()
			},
			func(i int) string { return thinkingKindName(thinkingKinds[i]) })
	})
	if f.kind != thinkingEffort {
		return
	}
	settingFormField(c, t, "思考档位", f.levelsErr, func() {
		toggleGroup(c, t, "thinking-levels", "思考档位", f.levels,
			clearErr(&f.levelsErr),
			func(i int) string { return thinkingDisplayName(thinkingLevels[i]) })
	})
}

func drawTokenField(
	c *ui.Context, t *ui.Theme, key, label, hint string, errMsg, value *string, onChange func(),
) {
	settingFormField(c, t, label, *errMsg, func() {
		uiTextField(c, t, key, value, hint, *errMsg != "").
			Label(label).Grow(1).MinWidth(0).OnChange(onChange)
	})
}

func drawModelFormMessage(c *ui.Context, color ui.Color, message string) {
	ui.Text(c, message).FontSize(captionSize).TextColor(color).Selectable()
}

func (a *App) confirmModelSettingsAction(c *ui.Context) {
	p := &a.settings.models
	if a.settings.category != categoryModels || a.settings.closeConfirmOpen {
		return
	}
	if p.leaveOpen {
		if confirmDialog(c, "leave-model-form", &p.leaveOpen, "放弃未保存的更改？",
			"离开此页会丢弃当前表单的修改", "放弃更改", true) {
			a.finishLeavingModelSettings(p.nextCategory, p.nextProvider)
		}
		return
	}
	if !p.deleteOpen {
		return
	}
	if f := p.providerForm; f != nil {
		a.confirmProviderDeletion(c, p, f)
	} else if f := p.modelForm; f != nil {
		title := "删除模型“" + cmp.Or(f.orig.Name, f.origID) + "”？"
		var details []string
		if impact := a.modelDeletionImpact(f.provider, f.origID); impact != "" {
			details = append(details, impact)
		}
		if f.dirty() {
			details = append(details, "当前表单中未保存的修改也将一并丢弃")
		}
		if confirmDialog(c, "delete-model", &p.deleteOpen, title,
			strings.Join(details, "。"), "删除模型", true) {
			a.deleteModel(f.provider, f.origID)
		}
	}
}

func (a *App) confirmProviderDeletion(c *ui.Context, p *modelsPage, f *providerSettingsForm) {
	prov := p.cfg.Providers[f.orig]
	message := fmt.Sprintf("此服务下的 %d 个模型将一并删除", len(prov.Models))
	if _, stored := f.keys[f.orig]; stored || prov.APIKey != "" {
		message += "。此服务的 API Key 也将删除"
	}
	if impact := a.modelDeletionImpact(f.orig, ""); impact != "" {
		message += "。" + impact
	}
	if confirmDialog(c, "delete-service", &p.deleteOpen, "删除服务“"+f.orig+"”？",
		message, "删除服务", true) {
		a.deleteProvider(f)
	}
}
