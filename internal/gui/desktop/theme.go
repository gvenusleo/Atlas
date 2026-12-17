package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// 桌面端复用 kit 的基础视觉常量，并补充桌面窗口与检查器专属尺寸约定，单位为 DIP。
const (
	contentWidth = 720 // 阅读栏的最大宽度
	bubbleWidth  = 680 // 用户消息的最大宽度

	radiusXS = kit.RadiusXS
	radiusSM = kit.RadiusSM
	radiusMD = kit.RadiusMD
	radiusLG = kit.RadiusLG

	space1 = kit.Space1
	space2 = kit.Space2
	space3 = kit.Space3
	space4 = kit.Space4
	space5 = kit.Space5
	space6 = kit.Space6

	controlHeightSM  = kit.ControlHeightSM
	controlHeightMD  = kit.ControlHeightMD
	formRowMinHeight = kit.FormRowMinHeight
	formLabelWidth   = kit.FormLabelWidth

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

	disabledAlpha = kit.DisabledAlpha

	outlineRailWidth = space5  // 会话大纲圆点轨道宽度
	outlineRailInset = edgePad // 会话大纲轨道上下边距，与消息列表上下内边距一致
	outlineDotSize   = 6       // 大纲圆点直径
	outlineDotSlot   = 14      // 单个圆点触发槽高度，零间隙避免扫读死区
	outlineCardWidth = 300     // 大纲预览卡片宽度

	statusDotSize      = kit.StatusDotSize
	agentTitlePillH    = controlHeightSM - 2 // 主区顶栏外部 Agent 胶囊高度
	agentEnvKeyW       = 180                 // 外部 Agent 环境变量键输入框宽度
	agentPopoverW      = 280                 // 外部 Agent 状态浮层宽度
	usagePopoverW      = 240                 // 上下文与订阅用量浮层宽度
	quotaListMaxHeight = 240                 // 订阅额度多分组列表最大高度
	usageBarHeight     = kit.UsageBarHeight
	usageBarRadius     = kit.UsageBarRadius
	quotaBarHeight     = kit.QuotaBarHeight
	usageSwatchSize    = kit.UsageSwatchSize
	usageSwatchRadius  = kit.UsageSwatchRadius
	usageSegmentGap    = kit.UsageSegmentGap
	usageSegmentMinW   = kit.UsageSegmentMinW

	titleSize   = kit.TitleSize
	headingSize = kit.HeadingSize
	bodySize    = kit.BodySize
	uiSize      = kit.UISize
	captionSize = kit.CaptionSize
	codeSize    = kit.CodeSize

	monoFamily    = kit.MonoFamily
	defaultScheme = kit.DefaultScheme

	iconXS = kit.IconXS
	iconSM = kit.IconSM
	iconMD = kit.IconMD
	iconLG = kit.IconLG
)

type (
	themeConfig    = kit.ThemeConfig
	codeThemeKey   = kit.CodeThemeKey
	palette        = kit.Palette
	scheme         = kit.Scheme
	schemeChoice   = kit.SchemeChoice
	mermaidLayouts = kit.MermaidLayouts
	mermaidLayout  = kit.MermaidLayout
)

var (
	schemeChoices          = kit.SchemeChoices
	tokenSurfaceElevated   = kit.TokenSurfaceElevated
	tokenSurfaceCode       = kit.TokenSurfaceCode
	tokenSegmentedThumb    = kit.TokenSegmentedThumb
	tokenFillSubtle        = kit.TokenFillSubtle
	tokenFillHover         = kit.TokenFillHover
	tokenFillPressed       = kit.TokenFillPressed
	tokenFillSelected      = kit.TokenFillSelected
	tokenFillActive        = kit.TokenFillActive
	tokenFillActiveHover   = kit.TokenFillActiveHover
	tokenFillDangerSubtle  = kit.TokenFillDangerSubtle
	tokenFillDangerHover   = kit.TokenFillDangerHover
	tokenFillDangerPressed = kit.TokenFillDangerPressed
	tokenBorderSubtle      = kit.TokenBorderSubtle
	tokenOutlineDot        = kit.TokenOutlineDot
	tokenUsageReserved     = kit.TokenUsageReserved

	tokenOverlayBackdrop = kit.TokenOverlayBackdrop
	tokenCardShadowColor = kit.TokenCardShadowColor
	tokenPopShadowColor  = kit.TokenPopShadowColor
	tokenSegShadowColor  = kit.TokenSegShadowColor

	cardShadowAttr       = kit.CardShadowAttr
	segmentedShadowAttr  = kit.SegmentedShadowAttr
	popoverShadowAttr    = kit.PopoverShadowAttr
	chevronAnimAttr      = kit.ChevronAnimAttr
	collapsiblePanelAttr = kit.CollapsiblePanelAttr
	quietListRowStyle    = kit.QuietListRowStyle
	activeFillStyle      = kit.ActiveFillStyle
	selectedFillStyle    = kit.SelectedFillStyle
	topSubtleBorderStyle = kit.TopSubtleBorderStyle

	schemeByID              = kit.SchemeByID
	schemeIndex             = kit.SchemeIndex
	schemePalette           = kit.SchemePalette
	schemeTokens            = kit.SchemeTokens
	onMediaOverlayBg        = kit.OnMediaOverlayBg
	onMediaOverlayFg        = kit.OnMediaOverlayFg
	maskOpaqueColor         = kit.MaskOpaqueColor
	bannerBg                = kit.BannerBg
	pillBg                  = kit.PillBg
	usageColor              = kit.UsageColor
	quotaColor              = kit.QuotaColor
	contextSegmentColor     = kit.ContextSegmentColor
	contextSegmentDrawColor = kit.ContextSegmentDrawColor
	checkerLight            = kit.CheckerLight
	checkerDark             = kit.CheckerDark
	buildTheme              = kit.BuildTheme
	codeTheme               = kit.CodeTheme
	canvasCodeTheme         = kit.CanvasCodeTheme
	markdownCodeColors      = kit.MarkdownCodeColors
)

func (a *App) currentScheme() scheme {
	return schemeByID(a.themeCfg.Get().Palette)
}

func (a *App) peekScheme() scheme {
	return schemeByID(a.themeCfg.Peek().Palette)
}

func (a *App) codeThemeKey() codeThemeKey {
	cfg := a.themeCfg.Get()
	return codeThemeKey{Palette: cfg.Palette, CodeFont: cfg.CodeFont}
}

func (a *App) peekCodeThemeKey() codeThemeKey {
	cfg := a.themeCfg.Peek()
	return codeThemeKey{Palette: cfg.Palette, CodeFont: cfg.CodeFont}
}

func (a *App) codeFontFamily() string {
	return a.themeCfg.Get().CodeFont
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

// listTooltipScope 包裹长列表区域，禁用连续悬停时的 Tooltip 预热瞬弹，每次悬停均完整等待延迟。
func listTooltipScope(fn func()) {
	c := ui.Current()
	ui.Themed(func() *ui.Theme {
		t := *c.Theme()
		t.TooltipWarm = -1
		return &t
	}).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Background(s.Transparent)).Children(fn)
}

// syncWindowTheme 在窗口根视图挂载时注册响应式主题同步，仅在对应配置变更时刷新。
func (a *App) syncWindowTheme(mainWindow bool) {
	c := ui.Current()
	ui.Effect(func() {
		cfg := a.themeCfg.Get()
		sc := schemeByID(cfg.Palette)
		c.SetThemes(buildTheme(sc, false, cfg.UIFont), buildTheme(sc, true, cfg.UIFont))
	})
	if !mainWindow {
		return
	}
	applyCode := func(k codeThemeKey) {
		sc := schemeByID(k.Palette)
		mdCode := markdownCodeColors(sc)
		for _, theme := range []*markdown.Theme{a.md.Theme, a.mdNote.Theme, a.mdFile.Theme} {
			if theme == nil {
				continue
			}
			theme.Link = s.Palette.Accent
			theme.CodeColors = mdCode
			theme.CodeFont = k.CodeFont
		}
		a.refreshOpenEditorsAndTerminals(sc)
	}
	applyCode(a.peekCodeThemeKey())
	ui.Watch(a.codeThemeKey, func(k, _ codeThemeKey) { applyCode(k) })
	// MyGo 独立 editor.View 在亮暗切换重绘时未更新滚动条样式（followTheme 仅重解 ed.theme），
	// 此处仅在 Dark 变化时触发轻量 Refresh 以同步滚动条外观。
	ui.Watch(func() bool { return c.Theme().Dark }, func(_, _ bool) {
		a.refreshOpenEditorScrollbars()
	})
}
