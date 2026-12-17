package mobile

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) renderChatItem(it *chatItem) {
	switch it.kind {
	case kindUser:
		a.renderUserItem(it)
	case kindAssistant:
		a.renderAssistantItem(it)
	case kindThinking:
		a.renderThinkingItem(it)
	case kindTool:
		a.renderToolItem(it)
	case kindNotice:
		ui.Text(it.textSig).Style(
			s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
		)
	case kindCompaction:
		a.renderCompactionItem(it)
	case kindSkill:
		a.renderSkillItem(it)
	}
}

func (a *App) renderUserItem(it *chatItem) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(kit.Space1)).Children(func() {
		ui.Column().Style(
			s.MaxWidth(s.Percent(88)), s.Padding(kit.Space2+2, kit.Space3),
			s.Radius(kit.RadiusLG), s.Background(s.Palette.Surface),
			s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(kit.Space2),
		).Children(func() {
			ui.Dynamic(func() {
				it.rev.Get()
				if len(it.pictures) > 0 {
					a.renderPictures(it.pictures)
				}
			})
			ui.Show(func() bool { return it.textSig.Get() != "" }, func() {
				ui.Text(it.textSig).Style(s.FontSize(kit.BodySize))
			})
		})
		ui.Show(func() bool { return it.textSig.Get() != "" }, func() {
			a.messageActionBar(func() string { return it.textSig.Peek() })
		})
	})
}

func (a *App) renderAssistantItem(it *chatItem) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space1)).Children(func() {
		a.renderMarkdownStream(&a.md, it)
		ui.Show(it.doneSig, func() {
			a.messageActionBar(func() string { return it.textSig.Peek() })
		})
	})
}

func (a *App) renderThinkingItem(it *chatItem) {
	ui.Column().Style(
		s.Width(s.Fill), s.Radius(kit.RadiusMD),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	).Children(func() {
		p := ui.CollapsibleBase(it.openSig)
		p.Trigger.Label("思考过程").Style(
			s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Text(func() string {
				if it.doneSig.Get() {
					return "思考过程"
				}
				return "正在思考…"
			}).Style(s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted))
			ui.Icon(kit.ChevronDownIcon).Style(
				s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
			)
		})
		p.Panel(func(panel ui.Element) {
			panel.Style(kit.CollapsiblePanelAttr, s.Padding(0, kit.Space3, kit.Space3, kit.Space3))
			a.renderMarkdownStream(&a.mdNote, it)
		})
	})
}

func (a *App) renderToolItem(it *chatItem) {
	ui.Column().Style(
		s.Width(s.Fill), s.Radius(kit.RadiusMD),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	).Children(func() {
		p := ui.CollapsibleBase(it.openSig)
		p.Trigger.Label("工具调用").Style(
			s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space2),
		).Children(func() {
			ui.Dynamic(func() {
				it.rev.Get()
				iconColor := s.Palette.Warning
				if it.failed {
					iconColor = s.Palette.Danger
				} else if it.done {
					iconColor = s.Palette.Success
				}
				ui.Box().Style(
					s.Width(kit.StatusDotSize+2), s.Height(kit.StatusDotSize+2),
					s.Radius((kit.StatusDotSize+2)/2), s.Background(iconColor), s.NoShrink(true),
				)
				ui.Text(cmp.Or(it.title, it.tool, "工具调用")).Style(
					s.Grow(1), s.FontSize(kit.UISize), s.MaxLines(1),
				)
			})
			ui.Icon(kit.ChevronDownIcon).Style(
				s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		})
		p.Panel(func(panel ui.Element) {
			panel.Style(kit.CollapsiblePanelAttr, s.Padding(0, kit.Space3, kit.Space3, kit.Space3))
			ui.Dynamic(func() {
				it.rev.Get()
				ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
					if it.args != "" {
						a.codeSnippet("参数", it.args)
					}
					for i, d := range it.diffs {
						a.toolDiffCard(i, d)
					}
					if it.result != "" {
						a.codeSnippet("输出", it.result)
					}
					if len(it.pictures) > 0 {
						a.renderPictures(it.pictures)
					}
				})
			})
		})
	})
}

func (a *App) toolDiffCard(idx int, d protocol.ToolCallDiff) {
	ui.Column().Key(idx).Style(
		s.Width(s.Fill), s.Padding(kit.Space2), s.Gap(kit.Space1),
		s.Radius(kit.RadiusSM), s.Background(kit.TokenSurfaceCode),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1)).Children(func() {
			ui.Icon(kit.DiffIcon).Style(s.FontSize(kit.IconSM), s.TextColor(s.Palette.Accent))
			ui.Text(d.Path).Style(
				s.FontSize(kit.CaptionSize), s.FontWeight(s.Semibold), s.MaxLines(1),
			)
		})
		preview := d.NewText
		if len(preview) > 1200 {
			preview = preview[:1200] + "\n…"
		}
		if preview != "" {
			ui.Text(preview).Style(
				s.Font(kit.MonoFamily), s.FontSize(kit.CodeSize), s.TextColor(s.Palette.TextMuted),
			)
		}
	})
}

func (a *App) codeSnippet(title, content string) {
	text := content
	if len(text) > 3000 {
		text = text[:3000] + "\n…"
	}
	ui.Column().Style(s.Gap(kit.Space1)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(title).Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted))
			ui.ButtonBase().OnClick(func() { a.copyText(content) }).Label("复制"+title).
				Style(s.Padding(2, kit.Space1), s.Radius(kit.RadiusXS)).
				Children(func() {
					ui.Text("复制").Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Accent))
				})
		})
		ui.Box().Style(
			s.Width(s.Fill), s.Padding(kit.Space2), s.Radius(kit.RadiusSM),
			s.Background(kit.TokenSurfaceCode),
		).Children(func() {
			ui.Text(text).Style(s.Font(kit.MonoFamily), s.FontSize(kit.CodeSize))
		})
	})
}

func (a *App) renderCompactionItem(it *chatItem) {
	ui.Show(func() bool { return !it.doneSig.Get() }, func() {
		ui.Text("正在压缩上下文…").Style(
			s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
		)
	})
	ui.Show(it.doneSig, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Radius(kit.RadiusSM),
			s.Background(s.Palette.Surface),
		).Children(func() {
			p := ui.CollapsibleBase(it.openSig)
			p.Trigger.Label("上下文压缩").Style(
				s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
			).Children(func() {
				label := "上下文已压缩"
				if it.failed {
					label = "上下文压缩失败"
				}
				ui.Text(label).Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
				)
				ui.Icon(kit.ChevronDownIcon).Style(
					s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
				)
			})
			p.Panel(func(panel ui.Element) {
				panel.Style(
					kit.CollapsiblePanelAttr,
					s.Padding(0, kit.Space3, kit.Space2, kit.Space3),
				)
				a.renderMarkdownStream(&a.mdNote, it)
			})
		})
	})
}

func (a *App) renderSkillItem(it *chatItem) {
	ui.Row().Style(
		s.Padding(kit.Space1, kit.Space2), s.Radius(kit.RadiusSM),
		s.Background(kit.TokenFillSubtle), s.Gap(kit.Space1), s.Align(s.Center),
	).Children(func() {
		ui.Icon(kit.ScrollIcon).Style(s.FontSize(kit.IconSM), s.TextColor(s.Palette.Accent))
		ui.Text("技能 /"+it.skill).Style(
			s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
		)
	})
}

func (a *App) renderPictures(pics []*ui.Bitmap) {
	ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true)).Children(func() {
		for i, bmp := range pics {
			if bmp == nil {
				continue
			}
			ui.Image(bmp).Fit(ui.Cover).Key(i).Style(
				s.Width(120), s.Height(120), s.Radius(kit.RadiusSM),
			)
		}
	})
}

func (a *App) messageActionBar(getText func() string) {
	ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
		ui.ButtonBase().OnClick(func() { a.copyText(getText()) }).Label("复制").
			Style(s.Padding(kit.Space1, kit.Space2), s.Radius(kit.RadiusXS),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space1)).
			Children(func() {
				ui.Icon(kit.CopyIcon).Style(
					s.FontSize(kit.IconXS), s.TextColor(s.Palette.TextMuted),
				)
				ui.Text("复制").Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted))
			})
		ui.ButtonBase().OnClick(func() { a.openSelectText(getText()) }).Label("选择文本").
			Style(s.Padding(kit.Space1, kit.Space2), s.Radius(kit.RadiusXS),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space1)).
			Children(func() {
				ui.Text("选择文本").Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
				)
			})
	})
}

func (a *App) renderMarkdownStream(base *markdown.Options, it *chatItem) {
	ui.Dynamic(func() {
		cfg := a.themeCfg.Get()
		sc := kit.SchemeByID(cfg.Palette)
		var mdTheme *markdown.Theme
		if base.Theme != nil {
			th := *base.Theme
			th.Link = s.Palette.Accent
			th.CodeColors = kit.MarkdownCodeColors(sc)
			th.CodeFont = kit.MonoFamily
			mdTheme = &th
		}
		o := &markdown.Options{
			Theme:      mdTheme,
			Extensions: base.Extensions,
			Math:       base.Math,
			InlineMath: base.InlineMath,
			Reveal:     base.Reveal,
			OnLink: func(href string) {
				if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
					_ = mygo.Shell.OpenExternal(href)
				}
			},
			Block: func(d *parser.Document, i int) bool {
				b := d.Block(i)
				if b.Kind == parser.MathBlock && b.Open && base.Math != nil {
					kit.ShowMathSource(base, strings.TrimRight(d.Lines(i), "\n"))
					return true
				}
				return false
			},
		}
		o.EnableFrontmatter()
		a.mermaid.UseCodeBlocks(o, &it.mermaid, nil, nil)
		markdown.Stream(it.textSig, it.doneSig, o)
	})
}

func (a *App) chatOptionsSheet() {
	uimobile.Sheet(a.optionsOpen, uimobile.SheetOptions{
		Detents: []float32{0.68, 0.92},
		Label:   "会话设置",
	}, func() {
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Dynamic(func() {
				ch := a.activeChatSig.Get()
				if ch == nil {
					return
				}
				ch.rev.Get()
				ui.Column().Style(
					s.Padding(kit.Space3, kit.Space4, kit.Space5, kit.Space4), s.Gap(kit.Space4),
				).Children(func() {
					ui.Text("会话设置").Style(
						s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold),
					)
					a.usageSummaryCard(ch)
					for _, opt := range ch.options {
						a.configOptionSection(ch, opt)
					}
					a.sessionManageSection(ch)
				})
			})
		})
	})
}

func (a *App) usageSummaryCard(ch *chatSession) {
	ui.Column().Style(
		s.Padding(kit.Space3), s.Radius(kit.RadiusMD), s.Background(s.Palette.Surface),
		s.Gap(kit.Space2),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("上下文占用").Style(s.FontSize(kit.UISize), s.FontWeight(s.Semibold))
			label := formatTokens(ch.usage.Used)
			if ch.usage.ContextWindow > 0 {
				pct := int(float64(ch.usage.Used) * 100 / float64(ch.usage.ContextWindow))
				label = fmt.Sprintf("%s / %s（%d%%）",
					formatTokens(ch.usage.Used), formatTokens(ch.usage.ContextWindow), pct)
			}
			ui.Text(label).Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted))
		})
		if ch.usage.ContextWindow > 0 {
			ratio := min(float32(1), float32(ch.usage.Used)/float32(ch.usage.ContextWindow))
			ui.Box().Style(
				s.Width(s.Fill), s.Height(kit.UsageBarHeight),
				s.Radius(kit.UsageBarRadius), s.Background(kit.TokenFillSubtle), s.Overflow(s.Clip),
			).Children(func() {
				ui.Box().Style(
					s.Width(s.Percent(ratio*100)), s.Height(s.Fill),
					s.Background(kit.UsageColor(ratio)),
				)
			})
		}
		ui.Text("目录："+cmp.Or(ch.cwd, "未知")).Style(
			s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
		)
	})
}

func (a *App) configOptionSection(ch *chatSession, opt protocol.ConfigOption) {
	if opt.Type == protocol.ConfigTypeBoolean {
		on := ch.boolOptSignal(opt.ID, opt.BoolValue)
		ui.Watch(on.Get, func(next, prev bool) {
			if next != prev && next != ch.boolOptValue(opt.ID) {
				a.setConfigOption(ch, opt.ID, "", new(next))
			}
		})
		ui.Column().Style(
			s.Background(s.Palette.Surface), s.Radius(kit.RadiusMD), s.Overflow(s.Clip),
		).Children(func() {
			uimobile.ListRow(uimobile.RowOptions{
				Title:    opt.Name,
				Subtitle: opt.Description,
				Trailing: func() { uimobile.Switch(on, opt.Name) },
			})
		})
		return
	}
	ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
		ui.Text(opt.Name).Style(s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(
			s.Background(s.Palette.Surface), s.Radius(kit.RadiusMD), s.Overflow(s.Clip),
		).Children(func() {
			for i, val := range opt.Options {
				if i > 0 {
					ui.Divider()
				}
				selected := val.Value == opt.CurrentValue
				uimobile.ListRow(uimobile.RowOptions{
					Title:    cmp.Or(val.Name, val.Value),
					Subtitle: val.Description,
					Trailing: func() {
						if selected {
							ui.Icon(kit.CheckIcon).Style(
								s.FontSize(kit.IconMD), s.TextColor(s.Palette.Accent),
							)
						}
					},
				}).OnClick(func() {
					if !selected {
						a.setConfigOption(ch, opt.ID, val.Value, nil)
					}
				})
			}
		})
	})
}

func (a *App) sessionManageSection(ch *chatSession) {
	ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
		if ch.caps.Rename {
			ui.Button("重命名会话").OnClick(func() {
				a.optionsOpen.Set(false)
				a.openRenameSheet(ch.id, ch.title)
			}).Style(s.Width(s.Fill))
		}
		if ch.caps.Delete {
			ui.Button("删除会话").OnClick(func() {
				a.deleteSession(ch.id)
			}).Style(s.Width(s.Fill), s.TextColor(s.Palette.Danger))
		}
	})
}

// selectTextSheet 提供可拖动手柄的只读 TextArea，弥补 MyGo 触屏只读文本缺少拖拽选区手柄的限制。
func (a *App) selectTextSheet() {
	uimobile.Sheet(a.selectOpen, uimobile.SheetOptions{
		Detents: []float32{0.68, 0.92},
		Label:   "自由选择文本",
	}, func() {
		ui.Column().Style(
			s.Grow(1), s.Width(s.Fill),
			s.Padding(kit.Space3, kit.Space4, kit.Space4, kit.Space4), s.Gap(kit.Space3),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("自由选择文本").Style(
					s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold),
				)
				ui.Button("复制全部").OnClick(func() {
					a.copyText(a.selectTextSig.Peek())
				})
			})
			ui.TextAreaBase(a.selectTextSig).
				ReadOnly(true).
				Style(
					s.Grow(1), s.Width(s.Fill), s.Padding(kit.Space3),
					s.Radius(kit.RadiusMD), s.Background(s.Palette.Surface),
					s.BorderWidth(1), s.BorderColor(s.Palette.Border),
					s.FontSize(kit.BodySize),
				)
		})
	})
}

func (a *App) mermaidSheet() {
	uimobile.Sheet(a.mermaidOpen, uimobile.SheetOptions{
		Detents: []float32{0.85},
		Label:   "图表预览",
	}, func() {
		ui.Dynamic(func() {
			job := a.mermaidJob.Get()
			if job == nil || job.Scene == nil {
				return
			}
			ui.Column().Style(
				s.Grow(1), s.Width(s.Fill),
				s.Padding(kit.Space2, kit.Space4, kit.Space4, kit.Space4), s.Gap(kit.Space2),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text("图表预览（双指缩放）").Style(
						s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold),
					)
					ui.Button("复制源码").OnClick(func() { a.copyText(job.Source) })
				})
				uimobile.Zoomable(a.mermaidZoom, uimobile.ZoomOptions{
					Min: 1, Max: 5, DoubleTap: 2.5,
				}, func() {
					box := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
					kit.DrawMermaid(
						box, job, a.themeCfg,
						func(r ui.Rect) (float32, float32, float64) {
							scale := kit.FitMermaid(r, job)
							w := float32(job.Scene.Width * scale)
							h := float32(job.Scene.Height * scale)
							return r.X + (r.W-w)/2, r.Y + (r.H-h)/2, scale
						},
					)
				}).Style(
					s.Grow(1), s.Width(s.Fill),
					s.Radius(kit.RadiusMD), s.Background(s.Palette.Surface),
				)
			})
		})
	})
}
