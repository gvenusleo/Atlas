package mobile

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

func (a *App) streamViewOptions(ch *chatSession) *kit.StreamViewOptions {
	return &kit.StreamViewOptions{
		TouchMode: true,
		Cwd:       ch.cwd,
		RunSig:    ch.runSig,
		ClockTick: a.clockTick,
		Visible: func() bool {
			return a.currentSig.Get() == ch
		},
		HoldPlace: func() {
			if ch.listEl != nil {
				ch.listEl.HoldPlace()
			}
		},
		CodeTheme: func() *editor.Theme { return kit.CodeTheme(a.peekScheme()) },
		CodeFont:  func() editor.Font { return editor.Font{Family: kit.MonoFamily, Size: mCodeSize} },
		RenderMarkdown: func(it *kit.Item) {
			a.renderItemMarkdown(it)
		},
		RenderPictures: func(pics []*kit.Picture, user bool) {
			a.renderStreamPictures(pics, user)
		},
		OnSelectText: func(text string) {
			a.openSelectText(text)
		},
	}
}

func (a *App) renderItemMarkdown(it *kit.Item) {
	base := &a.mdNote
	if it.Kind == kit.ItemAssistant {
		base = &a.md
	}
	ui.DynamicOn(func() string { return a.themeCfg.Get().Palette }, func(palette string) {
		opts := a.makeMarkdownOptions(base, palette, &it.Mermaid)
		if it.Kind == kit.ItemAssistant && !it.DoneSig.Peek() {
			if it.StreamRendered {
				opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
			}
			it.StreamRendered = true
		}
		markdown.Stream(it.TextSig, it.DoneSig, opts)
	})
}

func (a *App) makeMarkdownOptions(
	base *markdown.Options, palette string, layouts *kit.MermaidLayouts,
) *markdown.Options {
	o := kit.CloneMarkdownOptions(base, palette, "")
	o.Block = func(d *parser.Document, i int) bool {
		b := d.Block(i)
		if b.Kind == parser.MathBlock && b.Open && base.Math != nil {
			kit.ShowMathSource(o, strings.TrimRight(d.Lines(i), "\n"))
			return true
		}
		return false
	}
	o.OnLink = func(dest string) {
		if kit.IsSafeExternalURL(dest) {
			_ = mygo.Shell.OpenExternal(dest)
		}
	}
	if layouts != nil {
		a.mermaid.UseCodeBlocks(o, layouts, nil, nil)
	}
	return o
}

func (a *App) renderStreamPictures(pics []*kit.Picture, user bool) {
	maxEdge := float32(220)
	if !user {
		maxEdge = 320
	}
	ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
		for i, p := range pics {
			p.StartDecode(a.post)
			ui.Box().Key(i).Children(func() {
				ui.Dynamic(func() {
					p.Rev.Get()
					if p.Bitmap == nil {
						ui.Column().Style(
							s.Width(mThumbPlaceholderW), s.Height(mThumbPlaceholderH),
							s.Padding(kit.Space2),
							s.Radius(kit.RadiusMD), s.Background(kit.TokenFillSubtle),
							s.Justify(s.Center), s.Align(s.Center),
						).Children(func() {
							if p.Err != "" {
								ui.Text("图片加载失败").Style(
									s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
								)
							} else {
								loading.Ring(loading.Options{
									Size: kit.IconMD, Color: s.Palette.TextMuted,
								})
							}
						})
						return
					}
					pw, ph := p.Bitmap.Size()
					scale := min(1, maxEdge/float32(max(pw, 1)), maxEdge/float32(max(ph, 1)))
					w, h := float32(pw)*scale, float32(ph)*scale
					ui.ButtonBase().Label("查看大图").OnClick(func() {
						a.lightboxZoom.Set(uimobile.Zoom{Scale: 1})
						a.lightboxSig.Set(p.Bitmap)
					}).Style(s.Radius(kit.RadiusMD)).Children(func() {
						ui.Image(p.Bitmap).Style(s.Width(w), s.Height(h), s.Radius(kit.RadiusMD))
					})
				})
			})
		}
	})
}

func (a *App) imagePreviewOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	closePreview := func() { a.lightboxSig.Set(nil) }
	ui.Show(func() bool { return a.lightboxSig.Get() != nil }, func() {
		ui.Overlay(func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Background(kit.MaskOpaqueColor()), s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().Label("关闭大图预览").OnClick(closePreview).Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				)
				uimobile.Zoomable(a.lightboxZoom, uimobile.ZoomOptions{
					Min: 1, Max: 4, DoubleTap: 2.2,
				}, func() {
					ui.Box().Style(
						s.Width(s.Fill), s.Height(s.Fill),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						ui.Dynamic(func() {
							bmp := a.lightboxSig.Get()
							if bmp == nil {
								return
							}
							sz := c.Size().Get()
							in := safe.Get()
							maxW := max(120, sz.Width-kit.Space6)
							maxH := max(120, sz.Height-in.Top-in.Bottom-mTopBarHeight-kit.Space6)
							pw, ph := bmp.Size()
							scale := min(1, maxW/float32(max(pw, 1)), maxH/float32(max(ph, 1)))
							ui.Image(bmp).Style(
								s.Width(float32(pw)*scale), s.Height(float32(ph)*scale),
								s.Radius(kit.RadiusMD),
							)
						})
					})
				}).Style(s.Width(s.Fill), s.Height(s.Fill))
				ui.Row().Style(s.Dynamic(func() s.Attr {
					return s.Of(
						s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0),
						s.Padding(safe.Get().Top+kit.Space3, kit.Space4, kit.Space3, kit.Space4),
						s.Justify(s.End),
					)
				})).Children(func() {
					ui.Button("关闭").OnClick(closePreview).
						Style(s.Height(mCompactBtnH), s.FontSize(mCaptionSize))
				})
			})
		})
	})
}

func (a *App) selectTextSheet() {
	uimobile.Sheet(a.selectOpen, uimobile.SheetOptions{
		Detents: []float32{0.6, 0.9},
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Grow(1), s.Padding(kit.Space4), s.Gap(kit.Space3),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("选择文本").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.Row().Style(s.Gap(kit.Space2)).Children(func() {
					ui.Button("复制全部").OnClick(func() {
						a.copyText(a.selectTextSig.Peek())
					}).Style(s.Height(mCompactBtnH), s.FontSize(mCaptionSize))
					ui.Button("完成").OnClick(func() { a.selectOpen.Set(false) }).
						Style(s.Height(mCompactBtnH), s.FontSize(mCaptionSize))
				})
			})
			ui.TextAreaBase(a.selectTextSig).
				ReadOnly(true).
				Style(
					s.Width(s.Fill), s.Grow(1), s.MinHeight(mSelectAreaMinH),
					s.Padding(kit.Space3), s.Radius(kit.RadiusMD),
					s.Background(kit.TokenFillSubtle),
					s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
					s.FontSize(mBodySize),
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
					ui.Text("图表预览").Style(
						s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
					)
					ui.Button("复制源码").OnClick(func() { a.copyText(job.Source) }).
						Style(s.Height(mCompactBtnH), s.FontSize(mCaptionSize))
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
