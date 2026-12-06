package gui

import "github.com/egoist/mygo/ui"

// segmented 画本应用安静的分段控件：槽是淡底，选中的一项是主区底色，悬停或按下有层次反馈。
// width 不为 0 时每一项定宽，并在悬停时给出名称，用于只有图标的项；为 0 时项按内容撑开。
func segmented(
	c *ui.Context, t *ui.Theme, key, label string, selected *int, n int, width float32,
	onChange func(), content func(i int, color ui.Color), name func(i int) string,
) {
	seg := ui.SegmentedBase(c.Key(key), selected, n)
	seg.Track.Gap(2).Padding(2).Radius(radiusSM).Background(fillSubtle(t)).Label(label).
		OnChange(onChange)
	seg.Track.Children(func() {
		for i := range n {
			item := seg.Segment(i).Radius(radiusSM).Label(name(i))
			if width > 0 {
				item.Size(width, controlHeightSM).Tooltip(name(i))
			} else {
				item.Height(controlHeightSM).Padding(0, space3)
			}
			color := t.TextMuted
			switch {
			case i == *selected:
				item.Background(surfaceCanvas(t))
				color = t.Text
			case item.Pressed():
				item.Background(fillPressed(t))
			case item.Hovered():
				item.Background(fillHover(t))
			}
			item.Children(func() { content(i, color) })
		}
	})
}
