package gui

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// changesCard 渲染检查器里的「更改」审查工作台正文。
func (a *App) changesCard(c *ui.Context, t *ui.Theme, ch *chat, cardW float32) {
	cp := ch.changes
	ui.Column(c.Key("changes-card")).Grow(1).MinHeight(0).Focusable().Bind(&cp.focus).
		Children(func() {
			a.changeShortcuts(c, ch)
			a.changeBar(c, t, ch)
			if cp.set.err != "" && len(cp.set.files) > 0 {
				ui.Text(c, cp.set.err).TextColor(t.Danger).FontSize(captionSize).
					Selectable().Padding(space2, space3)
			}
			if cp.set.truncated {
				ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(space1+2, space3).
					Background(bannerBg(t.Warning)).BorderWidth(0, 0, 1, 0).BorderColor(t.Warning).
					Children(func() {
						ui.Text(c, fmt.Sprintf("更改文件过多，仅显示前 %d 个", changeLimit)).
							FontSize(captionSize).TextColor(t.Text)
					})
			}
			switch {
			case !cp.loaded:
				panelLoading(c, t, "正在读取工作区更改…")
			case cp.set.err != "" && len(cp.set.files) == 0:
				panelError(c, t, "无法读取工作区更改", cp.set.err, "重试",
					func() { a.refreshChanges(ch) })
			case len(cp.set.files) == 0:
				panelEmpty(c, t, diffIcon, "没有更改", "工作目录与 HEAD 一致", "刷新",
					func() { a.refreshChanges(ch) })
			case cp.treeHidden:
				a.changeContent(c, t, ch)
			default:
				maxTree := max(cardW*0.45, treeMin)
				cp.treeWidth = min(max(cp.treeWidth, treeMin), maxTree)
				ui.Split(c, &cp.treeWidth, func() { a.changeOutline(c, t, ch) },
					func() { a.changeContent(c, t, ch) }).
					SplitReset(treeDefault).Grow(1).MinHeight(0)
			}
			if cp.loaded && len(cp.set.files) > 0 {
				a.commitBar(c, t, ch)
			}
		})
}

func (a *App) changeShortcuts(c *ui.Context, ch *chat) {
	cp := ch.changes
	c.OnShortcut(ui.Cmd, ui.KeyBracketLeft, func() {
		a.stepFile(ch, -1)
		cp.focus.Focus(c)
	})
	c.OnShortcut(ui.Cmd, ui.KeyBracketRight, func() {
		a.stepFile(ch, 1)
		cp.focus.Focus(c)
	})
	if v := cp.view; v != nil && v.diff != nil {
		c.OnShortcut(ui.Alt, ui.KeyUp, func() { v.navigateDiff(editor.PreviousHunk) })
		c.OnShortcut(ui.Alt, ui.KeyDown, func() { v.navigateDiff(editor.NextHunk) })
	}
}

func (a *App) changeBar(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	ui.Row(c).Height(tabBarHeight(c)).Shrink(0).AlignItems(ui.Center).Gap(space1/2).
		Padding(0, tabInset).DragWindow().
		Children(func() {
			treeToggle(c, t, &cp.treeHidden)
			ui.Text(c, "更改").FontSize(uiSize).Padding(0, space1+2).SingleLine()
			if n := len(cp.set.files); n > 0 {
				ui.Text(c, compactCount(n)).FontSize(captionSize).TextColor(t.TextMuted).
					Padding(0, space1).Radius(radiusXS).Background(fillSubtle(t)).SingleLine()
			}
			ui.Box(c).Grow(1).MinWidth(0)
			layout := "并排"
			if cp.split {
				layout = "合并"
			}
			textButton(c, t, layout, "切换并排与合并显示", func() { cp.split = !cp.split })
			iconButton(c.Key("refresh-changes"), t, rotateCCWIcon, "刷新更改", barButton,
				func() { a.refreshChanges(ch) })
			a.inspectorActions(c, t, ch)
		})
}

func (a *App) changeOutline(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	var clicked string
	var prefix ui.Element
	cp.tree.Prefix = func(r ui.OutlineRow) { prefix = filePrefix(c, t, r) }
	outlineTree(c, t, &cp.tree, &cp.chosen, cp.roots, cp.children, func(item string) {
		chg, isFile := cp.files[item]
		exists := !isFile || chg.kind != changeDeleted
		prefix.ContextMenu(func(m *ui.Menu) { pathItems(m, ch.cwd, item, exists) })
		a.changeItem(c, t, ch, item, &clicked)
	}).OnChange(func() { a.showChosen(ch) })
	cp.tree.Prefix = nil
	if cp.reveal {
		for i := range cp.tree.Rows() {
			if cp.tree.Item(i) == cp.selected {
				cp.tree.List.ScrollIntoView(i)
				cp.reveal = false
				break
			}
		}
	}
	if clicked != "" {
		chooseDir(&cp.chosen, &cp.tree.Open, clicked)
	}
}

func (a *App) changeItem(c *ui.Context, t *ui.Theme, ch *chat, item string, clicked *string) {
	chg, isFile := ch.changes.files[item]
	exists := !isFile || chg.kind != changeDeleted
	row := treeItem(c, t, isFile).Padding(space1, space2, space1, 0).
		ContextMenu(func(m *ui.Menu) { pathItems(m, ch.cwd, item, exists) })
	row.Children(func() {
		if isFile {
			renderFileIcon(c, t, fileIcon(item))
		}
		ui.Text(c, path.Base(item)).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
		if isFile {
			changeTags(c, t, chg)
		}
	})
	if !isFile && row.Clicked() {
		*clicked = item
	}
}

func changeTags(c *ui.Context, t *ui.Theme, chg fileChange) {
	tag := func(text string, color ui.Color) {
		ui.Text(c, text).FontSize(captionSize).TextColor(color).SingleLine().Shrink(0)
	}
	if chg.added > 0 {
		tag("+"+strconv.Itoa(chg.added), t.Success)
	}
	if chg.removed > 0 {
		tag("−"+strconv.Itoa(chg.removed), t.Danger)
	}
	color := t.Warning
	switch chg.kind {
	case changeAdded:
		color = t.Success
	case changeDeleted, changeConflict:
		color = t.Danger
	case changeRenamed:
		color = accentFg(t)
	}
	tag(chg.kind.letter(), color)
}

func (a *App) changeContent(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		v := cp.view
		if v == nil {
			panelEmpty(c, t, diffIcon, "未选择文件", "从左侧更改树选择一个文件查看对比", "", nil)
			return
		}
		ui.Column(c.Key("change-" + v.path)).Grow(1).MinHeight(0).Children(func() {
			a.changeHeader(c, t, ch)
			switch {
			case v.note != "":
				ui.Text(c, v.note).FontSize(captionSize).TextColor(t.TextMuted).
					Padding(space2, space3)
			case v.diff == nil:
				panelLoading(c, t, "正在读取对比…")
			default:
				v.diff.Font = codeFont
				v.diff.Layout = editor.DiffUnified
				if cp.split {
					v.diff.Layout = editor.DiffSplit
				}
				editor.DiffView(c, v.diff).Grow(1).FillWidth()
				if v.firstHunkPending && !v.diff.Comparing() {
					v.firstHunkPending = false
					v.diff.GoToHunk(0)
					c.Invalidate()
				}
			}
		})
	})
}

func (a *App) changeHeader(c *ui.Context, t *ui.Theme, ch *chat) {
	cp, v := ch.changes, ch.changes.view
	chg := cp.files[v.path]
	ui.Row(c).Height(controlHeightMD+space1).AlignItems(ui.Center).Gap(space1).
		Padding(0, space2).BorderWidth(0, 0, 1, 0).BorderColor(borderSubtle(t)).
		Children(func() {
			a.changeFiles(c, t, ch)
			ui.Text(c, path.Base(v.path)).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0).
				Tooltip(v.path)
			a.changeStats(c, t, v)
			a.changeMoreMenu(c, t, ch, v, chg)
		})
}

func (a *App) changeFiles(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	index := slices.Index(cp.paths, cp.selected)
	changeButton(c.Key("previous-file"), t, chevronLeftIcon, "上一个文件 (⌘[)", index <= 0,
		func() {
			a.stepFile(ch, -1)
			cp.focus.Focus(c)
		})
	ui.Text(c, fmt.Sprintf("%d/%d", index+1, len(cp.paths))).
		FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Shrink(0)
	changeButton(c.Key("next-file"), t, chevronIcon, "下一个文件 (⌘])", index+1 >= len(cp.paths),
		func() {
			a.stepFile(ch, 1)
			cp.focus.Focus(c)
		})
}

func (a *App) changeStats(c *ui.Context, t *ui.Theme, v *changeView) {
	d := v.diff
	if d == nil {
		return
	}
	if v.firstHunkPending || d.Comparing() {
		ui.Text(c, "正在比较…").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		return
	}
	added, removed := d.Stats()
	if added+removed > 0 {
		diffPill(c, t, added, removed)
	}
	if len(d.Hunks()) == 0 {
		return
	}
	changeButton(c.Key("previous-hunk"), t, arrowUpIcon, "上一处改动 (⌥↑)", false,
		func() { v.navigateDiff(editor.PreviousHunk) })
	changeButton(c.Key("next-hunk"), t, arrowDownIcon, "下一处改动 (⌥↓)", false,
		func() { v.navigateDiff(editor.NextHunk) })
}

func (a *App) changeMoreMenu(
	c *ui.Context, t *ui.Theme, ch *chat, v *changeView, chg fileChange,
) {
	if v.diff != nil && !v.firstHunkPending && !v.diff.Comparing() {
		selection, hasSel := v.diff.SelectedLines()
		tip := "先点击或拖选工作区一侧的行号"
		canQuote := hasSel && selection.Side == editor.DiffNew && chg.kind != changeDeleted
		if canQuote {
			tip = "引用选中行到对话"
		}
		uiIconButton(c.Key("quote-diff"), t, plusIcon, tip, barButton, false, !canQuote, func() {
			a.quoteDiffToComposer(ch, v)
		})
	}
	more := ui.ButtonBase(c.Key("change-more")).Size(barButton, barButton).Radius(radiusSM).
		Justify(ui.Center).AlignItems(ui.Center).Label("更多操作").Tooltip("更多操作")
	switch {
	case more.Pressed():
		more.Background(fillPressed(t))
	case more.Hovered():
		more.Background(fillHover(t))
	}
	var action func()
	more.Menu(func(m *ui.Menu) {
		if v.diff != nil && !v.diff.Comparing() {
			if i, inside := v.diff.CurrentHunk(); inside && chg.kind == changeModified &&
				!strings.ContainsRune(chg.status, 'T') {
				if m.Item("还原此改动块…").Chosen() {
					action = func() { a.askRevert(ch, v, chg, i) }
				}
			}
		}
		if m.Item("还原整个文件…").Chosen() {
			action = func() { a.askRevert(ch, v, chg, -1) }
		}
		m.Separator()
		if m.Item("在文件面板打开").Disabled(chg.kind == changeDeleted).Chosen() {
			action = func() { a.openChangeFile(ch) }
		}
	})
	if action != nil {
		action()
	}
	more.Children(func() { ui.Icon(c, moreIcon).FontSize(iconMD).TextColor(t.TextMuted) })
}

func (a *App) commitBar(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	ui.Row(c.Key("commit-bar")).AlignItems(ui.Center).Gap(space2).
		Padding(space2, space3).BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t)).
		Children(func() {
			commit := func() { a.commitAll(ch) }
			uiTextField(c, t, "commit-msg", &cp.commitMsg, "输入提交说明…", false).
				Grow(1).MinWidth(0).Disabled(cp.committing).OnSubmit(commit)
			disabled := cp.committing || cp.loading || strings.TrimSpace(cp.commitMsg) == ""
			label := "提交所列更改"
			if cp.committing {
				label = "提交中…"
			}
			uiButton(c, t, btnPrimary, nil, label, disabled, commit)
		})
}

func (a *App) askRevert(ch *chat, v *changeView, file fileChange, hunk int) {
	a.revertConfirm = &revertRequest{
		ch: ch, cp: ch.changes, file: file, hunk: hunk, version: v.version, open: true,
	}
}

func (a *App) revertConfirmDialog(c *ui.Context) {
	req := a.revertConfirm
	if req == nil || !req.open {
		return
	}
	title := "还原文件 " + path.Base(req.file.path) + "？"
	msg := "此操作会将暂存区和工作区中的这个文件还原到 HEAD 状态，未提交的修改无法恢复"
	action := "还原文件"
	if req.file.untracked {
		msg = "这个文件尚未跟踪，将移入废纸篓"
	} else if req.file.kind == changeAdded {
		msg = "这个文件是新增文件，还原时会从暂存区和工作区删除"
	} else if req.file.kind == changeRenamed {
		msg += "。同时恢复原路径 " + req.file.orig
	}
	if req.hunk >= 0 {
		title = fmt.Sprintf("还原第 %d 处改动块？", req.hunk+1)
		msg = "该改动块在工作区中的修改会被撤销并写回文件"
		action = "还原改动块"
	}
	if confirmDialog(c, "revert-confirm", &req.open, title, msg, action, true) {
		a.confirmRevert(req)
		a.revertConfirm = nil
		return
	}
	if !req.open {
		a.revertConfirm = nil
	}
}

func changeButton(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, label string, disabled bool, click func(),
) ui.Element {
	return uiIconButton(c, t, glyph, label, barButton, false, disabled, click)
}
