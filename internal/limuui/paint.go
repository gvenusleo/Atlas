// Ported from github.com/firede/limu/limumygo (MIT License, Copyright (c) 2026 Firede)
// and Pele (MIT License, Copyright (c) 2026 kepano), adapted to MyGo 1.0 Painter/style APIs.
package limuui

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/firede/limu/scene"
	"github.com/firede/limu/style"
	"github.com/firede/limu/text"
)

// Options 配置场景绘制样式、字体和缩放倍率。
type Options struct {
	Look  style.Look
	Fonts *Fonts
	Scale float64
}

func (o *Options) scale() float64 {
	if o == nil || !(o.Scale > 0) {
		return 1
	}
	return o.Scale
}

// Painter 将 limu 场景坐标映射为 DIP 并绘制到 MyGo 1.0 的 ui.Painter。
type Painter struct {
	*ui.Painter
	o     *Options
	fonts *Fonts
	x, y  float64
	k     float64
}

// Paint 将场景左上角置于 (x, y) 处按条目顺序绘制。
func Paint(p *ui.Painter, sc *scene.Scene, x, y float32, o *Options) {
	if o == nil {
		o = &Options{}
	}
	pp := &Painter{Painter: p, o: o, fonts: o.Fonts, x: float64(x), y: float64(y), k: o.scale()}
	if pp.fonts == nil {
		pp.fonts = DefaultFonts
	}
	for i := range sc.Items {
		it := &sc.Items[i]
		if !o.Look.Draws(string(it.Role)) {
			continue
		}
		st := o.Look.Resolve(string(it.Role), it.Style, it.Author)
		pp.Item(it, st)
	}
}

func (p *Painter) Point(pt scene.Point) (x, y float32) {
	return float32(p.x + pt.X*p.k), float32(p.y + pt.Y*p.k)
}

func (p *Painter) Rect(r scene.Rect) ui.Rect {
	x, y := p.Point(scene.Point{X: r.X, Y: r.Y})
	return ui.Rect{X: x, Y: y, W: p.Len(r.W), H: p.Len(r.H)}
}

func (p *Painter) Len(v float64) float32 { return float32(v * p.k) }

func (p *Painter) Path(sp *scene.Path) *ui.Path {
	var out ui.Path
	sp.Each(func(op scene.Op, a []float64) {
		pt := func(i int) (float32, float32) { return p.Point(scene.Point{X: a[i], Y: a[i+1]}) }
		switch op {
		case scene.MoveTo:
			out.MoveTo(pt(0))
		case scene.LineTo:
			out.LineTo(pt(0))
		case scene.QuadTo:
			cx, cy := pt(0)
			x, y := pt(2)
			out.QuadTo(cx, cy, x, y)
		case scene.CubeTo:
			c1x, c1y := pt(0)
			c2x, c2y := pt(2)
			x, y := pt(4)
			out.CubeTo(c1x, c1y, c2x, c2y, x, y)
		case scene.Close:
			out.Close()
		}
	})
	return &out
}

// Color 将 limu 颜色与不透明度转换为带有效标志的 style.Color。
func Color(c style.Color, opacity float64) s.Color {
	a := float64(c.A)
	if opacity < 1 {
		a = math.Round(a * max(opacity, 0))
	}
	if a <= 0 {
		return s.Color{}
	}
	return s.RGBA(c.R, c.G, c.B, float32(a)/255)
}

func (p *Painter) Item(it *scene.Item, st style.Resolved) {
	p.Parts(it, st)
	p.Ends(it, st)
	p.Label(it, st)
}

func (p *Painter) Parts(it *scene.Item, st style.Resolved) {
	for _, part := range it.Parts {
		fill, stroke := Color(st.Fill, st.Opacity), Color(st.Stroke, st.Opacity)
		switch part.Paint {
		case scene.StrokeOnly:
			fill = s.Color{}
		case scene.FillOnly:
			stroke = s.Color{}
		case scene.Solid:
			fill = Color(st.Line, st.Opacity)
		case scene.Hollow:
			fill = Color(st.Hollow, st.Opacity)
		case scene.Shade:
			stroke = s.Color{}
			fill = Color(shade(st.Shade, !p.o.Look.ThemeOnly && it.Author.Fill.Set()), st.Opacity)
		case scene.Dot:
			stroke = s.Color{}
			fill = Color(st.Marker, st.Opacity)
		}
		if part.Path == nil {
			radius := 0.0
			if part.Rounded {
				radius = max(st.Radius, 0)
			}
			p.box(part.Box, radius, fill, stroke, st)
			continue
		}
		if fill.A > 0 {
			p.fill(part.Path, fill)
		}
		if stroke.A > 0 {
			p.stroke(part.Path, stroke, penOf(st, st.Dash))
		}
	}
}

func shade(bg style.Color, author bool) style.Color {
	if author {
		bg.A = uint8(float64(bg.A)*0.6 + 0.5)
	}
	return bg
}

func (p *Painter) box(b scene.Rect, radius float64, fill, stroke s.Color, st style.Resolved) {
	if b.W < 0 || b.H < 0 {
		return
	}
	radius = min(radius, b.W/2, b.H/2)
	if fill.A > 0 {
		p.Fill(p.Rect(b), fill, p.Len(radius))
	}
	if stroke.A == 0 || !(st.StrokeWidth > 0) {
		return
	}
	if len(st.Dash) > 0 || radius == 0 && st.Join == style.JoinBevel {
		p.stroke(new(scene.Path).RoundRect(b, radius), stroke, penOf(st, st.Dash))
		return
	}
	w := st.StrokeWidth
	r := 0.0
	if radius > 0 {
		r = radius + w/2
	} else if st.Join == style.JoinRound {
		r = w / 2
	}
	// MyGo 1.0 Painter.Border 签名依次为 (rect, color, width, radius)，与旧 Stroke 末尾两参相反。
	p.Border(p.Rect(scene.Rect{X: b.X - w/2, Y: b.Y - w/2, W: b.W + w, H: b.H + w}),
		stroke, p.Len(w), p.Len(r))
}

func (p *Painter) Ends(it *scene.Item, st style.Resolved) {
	c, line := Color(st.Marker, st.Opacity), Color(st.Stroke, st.Opacity)
	if c.A == 0 && line.A == 0 {
		return
	}
	for _, m := range it.Ends {
		pn := penOf(st, nil)
		if j := m.Type.Join(); j.Set() {
			pn.join = j
		}
		for _, part := range m.Outline() {
			path := part.Path
			if path == nil {
				path = new(scene.Path).RoundRect(part.Box, 0)
			}
			switch part.Paint {
			case scene.FillOnly, scene.Solid:
				p.fill(path, c)
			case scene.FillAndStroke:
				p.fill(path, c)
				p.stroke(path, line, pn)
			case scene.StrokeOnly:
				p.stroke(path, line, pn)
			case scene.Hollow:
				p.fill(path, Color(st.Hollow, st.Opacity))
				p.stroke(path, line, pn)
			}
		}
	}
}

const piece = 256

func (p *Painter) tolerance() float64 { return 0.25 / (p.k * float64(p.Scale())) }

func (p *Painter) across(b scene.Rect, w float32) float32 {
	return (max(p.Len(b.W), p.Len(b.H)) + w + 2) * p.Scale()
}

func (p *Painter) fill(sp *scene.Path, c s.Color) { p.FillPath(p.Path(sp), c) }

func (p *Painter) stroke(sp *scene.Path, c s.Color, pn pen) {
	if c.A == 0 || !(pn.width > 0) {
		return
	}
	w := p.Len(pn.width)
	dash := p.dashes(pn)
	if c.A < 255 || p.across(sp.Bounds(), w) <= piece {
		p.StrokePath(p.with(p.Path(sp), pn, dash, 0), w, c)
		return
	}
	p.strokeLines(sp.Flatten(p.tolerance()), c, pn, dash)
}

func overlaps(a, b ui.Rect) bool {
	return a.X < b.X+b.W && a.Y < b.Y+b.H && a.X+a.W > b.X && a.Y+a.H > b.Y
}

func (p *Painter) Label(it *scene.Item, st style.Resolved) {
	l := it.Label
	if l == nil || l.Empty() {
		return
	}
	c := Color(st.Text, st.Opacity)
	if c.A == 0 {
		return
	}
	halo := Color(st.Halo, st.Opacity)
	type labelRun struct {
		glyphs     []ui.Glyph
		x, y       float32
		width      float32
		size       float32
		underlined bool
	}
	var runs []labelRun
	shape := func(sp text.Span, size float32) labelRun {
		var dy float32
		if sp.Face&(text.Sub|text.Sup) != 0 {
			dy = size / 5
			if sp.Face&text.Sup != 0 {
				dy = -size / 3
			}
			size /= 1.2
		}
		glyphs, w := p.fonts.Shape(sp.Text, size, sp.Face)
		return labelRun{glyphs: glyphs, y: dy, width: w, size: size, underlined: sp.Face&text.Underline != 0}
	}
	draw := func() {
		cx, cy := it.At.X, it.At.Y
		shift := l.Size * 0.35
		top := cy - l.Height/2
		size := p.Len(l.Size)
		for _, line := range l.Lines {
			mid := top + l.LineHeight/2
			y := mid + shift
			runs = runs[:0]
			ax, gy := p.Point(scene.Point{X: cx, Y: y})
			var width float32
			for _, sp := range line {
				if sp.Text != "" {
					r := shape(sp, size)
					r.x, r.y = width, gy+r.y
					runs = append(runs, r)
					width += r.width
				}
			}
			switch it.Align {
			case scene.Start:
			case scene.End:
				ax -= width
			default:
				ax -= width / 2
			}
			for k := range runs {
				runs[k].x += ax
			}
			underline := func(r labelRun, grow float32, col s.Color) {
				x0, y0 := r.x-grow, r.y+r.size/10-grow
				x1, y1 := r.x+r.width+grow, y0+max(1, r.size/15)+2*grow
				p.FillPath(new(ui.Path).MoveTo(x0, y0).LineTo(x1, y0).LineTo(x1, y1).LineTo(x0, y1).Close(), col)
			}
			if halo.A > 0 && st.HaloWidth > 0 {
				for _, r := range runs {
					p.halo(r.glyphs, r.x, r.y, p.Len(st.HaloWidth/2), halo)
					if r.underlined {
						underline(r, p.Len(st.HaloWidth/2), halo)
					}
				}
			}
			for _, r := range runs {
				p.Glyphs(r.glyphs, r.x, r.y, c)
				if r.underlined {
					underline(r, 0, c)
				}
			}
			top += l.LineHeight
		}
	}
	if it.Rotate != 0 {
		cx, cy := p.Point(it.At)
		p.Transform(ui.Rotation(float32(it.Rotate)).Around(cx, cy), draw)
		return
	}
	draw()
}

func (p *Painter) halo(glyphs []ui.Glyph, x, y, r float32, c s.Color) {
	for i := range 16 {
		a := float64(i) * math.Pi / 8
		p.Glyphs(glyphs, x+r*float32(math.Cos(a)), y+r*float32(math.Sin(a)), c)
	}
}
