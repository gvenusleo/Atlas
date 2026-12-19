package mobile

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// 移动端专属排版与触控标尺（单位：DIP，严格对齐 4px 基准）。
// 桌面端由 kit 统一维持紧凑鼠标尺寸，移动端在此放大字号、间距与可点热区。
const (
	mTitleSize   = 24 // 欢迎页主标题
	mHeadingSize = 17 // 顶栏与分区标题
	mBodySize    = 15 // 对话正文、输入框与主文本
	mUISize      = 15 // 列表项、按钮与设置项文本
	mCaptionSize = 13 // 时间戳、副标题与环境胶囊
	mCodeSize    = 13 // 代码块与等宽文本

	mIconSM = 16 // 胶囊与次级列表图标
	mIconMD = 20 // 顶栏与导航入口图标
	mIconLG = 24 // 引导与空态图标

	mTopBarHeight      = 52  // 移动端顶栏高度
	mTouchTarget       = 44  // 图标按钮触控热区边长
	mRowHeight         = 48  // 标准列表与设置行高
	mDrawerRowH        = 48  // 抽屉内会话与新建行高
	mGroupHeaderH      = 36  // 抽屉目录组头最小高度
	mSlotIconBox       = 28  // 抽屉入口与设置行图标槽边长
	mPillHeight        = 32  // 输入区底部环境胶囊高度
	mComposerBtn       = 36  // 输入卡 `+` 与发送/停止圆按钮直径
	mSegmentHeight     = 40  // 分段选择与次级操作按钮高度
	mButtonHeight      = 44  // 表单主操作按钮与主输入框高度
	mInputHeight       = 40  // 搜索框与紧凑表单按钮高度
	mCompactBtnH       = 36  // 横幅、浮层顶栏与待发队列紧凑按钮高度
	mBannerCloseSize   = 32  // 横幅关闭与队列移除小按钮边长
	mJumpBtnSize       = 40  // 回到最新浮动圆按钮直径
	mListFadeH         = 16  // 对话列表上下边缘渐隐高度
	mRunningSize       = 20  // 抽屉行尾脉动环与状态点槽位边长
	mSwitchW           = 48  // 移动端布尔开关轨道宽度
	mSwitchH           = 28  // 移动端布尔开关轨道高度
	mThumbPlaceholderW = 100 // 图片加载占位宽
	mThumbPlaceholderH = 76  // 图片加载占位高
	mThumbMaxUser      = 220 // 用户图片缩略图最大边长
	mThumbMaxAssistant = 320 // 助手图片缩略图最大边长
	mPreviewMinEdge    = 120 // 大图预览最小边长下限
	mQueueMaxH         = 180 // 待发队列最大滚动高度
)

const (
	mBootGracePeriod = 250 * time.Millisecond // 冷启动读凭据与首连宽限期，避免快连时闪现引导页
	mLoadingDelay    = 150 * time.Millisecond // 短耗时加载延迟阈值，避免局域网快响应闪现旋转环
)

var (
	mOverlayFadeAnim = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}
	mPageFadeAttr    = s.Of(
		ui.Animate(&ui.Transition{Animation: kit.ActionFadeIn, Opacity: true}),
		s.Enter(s.Opacity(0)),
	)
	mPageCrossfadeAttr = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    mOverlayFadeAnim,
			ExitDuration: 140 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Opacity:      true,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	mToastAnimAttr = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 120 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Opacity:      true, Pose: true,
		}),
		s.Enter(s.Opacity(0), s.Y(-8), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Y(-6), s.Scale(0.97)),
	)

	mButtonMetrics = kit.ButtonMetrics{
		Height:   mButtonHeight,
		PadX:     kit.Space4,
		Radius:   kit.RadiusMD,
		Gap:      kit.Space2,
		FontSize: mUISize,
		IconSize: mIconSM,
	}
	mSegmentButtonMetrics = kit.ButtonMetrics{
		Height:   mSegmentHeight,
		PadX:     kit.Space4,
		Radius:   kit.RadiusMD,
		Gap:      kit.Space2,
		FontSize: mUISize,
		IconSize: mIconSM,
	}
	mCompactButtonMetrics = kit.ButtonMetrics{
		Height:   mCompactBtnH,
		PadX:     kit.Space3,
		Radius:   kit.RadiusMD,
		Gap:      kit.Space1,
		FontSize: mCaptionSize,
		IconSize: kit.IconSM,
	}

	mIconButtonStyle = s.Of(
		s.Width(mTouchTarget), s.Height(mTouchTarget), s.Radius(kit.RadiusMD),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	)

	mComposerActions           = kit.NewComposerActionStyles(mComposerBtn)
	mComposerSendStyle         = mComposerActions.Send
	mComposerSendDisabledStyle = mComposerActions.SendDisabled
	mComposerStopStyle         = mComposerActions.Stop
	mComposerImageBtnStyle     = mComposerActions.Image
	mComposerImageEnabledStyle = mComposerActions.ImageEnabled

	mStatusPillStyle = s.Of(
		s.Height(mPillHeight), s.Gap(kit.Space1), s.Align(s.Center),
		s.Padding(0, kit.Space2), s.Radius(kit.RadiusMD), s.Overflow(s.Clip),
		s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	)

	mUsageBtnStyle = s.Of(
		s.Width(mPillHeight), s.Height(mPillHeight), s.Radius(mPillHeight/2),
		s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	)

	mCardGroupStyle = s.Of(
		s.Width(s.Fill), s.Radius(kit.RadiusLG), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle), s.Overflow(s.Clip),
	)

	mSheetRowStyle = s.Of(
		s.Width(s.Fill), s.MinHeight(mRowHeight), s.Padding(kit.Space2, kit.Space4),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space3),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	)

	mSectionTitleStyle = s.Of(
		s.Padding(0, kit.Space1), s.FontSize(mCaptionSize),
		s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
	)

	mMediaOverlayBtnStyle = s.Of(
		s.Height(mCompactBtnH), s.Padding(0, kit.Space4), s.Radius(mCompactBtnH/2),
		s.Background(kit.OnMediaOverlayBg()), s.TextColor(kit.OnMediaOverlayFg()),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Opacity(0.9)), s.Pressed(s.Opacity(0.75)),
	)

	mPaletteCardExtraStyle = s.Of(
		s.BorderColor(kit.TokenBorderSubtle),
		s.Background(s.Palette.Surface),
	)
)
