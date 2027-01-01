package mobile

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

func (a *App) streamViewOptions(ch *chatSession) *kit.StreamViewOptions {
	return &kit.StreamViewOptions{
		TouchMode: true,
		Cwd:       ch.cwd,
		RunSig:    ch.runSig,
		ClockTick: a.clockTick,
		Visible: func() bool {
			return a.currentSig.Get() == ch && (a.router == nil || a.router.Path() == "/")
		},
		HoldPlace: func() {
			if ch.listEl != nil {
				ch.listEl.HoldPlace()
			}
		},
		CodeTheme: func() *editor.Theme { return kit.CodeTheme(a.peekScheme()) },
		CodeFont: func() editor.Font {
			return editor.Font{Family: mCodeFontFamily, Size: mCodeSize}
		},
		CodeFontFamily: func() string { return mCodeFontFamily },
		RenderMarkdown: func(it *kit.Item) {
			a.renderItemMarkdown(ch, it)
		},
		RenderPictures: func(pics []*kit.Picture, user bool) {
			a.renderStreamPictures(pics, user)
		},
		OnOpenFile: func(p string, line int) {
			a.openInspectorFileAt(ch, p, line)
		},
		OnRefillInput: func(text string) {
			if ch.queueEditing != nil {
				a.showToast("请先结束编辑待发消息")
				return
			}
			ch.inputSig.Set(text)
			if ch.composerEl != nil && ch.composerEl.Valid() {
				ch.composerEl.Focus()
			}
		},
		SubagentsSig: ch.subagentsSig,
		OnOpenSubagent: func(id string) {
			a.openSubagentView(ch, id)
		},
	}
}

func (a *App) renderItemMarkdown(ch *chatSession, it *kit.Item) {
	base := &a.mdNote
	if it.Kind == kit.ItemAssistant {
		base = &a.md
	}
	baseDir := ""
	if ch != nil {
		baseDir = ch.cwd
	}
	ui.DynamicOn(func() string { return a.themeCfg.Get().Palette }, func(palette string) {
		opts := a.makeMarkdownOptions(base, palette, ch, baseDir, nil, &it.Mermaid)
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
	base *markdown.Options, palette string, ch *chatSession,
	baseDir string, anchor *ui.Signal[string], layouts *kit.MermaidLayouts,
) *markdown.Options {
	o := kit.CloneMarkdownOptions(base, palette, mCodeFontFamily)
	cwd := baseDir
	if ch != nil && ch.cwd != "" {
		cwd = ch.cwd
	}
	kit.BindMarkdownBlocks(o, baseDir, kit.MarkdownImageOptions{
		WorkspaceImage: func(p string) *ui.Async[ui.ImageSource] {
			rel := kit.NormalizeRelativePath(cwd, p)
			return ui.NewAsync(func() *ws.Client {
				a.connRev.Get()
				return a.client
			}, func(ctx context.Context, cli *ws.Client) (ui.ImageSource, error) {
				return fetchRemoteMarkdownImage(ctx, cli, cwd, rel)
			})
		},
		MaxEdge:     mImageMaxEdge,
		CaptionSize: mCaptionSize,
		OnPreview:   func(src ui.ImageSource, _ string) { a.openLightbox(src) },
	})
	if layouts != nil {
		a.mermaid.UseCodeBlocks(o, layouts, nil, nil)
	}
	o.CodeLink = kit.CodeLink
	o.OnLink = func(dest string) bool { return a.followLink(ch, baseDir, dest) }
	if anchor != nil {
		o.Anchor = anchor.Get
	}
	return o
}

func fetchRemoteMarkdownImage(
	ctx context.Context, cli *ws.Client, cwd, rel string,
) (ui.ImageSource, error) {
	if cli == nil {
		return nil, errors.New("未连接到桌面端")
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	res, err := cli.ReadWorkspaceFile(ctx, ws.ReadWorkspaceFileRequest{
		Cwd:     cwd,
		Rel:     rel,
		MaxEdge: mImageMaxEdge,
	})
	cancel()
	if err != nil {
		return nil, err
	}
	switch {
	case res.Kind == ws.FileImage && res.ImageData != "":
		raw, err := base64.StdEncoding.DecodeString(res.ImageData)
		if err != nil {
			return nil, err
		}
		return kit.DecodePreviewImage(raw, false, mImageMaxEdge)
	case res.Kind == ws.FileText && ws.IsSVG(rel):
		return kit.DecodePreviewImage([]byte(res.Text), true, mImageMaxEdge)
	case res.Note != "":
		return nil, errors.New(res.Note)
	default:
		return nil, errors.New("不支持的图片格式")
	}
}

func (a *App) followLink(ch *chatSession, baseDir, dest string) bool {
	return kit.FollowMarkdownLink(
		dest,
		func(d string) (kit.LinkTarget, bool) {
			return kit.ParseLinkTarget(baseDir, d, nil)
		},
		func(t kit.LinkTarget) {
			if a.router != nil && a.router.Path() == "/subagent" {
				a.router.Back()
			}
			a.openInspectorLink(ch, t)
		},
		a.showToast,
	)
}

func (a *App) renderStreamPictures(pics []*kit.Picture, user bool) {
	c := ui.Current()
	maxEdge := float32(mThumbMaxUser)
	if !user {
		maxEdge = mThumbMaxAssistant
	}
	ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
		for i, p := range pics {
			p.StartDecode(a.post)
			ui.Box().Key(i).Children(func() {
				ui.Dynamic(func() {
					p.Rev.Get()
					if p.Bitmap == nil {
						a.renderPicturePlaceholder(p)
						return
					}
					limit := maxEdge
					if winW := c.Size().Get().Width; winW > 0 {
						limit = min(maxEdge, max(mPreviewMinEdge, winW-kit.Space6*2))
					}
					pw, ph := p.Bitmap.Size()
					scale := min(1, limit/float32(max(pw, 1)), limit/float32(max(ph, 1)))
					w, h := float32(pw)*scale, float32(ph)*scale
					ui.ButtonBase().Label("查看大图").OnClick(func() {
						a.openPictureLightbox(p)
					}).Style(s.Radius(kit.RadiusMD)).Children(func() {
						ui.Image(p.Bitmap).Style(s.Width(w), s.Height(h), s.Radius(kit.RadiusMD))
					})
				})
			})
		}
	})
}

func (a *App) renderPicturePlaceholder(p *kit.Picture) {
	ui.Column().Style(
		s.Width(mThumbPlaceholderW), s.Height(mThumbPlaceholderH),
		s.Padding(kit.Space2), s.Gap(kit.Space1),
		s.Radius(kit.RadiusMD), s.Background(kit.TokenFillSubtle),
		s.Justify(s.Center), s.Align(s.Center),
	).Children(func() {
		if p.Err != "" {
			ui.Text("图片加载失败").Tooltip(p.Err).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger), s.TextAlign(s.Center),
			)
			return
		}
		loading.Ring(loading.Options{Size: kit.IconMD, Color: s.Palette.TextMuted})
	})
}

func (a *App) openLightbox(src ui.ImageSource) {
	a.openLightboxSized(src, 0, 0)
}

func (a *App) openLightboxSized(src ui.ImageSource, fullW, fullH int) {
	if src == nil {
		return
	}
	a.lightboxGen++
	a.lightboxW, a.lightboxH = fullW, fullH
	a.lightboxZoom.Set(uimobile.Zoom{Scale: 1})
	a.lightboxSig.Set(src)
}

func (a *App) closeLightbox() {
	a.lightboxGen++
	a.lightboxW, a.lightboxH = 0, 0
	a.lightboxSig.Set(nil)
}

// openPictureLightbox 打开消息图片大图预览，并在需要时后台按完整清晰度解码替换缩略图。
func (a *App) openPictureLightbox(p *kit.Picture) {
	if p == nil || p.Bitmap == nil {
		return
	}
	a.openLightboxSized(p.Bitmap, p.FullW, p.FullH)
	if !p.NeedsFullDecode() {
		return
	}
	gen := a.lightboxGen
	raw := p.Raw
	go func() {
		full, err := kit.DecodeFullBitmap(raw)
		if err != nil {
			return
		}
		a.post(func() {
			if a.lightboxGen == gen && a.lightboxSig.Peek() != nil {
				a.lightboxSig.Set(full)
			}
		})
	}()
}

func (a *App) imagePreviewOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	closePreview := a.closeLightbox
	var lastSrc ui.ImageSource
	alpha := ui.AnimateTo(func() float32 {
		if src := a.lightboxSig.Get(); src != nil {
			lastSrc = src
			return 1
		}
		return 0
	}, mOverlayFadeAnim)
	visible := ui.NewMemo(func() bool {
		return a.lightboxSig.Get() != nil || alpha.Get() > 0
	})
	ui.Show(visible, func() {
		// 退场动画结束销毁浮层时释放缓存的图片引用，避免大图常驻内存。
		ui.OnCleanup(func() {
			if a.lightboxSig.Peek() == nil {
				lastSrc = nil
			}
		})
		ui.Overlay(func() {
			ui.Box().
				IgnoreInput(func() bool { return a.lightboxSig.Get() == nil }).
				AccessHidden(func() bool { return a.lightboxSig.Get() == nil }).
				OverlayShortcut(0, ui.KeyEscape, closePreview).
				Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
					s.Background(kit.MaskOpaqueColor()), s.Align(s.Center), s.Justify(s.Center),
					ui.LiveOpacity(alpha),
				).Children(func() {
				ui.Box().Hidden(func() bool { return a.lightboxSig.Get() == nil }).Modal()
				ui.ButtonBase().Label("关闭大图预览").OnClick(closePreview).Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				)
				a.imagePreviewZoomBody(c, safe, alpha, func() ui.ImageSource { return lastSrc })
				ui.Row().Style(s.Dynamic(func() s.Attr {
					return s.Of(
						s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0),
						s.Padding(safe.Get().Top+kit.Space2, kit.Space4, kit.Space2, kit.Space4),
						s.Justify(s.End),
					)
				})).Children(func() {
					mMediaButton("关闭", closePreview)
				})
			})
		})
	})
}

func (a *App) imagePreviewZoomBody(
	c *ui.Context, safe ui.Reader[ui.Insets], alpha *ui.Animated, fallback func() ui.ImageSource,
) {
	uimobile.Zoomable(a.lightboxZoom, uimobile.ZoomOptions{
		Min: 1, Max: 4, DoubleTap: 2.2,
	}, func() {
		ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Align(s.Center), s.Justify(s.Center),
			s.Scale(func() float32 { return 0.96 + 0.04*alpha.Get() }),
		).Children(func() {
			ui.Dynamic(func() {
				src := a.lightboxSig.Get()
				if src == nil {
					src = fallback()
				}
				if src == nil {
					return
				}
				sz := c.Size().Get()
				in := safe.Get()
				maxW := max(mPreviewMinEdge, sz.Width-kit.Space6)
				maxH := max(mPreviewMinEdge, sz.Height-in.Top-in.Bottom-mTopBarHeight-kit.Space6)
				pw, ph := float32(a.lightboxW), float32(a.lightboxH)
				if pw <= 0 || ph <= 0 {
					pw, ph = ui.ImageSize(src)
				}
				scale := min(maxW/max(pw, 1), maxH/max(ph, 1))
				if _, isBmp := src.(*ui.Bitmap); isBmp {
					scale = min(1, scale)
				}
				ui.Image(func() ui.ImageSource { return src }).Label("大图预览").Style(
					s.Width(pw*scale), s.Height(ph*scale),
					s.Radius(kit.RadiusMD),
				)
			})
		})
	}).Style(s.Width(s.Fill), s.Height(s.Fill))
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
			a.mermaidSheetBody(job)
		})
	})
}

func (a *App) mermaidSheetBody(job *kit.MermaidLayout) {
	labels := [...]string{"预览", "源码"}
	title := cmp.Or(job.Scene.Title, "图表预览")
	var srcState *editor.State
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
		sheetHeaderBar(title, nil, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
				kit.CopyActionButton(func() string { return job.Source }, mCompactBtnH).
					Style(s.Radius(kit.RadiusMD))
				sheetDoneButton("完成", func() { a.mermaidOpen.Set(false) })
			})
		})
		ui.Column().Style(
			s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
			s.Padding(0, kit.Space4, kit.Space6, kit.Space4), s.Gap(kit.Space3),
		).Children(func() {
			kit.Segmented(
				"m-mermaid-mode", "图表显示方式", a.mermaidMode, len(labels),
				kit.SegmentedFill, mSegmentHeight, nil,
				func(i int) {
					ui.Text(labels[i]).Style(s.FontSize(mUISize), s.FontWeight(s.Medium))
				},
				func(i int) string { return labels[i] },
			)
			ui.Show(func() bool { return a.mermaidMode.Get() == 0 }, func() {
				a.mermaidPreviewCanvas(job)
			}, func() {
				if srcState == nil {
					srcState = kit.ReadOnlyMermaidSource(
						job.Source,
						editor.Font{Family: mCodeFontFamily, Size: mCodeSize},
					)
				}
				srcState.Theme = kit.CodeTheme(a.peekScheme())
				ui.Column().Style(
					s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Padding(kit.Space3),
					s.Radius(kit.RadiusMD), s.Background(kit.TokenSurfaceCode),
				).Children(func() {
					editor.View(srcState).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
				})
			})
		})
	})
}

func (a *App) mermaidPreviewCanvas(job *kit.MermaidLayout) {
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
		s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
		s.Radius(kit.RadiusMD), s.Background(s.Palette.Background),
		s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
	)
}
