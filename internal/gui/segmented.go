package gui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	segmentedTrackStyle = s.Of(
		s.Gap(2), s.Padding(2), s.Radius(radiusSM),
		s.Background(tokenFillSubtle),
		s.BorderWidth(1), s.BorderColor(tokenBorderSubtle),
	)
	segmentedItemBaseStyle = s.Of(
		s.Align(s.Center), s.Justify(s.Center), s.Gap(space1),
		s.Radius(radiusXS), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(tokenFillHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(tokenFillPressed), s.TextColor(s.Palette.Text)),
		s.Checked(segmentedShadowAttr, s.TextColor(s.Palette.Text)),
	)
)

// segmented 画本应用安静的分段控件：细边框淡底轨道配高对比滑块，支持放进画布或设置卡片。
// width 不为 0 时每一项定宽，并在悬停时给出名称，用于只有图标的项；为 0 时项按内容撑开。
func segmented(
	key, label string, selected *ui.Signal[int], n int, width float32,
	onChange func(), content func(i int), name func(i int) string,
) {
	c := ui.Current()
	seg := ui.SegmentedBase(selected)
	seg.Group.Key(key).Style(segmentedTrackStyle).Label(label)
	if onChange != nil {
		seg.Group.OnChange(onChange)
	}
	thumbChecked := s.Dynamic(func() s.Attr {
		return s.Checked(s.Background(segmentedThumbBg(c.Theme())))
	})
	seg.Group.Children(func() {
		for i := range n {
			item := seg.Segment().Style(segmentedItemBaseStyle, thumbChecked).Label(name(i))
			if width > 0 {
				item.Style(s.Width(width), s.Height(controlHeightSM)).Tooltip(name(i))
			} else {
				item.Style(s.Height(controlHeightSM), s.Padding(0, space3))
			}
			item.Children(func() { content(i) })
		}
	})
}

// toggleGroup 画与 segmented 同风格的安静多选切换组，复用原生 ui.ToggleGroup 的焦点与无障碍行为。
func toggleGroup(
	key, label string, values []*ui.Signal[bool], onChange func(),
	name func(i int) string,
) {
	c := ui.Current()
	thumbChecked := s.Dynamic(func() s.Attr {
		return s.Checked(s.Background(segmentedThumbBg(c.Theme())))
	})
	ui.ToggleGroup(func() {
		for i, on := range values {
			item := ui.ToggleBase(on).Key(i).
				Style(segmentedItemBaseStyle, thumbChecked,
					s.Height(controlHeightSM), s.Padding(0, space2)).
				Label(name(i))
			if onChange != nil {
				item.OnChange(onChange)
			}
			item.Children(func() {
				ui.Text(name(i)).Style(s.FontSize(uiSize), s.SingleLine(true))
			})
		}
	}).Key(key).Style(
		segmentedTrackStyle, s.Wrap(true), s.NoShrink(false), s.Shrink(1), s.MinWidth(0),
	).Label(label)
}
