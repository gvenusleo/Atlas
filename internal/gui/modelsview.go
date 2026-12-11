package gui

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"sort"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
)

func (a *App) drawModelSettingsTitle(c *ui.Context) {
	p := &a.settings.models
	path := []string{"模型服务"}
	if p.provider != "" {
		width, _ := c.Size()
		room := (width - settingsNavW - 2*settingsPad) / 2
		path = append(path, fitModelBreadcrumb(c, p.provider, room))
	}
	switch {
	case p.modelForm != nil:
		path = append(path, p.modelForm.title())
	case p.providerForm != nil:
		path = append(path, p.providerForm.title())
	}
	if len(path) == 1 {
		ui.Text(c, path[0]).FontSize(headingSize).Bold()
		return
	}
	// 抵消 MyGo 面包屑首项的内边距，让一级文字与总览标题共用左边线。
	ui.Breadcrumbs(c.Key("models-title"), path, &p.crumb).MarginStart(-c.Theme().Space(1.5)).
		Label("模型服务路径").Tooltip(p.provider).FontSize(headingSize).Bold().OnChange(func() {
		provider := ""
		if p.crumb == 1 {
			provider = p.provider
		}
		a.leaveModelSettings(categoryModels, provider)
	})
}

// fitModelBreadcrumb 为固定标题留出空间，避免长服务名挤掉相邻层级。
func fitModelBreadcrumb(c *ui.Context, name string, room float32) string {
	span := ui.Span{Text: name, Size: headingSize, Weight: 700}
	if width, _ := c.MeasureText(0, span); width <= room {
		return name
	}
	runes := []rune(name)
	keep := sort.Search(len(runes), func(n int) bool {
		span.Text = string(runes[:n+1]) + "…"
		width, _ := c.MeasureText(0, span)
		return width > room
	})
	return string(runes[:keep]) + "…"
}

func (a *App) drawModelSettings(c *ui.Context, t *ui.Theme) {
	p := &a.settings.models
	if p.providerForm != nil || p.modelForm != nil || p.provider != "" {
		c.OnShortcut(0, ui.KeyEscape, func() {
			if !p.leaveOpen && !p.deleteOpen && !a.settings.closeConfirmOpen {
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

func modelSettingsScroll(c *ui.Context, scroll *ui.ScrollState, draw func()) {
	pane := ui.Scroll(c).Grow(1).MinHeight(0)
	if scroll != nil {
		pane.TrackScroll(scroll)
	}
	pane.Children(func() {
		ui.Column(c).Gap(settingsGap).Padding(space2, settingsPad, settingsPad).Children(draw)
	})
}

func (a *App) drawProviderList(c *ui.Context, t *ui.Theme, p *modelsPage) {
	modelSettingsScroll(c, &p.serviceScroll, func() {
		a.drawDefaultModel(c, t, p)
		if len(p.cfg.Providers) == 0 && p.pickModel == "" {
			panelEmpty(c, t, packageIcon, "尚未添加模型服务", "添加服务后即可配置模型",
				"添加服务…", func() { a.editProvider("") })
		} else {
			ui.Column(c.Key("service-list")).Gap(space2).Children(func() {
				drawModelSectionHeader(c, t, "服务", "添加服务…", func() { a.editProvider("") })
				if names := p.providerNames(); len(names) > 0 {
					settingCard(c, t, func() {
						for i, name := range names {
							if i > 0 {
								ui.Divider(c.Key([2]string{"before", name}))
							}
							a.drawProviderRow(c, t, p, name)
						}
					})
				}
			})
		}
		a.drawModelSettingsErrors(c, t)
	})
}

func (a *App) drawDefaultModel(c *ui.Context, t *ui.Theme, p *modelsPage) {
	choices := p.defaultModelChoices()
	level := p.effectiveDefaultThinking(p.pickModel, p.pickThinking)
	ttlOptions := p.cacheTTLOptions()
	settingCard(c.Key("default-model-card"), t,
		func() {
			settingItem(c, t, "默认模型", "", func() {
				if len(choices) == 1 {
					ui.Text(c, "尚无模型").FontSize(uiSize).TextColor(t.TextMuted)
					return
				}
				summary := summarizeModelChoice(choices, p.pickModel, "自动", level)
				modelThinkingPicker(c, t, "settings-default-model", "默认模型", summary, true, false,
					choices, p.pickModel, level, a.chooseDefaultModel)
			})
		},
		func() {
			settingItem(c, t, "缓存失效时间", "空闲超时后自动折叠旧工具输出", func() {
				fieldSelect(c, t, "settings-cache-ttl", "缓存失效时间", &p.pickCacheTTL,
					ttlOptions, formatCacheTTL, false, a.chooseCacheTTL)
			})
		},
	)
}

func (a *App) drawProviderRow(c *ui.Context, t *ui.Theme, p *modelsPage, name string) {
	prov := p.cfg.Providers[name]
	row := modelSettingsRow(c.Key(name), t, name, func() { p.openProvider(name) })
	if p.focusService == name {
		row.Focus().ScrollIntoView()
		p.focusService = ""
	}
	row.Children(func() {
		drawModelRowTitle(c, name, "")
		if issue := p.providerIssue(name); issue != "" {
			ui.Text(c, issue).FontSize(captionSize).TextColor(t.Warning).SingleLine().MinWidth(0)
		}
		drawModelRowTrail(c, t, fmt.Sprintf("%d 个模型", len(prov.Models)))
	})
}

func (a *App) drawProviderDetails(c *ui.Context, t *ui.Theme, p *modelsPage) {
	name := p.provider
	prov := p.cfg.Providers[name]
	modelSettingsScroll(c, &p.modelScroll, func() {
		settingCard(c.Key("connection-card"), t, func() {
			row := modelSettingsRow(c.Key("connection"), t, "连接设置",
				func() { a.editProvider(name) })
			row.Children(func() {
				drawModelRowTitle(c, "连接设置", "")
				label := ""
				if endpoint, err := url.Parse(prov.BaseURL); err == nil {
					label = endpoint.Host
				}
				if issue := p.providerIssue(name); issue != "" {
					ui.Text(c, issue).FontSize(captionSize).TextColor(t.Warning).
						SingleLine().MinWidth(0)
					label = ""
				}
				drawModelRowTrail(c, t, label)
			})
		})
		a.drawProviderModels(c, t, p, prov)
		a.drawModelSettingsErrors(c, t)
	})
}

func (a *App) drawProviderModels(c *ui.Context, t *ui.Theme, p *modelsPage, prov config.Provider) {
	ui.Column(c.Key("model-list")).Gap(space2).Children(func() {
		add := drawModelSectionHeader(c, t, "模型", "添加模型…", func() { a.editModel("") })
		if p.focusAddModel {
			add.Focus().ScrollIntoView()
			p.focusAddModel = false
		}
		if len(prov.Models) == 0 {
			settingCard(c, t, func() {
				ui.Text(c, "此服务还没有模型").FontSize(uiSize).TextColor(t.TextMuted).
					Padding(space3, space4)
			})
			return
		}
		names := make(map[string]int, len(prov.Models))
		for id, model := range prov.Models {
			names[cmp.Or(model.Name, id)]++
		}
		settingCard(c, t, func() {
			for i, id := range slices.Sorted(maps.Keys(prov.Models)) {
				if i > 0 {
					ui.Divider(c.Key([2]string{"before", id}))
				}
				title := cmp.Or(prov.Models[id].Name, id)
				a.drawProviderModelRow(c, t, p, id, title, names[title] > 1)
			}
		})
	})
}

func (a *App) drawProviderModelRow(
	c *ui.Context, t *ui.Theme, p *modelsPage, id, title string, showID bool,
) {
	label, subtitle := title, ""
	if showID {
		subtitle, label = id, title+" · "+id
	}
	row := modelSettingsRow(c.Key(id), t, label, func() { a.editModel(id) })
	if p.focusModel == id {
		row.Focus().ScrollIntoView()
		p.focusModel = ""
	}
	row.Children(func() {
		drawModelRowTitle(c, title, subtitle)
		trail := ""
		if p.pickModel == p.provider+"/"+id {
			trail = "默认"
		}
		drawModelRowTrail(c, t, trail)
	})
}

func modelSettingsRow(c *ui.Context, t *ui.Theme, label string, action func()) ui.Element {
	return quietButton(c, t, label, action).Justify(ui.Start).Padding(space2, space4).
		Gap(space2).MinHeight(formRowMinHeight).Tooltip(label)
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

func drawModelSectionHeader(
	c *ui.Context, t *ui.Theme, title, action string, add func(),
) (button ui.Element) {
	ui.Row(c).AlignItems(ui.Center).Padding(0, space1).Children(func() {
		ui.Text(c, title).FontSize(captionSize).TextColor(t.TextMuted).Grow(1)
		button = uiButton(c.Key("add"), t, btnSecondary, plusIcon, action, false, add)
	})
	return button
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
