package kit

import (
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 跨端共用基础控件的尺寸约定。
const (
	PaletteSwatchOuter = 14
	PaletteSwatchInner = 8
	// CheckerCell 是亮暗图片预览棋盘格的默认单格边长。
	CheckerCell float32 = 8
	// SegmentedFill 传入 Segmented 的 width 参数，表示各分段等宽撑满容器宽度。
	SegmentedFill float32 = -1
)

var (
	SegmentedTrackStyle = s.Of(
		s.Gap(2), s.Padding(2), s.Radius(RadiusSM),
		s.Background(TokenFillSubtle),
		s.BorderWidth(1), s.BorderColor(TokenBorderSubtle),
	)
	SegmentedItemBaseStyle = s.Of(
		s.Align(s.Center), s.Justify(s.Center), s.Gap(Space1),
		s.Radius(RadiusXS), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(TokenFillHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(TokenFillPressed), s.TextColor(s.Palette.Text)),
		s.Disabled(s.Opacity(DisabledAlpha)),
		s.Checked(
			s.Background(TokenSegmentedThumb), SegmentedShadowAttr, s.TextColor(s.Palette.Text),
		),
	)
	jumpLatestBaseStyle = s.Of(
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		PopoverShadowAttr,
	)
)

// PaletteRingSwatch 画同心圆形色标：外圈为画布底色，内圆为强调色。
func PaletteRingSwatch(sc Scheme) {
	ui.Row().Style(
		s.Width(PaletteSwatchOuter), s.Height(PaletteSwatchOuter), s.NoShrink(true),
		s.Radius(PaletteSwatchOuter/2), s.Justify(s.Center), s.Align(s.Center),
		s.Background(s.LightDark(sc.Light.Canvas, sc.Dark.Canvas)),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	).Children(func() {
		ui.Box().Style(
			s.Width(PaletteSwatchInner), s.Height(PaletteSwatchInner),
			s.Radius(PaletteSwatchInner/2),
			s.Background(s.LightDark(sc.Light.Accent, sc.Dark.Accent)),
		)
	})
}

// Segmented 渲染跨端共享的安静分段控件（原生 ui.SegmentedBase）：
// width > 0 定宽，width == SegmentedFill 等宽撑满，width == 0 按内容撑开。
func Segmented(
	key, label string, selected *ui.Signal[int], n int, width, height float32,
	onChange func(), content func(i int), name func(i int) string,
) {
	SegmentedDisabled(key, label, selected, n, width, height, nil, onChange, content, name)
}

// SegmentedDisabled 渲染支持按项禁用态绑定的跨端共享安静分段控件。
func SegmentedDisabled(
	key, label string, selected *ui.Signal[int], n int, width, height float32,
	disabled func(i int) bool, onChange func(), content func(i int), name func(i int) string,
) {
	seg := ui.SegmentedBase(selected)
	seg.Group.Key(key).Style(SegmentedTrackStyle).Label(label)
	if width == SegmentedFill {
		seg.Group.Style(s.Width(s.Fill))
	}
	if onChange != nil {
		seg.Group.OnChange(onChange)
	}
	seg.Group.Children(func() {
		for i := range n {
			item := seg.Segment().Style(SegmentedItemBaseStyle).Label(name(i))
			if disabled != nil {
				item.Disabled(func() bool { return disabled(i) })
			}
			switch {
			case width > 0:
				item.Style(s.Width(width), s.Height(height)).Tooltip(name(i))
			case width == SegmentedFill:
				item.Style(
					s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
					s.Height(height),
				)
			default:
				item.Style(s.Height(height), s.Padding(0, Space3))
			}
			item.Children(func() { content(i) })
		}
	})
}

// BindHorizontalFadeMask 在横向可滚动容器左右超出可视范围时施加渐隐遮罩，
// 供桌面端文件/终端标签条与移动端底栏环境条共享。
func BindHorizontalFadeMask(el ui.Element, scroll *ui.ScrollState, fade float32) {
	ui.Effect(func() {
		w := el.Size().Get().Width
		sx, maxX := scroll.X(), scroll.MaxX()
		start, end := sx > 0.5, sx < maxX-0.5
		if w <= 0 || (!start && !end) {
			el.Mask()
			return
		}
		f := min(fade/w, 0.5)
		stop := func(at float32, fades bool) ui.GradientStop {
			if fades {
				return ui.GradientStop{Color: s.Transparent, At: at}
			}
			return ui.GradientStop{Color: MaskOpaqueColor(), At: at}
		}
		el.Mask(ui.Mask{Image: ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				stop(0, start), stop(f, false), stop(1-f, false), stop(1, end),
			},
		}})
	})
}

// ListFadeEdges 在滚动列表上下边缘叠加二次衰减渐隐遮罩，消除消息滚动时的硬切边。
func ListFadeEdges(height float32) {
	c := ui.Current()
	for _, bottom := range []bool{false, true} {
		angle := float32(180)
		posAttr := s.Top(0)
		if bottom {
			angle = 0
			posAttr = s.Bottom(0)
		}
		ui.Box().Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), posAttr, s.Height(height),
			s.Dynamic(func() s.Attr {
				t := c.Theme()
				const steps = 8
				fade := make([]ui.GradientStop, steps+1)
				for i := range fade {
					u := float32(i) / steps
					fade[i] = ui.GradientStop{Color: t.Background.Alpha((1 - u) * (1 - u)), At: u}
				}
				return ui.GradientFill(ui.LinearGradient{Angle: angle, Stops: fade})
			}),
		).PassThrough(true)
	}
}

// JumpToLatestButton 渲染列表底部居中的「回到最新」圆形浮动按钮。
func JumpToLatestButton(size, bottomGap float32, onClick func()) {
	c := ui.Current()
	ui.Column().Key("jump-to-latest").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0),
		s.Height(size+bottomGap), s.MaxHeight(s.Percent(100)), s.Align(s.Center),
	).Children(func() {
		ui.ButtonBase().Style(
			jumpLatestBaseStyle,
			s.Radius(size/2),
			s.Dynamic(func() s.Attr {
				t := c.Theme()
				base := t.Resolve(TokenSurfaceElevated)
				return s.Of(
					s.Background(base),
					s.Hover(s.Background(t.SurfaceHover.Over(base))),
					s.Pressed(s.Background(t.SurfacePressed.Over(base))),
				)
			}),
			s.Width(size), s.Height(size), s.MaxHeight(s.Percent(100)),
		).Label("回到最新").Tooltip("回到最新").OnClick(onClick).Children(func() {
			ui.Icon(ArrowDownIcon).Style(s.FontSize(IconMD), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// StatusDot 在固定方槽内居中画一个小圆点，便于与同尺寸脉动环中心对齐。
func StatusDot(boxSize float32, color s.Color) ui.Element {
	dotSize := min(boxSize, max(float32(Space1), boxSize/4))
	return ui.Row().Style(
		s.Width(boxSize), s.Height(boxSize), s.NoShrink(true),
		s.Justify(s.Center), s.Align(s.Center),
	).Children(func() {
		ui.Box().Style(
			s.Width(dotSize), s.Height(dotSize), s.Radius(dotSize/2), s.Background(color),
		)
	})
}

// PaletteGridOptions 配置跨端共享的配色选择网格版式。
type PaletteGridOptions struct {
	Columns    int
	ItemHeight float32
	FontSize   float32
	IconSize   float32
	Radius     float32
	Gap        float32
	CardPadX   float32
	InnerGap   float32
	CardStyle  s.Attr
	KeyPrefix  string
}

// PaletteGrid 渲染跨端共享的配色方案单选网格（同心圆色标 + 名称 + 选中勾标）。
func PaletteGrid(
	key, label string, selected *ui.Signal[string],
	onChange func(id string), opts PaletteGridOptions,
) {
	isPicked := ui.NewSelector(selected)
	cols := max(opts.Columns, 1)
	cardStyle := s.Of(
		s.Grow(1), s.MinWidth(0), s.Height(opts.ItemHeight),
		s.Padding(0, opts.CardPadX), s.Radius(opts.Radius),
		s.BorderWidth(1), s.BorderColor(s.Transparent),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(TokenFillHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(TokenFillPressed), s.TextColor(s.Palette.Text)),
		s.Checked(
			s.Background(TokenSurfaceElevated),
			s.BorderColor(s.Palette.Focus), s.TextColor(s.Palette.Text),
		),
		opts.CardStyle,
	)
	ui.RadioGroup(func() {
		for row := range slices.Chunk(SchemeChoices, cols) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(opts.Gap)).Children(func() {
				for _, sc := range row {
					card := ui.RadioBase(selected, sc.ID).Key(opts.KeyPrefix + sc.ID).
						Style(cardStyle).Label(sc.Name)
					card.OnChange(func() {
						if onChange != nil {
							onChange(selected.Peek())
						}
					})
					card.Children(func() {
						ui.Row().Style(
							s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(opts.InnerGap),
						).Children(func() {
							PaletteRingSwatch(sc.Scheme)
							ui.Text(sc.Name).Style(
								s.FontSize(opts.FontSize), s.SingleLine(true),
								s.Grow(1), s.MinWidth(0),
							)
							ui.Show(func() bool { return isPicked.Is(sc.ID) }, func() {
								ui.Icon(CheckIcon).Style(
									s.FontSize(opts.IconSize), s.TextColor(s.Palette.Accent),
									s.NoShrink(true),
								)
							})
						})
					})
				}
				for range cols - len(row) {
					ui.Row().Style(s.Grow(1), s.MinWidth(0))
				}
			})
		}
	}).Key(key).Style(s.Width(s.Fill), s.Gap(opts.Gap)).Label(label)
}

// PagingToastCapsule 渲染不挤动消息列表的顶部居中分页加载浮层胶囊。
func PagingToastCapsule(label string, fontSize float32) {
	ui.Row().Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(Space2),
		s.Justify(s.Center),
	).PassThrough(true).Children(func() {
		ui.Row().Style(
			s.Align(s.Center), s.Gap(Space1+2), s.Padding(Space1, Space3),
			s.Radius(RadiusLG), s.Background(TokenSurfaceElevated),
			s.BorderWidth(1), s.BorderColor(TokenBorderSubtle), CardShadowAttr,
		).Children(func() {
			loading.Ring(loading.Options{Size: IconXS, Color: s.Palette.TextMuted}).
				Style(s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(fontSize), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// DrawCheckerboard 绘制亮暗自适应棋盘格背景，供图片与 SVG 透明预览复用。
func DrawCheckerboard(p *ui.Painter, r ui.Rect, cell float32) {
	t := p.Theme()
	light, dark := CheckerLight(t), CheckerDark(t)
	p.Fill(r, light, 0)
	cols := int(r.W/cell) + 1
	rows := int(r.H/cell) + 1
	for row := range rows {
		for col := range cols {
			if (row+col)%2 == 1 {
				x := r.X + float32(col)*cell
				y := r.Y + float32(row)*cell
				w := min(cell, r.X+r.W-x)
				h := min(cell, r.Y+r.H-y)
				if w > 0 && h > 0 {
					p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, dark, 0)
				}
			}
		}
	}
}

// CheckerboardImageFrame 绘制带亮暗棋盘格底与细边框的图片预览框，按自然宽度封顶并等比缩放。
func CheckerboardImageFrame(src ui.ImageSource, label string) ui.Element {
	w, h := ui.ImageSize(src)
	frame := ui.Column().Style(
		s.Width(s.Fill), s.Radius(RadiusMD), s.BorderWidth(1),
		s.BorderColor(s.Palette.Border), s.Overflow(s.Clip),
	)
	if w > 0 {
		// MaxWidth 按 border-box 计算，须计入左右各 1 DIP 边框，避免极窄图归零。
		frame.Style(s.MaxWidth(w + 2))
	}
	frame.Draw(func(p *ui.Painter, r ui.Rect) {
		DrawCheckerboard(p, r, CheckerCell)
	})
	frame.Children(func() {
		img := ui.Image(func() ui.ImageSource { return src }).Style(s.Width(s.Fill))
		if w > 0 && h > 0 {
			img = img.Style(s.Height(s.Auto), s.AspectRatio(w/h))
		}
		img.Label(label)
	})
	return frame
}

// PathLabel 绘制左端省略目录、右侧保留完整文件名的路径标题。
func PathLabel(rel string, fontSize float32) {
	dir, name := path.Split(strings.ReplaceAll(rel, "\\", "/"))
	dir = strings.ReplaceAll(strings.TrimSuffix(dir, "/"), "/", " / ")
	ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.Gap(Space1), s.Align(s.Center), s.Overflow(s.ClipX),
	).Children(func() {
		if dir != "" {
			ui.Text(dir+" /").Style(
				s.FontSize(fontSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			)
		}
		ui.Text(name).Style(s.FontSize(fontSize), s.SingleLine(true), s.NoShrink(true))
	})
}
