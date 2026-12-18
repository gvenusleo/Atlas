package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

// segmented 复用 kit.Segmented 画本应用安静的分段控件。
func segmented(
	key, label string, selected *ui.Signal[int], n int, width float32,
	onChange func(), content func(i int), name func(i int) string,
) {
	kit.Segmented(key, label, selected, n, width, controlHeightSM, onChange, content, name)
}

// toggleGroup 画与 segmented 同风格的安静多选切换组，复用原生 ui.ToggleGroup 的焦点与无障碍行为。
func toggleGroup(
	key, label string, values []*ui.Signal[bool], onChange func(),
	name func(i int) string,
) {
	ui.ToggleGroup(func() {
		for i, on := range values {
			item := ui.ToggleBase(on).Key(i).
				Style(kit.SegmentedItemBaseStyle,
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
		kit.SegmentedTrackStyle, s.Wrap(true), s.NoShrink(false), s.Shrink(1), s.MinWidth(0),
	).Label(label)
}
