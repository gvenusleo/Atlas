package gui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// outlineTree 画一棵用本应用样式的树：children 返回目录的子项、文件为 nil，item 画一行箭头
// 之后的内容，chosen 是选中的条目。
func outlineTree(
	c *ui.Context, t *ui.Theme, tree *ui.OutlineState[string], chosen *ui.Selection[string],
	roots []string, children func(string) []string, item func(string),
) ui.Element {
	tree.List.Selection = chosen
	// 右键菜单直接作用于目标行，选中项变化会触发文件预览或更改对比。
	tree.List.MenuKeepsSelection = true
	tree.Indent = treeIndent
	var el ui.Element
	quietRows(c, t, func() {
		el = ui.Outline(c, tree, roots, children, item).Grow(1).Padding(space1, space2, space2)
	})
	return el
}

// treeToggle 是标签栏左端的文件树开关；文件树显示时用强调色标出。
func treeToggle(c *ui.Context, t *ui.Theme, hidden *bool) {
	shown := !*hidden
	btn := ui.ToggleBase(c, &shown).Size(barButton, barButton).Radius(radiusSM).
		Label("文件树").Tooltip("文件树")
	color := t.TextMuted
	switch {
	case shown && btn.Hovered():
		btn.Background(fillActiveHover(t))
		color = accentFg(t)
	case shown:
		btn.Background(fillActive(t))
		color = accentFg(t)
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() { *hidden = !*hidden })
	btn.Children(func() { ui.Icon(c, listIcon).FontSize(iconMD).TextColor(color) })
}

// treeItem 是树里一行箭头之后的内容的容器，leaf 为真时左移以对齐父级目录箭头位置。
func treeItem(c *ui.Context, t *ui.Theme, leaf bool) ui.Element {
	row := ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1).KeepFocus()
	if leaf {
		row.Margin(0, 0, 0, -(space4 + space1))
	}
	return row
}

// filePrefix 将缩进与折叠箭头放在同一个容器里，支持目录与文件树共用。
func filePrefix(c *ui.Context, t *ui.Theme, r ui.OutlineRow) ui.Element {
	prefix := ui.Row(c.Key("prefix")).AlignItems(ui.Center).
		Padding(space1, space1, space1, space2+float32(r.Depth)*treeIndent)
	prefix.Children(func() {
		arrow := r.Arrow().Size(space4, space4).Center()
		if r.Branch {
			turn := float32(0)
			if r.Open {
				turn = 90
			}
			turn = arrow.AnimateTo("open", turn, ui.Animation{Duration: 150 * time.Millisecond})
			arrow.Children(func() {
				ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Rotate(turn)
			})
		}
	})
	return prefix
}

// chooseDir 选中目录 dir 并展开或收起它。
func chooseDir(chosen, open *ui.Selection[string], dir string) {
	chosen.Clear()
	chosen.Add(dir)
	if open.Has(dir) {
		open.Remove(dir)
	} else {
		open.Add(dir)
	}
}
