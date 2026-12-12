package gui

import "github.com/egoist/mygo/ui"

// segmented 画本应用安静的分段控件：细边框淡底轨道配高对比滑块，支持放进画布或设置卡片。
// width 不为 0 时每一项定宽，并在悬停时给出名称，用于只有图标的项；为 0 时项按内容撑开。
func segmented(
	c *ui.Context, t *ui.Theme, key, label string, selected *int, n int, width float32,
	onChange func(), content func(i int, color ui.Color), name func(i int) string,
) {
	seg := ui.SegmentedBase(c.Key(key), selected, n)
	seg.Track.Gap(2).Padding(2).Radius(radiusSM).Background(fillSubtle(t)).
		Border(1, borderSubtle(t)).Label(label).OnChange(onChange)
	seg.Track.Children(func() {
		for i := range n {
			item := seg.Segment(i).AlignItems(ui.Center).Justify(ui.Center).Gap(space1).
				Radius(radiusXS).Label(name(i))
			if width > 0 {
				item.Size(width, controlHeightSM).Tooltip(name(i))
			} else {
				item.Height(controlHeightSM).Padding(0, space3)
			}
			color := t.TextMuted
			switch {
			case i == *selected:
				applySegmentedShadow(item.Background(segmentedThumbBg(t)), t)
				color = t.Text
			case item.Pressed():
				item.Background(fillPressed(t))
				color = t.Text
			case item.Hovered():
				item.Background(fillHover(t))
				color = t.Text
			}
			item.Children(func() { content(i, color) })
		}
	})
}

// toggleGroup 画与 segmented 同风格的安静多选切换组，复用原生 ui.ToggleGroup 的焦点与无障碍行为。
func toggleGroup(
	c *ui.Context, t *ui.Theme, key, label string, values []bool, onChange func(),
	name func(i int) string,
) {
	ui.ToggleGroup(c.Key(key), func() {
		for i := range values {
			on := &values[i]
			item := ui.ToggleBase(c.Key(i), on).AlignItems(ui.Center).Justify(ui.Center).
				Height(controlHeightSM).Padding(0, space2).Radius(radiusXS).Label(name(i))
			if onChange != nil {
				item.OnChange(onChange)
			}
			color := t.TextMuted
			switch {
			case *on:
				applySegmentedShadow(item.Background(segmentedThumbBg(t)), t)
				color = t.Text
			case item.Pressed():
				item.Background(fillPressed(t))
				color = t.Text
			case item.Hovered():
				item.Background(fillHover(t))
				color = t.Text
			}
			item.Children(func() {
				ui.Text(c, name(i)).FontSize(uiSize).TextColor(color).SingleLine()
			})
		}
	}).Wrap().Shrink(1).MinWidth(0).Gap(2).Padding(2).Radius(radiusSM).Background(fillSubtle(t)).
		Border(1, borderSubtle(t)).Label(label)
}
