package gui

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

type groupDragValue struct{ cwd string }

type groupDragState struct {
	cwd     string
	restore *bool // 收起前处于展开状态的目录组
	drop    *int  // 松手时的插入位置，拖动结束前目录顺序固定
}

// sessionGroups 保留侧栏的会话导航，拖动时只调整目录组的显示位置。
func (a *App) sessionGroups(c *ui.Context, t *ui.Theme, selected string) bool {
	canDrag := len(a.groups) > 1 && !a.sidebarHidden
	var rows []ui.Element
	if canDrag {
		rows = make([]ui.Element, 0, len(a.groups))
	}
	from, active, folding := -1, false, false
	list := ui.Sidebar(c.Key("session-groups"), &selected, func() {
		for i, g := range a.groups {
			row, dragging, closing := a.group(c, t, g, selected, i == 0, canDrag)
			if g.cwd == a.groupDrag.cwd {
				from, active, folding = i, dragging, closing
			}
			if canDrag {
				rows = append(rows, row)
			}
		}
	}).Grow(1).Padding(4, 8, 4).TrackScroll(&a.sidebarScroll)
	a.keyNav = list.FocusVisible()
	if list.Changed() {
		a.open(selected)
	}
	if !canDrag {
		return false
	}
	source, drag := trackOrderDrag(c, list, dragDown, &a.sidebarScroll,
		func(value groupDragValue) bool { return value.cwd != "" && value.cwd == a.groupDrag.cwd })
	if from < 0 {
		return false
	}
	return a.finishGroupDrag(c, rows, from, t.Space(2), drag, source.cwd != "", active, folding)
}

func (a *App) finishGroupDrag(
	c *ui.Context, rows []ui.Element, from int, spacing float32,
	drag orderDrag, over, active, folding bool,
) bool {
	if drag.dropped && a.groupDrag.drop == nil {
		a.groupDrag.drop = new(drag.gap(rows))
	}
	if folding && (active || a.groupDrag.drop != nil) {
		return false
	}
	changed := false
	if drop := a.groupDrag.drop; drop != nil {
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

// endGroupDrag 恢复拖动前的展开状态，再应用拖动期间收到的列表。
func (a *App) endGroupDrag() bool {
	if restore := a.groupDrag.restore; restore != nil {
		*restore = true
	}
	a.groupDrag = groupDragState{}
	if pending := a.listDuringDrag; pending != nil {
		a.listDuringDrag = nil
		return a.applySessionList(*pending)
	}
	return false
}

func (a *App) moveGroup(from, gap int) bool {
	if gap == from || gap == from+1 {
		return false
	}
	moved := a.groups[from]
	if gap > from {
		gap--
	}
	a.groups = slices.Insert(slices.Delete(a.groups, from, from+1), gap, moved)

	// 只重排可见目录所占的位置，暂时没有会话的目录仍可回到原来的位置。
	visible := make(map[string]bool, len(a.groups))
	for _, g := range a.groups {
		visible[g.cwd] = true
	}
	order := slices.Clone(a.prefs.SessionGroupOrder)
	next := 0
	for i, cwd := range order {
		if visible[cwd] {
			order[i] = a.groups[next].cwd
			next++
		}
	}
	a.prefs.SessionGroupOrder = order
	return true
}
