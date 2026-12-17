package kit

import (
	"cmp"
	"container/list"
	"context"
	_ "embed"
	"log"
	"slices"
	"sync"

	"github.com/caelyreth/untie"
	"github.com/caelyreth/untie/render"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

//go:embed mathfonts/NewCMMath-Book.otf
var mathFont []byte

const (
	mathSourceLimit = 4096
	mathCacheLimit  = 512
	mathDisplayPad  = 4
)

type mathCacheKey struct {
	tex  string
	mode untie.Mode
	size float32
}

type mathCacheEntry struct {
	key mathCacheKey
	res *untie.RenderResult
	ok  bool
	el  *list.Element
}

// MathRenderer 直接基于零 mygo 依赖的 untie 核心引擎排版数学公式并缓存结果。
type MathRenderer struct {
	engine *untie.Renderer
	mu     sync.Mutex
	order  list.List
	items  map[mathCacheKey]*mathCacheEntry
}

// NewMathRenderer 加载内置数学字体并构造共享公式渲染器；初始化失败时记录日志并返回 nil。
func NewMathRenderer() *MathRenderer {
	fonts, err := untie.LoadMathFont(mathFont)
	if err != nil {
		log.Printf("无法加载数学字体：%v", err)
		return nil
	}
	// 首次排版在渲染时完成，限制单个公式的工作量。
	engine, err := untie.NewRenderer(fonts, untie.RendererOptions{
		CacheEntries: mathCacheLimit,
		DefaultStyle: untie.Style{Size: BodySize},
		Limits: untie.Limits{
			MaxSourceBytes: mathSourceLimit, MaxTokens: 2048, MaxExpandedTokens: 4096,
			MaxNodes: 1024, MaxMacroExpansions: 256, MaxTableCells: 128,
			MaxOutputItems: 2048, MaxPathSegments: 16384,
		},
	})
	if err != nil {
		log.Printf("无法初始化公式渲染器：%v", err)
		return nil
	}
	return &MathRenderer{
		engine: engine,
		items:  make(map[mathCacheKey]*mathCacheEntry, mathCacheLimit),
	}
}

// Bind 将行内与块级公式渲染能力挂载到 Markdown 选项。
func (r *MathRenderer) Bind(o *markdown.Options) {
	if r == nil || o == nil {
		return
	}
	o.Extensions |= parser.ExtMath | parser.ExtDollarMath
	o.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		res, ok := r.render(tex, untie.Inline, size)
		if !ok {
			return markdown.InlineObject{}, false
		}
		box := res.Box
		bounds := box.Bounds()
		height, depth := max(0, -bounds.Y), max(0, bounds.Y+bounds.Height)
		return markdown.InlineObject{
			Width:  max(0, bounds.Width),
			Height: height,
			Depth:  depth,
			Draw: func(p *ui.Painter, rect ui.Rect) {
				tr := render.Transform{
					Scale:  1,
					Offset: untie.Point{X: rect.X - bounds.X, Y: rect.Y + height},
				}
				drawUntieBox(p, box, rect, tr)
			},
		}, true
	}
	o.Math = func(tex string) {
		res, ok := r.render(tex, untie.Display, BodySize*1.15)
		if !ok {
			ShowMathSource(o, tex)
			return
		}
		box := res.Box
		bounds := box.Bounds()
		label := cmp.Or(res.Alt.Speech, res.Alt.Text, tex)
		ui.Box().
			Style(s.Width(s.Fill), s.Height(max(1, bounds.Height+2*mathDisplayPad))).
			Role(ui.RoleImage).Label(label).Value(cmp.Or(res.Alt.Text, tex)).
			Draw(func(p *ui.Painter, rect ui.Rect) {
				tr := fitUntieBox(box, rect)
				drawUntieBox(p, box, rect, tr)
			})
	}
}

func (r *MathRenderer) render(
	tex string, mode untie.Mode, size float32,
) (*untie.RenderResult, bool) {
	if r == nil || len(tex) > mathSourceLimit {
		return nil, false
	}
	key := mathCacheKey{tex: tex, mode: mode, size: size}
	r.mu.Lock()
	if ent := r.items[key]; ent != nil {
		r.order.MoveToFront(ent.el)
		res, ok := ent.res, ent.ok
		r.mu.Unlock()
		return res, ok
	}
	r.mu.Unlock()

	res, err := r.engine.Render(context.Background(), tex, untie.RenderRequest{
		Mode:  mode,
		Style: untie.Style{Size: size, GenerateAlt: mode == untie.Display},
	})
	ok := err == nil && res != nil && res.Box != nil && !slices.ContainsFunc(res.Diagnostics,
		func(d untie.Diagnostic) bool { return d.Severity == untie.SeverityError })

	r.mu.Lock()
	if ent := r.items[key]; ent == nil {
		ent = &mathCacheEntry{key: key, res: res, ok: ok}
		ent.el = r.order.PushFront(ent)
		r.items[key] = ent
		for len(r.items) > mathCacheLimit {
			oldest := r.order.Back()
			if oldest == nil {
				break
			}
			evicted := oldest.Value.(*mathCacheEntry)
			r.order.Remove(oldest)
			delete(r.items, evicted.key)
		}
	}
	r.mu.Unlock()
	return res, ok
}

func fitUntieBox(box *untie.Box, viewport ui.Rect) render.Transform {
	tr, err := render.Fit(box, untie.Rect{
		X: viewport.X, Y: viewport.Y, Width: viewport.W, Height: viewport.H,
	}, render.FitOptions{Padding: mathDisplayPad, Align: render.AlignCenter})
	if err == nil && tr.Scale <= 1 {
		return tr
	}
	// 不放大过短的块级公式，按自然比例居中绘制。
	bounds := box.Bounds()
	return render.Transform{
		Scale: 1,
		Offset: untie.Point{
			X: viewport.X + viewport.W/2 - (bounds.X + bounds.Width/2),
			Y: viewport.Y + viewport.H/2 - (bounds.Y + bounds.Height/2),
		},
	}
}

func drawUntieBox(p *ui.Painter, box *untie.Box, clip ui.Rect, tr render.Transform) {
	var path ui.Path
	p.Clip(clip, 0, func() {
		_ = render.Walk(box, func(cmd render.Command) error {
			col := untiePaintColor(p.Theme(), cmd.Paint)
			switch cmd.Kind {
			case render.CommandRule:
				rect := tr.ApplyRect(cmd.Rect)
				p.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: rect.Width, H: rect.Height}, col, 0)
			case render.CommandPath:
				path.Reset()
				at := func(pt untie.Point) untie.Point {
					return tr.Apply(untie.Point{X: cmd.At.X + pt.X*cmd.Em, Y: cmd.At.Y + pt.Y*cmd.Em})
				}
				for _, seg := range cmd.Path.Segments {
					switch seg.Op {
					case untie.SegMoveTo:
						pt := at(seg.Points[0])
						path.MoveTo(pt.X, pt.Y)
					case untie.SegLineTo:
						pt := at(seg.Points[0])
						path.LineTo(pt.X, pt.Y)
					case untie.SegQuadTo:
						c0, pt := at(seg.Points[0]), at(seg.Points[1])
						path.QuadTo(c0.X, c0.Y, pt.X, pt.Y)
					case untie.SegCubeTo:
						c0, c1, pt := at(seg.Points[0]), at(seg.Points[1]), at(seg.Points[2])
						path.CubeTo(c0.X, c0.Y, c1.X, c1.Y, pt.X, pt.Y)
					case untie.SegClose:
						path.Close()
					}
				}
				p.FillPath(&path, col)
			}
			return nil
		})
	})
}

func untiePaintColor(t *ui.Theme, paint untie.Paint) s.Color {
	if paint.HasExplicit {
		return s.RGBA(paint.Explicit.R, paint.Explicit.G, paint.Explicit.B, float32(paint.Explicit.A)/255)
	}
	if t == nil {
		t = ui.LightTheme()
	}
	switch paint.Role {
	case untie.RoleError:
		return t.Danger
	case untie.RolePlaceholder:
		return t.TextMuted
	default:
		return t.Text
	}
}

// ShowMathSource 在公式仍在流式增长或渲染失败时回退展示原始 TeX 文本。
func ShowMathSource(o *markdown.Options, tex string) {
	ui.ScrollView().Style(
		s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.AlignSelf(s.Stretch),
	).Children(func() {
		ui.Text(tex).Style(
			s.Font(func() string {
				if o.Theme != nil {
					return o.Theme.CodeFont
				}
				return MonoFamily
			}),
			s.FontSize(CodeSize),
			s.TextColor(s.Palette.TextMuted),
			s.NoWrap(true),
		).Selectable()
	})
}
