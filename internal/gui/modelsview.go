package gui

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
)

func (a *App) drawModelSettingsTitle(c *ui.Context) {
	p := &a.settings.models
	path := []string{"模型服务"}
	tip := ""
	if p.provider != "" {
		fitted := fitBreadcrumb(c, p.provider, settingsBreadcrumbRoom(c))
		if fitted != p.provider {
			tip = p.provider
		}
		path = append(path, fitted)
	}
	switch {
	case p.modelForm != nil:
		path = append(path, p.modelForm.title())
	case p.providerForm != nil:
		path = append(path, p.providerForm.title())
	}
	settingsSubTitle(c, "models-title", "模型服务路径", path, tip, &p.crumb, func() {
		provider := ""
		if p.crumb == 1 {
			provider = p.provider
		}
		a.leaveModelSettings(categoryModels, provider)
	})
}

func (a *App) drawModelSettings(c *ui.Context, t *ui.Theme) {
	p := &a.settings.models
	if p.providerForm != nil || p.modelForm != nil || p.provider != "" {
		c.OnWindowShortcut(0, ui.KeyEscape, func() {
			if !a.settingsDialogOpen() {
				a.goBackModelSettings()
			}
		})
	}
	switch {
	case p.cfg == nil:
		panelError(c, t, "无法读取模型配置", p.loadErr, "重新读取", a.loadModels)
		ui.Row(c).Justify(ui.Center).Padding(0, settingsPad, settingsPad).Children(func() {
			uiButton(c.Key("reveal-config"), t, btnSecondary, folderIcon, revealLabel(), false,
				func() {
					if dir, err := config.Dir(); err == nil {
						mygo.Shell.ShowItemInFolder(filepath.Join(dir, "settings.json"))
					}
				})
		})
	case p.providerForm != nil:
		a.drawProviderForm(c.Key(p.providerForm), t, p.providerForm)
	case p.modelForm != nil:
		a.drawModelForm(c.Key(p.modelForm), t, p.modelForm)
	case p.provider != "":
		a.drawProviderDetails(c.Key(p.provider), t, p)
	default:
		a.drawProviderList(c.Key("providers"), t, p)
	}
}

func (a *App) drawProviderList(c *ui.Context, t *ui.Theme, p *modelsPage) {
	if len(p.cfg.Providers) == 0 && p.pickModel == "" {
		ui.Column(c).Grow(1).MinHeight(0).Children(func() {
			panelEmptyActions(c, t, packageIcon, "尚未添加模型服务",
				"添加服务后即可配置模型", func() {
					uiButton(c.Key("add-first-service"), t, btnPrimary, plusIcon, "添加服务…",
						false, func() { a.editProvider("") })
				})
			if p.saveErr != "" || p.refreshErr != "" {
				ui.Row(c).Justify(ui.Center).Padding(0, settingsPad, settingsPad).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).MaxWidth(settingsContentMaxW).Gap(space2).
						Children(func() { a.drawModelSettingsErrors(c, t) })
				})
			}
		})
		return
	}
	settingsScroll(c, &p.serviceScroll, func() {
		a.drawDefaultModelSection(c, t, p)
		names := p.providerNames()
		settingSectionWith(c.Key("service-list"), t, "服务", func() {
			uiButton(c.Key("add"), t, btnSecondary, plusIcon, "添加服务…", false,
				func() { a.editProvider("") })
		}, func() {
			if len(names) == 0 {
				settingCard(c, t, func() {
					ui.Text(c, "尚未添加模型服务").FontSize(uiSize).TextColor(t.TextMuted).
						Padding(space3, space4)
				})
				return
			}
			settingCardList(c, t, len(names), func(i int) any { return names[i] }, func(i int) {
				a.drawProviderRow(c, t, p, names[i])
			})
		})
		a.drawModelAdvancedSection(c, t, p)
		a.drawModelSettingsErrors(c, t)
	})
}

func (a *App) drawDefaultModelSection(c *ui.Context, t *ui.Theme, p *modelsPage) {
	choices := p.defaultModelChoices()
	level := p.effectiveDefaultThinking(p.pickModel, p.pickThinking)
	settingSection(c.Key("default-model-section"), t, "默认配置", func() {
		settingCard(c.Key("default-model-card"), t, func() {
			settingItem(c, t, "默认模型", "", func() {
				if len(choices) == 1 {
					ui.Text(c, "尚无模型").FontSize(uiSize).TextColor(t.TextMuted)
					return
				}
				summary := summarizeModelChoice(choices, p.pickModel, "自动", level)
				modelThinkingPicker(c, t, "settings-default-model", "默认模型", summary,
					true, false, choices, p.pickModel, level, a.chooseDefaultModel)
			})
		})
	})
}

func (a *App) drawModelAdvancedSection(c *ui.Context, t *ui.Theme, p *modelsPage) {
	ttlOptions := p.cacheTTLOptions()
	settingSection(c.Key("model-advanced-section"), t, "高级", func() {
		settingCard(c.Key("cache-ttl-card"), t, func() {
			settingItem(c, t, "提示词缓存有效期", "空闲超时后自动折叠旧工具输出", func() {
				fieldSelect(c, t, "settings-cache-ttl", "提示词缓存有效期", &p.pickCacheTTL,
					ttlOptions, formatCacheTTL, false, a.chooseCacheTTL)
			})
		})
	})
}

func (a *App) drawProviderRow(c *ui.Context, t *ui.Theme, p *modelsPage, name string) {
	prov := p.cfg.Providers[name]
	row := modelSettingsRow(c.Key(name), t, name, func() { p.openProvider(name) })
	if p.focusService == name {
		row.Focus().ScrollIntoView()
		p.focusService = ""
	}
	subtitle := providerSummary(prov)
	row.Children(func() {
		drawModelRowTitle(c, name, subtitle)
		if issue := p.providerIssue(name); issue != "" {
			ui.Text(c, issue).FontSize(captionSize).TextColor(t.Warning).SingleLine().MinWidth(0)
		}
		drawModelRowTrail(c, t, fmt.Sprintf("%d 个模型", len(prov.Models)))
	})
}

func (a *App) drawProviderDetails(c *ui.Context, t *ui.Theme, p *modelsPage) {
	name := p.provider
	prov := p.cfg.Providers[name]
	settingsScroll(c, &p.modelScroll, func() {
		settingSection(c.Key("connection-section"), t, "连接", func() {
			settingCard(c.Key("connection-card"), t, func() {
				row := modelSettingsRow(c.Key("connection"), t, "连接设置",
					func() { a.editProvider(name) })
				issue := p.providerIssue(name)
				subtitle := providerSummary(prov)
				row.Children(func() {
					drawModelRowTitle(c, "连接设置", subtitle)
					if issue != "" {
						ui.Text(c, issue).FontSize(captionSize).TextColor(t.Warning).
							SingleLine().MinWidth(0)
					}
					drawModelRowTrail(c, t, "")
				})
			})
		})
		a.drawProviderModels(c, t, p, prov)
		a.drawModelSettingsErrors(c, t)
	})
}

func providerSummary(prov config.Provider) string {
	var parts []string
	if prov.WireAPI != "" {
		parts = append(parts, wireAPIName(prov.WireAPI))
	}
	if endpoint, err := url.Parse(prov.BaseURL); err == nil && endpoint.Host != "" {
		parts = append(parts, endpoint.Host)
	}
	return strings.Join(parts, " · ")
}

func (a *App) drawProviderModels(c *ui.Context, t *ui.Theme, p *modelsPage, prov config.Provider) {
	var add ui.Element
	settingSectionWith(c.Key("model-list"), t, "模型", func() {
		add = uiButton(c.Key("add"), t, btnSecondary, plusIcon, "添加模型…", false,
			func() { a.editModel("") })
	}, func() {
		if len(prov.Models) == 0 {
			settingCard(c, t, func() {
				ui.Text(c, "此服务还没有模型").
					FontSize(uiSize).TextColor(t.TextMuted).Padding(space3, space4)
			})
			return
		}
		names := make(map[string]int, len(prov.Models))
		for id, model := range prov.Models {
			names[cmp.Or(model.Name, id)]++
		}
		ids := slices.Sorted(maps.Keys(prov.Models))
		settingCardList(c, t, len(ids), func(i int) any { return ids[i] }, func(i int) {
			id := ids[i]
			m := prov.Models[id]
			title := cmp.Or(m.Name, id)
			a.drawProviderModelRow(c, t, p, id, title, m, names[title] > 1)
		})
	})
	if p.focusAddModel && add.Valid() {
		add.Focus().ScrollIntoView()
		p.focusAddModel = false
	}
}

func (a *App) drawProviderModelRow(
	c *ui.Context, t *ui.Theme, p *modelsPage, id, title string, m config.Model, showID bool,
) {
	label, subtitle := title, modelCapabilitySummary(m)
	if showID {
		label = title + " · " + id
		if subtitle != "" {
			subtitle = id + " · " + subtitle
		} else {
			subtitle = id
		}
	}
	row := modelSettingsRow(c.Key(id), t, label, func() { a.editModel(id) })
	if p.focusModel == id {
		row.Focus().ScrollIntoView()
		p.focusModel = ""
	}
	row.Children(func() {
		drawModelRowTitle(c, title, subtitle)
		if p.pickModel == p.provider+"/"+id {
			ui.Text(c, "默认").FontSize(captionSize).TextColor(accentFg(t)).
				Padding(space1/2, space2).Radius(radiusXS).Background(fillActive(t)).
				SingleLine().Shrink(0)
		}
		drawModelRowTrail(c, t, "")
	})
}

// modelSettingsRow 画卡片内全宽可点击行，无内圆角以交由外层 settingCardList 统一裁切。
func modelSettingsRow(c *ui.Context, t *ui.Theme, label string, action func()) ui.Element {
	btn := ui.ButtonBase(c).Justify(ui.Start).AlignItems(ui.Center).
		Padding(space3, space4).Gap(space2).MinHeight(formRowMinHeight).
		Label(label).Tooltip(label)
	switch {
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(action)
	return btn
}

func drawModelRowTitle(c *ui.Context, title, subtitle string) {
	ui.Column(c).Grow(1).MinWidth(0).Gap(space1 / 2).Children(func() {
		ui.Text(c, title).FontSize(uiSize).SingleLine()
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(captionSize).TextColor(c.Theme().TextMuted).SingleLine()
		}
	})
}

func drawModelRowTrail(c *ui.Context, t *ui.Theme, label string) {
	if label != "" {
		ui.Text(c, label).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	}
	ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
}

func (a *App) drawModelSettingsErrors(c *ui.Context, t *ui.Theme) {
	p := &a.settings.models
	if p.saveErr != "" {
		ui.Text(c, p.saveErr).FontSize(captionSize).TextColor(t.Danger).Selectable()
	}
	if p.refreshErr != "" {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			ui.Text(c, p.refreshErr).Grow(1).MinWidth(0).
				FontSize(captionSize).TextColor(t.Warning)
			uiButton(c.Key("retry-models"), t, btnSecondary, rotateCCWIcon, "重试", false,
				a.refreshOptions)
		})
	}
}

func (p *modelsPage) providerIssue(name string) string {
	provider := p.cfg.Providers[name]
	switch {
	case provider.BaseURL == "":
		return "缺少接口地址"
	case !slices.Contains(supportedWireAPIs, provider.WireAPI):
		return "协议不可用"
	case !p.keys[name]:
		return "缺少 API Key"
	default:
		return ""
	}
}
