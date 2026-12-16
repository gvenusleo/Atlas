package gui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	wtEntryActionsStyle = s.Of(
		s.Gap(space1), s.NoShrink(true),
		s.Invisible(true),
		s.GroupHover(s.Invisible(false)),
		s.GroupFocusWithin(s.Invisible(false)),
	)
	dirMenuItemStyle = s.Of(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	)
)

func (a *App) worktreeMenu(ch *chat, anchor ui.Element) {
	anchorSize := anchor.Size()
	ui.DynamicOn(func() *worktreePicker {
		_ = a.wtRev.Get()
		d := a.wt.picker
		if d == nil || d.ch != ch || d.list == nil || !a.worktreePickerCurrent(d) {
			return nil
		}
		return d
	}, func(d *worktreePicker) {
		if d == nil {
			return
		}
		ui.PopoverBase(anchor, d.open, func(panel ui.Element) {
			const maxWidth = 380
			popupPanel(panel).Style(
				s.MinWidth(func() s.Length { return s.Px(min(anchorSize.Get().Width, maxWidth)) }),
				s.MaxWidth(maxWidth),
			).FocusGroup(ui.Vertical)
			type wtMenuState struct {
				fresh  bool
				busy   bool
				common string
				hasCur bool
				cur    worktreeEntry
				others []worktreeEntry
			}
			menuState := ui.NewMemoFunc(func() wtMenuState {
				_ = a.wtRev.Get()
				ch.stateRev.Get()
				st := wtMenuState{
					fresh:  ch.fresh(),
					busy:   a.worktreeBusy(),
					common: d.list.common,
				}
				for _, entry := range d.list.entries {
					if entry.bare || entry.missing {
						continue
					}
					if entry.cwd == d.list.root {
						st.hasCur, st.cur = true, entry
						continue
					}
					st.others = append(st.others, entry)
				}
				return st
			}, func(a, b wtMenuState) bool {
				return a.fresh == b.fresh && a.busy == b.busy && a.common == b.common &&
					a.hasCur == b.hasCur && a.cur == b.cur && slices.Equal(a.others, b.others)
			})
			ui.ScrollView().Key("worktrees").Style(s.MaxHeight(dropdownMaxHeight)).Children(func() {
				ui.Dynamic(func() {
					st := menuState.Get()
					if st.hasCur {
						ui.Text("当前工作树").Style(
							s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
							s.Padding(space1, space2),
						)
						a.worktreeCurrentEntry(st.cur)
					}
					if len(st.others) > 0 {
						if st.hasCur {
							ui.Divider().Style(s.Margin(space1, space1))
						}
						header := "切换到工作树"
						if !st.fresh {
							header = "切换或新建会话"
						}
						ui.Text(header).Style(
							s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
							s.Padding(space1, space2),
						)
						for _, entry := range st.others {
							a.worktreeMenuEntry(d, entry, st.fresh, st.busy)
						}
					}
					if st.fresh || st.common != "" {
						ui.Divider().Style(s.Margin(space1, space1))
					}
					if st.common != "" {
						directoryMenuItem(plusIcon, "新建工作树…", st.busy, func() {
							d.open.Set(false)
							d.name.Set("")
							d.branch.Set("")
							d.createErr.Set("")
							d.createOpen.Set(true)
							a.bumpWorktree()
						})
					}
					if st.fresh {
						directoryMenuItem(folderIcon, "选择文件夹…", false, func() {
							d.open.Set(false)
							a.pickDirectory(ch, func(cwd string) { a.useWorktree(d, cwd) })
						})
					}
				})
			})
		}, ui.Placement{Offset: space1})
	})
}

func (a *App) worktreeCurrentEntry(entry worktreeEntry) {
	label := worktreeEntryName(entry)
	row := ui.Row().Key("current-wt").Style(
		s.Align(s.Center), s.Gap(space2), s.Padding(space1+1, space2),
		s.Radius(radiusSM), s.Background(tokenFillSelected),
	).Tooltip(shortPath(entry.cwd))
	row.Children(func() {
		ui.Icon(checkIcon).Style(
			s.FontSize(iconSM), s.NoShrink(true),
			s.TextColor(s.Palette.Accent),
		)
		ui.Text(label).Style(s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		iconButton(folderIcon, revealLabel(), barButton, func() {
			mygo.Shell.ShowItemInFolder(entry.cwd)
		})
	})
}

func (a *App) worktreeMenuEntry(
	d *worktreePicker, entry worktreeEntry, fresh, busy bool,
) ui.Element {
	name := worktreeEntryName(entry)
	canRemove := worktreeRemoveReason(*d.list, entry) == ""
	row := popupHoverItem(ui.Row().Key(entry.cwd).Group().Style(s.Align(s.Center), s.Gap(space1))).
		Tooltip(shortPath(entry.cwd))
	row.ContextMenu(func(m *ui.Menu) {
		dirItems(m, entry.cwd)
		if canRemove {
			m.Separator()
			m.Item("移除工作树…").Disabled(busy).OnClick(func() {
				a.inspectWorktreeRemoval(d, entry)
			})
		}
	})
	row.Children(func() {
		btn := ui.ButtonBase().Key("pick").Style(
			s.Grow(1), s.MinWidth(0), s.Justify(s.Start), s.Align(s.Center), s.Gap(space1+2),
		).Label(name).Disabled(busy).OnClick(func() { a.useExistingWorktree(d, entry) })
		btn.Children(func() {
			ui.Text(name).Style(s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if !fresh {
				ui.Text("在此新建会话").Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			}
		})
		// 为行内操作保留空间，避免浮层在悬停或聚焦时改变宽度。
		ui.Row().Key("actions").Style(wtEntryActionsStyle).Children(func() {
			iconButton(folderIcon, revealLabel(), barButton, func() {
				mygo.Shell.ShowItemInFolder(entry.cwd)
			})
			if canRemove {
				uiIconButton(trashIcon, "移除工作树…", barButton, false, busy,
					func() { a.inspectWorktreeRemoval(d, entry) })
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
	glyph *ui.SVG, label string, disabled bool, run func(),
) ui.Element {
	row := popupHoverItem(ui.ButtonBase().Label(label).Style(dirMenuItemStyle).
		FocusRing(false).Disabled(disabled))
	if !disabled && run != nil {
		row.OnClick(run)
	}
	return row.Children(func() {
		if glyph != nil {
			ui.Icon(glyph).Style(
				s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		}
		ui.Text(label).Style(s.FontSize(uiSize), s.SingleLine(true), s.MinWidth(0))
	})
}

func (a *App) worktreeDialogs() {
	ui.DynamicOn(func() *worktreePicker {
		_ = a.wtRev.Get()
		d := a.wt.picker
		if d == nil || !a.worktreePickerCurrent(d) {
			return nil
		}
		return d
	}, func(d *worktreePicker) {
		if d == nil {
			return
		}
		a.worktreeCreateDialog(d)
		a.worktreeConfirmCwdDialog(d)
		a.worktreeRemovalDialog(d)
	})
}

func (a *App) worktreeConfirmCwdDialog(d *worktreePicker) {
	ui.Watch(d.confirmOpen.Get, func(open, prev bool) {
		if prev && !open {
			d.confirmCwd = ""
		}
	})
	confirmDialog("worktree-directory", d.confirmOpen,
		"关闭终端并更换工作目录？",
		func() string {
			_ = a.wtRev.Get()
			if d.confirmCwd == "" {
				return ""
			}
			return "更换到 " + shortPath(d.confirmCwd) + " 将关闭当前会话的终端"
		},
		"关闭终端并更换", true,
		func() {
			cwd := d.confirmCwd
			d.confirmCwd = ""
			if cwd != "" && d.ch.fresh() && a.canChangeDirectory(d.ch) {
				a.setCwd(d.ch, cwd)
			}
		},
	)
}

func (a *App) worktreeCreateDialog(d *worktreePicker) {
	busy := func() bool {
		_ = a.wtRev.Get()
		return a.worktreeBusy()
	}
	compactModal("new-worktree", d.createOpen, func(_ ui.Element) {
		ui.Text("新建工作树").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
		ui.Column().Key("worktree-fields").Style(s.Width(360), s.Gap(space2)).Children(func() {
			uiFormRow("工作树名称", func() {
				uiTextField("name", d.name, "留空自动生成", false).
					OnSubmit(func() { a.createWorktree(d) }).
					Label("工作树名称").AutoFocus().Disabled(busy).
					Style(s.Grow(1), s.MinWidth(0))
			})
			uiFormRow("分支名称", func() {
				uiTextField("branch", d.branch, "留空自动生成", false).
					OnSubmit(func() { a.createWorktree(d) }).
					Label("分支名称").Disabled(busy).
					Style(s.Grow(1), s.MinWidth(0))
			})
		})
		ui.Show(func() bool { return d.createErr.Get() != "" }, func() {
			ui.Text(d.createErr).Style(
				s.Width(360), s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
			)
		})
		ui.Row().Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
			uiButton(btnSecondary, nil, func() string {
				_ = a.wtRev.Get()
				if a.wt.creating {
					return "关闭"
				}
				return "取消"
			}, false, func() { d.createOpen.Set(false) })
			uiButton(btnPrimary, nil, func() string {
				_ = a.wtRev.Get()
				if a.wt.creating {
					return "正在创建…"
				}
				return "创建"
			}, busy, func() { a.createWorktree(d) })
		})
	})
}

func (a *App) worktreeRemovalDialog(d *worktreePicker) {
	ui.Watch(d.removalOpen.Get, func(open, prev bool) {
		if prev && !open {
			d.removal = nil
		}
	})
	ui.Watch(func() bool {
		_ = a.wtRev.Get()
		p := d.removal
		return d.removalOpen.Get() && (p == nil || p.loading || a.worktreeBlocked(p.entry.cwd))
	}, func(invalid, _ bool) {
		if invalid && d.removalOpen.Peek() {
			d.removalOpen.Set(false)
		}
	})
	confirmDialog("remove-worktree", d.removalOpen,
		"移除工作树？",
		func() string {
			_ = a.wtRev.Get()
			p := d.removal
			if p == nil || p.loading || a.worktreeBlocked(p.entry.cwd) {
				return ""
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
			return message.String()
		},
		"移除工作树", true,
		func() {
			if p := d.removal; p != nil {
				a.removeWorktree(d, p)
			}
		},
	)
}
