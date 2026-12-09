package gui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *App) worktreeMenu(c *ui.Context, t *ui.Theme, ch *chat, anchor ui.Element) {
	d := a.wt.picker
	if d == nil || d.ch != ch || !d.open || !a.worktreePickerCurrent(d) {
		return
	}
	fresh, busy := ch.fresh(), a.worktreeBusy()
	ui.PopoverBase(c.Key("worktree-menu"), anchor, &d.open, func(panel ui.Element) {
		const maxWidth = 380
		popupPanel(panel, t).MinWidth(min(anchor.Bounds().W, maxWidth)).MaxWidth(maxWidth).
			Margin(space1, 0, space1, 0).FocusGroup(ui.Vertical)
		ui.Scroll(c.Key("worktrees")).MaxHeight(dropdownMaxHeight).Children(func() {
			var curEntry *worktreeEntry
			var others []worktreeEntry
			for _, entry := range d.list.entries {
				if entry.bare || entry.missing {
					continue
				}
				if entry.cwd == d.list.root {
					e := entry
					curEntry = &e
					continue
				}
				others = append(others, entry)
			}
			if curEntry != nil {
				ui.Text(c, "当前工作树").FontSize(captionSize).TextColor(t.TextMuted).
					Padding(space1, space2)
				a.worktreeCurrentEntry(c, t, *curEntry)
			}
			if len(others) > 0 {
				if curEntry != nil {
					ui.Divider(c).Margin(space1, space1)
				}
				header := "切换到工作树"
				if !fresh {
					header = "切换或新建会话"
				}
				ui.Text(c, header).FontSize(captionSize).TextColor(t.TextMuted).
					Padding(space1, space2)
				for _, entry := range others {
					a.worktreeMenuEntry(c.Key(entry.cwd), t, d, entry, fresh, busy)
				}
			}
			if fresh || d.list.common != "" {
				ui.Divider(c).Margin(space1, space1)
			}
			if d.list.common != "" {
				directoryMenuItem(c.Key("create-worktree"), t, plusIcon, "新建工作树…", busy, func() {
					d.open, d.createOpen = false, true
					d.name, d.branch, d.createErr = "", "", ""
				})
			}
			if fresh {
				directoryMenuItem(c.Key("choose-folder"), t, folderIcon, "选择文件夹…", false, func() {
					d.open = false
					a.pickDirectory(ch, func(cwd string) { a.useWorktree(d, cwd) })
				})
			}
		})
	})
}

func (a *App) worktreeCurrentEntry(c *ui.Context, t *ui.Theme, entry worktreeEntry) {
	label := worktreeEntryName(entry)
	row := ui.Row(c.Key("current-wt")).AlignItems(ui.Center).Gap(space2).
		Padding(space1+1, space2).Radius(radiusSM).Background(fillSelected(t)).
		Tooltip(shortPath(entry.cwd))
	row.Children(func() {
		ui.Icon(c, checkIcon).FontSize(iconSM).TextColor(accentFg(t)).Shrink(0)
		ui.Text(c, label).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
		iconButton(c.Key("reveal-current"), t, folderIcon, revealLabel(), barButton, func() {
			mygo.Shell.ShowItemInFolder(entry.cwd)
		})
	})
}

func (a *App) worktreeMenuEntry(
	c *ui.Context, t *ui.Theme, d *worktreePicker, entry worktreeEntry, fresh, busy bool,
) ui.Element {
	name := worktreeEntryName(entry)
	canRemove := worktreeRemoveReason(*d.list, entry) == ""
	row := popupItem(ui.Row(c).AlignItems(ui.Center).Gap(space1), t).
		Tooltip(shortPath(entry.cwd))
	if row.Hovered() {
		row.Background(fillHover(t))
	}
	row.ContextMenu(func(m *ui.Menu) {
		dirItems(m, entry.cwd)
		if canRemove {
			m.Separator()
			if m.Item("移除工作树…").Disabled(busy).Chosen() {
				a.inspectWorktreeRemoval(d, entry)
			}
		}
	})
	row.Children(func() {
		btn := ui.ButtonBase(c.Key("pick")).Grow(1).MinWidth(0).Justify(ui.Start).
			AlignItems(ui.Center).Gap(space1 + 2).Label(name).Disabled(busy).
			OnClick(func() { a.useExistingWorktree(d, entry) })
		btn.Children(func() {
			ui.Text(c, name).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
			if !fresh {
				ui.Text(c, "在此新建会话").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
			}
		})
		// 为行内操作保留空间，避免浮层在悬停或聚焦时改变宽度。
		actions := ui.Row(c.Key("actions")).Gap(space1).Shrink(0)
		if !row.Hovered() && !row.FocusWithin() {
			actions.Invisible()
		}
		actions.Children(func() {
			iconButton(c.Key("reveal"), t, folderIcon, revealLabel(), barButton, func() {
				mygo.Shell.ShowItemInFolder(entry.cwd)
			})
			if canRemove {
				uiIconButton(c.Key("remove"), t, trashIcon, "移除工作树…", barButton,
					false, busy, func() { a.inspectWorktreeRemoval(d, entry) })
			}
		})
	})
	return row
}

func worktreeEntryName(entry worktreeEntry) string {
	branch := entry.branch
	if branch == "" {
		branch = entry.head[:min(8, len(entry.head))]
	}
	name := filepath.Base(entry.cwd)
	if entry.main && branch != "" {
		return branch
	}
	if branch != "" && branch != name {
		return name + " · " + branch
	}
	return name
}

func directoryMenuItem(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, label string, disabled bool, run func(),
) ui.Element {
	row := popupItem(ui.ButtonBase(c).Label(label).Justify(ui.Start).
		AlignItems(ui.Center).Gap(space2).FocusRing(false).Disabled(disabled), t)
	if !disabled {
		if row.Hovered() || row.FocusVisible() {
			row.Background(fillHover(t))
		}
		row.OnClick(run)
	} else {
		row.Opacity(disabledAlpha)
	}
	return row.Children(func() {
		if glyph != nil {
			ui.Icon(c, glyph).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		}
		ui.Text(c, label).FontSize(uiSize).SingleLine().MinWidth(0)
	})
}

func (a *App) worktreeDialogs(c *ui.Context) {
	d := a.wt.picker
	if d == nil || !a.worktreePickerCurrent(d) {
		return
	}
	if d.createOpen {
		a.worktreeCreateDialog(c, d)
	}
	if cwd := d.confirmCwd; cwd != "" {
		open := true
		if confirmDialog(c, "worktree-directory", &open, "关闭终端并更换工作目录？",
			"更换到 "+shortPath(cwd)+" 将关闭当前会话的终端", "关闭终端并更换", true) &&
			d.ch.fresh() && a.canChangeDirectory(d.ch) {
			a.setCwd(d.ch, cwd)
		}
		if !open {
			d.confirmCwd = ""
		}
	}
	if p := d.removal; p != nil {
		a.worktreeRemovalDialog(c, d, p)
	}
}

func (a *App) worktreeCreateDialog(c *ui.Context, d *worktreePicker) {
	t := c.Theme()
	busy := a.worktreeBusy()
	compactModal(c, "new-worktree", &d.createOpen, func() {
		ui.Text(c, "新建工作树").FontSize(headingSize).Bold()
		ui.Column(c.Key("worktree-fields")).Width(360).Gap(space2).Children(func() {
			uiFormRow(c, "工作树名称", func() {
				uiTextField(c, t, "name", &d.name, "留空自动生成", false).
					Grow(1).MinWidth(0).Label("工作树名称").AutoFocus().Disabled(busy).
					OnSubmit(func() { a.createWorktree(d) })
			})
			uiFormRow(c, "分支名称", func() {
				uiTextField(c, t, "branch", &d.branch, "留空自动生成", false).
					Grow(1).MinWidth(0).Label("分支名称").Disabled(busy).
					OnSubmit(func() { a.createWorktree(d) })
			})
		})
		if d.createErr != "" {
			ui.Text(c, d.createErr).Width(360).FontSize(captionSize).TextColor(t.Danger)
		}
		ui.Row(c).Gap(space2).Justify(ui.End).Children(func() {
			cancel, label := "取消", "创建"
			if a.wt.creating {
				cancel, label = "关闭", "正在创建…"
			}
			uiButton(c, t, btnSecondary, nil, cancel, false, func() { d.createOpen = false })
			uiButton(c, t, btnPrimary, nil, label, busy, func() { a.createWorktree(d) })
		})
	})
}

func (a *App) worktreeRemovalDialog(c *ui.Context, d *worktreePicker, p *worktreeRemoval) {
	if p.loading || a.worktreeBlocked(p.entry.cwd) {
		return
	}
	var message strings.Builder
	fmt.Fprintf(&message, "%s\n%s\n检出目录将移入废纸篓，分支和会话历史会保留",
		p.entry.branch, shortPath(p.entry.cwd))
	if p.ignoredCount > 0 {
		fmt.Fprintf(&message, "\n含 %d 个被 Git 忽略的文件或目录，将随检出目录一并移入废纸篓",
			p.ignoredCount)
	} else {
		message.WriteString("\n之后产生的 Git 忽略文件也会随检出目录移入废纸篓")
	}
	if len(p.refs) != 0 {
		message.WriteString("\n关联会话")
		for _, ref := range p.refs {
			name := ref.Title
			if name == "" {
				name = "新会话"
			}
			message.WriteString("\n" + name)
		}
	}
	open := true
	if confirmDialog(c, "remove-worktree", &open,
		"移除工作树？", message.String(), "移除工作树", true) {
		a.removeWorktree(d, p)
	}
	if !open {
		d.removal = nil
	}
}
