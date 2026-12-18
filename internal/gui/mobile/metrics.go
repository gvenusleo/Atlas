package mobile

import (
	s "github.com/egoist/mygo/style"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// 移动端专属排版与触控标尺（单位：DIP）。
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

	mTopBarHeight  = 52 // 移动端顶栏高度
	mTouchTarget   = 44 // 图标按钮触控热区边长
	mRowHeight     = 48 // 标准列表与设置行高
	mDrawerRowH    = 46 // 抽屉内会话与新建行高
	mPillHeight    = 32 // 输入区底部环境胶囊高度
	mComposerBtn   = 36 // 输入卡 `+` 与发送/停止圆按钮直径
	mSegmentHeight = 42 // 分段选择按钮高度
	mButtonHeight  = 44 // 表单主操作按钮高度
	mListFadeH     = 16 // 对话列表上下边缘渐隐高度
	mRunningSize   = 18 // 抽屉行尾脉动环与状态点槽位边长
)

var (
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
		s.Height(mPillHeight), s.Gap(kit.Space1+2), s.Align(s.Center),
		s.Padding(0, kit.Space2+2), s.Radius(kit.RadiusMD),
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

	mAgentTitlePillStyle = s.Of(
		s.Height(26), s.Padding(0, kit.Space2), s.Radius(kit.RadiusSM),
		s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true),
		s.Background(kit.TokenFillSubtle),
	)
)
