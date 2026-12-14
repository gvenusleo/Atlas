package gui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/syntax"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// 界面的尺寸约定，单位为 DIP。所有视觉常量集中在此定义，业务视图不直接写像素魔数。
const (
	contentWidth = 720 // 阅读栏的最大宽度
	bubbleWidth  = 680 // 用户消息的最大宽度

	radiusXS = 4  // 徽标、diffPill、小标签
	radiusSM = 6  // 按钮、输入框、列表行、页签、下拉选项
	radiusMD = 10 // 代码框、步骤详情框、检查器卡片、弹出面板
	radiusLG = 14 // 主输入卡、模态对话框、用户气泡

	space1 = 4
	space2 = 8
	space3 = 12
	space4 = 16
	space5 = 20
	space6 = 24

	controlHeightSM  = 24 // 顶栏与操作行控件高度
	controlHeightMD  = 28 // 表单控件与常规按钮高度
	formRowMinHeight = 32 // 表单单行最小高度
	formLabelWidth   = 96 // 表单定宽标签列宽度

	edge         = 6 // 浮动卡片与窗口边缘的空隙
	barButton    = controlHeightSM
	actionButton = 20 // 消息悬停操作按钮的边长
	barInset     = space3
	tabHeight    = controlHeightSM
	tabInset     = space1
	titleBarMin  = 44 // 标题栏的最小高度，交通灯在其中垂直居中
	gutter       = space5
	edgeHeight   = 32 // 消息列表上下沿的渐隐带的高度
	edgePad      = space4

	sideMin         = 340            // 右侧检查器卡片的最小宽度
	sideDefault     = 480            // 右侧检查器卡片的默认宽度
	sideSlotMin     = sideMin + edge // 右侧检查器槽（含右缘空隙）的最小宽度
	sideSlotDefault = sideDefault + edge
	chatMin         = 360 // 打开右侧检查器时对话区的最小宽度
	treeMin         = 140 // 树列的最小宽度
	treeDefault     = 200 // 树列的默认宽度
	treeIndent      = 14  // 树每深一层缩进的宽度
	barGap          = space1

	sidebarMin     = 200 // 侧栏可拖动到的最小宽度
	sidebarMax     = 360 // 侧栏可拖动到的最大宽度
	sidebarDefault = 240 // 侧栏默认宽度，双击分隔条恢复

	disabledAlpha = 0.45 // 禁用态统一不透明度

	outlineRailWidth = space5  // 会话大纲圆点轨道宽度
	outlineRailInset = edgePad // 会话大纲轨道上下边距，与消息列表上下内边距一致
	outlineDotSize   = 6       // 大纲圆点直径
	outlineDotSlot   = 14      // 单个圆点触发槽高度，零间隙避免扫读死区
	outlineCardWidth = 300     // 大纲预览卡片宽度

	statusDotSize      = 6                   // 状态小圆点直径
	agentBadgeW        = 26                  // 侧栏外部 Agent 定宽代号微标宽度
	agentTitlePillH    = controlHeightSM - 2 // 主区顶栏外部 Agent 胶囊高度
	agentEnvKeyW       = 180                 // 外部 Agent 环境变量键输入框宽度
	agentPopoverW      = 280                 // 外部 Agent 状态浮层宽度
	usagePopoverW      = 240                 // 上下文与订阅用量浮层宽度
	quotaListMaxHeight = 240                 // 订阅额度多分组列表最大高度
	usageBarHeight     = 8                   // 上下文分段进度条高度
	usageBarRadius     = 3                   // 上下文分段圆角
	quotaBarHeight     = 4                   // 订阅剩余额度进度条高度
	usageSwatchSize    = 8                   // 上下文分类图例色块边长
	usageSwatchRadius  = 2                   // 上下文分类图例色块圆角
	usageSegmentGap    = 2                   // 分段进度条相邻段间隙
	usageSegmentMinW   = 4                   // 非零分段最小可见宽度
)

// 界面的字号，单位为 DIP。
const (
	titleSize   = 20 // 页面一级标题、欢迎页标题
	headingSize = 15 // 对话框与分区标题
	bodySize    = 14 // 对话正文、Markdown 正文、用户输入气泡
	uiSize      = 13 // 侧栏行、列表、页签、表单控件、过程步骤摘要
	captionSize = 12 // 时间戳、状态角标、辅助说明、工具栏小字
	codeSize    = 12 // 等宽文字：代码、命令输出、编辑器、终端
)

// monoFamily 是默认的系统等宽字体族。
const monoFamily = "monospace"

// 图标尺寸，单位为 DIP。禁止按控件尺寸比例缩放图标。
const (
	iconXS = 12 // 紧凑行内小图标（如标签页关闭）
	iconSM = 14 // 与小字并排的图标：文件类型、展开箭头、目录
	iconMD = 16 // 按钮与导航入口里的图标
	iconLG = 28 // 空状态里的大图标
)

// 零绑定语义色与自适应阴影：利用 s.Palette 与少量 s.LightDark 对在绘制期解析，避免主题切换触发绑定。
var (
	tokenSurfaceElevated   = s.LightDark(s.Palette.Background, s.Palette.Surface)
	tokenFillSubtle        = s.LightDark(s.Palette.Text.Alpha(0.05), s.Palette.Text.Alpha(0.07))
	tokenFillHover         = s.Palette.SurfaceHover
	tokenFillPressed       = s.Palette.SurfacePressed
	tokenFillSelected      = s.LightDark(s.Palette.Text.Alpha(0.085), s.Palette.Text.Alpha(0.12))
	tokenFillActive        = s.LightDark(s.Palette.Accent.Alpha(0.13), s.Palette.Accent.Alpha(0.18))
	tokenFillDangerSubtle  = s.LightDark(s.Palette.Danger.Alpha(0.13), s.Palette.Danger.Alpha(0.18))
	tokenFillDangerHover   = s.LightDark(s.Palette.Danger.Alpha(0.22), s.Palette.Danger.Alpha(0.28))
	tokenFillDangerPressed = s.LightDark(s.Palette.Danger.Alpha(0.30), s.Palette.Danger.Alpha(0.36))
	tokenBorderSubtle      = s.Palette.Border.Alpha(0.75)
	tokenOutlineDot        = s.LightDark(s.Palette.TextMuted.Alpha(0.35), s.Palette.TextMuted.Alpha(0.45))

	tokenOverlayBackdrop = s.LightDark(s.RGBA(0, 0, 0, 0.30), s.RGBA(0, 0, 0, 0.50))
	tokenCardShadowColor = s.LightDark(s.RGBA(0, 0, 0, 0.06), s.RGBA(0, 0, 0, 0.35))
	tokenPopShadowColor  = s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.45))
	tokenSegShadowColor  = s.LightDark(s.RGBA(0, 0, 0, 0.06), s.Transparent)

	cardShadowAttr      = s.Shadow(s.BoxShadow{Y: 1, Blur: 4, Color: tokenCardShadowColor})
	segmentedShadowAttr = s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: tokenSegShadowColor})
	popoverShadowAttr   = s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: tokenPopShadowColor})

	chevronAnimAttr = ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
		Pose:      true,
	})

	collapsiblePanelAttr = s.Of(
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}}),
		s.Enter(s.Collapse(true)),
		s.Exit(s.Collapse(true)),
	)

	quietListRowStyle = s.Hover(s.Background(tokenFillSubtle))

	selectedFillStyle = s.Of(
		s.Background(tokenFillSelected),
		s.Hover(s.Background(tokenFillSelected)),
		s.Pressed(s.Background(tokenFillSelected)),
	)
	topSubtleBorderStyle = s.Of(s.BorderWidth(1, 0, 0, 0), s.BorderColor(tokenBorderSubtle))
)

// themeConfig 记录会触发窗口主题重建的配置项。
type themeConfig struct {
	palette  string
	uiFont   string
	codeFont string
}

// palette 是一套主题色。强调色分成两个：accent 是实心填充用的，上面放 onAccent 的字；
// accentFg 是文字、图标与链接用的。暗色主题里两者通常不是同一个色。
type palette struct {
	canvas, subtle           s.Color // 主区底色、次级底色（侧栏、用户消息）
	border                   s.Color
	text, muted              s.Color
	accent, accentFg         s.Color
	onAccent                 s.Color // 放在 accent 上的文字
	danger, success, running s.Color
}

// scheme 是一套配色：亮暗两个应用色板、两组终端的 16 色，以及两组代码高亮色。
type scheme struct {
	light, dark             palette
	lightANSI, darkANSI     [16]s.Color
	lightTokens, darkTokens [6]s.Color
}

// activeScheme 是当前配色，只经 useScheme 在主线程改写。
var activeScheme = schemeChoices[schemeIndex(defaultScheme)].scheme

// useScheme 换用 id 对应的配色；不认识时用默认配色。
func useScheme(id string) {
	activeScheme = schemeChoices[schemeIndex(id)].scheme
}

func currentPalette(t *ui.Theme) palette {
	return schemePalette(activeScheme, t.Dark)
}

func schemePalette(sc scheme, dark bool) palette {
	if dark {
		return sc.dark
	}
	return sc.light
}

func schemeTokens(sc scheme, dark bool) [6]s.Color {
	if dark {
		return sc.darkTokens
	}
	return sc.lightTokens
}

// accentFg 是当前主题里文字、图标与淡底用的强调色；实心填充用 t.Accent。
func accentFg(t *ui.Theme) s.Color {
	return currentPalette(t).accentFg
}

// 语义表面与交互态色板：亮暗模式分别校准，确保对比度一致。
func surfaceCanvas(t *ui.Theme) s.Color  { return t.Background }
func surfaceSidebar(t *ui.Theme) s.Color { return t.Surface }
func surfaceElevated(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Surface
	}
	return t.Background
}
func surfaceCode(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.045).Over(t.Background)
	}
	return t.Text.Alpha(0.035).Over(t.Background)
}

func surfaceElevatedAttr() s.Attr {
	return s.Background(tokenSurfaceElevated)
}

func surfaceCodeAttr() s.Attr {
	c := ui.Current()
	return s.Background(func() s.Color { return surfaceCode(c.Theme()) })
}

func accentFgAttr() s.Attr {
	c := ui.Current()
	return s.TextColor(func() s.Color { return accentFg(c.Theme()) })
}

func accentFgBgAttr() s.Attr {
	c := ui.Current()
	return s.Background(func() s.Color { return accentFg(c.Theme()) })
}

func activeFillWhen[C ui.BoolValue](cond C) s.Attr {
	c := ui.Current()
	return s.Dynamic(func() s.Attr {
		if evalBool(cond) {
			return activeFillStyle(c.Theme())
		}
		return s.Attr{}
	})
}

func activeFillStyle(t *ui.Theme) s.Attr {
	bg := fillActive(t)
	hover := fillActiveHover(t)
	return s.Of(
		s.Background(bg),
		s.Hover(s.Background(hover)),
		s.Pressed(s.Background(hover)),
	)
}

func fillSubtle(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.07)
	}
	return t.Text.Alpha(0.05)
}
func fillHover(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.11)
	}
	return t.Text.Alpha(0.08)
}
func fillPressed(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.16)
	}
	return t.Text.Alpha(0.12)
}
func fillActive(t *ui.Theme) s.Color {
	if t.Dark {
		return accentFg(t).Alpha(0.18)
	}
	return accentFg(t).Alpha(0.13)
}
func fillActiveHover(t *ui.Theme) s.Color {
	if t.Dark {
		return accentFg(t).Alpha(0.26)
	}
	return accentFg(t).Alpha(0.20)
}

func segmentedThumbBg(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.14).Over(t.Surface)
	}
	return t.Background
}

func onMediaOverlayBg() s.Color      { return s.RGBA(0, 0, 0, 0.65) }
func onMediaOverlayFg() s.Color      { return s.RGB(255, 255, 255) }
func maskOpaqueColor() s.Color       { return s.RGB(0, 0, 0) }
func bannerBg(color s.Color) s.Color { return color.Alpha(0.12) }
func pillBg(color s.Color) s.Color   { return color.Alpha(0.15) }

func usageColor(t *ui.Theme, used float32) s.Color {
	switch {
	case used >= 0.95:
		return t.Danger
	case used >= 0.80:
		return t.Warning
	default:
		return t.Accent
	}
}

func quotaColor(t *ui.Theme, remaining float32) s.Color {
	switch {
	case remaining <= 0.05:
		return t.Danger
	case remaining <= 0.20:
		return t.Warning
	default:
		return t.Success
	}
}

func contextSegmentColor(t *ui.Theme, kind protocol.ContextSegmentKind) s.Color {
	tok := schemeTokens(activeScheme, t.Dark)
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

func usageTrackColor(t *ui.Theme) s.Color { return fillHover(t) }
func usageReservedColor(t *ui.Theme) s.Color {
	if t.Dark {
		return t.TextMuted.Alpha(0.45)
	}
	return t.TextMuted.Alpha(0.35)
}

func checkerLight(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.08).Over(t.Background)
	}
	return t.Text.Alpha(0.03).Over(t.Background)
}

func checkerDark(t *ui.Theme) s.Color {
	if t.Dark {
		return t.Text.Alpha(0.15).Over(t.Background)
	}
	return t.Text.Alpha(0.08).Over(t.Background)
}

// quietSplit 构造悬停与拖动时不变色的原生分割容器；line 为悬停与拖动时分隔线的颜色。
func quietSplit(
	size *ui.Signal[float32], line func(*ui.Theme) s.Color, first, second func(),
) *ui.SplitElement {
	c := ui.Current()
	outer := ui.NewMemo(func() *ui.Theme { return c.Theme() })
	var sp *ui.SplitElement
	ui.Themed(func() *ui.Theme {
		t := *outer.Get()
		t.Accent = line(&t)
		return &t
	}).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Background(s.Transparent)).Children(func() {
		restore := func(fn func()) func() {
			return func() {
				ui.Themed(outer.Get).
					Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Background(s.Transparent)).
					Children(fn)
			}
		}
		sp = ui.Split(size, restore(first), restore(second))
	})
	return sp
}

// buildTheme 根据指定配色、亮暗模式与界面字体构造完整的 MyGo 主题。
func buildTheme(sc scheme, dark bool, uiFont string) *ui.Theme {
	var t ui.Theme
	if dark {
		t = *ui.DarkTheme()
	} else {
		t = *ui.LightTheme()
	}
	p := schemePalette(sc, dark)
	t.Dark = dark
	t.Background, t.Surface = p.canvas, p.subtle
	t.Border, t.Text, t.TextMuted = p.border, p.text, p.muted
	t.SurfaceHover = fillHover(&t)
	t.SurfacePressed = fillPressed(&t)
	black, white := s.RGB(0, 0, 0), s.RGB(255, 255, 255)
	t.Accent = p.accent
	t.AccentHover, t.AccentPressed = p.accent.Mix(black, 0.1), p.accent.Mix(black, 0.2)
	if dark {
		t.AccentHover, t.AccentPressed = p.accent.Mix(white, 0.12), p.accent.Mix(black, 0.15)
	}
	t.AccentText = p.onAccent
	t.Danger, t.Warning, t.Success = p.danger, p.running, p.success
	t.InactiveAccent = s.Transparent
	t.Selection, t.Focus = p.accent.Alpha(0.25), p.accent
	t.FocusRingWidth, t.FocusRingOffset = 2, 1
	t.Inverse, t.InverseText = p.text, p.canvas
	t.Scrollbar, t.ScrollbarWidth = p.text.Alpha(0.32), 6
	t.Radius, t.Spacing, t.FontSize = radiusSM, space1, uiSize
	t.DisabledOpacity = disabledAlpha
	t.TooltipDelay = 600 * time.Millisecond
	t.Font = uiFont
	return &t
}

// syncWindowTheme 在窗口根视图挂载时注册响应式主题同步，仅在配色、亮暗或字体变更时运行。
func (a *App) syncWindowTheme(mainWindow bool) {
	c := ui.Current()
	ui.Effect(func() {
		cfg := a.themeCfg.Get()
		sc := schemeChoices[schemeIndex(cfg.palette)].scheme
		activeScheme = sc
		c.SetThemes(buildTheme(sc, false, cfg.uiFont), buildTheme(sc, true, cfg.uiFont))
	})
	if !mainWindow {
		return
	}
	ui.Effect(func() {
		cfg := a.themeCfg.Get()
		t := c.Theme()
		sc := activeScheme
		code := codeTheme(t)
		if a.code == nil || *a.code != *code {
			a.code = code
		}
		mdCode := markdownCodeColors(sc)
		linkColor := s.LightDark(schemePalette(sc, false).accentFg, schemePalette(sc, true).accentFg)
		for _, theme := range []*markdown.Theme{a.md.Theme, a.mdNote.Theme, a.mdFile.Theme} {
			if theme == nil {
				continue
			}
			theme.Link = linkColor
			theme.CodeColors = mdCode
			theme.CodeFont = cfg.codeFont
		}
		a.refreshOpenEditorsAndTerminals(t)
	})
}

// codeTheme 是代码与对比的配色。
func codeTheme(t *ui.Theme) *editor.Theme {
	tok, ansi := activeScheme.lightTokens, activeScheme.lightANSI
	if t.Dark {
		tok, ansi = activeScheme.darkTokens, activeScheme.darkANSI
	}
	th := &editor.Theme{
		Background: surfaceCode(t),
		Text:       t.Text,

		LineNumber:        t.TextMuted.Alpha(0.75),
		ActiveLineNumber:  t.Text,
		ActiveLine:        s.RGBA(0, 0, 0, 0.035),
		ActiveLineGutter:  s.RGBA(0, 0, 0, 0.035),
		Selection:         t.Selection,
		InactiveSelection: t.Selection.Alpha(0.55),
		Cursor:            t.Accent,
		MatchingBracket:   s.RGBA(0, 0, 0, 0.3),
		Match:             s.RGBA(255, 200, 0, 0.3),
		CurrentMatch:      s.RGBA(255, 140, 0, 0.45),
		Occurrence:        s.RGBA(0, 0, 0, 0.07),
		IndentGuide:       t.Border.Alpha(0.55),
		ActiveIndentGuide: t.TextMuted.Alpha(0.6),
		WrapGuide:         t.Border.Alpha(0.6),
		Whitespace:        t.TextMuted.Alpha(0.45),

		Error:   t.Danger,
		Warning: t.Warning,
		Info:    accentFg(t),
		Hint:    t.TextMuted,

		Added:    diffColor(t, ansi[2], ansi[10]),
		Deleted:  diffColor(t, ansi[1], ansi[9]),
		Modified: diffColor(t, ansi[4], ansi[12]),
	}
	if t.Dark {
		th.ActiveLine = s.RGBA(255, 255, 255, 0.045)
		th.ActiveLineGutter = th.ActiveLine
		th.MatchingBracket = s.RGBA(255, 255, 255, 0.35)
		th.Match = s.RGBA(255, 210, 60, 0.22)
		th.CurrentMatch = s.RGBA(255, 160, 40, 0.5)
		th.Occurrence = s.RGBA(255, 255, 255, 0.1)
	}
	setTokens(th, t, tok)
	return th
}

// markdownCodeColors 返回亮暗自适应的代码块 token 配色，切换系统外观时已缓存的 Markdown 代码块无需重新分块即可即时跟随。
func markdownCodeColors(sc scheme) *markdown.CodeColors {
	light, dark := schemeTokens(sc, false), schemeTokens(sc, true)
	tok := func(i int) s.Color { return s.LightDark(light[i], dark[i]) }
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

func diffColor(t *ui.Theme, normal, bright s.Color) s.Color {
	if t.Dark && lightness(normal) > lightness(bright) {
		return normal
	}
	return bright
}

func lightness(c s.Color) float32 {
	return 0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)
}

func setTokens(th *editor.Theme, t *ui.Theme, tok [6]s.Color) {
	th.Tokens[editor.TokenText].Color = t.Text
	th.Tokens[editor.TokenVariable].Color = t.Text
	th.Tokens[editor.TokenPunctuation].Color = t.Text
	th.Tokens[editor.TokenEmphasis].Color = t.Text
	th.Tokens[editor.TokenStrong].Color = t.Text
	th.Tokens[editor.TokenKeyword].Color = tok[0]
	th.Tokens[editor.TokenOperator].Color = tok[0]
	th.Tokens[editor.TokenString].Color = tok[1]
	th.Tokens[editor.TokenLink].Color = tok[1]
	th.Tokens[editor.TokenCode].Color = tok[1]
	th.Tokens[editor.TokenInserted].Color = t.Success
	th.Tokens[editor.TokenNumber].Color = tok[2]
	th.Tokens[editor.TokenConstant].Color = tok[2]
	th.Tokens[editor.TokenProperty].Color = tok[2]
	th.Tokens[editor.TokenAttribute].Color = tok[2]
	th.Tokens[editor.TokenEscape].Color = tok[2]
	th.Tokens[editor.TokenHeading].Color = tok[2]
	th.Tokens[editor.TokenFunction].Color = tok[3]
	th.Tokens[editor.TokenMeta].Color = tok[3]
	th.Tokens[editor.TokenType].Color = tok[4]
	th.Tokens[editor.TokenTag].Color = tok[5]
	th.Tokens[editor.TokenRegexp].Color = tok[5]
	th.Tokens[editor.TokenComment].Color = t.TextMuted
	th.Tokens[editor.TokenDeleted].Color = t.Danger
	th.Tokens[editor.TokenInvalid].Color = t.Danger
	th.Tokens[editor.TokenEmphasis].Italic = true
	th.Tokens[editor.TokenStrong].Bold = true
	th.Tokens[editor.TokenHeading].Bold = true
}
