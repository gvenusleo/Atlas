package desktop

import (
	"cmp"
	"math"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/limuui/mermaid"
)

const (
	mermaidZoomStep      = 1.25
	mermaidMaxZoom       = 4
	mermaidToolbarHeight = barButton + space1 + 2
)

type mermaidPreview struct {
	layout   *mermaidLayout
	themeCfg *ui.Signal[themeConfig]
	modeSig  *ui.Signal[int]
	source   *editor.State
	zoomSig  *ui.Signal[float64]
	scroll   *ui.ScrollState
}

func newMermaidPreview(layout *mermaidLayout, themeCfg *ui.Signal[themeConfig]) *mermaidPreview {
	return &mermaidPreview{
		layout:   layout,
		themeCfg: themeCfg,
		modeSig:  ui.NewSignal(0),
		zoomSig:  ui.NewSignal[float64](0),
		scroll:   ui.NewScrollState(),
	}
}

func (a *App) showMermaidPreview() {
	c := ui.Current()
	modalDialogFor("mermaid-preview", a.mermaidPreview, func(p *mermaidPreview, panel ui.Element) {
		label := cmp.Or(p.layout.Scene.Title, "Mermaid 图表")
		dims := func() (width, height float32, view ui.Rect) {
			sz := c.Size().Get()
			margin := min(64, max(40, min(sz.Width, sz.Height)*0.08))
			width, height = sz.Width-2*margin, sz.Height-2*margin
			padding, gap := float32(space4), float32(space3)
			view = ui.Rect{
				W: max(1, width-2*padding),
				H: max(1, height-2*padding-mermaidToolbarHeight-gap),
			}
			return width, height, view
		}
		curView := func() ui.Rect {
			_, _, view := dims()
			return view
		}
		panel.Style(
			s.Width(func() float32 { w, _, _ := dims(); return w }),
			s.Height(func() float32 { _, h, _ := dims(); return h }),
			s.Padding(space4), s.Gap(space3),
		).Label(label).OnShortcut(0, ui.KeyEscape, func() { a.mermaidPreview.Set(nil) })

		zoomIn := func() {
			if p.modeSig.Peek() == 0 {
				v := curView()
				p.zoomBy(v, v.W/2, v.H/2, mermaidZoomStep)
			}
		}
		zoomOut := func() {
			if p.modeSig.Peek() == 0 {
				v := curView()
				p.zoomBy(v, v.W/2, v.H/2, 1/mermaidZoomStep)
			}
		}
		panel.OnShortcut(ui.Cmd, ui.KeyEqual, zoomIn).
			OnShortcut(ui.Cmd|ui.Shift, ui.KeyEqual, zoomIn).
			OnShortcut(ui.Cmd, ui.KeyMinus, zoomOut).
			OnShortcut(ui.Cmd, ui.Key0, func() {
				if p.modeSig.Peek() == 0 {
					p.fitWindow()
				}
			})

		p.showToolbar(curView, func() { a.mermaidPreview.Set(nil) })
		ui.Show(func() bool { return p.modeSig.Get() == 0 }, func() {
			p.showCanvas(curView)
		})
		ui.Show(func() bool { return p.modeSig.Get() != 0 }, func() {
			p.showSource()
		})
	})
}

func (p *mermaidPreview) showToolbar(curView func() ui.Rect, onClose func()) {
	c := ui.Current()
	labels := [...]string{"预览", "源码"}
	copied := ui.NewSignal(false)
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	ui.Row().Key("diagram-toolbar").Style(
		s.Height(mermaidToolbarHeight), s.Align(s.Center), s.Gap(space2), s.NoShrink(true),
	).Children(func() {
		segmented("diagram-mode", "图表显示方式", p.modeSig, len(labels), 0, nil,
			func(i int) {
				ui.Text(labels[i]).Style(s.FontSize(uiSize))
			},
			func(i int) string { return labels[i] })
		ui.Spacer()
		ui.Show(func() bool { return p.modeSig.Get() == 0 }, func() {
			p.showZoomButtons(curView)
		})
		glyph := func() *ui.SVG {
			if copied.Get() {
				return checkIcon
			}
			return copyIcon
		}
		tip := func() string {
			if copied.Get() {
				return "已复制"
			}
			return "复制源码"
		}
		iconButton(glyph, tip, barButton, func() {
			mygo.Clipboard.WriteText(p.layout.Source)
			copied.Set(true)
			if cancel != nil {
				cancel()
			}
			cancel = c.After(copiedFor, func() { copied.Set(false) })
		}).Key("copy-diagram-source")
		iconButton(closeIcon, "关闭", barButton, onClose).Key("close-diagram-preview")
	})
}

func (p *mermaidPreview) showZoomButtons(curView func() ui.Rect) {
	ui.Row().Key("zoom-controls").Style(
		s.Gap(space1/2), s.Padding(space1/2),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Radius(radiusSM), s.NoShrink(true),
	).Children(func() {
		uiIconButton(plusIcon, "放大 (⌘+)", barButton, false, func() bool {
			return p.scale(curView()) >= mermaidMaxZoom
		}, func() {
			v := curView()
			p.zoomBy(v, v.W/2, v.H/2, mermaidZoomStep)
		})
		uiIconButton(minusIcon, "缩小 (⌘-)", barButton, false, func() bool {
			v := curView()
			return p.scale(v) <= p.minScale(v)
		}, func() {
			v := curView()
			p.zoomBy(v, v.W/2, v.H/2, 1/mermaidZoomStep)
		})
		uiIconButton(rotateCCWIcon, "还原 (⌘0)", barButton, false, func() bool {
			return p.zoomSig.Get() == 0
		}, p.fitWindow)
	})
}

func (p *mermaidPreview) showSource() {
	if p.source == nil {
		p.source = readOnlyCode(p.layout.Source, mermaid.Language, "Mermaid 源码")
		p.source.FitContent = false
	}
	sc := schemeByID(defaultScheme)
	if p.themeCfg != nil {
		sc = schemeByID(p.themeCfg.Peek().Palette)
	}
	p.source.Theme, p.source.Font = codeTheme(sc), codeFont
	ui.Column().Key("diagram-source-panel").Style(
		s.Grow(1), s.MinHeight(0), s.Padding(space3),
		s.Background(tokenSurfaceCode), s.Radius(radiusMD),
	).Children(func() {
		editor.View(p.source).Key("diagram-source").Style(s.Grow(1), s.MinHeight(0))
	})
}

func (p *mermaidPreview) showCanvas(curView func() ui.Rect) {
	sc := p.layout.Scene
	grabbing := ui.NewSignal(false)
	var dragging bool
	var lastX, lastY float32

	scroll := ui.ScrollView().Key("diagram-canvas").Style(
		s.Overflow(s.ScrollBoth),
		s.Width(func() float32 { return curView().W }),
		s.Height(func() float32 { return curView().H }),
		s.NoShrink(true),
	).Direction(ui.LeftToRight).TrackScroll(p.scroll).
		OnPinch(func(ev ui.Pinch) {
			if ev.Scale > 0 && ev.Scale != 1 {
				p.zoomBy(curView(), ev.X, ev.Y, float64(ev.Scale))
			}
		}).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if ev.Mods&ui.Cmd != 0 && ev.DY != 0 {
				if !ev.Momentum {
					p.zoomBy(curView(), ev.X, ev.Y, math.Pow(mermaidZoomStep, -float64(ev.DY)/72))
				}
				return true
			}
			return false
		})

	scroll.Children(func() {
		canvasSize := func() (float32, float32) {
			v := curView()
			scale := p.scale(v)
			return max(float32(sc.Width*scale), v.W), max(float32(sc.Height*scale), v.H)
		}
		box := ui.Box().Style(
			s.Width(func() float32 { w, _ := canvasSize(); return w }),
			s.Height(func() float32 { _, h := canvasSize(); return h }),
			s.NoShrink(true),
			s.Cursor(func() s.CursorShape {
				if grabbing.Get() {
					return s.CursorGrabbing
				}
				return s.CursorGrab
			}),
		).DragAxis(s.Horizontal, s.Vertical).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				dragging, lastX, lastY = true, ev.Window.X, ev.Window.Y
				grabbing.Set(true)
			case ui.PointerMove:
				if !dragging {
					return
				}
				dx, dy := ev.Window.X-lastX, ev.Window.Y-lastY
				lastX, lastY = ev.Window.X, ev.Window.Y
				v := curView()
				cw, ch := canvasSize()
				nx := min(max(0, p.scroll.X()-dx), max(0, cw-v.W))
				ny := min(max(0, p.scroll.Y()-dy), max(0, ch-v.H))
				p.scroll.ScrollTo(nx, ny)
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
				grabbing.Set(false)
			}
		})
		kit.DrawMermaid(box, p.layout, p.themeCfg, func(r ui.Rect) (float32, float32, float64) {
			scale := p.scalePeek(curView())
			w, h := float32(sc.Width*scale), float32(sc.Height*scale)
			return r.X + max(0, r.W-w)/2, r.Y + max(0, r.H-h)/2, scale
		})
		ui.Effect(func() {
			p.zoomSig.Get()
			curView()
			box.Repaint()
		})
	})
}

func (p *mermaidPreview) scale(view ui.Rect) float64 {
	if z := p.zoomSig.Get(); z != 0 {
		return max(z, p.minScale(view))
	}
	return kit.FitMermaid(view, p.layout)
}

func (p *mermaidPreview) scalePeek(view ui.Rect) float64 {
	if z := p.zoomSig.Peek(); z != 0 {
		return max(z, p.minScale(view))
	}
	return kit.FitMermaid(view, p.layout)
}

func (p *mermaidPreview) minScale(view ui.Rect) float64 {
	return min(0.25, kit.FitMermaid(view, p.layout))
}

func (p *mermaidPreview) fitWindow() {
	p.zoomSig.Set(0)
	p.scroll.ScrollTo(0, 0)
}

func (p *mermaidPreview) zoomBy(view ui.Rect, x, y float32, factor float64) {
	before := p.scalePeek(view)
	after := min(mermaidMaxZoom, max(p.minScale(view), before*factor))
	if after == before {
		return
	}
	sc := p.layout.Scene
	p.zoomSig.Set(after)
	nx := mermaidZoomOffset(x, p.scroll.X(), view.W, sc.Width, before, after)
	ny := mermaidZoomOffset(y, p.scroll.Y(), view.H, sc.Height, before, after)
	p.scroll.ScrollTo(nx, ny)
}

func mermaidZoomOffset(anchor, offset, extent float32, size, before, after float64) float32 {
	viewport := float64(extent)
	oldCenter := max(0, viewport-size*before) / 2
	newCenter := max(0, viewport-size*after) / 2
	point := (float64(anchor) + float64(offset) - oldCenter) / before
	position := point*after + newCenter - float64(anchor)
	return float32(min(max(0, position), max(0, size*after-viewport)))
}
