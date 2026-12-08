package gui

import (
	"cmp"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/firede/limu/limumygo/mermaid"
)

const (
	mermaidZoomStep      = 1.25
	mermaidMaxZoom       = 4
	mermaidToolbarHeight = barButton + space1 + 2
)

type mermaidPreview struct {
	layout   *mermaidLayout
	mode     int
	source   *editor.State
	zoom     float64
	scroll   ui.ScrollState
	copiedAt time.Time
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
	padding, gap := float32(space4), float32(space3)
	view := ui.Rect{
		W: max(1, width-2*padding), H: max(1, height-2*padding-mermaidToolbarHeight-gap),
	}
	open := true
	modal := showModal(c, "mermaid-preview", &open, func() {
		p.showToolbar(c, t, view, func() { m.preview = nil })
		if p.mode == 0 {
			p.showCanvas(c, t, view)
		} else {
			p.showSource(c, t)
		}
	}).Size(width, height).Padding(padding).Gap(gap).Label(label).
		OnShortcut(0, ui.KeyEscape, func() { m.preview = nil })
	if p.mode == 0 {
		zoomIn := func() { p.zoomBy(view, view.W/2, view.H/2, mermaidZoomStep) }
		zoomOut := func() { p.zoomBy(view, view.W/2, view.H/2, 1/mermaidZoomStep) }
		modal.OnShortcut(ui.Cmd, ui.KeyEqual, zoomIn).
			OnShortcut(ui.Cmd|ui.Shift, ui.KeyEqual, zoomIn).
			OnShortcut(ui.Cmd, ui.KeyMinus, zoomOut).
			OnShortcut(ui.Cmd, ui.Key0, p.fitWindow)
	}
	if !open {
		m.preview = nil
	}
}

func (p *mermaidPreview) showToolbar(
	c *ui.Context, t *ui.Theme, view ui.Rect, onClose func(),
) {
	labels := [...]string{"预览", "源码"}
	ui.Row(c.Key("diagram-toolbar")).Height(mermaidToolbarHeight).AlignItems(ui.Center).
		Gap(space2).Shrink(0).Children(func() {
		segmented(c, t, "diagram-mode", "图表显示方式", &p.mode, len(labels), 0, nil,
			func(i int, color ui.Color) {
				ui.Text(c, labels[i]).FontSize(uiSize).TextColor(color)
			},
			func(i int) string { return labels[i] })
		ui.Spacer(c)
		if p.mode == 0 {
			p.showZoomButtons(c, t, view)
		}
		glyph, tip := copyIcon, "复制源码"
		if left := copiedFor - time.Since(p.copiedAt); left > 0 {
			glyph, tip = checkIcon, "已复制"
			c.After(left)
		}
		iconButton(c.Key("copy-source"), t, glyph, tip, barButton, func() {
			mygo.Clipboard.WriteText(p.layout.source)
			p.copiedAt = time.Now()
		})
		iconButton(c.Key("close-preview"), t, closeIcon, "关闭", barButton, onClose)
	})
}

func (p *mermaidPreview) showZoomButtons(c *ui.Context, t *ui.Theme, view ui.Rect) {
	scale := p.scale(view)
	centerX, centerY := view.W/2, view.H/2
	ui.Row(c.Key("zoom-controls")).Gap(space1/2).Padding(space1/2).
		Border(1, borderDefault(t)).Radius(radiusSM).Shrink(0).Children(func() {
		uiIconButton(c.Key("zoom-in"), t, plusIcon, "放大 (⌘+)", barButton,
			false, scale >= mermaidMaxZoom, func() {
				p.zoomBy(view, centerX, centerY, mermaidZoomStep)
			})
		uiIconButton(c.Key("zoom-out"), t, minusIcon, "缩小 (⌘-)", barButton,
			false, scale <= p.minScale(view), func() {
				p.zoomBy(view, centerX, centerY, 1/mermaidZoomStep)
			})
		uiIconButton(c.Key("reset-zoom"), t, rotateCCWIcon, "还原 (⌘0)", barButton,
			false, p.zoom == 0, p.fitWindow)
	})
}

func (p *mermaidPreview) showSource(c *ui.Context, t *ui.Theme) {
	if p.source == nil {
		p.source = readOnlyCode(p.layout.source, mermaid.Language, "Mermaid 源码")
		p.source.FitContent = false
	}
	p.source.Theme, p.source.Font = codeTheme(t), codeFont
	ui.Column(c.Key("diagram-source-panel")).Grow(1).MinHeight(0).Padding(space3).
		Background(surfaceCode(t)).Radius(radiusMD).Children(func() {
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
		canvasW, canvasH := max(w, view.W), max(h, view.H)
		box := ui.Box(c).Size(canvasW, canvasH).Shrink(0).Cursor(ui.CursorGrab)
		if box.Dragging() {
			box.Cursor(ui.CursorGrabbing)
		}
		if dx, dy, ok := box.Dragged(); ok {
			p.scroll.X = min(max(0, p.scroll.X-dx), max(0, canvasW-view.W))
			p.scroll.Y = min(max(0, p.scroll.Y-dy), max(0, canvasH-view.H))
		}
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
	point := (float64(anchor) + float64(offset) - oldCenter) / before
	position := point*after + newCenter - float64(anchor)
	return float32(min(max(0, position), max(0, size*after-viewport)))
}
