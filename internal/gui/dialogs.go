package gui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// 浮层与模态框过渡只动画化进退场与配色，不动画化运行期布局尺寸和位置，
// 避免搜索过滤或列表内容变化时面板高度产生粘滞。
var (
	popoverTransition = ui.ElementTransition{
		Duration:     130 * time.Millisecond,
		Ease:         ui.EaseOut,
		ExitDuration: 85 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Y: -6, Scale: 0.97, Flip: true},
		Exit:         &ui.Motion{Y: -4, Scale: 0.98, Flip: true},
	}
	upwardPopoverTransition = ui.ElementTransition{
		Duration:     130 * time.Millisecond,
		Ease:         ui.EaseOut,
		ExitDuration: 85 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Y: 6, Scale: 0.97, Flip: true},
		Exit:         &ui.Motion{Y: 4, Scale: 0.98, Flip: true},
	}
	submenuTransition = ui.ElementTransition{
		Duration:     110 * time.Millisecond,
		Ease:         ui.EaseOut,
		ExitDuration: 70 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{X: -6, Scale: 0.98, Flip: true},
		Exit:         &ui.Motion{X: -4, Scale: 0.98, Flip: true},
	}
	backdropTransition = ui.ElementTransition{
		Duration:     150 * time.Millisecond,
		Ease:         ui.EaseOut,
		ExitDuration: 100 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
	modalTransition = ui.ElementTransition{
		Duration:     150 * time.Millisecond,
		Ease:         ui.EaseOut,
		ExitDuration: 100 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Y: 8, Scale: 0.96},
		Exit:         &ui.Motion{Y: 6, Scale: 0.97},
	}
)

// overlayPanel 以单层阴影区分面板和底下的内容，暗色模式下辅以边框增强界限。
func overlayPanel(panel ui.Element, t *ui.Theme) ui.Element {
	return applyPopoverShadow(panel.Background(surfaceElevated(t)).Radius(radiusMD).
		Border(1, borderDefault(t)), t)
}

// popupPanel 是下拉、日历和浮出菜单的面板，默认按锚点方向纵向淡入缩放。
func popupPanel(panel ui.Element, t *ui.Theme) ui.Element {
	return overlayPanel(panel, t).Padding(space1).Transition(popoverTransition)
}

// upwardPopupPanel 供显式向上锚定的浮层（用量浮层、输入补全）使用。
func upwardPopupPanel(panel ui.Element, t *ui.Theme) ui.Element {
	return overlayPanel(panel, t).Padding(space1).Transition(upwardPopoverTransition)
}

// submenuPanel 供横向展开的级联子菜单使用。
func submenuPanel(panel ui.Element, t *ui.Theme) ui.Element {
	return overlayPanel(panel, t).Padding(space1).Transition(submenuTransition)
}

// modalBackdrop 在模态层之下绘制独立淡入淡出的纯视觉遮罩，避免随面板一起缩放露边。
func modalBackdrop(c *ui.Context, key string) {
	t := c.Theme()
	ui.Overlay(c, func() {
		ui.Box(c.Key(key + "-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(overlayBackdropColor(t)).IgnoreInput(true).
			Transition(backdropTransition)
	})
}

// modalPanel 给模态对话框应用入退场过渡，并防止面板贴到窗口边缘；仅由 modalDialog 与 modalAlert 调用。
func modalPanel(c *ui.Context, backdrop, panel ui.Element) ui.Element {
	t := c.Theme()
	width, height := c.Size()
	backdrop.Transition(modalTransition)
	return applyPopoverShadow(panel.Background(surfaceCanvas(t)).Radius(radiusLG).
		Border(1, borderDefault(t)), t).
		MaxWidth(width - t.Space(10)).MaxHeight(height - t.Space(10))
}

// modalDialog 绘制支持点击外部或 Esc 关闭的模态层，将遮罩与面板过渡收口在同一入口。
func modalDialog(
	c *ui.Context, key string, open *bool, fn func(backdrop, panel ui.Element),
) ui.Element {
	if !*open {
		return ui.Element{}
	}
	modalBackdrop(c, key)
	return ui.DialogBase(c.Key(key), open, func(backdrop, panel ui.Element) {
		modalPanel(c, backdrop, panel)
		fn(backdrop, panel)
	})
}

// modalAlert 绘制不可点击外部关闭的警告模态层，将遮罩与面板过渡收口在同一入口。
func modalAlert(c *ui.Context, key string, fn func(backdrop, panel ui.Element)) {
	modalBackdrop(c, key)
	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Center().Modal().KeepFocus()
		backdrop.Children(func() {
			panel := ui.Column(c).Role(ui.RoleAlertDialog)
			modalPanel(c, backdrop, panel)
			fn(backdrop, panel)
		})
	})
}

// showModal 供内容自行排版的对话框使用。
func showModal(c *ui.Context, key string, open *bool, fn func()) ui.Element {
	return modalDialog(c, key, open, func(_, _ ui.Element) { fn() })
}

// compactModal 沿用小型对话框的内容间距。
func compactModal(c *ui.Context, key string, open *bool, fn func()) {
	showModal(c, key, open, fn).Padding(space5).Gap(space3)
}

// sessionDialogs 集中管理会话相关的模态对话框状态。
type sessionDialogs struct {
	renameID, renameText string
	renameOpen           bool
	deleteID             string
	deleteRemoveOnly     bool
	deleteOpen           bool
	groupDelete          groupDeletion

	// 工作目录不存在时的提示：指向打不开的会话，以及上一次新建目录失败的原因。
	cwdGoneChat *chat
	cwdGoneErr  string
	cwdGoneOpen bool

	reopenChat *chat
	reopenOpen bool
}

// askDeleteSession 统一打开单会话删除/移除确认框，避免跨路径残留 deleteRemoveOnly 状态。
func (a *App) askDeleteSession(id string, removeOnly bool) {
	a.dialog.deleteID = id
	a.dialog.deleteRemoveOnly = removeOnly
	a.dialog.deleteOpen = true
}

func (a *App) askDeleteSessionByID(id string) {
	removeOnly := false
	for _, info := range a.nav.infos {
		if info.SessionID == id {
			removeOnly = info.AgentID != "" && !info.Capabilities.Delete
			break
		}
	}
	if ch := a.chats[id]; ch != nil {
		removeOnly = ch.agentID != "" && !ch.caps.Delete
	}
	a.askDeleteSession(id, removeOnly)
}

// clearTransient 关闭只针对当前会话的提示框。
func (d *sessionDialogs) clearTransient() {
	d.cwdGoneOpen, d.cwdGoneErr, d.reopenOpen = false, "", false
}

// dialogs 构建重命名对话框、删除确认与各类会话恢复弹窗。
func (a *App) dialogs(c *ui.Context) {
	t := c.Theme()
	d := &a.dialog
	compactModal(c, "rename-session", &d.renameOpen, func() {
		ui.Text(c, "重命名会话").FontSize(headingSize).Bold()
		save := func() {
			a.renameSession(d.renameID, d.renameText)
			d.renameOpen = false
		}
		uiTextField(c, t, "rename-input", &d.renameText, "输入会话名称", false).
			AutoFocus().Width(320).OnSubmit(save)
		ui.Row(c).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", false, func() {
				d.renameOpen = false
			})
			uiButton(c, t, btnPrimary, nil, "保存", false, save)
		})
	})
	deleteTitle, deleteAction, message := "删除这个会话？", "删除会话", "删除后无法恢复"
	if d.deleteRemoveOnly {
		deleteTitle, deleteAction = "从列表移除这个会话？", "从列表移除"
		message = "仅从 Atlas 侧栏移除记录，不会删除外部 Agent 侧的历史"
	}
	if ch := a.chats[d.deleteID]; ch != nil {
		if n := ch.dirtyTabs(); n > 0 {
			if d.deleteRemoveOnly {
				message = fmt.Sprintf("将从侧栏移除记录，文件面板里 %d 个未保存的修改也会丢掉", n)
			} else {
				message = fmt.Sprintf("删除后无法恢复，文件面板里 %d 个未保存的修改也会丢掉", n)
			}
		}
	}
	if confirmDialog(c, "delete-session", &d.deleteOpen,
		deleteTitle, message, deleteAction, true) {
		a.deleteSession(d.deleteID, d.deleteRemoveOnly)
	}
	a.cwdGoneDialog(c)
	a.worktreeDialogs(c)
	a.reopenDialog(c)
	a.unsavedDialog(c)
	a.fileCreateDialog(c)
	a.fileDeleteDialog(c)
	a.fileRenameDialog(c)
	a.drawBranchCreateDialog(c)
	a.groupDeleteDialog(c)
	a.mermaid.showPreview(c)
	a.showImageLightbox(c)
}

// groupDeleteDialog 让用户核对删除范围，并提示文件标签里的未保存修改。
func (a *App) groupDeleteDialog(c *ui.Context) {
	p := &a.dialog.groupDelete
	if p.deleting {
		confirmDialog(c, "group-delete-progress", &p.deleting, "正在删除会话…", "", "", false)
		return
	}
	if !p.open {
		return
	}
	dirty := 0
	for _, id := range p.ids {
		if ch := a.chats[id]; ch != nil {
			dirty += ch.dirtyTabs()
		}
	}
	title := fmt.Sprintf("永久删除 %d 个会话？", len(p.ids))
	action := "删除会话"
	var message string
	switch {
	case p.removeOnlyCount == len(p.ids):
		title = fmt.Sprintf("从列表移除 %d 个外部会话？", len(p.ids))
		action = "从列表移除"
		message = fmt.Sprintf("「%s」组涉及 %d 个工作目录。\n", p.title, p.cwdCount) +
			"仅从 Atlas 侧栏移除记录，不会删除外部 Agent 侧的历史，运行中的会话将保留"
	case p.removeOnlyCount > 0:
		title = fmt.Sprintf("清理 %d 个会话？", len(p.ids))
		message = fmt.Sprintf(
			"「%s」组涉及 %d 个工作目录。其中 %d 个会话将永久删除且无法恢复，%d 个外部会话仅从侧栏移除，文件和运行中的会话将保留",
			p.title, p.cwdCount, len(p.ids)-p.removeOnlyCount, p.removeOnlyCount,
		)
	default:
		message = fmt.Sprintf("「%s」组涉及 %d 个工作目录。\n", p.title, p.cwdCount) +
			"会话记录删除后无法恢复，文件和运行中的会话将保留"
	}
	if dirty > 0 {
		message += fmt.Sprintf("。\n有 %d 个文件标签尚未保存，删除对应会话会丢失这些修改", dirty)
	}
	if confirmDialog(c, "group-delete", &p.open, title, message, action, true) {
		a.deleteGroupSessions()
	} else if !p.open {
		*p = groupDeletion{}
	}
}

// reopenDialog 让用户在会话失效后显式恢复，失败时保留对话框供再次尝试。
func (a *App) reopenDialog(c *ui.Context) {
	d := &a.dialog
	t := c.Theme()
	ch := d.reopenChat
	if ch == nil || a.current != ch || a.showTasks || a.chats[ch.id] != ch {
		d.reopenOpen = false
		return
	}
	compactModal(c, "reopen-dialog", &d.reopenOpen, func() {
		ui.Text(c, "需要重新打开会话").FontSize(headingSize).Bold()
		ui.Text(c, ch.err).FontSize(uiSize).TextColor(t.TextMuted).Width(360)
		ui.Row(c).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", false, func() { d.reopenOpen = false })
			uiButton(c, t, btnPrimary, nil, "重新打开",
				ch.run.Running || ch.loading || ch.paging, func() { a.reopen(ch) })
		})
	})
}

// cwdGoneDialog 提供原工作树或普通目录的恢复入口；取消后仍可查看历史。
func (a *App) cwdGoneDialog(c *ui.Context) {
	d := &a.dialog
	ch := d.cwdGoneChat
	if !d.cwdGoneOpen || ch == nil || a.current != ch || a.showTasks ||
		(ch.id != "" && a.chats[ch.id] != ch) {
		d.cwdGoneOpen = false
		return
	}
	t := c.Theme()
	record := a.wt.recoveries[ch.id]
	compactModal(c, "missing-cwd", &d.cwdGoneOpen, func() {
		ui.Text(c, "工作目录不可用").FontSize(headingSize).Bold()
		message := "工作目录 " + shortPath(ch.cwd) + " 已不存在，可以在原路径新建一个空目录"
		action := "新建目录"
		if record.Root != "" {
			message = "可以从原分支「" + record.Branch + "」将工作树恢复到 " + shortPath(record.Root)
			action = "恢复工作树"
		}
		ui.Text(c, message).FontSize(uiSize).TextColor(t.TextMuted).Width(360)
		if d.cwdGoneErr != "" {
			ui.Text(c, d.cwdGoneErr).FontSize(uiSize).TextColor(t.Danger).Width(360)
		}
		ui.Row(c).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", false, func() {
				d.cwdGoneOpen, d.cwdGoneErr = false, ""
			})
			if ch.id != "" {
				removeOnly := ch.agentID != "" && !ch.caps.Delete
				delLabel := "删除会话"
				if removeOnly {
					delLabel = "从列表移除"
				}
				uiButton(c, t, btnDanger, nil, delLabel, a.worktreeBlocked(ch.cwd), func() {
					d.cwdGoneOpen, d.cwdGoneErr = false, ""
					a.askDeleteSession(ch.id, removeOnly)
				})
			}
			uiButton(c, t, btnPrimary, nil, action,
				a.worktreeBlocked(ch.cwd) || record.Root != "" && a.worktreeBusy(), func() {
					if record.Root != "" {
						a.restoreCwdWorktree(ch, record)
					} else {
						a.createCwd(ch)
					}
				})
		})
	})
}
