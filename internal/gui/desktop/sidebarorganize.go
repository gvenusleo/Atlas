package desktop

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) organizeSession(req protocol.OrganizeSessionRequest) {
	service := a.service
	go func() {
		if err := service.OrganizeSession(context.Background(), req); err != nil {
			a.post(func() { a.showToast("整理会话失败：" + err.Error()) })
			return
		}
		if req.Archived != nil {
			msg := "已恢复会话"
			if *req.Archived {
				msg = "已归档，可在筛选中查看"
			}
			a.post(func() { a.showToast(msg) })
		}
	}()
}

// 仅确认已经呈现的这一轮。慢请求返回时若已产生新结果，服务端会保留新的未读标记。
func (a *App) readCurrentActivity() {
	ch := a.current
	if a.showTasks || a.windowHidden || ch == nil || ch.loading || ch.job != nil {
		return
	}
	if info, ok := a.findSessionInfo(ch.id); ok && info.Unread && info.ActivityID != "" {
		a.organizeSession(protocol.OrganizeSessionRequest{
			SessionID: ch.id, ReadActivityID: info.ActivityID,
		})
	}
}

func (a *App) sessionOrganizationItems(m *ui.Menu, info protocol.SessionInfo) {
	id := info.SessionID
	if !info.Archived {
		label := "置顶"
		if info.Pinned {
			label = "取消置顶"
		}
		m.Item(label).OnClick(func() {
			a.organizeSession(protocol.OrganizeSessionRequest{SessionID: id, Pinned: new(!info.Pinned)})
		})
	}
	if info.Unread {
		m.Item("标为已读").OnClick(func() {
			a.organizeSession(protocol.OrganizeSessionRequest{
				SessionID: id, ReadActivityID: info.ActivityID,
			})
		})
	}
	m.Submenu("移入组", func(m *ui.Menu) {
		m.Item("新建组并移入…").OnClick(func() { a.editCustomGroup(id, "") })
		names := kit.CustomGroups(a.nav.infos)
		if len(names) > 0 {
			m.Separator()
		}
		for _, name := range names {
			m.Item(name).Radio(info.Group == name).OnClick(func() {
				a.organizeSession(protocol.OrganizeSessionRequest{SessionID: id, Group: new(name)})
			})
		}
	})
	if info.Group != "" {
		m.Item("移出组").OnClick(func() {
			a.organizeSession(protocol.OrganizeSessionRequest{SessionID: id, Group: new("")})
		})
	}
	archive := "归档"
	if info.Archived {
		archive = "恢复"
	}
	m.Item(archive).Disabled(!info.Archived && info.Running).OnClick(func() {
		a.organizeSession(protocol.OrganizeSessionRequest{SessionID: id, Archived: new(!info.Archived)})
	})
	m.Separator()
}

func (a *App) editCustomGroup(id, name string) {
	d := &a.dialog
	d.groupID, d.groupName = id, name
	d.groupText.Set(name)
	d.groupOpen.Set(true)
}

func (a *App) customGroupDialogs() {
	d := &a.dialog
	compactModal("custom-group", d.groupOpen, func(_ ui.Element) {
		title := "新建组并移入"
		if d.groupID == "" {
			title = "重命名组"
		}
		ui.Text(title).Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		save := func() {
			name := strings.TrimSpace(d.groupText.Peek())
			if name == "" || (d.groupID == "" && name == d.groupName) {
				return
			}
			req := protocol.OrganizeSessionRequest{SessionID: d.groupID, Group: new(name)}
			if d.groupID == "" {
				req.Group, req.RenameGroupTo = new(d.groupName), new(name)
			}
			a.organizeSession(req)
			d.groupOpen.Set(false)
		}
		uiTextField("group-name", d.groupText, "输入组名", false).OnSubmit(save).
			AutoFocus().Style(s.Width(320))
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, func() { d.groupOpen.Set(false) })
			disabled := func() bool {
				name := strings.TrimSpace(d.groupText.Get())
				return name == "" || (d.groupID == "" && name == d.groupName)
			}
			uiButton(btnPrimary, nil, "保存", disabled, save)
		})
	})
	confirmDialog("dissolve-group", d.dissolveOpen, "解散这个组？", func() string {
		return "将所有会话移出「" + d.groupName + "」，保留会话及其历史记录"
	}, "解散组", false, func() {
		a.organizeSession(protocol.OrganizeSessionRequest{
			Group: new(d.groupName), RenameGroupTo: new(""),
		})
	})
}
