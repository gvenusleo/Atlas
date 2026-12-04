package gui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// overlayPanel 以单层阴影区分面板和底下的内容。阴影和圆角与 MyGo 的字体下拉一致。
func overlayPanel(panel ui.Element, t *ui.Theme) ui.Element {
	return panel.Background(t.Background).Radius(popupRound).Shadow(0, 6, 20, 0,
		ui.RGBA(0, 0, 0, 0.18))
}

// popupPanel 是下拉、日历和补全列表的面板，触发元素与面板的间距由各处自己决定。
func popupPanel(panel ui.Element, t *ui.Theme) ui.Element {
	return overlayPanel(panel, t).Padding(4).Border(1, t.Border)
}

// modalPanel 给模态对话框应用同一遮罩，并防止面板贴到窗口边缘。
func modalPanel(c *ui.Context, backdrop, panel ui.Element) ui.Element {
	t := c.Theme()
	width, height := c.Size()
	backdrop.Background(ui.RGBA(0, 0, 0, 0.25))
	return overlayPanel(panel, t).MaxWidth(width - t.Space(10)).MaxHeight(height - t.Space(10))
}

// showModal 供内容自行排版的对话框使用。
func showModal(c *ui.Context, key string, open *bool, fn func()) ui.Element {
	if !*open {
		return ui.Element{}
	}
	return ui.DialogBase(c.Key(key), open, func(backdrop, panel ui.Element) {
		modalPanel(c, backdrop, panel)
		fn()
	})
}

// compactModal 沿用 MyGo 小型对话框的内容间距。
func compactModal(c *ui.Context, key string, open *bool, fn func()) {
	t := c.Theme()
	showModal(c, key, open, fn).Padding(t.Space(5)).Gap(t.Space(3))
}

// showAlert 返回用户是否确认操作。没有操作按钮时只显示进度，由调用方关闭。
func showAlert(c *ui.Context, key string, open *bool, title, message, action string) bool {
	if !*open {
		return false
	}
	t := c.Theme()
	width, _ := c.Size()
	confirmed := false
	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Center().Modal().KeepFocus()
		if backdrop.OverlayShortcut(0, ui.KeyEscape) && action != "" {
			*open = false
		}
		backdrop.Children(func() {
			panel := ui.Column(c).Role(ui.RoleAlertDialog).Label(title).Description(message)
			modalPanel(c, backdrop, panel).Width(min(t.Space(100), width-t.Space(10))).
				Padding(t.Space(5)).Gap(t.Space(3)).Children(func() {
				ui.Text(c, title).FontSize(dialogSize).Bold().Shrink(0)
				if message != "" {
					ui.Scroll(c).MinHeight(0).Shrink(1).Children(func() {
						ui.Text(c, message).TextColor(t.TextMuted).Shrink(0)
					})
				}
				if action == "" {
					return
				}
				ui.Row(c).Wrap().Gap(t.Space(2)).Justify(ui.End).Shrink(0).Children(func() {
					// 上层对话框关闭时 MyGo 可能聚焦首个按钮，取消必须排在首位。
					if ui.PrimaryButton(c, "取消").AutoFocus().Clicked() {
						*open = false
					}
					if ui.Button(c, action).TextColor(t.Danger).Clicked() {
						confirmed = true
						*open = false
					}
				})
			})
		})
	})
	return confirmed
}

// rename 把会话改名；名称为空时清除名称。
func (a *App) rename(id, name string) {
	go func() {
		err := a.service.RenameSession(context.Background(),
			protocol.RenameSessionRequest{SessionID: id, Title: strings.TrimSpace(name)})
		a.win.Update(func() {
			if err != nil {
				a.err = err.Error()
				return
			}
			a.refresh()
		})
	}()
}

// remove 删除会话；运行中的会话会被核心拒绝，错误显示在侧栏底部。
func (a *App) remove(id string) {
	go func() {
		err := a.service.DeleteSession(context.Background(),
			protocol.DeleteSessionRequest{SessionID: id})
		a.win.Update(func() {
			if err != nil {
				a.err = err.Error()
				return
			}
			a.dropChat(id)
			a.refresh()
			a.refreshHistory() // 删的可能是任务会话
		})
	}()
}

// sessionDialogs 集中管理会话相关的模态对话框状态。
type sessionDialogs struct {
	renameID, renameText string
	renameOpen           bool
	deleteID             string
	deleteOpen           bool
	groupDelete          groupDeletion

	// 工作目录不存在时的提示：指向打不开的会话，以及上一次新建目录失败的原因。
	cwdGoneChat *chat
	cwdGoneErr  string
	cwdGoneOpen bool

	reopenChat *chat
	reopenOpen bool
}

// clearTransient 关闭只针对当前会话的提示框。
func (d *sessionDialogs) clearTransient() {
	d.cwdGoneOpen, d.cwdGoneErr, d.reopenOpen = false, "", false
}

// dialogs 构建重命名对话框和删除确认。
func (a *App) dialogs(c *ui.Context) {
	d := &a.dialog
	compactModal(c, "rename-session", &d.renameOpen, func() {
		ui.Text(c, "重命名会话").FontSize(dialogSize).Bold()
		submit := ui.TextInput(c, &d.renameText).AutoFocus().Width(320).Submitted()
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			cancel := ui.Button(c, "取消").Clicked()
			save := ui.PrimaryButton(c, "保存").Clicked()
			if save || submit {
				a.rename(d.renameID, d.renameText)
			}
			if cancel || save || submit {
				d.renameOpen = false
			}
		})
	})
	message := "删除后无法恢复"
	if ch := a.chats[d.deleteID]; ch != nil {
		if n := ch.dirtyTabs(); n > 0 {
			message = fmt.Sprintf("删除后无法恢复，文件面板里 %d 个未保存的修改也会丢掉", n)
		}
	}
	if showAlert(c, "delete-session", &d.deleteOpen,
		"删除这个会话？", message, "删除会话") {
		a.remove(d.deleteID)
	}
	a.cwdGoneDialog(c)
	a.worktreeDialogs(c)
	a.reopenDialog(c)
	a.unsavedDialog(c)
	a.fileCreateDialog(c)
	a.groupDeleteDialog(c)
	a.mermaid.showPreview(c)
}

// groupDeleteDialog 让用户核对删除范围，并提示文件标签里的未保存修改。
func (a *App) groupDeleteDialog(c *ui.Context) {
	p := &a.dialog.groupDelete
	if p.deleting {
		showAlert(c, "group-delete-progress", &p.deleting, "正在删除会话…", "", "")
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
	message := fmt.Sprintf("「%s」组涉及 %d 个工作目录。\n", p.title, p.cwdCount) +
		"会话记录删除后无法恢复。文件和运行中的会话将保留"
	if dirty > 0 {
		message += fmt.Sprintf("。\n有 %d 个文件标签尚未保存，删除对应会话会丢失这些修改", dirty)
	}
	if showAlert(c, "group-delete", &p.open, title, message, "删除会话") {
		a.deleteGroupSessions()
	} else if !p.open {
		*p = groupDeletion{}
	}
}

// reopenDialog 让用户在会话失效后显式恢复，失败时保留对话框供再次尝试。
func (a *App) reopenDialog(c *ui.Context) {
	d := &a.dialog
	ch := d.reopenChat
	if ch == nil || a.current != ch || a.showTasks || a.chats[ch.id] != ch {
		d.reopenOpen = false
		return
	}
	compactModal(c, "reopen-dialog", &d.reopenOpen, func() {
		ui.Text(c, "需要重新打开会话").FontSize(dialogSize).Bold()
		ui.Text(c, ch.err).TextColor(c.Theme().TextMuted).Width(360)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			ui.Button(c, "取消").OnClick(func() { d.reopenOpen = false })
			ui.PrimaryButton(c, "重新打开").
				Disabled(ch.run.Running || ch.loading || ch.paging).
				OnClick(func() { a.reopen(ch) })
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
		ui.Text(c, "工作目录不可用").FontSize(dialogSize).Bold()
		message := "工作目录 " + shortPath(ch.cwd) + " 已不存在。可以在原路径新建一个空目录"
		action := "新建目录"
		if record.Root != "" {
			message = "可以从原分支「" + record.Branch + "」将工作树恢复到 " + shortPath(record.Root)
			action = "恢复工作树"
		}
		ui.Text(c, message).TextColor(t.TextMuted).Width(360)
		if d.cwdGoneErr != "" {
			ui.Text(c, d.cwdGoneErr).TextColor(t.Danger).Width(360)
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			cancel := ui.Button(c, "取消").Clicked()
			del := false
			if ch.id != "" {
				del = ui.Button(c, "删除会话").Disabled(a.worktreeBlocked(ch.cwd)).Clicked()
			}
			rebuild := ui.PrimaryButton(c, action).
				Disabled(a.worktreeBlocked(ch.cwd) || record.Root != "" && a.worktreeBusy()).Clicked()
			switch {
			case rebuild && record.Root != "":
				a.restoreCwdWorktree(ch, record)
			case rebuild:
				a.createCwd(ch)
			case del:
				d.cwdGoneOpen, d.cwdGoneErr = false, ""
				d.deleteID, d.deleteOpen = ch.id, true
			case cancel:
				d.cwdGoneOpen, d.cwdGoneErr = false, ""
			}
		})
	})
}
