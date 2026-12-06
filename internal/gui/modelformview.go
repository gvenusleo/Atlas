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
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		modelSettingsScroll(c.Key("fields"), nil, func() {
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
		a.drawModelFormActions(c, t, label, "删除服务…", cmp.Or(f.err, a.settings.models.saveErr),
			f.dirty(), remove, a.saveProvider)
	})
}

func (a *App) drawProviderFields(c *ui.Context, t *ui.Theme, f *providerSettingsForm) {
	settingCard(c.Key("provider-fields"), t, func() {
		ui.Column(c).Gap(space2).Padding(space3, space4).Children(func() {
			modelFormField(c, t, "服务名称", f.nameErr, func() {
				uiTextField(c, t, "provider-name", &f.name, "例如：OpenAI", f.nameErr != "").
					Label("服务名称").AutoFocus().Grow(1).MinWidth(0)
			})
			if len(f.apis) > 1 {
				uiFormRow(c, "接口协议", func() {
					fieldSelect(c, t, "provider-api", "接口协议", &f.api, f.apis,
						wireAPIName, false, nil)
				})
			}
			modelFormField(c, t, "接口地址", f.urlErr, func() {
				uiTextField(c, t, "provider-url", &f.baseURL, "https://api.openai.com/v1",
					f.urlErr != "").Label("接口地址").Grow(1).MinWidth(0)
			})
			modelFormField(c, t, "API Key", f.keyErr, func() { drawProviderKey(c, t, f) })
		})
	})
}

func drawProviderKey(c *ui.Context, t *ui.Theme, f *providerSettingsForm) {
	ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1).Children(func() {
		input := uiTextField(c, t, "provider-key", &f.key, "输入 API Key", f.keyErr != "").
			Label("API Key").Grow(1).MinWidth(0)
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
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		modelSettingsScroll(c.Key("fields"), nil, func() {
			drawModelIdentityFields(c, t, f)
			drawModelCapabilities(c, t, f)
			if f.origID != "" && f.origID != strings.TrimSpace(f.id) &&
				a.countModelTasks(f.provider, f.origID) > 0 {
				drawModelFormMessage(c, t.Warning, "修改模型 ID 后，引用此模型的定时任务需重新选择模型")
			}
		})
		var remove func()
		deleteLabel := "删除模型"
		if f.origID != "" {
			remove = a.requestModelDeletion
			if a.modelDeletionImpact(f.provider, f.origID) != "" {
				deleteLabel = "删除模型…"
			}
		}
		label := "保存"
		if f.origID == "" {
			label = "添加模型"
		}
		a.drawModelFormActions(c, t, label, deleteLabel, cmp.Or(f.err, a.settings.models.saveErr),
			f.dirty(), remove, a.saveModel)
	})
}

func drawModelIdentityFields(c *ui.Context, t *ui.Theme, f *modelSettingsForm) {
	settingCard(c.Key("model-identity"), t, func() {
		ui.Column(c).Gap(space2).Padding(space3, space4).Children(func() {
			modelFormField(c, t, "模型 ID", f.idErr, func() {
				uiTextField(c, t, "model-id", &f.id, "例如：gpt-5", f.idErr != "").
					Label("模型 ID").AutoFocus().Grow(1).MinWidth(0)
			})
			uiFormRow(c, "显示名称", func() {
				uiTextField(c, t, "model-name", &f.name, "留空则使用模型 ID", false).
					Label("显示名称").Grow(1).MinWidth(0)
			})
		})
	})
}

func drawModelCapabilities(c *ui.Context, t *ui.Theme, f *modelSettingsForm) {
	settingCard(c.Key("model-capabilities"), t, func() {
		parts := ui.CollapsibleBase(c.Key("capabilities"), &f.capabilitiesOpen)
		parts.Trigger.Label("模型能力").Justify(ui.Start).AlignItems(ui.Center).
			Gap(space2).Padding(space2, space4).MinHeight(formRowMinHeight).Children(func() {
			ui.Text(c, "模型能力").FontSize(uiSize).Grow(1)
			ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).
				Rotate(90 * parts.Progress())
		})
		parts.Panel(func() {
			ui.Column(c).Gap(space2).Padding(0, space4, space3).Children(func() {
				uiFormRow(c, "图片输入", func() {
					ui.Switch(c.Key("model-images"), &f.images).Label("图片输入")
				})
				drawThinkingFields(c, t, f)
				drawTokenField(c, t, "model-context", "上下文窗口", "留空则不预设窗口",
					f.contextErr, &f.context)
				drawTokenField(c, t, "model-output", "输出上限", "留空则由服务端决定",
					f.outputErr, &f.output)
			})
		})
	})
}

func drawThinkingFields(c *ui.Context, t *ui.Theme, f *modelSettingsForm) {
	uiFormRow(c, "思考深度", func() {
		fieldSelect(c, t, "model-thinking", "思考深度", &f.kind, thinkingKinds,
			thinkingKindName, false, nil)
	})
	if f.kind != thinkingEffort {
		return
	}
	modelFormField(c, t, "思考档位", f.levelsErr, func() {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(space2).Grow(1).MinWidth(0).Children(func() {
			for i, level := range thinkingLevels {
				ui.Checkbox(c.Key(level), &f.levels[i], thinkingDisplayName(level))
			}
		})
	})
}

func drawTokenField(c *ui.Context, t *ui.Theme, key, label, hint, errMsg string, value *string) {
	modelFormField(c, t, label, errMsg, func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space2).Children(func() {
			uiTextField(c, t, key, value, hint, errMsg != "").
				Label(label).Grow(1).MinWidth(0)
			ui.Text(c, "token").FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Shrink(0)
		})
	})
}

func modelFormField(c *ui.Context, t *ui.Theme, label, errMsg string, control func()) {
	ui.Column(c).Gap(space1 / 2).Children(func() {
		uiFormRow(c, label, control)
		if errMsg != "" {
			ui.Row(c).Gap(space3).Children(func() {
				ui.Box(c).Width(formLabelWidth).Shrink(0)
				ui.Text(c, errMsg).FontSize(captionSize).TextColor(t.Danger).Grow(1).MinWidth(0)
			})
		}
	})
}

func (a *App) drawModelFormActions(
	c *ui.Context, t *ui.Theme, saveLabel, deleteLabel, errMsg string, dirty bool,
	remove, save func(),
) {
	ui.Column(c.Key("form-actions")).Shrink(0).Gap(space2).Padding(space3, settingsPad).
		BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t)).Children(func() {
		if errMsg != "" {
			drawModelFormMessage(c, t.Danger, errMsg)
		}
		ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
			if remove != nil {
				button := uiButton(c.Key("delete"), t, btnGhost, nil, deleteLabel, dirty, remove)
				if dirty {
					button.Tooltip("请先保存或放弃修改")
				}
			}
			ui.Spacer(c)
			uiButton(c.Key("cancel"), t, btnSecondary, nil, "取消", false,
				a.goBackModelSettings)
			uiButton(c.Key("save"), t, btnPrimary, nil, saveLabel, false, save)
		})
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
		impact := a.modelDeletionImpact(f.provider, f.origID)
		if confirmDialog(c, "delete-model", &p.deleteOpen, title, impact, "删除模型", true) {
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
