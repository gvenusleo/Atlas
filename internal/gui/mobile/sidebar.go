package mobile

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) setSidebarView(v kit.SidebarView) {
	prev := a.sidebar.Peek()
	if prev == v {
		return
	}
	if prev.Filter != v.Filter {
		a.filteredCollapsed.Clear()
	}
	a.sidebar.Set(v)
	prev.Filter = v.Filter
	if prev != v {
		a.syncProjectPrefs()
		a.savePrefs()
	}
}

func (a *App) setSidebarFilter(filter string) {
	v := a.sidebar.Peek()
	v.Filter = filter
	a.setSidebarView(v)
}

func (a *App) collapsedFor(v kit.SidebarView) *ui.Set[string] {
	if v.Filter != "" {
		return a.filteredCollapsed
	}
	return a.collapsedGroups
}

func (a *App) setGroupCollapsed(key string, collapsed bool) {
	v := a.sidebar.Peek()
	if a.collapsedFor(v).Set(key, collapsed) && v.Filter == "" {
		a.savePrefs()
	}
}

func (a *App) collapseAllGroups(collapsed bool) {
	v := a.sidebar.Peek()
	for _, g := range v.Groups(a.sessions, a.prefs.ProjectOrder, time.Now()) {
		if g.Title != "" {
			a.collapsedFor(v).Set(g.Key, collapsed)
		}
	}
	if v.Filter == "" {
		a.savePrefs()
	}
}

// 按完整快照维护项目顺序与折叠态，避免切换排序模式时丢失新项目顺序或残留已删项目与失效自定义组。
func (a *App) syncProjectPrefs() {
	order := a.prefs.ProjectOrder
	keys := make(map[string]bool, len(a.sessions))
	known := make(map[string]bool, len(order))
	for _, key := range order {
		known[key] = true
	}
	customGroups := make(map[string]bool)
	for _, name := range kit.CustomGroups(a.sessions) {
		customGroups[name] = true
	}
	var next []string
	changed := false
	for _, info := range a.sessions {
		key := cmp.Or(info.ProjectKey, info.Cwd)
		if key != info.Cwd && a.collapsedGroups.Set(info.Cwd, false) {
			a.collapsedGroups.Add(key)
			changed = true
		}
		if !keys[key] && !known[key] && key != "" {
			next = append(next, key)
		}
		keys[key] = true
	}
	for _, key := range order {
		if keys[key] {
			next = append(next, key)
		}
	}
	for _, key := range a.collapsedGroups.PeekKeys() {
		if name, ok := strings.CutPrefix(key, "group:"); ok {
			if !customGroups[name] {
				a.collapsedGroups.Delete(key)
				changed = true
			}
			continue
		}
		isProject := known[key] || strings.HasPrefix(key, "/") ||
			strings.HasPrefix(key, kit.RepositoryGroupPrefix) || key == ""
		if !keys[key] && isProject {
			a.collapsedGroups.Delete(key)
			changed = true
		}
	}
	if changed || !slices.Equal(order, next) {
		a.prefs.ProjectOrder = next
		a.savePrefs()
	}
}

func (a *App) projectMoveActions(key string) []menuAction {
	v := a.sidebar.Peek()
	if v.RecentProjects || v.Filter != "" {
		return nil
	}
	var keys []string
	for _, g := range v.Groups(a.sessions, a.prefs.ProjectOrder, time.Now()) {
		if g.Project {
			keys = append(keys, g.Key)
		}
	}
	i := slices.Index(keys, key)
	var actions []menuAction
	if i > 0 {
		actions = append(actions, menuAction{
			icon: kit.ArrowUpIcon, label: "上移项目",
			onTap: func() { a.swapProjects(key, keys[i-1]) },
		})
	}
	if i >= 0 && i+1 < len(keys) {
		actions = append(actions, menuAction{
			icon: kit.ArrowDownIcon, label: "下移项目",
			onTap: func() { a.swapProjects(key, keys[i+1]) },
		})
	}
	return actions
}

func (a *App) swapProjects(key, other string) {
	order := a.prefs.ProjectOrder
	i, j := slices.Index(order, key), slices.Index(order, other)
	if i >= 0 && j >= 0 {
		order[i], order[j] = order[j], order[i]
		bump(a.sessionsRev)
		a.savePrefs()
	}
}

// 只有已成功打开的前台会话才能自动确认。ActivityID 使迟到的确认不会清除新一轮未读。
func (a *App) confirmCurrentRead() {
	ch := a.current
	if ch == nil || !ch.ready || ch.loading || !a.inForeground || a.client == nil {
		return
	}
	info, ok := a.findSessionInfo(ch.id)
	if !ok || !info.Unread || info.ActivityID == "" || info.ActivityID == ch.readActivity {
		return
	}
	ch.readActivity = info.ActivityID
	a.organizeSession(protocol.OrganizeSessionRequest{
		SessionID: info.SessionID, ReadActivityID: info.ActivityID,
	})
}

func (a *App) organizeSession(req protocol.OrganizeSessionRequest) {
	cli, gen := a.client, a.connGen
	if cli == nil {
		a.showToast("尚未连接到桌面端")
		return
	}
	go func() {
		ctx, cancel := withTimeout()
		err := cli.OrganizeSession(ctx, req)
		cancel()
		a.post(func() {
			if gen != a.connGen || cli != a.client {
				return
			}
			if err != nil {
				ch := a.chats[req.SessionID]
				if ch != nil && ch.readActivity == req.ReadActivityID {
					ch.readActivity = ""
				}
				a.showToast("整理会话失败：" + err.Error())
				return
			}
			if req.Archived != nil {
				if *req.Archived {
					a.showToast("已归档，可在筛选中查看")
				} else {
					a.showToast("已恢复会话")
				}
			}
		})
	}()
}

func (a *App) organizeActions(info protocol.SessionInfo) []menuAction {
	id := info.SessionID
	var actions []menuAction
	if !info.Archived {
		label := "置顶"
		if info.Pinned {
			label = "取消置顶"
		}
		actions = append(actions, menuAction{
			icon: kit.ArrowUpIcon, label: label, onTap: func() {
				a.organizeSession(protocol.OrganizeSessionRequest{SessionID: id, Pinned: new(!info.Pinned)})
			},
		})
	}
	if info.Unread && info.ActivityID != "" {
		actions = append(actions, menuAction{
			icon: kit.CheckIcon, label: "标为已读", onTap: func() {
				a.organizeSession(protocol.OrganizeSessionRequest{
					SessionID: id, ReadActivityID: info.ActivityID,
				})
			},
		})
	}
	label := "归档"
	if info.Archived {
		label = "恢复"
	}
	return append(actions, menuAction{
		icon: kit.ListIcon, label: "移入组…", onTap: func() { a.openGroupPicker(info) },
	}, menuAction{
		icon: kit.PackageIcon, label: label,
		disabled: func() bool {
			a.sessionsRev.Get()
			latest, ok := a.findSessionInfo(id)
			return ok && !info.Archived && latest.Running
		},
		onTap: func() {
			a.organizeSession(protocol.OrganizeSessionRequest{
				SessionID: id, Archived: new(!info.Archived),
			})
		},
	})
}

func (a *App) openGroupPicker(info protocol.SessionInfo) {
	id := info.SessionID
	actions := []menuAction{{
		icon: kit.PlusIcon, label: "新建组并移入…", onTap: func() { a.openGroupForm(id, "") },
	}}
	move := func(name string) {
		a.organizeSession(protocol.OrganizeSessionRequest{SessionID: id, Group: &name})
	}
	if info.Group != "" {
		actions = append(actions, menuAction{
			icon: kit.MinusIcon, label: "移出组", onTap: func() { move("") },
		})
		actions = append(actions, a.customGroupActions(info.Group)...)
	}
	for _, name := range kit.CustomGroups(a.sessions) {
		if name != info.Group {
			actions = append(actions, menuAction{
				icon: kit.ListIcon, label: name, onTap: func() { move(name) },
			})
		}
	}
	a.openActionMenu(id, "移入组", info.Group, actions)
}

func (a *App) customGroupActions(name string) []menuAction {
	return []menuAction{{
		icon: kit.PencilIcon, label: "重命名组…", onTap: func() { a.openGroupForm("", name) },
	}, {
		icon: kit.MinusIcon, label: "解散组…", danger: true, onTap: func() {
			a.openActionMenu("", "解散「"+name+"」？", "保留组内的所有会话", []menuAction{{
				icon: kit.MinusIcon, label: "解散组", danger: true, onTap: func() {
					a.organizeSession(protocol.OrganizeSessionRequest{Group: &name, RenameGroupTo: new("")})
				},
			}})
		},
	}}
}

func (a *App) openGroupForm(id, original string) {
	a.groupSessionID = id
	a.groupOriginal = original
	a.groupName.Set(original)
	a.groupFormOpen.Set(true)
}

func (a *App) submitGroup() {
	name := strings.TrimSpace(a.groupName.Peek())
	if !a.groupFormOpen.Peek() || name == "" || name == a.groupOriginal {
		return
	}
	a.groupFormOpen.Set(false)
	req := protocol.OrganizeSessionRequest{SessionID: a.groupSessionID, Group: &name}
	if a.groupOriginal != "" {
		req.Group, req.RenameGroupTo = new(a.groupOriginal), &name
	}
	a.organizeSession(req)
}
