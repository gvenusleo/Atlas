package kit

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ButtonVariant 区分跨端共享按钮的五种语义外观。
type ButtonVariant uint8

const (
	BtnPrimary ButtonVariant = iota
	BtnSecondary
	BtnGhost
	BtnDanger
	BtnDangerGhost
)

// ButtonMetrics 定义不同端点（桌面紧凑态 / 移动触控态）的标准按钮尺寸。
type ButtonMetrics struct {
	Height   float32
	PadX     float32
	Radius   float32
	Gap      float32
	FontSize float32
	IconSize float32
}

// ThemeChoice 定义外观模式分段选项（跟随系统 / 浅色 / 深色）。
type ThemeChoice struct {
	Label  string
	Source mygo.ThemeSource
	Icon   *ui.SVG
}

// ThemeChoices 是桌面端与移动端共用的外观模式选项列表。
var ThemeChoices = []ThemeChoice{
	{Label: "跟随系统", Source: mygo.ThemeSystem, Icon: MonitorIcon},
	{Label: "浅色", Source: mygo.ThemeLight, Icon: SunIcon},
	{Label: "深色", Source: mygo.ThemeDark, Icon: MoonIcon},
}

// ThemeOptionIndex 返回主题来源在 ThemeChoices 中的序号，空串与 ThemeSystem 均映射至首项。
func ThemeOptionIndex(src mygo.ThemeSource) int {
	if src == "" || src == mygo.ThemeSystem {
		return 0
	}
	for i, c := range ThemeChoices {
		if c.Source == src {
			return i
		}
	}
	return 0
}

var (
	btnAlignStyle = s.Of(s.Align(s.Center), s.Justify(s.Center))

	btnVariantStyles = [5]s.Attr{
		BtnPrimary: s.Of(
			s.Background(s.Palette.Accent),
			s.TextColor(s.Palette.AccentText),
			s.Hover(s.Background(s.Palette.AccentHover)),
			s.Pressed(s.Background(s.Palette.AccentPressed)),
		),
		BtnSecondary: s.Of(
			s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Background(TokenFillSubtle),
			s.TextColor(s.Palette.Text),
			s.Hover(s.Background(TokenFillHover)),
			s.Pressed(s.Background(TokenFillPressed)),
		),
		BtnGhost: s.Of(
			s.TextColor(s.Palette.Text),
			s.Hover(s.Background(TokenFillHover)),
			s.Pressed(s.Background(TokenFillPressed)),
		),
		BtnDanger: s.Of(
			s.Background(s.Palette.Danger),
			s.TextColor(OnMediaOverlayFg()),
		),
		BtnDangerGhost: s.Of(
			s.TextColor(s.Palette.Danger),
			s.Hover(s.Background(TokenFillDangerSubtle)),
			s.Pressed(s.Background(TokenFillDangerHover)),
		),
	}

	inputBorderStates = s.Of(
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Focused(s.BorderColor(s.Palette.Focus)),
		s.Invalid(s.BorderColor(s.Palette.Danger)),
	)
)

// ButtonBaseStyle 返回给定尺寸指标的按钮基础排布样式。
func ButtonBaseStyle(m ButtonMetrics) s.Attr {
	return s.Of(
		btnAlignStyle,
		s.Height(m.Height), s.Padding(0, m.PadX), s.Radius(m.Radius), s.Gap(m.Gap),
	)
}

// ButtonVariantStyle 返回指定按钮变体的静态外观样式。
func ButtonVariantStyle(variant ButtonVariant) s.Attr {
	return btnVariantStyles[variant]
}

// Button 构建跨端统一五态（Default/Hover/Pressed/FocusVisible/Disabled）的标准按钮。
func Button[L ui.StringValue, D ui.BoolValue](
	variant ButtonVariant, m ButtonMetrics, glyph *ui.SVG, label L, disabled D, click func(),
) ui.Element {
	btn := ui.ButtonBase().
		Style(ButtonBaseStyle(m), btnVariantStyles[variant]).
		Label(label).Disabled(disabled)
	if variant == BtnDanger {
		c := ui.Current()
		btn.Style(s.Dynamic(func() s.Attr {
			d := c.Theme().Danger
			black := MaskOpaqueColor()
			return s.Of(
				s.Hover(s.Background(d.Mix(black, 0.1))),
				s.Pressed(s.Background(d.Mix(black, 0.2))),
			)
		}))
	}
	if click != nil {
		btn.OnClick(click)
	}
	btn.Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.FontSize(m.IconSize), s.NoShrink(true))
		}
		ui.Text(label).Style(s.FontSize(m.FontSize), s.SingleLine(true))
	})
	return btn
}

// TextFieldStyle 返回单行或多行输入框的统一边框、聚焦态与错误态样式。
func TextFieldStyle(radius, padY, padX float32) s.Attr {
	return s.Of(s.Padding(padY, padX), s.Radius(radius), inputBorderStates)
}

// TextField 构建跨端共享单行输入框，统一边框、聚焦边与错误高亮态。
func TextField[E ui.BoolValue](
	key string, value *ui.Signal[string], hint string, radius, padY, padX float32, hasErr E,
) *ui.TextInputElement {
	in := ui.TextInputBase(value).Placeholder(hint)
	in.Key(key).FocusRing(false).Invalid(hasErr).Style(TextFieldStyle(radius, padY, padX))
	return in
}

// TextArea 构建跨端共享多行输入框，统一边框、聚焦边与错误高亮态。
func TextArea[E ui.BoolValue](
	key string, value *ui.Signal[string], hint string, radius, padY, padX float32, hasErr E,
) *ui.TextAreaElement {
	in := ui.TextAreaBase(value).Placeholder(hint)
	in.Key(key).FocusRing(false).Invalid(hasErr).Style(TextFieldStyle(radius, padY, padX))
	return in
}

// BannerStyle 返回上下文错误/警告横幅的统一细边框与半透明语义底样式。
func BannerStyle(color s.Color, marginBottom float32) s.Attr {
	return s.Of(
		s.Width(s.Fill), s.Padding(Space2, Space3),
		s.Margin(0, 0, marginBottom, 0), s.Radius(RadiusMD),
		s.Background(BannerBg(color)),
		s.BorderWidth(1), s.BorderColor(color),
	)
}

// InlineStatusDot 渲染标准尺寸（StatusDotSize）的行内状态小圆点。
func InlineStatusDot(color s.Color) ui.Element {
	return ui.Box().Style(
		s.Width(StatusDotSize), s.Height(StatusDotSize),
		s.Radius(StatusDotSize/2), s.Background(color), s.NoShrink(true),
	)
}

// PanelError 渲染异步面板统一的错误状态，提供可选恢复按钮插槽。
func PanelError[T, D ui.StringValue](
	title T, detail D, titleSize, detailSize float32, renderRetry func(),
) {
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center),
		s.Gap(Space2), s.Padding(Space6),
	).Children(func() {
		ui.Text(title).Style(
			s.FontSize(titleSize), s.TextColor(s.Palette.Danger), s.TextAlign(s.Center),
		)
		ui.Show(func() bool { return EvalString(detail) != "" }, func() {
			ui.Text(detail).Style(
				s.FontSize(detailSize), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
			).Selectable()
		})
		if renderRetry != nil {
			renderRetry()
		}
	})
}

// PanelEmpty 渲染异步面板统一的空状态：可选图标、主标题、辅助说明与动作区。
func PanelEmpty(
	glyph *ui.SVG, title, hint string, iconSize, titleSize, hintSize float32, actions func(),
) {
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center),
		s.Gap(Space2), s.Padding(Space6),
	).Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(s.FontSize(iconSize), s.TextColor(s.Palette.TextMuted))
		}
		ui.Text(title).Style(
			s.FontSize(titleSize), s.TextColor(s.Palette.Text), s.TextAlign(s.Center),
		)
		if hint != "" {
			ui.Text(hint).Style(
				s.FontSize(hintSize), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
			)
		}
		if actions != nil {
			ui.Row().Style(
				s.Align(s.Center), s.Justify(s.Center), s.Wrap(true),
				s.Gap(Space2), s.Margin(Space1, 0, 0),
			).Children(actions)
		}
	})
}

// Bump 递增版本号信号以触发依赖它的细粒度视图更新。
func Bump(sig *ui.Signal[int]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

// EvalBool 读取任意 ui.BoolValue 的当前值（可在绑定或事件处理器中复用）。
func EvalBool[V ui.BoolValue](v V) bool {
	switch x := any(v).(type) {
	case bool:
		return x
	case func() bool:
		return x()
	case *ui.Signal[bool]:
		return x.Get()
	case *ui.Memo[bool]:
		return x.Get()
	default:
		return false
	}
}

// EvalString 读取任意 ui.StringValue 的当前值。
func EvalString[V ui.StringValue](v V) string {
	switch x := any(v).(type) {
	case string:
		return x
	case func() string:
		return x()
	case *ui.Signal[string]:
		return x.Get()
	case *ui.Memo[string]:
		return x.Get()
	default:
		return ""
	}
}
