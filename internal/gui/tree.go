package gui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	treeToggleBaseStyle = s.Of(
		s.Width(barButton), s.Height(barButton), s.Radius(radiusSM),
		s.Justify(s.Center), s.Align(s.Center),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	outlineRowStyle = s.Of(s.Gap(0), s.Padding(0, 6, 0, 0), quietListRowStyle)
)

// outlineTree 画一棵用本应用样式的树：children 返回目录的子项、文件为 nil，
// row 画一行箭头之后的内容，chosen 是选中的条目。
func outlineTree[V ui.ListValue[string]](
	roots V, open *ui.Set[string], chosen *ui.Signal[string],
	children func(string) []string,
	row func(item string, r ui.TreeRow),
) *ui.TreeElement[string, string] {
	tree := ui.Tree(roots, func(item string) string { return item }, children, row).
		Expanded(open).
		Select(chosen).
		MenuKeepsSelection().
		Indent(treeIndent).
		Prefix(filePrefix)
	tree.SelectionColor(tokenFillSelected).
		SelectionTextColor(s.Palette.Text).
		RowStyle(outlineRowStyle)
	tree.Style(s.Grow(1), s.Padding(space1, space2, space2, space2))
	return tree
}

// treeRowIndex 返回 target 在已展开树节点中的可见行索引，不可见时返回 -1。
func treeRowIndex(
	roots []string, open *ui.Set[string], children func(string) []string, target string,
) int {
	idx := 0
	var walk func([]string) int
	walk = func(items []string) int {
		for _, item := range items {
			if item == target {
				return idx
			}
			idx++
			if open.PeekHas(item) {
				if kids := children(item); len(kids) > 0 {
					if found := walk(kids); found >= 0 {
						return found
					}
				}
			}
		}
		return -1
	}
	return walk(roots)
}

// treeToggle 是标签栏左端的文件树开关；文件树显示时用强调色标出。
func treeToggle(hidden *ui.Signal[bool]) {
	c := ui.Current()
	shown := func() bool { return !hidden.Get() }
	ui.ButtonBase().Role(ui.RoleToggleButton).Checked(shown).
		Style(treeToggleBaseStyle).
		Style(activeFillWhen(shown)).
		Label("文件树").Tooltip("文件树").
		OnClick(func() { hidden.Set(!hidden.Peek()) }).
		Children(func() {
			ui.Icon(listIcon).Style(s.FontSize(iconMD), s.TextColor(func() s.Color {
				if shown() {
					return accentFg(c.Theme())
				}
				return s.Palette.TextMuted
			}))
		})
}

// treeItem 是树里一行箭头之后的内容的容器，leaf 为真时左移以对齐父级目录箭头位置。
func treeItem(leaf bool) ui.Element {
	row := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1))
	if leaf {
		row.Style(s.Margin(0, 0, 0, -(space4 + space1)))
	}
	return row
}

// filePrefix 将缩进与折叠箭头放在同一个容器里，支持目录与文件树共用。
func filePrefix(r ui.TreeRow) {
	ui.Row().Key("prefix").Style(
		s.Align(s.Center), s.NoShrink(true),
		s.Padding(space1, space1, space1, space2+float32(r.Depth())*treeIndent),
	).Children(func() {
		arrow := r.Arrow().Style(
			s.Width(space4), s.Height(space4), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center),
		)
		if r.HasChildren() {
			arrow.Children(func() {
				ui.Icon(chevronIcon).Style(
					s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), chevronAnimAttr,
					s.Rotate(func() float32 {
						if r.Expanded() {
							return 90
						}
						return 0
					}),
				)
			})
		}
	})
}

// chooseDir 选中目录 dir 并展开或收起它。
func chooseDir(chosen *ui.Signal[string], open *ui.Set[string], dir string) {
	chosen.Set(dir)
	if open.Has(dir) {
		open.Delete(dir)
	} else {
		open.Add(dir)
	}
}
