package desktop

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/config"
)

var modelSettingsRowStyle = s.Of(
	s.Justify(s.Start), s.Align(s.Center), s.Padding(space3, space4),
	s.Gap(space2), s.MinHeight(formRowMinHeight),
	s.Hover(s.Background(tokenFillHover)),
	s.Pressed(s.Background(tokenFillPressed)),
)

type modelViewKey struct {
	hasCfg       bool
	providerForm *providerSettingsForm
	modelForm    *modelSettingsForm
	provider     string
	empty        bool
}

func (a *App) drawModelSettingsTitle() {
	c := ui.Current()
	p := &a.settings.models
	settingsSubTitle("models-title", "模型服务路径",
		func() []string {
			_ = a.settingsRev.Get()
			path := []string{"模型服务"}
			if p.provider != "" {
				path = append(path, fitBreadcrumb(c, p.provider, settingsBreadcrumbRoom(c)))
			}
			switch {
			case p.modelForm != nil:
				path = append(path, p.modelForm.title())
			case p.providerForm != nil:
				path = append(path, p.providerForm.title())
			}
			return path
		},
		func() string {
			_ = a.settingsRev.Get()
			if p.provider != "" && fitBreadcrumb(c, p.provider, settingsBreadcrumbRoom(c)) != p.provider {
				return p.provider
			}
			return ""
		},
		func(crumb int) {
			provider := ""
			if crumb == 1 {
				provider = p.provider
			}
			a.leaveModelSettings(categoryModels, provider)
		},
	)
}

func (a *App) drawModelSettings() {
	p := &a.settings.models
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.settingsDialogOpen() {
			return
		}
		if p.providerForm != nil || p.modelForm != nil || p.provider != "" {
			a.goBackModelSettings()
		}
	})
	ui.DynamicOn(func() modelViewKey {
		_ = a.settingsRev.Get()
		return modelViewKey{
			hasCfg:       p.cfg != nil,
			providerForm: p.providerForm,
			modelForm:    p.modelForm,
			provider:     p.provider,
			empty:        p.cfg != nil && len(p.cfg.Providers) == 0 && p.pickModel == "",
		}
	}, func(k modelViewKey) {
		switch {
		case !k.hasCfg:
			panelError("无法读取模型配置", func() string {
				_ = a.settingsRev.Get()
				return p.loadErr
			}, "重新读取", a.loadModels)
			ui.Row().Style(s.Justify(s.Center), s.Padding(0, settingsPad, settingsPad)).Children(func() {
				uiButton(btnSecondary, folderIcon, revealLabel(), false, func() {
					a.revealConfigFile("settings.json")
				})
			})
		case k.providerForm != nil:
			a.drawProviderForm(k.providerForm)
		case k.modelForm != nil:
			a.drawModelForm(k.modelForm)
		case k.provider != "":
			a.drawProviderDetails(p)
		default:
			a.drawProviderList(p, k.empty)
		}
	})
}

func (a *App) drawProviderList(p *modelsPage, empty bool) {
	if empty {
		ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			panelEmptyActions(packageIcon, "尚未添加模型服务",
				"添加服务后即可配置模型", func() {
					uiButton(btnPrimary, plusIcon, "添加服务…",
						false, func() { a.editProvider("") })
				})
			ui.Show(func() bool {
				_ = a.settingsRev.Get()
				return p.saveErr != "" || p.refreshErr != ""
			}, func() {
				ui.Row().Style(s.Justify(s.Center), s.Padding(0, settingsPad, settingsPad)).Children(func() {
					ui.Column().Style(
						s.Grow(1), s.MinWidth(0), s.MaxWidth(settingsContentMaxW), s.Gap(space2),
					).Children(func() { a.drawModelSettingsErrors() })
				})
			})
		})
		return
	}
	settingsScroll(p.serviceScroll, func() {
		a.drawDefaultModelSection(p)
		settingSectionWith("服务", func() {
			uiButton(btnSecondary, plusIcon, "添加服务…", false, func() { a.editProvider("") })
		}, func() {
			ui.Dynamic(func() {
				_ = a.settingsRev.Get()
				names := p.providerNames()
				if len(names) == 0 {
					settingCard(func() {
						ui.Text("尚未添加模型服务").Style(
							s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
							s.Padding(space3, space4),
						)
					})
					return
				}
				settingCardList(len(names), func(i int) any { return names[i] }, func(i int) {
					a.drawProviderRow(p, names[i])
				})
			})
		})
		a.drawModelAdvancedSection(p)
		a.drawModelSettingsErrors()
	})
}

func (a *App) drawDefaultModelSection(p *modelsPage) {
	settingSection("默认配置", func() {
		settingCard(func() {
			settingItem("默认模型", "", func() {
				hasModels := func() bool {
					_ = a.settingsRev.Get()
					return len(p.defaultModelChoices()) > 1
				}
				ui.Show(func() bool { return !hasModels() }, func() {
					ui.Text("尚无模型").Style(
						s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
					)
				}, func() {
					choices := func() []modelChoice {
						_ = a.settingsRev.Get()
						return p.defaultModelChoices()
					}
					level := func() string {
						_ = a.settingsRev.Get()
						return p.effectiveDefaultThinking(p.pickModel, p.pickThinking)
					}
					summary := func() string {
						return summarizeModelChoice(choices(), p.pickModel, "自动", level())
					}
					modelThinkingPicker("settings-default-model", "默认模型", summary,
						true, false,
						choices,
						func() string { return p.pickModel },
						level,
						a.chooseDefaultModel)
				})
			})
		})
	})
}

func (a *App) drawModelAdvancedSection(p *modelsPage) {
	settingSection("高级", func() {
		settingCard(func() {
			settingItem("提示词缓存有效期", "空闲超时后自动折叠旧工具输出", func() {
				fieldSelect("settings-cache-ttl", "提示词缓存有效期", p.pickCacheTTL,
					func() []int {
						_ = a.settingsRev.Get()
						return p.cacheTTLOptions()
					},
					formatCacheTTL, false, a.chooseCacheTTL)
			})
			ui.Divider().Style(s.Margin(0, space4))
			settingItem("子代理单轮上限", "子代理单轮最多请求模型的次数", func() {
				fieldSelect("settings-subagent-max", "子代理单轮上限", p.pickSubagentMax,
					func() []int {
						_ = a.settingsRev.Get()
						return p.subagentMaxOptions()
					},
					formatSubagentMax, false, a.chooseSubagentMax)
			})
		})
	})
}

func (a *App) drawProviderRow(p *modelsPage, name string) {
	c := ui.Current()
	prov := p.cfg.Providers[name]
	row := modelSettingsRow(name, func() { a.openProvider(name) })
	ui.Effect(func() {
		_ = a.settingsRev.Get()
		if p.focusService == name {
			p.focusService = ""
			c.Post(func() {
				row.Focus()
				row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			})
		}
	})
	subtitle := providerSummary(prov)
	issue := p.providerIssue(name)
	row.Children(func() {
		drawModelRowTitle(name, subtitle)
		if issue != "" {
			ui.Text(issue).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Warning),
				s.SingleLine(true), s.MinWidth(0),
			)
		}
		drawModelRowTrail(fmt.Sprintf("%d 个模型", len(prov.Models)))
	})
}

func (a *App) drawProviderDetails(p *modelsPage) {
	name := p.provider
	settingsScroll(p.modelScroll, func() {
		settingSection("连接", func() {
			settingCard(func() {
				ui.Dynamic(func() {
					_ = a.settingsRev.Get()
					prov := p.cfg.Providers[name]
					row := modelSettingsRow("连接设置", func() { a.editProvider(name) })
					issue := p.providerIssue(name)
					subtitle := providerSummary(prov)
					row.Children(func() {
						drawModelRowTitle("连接设置", subtitle)
						if issue != "" {
							ui.Text(issue).Style(
								s.FontSize(captionSize), s.TextColor(s.Palette.Warning),
								s.SingleLine(true), s.MinWidth(0),
							)
						}
						drawModelRowTrail("")
					})
				})
			})
		})
		a.drawProviderModels(p, name)
		a.drawModelSettingsErrors()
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

func (a *App) drawProviderModels(p *modelsPage, provider string) {
	c := ui.Current()
	var add ui.Element
	settingSectionWith("模型", func() {
		add = uiButton(btnSecondary, plusIcon, "添加模型…", false, func() { a.editModel("") })
	}, func() {
		ui.Dynamic(func() {
			_ = a.settingsRev.Get()
			prov := p.cfg.Providers[provider]
			if len(prov.Models) == 0 {
				settingCard(func() {
					ui.Text("此服务还没有模型").Style(
						s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted),
						s.Padding(space3, space4),
					)
				})
				return
			}
			names := make(map[string]int, len(prov.Models))
			for id, model := range prov.Models {
				names[cmp.Or(model.Name, id)]++
			}
			ids := slices.Sorted(maps.Keys(prov.Models))
			settingCardList(len(ids), func(i int) any { return ids[i] }, func(i int) {
				id := ids[i]
				m := prov.Models[id]
				title := cmp.Or(m.Name, id)
				a.drawProviderModelRow(p, id, title, m, names[title] > 1)
			})
		})
	})
	ui.Effect(func() {
		_ = a.settingsRev.Get()
		if p.focusAddModel && add.Valid() {
			p.focusAddModel = false
			c.Post(func() {
				add.Focus()
				add.ScrollIntoView(ui.ScrollIntoViewOptions{})
			})
		}
	})
}

func (a *App) drawProviderModelRow(
	p *modelsPage, id, title string, m config.Model, showID bool,
) {
	c := ui.Current()
	label, subtitle := title, modelCapabilitySummary(m)
	if showID {
		label = title + " · " + id
		if subtitle != "" {
			subtitle = id + " · " + subtitle
		} else {
			subtitle = id
		}
	}
	row := modelSettingsRow(label, func() { a.editModel(id) })
	ui.Effect(func() {
		_ = a.settingsRev.Get()
		if p.focusModel == id {
			p.focusModel = ""
			c.Post(func() {
				row.Focus()
				row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			})
		}
	})
	row.Children(func() {
		drawModelRowTitle(title, subtitle)
		if p.pickModel == p.provider+"/"+id {
			ui.Text("默认").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Accent),
				s.Padding(space1/2, space2), s.Radius(radiusXS),
				s.Background(tokenFillActive), s.SingleLine(true), s.NoShrink(true),
			)
		}
		drawModelRowTrail("")
	})
}

// modelSettingsRow 画卡片内全宽可点击行，无内圆角以交由外层 settingCardList 统一裁切。
func modelSettingsRow(label string, action func()) ui.Element {
	return ui.ButtonBase().Style(modelSettingsRowStyle).
		Label(label).Tooltip(label).OnClick(action)
}

func drawModelRowTitle(title, subtitle string) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(space1/2)).Children(func() {
		ui.Text(title).Style(s.FontSize(uiSize), s.SingleLine(true))
		if subtitle != "" {
			ui.Text(subtitle).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		}
	})
}

func drawModelRowTrail(label string) {
	if label != "" {
		ui.Text(label).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.MinWidth(0),
		)
	}
	ui.Icon(chevronIcon).Style(
		s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
	)
}

func (a *App) drawModelSettingsErrors() {
	p := &a.settings.models
	ui.Show(func() bool {
		_ = a.settingsRev.Get()
		return p.saveErr != ""
	}, func() {
		ui.Text(func() string {
			_ = a.settingsRev.Get()
			return p.saveErr
		}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger)).Selectable()
	})
	ui.Show(func() bool {
		_ = a.settingsRev.Get()
		return p.refreshErr != ""
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			ui.Text(func() string {
				_ = a.settingsRev.Get()
				return p.refreshErr
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(captionSize), s.TextColor(s.Palette.Warning))
			uiButton(btnSecondary, rotateCCWIcon, "重试", false, a.refreshOptions)
		})
	})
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
