package gui

import "github.com/egoist/mygo/ui"

func branchOptionLabel(option branchOption) string {
	if option.kind == detachedHead {
		return option.name + "（分离 HEAD）"
	}
	return option.name
}

func (a *App) drawBranchPicker(c *ui.Context, t *ui.Theme, ch *chat) {
	list := ch.branch.list
	if len(list.options) == 0 {
		return
	}
	current := list.options[list.current]
	button := ui.ButtonBase(c.Key("branch-picker"))
	state := ui.Local(button, "branch-select", func() selectSearchState {
		return selectSearchState{nav: listNav{pointer: noPointer}}
	})
	styleSelectTrigger(c, t, button, "分支", branchIcon, branchOptionLabel(current), false, false)
	button.OnClick(func() {
		state.open = !state.open
		if state.open {
			state.query, state.lastQ = "", ""
			state.nav = listNav{pointer: noPointer}
		}
	})
	if !state.open {
		return
	}
	ui.PopoverBase(c.Key("branch-popover"), button, &state.open, func(panel ui.Element) {
		const maxWidth = 340
		popupPanel(panel, t).MinWidth(min(max(button.Bounds().W, 240), maxWidth)).MaxWidth(maxWidth).
			Margin(space1, 0, space1, 0)
		if state.query != state.lastQ {
			state.nav.index, state.lastQ = 0, state.query
		}
		filtered := filterSelectOptions(list.options, state.query, branchOptionLabel)
		pick := func(option branchOption) {
			state.open = false
			if option != current {
				a.chooseBranch(ch, option.name, option.kind == remoteBranch)
			}
		}
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Padding(space1, space2).Children(func() {
			ui.Icon(c, searchIcon).FontSize(iconSM).TextColor(t.TextMuted).Shrink(0)
			ui.TextInputBase(c.Key("search"), &state.query).AutoFocus().Grow(1).MinWidth(0).
				Placeholder("搜索分支…").OnTextKey(func(k ui.TextKey) bool {
				return handleSearchSelectKey(k, state, filtered, pick)
			})
		})
		ui.Divider(c).Margin(space1, space1)
		renderSearchableOptions(c, t, state, filtered, current, branchOptionLabel,
			func(previous, next branchOption) bool {
				return previous.kind != remoteBranch && next.kind == remoteBranch
			}, pick)
		ui.Divider(c).Margin(space1, space1)
		a.drawNewBranchButton(c, t, ch, state)
	})
}

func (a *App) drawNewBranchButton(c *ui.Context, t *ui.Theme, ch *chat, state *selectSearchState) {
	button := popupItem(ui.ButtonBase(c.Key("new-branch")), t).Justify(ui.Start).
		AlignItems(ui.Center).Gap(space2).Label("新建分支…").OnClick(func() {
		state.open = false
		a.branchCreate = &branchCreateForm{ch: ch, starts: ch.starts}
	})
	if button.Hovered() {
		button.Background(fillHover(t))
	}
	button.Children(func() {
		ui.Icon(c, plusIcon).FontSize(iconSM).TextColor(accentFg(t))
		ui.Text(c, "新建分支…").FontSize(uiSize).TextColor(accentFg(t))
	})
}

func (a *App) drawBranchCreateDialog(c *ui.Context) {
	f := a.branchCreate
	if f == nil || f.ch != a.current || f.ch.starts != f.starts {
		a.branchCreate = nil
		return
	}
	t := c.Theme()
	open := true
	create := func() { a.createBranch(f) }
	compactModal(c, "branch-create", &open, func() {
		ui.Text(c, "新建分支").FontSize(headingSize).Bold()
		ui.Text(c, "基于当前 HEAD 创建并切换到新分支").Width(320).
			FontSize(captionSize).TextColor(t.TextMuted)
		uiTextField(c, t, "branch-name", &f.name, "例如：feat/inspector", f.err != "").
			AutoFocus().Width(320).Disabled(f.busy).OnSubmit(create)
		if f.err != "" {
			ui.Text(c, f.err).Width(320).FontSize(captionSize).TextColor(t.Danger)
		}
		ui.Row(c.Key("actions")).Gap(space2).Justify(ui.End).Children(func() {
			uiButton(c, t, btnSecondary, nil, "取消", f.busy, func() { a.branchCreate = nil })
			label := "创建并切换"
			if f.busy {
				label = "切换中…"
			}
			uiButton(c, t, btnPrimary, nil, label, f.busy, create)
		})
	})
	if !open && !f.busy {
		a.branchCreate = nil
	}
}
