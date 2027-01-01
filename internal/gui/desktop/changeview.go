package desktop

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

const (
	scopeTriggerMaxW     = 160
	scopeMenuMinW        = 220
	scopeMenuMaxW        = 280
	scopeCommitsMaxH     = 168
	changeBarStatsMinW   = 380
	changeHeaderCompactW = 380
	changeSectionHeadH   = controlHeightMD + space1
	changeTreeMaxRatio   = 0.42
)

var (
	scopeTriggerStyle = s.Of(
		s.Height(controlHeightSM), s.Padding(0, space1+2), s.Radius(radiusSM),
		s.Align(s.Center), s.Gap(space1/2), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
		s.MaxWidth(scopeTriggerMaxW),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	scopeRowHoverStyle = s.Of(
		s.Align(s.Center), s.Gap(space1), s.Padding(0, space1, 0, 0), s.Radius(radiusSM),
		s.Hover(s.Background(tokenFillHover)),
	)
	changeOptBtnStyle = s.Of(
		s.Width(barButton), s.Height(barButton), s.Radius(radiusSM),
		s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
)

// changesCard 渲染检查器里的「更改」只读差异工作台正文。
func (a *App) changesCard(ch *chat, cardW func() float32) {
	cp := ch.changes
	if cp == nil {
		return
	}

	contentW := func() float32 {
		cw := cardW()
		if cp.treeHiddenSig.Get() {
			return cw
		}
		maxTree := max(cw*changeTreeMaxRatio, treeMin)
		tw := min(max(cp.treeWidthSig.Get(), treeMin), maxTree)
		return max(cw-tw-1, 0)
	}
	effectiveSplit := func() bool {
		cp.rev.Get()
		return cp.opts.split && contentW() >= diffSplitMinWidth
	}
	hasPartialErr := func() bool {
		cp.rev.Get()
		return cp.set.Err != "" && len(cp.set.Files) > 0
	}
	hasBanner := func() bool {
		cp.rev.Get()
		return hasPartialErr() || cp.set.Truncated
	}

	root := ui.Column().Key("changes-card").Style(s.Grow(1), s.MinHeight(0)).
		Focusable().Ref(&cp.focus)
	a.bindChangeShortcuts(root, ch)
	root.Children(func() {
		a.changeBar(ch, cardW, contentW, effectiveSplit)
		ui.Show(hasPartialErr, func() {
			ui.Row().Key("partial-err").Style(
				s.NoShrink(true), s.Align(s.Center), s.Padding(space1+2, space3),
				s.Background(bannerBg(s.Palette.Danger)),
				s.BorderColor(s.Palette.Danger), s.BorderWidth(0, 0, 1, 0),
			).Children(func() {
				ui.Text(func() string {
					cp.rev.Get()
					return cp.set.Err
				}).Style(
					s.TextColor(s.Palette.Danger), s.FontSize(captionSize),
					s.Grow(1), s.MinWidth(0),
				).Selectable()
			})
		})
		ui.Show(func() bool {
			cp.rev.Get()
			return cp.set.Truncated
		}, func() {
			ui.Row().Key("truncated-banner").Style(
				s.NoShrink(true), s.Align(s.Center), s.Gap(space2), s.Padding(space1+2, space3),
				s.Background(bannerBg(s.Palette.Warning)),
				s.BorderColor(s.Palette.Warning), s.BorderWidth(0, 0, 1, 0),
			).Children(func() {
				ui.Textf("更改文件过多，仅显示前 %d 个", changeLimit).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.Text),
				)
			})
		})

		type bodyState int
		const (
			stateLoading bodyState = iota
			stateError
			stateEmpty
			stateSplit
		)
		mode := func() bodyState {
			cp.rev.Get()
			switch {
			case !cp.loaded:
				return stateLoading
			case cp.set.Err != "" && len(cp.set.Files) == 0:
				return stateError
			case len(cp.set.Files) == 0:
				return stateEmpty
			default:
				return stateSplit
			}
		}
		ui.DynamicOn(mode, func(m bodyState) {
			switch m {
			case stateLoading:
				panelLoading("正在读取工作区更改…")
			case stateError:
				panelError("无法读取更改", func() string {
					cp.rev.Get()
					return cp.set.Err
				}, "重试", func() { a.refreshChanges(ch) })
			case stateEmpty:
				a.changeEmptyState(ch)
			case stateSplit:
				sp := quietSplit(cp.treeWidthSig, func(t *ui.Theme) s.Color { return t.Border },
					func() { a.changeSidebar(ch) },
					func() { a.changeContent(ch, contentW, effectiveSplit, hasBanner) },
				).Reset(treeDefault).LimitsFunc(func(room float32) ui.SplitLimits {
					return ui.SplitLimits{
						FirstMin: treeMin,
						FirstMax: max(room*changeTreeMaxRatio, treeMin),
					}
				}).Collapsed(cp.treeHiddenSig)
				sp.Style(s.Grow(1), s.MinHeight(0))
			}
		})
	})
}

func (a *App) changeEmptyState(ch *chat) {
	cp := ch.changes
	ui.Dynamic(func() {
		cp.rev.Get()
		title, hint := kit.ChangeEmptyCopy(kitChangeScope(cp.scope.Kind), cp.set.ResolvedBase)
		if cp.scope.Kind != scopeUncommitted {
			panelEmpty(diffIcon, title, hint, "查看未提交更改", func() {
				a.setChangeScope(ch, changeScope{Kind: scopeUncommitted})
			})
			return
		}
		panelEmpty(diffIcon, title, hint, "", nil)
	})
}

func kitChangeScope(k changeScopeKind) kit.ChangeScope {
	switch k {
	case scopeUncommitted:
		return kit.ChangeScopeUncommitted
	case scopeStaged:
		return kit.ChangeScopeStaged
	case scopeUnstaged:
		return kit.ChangeScopeUnstaged
	case scopeBranch:
		return kit.ChangeScopeBranch
	case scopeCommit:
		return kit.ChangeScopeCommit
	default:
		return kit.ChangeScopeUnknown
	}
}

func kitChangeStatus(k changeKind) kit.ChangeStatus {
	switch k {
	case changeModified:
		return kit.ChangeStatusModified
	case changeAdded:
		return kit.ChangeStatusAdded
	case changeDeleted:
		return kit.ChangeStatusDeleted
	case changeRenamed:
		return kit.ChangeStatusRenamed
	case changeConflict:
		return kit.ChangeStatusConflict
	default:
		return kit.ChangeStatusUnknown
	}
}

func (a *App) bindChangeShortcuts(root ui.Element, ch *chat) {
	cp := ch.changes
	root.OnShortcut(ui.Cmd, ui.KeyBracketLeft, func() {
		a.stepFile(ch, -1)
		cp.focus.Focus()
	}).OnShortcut(ui.Cmd, ui.KeyBracketRight, func() {
		a.stepFile(ch, 1)
		cp.focus.Focus()
	}).OnShortcut(ui.Alt, ui.KeyUp, func() {
		if v := cp.activeChangeView(); v != nil && v.diff != nil {
			v.navigateDiff(editor.PreviousHunk)
		}
	}).OnShortcut(ui.Alt, ui.KeyDown, func() {
		if v := cp.activeChangeView(); v != nil && v.diff != nil {
			v.navigateDiff(editor.NextHunk)
		}
	}).OnShortcut(ui.Cmd, ui.KeyF, func() {
		if v := cp.activeChangeView(); cp.hasActiveDiff(v) {
			v.diff.Run(editor.Find)
		}
	}).OnShortcut(ui.Cmd, ui.KeyL, func() {
		if cp.filterBox != nil && cp.filterBox.Focused() {
			return
		}
		if v := cp.activeChangeView(); cp.hasActiveDiff(v) {
			a.quoteDiffToComposer(ch, v)
		}
	})
}

func (a *App) changeBar(
	ch *chat, cardW, contentW func() float32, effectiveSplit func() bool,
) {
	cp := ch.changes
	ui.Row().Style(
		tabBarHeightAttr(), s.NoShrink(true), s.Align(s.Center),
		s.Gap(barGap), s.Padding(0, tabInset),
	).DragWindow().Children(func() {
		treeToggle(cp.treeHiddenSig)
		a.changeScopePicker(ch)
		ui.Show(func() bool {
			cp.rev.Get()
			return len(cp.set.Files) > 0
		}, func() {
			ui.Row().Style(
				s.Height(badgeHeight), s.NoShrink(true), s.Align(s.Center),
				s.Padding(0, space1+2), s.Radius(radiusXS), s.Background(tokenFillSubtle),
			).Children(func() {
				ui.Text(func() string {
					cp.rev.Get()
					return compactCount(len(cp.set.Files))
				}).Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).
					ContentTransition(ui.ContentTransition{Numeric: true})
			})
		})
		ui.Show(func() bool {
			cp.rev.Get()
			return cp.set.TotalAdded+cp.set.TotalRemoved > 0 && cardW() >= changeBarStatsMinW
		}, func() {
			diffPill(func() (int, int) {
				cp.rev.Get()
				return cp.set.TotalAdded, cp.set.TotalRemoved
			})
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(0))
		a.changeOptionsButton(ch, cardW, contentW, effectiveSplit)
		a.inspectorActions(ch)
	})
}

type scopePopoverState struct {
	open         *ui.Signal[bool]
	pickingBase  *ui.Signal[bool]
	branchSelect selectSearchState
}

func (a *App) changeScopePicker(ch *chat) {
	cp := ch.changes
	multiRepo := func() bool {
		cp.rev.Get()
		return cp.set.MultiRepo
	}
	ui.Show(multiRepo, func() {
		ui.Text("更改").Style(s.FontSize(uiSize), s.Padding(0, space1+2), s.SingleLine(true))
	}, func() {
		st := &scopePopoverState{
			open:         ui.NewSignal(false),
			pickingBase:  ui.NewSignal(false),
			branchSelect: newSelectSearchState(),
		}
		labelFn := func() string {
			cp.rev.Get()
			l, _ := changeScopeLabel(cp)
			return l
		}
		tipFn := func() string {
			cp.rev.Get()
			_, tip := changeScopeLabel(cp)
			return tip
		}
		btn := ui.ButtonBase().Key("change-scope-picker").
			Style(scopeTriggerStyle, s.When(st.open, activeFillStyle)).
			Label(func() string { return "审阅范围：" + labelFn() }).
			Tooltip(tipFn).
			OnClick(func() {
				st.open.Set(!st.open.Peek())
				st.pickingBase.Set(false)
			})
		btn.Children(func() {
			ui.Text(labelFn).Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.Text),
				s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			)
			ui.Icon(chevronDownIcon).Style(
				s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		})
		ui.PopoverBase(btn, st.open, func(panel ui.Element) {
			popupPanel(panel).Style(
				s.MinWidth(scopeMenuMinW), s.MaxWidth(scopeMenuMaxW),
			)
			ui.Show(st.pickingBase, func() {
				a.drawBaseBranchPicker(ch, st)
			}, func() {
				ui.Dynamic(func() {
					cp.rev.Get()
					ch.stateRev.Get()
					a.drawScopeMenu(ch, st)
				})
			})
		}, ui.Placement{Offset: space1})
	})
}

func changeScopeLabel(cp *changePanel) (label, tip string) {
	switch cp.scope.Kind {
	case scopeStaged:
		return "已暂存", "对比 HEAD 与暂存区"
	case scopeUnstaged:
		return "未暂存", "对比暂存区与工作区（含未跟踪文件）"
	case scopeBranch:
		base := cmp.Or(cp.scope.BaseRef, cp.set.ResolvedBase, cp.set.DefaultBase)
		if base == "" {
			return "分支更改", "按共同祖先对比基准分支与工作区"
		}
		return "相对 " + base, fmt.Sprintf("对比 %s 分叉点与当前工作区（含已提交与未提交更改）", base)
	case scopeCommit:
		short := cp.scope.Short
		if short == "" && len(cp.scope.Commit) >= 7 {
			short = cp.scope.Commit[:7]
		}
		return short, "提交：" + cp.scope.Subject
	default:
		return "未提交", "对比 HEAD 与当前工作区（含未跟踪文件）"
	}
}

func (a *App) drawScopeMenu(ch *chat, st *scopePopoverState) {
	cp := ch.changes
	pick := func(scope changeScope) {
		st.open.Set(false)
		a.setChangeScope(ch, scope)
	}
	scopeMenuRow("scope-uncommitted", "未提交的更改", "对比 HEAD 与工作区（含未跟踪文件）",
		cp.scope.Kind == scopeUncommitted, func() {
			pick(changeScope{Kind: scopeUncommitted})
		})
	if cp.set.HasStaged {
		scopeMenuRow("scope-staged", "仅已暂存", "对比 HEAD 与暂存区",
			cp.scope.Kind == scopeStaged, func() {
				pick(changeScope{Kind: scopeStaged})
			})
		scopeMenuRow("scope-unstaged", "仅未暂存", "对比暂存区与工作区",
			cp.scope.Kind == scopeUnstaged, func() {
				pick(changeScope{Kind: scopeUnstaged})
			})
	}
	if len(cp.set.Commits) > 0 || cp.set.DefaultBase != "" || cp.scope.Kind == scopeBranch {
		a.drawBranchScopeRow(ch, st, pick)
	}
	if len(cp.set.Commits) > 0 {
		a.drawRecentCommitsSection(cp, pick)
	}
}

func (a *App) drawBranchScopeRow(
	ch *chat, st *scopePopoverState, pick func(changeScope),
) {
	cp := ch.changes
	base := cmp.Or(cp.scope.BaseRef, cp.set.DefaultBase)
	openBasePicker := func() {
		st.branchSelect.reset()
		st.pickingBase.Set(true)
	}
	if base == "" {
		scopeMenuRow("scope-branch", "对比分支…", "选择基准分支并对比分支全部更改",
			cp.scope.Kind == scopeBranch, openBasePicker)
		return
	}
	tip := fmt.Sprintf("对比 %s 分叉点与当前工作区（含已提交与未提交更改）", base)
	ui.Row().Key("scope-branch-row").Style(scopeRowHoverStyle).Tooltip(tip).Children(func() {
		ui.ButtonBase().Key("scope-branch").Style(
			s.Grow(1), s.MinWidth(0), s.Justify(s.Start), s.Align(s.Center),
			s.Gap(space2), s.Padding(space1+2, space1, space1+2, space2+2), s.Radius(radiusSM),
		).Label("相对 " + base).OnClick(func() {
			// 未手动指定过基准时保留空 BaseRef，以便切分支后继续自动推导默认基准。
			pick(changeScope{Kind: scopeBranch, BaseRef: cp.scope.BaseRef})
		}).Children(func() {
			checkSlot(cp.scope.Kind == scopeBranch)
			ui.Text("相对 "+base).Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.Text),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		})
		if len(ch.branch.list.Options) > 0 {
			iconButton(branchIcon, "切换基准分支", barButton, openBasePicker)
		}
	})
}

func (a *App) drawRecentCommitsSection(cp *changePanel, pick func(changeScope)) {
	ui.Divider().Style(s.Margin(space1, space1))
	ui.Text("最近提交").Style(
		s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
		s.Padding(space1/2, space2+2), s.SingleLine(true),
	)
	ui.ScrollView().Key("recent-commits-scroll").Style(s.MaxHeight(scopeCommitsMaxH)).Children(func() {
		for _, cm := range cp.set.Commits {
			c := cm
			selected := cp.scope.Kind == scopeCommit && cp.scope.Commit == c.Hash
			a.commitMenuRow(c, selected, func() {
				pick(changeScope{
					Kind:    scopeCommit,
					Commit:  c.Hash,
					Short:   c.Short,
					Subject: c.Subject,
				})
			})
		}
	})
}

func (a *App) drawBaseBranchPicker(ch *chat, st *scopePopoverState) {
	cp := ch.changes
	ui.Row().Style(s.Align(s.Center), s.Gap(space1), s.Padding(0, space1)).Children(func() {
		iconButton(chevronLeftIcon, "返回审阅范围", barButton, func() {
			st.pickingBase.Set(false)
		})
		ui.Text("选择基准分支").Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.Text), s.SingleLine(true),
		)
	})
	ui.Divider().Style(s.Margin(space1, space1))
	filtered := ui.NewMemoFunc(func() []branchOption {
		ch.stateRev.Get()
		return filterSelectOptions(ch.branch.list.Options, st.branchSelect.query.Get(), branchOptionLabel)
	}, nil)
	current := ui.NewMemo(func() branchOption {
		ch.stateRev.Get()
		cp.rev.Get()
		targetName := cmp.Or(cp.scope.BaseRef, cp.set.DefaultBase)
		for _, opt := range ch.branch.list.Options {
			if opt.Name == targetName {
				return opt
			}
		}
		return branchOption{Name: targetName}
	})
	var keyNav bool
	ui.Watch(st.branchSelect.query.Get, func(_, _ string) {
		keyNav = false
		st.branchSelect.selIdx.Set(0)
	})
	pick := func(opt branchOption) {
		st.open.Set(false)
		st.pickingBase.Set(false)
		a.setChangeScope(ch, changeScope{Kind: scopeBranch, BaseRef: opt.Name})
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.Padding(space1, space2)).Children(func() {
		ui.Icon(searchIcon).Style(
			s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
		in := ui.TextInputBase(st.branchSelect.query).
			Placeholder("搜索基准分支…").
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					st.pickingBase.Set(false)
					return true
				}
				return handleSearchSelectKey(k, st.open, st.branchSelect.selIdx, &keyNav, filtered.Peek(), pick)
			})
		in.Key("base-branch-search").AutoFocus().Style(s.Grow(1), s.MinWidth(0))
	})
	ui.Divider().Style(s.Margin(space1, space1))
	renderSearchableOptions(st.branchSelect.scroll, filtered, st.branchSelect.selIdx, &keyNav,
		current, branchOptionLabel,
		func(previous, next branchOption) bool {
			return previous.Kind != remoteBranch && next.Kind == remoteBranch
		}, pick)
}

func scopeMenuRow(key, title, tip string, selected bool, click func()) {
	popupHoverItem(ui.ButtonBase().Key(key)).Style(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	).Label(title).Tooltip(tip).OnClick(click).Children(func() {
		checkSlot(selected)
		ui.Text(title).Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.Text),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
	})
}

func (a *App) commitMenuRow(cm commitSummary, selected bool, click func()) {
	tip := cm.Short + " · " + cm.Subject
	popupHoverItem(ui.ButtonBase().Key("commit-"+cm.Hash)).Style(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	).Label(cm.Subject).Tooltip(tip).OnClick(click).Children(func() {
		checkSlot(selected)
		ui.Text(cm.Subject).Style(
			s.FontSize(uiSize), s.TextColor(s.Palette.Text),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		ui.Text(ago(cm.At)).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoShrink(true),
		)
	})
}

func checkSlot(checked bool) {
	ui.Box().Style(
		s.Width(iconSM), s.Height(iconSM), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		if checked {
			ui.Icon(checkIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Accent))
		}
	})
}

func (a *App) changeOptionsButton(
	ch *chat, cardW, contentW func() float32, effectiveSplit func() bool,
) {
	open := ui.NewSignal(false)
	btn := ui.ButtonBase().Key("change-options-btn").
		Style(changeOptBtnStyle, s.When(open, activeFillStyle)).
		Label("视图选项").Tooltip("视图选项").
		OnClick(func() { open.Set(!open.Peek()) })
	btn.Children(func() {
		ui.Icon(moreIcon).Style(
			s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted),
			s.When(open, s.TextColor(s.Palette.Accent)),
		)
	})
	ui.PopoverBase(btn, open, func(panel ui.Element) {
		popupPanel(panel)
		ui.Dynamic(func() {
			ch.changes.rev.Get()
			a.drawChangeOptionsMenu(ch, open, cardW, contentW, effectiveSplit)
		})
	}, ui.Placement{Offset: space1})
}

func (a *App) drawChangeOptionsMenu(
	ch *chat, open *ui.Signal[bool],
	cardW, contentW func() float32, effectiveSplit func() bool,
) {
	cp := ch.changes
	splitHint := ""
	if cp.opts.split && !effectiveSplit() {
		splitHint = "较窄，已自动合并"
	}
	a.optionToggleRow("opt-split", "并排对比", splitHint, cp.opts.split, func() {
		if cp.opts.split {
			cp.opts.split = false
			cp.bump()
			return
		}
		cp.opts.split = true
		// 仅当收起文件树后足以展示并排时才自动收起，避免窄卡白白关闭文件树。
		if !cp.treeHiddenSig.Peek() && contentW() < diffSplitMinWidth && cardW() >= diffSplitMinWidth {
			cp.treeHiddenSig.Set(true)
		}
		cp.bump()
	})
	a.optionToggleRow("opt-wrap", "自动换行", "", !cp.opts.noWrap, func() {
		cp.opts.noWrap = !cp.opts.noWrap
		a.applyDiffOptionChange(ch)
	})
	a.optionToggleRow("opt-ws", "忽略空白差异", "", cp.opts.ignoreWhitespace, func() {
		cp.opts.ignoreWhitespace = !cp.opts.ignoreWhitespace
		a.applyDiffOptionChange(ch)
	})
	ui.Divider().Style(s.Margin(space1, space1))
	a.optionToggleRow("opt-all", "全部文件连续视图", "", cp.opts.allFiles, func() {
		cp.opts.allFiles = !cp.opts.allFiles
		a.applyDiffOptionChange(ch)
	})
	a.optionToggleRow("opt-flat", "平铺文件列表", "", cp.opts.flatList, func() {
		cp.opts.flatList = !cp.opts.flatList
		cp.bump()
	})
	ui.Divider().Style(s.Margin(space1, space1))
	if cp.opts.allFiles && len(cp.paths) > 0 {
		if cp.hasCollapsed() {
			a.optionActionRow("opt-expand-all", chevronDownIcon, "全部展开", func() {
				open.Set(false)
				a.setAllChangesExpanded(ch, true)
			})
		}
		if cp.hasExpanded() {
			a.optionActionRow("opt-collapse-all", chevronIcon, "全部折叠", func() {
				open.Set(false)
				a.setAllChangesExpanded(ch, false)
			})
		}
	}
	a.optionActionRow("opt-refresh", rotateCCWIcon, "刷新更改", func() {
		open.Set(false)
		a.refreshChanges(ch)
	})
}

func (a *App) optionToggleRow(key, label, hint string, checked bool, toggle func()) {
	popupHoverItem(ui.ButtonBase().Key(key)).Style(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	).Label(label).OnClick(toggle).Children(func() {
		checkSlot(checked)
		ui.Column().Children(func() {
			ui.Text(label).Style(s.FontSize(uiSize), s.TextColor(s.Palette.Text), s.SingleLine(true))
			if hint != "" {
				ui.Text(hint).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			}
		})
	})
}

func (a *App) optionActionRow(key string, glyph *ui.SVG, label string, click func()) {
	popupHoverItem(ui.ButtonBase().Key(key)).Style(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	).Label(label).OnClick(click).Children(func() {
		ui.Box().Style(
			s.Width(iconSM), s.Height(iconSM), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			if glyph != nil {
				ui.Icon(glyph).Style(s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted))
			}
		})
		ui.Text(label).Style(s.FontSize(uiSize), s.TextColor(s.Palette.Text), s.SingleLine(true))
	})
}

func (a *App) changeSidebar(ch *chat) {
	cp := ch.changes
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		sf := ui.SearchField(cp.filterSig).
			Placeholder("筛选更改…").
			OnChange(func() { a.onChangeFilterChanged(ch) })
		cp.filterBox = sf
		sf.Key("change-filter").Label("筛选更改").Style(
			s.FontSize(captionSize), s.Background(s.Transparent),
			s.PaddingY(space1), s.Margin(space2, space2, space1, space2),
		)

		type listMode int
		const (
			listEmpty listMode = iota
			listFlat
			listTree
		)
		mode := func() listMode {
			cp.rev.Get()
			if len(cp.paths) == 0 {
				return listEmpty
			}
			if cp.opts.flatList {
				return listFlat
			}
			return listTree
		}
		listTooltipScope(func() {
			ui.DynamicOn(mode, func(m listMode) {
				switch m {
				case listEmpty:
					panelEmpty(searchIcon, "没有匹配的更改", "", "清除筛选", func() {
						cp.filterSig.Set("")
						a.onChangeFilterChanged(ch)
					})
				case listFlat:
					a.changeFlatList(ch)
				case listTree:
					a.changeOutline(ch)
				}
			})
		})
	})
}

func (a *App) changeOutline(ch *chat) {
	cp := ch.changes
	roots := func() []string {
		cp.rev.Get()
		return cp.roots
	}
	tree := outlineTree(roots, cp.openDirs, cp.chosenSig, cp.children, func(item string, r ui.TreeRow) {
		el := r.Element()
		el.ContextMenu(a.changeMenu(ch, item))
		if isDirNode(item) {
			el.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 1 {
					chooseDir(cp.chosenSig, cp.openDirs, item)
				}
			})
		}
		a.changeItem(ch, item, r)
	})
	tree.OnActivate(func(item string) { a.activateChangeItem(ch, item) }).
		OnChange(func() { a.showChosen(ch) })
	// 若挂载当帧已有待定位项，清掉旧滚动恢复，避免 TrackScroll 覆盖随后的 ScrollTo。
	if cp.reveal && treeRowIndex(cp.roots, cp.openDirs, cp.children, cp.selected) >= 0 {
		cp.treeScroll = ui.NewScrollState()
	}
	tree.TrackScroll(cp.treeScroll)
	ui.Effect(func() {
		cp.rev.Get()
		if !cp.reveal {
			return
		}
		if idx := treeRowIndex(cp.roots, cp.openDirs, cp.children, cp.selected); idx >= 0 {
			tree.ScrollTo(idx, s.Center)
		}
		cp.reveal = false
	})
}

func (a *App) activateChangeItem(ch *chat, item string) {
	cp := ch.changes
	if isDirNode(item) {
		chooseDir(cp.chosenSig, cp.openDirs, item)
		return
	}
	if _, ok := cp.files[item]; ok {
		a.selectChangeFile(ch, item, true)
		if v := cp.views[item]; v != nil && v.diff != nil {
			v.diff.Focus()
		}
	}
}

func (a *App) changeFlatList(ch *chat) {
	cp := ch.changes
	paths := func() []string {
		cp.rev.Get()
		return cp.paths
	}
	list := ui.List(paths, func(rel string) string { return rel }, func(rel string, r ui.ListRow) {
		dir, name := path.Split(rel)
		r.Element().ContextMenu(a.changeMenu(ch, rel))
		chgFn := func() fileChange {
			cp.rev.Get()
			return cp.files[rel]
		}
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1+2), s.Padding(space1, space2),
		).Tooltip(func() string { return changeItemTooltip(chgFn()) }).Children(func() {
			renderFileIcon(fileIcon(rel))
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(name).Style(
					s.FontSize(uiSize), s.TextColor(s.Palette.Text), s.SingleLine(true),
				)
				if dir != "" {
					ui.Text(strings.TrimSuffix(dir, "/")).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
				}
			})
			changeStatusTagReactive(chgFn)
		})
	}).Select(cp.chosenSig).MenuKeepsSelection().
		SelectionColor(tokenFillSelected).SelectionTextColor(s.Palette.Text).
		RowStyle(quietListRowStyle).
		OnActivate(func(rel string) { a.activateChangeItem(ch, rel) })
	list.Key("change-flat-list").Style(s.Grow(1), s.Padding(space1, space2, space2, space2)).
		OnChange(func() { a.showChosen(ch) })
	if cp.reveal && slices.Index(cp.paths, cp.selected) >= 0 {
		cp.flatScroll = ui.NewScrollState()
	}
	list.TrackScroll(cp.flatScroll)

	ui.Effect(func() {
		cp.rev.Get()
		if !cp.reveal {
			return
		}
		if idx := slices.Index(cp.paths, cp.selected); idx >= 0 {
			list.ScrollTo(idx, s.Center)
		}
		cp.reveal = false
	})
}

func (a *App) changeItem(ch *chat, item string, r ui.TreeRow) {
	cp := ch.changes
	isFile := !isDirNode(item)
	chgFn := func() fileChange {
		cp.rev.Get()
		return cp.files[item]
	}
	label := func() string {
		cp.rev.Get()
		return cp.nodeLabel(item)
	}
	tip := func() string {
		if isFile {
			return changeItemTooltip(chgFn())
		}
		return strings.TrimSuffix(item, "/")
	}
	treeItem().Children(func() {
		if !isFile {
			kit.TreeDirContent(r.Expanded, label, desktopTreeRowMetrics)
			return
		}
		kit.TreeFileContent(item, label, desktopTreeRowMetrics)
		changeStatusTagReactive(chgFn)
	})
	r.Element().Tooltip(tip)
}

func changeItemTooltip(chg fileChange) string {
	tip := chg.Path
	if chg.Kind == changeRenamed && chg.OrigRel != "" && chg.OrigRel != chg.Path {
		tip = chg.OrigRel + " → " + chg.Path
	}
	if chg.Added > 0 || chg.Removed > 0 {
		tip += fmt.Sprintf(" · +%d −%d", chg.Added, chg.Removed)
	}
	return tip
}

func (a *App) changeMenu(ch *chat, item string) func(*ui.Menu) {
	isFile := !isDirNode(item)
	rel := strings.TrimSuffix(item, "/")
	return func(m *ui.Menu) {
		chg := ch.changes.files[item]
		exists := !isFile || chg.WorktreeExists
		if isFile {
			m.Item("在文件面板打开").Disabled(!canOpenChangeFile(chg)).OnClick(func() {
				a.openChangeFile(ch, item)
			})
			m.Item("引用路径到对话").OnClick(func() {
				a.quotePathToComposer(ch, item)
			})
			m.Separator()
		}
		a.pathItems(m, ch.cwd, rel, exists)
	}
}

func changeStatusTagReactive(chgFn func() fileChange) {
	kit.ChangeKindTag(
		func() string { return chgFn().Kind.Letter() },
		func() kit.ChangeStatus { return kitChangeStatus(chgFn().Kind) },
		captionSize, 0,
	)
}
