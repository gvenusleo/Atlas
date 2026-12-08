package gui

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

type groupDragValue struct{ key string }

type groupDragState struct {
	key     string
	drop    *int // 松手时的插入位置，拖动结束前目录顺序固定
	emptied map[string]bool
}

// sessionGroups 保留侧栏的会话导航，拖动时只调整目录组的显示位置。
func (a *App) sessionGroups(c *ui.Context, t *ui.Theme, selected string) bool {
	canDrag := len(a.nav.groups) > 1 && !a.nav.hidden
	var rows []ui.Element
	if canDrag {
		rows = make([]ui.Element, 0, len(a.nav.groups))
	}
	from, active, folding := -1, false, false
	list := ui.Sidebar(c.Key("session-groups"), &selected, func() {
		for i, g := range a.nav.groups {
			row, dragging, closing := a.group(c, t, g, selected, i == 0, canDrag)
			if g.key == a.nav.drag.key {
				from, active, folding = i, dragging, closing
			}
			if canDrag {
				rows = append(rows, row)
			}
		}
	}).Grow(1).Padding(space1, space2, space1).TrackScroll(&a.nav.scroll)
	a.nav.keyNav = list.FocusVisible()
	if list.Changed() {
		a.open(selected)
	}
	a.handleSessionListShortcuts(list, selected)
	if !canDrag {
		return false
	}
	source, drag := trackOrderDrag(c, list, dragDown, &a.nav.scroll,
		func(value groupDragValue) bool { return value.key != "" && value.key == a.nav.drag.key })
	if from < 0 {
		return false
	}
	return a.finishGroupDrag(c, rows, from, t.Space(2), drag, source.key != "", active, folding)
}

func (a *App) finishGroupDrag(
	c *ui.Context, rows []ui.Element, from int, spacing float32,
	drag orderDrag, over, active, folding bool,
) bool {
	if drag.dropped && a.nav.drag.drop == nil {
		a.nav.drag.drop = new(drag.gap(rows))
	}
	if folding && (active || a.nav.drag.drop != nil) {
		return false
	}
	changed := false
	if drop := a.nav.drag.drop; drop != nil {
		changed = a.moveGroup(from, *drop)
	} else if active {
		if over {
			drag.preview(rows, from, spacing)
		}
		return false
	}
	added := a.endGroupDrag()
	c.Services().Invalidate()
	return changed || added
}

// endGroupDrag 结束临时收起，再应用拖动期间收到的列表。
func (a *App) endGroupDrag() bool {
	emptied := a.nav.drag.emptied
	a.nav.drag = groupDragState{}
	if pending := a.nav.duringDrag; pending != nil {
		a.nav.duringDrag = nil
		return a.applySessionList(*pending, emptied)
	}
	return false
}

func (a *App) moveGroup(from, gap int) bool {
	if gap == from || gap == from+1 {
		return false
	}
	moved := a.nav.groups[from]
	if gap > from {
		gap--
	}
	a.nav.groups = slices.Insert(slices.Delete(a.nav.groups, from, from+1), gap, moved)

	// 只重排可见目录所占的位置，暂时没有会话的目录仍可回到原来的位置。
	visible := make(map[string]bool, len(a.nav.groups))
	for _, g := range a.nav.groups {
		visible[g.key] = true
	}
	order := slices.Clone(a.prefs.SessionGroupOrder)
	next := 0
	for i, key := range order {
		if visible[key] {
			order[i] = a.nav.groups[next].key
			next++
		}
	}
	a.prefs.SessionGroupOrder = order
	return true
}

func (a *App) handleSessionListShortcuts(list ui.Element, selected string) {
	if selected == "" {
		return
	}
	if list.Shortcut(0, ui.KeyEnter) {
		a.open(selected)
		a.focusComposer()
		return
	}
	if list.Shortcut(ui.Cmd, ui.KeyBackspace) || list.Shortcut(ui.Cmd, ui.KeyDelete) {
		a.askDeleteSessionByID(selected)
		return
	}
	if list.Shortcut(ui.Cmd, ui.KeyR) || list.Shortcut(0, ui.KeyF2) {
		for _, info := range a.nav.infos {
			if info.SessionID == selected {
				if info.AgentID != "" && !info.Capabilities.Rename {
					return
				}
				a.dialog.renameID, a.dialog.renameText, a.dialog.renameOpen =
					info.SessionID, info.Title, true
				return
			}
		}
	}
}
