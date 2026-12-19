package kit

import (
	"cmp"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/firede/limu/style"

	"github.com/gvenusleo/atlas/internal/limuui"
	"github.com/gvenusleo/atlas/internal/limuui/mermaid"
)

const (
	mermaidMaxHeight = 320
	mermaidCopiedFor = 1500 * time.Millisecond
)

var (
	diagramQuietBtnStyle = s.Of(
		s.Radius(RadiusSM), s.Justify(s.Center), s.Align(s.Center),
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
	diagramActionStyle = s.Of(
		s.Width(ControlHeightSM), s.Height(ControlHeightSM),
		s.Opacity(0),
		s.GroupHover(s.Opacity(1)),
		s.GroupFocusWithin(s.Opacity(1)),
	)
	diagramTouchActionStyle = s.Of(
		s.Width(ControlHeightMD+Space1), s.Height(ControlHeightMD+Space1),
		s.Background(TokenSurfaceElevated),
		s.BorderWidth(1), s.BorderColor(TokenBorderSubtle),
	)
)

// UseCodeBlocks 将 mermaid 代码块渲染器绑定到 Markdown 选项。
func (m *MermaidRenderer) UseCodeBlocks(
	o *markdown.Options, layouts *MermaidLayouts, scroll *ui.ScrollState, scrollEl *ui.Element,
) {
	o.Code = map[string]func(*markdown.CodeBlockView){
		"mermaid": func(b *markdown.CodeBlockView) {
			m.showCodeBlock(b, layouts, scroll, scrollEl)
		},
	}
}

func (m *MermaidRenderer) showCodeBlock(
	b *markdown.CodeBlockView, layouts *MermaidLayouts,
	scroll *ui.ScrollState, scrollEl *ui.Element,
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
		code := MonoFamily
		if m.ThemeCfg != nil {
			code = cmp.Or(m.ThemeCfg.Get().CodeFont, MonoFamily)
		}
		return mermaidFontKey{uiFont: t.Font, codeFont: code, fontSize: t.FontSize}
	})
	box := ui.Column().Key("mermaid").Style(s.AlignSelf(s.Stretch), s.MinWidth(0))
	box.Children(func() {
		ui.Dynamic(func() {
			var job *MermaidLayout
			if b.Open() {
				// 仅在代码块闭合后再读取 b.Code()，避免流式输出期间每帧重建整个 DefaultCodeBlock。
				delete(*layouts, line)
			} else {
				fk := fontKey.Get()
				job = m.layoutDiagram(
					layouts, line, b.Code(), fk.uiFont, fk.codeFont, float64(fk.fontSize),
				)
				if job == nil && m.QueueRev != nil {
					m.QueueRev.Get()
				}
			}
			if job != nil && job.rev != nil {
				job.rev.Get()
			}
			if job != nil && job.Scene != nil {
				if scroll != nil && scrollEl != nil && !job.shown {
					compensateMermaidScroll(c, box, scroll, *scrollEl, job)
				}
				m.showInlineDiagram(job)
				return
			}
			if job != nil && job.Err != "" {
				showMermaidErrorBanner(job.Err)
			}
			markdown.DefaultCodeBlock(b)
		})
	})
}

func showMermaidErrorBanner(errText string) {
	ui.Row().Key("mermaid-err").Style(
		s.Align(s.Center), s.Gap(Space2), s.Padding(Space1, Space2),
		s.Margin(0, 0, Space1, 0), s.Radius(RadiusSM),
		s.Background(BannerBg(s.Palette.Warning)),
		s.BorderWidth(1), s.BorderColor(s.Palette.Warning),
	).Children(func() {
		ui.Text("图表渲染失败，已回退为源码："+errText).Style(
			s.FontSize(CaptionSize), s.TextColor(s.Palette.Text), s.SingleLine(true),
		)
	})
}

// ReadOnlyMermaidSource 构造只读高亮 Mermaid 源码编辑器状态，避免上层直接依赖 limuui/mermaid。
func ReadOnlyMermaidSource(source string, font editor.Font) *editor.State {
	st := ReadOnlyCode(source, mermaid.Language, font, "Mermaid 源码")
	st.FitContent = false
	return st
}

// compensateMermaidScroll 在视口上方的 Mermaid 源码被图表替换后补偿滚动位置，防止正文跳动。
func compensateMermaidScroll(
	c *ui.Context, box ui.Element, scroll *ui.ScrollState, scrollEl ui.Element, job *MermaidLayout,
) {
	job.shown = true
	old := box.LayoutBounds()
	viewport := scrollEl.LayoutBounds()
	if old.H <= 0 || viewport.H <= 0 || old.Y >= viewport.Y {
		return
	}
	sc := job.Scene
	ratio := float32(sc.Width / sc.Height)
	winH := c.Size().Peek().Height
	maxW := min(float32(sc.Width), min(mermaidMaxHeight, winH*0.45)*ratio)
	height := max(ControlHeightSM, min(old.W, maxW)/ratio)
	above := viewport.Y - old.Y
	if above >= old.H || above > height {
		c.Post(func() {
			if y := scroll.Y(); y > 0 {
				scroll.ScrollTo(scroll.X(), max(0, y+height-min(above, old.H)))
			}
		})
	}
}

func (m *MermaidRenderer) showInlineDiagram(job *MermaidLayout) {
	c := ui.Current()
	sc := job.Scene
	ratio := float32(sc.Width / sc.Height)
	maxWidth := func() float32 {
		winH := c.Size().Get().Height
		maxH := min(mermaidMaxHeight, winH*0.45)
		return min(float32(sc.Width), maxH*ratio)
	}
	m.showDiagram(job, maxWidth, ratio)
}

func (m *MermaidRenderer) showDiagram(
	job *MermaidLayout, maxWidth func() float32, ratio float32,
) {
	ui.Column().Key("inline-diagram").Group().Style(
		s.AlignSelf(s.Stretch), s.Align(s.Center),
		s.Justify(s.Center), s.MinHeight(ControlHeightSM),
	).Children(func() {
		box := ui.Box().Key("diagram").Style(
			s.Width(maxWidth), s.MaxWidth(s.Percent(100)), s.AspectRatio(ratio),
		)
		DrawMermaid(box, job, m.ThemeCfg, func(r ui.Rect) (float32, float32, float64) {
			return r.X, r.Y, FitMermaid(r, job)
		})
		if m.TouchMode && m.OnExpand != nil {
			box.OnClick(func() { m.OnExpand(job) })
		}
		gap := float32(2)
		if m.TouchMode {
			gap = Space1
		}
		ui.Row().Key(job).Style(
			s.Gap(gap), s.Position(s.Absolute), s.Top(0), s.Right(0),
		).Children(func() {
			m.showDiagramActions(job)
		})
	})
}

func (m *MermaidRenderer) showDiagramActions(job *MermaidLayout) {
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
			return CheckIcon
		}
		return CopyIcon
	}
	copyTip := func() string {
		if copied.Get() {
			return "已复制"
		}
		return "复制源码"
	}
	actionStyle := diagramActionStyle
	iconSize := float32(IconSM)
	if m.TouchMode {
		actionStyle = diagramTouchActionStyle
		iconSize = IconMD
	}
	ui.ButtonBase().OnClick(func() {
		mygo.Clipboard.WriteText(job.Source)
		copied.Set(true)
		if cancel != nil {
			cancel()
		}
		cancel = c.After(mermaidCopiedFor, func() { copied.Set(false) })
	}).Label("复制源码").Style(diagramQuietBtnStyle, actionStyle).Tooltip(copyTip).
		Children(func() {
			ui.Icon(copyGlyph).Style(s.FontSize(iconSize), s.TextColor(s.Palette.TextMuted))
		})

	if m.OnExpand != nil {
		ui.ButtonBase().OnClick(func() { m.OnExpand(job) }).Label("展开图表").
			Style(diagramQuietBtnStyle, actionStyle).Tooltip("展开图表").
			Children(func() {
				ui.Icon(ExpandIcon).Style(s.FontSize(iconSize), s.TextColor(s.Palette.TextMuted))
			})
	}
}

// FitMermaid 计算将 Mermaid 场景完整缩放进矩形 r 所需的比例（不超过 1）。
func FitMermaid(r ui.Rect, job *MermaidLayout) float64 {
	sc := job.Scene
	return min(1, float64(r.W)/sc.Width, float64(r.H)/sc.Height)
}

// DrawMermaid 在 el 上绘制 Mermaid 场景并监听主题变化触发重绘。
func DrawMermaid(
	el ui.Element, job *MermaidLayout, themeCfg *ui.Signal[ThemeConfig],
	place func(ui.Rect) (x, y float32, scale float64),
) {
	sc := job.Scene
	el.Role(ui.RoleImage).Label(cmp.Or(sc.Title, "Mermaid 图表")).Description(sc.Desc).
		Draw(func(p *ui.Painter, r ui.Rect) {
			x, y, scale := place(r)
			if scale > 0 {
				var pal Scheme
				if themeCfg != nil {
					pal = SchemeByID(themeCfg.Peek().Palette)
				} else {
					pal = SchemeByID(DefaultScheme)
				}
				opts := limuui.Options{
					Look:  MermaidLook(p.Theme(), pal),
					Fonts: job.Fonts,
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

// MermaidLook 根据当前主题与配色构造 limu 图表调色板。
func MermaidLook(t *ui.Theme, sc Scheme) style.Look {
	tokens := SchemeTokens(sc, t.Dark)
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
