package kit

import (
	s "github.com/egoist/mygo/style"
)

// 桌面端与移动端共用的静默输入卡、待发队列卡片与状态胶囊尺寸及样式。
const (
	ComposerPad    = Space1 + 2
	ComposerButton = ControlHeightMD + 2
	ThumbSize      = 56
	RemoveSize     = Space5
)

// ComposerActionStyles 封装同一套输入区圆形操作按钮（+、发送、停止）在不同端点尺寸下的样式。
type ComposerActionStyles struct {
	Send         s.Attr
	SendDisabled s.Attr
	Stop         s.Attr
	Image        s.Attr
	ImageEnabled s.Attr
}

// NewComposerActionStyles 按给定按钮边长生成桌面端与移动端一致的圆形输入区操作按钮样式。
func NewComposerActionStyles(size float32) ComposerActionStyles {
	base := s.Of(
		s.Width(size), s.Height(size), s.Padding(0),
		s.Radius(size/2), s.AlignSelf(s.End),
		s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
	)
	imageEnabled := s.Of(
		s.Hover(s.Background(TokenFillHover)),
		s.Pressed(s.Background(TokenFillPressed)),
	)
	return ComposerActionStyles{
		Send: s.Of(
			base,
			s.Background(s.Palette.Accent),
			s.Hover(s.Background(s.Palette.AccentHover)),
			s.Pressed(s.Background(s.Palette.AccentPressed)),
		),
		SendDisabled: s.Of(
			base,
			s.Background(TokenFillSubtle),
		),
		Stop: s.Of(
			base,
			s.Background(TokenFillDangerSubtle),
			s.Hover(s.Background(TokenFillDangerHover)),
			s.Pressed(s.Background(TokenFillDangerPressed)),
		),
		Image:        base,
		ImageEnabled: imageEnabled,
	}
}

// QueuePanelStyle 返回贴合输入卡上缘的附着式待发队列容器样式。
func QueuePanelStyle(inset, pad float32) s.Attr {
	return s.Of(
		s.Margin(0, inset, 0, inset), s.Padding(pad), s.Gap(Space1),
		s.Background(s.Palette.Background), s.BorderColor(s.Palette.Border),
		s.BorderWidth(1, 1, 0, 1), s.Radius(RadiusMD, RadiusMD, 0, 0),
	)
}

var (
	ComposerCardStyle = s.Of(
		s.Radius(RadiusLG), s.Background(s.Palette.Background),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), CardShadowAttr,
	)
	WelcomeTitleStyle = s.Of(
		s.FontSize(TitleSize), s.TextAlign(s.Center),
		s.Padding(0, 0, Space6+Space1, 0),
	)
)
