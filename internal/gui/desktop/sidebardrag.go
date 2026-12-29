package desktop

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type groupDragValue struct{ key string }

type groupDragState struct {
	key     string
	emptied map[string]bool
}

// sessionGroups 保留侧栏的会话导航，支持目录分组拖拽排序。
func (a *App) sessionGroups() {
	selectedSel := ui.NewSelector(a.nav.selectedSig)
	groupKeys := ui.NewMemoFunc(func() []string {
		a.nav.rev.Get()
		out := make([]string, len(a.nav.sections))
		for i, g := range a.nav.sections {
			out[i] = g.Key
		}
		return out
	}, slices.Equal)
	list := ui.Sidebar(a.nav.selectedSig, func() {
		ui.For(groupKeys, func(k string) string { return k }, func(k string) {
			a.groupView(k, selectedSel)
		})
	}).Key("session-groups").Ref(&a.nav.listEl).
		Style(s.Grow(1), s.MinHeight(0), s.NoShrink(false), s.Shrink(1),
			s.Padding(space1, space2, space1, space2)).
		TrackScroll(a.nav.scroll).
		OnChange(func() {
			if id := a.nav.selectedSig.Peek(); id != "" {
				a.open(id)
			}
		})
	a.bindSessionListShortcuts(list)
}

func (a *App) bindGroupDrop(section ui.Element, targetKey string) {
	section.OnDragOver(func(v groupDragValue, over bool) {
		if v.key == "" || v.key == targetKey {
			return
		}
		if over {
			a.nav.dragOverKey.Set(targetKey)
			from := slices.IndexFunc(a.nav.groups, func(g group) bool { return g.key == v.key })
			to := slices.IndexFunc(a.nav.groups, func(g group) bool { return g.key == targetKey })
			a.nav.dragOverAfter.Set(from >= 0 && to > from)
		} else if a.nav.dragOverKey.Peek() == targetKey {
			a.nav.dragOverKey.Set("")
		}
	}).OnDrop(func(v groupDragValue, _ ui.Point) {
		if v.key == "" || v.key == targetKey {
			return
		}
		from := slices.IndexFunc(a.nav.groups, func(g group) bool { return g.key == v.key })
		to := slices.IndexFunc(a.nav.groups, func(g group) bool { return g.key == targetKey })
		if from < 0 || to < 0 {
			return
		}
		gap := to
		if to > from {
			gap = to + 1
		}
		changed := a.moveGroup(from, gap)
		added := a.endGroupDrag()
		if changed || added {
			a.saveSessionGroups()
		}
	})
}

// endGroupDrag 结束临时收起，再应用拖动期间收到的列表。
func (a *App) endGroupDrag() bool {
	emptied := a.nav.drag.emptied
	a.nav.drag = groupDragState{}
	if a.nav.dragKey != nil {
		a.nav.dragKey.Set("")
	}
	if a.nav.dragOverKey != nil {
		a.nav.dragOverKey.Set("")
	}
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
	a.bumpNav()
	return true
}

func (a *App) visibleSelection() string {
	selected := a.nav.selectedSig.Peek()
	for _, g := range a.nav.sections {
		if a.nav.collapsed.PeekHas(g.Key) {
			continue
		}
		for _, info := range g.Infos {
			if info.SessionID == selected {
				return selected
			}
		}
	}
	return ""
}

func (a *App) bindSessionListShortcuts(list ui.Element) {
	list.OnShortcut(0, ui.KeyEnter, func() {
		if selected := a.visibleSelection(); selected != "" {
			a.open(selected)
			a.focusComposer()
		}
	})
	remove := func() {
		if selected := a.visibleSelection(); selected != "" {
			a.askDeleteSessionByID(selected)
		}
	}
	list.OnShortcut(ui.Cmd, ui.KeyBackspace, remove).OnShortcut(ui.Cmd, ui.KeyDelete, remove)
	rename := func() {
		selected := a.visibleSelection()
		if selected == "" {
			return
		}
		for _, info := range a.nav.infos {
			if info.SessionID == selected {
				if info.AgentID != "" && !info.Capabilities.Rename {
					return
				}
				a.dialog.renameID = info.SessionID
				a.dialog.renameText.Set(info.Title)
				a.dialog.renameOpen.Set(true)
				return
			}
		}
	}
	list.OnShortcut(ui.Cmd, ui.KeyR, rename).OnShortcut(0, ui.KeyF2, rename)
}
