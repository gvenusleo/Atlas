package gui

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const (
	scopeTriggerMaxW     = 160
	scopeMenuMinW        = 220
	scopeMenuMaxW        = 280
	scopeCommitsMaxH     = 168
	changeBarStatsMinW   = 380
	changeHeaderCompactW = 380
	changeSectionHeadH   = controlHeightMD + space1
)

// changesCard 渲染检查器里的「更改」只读差异工作台正文。
func (a *App) changesCard(c *ui.Context, t *ui.Theme, ch *chat, cardW float32) {
	cp := ch.changes
	if cp == nil {
		return
	}
	contentW := cardW
	if !cp.treeHidden {
		maxTree := max(cardW*0.42, treeMin)
		cp.treeWidth = min(max(cp.treeWidth, treeMin), maxTree)
		contentW = max(cardW-cp.treeWidth-1, 0)
	}
	effectiveSplit := cp.opts.split && contentW >= diffSplitMinWidth
	hasPartialErr := cp.set.err != "" && len(cp.set.files) > 0
	hasBanner := hasPartialErr || cp.set.truncated
	ui.Column(c.Key("changes-card")).Grow(1).MinHeight(0).Focusable().Bind(&cp.focus).
		Children(func() {
			a.changeShortcuts(c, ch)
			a.changeBar(c, t, ch, cardW, contentW, effectiveSplit)
			if hasPartialErr {
				ui.Row(c.Key("partial-err")).AlignItems(ui.Center).Padding(space1+2, space3).
					Background(bannerBg(t.Danger)).BorderWidth(0, 0, 1, 0).BorderColor(t.Danger).
					Children(func() {
						ui.Text(c, cp.set.err).TextColor(t.Danger).FontSize(captionSize).
							Selectable().Grow(1).MinWidth(0)
					})
			}
			if cp.set.truncated {
				ui.Row(c.Key("truncated-banner")).AlignItems(ui.Center).Gap(space2).
					Padding(space1+2, space3).Background(bannerBg(t.Warning)).
					BorderWidth(0, 0, 1, 0).BorderColor(t.Warning).
					Children(func() {
						ui.Text(c, fmt.Sprintf("更改文件过多，仅显示前 %d 个", changeLimit)).
							FontSize(captionSize).TextColor(t.Text)
					})
			}
			switch {
			case !cp.loaded:
				panelLoading(c, t, "正在读取工作区更改…")
			case cp.set.err != "" && len(cp.set.files) == 0:
				panelError(c, t, "无法读取更改", cp.set.err, "重试",
					func() { a.refreshChanges(ch) })
			case len(cp.set.files) == 0:
				a.changeEmptyState(c, t, ch)
			case cp.treeHidden:
				a.changeContent(c, t, ch, contentW, effectiveSplit, hasBanner)
			default:
				quietSplit(c, t, &cp.treeWidth, t.Border,
					func() { a.changeSidebar(c, t, ch) },
					func() { a.changeContent(c, t, ch, contentW, effectiveSplit, hasBanner) }).
					SplitReset(treeDefault).Grow(1).MinHeight(0)
			}
		})
}

func (a *App) changeEmptyState(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	title, hint := "没有更改", "工作目录与 HEAD 一致"
	switch cp.scope.kind {
	case scopeStaged:
		title, hint = "没有已暂存更改", "暂存区与 HEAD 一致"
	case scopeUnstaged:
		title, hint = "没有未暂存更改", "工作区与暂存区一致"
	case scopeBranch:
		base := cmp.Or(cp.set.resolvedBase, "基准分支")
		title, hint = "没有分支更改", fmt.Sprintf("当前工作区相对 %s 没有差异", base)
	case scopeCommit:
		title, hint = "此提交没有文件更改", "该提交在当前目录下未修改文件"
	}
	if cp.scope.kind != scopeUncommitted {
		panelEmpty(c, t, diffIcon, title, hint, "查看未提交更改", func() {
			a.setChangeScope(ch, changeScope{kind: scopeUncommitted})
		})
		return
	}
	panelEmpty(c, t, diffIcon, title, hint, "", nil)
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
	v := cp.activeChangeView()
	if v == nil || v.diff == nil {
		return
	}
	c.OnShortcut(ui.Alt, ui.KeyUp, func() { v.navigateDiff(editor.PreviousHunk) })
	c.OnShortcut(ui.Alt, ui.KeyDown, func() { v.navigateDiff(editor.NextHunk) })
	c.OnShortcut(ui.Cmd, ui.KeyF, func() {
		if !v.firstHunkPending && !v.diff.Comparing() {
			v.diff.Run(editor.Find)
		}
	})
	if !cp.filterBox.Focused(c) {
		c.OnShortcut(ui.Cmd, ui.KeyL, func() {
			if !v.firstHunkPending && !v.diff.Comparing() {
				a.quoteDiffToComposer(ch, v)
			}
		})
	}
}

func (a *App) changeBar(
	c *ui.Context, t *ui.Theme, ch *chat, cardW, contentW float32, effectiveSplit bool,
) {
	cp := ch.changes
	ui.Row(c).Height(tabBarHeight(c)).Shrink(0).AlignItems(ui.Center).Gap(barGap).
		Padding(0, tabInset).DragWindow().
		Children(func() {
			treeToggle(c, t, &cp.treeHidden)
			a.changeScopePicker(c, t, ch)
			if n := len(cp.set.files); n > 0 {
				ui.Row(c).Height(badgeHeight).Shrink(0).AlignItems(ui.Center).Padding(0, space1+2).
					Radius(radiusXS).Background(fillSubtle(t)).Children(func() {
					ui.Text(c, compactCount(n)).FontSize(captionSize).TextColor(t.TextMuted).
						SingleLine()
				})
			}
			if cp.set.totalAdded+cp.set.totalRemoved > 0 && cardW >= changeBarStatsMinW {
				diffPill(c, t, cp.set.totalAdded, cp.set.totalRemoved)
			}
			ui.Box(c).Grow(1).MinWidth(0)
			a.changeOptionsButton(c, t, ch, cardW, contentW, effectiveSplit)
			a.inspectorActions(c, t, ch)
		})
}

type scopePopoverState struct {
	open         bool
	pickingBase  bool
	branchSelect selectSearchState
}

func (a *App) changeScopePicker(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	if cp.set.multiRepo {
		ui.Text(c, "更改").FontSize(uiSize).Padding(0, space1+2).SingleLine()
		return
	}
	label, tip := changeScopeLabel(cp)
	btn := ui.ButtonBase(c.Key("change-scope-picker"))
	st := ui.Local(btn, "change-scope-state", func() scopePopoverState {
		return scopePopoverState{branchSelect: selectSearchState{nav: listNav{pointer: noPointer}}}
	})
	btn.Height(controlHeightSM).Padding(0, space1+2).Radius(radiusSM).AlignItems(ui.Center).
		Gap(space1 / 2).MinWidth(0).Shrink(1).MaxWidth(scopeTriggerMaxW).
		Label("审阅范围：" + label).Tooltip(tip)
	switch {
	case st.open:
		btn.Background(fillActive(t))
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() {
		st.open = !st.open
		st.pickingBase = false
	})
	btn.Children(func() {
		ui.Text(c, label).FontSize(uiSize).TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1)
		ui.Icon(c, chevronDownIcon).FontSize(iconXS).TextColor(t.TextMuted).Shrink(0)
	})
	if !st.open {
		return
	}
	ui.PopoverBase(c.Key("change-scope-popover"), btn, &st.open, func(panel ui.Element) {
		popupPanel(panel, t).MinWidth(scopeMenuMinW).MaxWidth(scopeMenuMaxW).
			Margin(space1, 0, space1, 0)
		if st.pickingBase {
			a.drawBaseBranchPicker(c, t, ch, st)
			return
		}
		a.drawScopeMenu(c, t, ch, st)
	})
}

func changeScopeLabel(cp *changePanel) (label, tip string) {
	switch cp.scope.kind {
	case scopeStaged:
		return "已暂存", "对比 HEAD 与暂存区"
	case scopeUnstaged:
		return "未暂存", "对比暂存区与工作区（含未跟踪文件）"
	case scopeBranch:
		base := cmp.Or(cp.scope.baseRef, cp.set.resolvedBase, cp.set.defaultBase)
		if base == "" {
			return "分支更改", "按共同祖先对比基准分支与工作区"
		}
		return "相对 " + base, fmt.Sprintf("对比 %s 分叉点与当前工作区（含已提交与未提交更改）", base)
	case scopeCommit:
		short := cp.scope.short
		if short == "" && len(cp.scope.commit) >= 7 {
			short = cp.scope.commit[:7]
		}
		return short, "提交：" + cp.scope.subject
	default:
		return "未提交", "对比 HEAD 与当前工作区（含未跟踪文件）"
	}
}

func (a *App) drawScopeMenu(c *ui.Context, t *ui.Theme, ch *chat, st *scopePopoverState) {
	cp := ch.changes
	pick := func(scope changeScope) {
		st.open = false
		a.setChangeScope(ch, scope)
	}
	scopeMenuRow(c, t, "scope-uncommitted", "未提交的更改", "对比 HEAD 与工作区（含未跟踪文件）",
		cp.scope.kind == scopeUncommitted, func() {
			pick(changeScope{kind: scopeUncommitted})
		})
	if cp.set.hasStaged {
		scopeMenuRow(c, t, "scope-staged", "仅已暂存", "对比 HEAD 与暂存区",
			cp.scope.kind == scopeStaged, func() {
				pick(changeScope{kind: scopeStaged})
			})
		scopeMenuRow(c, t, "scope-unstaged", "仅未暂存", "对比暂存区与工作区",
			cp.scope.kind == scopeUnstaged, func() {
				pick(changeScope{kind: scopeUnstaged})
			})
	}
	if len(cp.set.commits) > 0 || cp.set.defaultBase != "" || cp.scope.kind == scopeBranch {
		a.drawBranchScopeRow(c, t, ch, st, pick)
	}
	if len(cp.set.commits) > 0 {
		a.drawRecentCommitsSection(c, t, cp, pick)
	}
}

func (a *App) drawBranchScopeRow(
	c *ui.Context, t *ui.Theme, ch *chat, st *scopePopoverState, pick func(changeScope),
) {
	cp := ch.changes
	base := cmp.Or(cp.scope.baseRef, cp.set.defaultBase)
	openBasePicker := func() {
		st.pickingBase = true
		st.branchSelect.query, st.branchSelect.lastQ = "", ""
		st.branchSelect.nav = listNav{pointer: noPointer}
	}
	if base == "" {
		scopeMenuRow(c, t, "scope-branch", "对比分支…", "选择基准分支并对比分支全部更改",
			cp.scope.kind == scopeBranch, openBasePicker)
		return
	}
	tip := fmt.Sprintf("对比 %s 分叉点与当前工作区（含已提交与未提交更改）", base)
	row := ui.Row(c.Key("scope-branch-row")).AlignItems(ui.Center).Gap(space1).
		Padding(0, space1, 0, 0).Radius(radiusSM).Tooltip(tip)
	if row.Hovered() {
		row.Background(fillHover(t))
	}
	row.Children(func() {
		btn := ui.ButtonBase(c.Key("scope-branch")).Grow(1).MinWidth(0).Justify(ui.Start).
			AlignItems(ui.Center).Gap(space2).Padding(space1+2, space1, space1+2, space2+2).
			Radius(radiusSM).Label("相对 " + base).OnClick(func() {
			// 未手动指定过基准时保留空 baseRef，以便切分支后继续自动推导默认基准。
			pick(changeScope{kind: scopeBranch, baseRef: cp.scope.baseRef})
		})
		btn.Children(func() {
			checkSlot(c, t, cp.scope.kind == scopeBranch)
			ui.Text(c, "相对 "+base).FontSize(uiSize).TextColor(t.Text).
				SingleLine().Grow(1).MinWidth(0)
		})
		if len(ch.branch.list.options) > 0 {
			iconButton(c.Key("pick-base-branch"), t, branchIcon, "切换基准分支",
				barButton, openBasePicker)
		}
	})
}

func (a *App) drawRecentCommitsSection(
	c *ui.Context, t *ui.Theme, cp *changePanel, pick func(changeScope),
) {
	ui.Divider(c).Margin(space1, space1)
	ui.Text(c, "最近提交").FontSize(captionSize).TextColor(t.TextMuted).
		Padding(space1/2, space2+2).SingleLine()
	ui.Scroll(c.Key("recent-commits-scroll")).MaxHeight(scopeCommitsMaxH).Children(func() {
		for _, cm := range cp.set.commits {
			selected := cp.scope.kind == scopeCommit && cp.scope.commit == cm.hash
			a.commitMenuRow(c, t, cm, selected, func() {
				pick(changeScope{
					kind:    scopeCommit,
					commit:  cm.hash,
					short:   cm.short,
					subject: cm.subject,
				})
			})
		}
	})
}

func (a *App) drawBaseBranchPicker(
	c *ui.Context, t *ui.Theme, ch *chat, st *scopePopoverState,
) {
	cp := ch.changes
	options := ch.branch.list.options
	ui.Row(c).AlignItems(ui.Center).Gap(space1).Padding(0, space1).Children(func() {
		iconButton(c.Key("back-to-scope"), t, chevronLeftIcon, "返回审阅范围", barButton, func() {
			st.pickingBase = false
		})
		ui.Text(c, "选择基准分支").FontSize(uiSize).TextColor(t.Text).SingleLine()
	})
	ui.Divider(c).Margin(space1, space1)
	if st.branchSelect.query != st.branchSelect.lastQ {
		st.branchSelect.nav.index, st.branchSelect.lastQ = 0, st.branchSelect.query
	}
	filtered := filterSelectOptions(options, st.branchSelect.query, branchOptionLabel)
	targetName := cmp.Or(cp.scope.baseRef, cp.set.defaultBase)
	current := branchOption{name: targetName}
	for _, opt := range options {
		if opt.name == targetName {
			current = opt
			break
		}
	}
	pick := func(option branchOption) {
		st.open = false
		st.pickingBase = false
		a.setChangeScope(ch, changeScope{kind: scopeBranch, baseRef: option.name})
	}
	ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(space1, space2).Children(func() {
		ui.Icon(c, searchIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
		ui.TextInputBase(c.Key("base-branch-search"), &st.branchSelect.query).AutoFocus().
			Grow(1).MinWidth(0).Placeholder("搜索基准分支…").
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					st.pickingBase = false
					return true
				}
				return handleSearchSelectKey(k, &st.branchSelect, filtered, pick)
			})
	})
	ui.Divider(c).Margin(space1, space1)
	renderSearchableOptions(c, t, &st.branchSelect, filtered, current, branchOptionLabel,
		func(previous, next branchOption) bool {
			return previous.kind != remoteBranch && next.kind == remoteBranch
		}, pick)
}

func scopeMenuRow(
	c *ui.Context, t *ui.Theme, key, title, tip string, selected bool, click func(),
) {
	item := popupItem(ui.ButtonBase(c.Key(key)), t).Justify(ui.Start).AlignItems(ui.Center).
		Gap(space2).Label(title).Tooltip(tip).OnClick(click)
	if item.Hovered() {
		item.Background(fillHover(t))
	}
	item.Children(func() {
		checkSlot(c, t, selected)
		ui.Text(c, title).FontSize(uiSize).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
	})
}

func (a *App) commitMenuRow(
	c *ui.Context, t *ui.Theme, cm commitSummary, selected bool, click func(),
) {
	tip := cm.short + " · " + cm.subject
	item := popupItem(ui.ButtonBase(c.Key("commit-"+cm.hash)), t).Justify(ui.Start).
		AlignItems(ui.Center).Gap(space2).Label(cm.subject).Tooltip(tip).OnClick(click)
	if item.Hovered() {
		item.Background(fillHover(t))
	}
	item.Children(func() {
		checkSlot(c, t, selected)
		ui.Text(c, cm.subject).FontSize(uiSize).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
		ui.Text(c, ago(cm.at)).FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Shrink(0)
	})
}

func checkSlot(c *ui.Context, t *ui.Theme, checked bool) {
	ui.Box(c).Size(iconSM, iconSM).Shrink(0).Center().Children(func() {
		if checked {
			ui.Icon(c, checkIcon).FontSize(iconSM).TextColor(accentFg(t))
		}
	})
}

func (a *App) changeOptionsButton(
	c *ui.Context, t *ui.Theme, ch *chat, cardW, contentW float32, effectiveSplit bool,
) {
	btn := ui.ButtonBase(c.Key("change-options-btn"))
	open := ui.Local(btn, "change-options-open", func() bool { return false })
	btn.Size(barButton, barButton).Radius(radiusSM).Center().Label("视图选项").Tooltip("视图选项")
	switch {
	case *open:
		btn.Background(fillActive(t))
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() { *open = !*open })
	btn.Children(func() {
		color := t.TextMuted
		if *open {
			color = accentFg(t)
		}
		ui.Icon(c, moreIcon).FontSize(iconMD).TextColor(color)
	})
	if !*open {
		return
	}
	ui.PopoverBase(c.Key("change-options-popover"), btn, open, func(panel ui.Element) {
		popupPanel(panel, t).Margin(space1, 0, space1, 0)
		a.drawChangeOptionsMenu(c, t, ch, open, cardW, contentW, effectiveSplit)
	})
}

func (a *App) drawChangeOptionsMenu(
	c *ui.Context, t *ui.Theme, ch *chat, open *bool, cardW, contentW float32, effectiveSplit bool,
) {
	cp := ch.changes
	splitHint := ""
	if cp.opts.split && !effectiveSplit {
		splitHint = "较窄，已自动合并"
	}
	a.optionToggleRow(c, t, "opt-split", "并排对比", splitHint, cp.opts.split, func() {
		if cp.opts.split {
			cp.opts.split = false
			return
		}
		cp.opts.split = true
		// 仅当收起文件树后足以展示并排时才自动收起，避免窄卡白白关闭文件树。
		if !cp.treeHidden && contentW < diffSplitMinWidth && cardW >= diffSplitMinWidth {
			cp.treeHidden = true
		}
	})
	a.optionToggleRow(c, t, "opt-wrap", "自动换行", "", !cp.opts.noWrap, func() {
		cp.opts.noWrap = !cp.opts.noWrap
		a.applyDiffOptionChange(ch, false)
	})
	a.optionToggleRow(c, t, "opt-ws", "忽略空白差异", "", cp.opts.ignoreWhitespace, func() {
		cp.opts.ignoreWhitespace = !cp.opts.ignoreWhitespace
		a.applyDiffOptionChange(ch, true)
	})
	ui.Divider(c).Margin(space1, space1)
	a.optionToggleRow(c, t, "opt-all", "全部文件连续视图", "", cp.opts.allFiles, func() {
		cp.opts.allFiles = !cp.opts.allFiles
		a.applyDiffOptionChange(ch, false)
	})
	a.optionToggleRow(c, t, "opt-flat", "平铺文件列表", "", cp.opts.flatList, func() {
		cp.opts.flatList = !cp.opts.flatList
	})
	ui.Divider(c).Margin(space1, space1)
	a.optionActionRow(c, t, "opt-refresh", rotateCCWIcon, "刷新更改", func() {
		*open = false
		a.refreshChanges(ch)
	})
}

func (a *App) optionToggleRow(
	c *ui.Context, t *ui.Theme, key, label, hint string, checked bool, toggle func(),
) {
	item := popupItem(ui.ButtonBase(c.Key(key)), t).Justify(ui.Start).AlignItems(ui.Center).
		Gap(space2).Label(label).OnClick(toggle)
	if item.Hovered() {
		item.Background(fillHover(t))
	}
	item.Children(func() {
		checkSlot(c, t, checked)
		ui.Column(c).Children(func() {
			ui.Text(c, label).FontSize(uiSize).TextColor(t.Text).SingleLine()
			if hint != "" {
				ui.Text(c, hint).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
			}
		})
	})
}

func (a *App) optionActionRow(
	c *ui.Context, t *ui.Theme, key string, glyph *ui.SVG, label string, click func(),
) {
	item := popupItem(ui.ButtonBase(c.Key(key)), t).Justify(ui.Start).AlignItems(ui.Center).
		Gap(space2).Label(label).OnClick(click)
	if item.Hovered() {
		item.Background(fillHover(t))
	}
	item.Children(func() {
		ui.Box(c).Size(iconSM, iconSM).Shrink(0).Center().Children(func() {
			ui.Icon(c, glyph).FontSize(iconSM).TextColor(t.TextMuted)
		})
		ui.Text(c, label).FontSize(uiSize).TextColor(t.Text).SingleLine()
	})
}

func (a *App) changeSidebar(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	ui.Column(c).Fill().Children(func() {
		ui.SearchField(c.Key("change-filter"), &cp.filter).Bind(&cp.filterBox).
			Placeholder("筛选更改…").Label("筛选更改").FontSize(captionSize).
			Background(ui.Transparent).Padding(space1, space2).Margin(space2, space2, space1).
			OnChange(func() { a.onChangeFilterChanged(ch) })
		if len(cp.paths) == 0 {
			panelEmpty(c, t, searchIcon, "没有匹配的更改", "", "清除筛选", func() {
				cp.filter = ""
				a.onChangeFilterChanged(ch)
			})
			return
		}
		if cp.opts.flatList {
			a.changeFlatList(c, t, ch)
			return
		}
		a.changeOutline(c, t, ch)
	})
}

func (a *App) changeOutline(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	var clicked string
	var prefix ui.Element
	cp.tree.Prefix = func(r ui.OutlineRow) { prefix = filePrefix(c, t, r) }
	outlineTree(c, t, &cp.tree, &cp.chosen, cp.roots, cp.children, func(item string) {
		prefix.ContextMenu(a.changeMenu(ch, item))
		a.changeItem(c, t, ch, item, &clicked)
	}).OnChange(func() { a.showChosen(ch) }).OnSubmit(func() {
		a.activateChangeTreeSelection(ch)
	})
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

func (a *App) activateChangeTreeSelection(ch *chat) {
	cp := ch.changes
	for item := range cp.chosen.All() {
		if isDirNode(item) {
			chooseDir(&cp.chosen, &cp.tree.Open, item)
			return
		}
		if _, ok := cp.files[item]; ok {
			a.selectChangeFile(ch, item, true)
			if v := cp.views[item]; v != nil && v.diff != nil {
				v.diff.Focus()
			}
			return
		}
	}
}

func (a *App) changeFlatList(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	cp.flatList.Key = func(i int) any { return cp.paths[i] }
	cp.flatList.Selection = &cp.chosen
	cp.flatList.MenuKeepsSelection = true
	quietRows(c, t, func() {
		ui.List(c.Key("change-flat-list"), &cp.flatList, len(cp.paths), func(i int) {
			rel := cp.paths[i]
			chg := cp.files[rel]
			dir, name := path.Split(rel)
			row := ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1+2).
				Padding(space1, space2).Tooltip(changeItemTooltip(chg)).
				ContextMenu(a.changeMenu(ch, rel))
			row.Children(func() {
				renderFileIcon(c, t, fileIcon(rel))
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, name).FontSize(uiSize).TextColor(t.Text).SingleLine()
					if dir != "" {
						ui.Text(c, strings.TrimSuffix(dir, "/")).FontSize(captionSize).
							TextColor(t.TextMuted).SingleLine()
					}
				})
				changeStatusTag(c, t, chg)
			})
			if cp.opts.allFiles && row.Clicked() && rel == cp.selected {
				a.selectChangeFile(ch, rel, true)
			}
		}).Grow(1).Padding(space1, space2, space2).
			OnChange(func() { a.showChosen(ch) }).
			OnSubmit(func() { a.activateChangeTreeSelection(ch) })
	})
	if cp.reveal {
		if idx := slices.Index(cp.paths, cp.selected); idx >= 0 {
			cp.flatList.ScrollIntoView(idx)
		}
		cp.reveal = false
	}
}

func (a *App) changeItem(c *ui.Context, t *ui.Theme, ch *chat, item string, clicked *string) {
	cp := ch.changes
	isFile := !isDirNode(item)
	chg := cp.files[item]
	row := treeItem(c, t, isFile).Padding(space1, space2, space1, 0).
		ContextMenu(a.changeMenu(ch, item))
	row.Children(func() {
		if isFile {
			renderFileIcon(c, t, fileIcon(item))
		}
		label := cp.nodeLabel(item)
		tip := strings.TrimSuffix(item, "/")
		if isFile {
			tip = changeItemTooltip(chg)
		}
		ui.Text(c, label).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0).Tooltip(tip)
		if isFile {
			changeStatusTag(c, t, chg)
		}
	})
	if !isFile && row.Clicked() {
		*clicked = item
	} else if isFile && cp.opts.allFiles && row.Clicked() && item == cp.selected {
		a.selectChangeFile(ch, item, true)
	}
}

func changeItemTooltip(chg fileChange) string {
	tip := chg.path
	if chg.kind == changeRenamed && chg.origRel != "" && chg.origRel != chg.path {
		tip = chg.origRel + " → " + chg.path
	}
	if chg.added > 0 || chg.removed > 0 {
		tip += fmt.Sprintf(" · +%d −%d", chg.added, chg.removed)
	}
	return tip
}

func (a *App) changeMenu(ch *chat, item string) func(*ui.Menu) {
	isFile := !isDirNode(item)
	rel := strings.TrimSuffix(item, "/")
	chg := ch.changes.files[item]
	exists := !isFile || chg.worktreeExists
	return func(m *ui.Menu) {
		if isFile {
			if m.Item("在文件面板打开").Disabled(!canOpenChangeFile(chg)).Chosen() {
				a.openChangeFile(ch, item)
			}
			if m.Item("引用路径到对话").Chosen() {
				a.quotePathToComposer(ch, item)
			}
			m.Separator()
		}
		pathItems(m, ch.cwd, rel, exists)
	}
}

func changeStatusTag(c *ui.Context, t *ui.Theme, chg fileChange) {
	color := t.Warning
	switch chg.kind {
	case changeAdded:
		color = t.Success
	case changeDeleted, changeConflict:
		color = t.Danger
	case changeRenamed:
		color = accentFg(t)
	}
	ui.Text(c, chg.kind.letter()).FontSize(captionSize).TextColor(color).SingleLine().Shrink(0)
}
