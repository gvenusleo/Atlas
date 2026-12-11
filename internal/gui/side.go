package gui

import (
	"strconv"

	"github.com/egoist/mygo/ui"
)

// panelButtons 画标题栏右端的固定检查器开关：从左到右依次为终端、更改、文件。
func (a *App) panelButtons(c *ui.Context, t *ui.Theme) {
	ui.Row(c).AlignItems(ui.Center).Gap(barGap).Children(func() {
		a.inspectorButtons(c, t, a.current, false)
	})
}

func (a *App) inspectorButtons(c *ui.Context, t *ui.Theme, ch *chat, expanded bool) {
	hasRepo := a.hasRepos(ch)
	changesTip := "更改 (⌘⇧G)"
	if !hasRepo {
		changesTip = "当前目录没有 Git 仓库"
	}
	pick := func(tab sidePanel, toggle func()) func() {
		if expanded {
			return func() { a.switchInspectorTab(ch, tab) }
		}
		return toggle
	}
	panelButton(c, t, terminalIcon, "终端", "终端 (⌃`)", ch.panelOpen(termPanel),
		false, false, pick(termPanel, a.toggleTerminal))
	panelButton(c, t, diffIcon, "更改", changesTip, ch.panelOpen(changesPanel),
		!hasRepo, false, pick(changesPanel, a.toggleChanges))
	panelButton(c, t, folderIcon, "文件", "文件 (⌘⇧E)", ch.panelOpen(filesPanel),
		false, ch.dirtyTabs() > 0, pick(filesPanel, a.toggleFiles))
}

func panelButton(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, label, tip string,
	open, disabled, dot bool, click func(),
) {
	btn := ui.ToggleBase(c.Key(label), &open)
	styleBarButton(c, t, btn, glyph, label, tip, open, disabled, dot)
	if !disabled {
		btn.OnClick(click)
	}
}

func styleBarButton(
	c *ui.Context, t *ui.Theme, btn ui.Element, glyph *ui.SVG,
	label, tip string, open, disabled, dot bool,
) {
	btn.Size(barButton, barButton).Radius(radiusSM).
		Justify(ui.Center).AlignItems(ui.Center).
		Label(label).Tooltip(tip).Disabled(disabled)
	color := t.TextMuted
	if disabled {
		btn.Opacity(disabledAlpha)
	} else {
		switch {
		case open && btn.Hovered():
			btn.Background(fillActiveHover(t))
			color = accentFg(t)
		case open:
			btn.Background(fillActive(t))
			color = accentFg(t)
		case btn.Pressed():
			btn.Background(fillPressed(t))
		case btn.Hovered():
			btn.Background(fillHover(t))
		}
	}
	btn.Children(func() {
		ui.Icon(c, glyph).FontSize(iconMD).TextColor(color)
		if dot {
			ui.Box(c).Absolute().Top(space1-1).Right(space1-1).
				Size(space1+2, space1+2).Radius(radiusXS).Background(accentFg(t)).IgnoreInput(true)
		}
	})
}

func compactCount(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

func cardTop(c *ui.Context) float32 {
	if c.TitleBar().Right > 0 {
		return titleBarHeight(c)
	}
	return edge
}

func clampSideSlot(width, mainW float32) float32 {
	return min(max(width, sideSlotMin), max(mainW-chatMin, sideSlotMin))
}

func inspectorFocusHandle(ch *chat) *ui.Handle {
	if ch == nil || !ch.inspectorOpen {
		return nil
	}
	switch ch.inspectorTab {
	case termPanel:
		if len(ch.terms) > 0 && ch.termTab >= 0 && ch.termTab < len(ch.terms) {
			return &ch.terms[ch.termTab].focus
		}
	case filesPanel:
		if ch.files != nil {
			return &ch.files.focus
		}
	case changesPanel:
		if ch.changes != nil {
			return &ch.changes.focus
		}
	}
	return nil
}

// inspectorFocused 报告当前焦点是否位于右侧检查器内；同帧切换父容器后的二次构建里
// 新建节点尚未布局（parent 链未建立），需同时检查当前面板句柄的 Focused 状态。
func (a *App) inspectorFocused(c *ui.Context) bool {
	if a.sideFocus.FocusWithin(c) {
		return true
	}
	h := inspectorFocusHandle(a.current)
	return h != nil && h.Focused(c)
}

// preserveInspectorFocus 在停靠态与浮层动画态切换父容器时保留检查器内已有的焦点。
func (a *App) preserveInspectorFocus(c *ui.Context, ch *chat) {
	if h := inspectorFocusHandle(ch); h != nil && h.FocusWithin(c) {
		h.Focus(c)
	}
}

// dockedMain 用原生 Split 布局停靠态的对话区与右侧检查器，拖动热区居中重合在卡片左边框上。
func (a *App) dockedMain(c *ui.Context, t *ui.Theme, ch *chat, mainW float32) {
	cardW := max(clampSideSlot(a.sideWidth, mainW)-edge, sideMin)
	quietSplit(c.Key("main-split"), t, &a.sideWidth, ui.Transparent,
		func() { a.conversation(c, t, ch) },
		func() {
			ui.Column(c.Key("side")).Fill().Padding(cardTop(c), edge, edge, 0).Children(func() {
				a.inspectorCard(c, t, ch, cardW)
			})
		},
	).SplitSecond().SplitGap(0).SplitReset(sideSlotDefault).
		SplitLimits(ui.SplitLimits{FirstMin: chatMin, SecondMin: sideSlotMin}).Fill()
}

// inspectorLayer 在滑入滑出与扩展还原期间渲染右侧检查器浮层，避免对话区随动画重排。
func (a *App) inspectorLayer(
	c *ui.Context, t *ui.Theme, ch *chat, mainW, sideW, shown, expanded float32,
) {
	normalTop := cardTop(c)
	expandedTop := normalTop + (1-a.nav.shown)*max(titleBarHeight(c)-normalTop, 0)
	top := normalTop + (expandedTop-normalTop)*expanded
	baseW := max(sideW-edge, sideMin)
	fullW := max(mainW-2*edge, sideMin)
	cardW := baseW + (fullW-baseW)*expanded

	if expanded >= 1 {
		ui.Row(c.Key("expanded-drag")).Absolute().Top(0).Left(0).Right(0).
			Height(top).DragWindow()
	}
	panel := ui.Column(c.Key("side")).Absolute().Top(top).Bottom(edge).Right(edge)
	if expanded >= 1 && shown >= 1 {
		panel.Left(edge)
	} else {
		panel.Width(cardW)
	}
	if shown < 1 {
		panel.Translate((1-shown)*sideW, 0)
	}
	panel.Children(func() { a.inspectorCard(c, t, ch, cardW) })
}

// inspectorCard 渲染单一右侧检查器浮动卡片：无框顶栏 + 当前面板正文。
func (a *App) inspectorCard(c *ui.Context, t *ui.Theme, ch *chat, cardW float32) {
	applyCardShadow(
		ui.Column(c.Key(ch.key)).Bind(&a.sideFocus).Grow(1).MinHeight(0).Radius(radiusMD).
			Background(surfaceCanvas(t)).Border(1, borderDefault(t)).Clip(),
		t,
	).Children(func() {
		switch ch.inspectorTab {
		case changesPanel:
			if ch.changes != nil {
				a.changesCard(c, t, ch, cardW)
			}
		case filesPanel:
			if ch.files != nil {
				a.filesCard(c, t, ch, cardW)
			}
		case termPanel:
			a.drawTerminalPanel(c, t, ch)
		}
	})
}

// inspectorActions 在当前面板顶栏右端画扩展/还原与收起按钮。
func (a *App) inspectorActions(c *ui.Context, t *ui.Theme, ch *chat) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(space1).Children(func() {
		glyph, label := expandIcon, "扩展面板"
		if ch.inspectorExpanded {
			a.inspectorButtons(c, t, ch, true)
			glyph, label = restoreIcon, "还原面板"
		}
		iconButton(c.Key("expand-inspector"), t, glyph, label, barButton,
			func() { ch.toggleExpand(ch.inspectorTab) })
		iconButton(c.Key("close-inspector"), t, closeIcon, "收起检查器", barButton,
			func() { a.closeInspector(ch) })
	})
}
