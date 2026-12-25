// Package kit 提供 Atlas 桌面端与移动端共享的界面基础层：视觉 Token、配色方案、
// 嵌入图标、Markdown/公式/Mermaid 渲染与图片解码。
package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/syntax"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// 跨端共享的界面尺寸约定，单位为 DIP。所有基础视觉常量集中在此定义，业务视图不直接写像素魔数。
const (
	RadiusXS = 4  // 徽标、diffPill、小标签
	RadiusSM = 6  // 按钮、输入框、列表行、页签、下拉选项
	RadiusMD = 10 // 代码框、步骤详情框、卡片、弹出面板
	RadiusLG = 14 // 主输入卡、模态对话框、用户气泡

	Space1 = 4
	Space2 = 8
	Space3 = 12
	Space4 = 16
	Space5 = 20
	Space6 = 24

	ControlHeightSM  = 24 // 顶栏与操作行控件高度
	ControlHeightMD  = 28 // 表单控件与常规按钮高度
	FormRowMinHeight = 32 // 表单单行最小高度
	FormLabelWidth   = 96 // 表单定宽标签列宽度

	DisabledAlpha = 0.45 // 禁用态统一不透明度

	StatusDotSize     = 6 // 状态小圆点直径
	UsageBarHeight    = 8 // 上下文分段进度条高度
	UsageBarRadius    = 3 // 上下文分段圆角
	QuotaBarHeight    = 4 // 订阅剩余额度进度条高度
	UsageSwatchSize   = 8 // 上下文分类图例色块边长
	UsageSwatchRadius = 2 // 上下文分类图例色块圆角
	UsageSegmentGap   = 2 // 分段进度条相邻段间隙
	UsageSegmentMinW  = 4 // 非零分段最小可见宽度
)

// 界面的字号，单位为 DIP。
const (
	TitleSize   = 20 // 页面一级标题、欢迎页标题
	HeadingSize = 15 // 对话框与分区标题
	BodySize    = 14 // 对话正文、Markdown 正文、用户输入气泡
	UISize      = 13 // 侧栏行、列表、页签、表单控件、过程步骤摘要
	CaptionSize = 12 // 时间戳、状态角标、辅助说明、工具栏小字
	CodeSize    = 12 // 等宽文字：代码、命令输出、编辑器、终端
)

// MonoFamily 是默认的系统等宽字体族。
const MonoFamily = "monospace"

// 图标尺寸，单位为 DIP。禁止按控件尺寸比例缩放图标。
const (
	IconXS = 12 // 紧凑行内小图标（如标签页关闭）
	IconSM = 14 // 与小字并排的图标：文件类型、展开箭头、目录
	IconMD = 16 // 按钮与导航入口里的图标
	IconLG = 28 // 空状态里的大图标
)

// 零绑定语义色与自适应阴影：利用 s.Palette 与少量 s.LightDark 对在绘制期解析，避免主题切换触发绑定。
var (
	TokenSurfaceElevated   = s.LightDark(s.Palette.Background, s.Palette.Surface)
	TokenSurfaceCode       = s.LightDark(s.Palette.Text.Alpha(0.035), s.Palette.Text.Alpha(0.045))
	TokenSegmentedThumb    = s.LightDark(s.Palette.Background, s.Palette.Text.Alpha(0.14))
	TokenFillSubtle        = s.LightDark(s.Palette.Text.Alpha(0.05), s.Palette.Text.Alpha(0.07))
	TokenFillHover         = s.Palette.SurfaceHover
	TokenFillPressed       = s.Palette.SurfacePressed
	TokenFillSelected      = s.LightDark(s.Palette.Text.Alpha(0.085), s.Palette.Text.Alpha(0.12))
	TokenFillActive        = s.LightDark(s.Palette.Accent.Alpha(0.13), s.Palette.Accent.Alpha(0.18))
	TokenFillActiveHover   = s.LightDark(s.Palette.Accent.Alpha(0.20), s.Palette.Accent.Alpha(0.26))
	TokenFillDangerSubtle  = s.LightDark(s.Palette.Danger.Alpha(0.13), s.Palette.Danger.Alpha(0.18))
	TokenFillDangerHover   = s.LightDark(s.Palette.Danger.Alpha(0.22), s.Palette.Danger.Alpha(0.28))
	TokenFillDangerPressed = s.LightDark(s.Palette.Danger.Alpha(0.30), s.Palette.Danger.Alpha(0.36))
	TokenBorderSubtle      = s.Palette.Border.Alpha(0.75)
	TokenOutlineDot        = s.LightDark(s.Palette.TextMuted.Alpha(0.35), s.Palette.TextMuted.Alpha(0.45))
	TokenUsageReserved     = s.LightDark(
		s.Palette.TextMuted.Alpha(0.35), s.Palette.TextMuted.Alpha(0.45),
	)

	TokenOverlayBackdrop = s.LightDark(s.RGBA(0, 0, 0, 0.30), s.RGBA(0, 0, 0, 0.50))
	TokenCardShadowColor = s.LightDark(s.RGBA(0, 0, 0, 0.06), s.RGBA(0, 0, 0, 0.35))
	TokenPopShadowColor  = s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.45))
	TokenSegShadowColor  = s.LightDark(s.RGBA(0, 0, 0, 0.06), s.Transparent)

	CardShadowAttr      = s.Shadow(s.BoxShadow{Y: 1, Blur: 4, Color: TokenCardShadowColor})
	SegmentedShadowAttr = s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: TokenSegShadowColor})
	PopoverShadowAttr   = s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: TokenPopShadowColor})

	ChevronAnimAttr = ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
		Pose:      true,
	})

	CollapsiblePanelAttr = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
		}),
		s.Enter(s.Collapse(true)),
		s.Exit(s.Collapse(true)),
	)

	QuietListRowStyle = s.Hover(s.Background(TokenFillSubtle))

	ActiveFillStyle = s.Of(
		s.Background(TokenFillActive),
		s.Hover(s.Background(TokenFillActiveHover)),
		s.Pressed(s.Background(TokenFillActiveHover)),
	)

	SelectedFillStyle = s.Of(
		s.Background(TokenFillSelected),
		s.Hover(s.Background(TokenFillSelected)),
		s.Pressed(s.Background(TokenFillSelected)),
	)
	TopSubtleBorderStyle = s.Of(s.BorderWidth(1, 0, 0, 0), s.BorderColor(TokenBorderSubtle))
)

// ThemeConfig 记录会触发窗口主题重建的配置项。
type ThemeConfig struct {
	Palette  string
	UIFont   string
	CodeFont string
}

// CodeThemeKey 仅提取影响代码高亮、Markdown 与终端的字段，避免修改界面字体时无谓刷新。
type CodeThemeKey struct {
	Palette  string
	CodeFont string
}

// Palette 是一套亮或暗模式主题色，使用单一强调色 Accent 及承载其上的文字色 OnAccent。
type Palette struct {
	Canvas, Subtle           s.Color // 主区底色、次级底色（侧栏、用户消息）
	Border                   s.Color
	Text, Muted              s.Color
	Accent, OnAccent         s.Color // 统一强调色及放在 Accent 上的文字
	Danger, Success, Running s.Color
}

// Scheme 是一套配色：亮暗两个应用色板、两组终端的 16 色，以及两组代码高亮色。
type Scheme struct {
	Light, Dark             Palette
	LightANSI, DarkANSI     [16]s.Color
	LightTokens, DarkTokens [6]s.Color
}

func SchemePalette(sc Scheme, dark bool) Palette {
	if dark {
		return sc.Dark
	}
	return sc.Light
}

func SchemeTokens(sc Scheme, dark bool) [6]s.Color {
	if dark {
		return sc.DarkTokens
	}
	return sc.LightTokens
}

func OnMediaOverlayBg() s.Color      { return s.RGBA(0, 0, 0, 0.65) }
func OnMediaOverlayFg() s.Color      { return s.RGB(255, 255, 255) }
func MaskOpaqueColor() s.Color       { return s.RGB(0, 0, 0) }
func BannerBg(color s.Color) s.Color { return color.Alpha(0.12) }
func PillBg(color s.Color) s.Color   { return color.Alpha(0.15) }

// ToastActionBgStyle 返回 Toast 内操作按钮的默认、悬停与按下背景语义样式。
func ToastActionBgStyle(fg s.Color) s.Attr {
	return s.Of(
		s.Background(fg.Alpha(0.14)),
		s.Hover(s.Background(fg.Alpha(0.22))),
		s.Pressed(s.Background(fg.Alpha(0.30))),
	)
}

func UsageColor(used float32) s.Color {
	switch {
	case used >= 0.95:
		return s.Palette.Danger
	case used >= 0.80:
		return s.Palette.Warning
	default:
		return s.Palette.Accent
	}
}

func QuotaColor(remaining float32) s.Color {
	switch {
	case remaining <= 0.05:
		return s.Palette.Danger
	case remaining <= 0.20:
		return s.Palette.Warning
	default:
		return s.Palette.Success
	}
}

func ContextSegmentColor(sc Scheme, kind protocol.ContextSegmentKind) s.Color {
	tok := func(i int) s.Color { return s.LightDark(sc.LightTokens[i], sc.DarkTokens[i]) }
	switch kind {
	case protocol.ContextSegmentSystem:
		return tok(3)
	case protocol.ContextSegmentSkills:
		return tok(4)
	case protocol.ContextSegmentTools:
		return tok(1)
	default:
		return s.Palette.Accent
	}
}

// ContextSegmentDrawColor 供自定义 Draw 热路径按当前主题直接读取分段色，避免每帧查锁。
func ContextSegmentDrawColor(t *ui.Theme, sc Scheme, kind protocol.ContextSegmentKind) s.Color {
	tok := SchemeTokens(sc, t.Dark)
	switch kind {
	case protocol.ContextSegmentSystem:
		return tok[3]
	case protocol.ContextSegmentSkills:
		return tok[4]
	case protocol.ContextSegmentTools:
		return tok[1]
	default:
		return t.Accent
	}
}

func CheckerLight(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.08).Over(t.Background)
	}
	return t.Text.Alpha(0.03).Over(t.Background)
}

func CheckerDark(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.15).Over(t.Background)
	}
	return t.Text.Alpha(0.08).Over(t.Background)
}

// BuildTheme 根据指定配色、亮暗模式与界面字体构造完整的 MyGo 主题。
func BuildTheme(sc Scheme, dark bool, uiFont string) *ui.Theme {
	var t ui.Theme
	if dark {
		t = *ui.DarkTheme()
	} else {
		t = *ui.LightTheme()
	}
	p := SchemePalette(sc, dark)
	t.Dark = dark
	t.Background, t.Surface = p.Canvas, p.Subtle
	t.Border, t.Text, t.TextMuted = p.Border, p.Text, p.Muted
	t.BorderStrong = p.Border.Mix(p.Text, 0.25)
	if dark {
		t.SurfaceHover, t.SurfacePressed = p.Text.Alpha(0.11), p.Text.Alpha(0.16)
	} else {
		t.SurfaceHover, t.SurfacePressed = p.Text.Alpha(0.08), p.Text.Alpha(0.12)
	}
	black, white := s.RGB(0, 0, 0), s.RGB(255, 255, 255)
	t.Accent = p.Accent
	t.AccentHover, t.AccentPressed = p.Accent.Mix(black, 0.1), p.Accent.Mix(black, 0.2)
	if dark {
		t.AccentHover, t.AccentPressed = p.Accent.Mix(white, 0.12), p.Accent.Mix(black, 0.15)
	}
	t.AccentText = p.OnAccent
	t.Danger, t.Warning, t.Success = p.Danger, p.Running, p.Success
	// 显式置零（而非 s.Transparent）：窗口失焦时保持原强调色，不淡化也不透明消失。
	t.InactiveAccent = s.Color{}
	t.Selection, t.Focus = p.Accent.Alpha(0.25), p.Accent
	t.FocusRingWidth, t.FocusRingOffset = 2, 1
	t.Inverse, t.InverseText = p.Text, p.Canvas
	// 窗口内自绘菜单与下拉选项沿用中性悬停高亮，与按钮及选中态的强调色区分；
	// MyGo 菜单对比度检测按不透明 RGB 计算，须将半透明 SurfaceHover 预合成到面板底色上。
	t.MenuHighlight, t.MenuHighlightText = t.SurfaceHover.Over(t.Background), p.Text
	t.Scrollbar, t.ScrollbarWidth = p.Text.Alpha(0.32), 6
	t.Radius, t.Spacing, t.FontSize = RadiusSM, Space1, UISize
	t.DisabledOpacity = DisabledAlpha
	t.TooltipDelay = 600 * time.Millisecond
	t.Font = uiFont
	return &t
}

// CodeTheme 构造亮暗自适应的代码与对比配色，切换系统外观时由 editor.Theme.resolve 自动重解。
// bg 必须预合成不透明色（不可直接传半透明 TokenSurfaceCode），因为 MyGo 编辑器按 Background
// 的 RGB 亮度判定亮暗模式，半透明深色文字色会导致亮色主题被误判为暗色。
func CodeTheme(sc Scheme) *editor.Theme {
	bg := s.LightDark(
		sc.Light.Text.Alpha(0.035).Over(sc.Light.Canvas),
		sc.Dark.Text.Alpha(0.045).Over(sc.Dark.Canvas),
	)
	return buildCodeTheme(sc, bg)
}

// CanvasCodeTheme 构造与主画布同底色的代码与对比配色，用于文件编辑器与更改对比视图。
func CanvasCodeTheme(sc Scheme) *editor.Theme {
	return buildCodeTheme(sc, s.Palette.Background)
}

func buildCodeTheme(sc Scheme, bg s.Color) *editor.Theme {
	activeLine := s.LightDark(s.RGBA(0, 0, 0, 0.035), s.RGBA(255, 255, 255, 0.045))
	th := &editor.Theme{
		Background: bg,
		Text:       s.Palette.Text,

		LineNumber:        s.Palette.TextMuted.Alpha(0.75),
		ActiveLineNumber:  s.Palette.Text,
		ActiveLine:        activeLine,
		ActiveLineGutter:  activeLine,
		Selection:         s.Palette.Selection,
		InactiveSelection: s.Palette.Selection.Alpha(0.55),
		Cursor:            s.Palette.Accent,
		MatchingBracket:   s.LightDark(s.RGBA(0, 0, 0, 0.3), s.RGBA(255, 255, 255, 0.35)),
		Match:             s.LightDark(s.RGBA(255, 200, 0, 0.3), s.RGBA(255, 210, 60, 0.22)),
		CurrentMatch:      s.LightDark(s.RGBA(255, 140, 0, 0.45), s.RGBA(255, 160, 40, 0.5)),
		Occurrence:        s.LightDark(s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.1)),
		IndentGuide:       s.Palette.Border.Alpha(0.55),
		ActiveIndentGuide: s.Palette.TextMuted.Alpha(0.6),
		WrapGuide:         s.Palette.Border.Alpha(0.6),
		Whitespace:        s.Palette.TextMuted.Alpha(0.45),

		Error:   s.Palette.Danger,
		Warning: s.Palette.Warning,
		Info:    s.Palette.Accent,
		Hint:    s.Palette.TextMuted,

		Added: s.LightDark(
			diffColor(false, sc.LightANSI[2], sc.LightANSI[10]),
			diffColor(true, sc.DarkANSI[2], sc.DarkANSI[10]),
		),
		Deleted: s.LightDark(
			diffColor(false, sc.LightANSI[1], sc.LightANSI[9]),
			diffColor(true, sc.DarkANSI[1], sc.DarkANSI[9]),
		),
		Modified: s.LightDark(
			diffColor(false, sc.LightANSI[4], sc.LightANSI[12]),
			diffColor(true, sc.DarkANSI[4], sc.DarkANSI[12]),
		),
	}
	setTokens(th, sc)
	return th
}

// MarkdownCodeColors 返回亮暗自适应的代码块 token 配色，切换系统外观时已缓存的 Markdown 代码块无需重新分块。
func MarkdownCodeColors(sc Scheme) *markdown.CodeColors {
	tok := func(i int) s.Color { return s.LightDark(sc.LightTokens[i], sc.DarkTokens[i]) }
	cc := &markdown.CodeColors{Text: s.Palette.Text}
	cc.Tokens[syntax.TokenText].Color = s.Palette.Text
	cc.Tokens[syntax.TokenVariable].Color = s.Palette.Text
	cc.Tokens[syntax.TokenPunctuation].Color = s.Palette.Text
	cc.Tokens[syntax.TokenEmphasis] = markdown.TokenStyle{Color: s.Palette.Text, Italic: true}
	cc.Tokens[syntax.TokenStrong] = markdown.TokenStyle{Color: s.Palette.Text, Bold: true}
	cc.Tokens[syntax.TokenKeyword].Color = tok(0)
	cc.Tokens[syntax.TokenOperator].Color = tok(0)
	cc.Tokens[syntax.TokenString].Color = tok(1)
	cc.Tokens[syntax.TokenLink].Color = tok(1)
	cc.Tokens[syntax.TokenCode].Color = tok(1)
	cc.Tokens[syntax.TokenInserted].Color = s.Palette.Success
	cc.Tokens[syntax.TokenNumber].Color = tok(2)
	cc.Tokens[syntax.TokenConstant].Color = tok(2)
	cc.Tokens[syntax.TokenProperty].Color = tok(2)
	cc.Tokens[syntax.TokenAttribute].Color = tok(2)
	cc.Tokens[syntax.TokenEscape].Color = tok(2)
	cc.Tokens[syntax.TokenHeading] = markdown.TokenStyle{Color: tok(2), Bold: true}
	cc.Tokens[syntax.TokenFunction].Color = tok(3)
	cc.Tokens[syntax.TokenMeta].Color = tok(3)
	cc.Tokens[syntax.TokenType].Color = tok(4)
	cc.Tokens[syntax.TokenTag].Color = tok(5)
	cc.Tokens[syntax.TokenRegexp].Color = tok(5)
	cc.Tokens[syntax.TokenComment].Color = s.Palette.TextMuted
	cc.Tokens[syntax.TokenDeleted].Color = s.Palette.Danger
	cc.Tokens[syntax.TokenInvalid].Color = s.Palette.Danger
	return cc
}

func diffColor(dark bool, normal, bright s.Color) s.Color {
	if dark && lightness(normal) > lightness(bright) {
		return normal
	}
	return bright
}

func lightness(c s.Color) float32 {
	return 0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)
}

func setTokens(th *editor.Theme, sc Scheme) {
	tok := func(i int) s.Color { return s.LightDark(sc.LightTokens[i], sc.DarkTokens[i]) }
	th.Tokens[editor.TokenText].Color = s.Palette.Text
	th.Tokens[editor.TokenVariable].Color = s.Palette.Text
	th.Tokens[editor.TokenPunctuation].Color = s.Palette.Text
	th.Tokens[editor.TokenEmphasis].Color = s.Palette.Text
	th.Tokens[editor.TokenStrong].Color = s.Palette.Text
	th.Tokens[editor.TokenKeyword].Color = tok(0)
	th.Tokens[editor.TokenOperator].Color = tok(0)
	th.Tokens[editor.TokenString].Color = tok(1)
	th.Tokens[editor.TokenLink].Color = tok(1)
	th.Tokens[editor.TokenCode].Color = tok(1)
	th.Tokens[editor.TokenInserted].Color = s.Palette.Success
	th.Tokens[editor.TokenNumber].Color = tok(2)
	th.Tokens[editor.TokenConstant].Color = tok(2)
	th.Tokens[editor.TokenProperty].Color = tok(2)
	th.Tokens[editor.TokenAttribute].Color = tok(2)
	th.Tokens[editor.TokenEscape].Color = tok(2)
	th.Tokens[editor.TokenHeading].Color = tok(2)
	th.Tokens[editor.TokenFunction].Color = tok(3)
	th.Tokens[editor.TokenMeta].Color = tok(3)
	th.Tokens[editor.TokenType].Color = tok(4)
	th.Tokens[editor.TokenTag].Color = tok(5)
	th.Tokens[editor.TokenRegexp].Color = tok(5)
	th.Tokens[editor.TokenComment].Color = s.Palette.TextMuted
	th.Tokens[editor.TokenDeleted].Color = s.Palette.Danger
	th.Tokens[editor.TokenInvalid].Color = s.Palette.Danger
	th.Tokens[editor.TokenEmphasis].Italic = true
	th.Tokens[editor.TokenStrong].Bold = true
	th.Tokens[editor.TokenHeading].Bold = true
}
