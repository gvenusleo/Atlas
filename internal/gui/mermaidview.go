package gui

import (
	"cmp"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/firede/limu/style"

	"github.com/gvenusleo/atlas/internal/limuui"
)

var diagramActionStyle = s.Of(
	s.Width(barButton), s.Height(barButton),
	s.Opacity(0),
	s.GroupHover(s.Opacity(1)),
	s.GroupFocusWithin(s.Opacity(1)),
)

func (m *mermaidRenderer) useCodeBlocks(
	o *markdown.Options, layouts *mermaidLayouts, scroll *ui.ScrollState, scrollEl *ui.Element,
) {
	o.Code = map[string]func(*markdown.CodeBlockView){
		"mermaid": func(b *markdown.CodeBlockView) {
			m.showCodeBlock(b, layouts, scroll, scrollEl)
		},
	}
}

func (m *mermaidRenderer) showCodeBlock(
	b *markdown.CodeBlockView, layouts *mermaidLayouts, scroll *ui.ScrollState, scrollEl *ui.Element,
) {
	c := ui.Current()
	line := b.SourceLine()

	type mermaidFontKey struct {
		uiFont   string
		codeFont string
		fontSize float32
	}
	fontKey := ui.NewMemo(func() mermaidFontKey {
		t := c.Theme()
		code := codeFont.Family
		if m.themeCfg != nil {
			code = m.themeCfg.Get().codeFont
		}
		return mermaidFontKey{uiFont: t.Font, codeFont: code, fontSize: t.FontSize}
	})
	box := ui.Column().Key("mermaid").Style(s.AlignSelf(s.Stretch), s.MinWidth(0))
	box.Children(func() {
		ui.Dynamic(func() {
			open := b.Open()
			var job *mermaidLayout
			if open {
				// 仅在代码块闭合后再读取 b.Code()，避免流式输出期间每帧重建整个 DefaultCodeBlock。
				delete(*layouts, line)
			} else {
				code := b.Code()
				fk := fontKey.Get()
				job = m.layoutDiagram(
					layouts, line, code, fk.uiFont, fk.codeFont, float64(fk.fontSize),
				)
				if job == nil {
					m.queueRev.Get()
				}
			}
			if job != nil {
				job.rev.Get()
			}
			if job != nil && job.scene != nil {
				if scroll != nil && scrollEl != nil && !job.shown {
					compensateMermaidScroll(c, box, scroll, *scrollEl, job)
				}
				m.showInlineDiagram(job)
				return
			}
			if job != nil && job.err != "" {
				ui.Row().Key("mermaid-err").Style(
					s.Align(s.Center), s.Gap(space2), s.Padding(space1+1, space2+2),
					s.Margin(0, 0, space1, 0), s.Radius(radiusSM),
					s.Background(bannerBg(s.Palette.Warning)),
					s.BorderWidth(1), s.BorderColor(s.Palette.Warning),
				).Children(func() {
					ui.Text("图表渲染失败，已回退为源码："+job.err).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.Text), s.SingleLine(true),
					)
				})
			}
			markdown.DefaultCodeBlock(b)
		})
	})
}

// compensateMermaidScroll 在视口上方的 Mermaid 源码被图表替换后补偿滚动位置，防止正文跳动。
func compensateMermaidScroll(
	c *ui.Context, box ui.Element, scroll *ui.ScrollState, scrollEl ui.Element, job *mermaidLayout,
) {
	job.shown = true
	old := box.LayoutBounds()
	viewport := scrollEl.LayoutBounds()
	if old.H <= 0 || viewport.H <= 0 || old.Y >= viewport.Y {
		return
	}
	sc := job.scene
	ratio := float32(sc.Width / sc.Height)
	winH := c.Size().Peek().Height
	maxW := min(float32(sc.Width), min(mermaidMaxHeight, winH*0.45)*ratio)
	height := max(barButton, min(old.W, maxW)/ratio)
	above := viewport.Y - old.Y
	if above >= old.H || above > height {
		c.Post(func() {
			if y := scroll.Y(); y > 0 {
				scroll.ScrollTo(scroll.X(), max(0, y+height-min(above, old.H)))
			}
		})
	}
}

// mermaidMaxHeight 限制内联图表在高窗口中的占用，单位为 DIP。
const mermaidMaxHeight = 320

func (m *mermaidRenderer) showInlineDiagram(job *mermaidLayout) {
	c := ui.Current()
	sc := job.scene
	ratio := float32(sc.Width / sc.Height)
	maxWidth := func() float32 {
		winH := c.Size().Get().Height
		maxH := min(mermaidMaxHeight, winH*0.45)
		return min(float32(sc.Width), maxH*ratio)
	}
	m.showDiagram(job, maxWidth, ratio)
}

func (m *mermaidRenderer) showDiagram(job *mermaidLayout, maxWidth func() float32, ratio float32) {
	ui.Column().Key("inline-diagram").Group().Style(
		s.AlignSelf(s.Stretch), s.Align(s.Center), s.Justify(s.Center), s.MinHeight(barButton),
	).Children(func() {
		box := ui.Box().Key("diagram").Style(
			s.Width(maxWidth), s.MaxWidth(s.Percent(100)), s.AspectRatio(ratio),
		)
		drawMermaid(box, job, m.themeCfg, func(r ui.Rect) (float32, float32, float64) {
			return r.X, r.Y, fitMermaid(r, job)
		})
		ui.Row().Key(job).Style(
			s.Gap(2), s.Position(s.Absolute), s.Top(0), s.Right(0),
		).Children(func() {
			m.showDiagramActions(job)
		})
	})
}

func (m *mermaidRenderer) showDiagramActions(job *mermaidLayout) {
	c := ui.Current()
	copied := ui.NewSignal(false)
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	copyGlyph := func() *ui.SVG {
		if copied.Get() {
			return checkIcon
		}
		return copyIcon
	}
	copyTip := func() string {
		if copied.Get() {
			return "已复制"
		}
		return "复制源码"
	}
	quietButton("复制源码", func() {
		mygo.Clipboard.WriteText(job.source)
		copied.Set(true)
		if cancel != nil {
			cancel()
		}
		cancel = c.After(copiedFor, func() { copied.Set(false) })
	}).Style(diagramActionStyle).Tooltip(copyTip).Children(func() {
		ui.Icon(copyGlyph).Style(s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted))
	})

	quietButton("展开图表", func() {
		m.preview.Set(newMermaidPreview(job, m.themeCfg))
	}).Style(diagramActionStyle).Tooltip("展开图表").Children(func() {
		ui.Icon(expandIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted))
	})
}

func fitMermaid(r ui.Rect, job *mermaidLayout) float64 {
	sc := job.scene
	return min(1, float64(r.W)/sc.Width, float64(r.H)/sc.Height)
}

func drawMermaid(
	el ui.Element, job *mermaidLayout, themeCfg *ui.Signal[themeConfig],
	place func(ui.Rect) (x, y float32, scale float64),
) {
	sc := job.scene
	el.Role(ui.RoleImage).Label(cmp.Or(sc.Title, "Mermaid 图表")).Description(sc.Desc).
		Draw(func(p *ui.Painter, r ui.Rect) {
			x, y, scale := place(r)
			if scale > 0 {
				var pal scheme
				if themeCfg != nil {
					pal = schemeByID(themeCfg.Peek().palette)
				} else {
					pal = schemeByID(defaultScheme)
				}
				opts := limuui.Options{
					Look:  mermaidLook(p.Theme(), pal),
					Fonts: job.fonts,
					Scale: scale,
				}
				p.Clip(r, 0, func() { limuui.Paint(p, sc, x, y, &opts) })
			}
		})
	if themeCfg != nil {
		ui.Effect(func() {
			themeCfg.Get()
			el.Repaint()
		})
	}
}

func mermaidLook(t *ui.Theme, sc scheme) style.Look {
	tokens := schemeTokens(sc, t.Dark)
	color := func(c s.Color) style.Color {
		c = t.Resolve(c)
		return style.Color{R: c.R, G: c.G, B: c.B, A: c.A}
	}
	return style.Look{Theme: &style.Theme{
		Bg:         color(t.Background),
		Fg:         color(t.Text),
		Muted:      color(t.TextMuted),
		Line:       color(t.TextMuted),
		Surface:    color(t.Surface),
		SurfaceAlt: color(t.SurfaceHover),
		Border:     color(t.Border),
		Accent:     color(t.Accent),
		Critical:   color(t.Danger),
		Series: [8]style.Color{
			color(t.Accent), color(t.Success), color(t.Warning), color(t.Danger),
			color(tokens[3]), color(tokens[4]), color(tokens[5]), color(t.TextMuted),
		},
		Radius:      float64(t.Radius),
		StrokeWidth: 1,
	}}
}
