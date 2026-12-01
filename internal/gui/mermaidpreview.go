package gui

import (
	"cmp"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/firede/limu/limumygo/mermaid"
)

const (
	mermaidZoomStep      = 1.25
	mermaidMaxZoom       = 4
	mermaidToolbarHeight = barButton + 6
)

type mermaidPreview struct {
	layout *mermaidLayout
	mode   int
	source *editor.State
	zoom   float64 // 适应窗口时为零
	scroll ui.ScrollState
}

func (m *mermaidRenderer) showPreview(c *ui.Context) {
	p := m.preview
	if p == nil {
		return
	}
	t := c.Theme()
	label := cmp.Or(p.layout.scene.Title, "Mermaid 图表")
	width, height := c.Size()
	margin := min(64, max(40, min(width, height)*0.08))
	width, height = width-2*margin, height-2*margin
	padding, gap := t.Space(4), t.Space(3)
	view := ui.Rect{
		W: max(1, width-2*padding), H: max(1, height-2*padding-mermaidToolbarHeight-gap),
	}
	open := true
	// 让面板先处理 Esc，避免工具栏按钮的提示框截获它。
	showModal(c, "mermaid-preview", &open, func() {
		p.showToolbar(c, t, view)
		if p.mode == 0 {
			p.showCanvas(c, t, view)
		} else {
			p.showSource(c, t)
		}
	}).Size(width, height).Padding(padding).Gap(gap).Label(label).
		OnShortcut(0, ui.KeyEscape, func() { m.preview = nil })
	if !open {
		m.preview = nil
	}
}

func (p *mermaidPreview) showToolbar(c *ui.Context, t *ui.Theme, view ui.Rect) {
	labels := [...]string{"预览", "源码"}
	ui.Row(c.Key("diagram-toolbar")).Height(mermaidToolbarHeight).AlignItems(ui.Center).
		Gap(8).Shrink(0).Children(func() {
		segmented(c, t, "diagram-mode", "图表显示方式", &p.mode, len(labels), 0, nil,
			func(i int, color ui.Color) {
				ui.Text(c, labels[i]).FontSize(textSize).TextColor(color)
			},
			func(i int) string { return labels[i] })
		if p.mode == 0 {
			ui.Spacer(c)
			p.showZoomButtons(c, t, view)
		}
	})
}

func (p *mermaidPreview) showZoomButtons(c *ui.Context, t *ui.Theme, view ui.Rect) {
	scale := p.scale(view)
	centerX, centerY := view.W/2, view.H/2
	ui.Row(c.Key("zoom-controls")).Gap(2).Padding(2).Border(1, t.Border).Radius(boxRound).
		Shrink(0).Children(func() {
		iconButton(c.Key("zoom-in"), t, plusIcon, "放大", barButton, func() {
			p.zoomBy(view, centerX, centerY, mermaidZoomStep)
		}).Disabled(scale >= mermaidMaxZoom)
		iconButton(c.Key("zoom-out"), t, minusIcon, "缩小", barButton, func() {
			p.zoomBy(view, centerX, centerY, 1/mermaidZoomStep)
		}).Disabled(scale <= p.minScale(view))
		iconButton(c.Key("reset-zoom"), t, rotateCCWIcon, "还原", barButton, p.fitWindow).
			Disabled(p.zoom == 0)
	})
}

func (p *mermaidPreview) showSource(c *ui.Context, t *ui.Theme) {
	if p.source == nil {
		p.source = readOnlyCode(p.layout.source, mermaid.Language, "Mermaid 源码")
		p.source.FitContent = false
	}
	p.source.Theme, p.source.Font = codeTheme(t), codeFont
	ui.Column(c.Key("diagram-source-panel")).Grow(1).MinHeight(0).Padding(t.Space(3)).
		Background(p.source.Theme.Background).Radius(boxRound).Children(func() {
		editor.View(c.Key("diagram-source"), p.source).Grow(1).MinHeight(0)
	})
}

func (p *mermaidPreview) showCanvas(c *ui.Context, t *ui.Theme, view ui.Rect) {
	sc := p.layout.scene
	scale := p.scale(view)
	w, h := float32(sc.Width*scale), float32(sc.Height*scale)
	scroll := ui.ScrollBoth(c.Key("diagram-canvas")).Size(view.W, view.H).Shrink(0).
		Direction(ui.LeftToRight).TrackScroll(&p.scroll)
	scroll.HandleInput(func(ev ui.InputEvent) bool { return p.handleZoom(view, ev) })
	scroll.Children(func() {
		box := ui.Box(c).Size(max(w, view.W), max(h, view.H)).Shrink(0)
		drawMermaid(box, t, p.layout, func(r ui.Rect) (float32, float32, float64) {
			return r.X + max(0, r.W-w)/2, r.Y + max(0, r.H-h)/2, scale
		})
	})
}

func (p *mermaidPreview) handleZoom(view ui.Rect, ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputZoom:
		if ev.Scale > 0 && ev.Scale != 1 {
			p.zoomBy(view, ev.X, ev.Y, float64(ev.Scale))
			return true
		}
	case ui.InputScroll:
		if ev.Mods&ui.Cmd != 0 && ev.DY != 0 {
			if !ev.Momentum {
				p.zoomBy(view, ev.X, ev.Y, math.Pow(mermaidZoomStep, -float64(ev.DY)/72))
			}
			return true
		}
	}
	return false
}

func (p *mermaidPreview) scale(view ui.Rect) float64 {
	if p.zoom != 0 {
		return max(p.zoom, p.minScale(view))
	}
	return fitMermaid(view, p.layout)
}

func (p *mermaidPreview) minScale(view ui.Rect) float64 {
	return min(0.25, fitMermaid(view, p.layout))
}

func (p *mermaidPreview) fitWindow() {
	p.zoom = 0
	p.scroll.X, p.scroll.Y = 0, 0
}

func (p *mermaidPreview) zoomBy(view ui.Rect, x, y float32, factor float64) {
	before := p.scale(view)
	after := min(mermaidMaxZoom, max(p.minScale(view), before*factor))
	if after == before {
		return
	}
	sc := p.layout.scene
	p.zoom = after
	p.scroll.X = mermaidZoomOffset(x, p.scroll.X, view.W, sc.Width, before, after)
	p.scroll.Y = mermaidZoomOffset(y, p.scroll.Y, view.H, sc.Height, before, after)
}

func mermaidZoomOffset(anchor, offset, extent float32, size, before, after float64) float32 {
	viewport := float64(extent)
	oldCenter := max(0, viewport-size*before) / 2
	newCenter := max(0, viewport-size*after) / 2
	// 先求锚点对应的图表坐标，再把它放回视口中的同一位置。
	point := (float64(anchor) + float64(offset) - oldCenter) / before
	position := point*after + newCenter - float64(anchor)
	return float32(min(max(0, position), max(0, size*after-viewport)))
}
