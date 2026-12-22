package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// selectSearchState 是带搜索过滤的下拉浮层状态，供分支选择器与更改范围基准分支共用。
type selectSearchState struct {
	open   *ui.Signal[bool]
	query  *ui.Signal[string]
	selIdx *ui.Signal[int]
	scroll *ui.ScrollState
}

func newSelectSearchState() selectSearchState {
	return selectSearchState{
		open:   ui.NewSignal(false),
		query:  ui.NewSignal(""),
		selIdx: ui.NewSignal(0),
		scroll: ui.NewScrollState(),
	}
}

func (st *selectSearchState) reset() {
	st.query.Set("")
	st.selIdx.Set(0)
}

func branchOptionLabel(option branchOption) string {
	if option.Kind == detachedHead {
		return option.Name + "（分离 HEAD）"
	}
	return option.Name
}

func (a *App) drawBranchPicker(ch *chat) {
	hasBranches := func() bool {
		ch.stateRev.Get()
		return len(ch.branch.list.Options) > 0
	}
	ui.Show(hasBranches, func() {
		state := newSelectSearchState()
		current := ui.NewMemo(func() branchOption {
			ch.stateRev.Get()
			list := ch.branch.list
			if len(list.Options) == 0 || list.Current < 0 || list.Current >= len(list.Options) {
				return branchOption{}
			}
			return list.Options[list.Current]
		})
		button := ui.ButtonBase().Key("branch-picker")
		styleSelectTrigger(button, "分支", branchIcon,
			func() string { return branchOptionLabel(current.Get()) }, false, false)
		button.OnClick(func() {
			next := !state.open.Peek()
			if next {
				state.reset()
			}
			state.open.Set(next)
		})
		btnSize := button.Size()
		ui.PopoverBase(button, state.open, func(panel ui.Element) {
			const maxWidth = 340
			var keyNav bool
			popupPanel(panel).Style(
				s.MinWidth(func() s.Length { return s.Px(min(max(btnSize.Get().Width, 240), maxWidth)) }),
				s.MaxWidth(maxWidth),
			)
			filtered := ui.NewMemoFunc(func() []branchOption {
				ch.stateRev.Get()
				return filterSelectOptions(ch.branch.list.Options, state.query.Get(), branchOptionLabel)
			}, nil)
			ui.Watch(state.query.Get, func(_, _ string) {
				keyNav = false
				state.selIdx.Set(0)
			})
			pick := func(option branchOption) {
				state.open.Set(false)
				if option != current.Peek() {
					a.chooseBranch(ch, option.Name, option.Kind == remoteBranch)
				}
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(space2), s.Padding(space1, space2)).Children(func() {
				ui.Icon(searchIcon).Style(
					s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				)
				ui.TextInputBase(state.query).
					Placeholder("搜索分支…").OnTextKey(func(k ui.TextKey) bool {
					return handleSearchSelectKey(k, state.open, state.selIdx, &keyNav, filtered.Peek(), pick)
				}).Key("search").AutoFocus().Style(s.Grow(1), s.MinWidth(0))
			})
			ui.Divider().Style(s.Margin(space1, space1))
			renderSearchableOptions(state.scroll, filtered, state.selIdx, &keyNav, current, branchOptionLabel,
				func(previous, next branchOption) bool {
					return previous.Kind != remoteBranch && next.Kind == remoteBranch
				}, pick)
			ui.Divider().Style(s.Margin(space1, space1))
			a.drawNewBranchButton(ch, &state)
		}, ui.Placement{Offset: space1})
	})
}

func (a *App) drawNewBranchButton(ch *chat, state *selectSearchState) {
	button := popupHoverItem(ui.ButtonBase().Key("new-branch")).Style(
		s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	).Label("新建分支…").OnClick(func() {
		state.open.Set(false)
		a.branchCreate = newBranchCreateForm(ch)
		a.bumpBranch()
	})
	button.Children(func() {
		ui.Icon(plusIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Accent))
		ui.Text("新建分支…").Style(s.FontSize(uiSize), s.TextColor(s.Palette.Accent))
	})
}

func (a *App) drawBranchCreateDialog() {
	ui.Watch(a.currentSig.Get, func(cur, _ *chat) {
		if f := a.branchCreate; f != nil && (cur == nil || f.ch != cur || cur.starts != f.starts) {
			a.branchCreate = nil
			a.bumpBranch()
		}
	})
	ui.DynamicOn(func() *branchCreateForm {
		_ = a.branchRev.Get()
		cur := a.currentSig.Get()
		f := a.branchCreate
		if f == nil || f.ch != cur || cur == nil || cur.starts != f.starts {
			return nil
		}
		return f
	}, func(f *branchCreateForm) {
		if f == nil {
			return
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, prev bool) {
			if !prev || v {
				return
			}
			if f.busy.Peek() {
				open.Set(true)
				return
			}
			if a.branchCreate == f {
				a.branchCreate = nil
				a.bumpBranch()
			}
		})
		create := func() { a.createBranch(f) }
		compactModal("branch-create", open, func(_ ui.Element) {
			ui.Text("新建分支").Style(s.FontSize(headingSize), s.FontWeight(s.Bold))
			ui.Text("基于当前 HEAD 创建并切换到新分支").Style(
				s.Width(320), s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			)
			uiTextField("branch-name", f.name, "例如：feat/inspector", func() bool {
				return f.err.Get() != ""
			}).OnSubmit(create).AutoFocus().Disabled(f.busy).Style(s.Width(320))
			ui.Show(func() bool { return f.err.Get() != "" }, func() {
				ui.Text(f.err).Style(
					s.Width(320), s.FontSize(captionSize), s.TextColor(s.Palette.Danger),
				)
			})
			ui.Row().Key("actions").Style(s.Gap(space2), s.Justify(s.End)).Children(func() {
				uiButton(btnSecondary, nil, "取消", f.busy, func() {
					a.branchCreate = nil
					a.bumpBranch()
				})
				uiButton(btnPrimary, nil, func() string {
					if f.busy.Get() {
						return "切换中…"
					}
					return "创建并切换"
				}, f.busy, create)
			})
		})
	})
}
