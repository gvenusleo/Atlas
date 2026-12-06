package gui

import (
	"cmp"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/firede/limu/limumygo"
	"github.com/firede/limu/style"
)

func (m *mermaidRenderer) useCodeBlocks(
	o *markdown.Options, layouts *mermaidLayouts, scroll *ui.ScrollState,
) {
	o.Code = map[string]func(*ui.Context, *markdown.CodeBlockView){
		"mermaid": func(c *ui.Context, b *markdown.CodeBlockView) {
			m.showCodeBlock(c, b, layouts, scroll)
		},
	}
}

func (m *mermaidRenderer) showCodeBlock(
	c *ui.Context, b *markdown.CodeBlockView, layouts *mermaidLayouts, scroll *ui.ScrollState,
) {
	box := ui.Column(c.Key("mermaid")).AlignSelf(ui.Stretch).MinWidth(0)
	var job *mermaidLayout
	if b.Open {
		delete(*layouts, b.Index)
	} else {
		t := c.Theme()
		job = m.layoutDiagram(layouts, b.Index, b.Code(), t.Font, codeFont.Family,
			float64(t.FontSize))
	}
	if job != nil && job.scene != nil && m.showInlineDiagram(c, box, scroll, job) {
		return
	}
	box.Children(func() {
		if job != nil && job.err != "" {
			ui.Row(c.Key("mermaid-err")).AlignItems(ui.Center).Gap(space2).
				Padding(space1+1, space2+2).Margin(0, 0, space1, 0).Radius(radiusSM).
				Background(bannerBg(c.Theme().Warning)).Border(1, c.Theme().Warning).
				Children(func() {
					ui.Text(c, "图表渲染失败，已回退为源码："+job.err).
						FontSize(captionSize).TextColor(c.Theme().Text).SingleLine()
				})
		}
		markdown.DefaultCodeBlock(c, b)
	})
}

// mermaidMaxHeight 限制内联图表在高窗口中的占用，单位为 DIP。
const mermaidMaxHeight = 320

func (m *mermaidRenderer) showInlineDiagram(
	c *ui.Context, box ui.Element, scroll *ui.ScrollState, job *mermaidLayout,
) bool {
	_, windowHeight := c.Size()
	maxHeight := min(mermaidMaxHeight, windowHeight*0.45)
	sc := job.scene
	ratio := float32(sc.Width / sc.Height)
	// 先把高度上限折算进宽度，再让布局按实际可用宽度等比收缩。
	maxWidth := min(float32(sc.Width), maxHeight*ratio)
	if scroll != nil && !prepareMermaidScroll(c, box, scroll, job, maxWidth, ratio) {
		return false
	}
	box.Children(func() { m.showDiagram(c, job, maxWidth, ratio) })
	return true
}

func prepareMermaidScroll(
	c *ui.Context, box ui.Element, scroll *ui.ScrollState, job *mermaidLayout,
	maxWidth, ratio float32,
) bool {
	if job.shown || scroll.Y <= 0 {
		job.shown = true
		return true
	}
	old := box.LayoutBounds()
	if old.H <= 0 {
		// 返回预览时先恢复源码的尺寸。MyGo 在尺寸提交后会重建视图。
		box.InView()
		return false
	}
	job.shown = true
	viewport := scroll.Bounds(c)
	if viewport.H <= 0 || old.Y >= viewport.Y {
		return true
	}
	height := max(barButton, min(old.W, maxWidth)/ratio)
	// 视口起点在源码内时，只补偿起点上方被折叠的部分。
	above := viewport.Y - old.Y
	if above >= old.H || above > height {
		scroll.Y = max(0, scroll.Y+height-min(above, old.H))
	}
	return true
}

func (m *mermaidRenderer) showDiagram(c *ui.Context, job *mermaidLayout, maxWidth, ratio float32) {
	t := c.Theme()
	block := ui.Column(c.Key("inline-diagram")).AlignSelf(ui.Stretch).AlignItems(ui.Center).
		Justify(ui.Center).MinHeight(barButton)
	hovered := block.Hovered()
	block.Children(func() {
		box := ui.Box(c.Key("diagram")).Width(maxWidth).MaxWidthPercent(100).AspectRatio(ratio)
		drawMermaid(box, t, job, func(r ui.Rect) (float32, float32, float64) {
			return r.X, r.Y, fitMermaid(r, job)
		})
		ui.Row(c.Key(job)).Gap(2).Absolute().Top(0).Right(0).Children(func() {
			m.showDiagramActions(c, t, job, hovered)
		})
	})
}

func (m *mermaidRenderer) showDiagramActions(
	c *ui.Context, t *ui.Theme, job *mermaidLayout, hovered bool,
) {
	copyButton := quietButton(c.Key("copy-mermaid"), t, "复制源码", nil).
		Size(barButton, barButton)
	copiedAt := ui.Local(copyButton, "copied-at", func() time.Time { return time.Time{} })
	now, services := c.Now(), c.Services()
	copyButton.OnClick(func() {
		services.WriteClipboard(job.source)
		*copiedAt = now
	})
	glyph, tip := copyIcon, "复制源码"
	if left := copiedFor - now.Sub(*copiedAt); left > 0 {
		glyph, tip = checkIcon, "已复制"
		c.After(left)
	}
	showDiagramAction(c, t, copyButton, glyph, tip, hovered)

	expand := quietButton(c.Key("expand-mermaid"), t, "展开图表", func() {
		m.preview = &mermaidPreview{layout: job}
	}).Size(barButton, barButton)
	showDiagramAction(c, t, expand, expandIcon, "展开图表", hovered)
}

func showDiagramAction(
	c *ui.Context, t *ui.Theme, button ui.Element, glyph *ui.SVG, tip string, hovered bool,
) {
	focused := button.FocusWithin()
	if hovered || focused && button.FocusVisible() {
		button.Tooltip(tip).Children(func() {
			ui.Icon(c, glyph).FontSize(iconSM).TextColor(t.TextMuted)
		})
	} else {
		// 保留 Tab 顺序，隐藏时允许指针落在图表上。
		button.Opacity(0).PassThrough()
	}
}

func fitMermaid(r ui.Rect, job *mermaidLayout) float64 {
	sc := job.scene
	return min(1, float64(r.W)/sc.Width, float64(r.H)/sc.Height)
}

func drawMermaid(
	el ui.Element, t *ui.Theme, job *mermaidLayout,
	place func(ui.Rect) (x, y float32, scale float64),
) {
	sc := job.scene
	look := mermaidLook(t)
	el.Role(ui.RoleImage).Label(cmp.Or(sc.Title, "Mermaid 图表")).Description(sc.Desc).
		Draw(func(p *ui.Painter, r ui.Rect) {
			x, y, scale := place(r)
			if scale > 0 {
				opts := limumygo.Options{Look: look, Fonts: job.fonts, Scale: scale}
				p.Clip(r, 0, func() { limumygo.Paint(p, sc, x, y, &opts) })
			}
		})
}

func mermaidLook(t *ui.Theme) style.Look {
	accent := accentFg(t)
	tokens := activeScheme.lightTokens
	if t.Dark {
		tokens = activeScheme.darkTokens
	}
	color := func(c ui.Color) style.Color { return style.Color{R: c.R, G: c.G, B: c.B, A: c.A} }
	return style.Look{Theme: &style.Theme{
		Bg:         color(t.Background),
		Fg:         color(t.Text),
		Muted:      color(t.TextMuted),
		Line:       color(t.TextMuted),
		Surface:    color(surfaceSidebar(t)),
		SurfaceAlt: color(fillHover(t)),
		Border:     color(borderDefault(t)),
		Accent:     color(accent),
		Critical:   color(t.Danger),
		Series: [8]style.Color{
			color(accent), color(t.Success), color(t.Warning), color(t.Danger),
			color(tokens[3]), color(tokens[4]), color(tokens[5]), color(t.TextMuted),
		},
		Radius:      float64(t.Radius),
		StrokeWidth: 1,
	}}
}
