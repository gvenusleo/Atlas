package desktop

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 浮层与模态框过渡只动画化进退场与配色，不动画化运行期布局尺寸和位置，
// 避免搜索过滤或列表内容变化时面板高度产生粘滞。
var (
	popoverAnimStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 85 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Colors:       true, Opacity: true, Pose: true,
			Flip: true,
		}),
		s.Enter(s.Opacity(0), s.Y(-6), s.Scale(0.97)),
		s.Exit(s.Opacity(0), s.Y(-4), s.Scale(0.98)),
	)
	upwardPopoverAnimStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 85 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Colors:       true, Opacity: true, Pose: true,
			Flip: true,
		}),
		s.Enter(s.Opacity(0), s.Y(6), s.Scale(0.97)),
		s.Exit(s.Opacity(0), s.Y(4), s.Scale(0.98)),
	)
	submenuAnimStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 110 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 70 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Colors:       true, Opacity: true, Pose: true,
			Flip: true,
		}),
		s.Enter(s.Opacity(0), s.X(-6), s.Scale(0.98)),
		s.Exit(s.Opacity(0), s.X(-4), s.Scale(0.98)),
	)
	modalAnimStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 100 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Colors:       true, Opacity: true, Pose: true,
		}),
		s.Enter(s.Opacity(0), s.Y(8), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Y(6), s.Scale(0.97)),
	)
	backdropAnimStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
			ExitDuration: 100 * time.Millisecond,
			ExitEase:     ui.EaseIn,
			Opacity:      true,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	overlayPanelStyle = s.Of(
		s.Radius(radiusMD), s.BorderWidth(1), s.BorderColor(s.Palette.Border), popoverShadowAttr,
	)
	modalPanelBaseStyle = s.Of(
		s.Background(s.Palette.Background), s.Radius(radiusLG),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		popoverShadowAttr, modalAnimStyle,
	)
)

// overlayPanel 以单层阴影区分面板和底下的内容，暗色模式下辅以边框增强界限。
func overlayPanel(panel ui.Element) ui.Element {
	return panel.Style(overlayPanelStyle, s.Background(tokenSurfaceElevated))
}

// popupPanel 是下拉、日历和浮出菜单的面板，默认按锚点方向纵向淡入缩放。
func popupPanel(panel ui.Element) ui.Element {
	return overlayPanel(panel).Style(s.Padding(space1), popoverAnimStyle)
}

// upwardPopupPanel 供显式向上锚定的浮层（用量浮层、输入补全）使用。
func upwardPopupPanel(panel ui.Element) ui.Element {
	return overlayPanel(panel).Style(s.Padding(space1), upwardPopoverAnimStyle)
}

// submenuPanel 供横向展开的级联子菜单使用。
func submenuPanel(panel ui.Element) ui.Element {
	return overlayPanel(panel).Style(s.Padding(space1), submenuAnimStyle)
}

// styleModalPanel 给模态对话框应用入退场过渡与窗口安全边距。
func styleModalPanel(backdrop, panel ui.Element) ui.Element {
	c := ui.Current()
	size := c.Size()
	backdrop.Style(s.Background(tokenOverlayBackdrop))
	return panel.Style(
		modalPanelBaseStyle,
		s.MaxWidth(func() s.Length { return s.Px(size.Get().Width - c.Theme().Space(10)) }),
		s.MaxHeight(func() s.Length { return s.Px(size.Get().Height - c.Theme().Space(10)) }),
	)
}

// modalDialog 绘制支持点击外部或 Esc 关闭的模态层，遮罩由 DialogBase 自动随面板淡入淡出。
func modalDialog(
	key string, open *ui.Signal[bool], fn func(backdrop, panel ui.Element),
) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		panel.Key(key)
		styleModalPanel(backdrop, panel)
		fn(backdrop, panel)
	})
}

// modalDialogFor 在非零目标出现时以无默认宽度限制的 modalDialog 呈现，用于大图与图表预览。
func modalDialogFor[T comparable](
	key string, item *ui.Signal[T], fn func(v T, panel ui.Element),
) {
	var zero T
	open := ui.NewSignal(item.Peek() != zero)
	last := ui.NewSignal(item.Peek())
	ui.Watch(item.Get, func(v, _ T) {
		if v != zero {
			last.Set(v)
		}
		open.Set(v != zero)
	})
	ui.Watch(open.Get, func(isOpen, prev bool) {
		if prev && !isOpen && item.Peek() != zero {
			item.Set(zero)
		}
	})
	modalDialog(key, open, func(_, panel ui.Element) {
		// 退场过渡期间保留最后一个非零值，避免面板内容先消失留下空白弹窗。
		ui.DynamicOn(last.Get, func(v T) {
			if v != zero {
				fn(v, panel)
			}
		})
	})
}

// modalAlert 绘制不可点击外部关闭的警告模态层。
func modalAlert(
	key string, open *ui.Signal[bool], fn func(backdrop, panel ui.Element),
) {
	c := ui.Current()
	size := c.Size()
	ui.Show(open, func() {
		ui.Overlay(func() {
			backdrop := ui.Box().Key(key).Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Align(s.Center), s.Justify(s.Center),
				s.Background(tokenOverlayBackdrop), backdropAnimStyle,
			).Modal().KeepFocus()
			backdrop.Children(func() {
				panel := ui.Column().Role(ui.RoleAlertDialog).Style(
					modalPanelBaseStyle,
					s.MaxWidth(func() s.Length { return s.Px(size.Get().Width - c.Theme().Space(10)) }),
					s.MaxHeight(func() s.Length { return s.Px(size.Get().Height - c.Theme().Space(10)) }),
				)
				fn(backdrop, panel)
			})
		})
	})
}

// showModal 供内容自行排版的对话框使用。
func showModal(key string, open *ui.Signal[bool], fn func(panel ui.Element)) {
	modalDialog(key, open, func(_, panel ui.Element) { fn(panel) })
}

// compactModal 沿用小型对话框的内容间距。
func compactModal(key string, open *ui.Signal[bool], fn func(panel ui.Element)) {
	showModal(key, open, func(panel ui.Element) {
		panel.Style(s.Padding(space5), s.Gap(space3))
		fn(panel)
	})
}

// sessionDialogs 集中管理会话相关的模态对话框状态。
type sessionDialogs struct {
	renameID   string
	renameText *ui.Signal[string]
	renameOpen *ui.Signal[bool]

	deleteID         string
	deleteRemoveOnly bool
	deleteOpen       *ui.Signal[bool]

	groupID      string
	groupName    string
	groupText    *ui.Signal[string]
	groupOpen    *ui.Signal[bool]
	dissolveOpen *ui.Signal[bool]

	groupDelete       groupDeletion
	groupDeleteOpen   *ui.Signal[bool]
	groupDeletingOpen *ui.Signal[bool]
	groupDeleteRev    *ui.Signal[int]

	// 工作目录不存在时的提示：指向打不开的会话，以及上一次新建目录失败的原因。
	cwdGoneChat *chat
	cwdGoneErr  *ui.Signal[string]
	cwdGoneOpen *ui.Signal[bool]

	reopenChat *chat
	reopenOpen *ui.Signal[bool]
}

func newSessionDialogs() sessionDialogs {
	return sessionDialogs{
		renameText:        ui.NewSignal(""),
		renameOpen:        ui.NewSignal(false),
		deleteOpen:        ui.NewSignal(false),
		groupText:         ui.NewSignal(""),
		groupOpen:         ui.NewSignal(false),
		dissolveOpen:      ui.NewSignal(false),
		groupDeleteOpen:   ui.NewSignal(false),
		groupDeletingOpen: ui.NewSignal(false),
		groupDeleteRev:    ui.NewSignal(0),
		cwdGoneErr:        ui.NewSignal(""),
		cwdGoneOpen:       ui.NewSignal(false),
		reopenOpen:        ui.NewSignal(false),
	}
}

// askDeleteSession 统一打开单会话删除/移除确认框，避免跨路径残留 deleteRemoveOnly 状态。
func (a *App) askDeleteSession(id string, removeOnly bool) {
	a.dialog.deleteID = id
	a.dialog.deleteRemoveOnly = removeOnly
	a.dialog.deleteOpen.Set(true)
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
	if d.cwdGoneOpen != nil {
		d.cwdGoneOpen.Set(false)
	}
	if d.cwdGoneErr != nil {
		d.cwdGoneErr.Set("")
	}
	if d.reopenOpen != nil {
		d.reopenOpen.Set(false)
	}
}

// dialogs 构建重命名对话框、删除确认与各类会话恢复弹窗。
func (a *App) dialogs() {
	d := &a.dialog
	compactModal("rename-session", d.renameOpen, func(_ ui.Element) {
		ui.Text("重命名会话").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		save := func() {
			a.renameSession(d.renameID, d.renameText.Peek())
			d.renameOpen.Set(false)
		}
		in := uiTextField("rename-input", d.renameText, "输入会话名称", false).OnSubmit(save)
		in.AutoFocus().Style(s.Width(320))
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, func() {
				d.renameOpen.Set(false)
			})
			uiButton(btnPrimary, nil, "保存", false, save)
		})
	})

	deleteTitle := func() string {
		if d.deleteRemoveOnly {
			return "从列表移除这个会话？"
		}
		return "删除这个会话？"
	}
	deleteAction := func() string {
		if d.deleteRemoveOnly {
			return "从列表移除"
		}
		return "删除会话"
	}
	deleteMsg := func() string {
		msg := "删除后无法恢复"
		if d.deleteRemoveOnly {
			msg = "仅从 Atlas 侧栏移除记录，不会删除外部 Agent 侧的历史"
		}
		if ch := a.chats[d.deleteID]; ch != nil {
			if n := ch.dirtyTabs(); n > 0 {
				if d.deleteRemoveOnly {
					return fmt.Sprintf("将从侧栏移除记录，文件面板里 %d 个未保存的修改也会丢掉", n)
				}
				return fmt.Sprintf("删除后无法恢复，文件面板里 %d 个未保存的修改也会丢掉", n)
			}
		}
		return msg
	}
	confirmDialog("delete-session", d.deleteOpen, deleteTitle, deleteMsg, deleteAction, true, func() {
		a.deleteSession(d.deleteID, d.deleteRemoveOnly)
	})

	a.cwdGoneDialog()
	a.worktreeDialogs()
	a.reopenDialog()
	a.unsavedDialog()
	a.termCloseDialog()
	a.fileCreateDialog()
	a.fileDeleteDialog()
	a.fileRenameDialog()
	a.drawBranchCreateDialog()
	a.customGroupDialogs()
	a.groupDeleteDialog()
	a.showMermaidPreview()
	a.showImageLightbox()
}

// groupDeleteDialog 让用户核对删除范围，并提示文件标签里的未保存修改。
func (a *App) groupDeleteDialog() {
	d := &a.dialog
	confirmDialog("group-delete-progress", d.groupDeletingOpen, "正在删除会话…", "", "", false, nil)
	ui.Watch(d.groupDeleteOpen.Get, func(open, prev bool) {
		if prev && !open && !d.groupDeletingOpen.Peek() {
			d.groupDelete = groupDeletion{}
		}
	})
	title := func() string {
		d.groupDeleteRev.Get()
		p := &d.groupDelete
		switch {
		case p.removeOnlyCount == len(p.ids):
			return fmt.Sprintf("从列表移除 %d 个外部会话？", len(p.ids))
		case p.removeOnlyCount > 0:
			return fmt.Sprintf("清理 %d 个会话？", len(p.ids))
		default:
			return fmt.Sprintf("永久删除 %d 个会话？", len(p.ids))
		}
	}
	action := func() string {
		d.groupDeleteRev.Get()
		if d.groupDelete.removeOnlyCount == len(d.groupDelete.ids) {
			return "从列表移除"
		}
		return "删除会话"
	}
	message := func() string {
		d.groupDeleteRev.Get()
		p := &d.groupDelete
		dirty := 0
		for _, id := range p.ids {
			if ch := a.chats[id]; ch != nil {
				dirty += ch.dirtyTabs()
			}
		}
		var msg string
		switch {
		case p.removeOnlyCount == len(p.ids):
			msg = fmt.Sprintf("「%s」组涉及 %d 个工作目录。\n", p.title, p.cwdCount) +
				"仅从 Atlas 侧栏移除记录，不会删除外部 Agent 侧的历史，运行中的会话将保留"
		case p.removeOnlyCount > 0:
			msg = fmt.Sprintf(
				"「%s」组涉及 %d 个工作目录。其中 %d 个会话将永久删除且无法恢复，%d 个外部会话仅从侧栏移除，文件和运行中的会话将保留",
				p.title, p.cwdCount, len(p.ids)-p.removeOnlyCount, p.removeOnlyCount,
			)
		default:
			msg = fmt.Sprintf("「%s」组涉及 %d 个工作目录。\n", p.title, p.cwdCount) +
				"会话记录删除后无法恢复，文件和运行中的会话将保留"
		}
		if dirty > 0 {
			msg += fmt.Sprintf("。\n有 %d 个文件标签尚未保存，删除对应会话会丢失这些修改", dirty)
		}
		return msg
	}
	confirmDialog("group-delete", d.groupDeleteOpen, title, message, action, true, func() {
		a.deleteGroupSessions()
	})
}

// reopenDialog 让用户在会话失效后显式恢复，失败时保留对话框供再次尝试。
func (a *App) reopenDialog() {
	d := &a.dialog
	ui.Watch(func() bool {
		if !d.reopenOpen.Get() {
			return false
		}
		ch := d.reopenChat
		a.nav.rev.Get()
		return ch == nil || a.currentSig.Get() != ch || a.showTasksSig.Get() || a.chats[ch.id] != ch
	}, func(invalid, _ bool) {
		if invalid && d.reopenOpen.Peek() {
			d.reopenOpen.Set(false)
		}
	})
	compactModal("reopen-dialog", d.reopenOpen, func(_ ui.Element) {
		ch := d.reopenChat
		if ch == nil {
			return
		}
		ui.Text("需要重新打开会话").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		ui.Text(func() string {
			ch.stateRev.Get()
			return ch.err
		}).Style(s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.Width(360))
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, func() { d.reopenOpen.Set(false) })
			uiButton(btnPrimary, nil, "重新打开", func() bool {
				ch.stateRev.Get()
				return ch.run.Running || ch.loading || ch.paging
			}, func() { a.reopen(ch) })
		})
	})
}

// cwdGoneDialog 提供原工作树或普通目录的恢复入口；取消后仍可查看历史。
func (a *App) cwdGoneDialog() {
	d := &a.dialog
	ui.Watch(func() bool {
		if !d.cwdGoneOpen.Get() {
			return false
		}
		ch := d.cwdGoneChat
		a.nav.rev.Get()
		return ch == nil || a.currentSig.Get() != ch || a.showTasksSig.Get() ||
			(ch.id != "" && a.chats[ch.id] != ch)
	}, func(invalid, _ bool) {
		if invalid && d.cwdGoneOpen.Peek() {
			d.cwdGoneOpen.Set(false)
			d.cwdGoneErr.Set("")
		}
	})
	compactModal("missing-cwd", d.cwdGoneOpen, func(_ ui.Element) {
		ch := d.cwdGoneChat
		if ch == nil {
			return
		}
		record := a.wt.recoveries[ch.id]
		ui.Text("工作目录不可用").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		message := "工作目录 " + shortPath(ch.cwd) + " 已不存在，可以在原路径新建一个空目录"
		action := "新建目录"
		if record.Root != "" {
			message = "可以从原分支「" + record.Branch + "」将工作树恢复到 " + shortPath(record.Root)
			action = "恢复工作树"
		}
		ui.Text(message).Style(s.FontSize(uiSize), s.TextColor(s.Palette.TextMuted), s.Width(360))
		ui.Show(func() bool { return d.cwdGoneErr.Get() != "" }, func() {
			ui.Text(d.cwdGoneErr).Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.Danger), s.Width(360),
			)
		})
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, "取消", false, func() {
				d.cwdGoneOpen.Set(false)
				d.cwdGoneErr.Set("")
			})
			if ch.id != "" {
				removeOnly := ch.agentID != "" && !ch.caps.Delete
				delLabel := "删除会话"
				if removeOnly {
					delLabel = "从列表移除"
				}
				uiButton(btnDanger, nil, delLabel, func() bool {
					a.wtRev.Get()
					return a.worktreeBlocked(ch.cwd)
				}, func() {
					d.cwdGoneOpen.Set(false)
					d.cwdGoneErr.Set("")
					a.askDeleteSession(ch.id, removeOnly)
				})
			}
			uiButton(btnPrimary, nil, action, func() bool {
				a.wtRev.Get()
				return a.worktreeBlocked(ch.cwd) || record.Root != "" && a.worktreeBusy()
			}, func() {
				if record.Root != "" {
					a.restoreCwdWorktree(ch, record)
				} else {
					a.createCwd(ch)
				}
			})
		})
	})
}
