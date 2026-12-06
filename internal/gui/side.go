package gui

import (
	"strconv"

	"github.com/egoist/mygo/ui"
)

// panelButtons 画标题栏右端的固定开关：从左到右依次为大纲（有内容时）、终端、更改、文件。
func (a *App) panelButtons(c *ui.Context, t *ui.Theme) {
	ch := a.current
	ui.Row(c).AlignItems(ui.Center).Gap(barGap).Children(func() {
		if ch.hasOutline() {
			a.outlineButton(c, t, ch)
		}
		a.inspectorButtons(c, t, ch, false)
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

// sideHandle 是对话区与检查器卡片之间的拖动条，平时隐形，悬停或拖动时居中显示 2px 竖线。
func (a *App) sideHandle(c *ui.Context, t *ui.Theme) {
	handle := ui.Row(c.Key("side-handle")).Absolute().Top(0).Bottom(0).
		Right(edge + a.sideWidth).Width(handleWidth).Justify(ui.Center).
		AlignItems(ui.Stretch).Cursor(ui.CursorResizeEW)
	if dx, _, ok := handle.Dragged(); ok {
		a.sideWidth -= dx
	}
	if handle.DoubleClicked() {
		a.sideWidth = sideDefault
	}
	if handle.Hovered() || handle.Dragging() {
		color := t.TextMuted
		if handle.Dragging() {
			color = borderFocus(t)
		}
		handle.Children(func() {
			ui.Box(c).Width(2).Margin(cardTop(c)+space1, 0, edge+space1, 0).
				Radius(radiusXS).Background(color)
		})
	}
}

// inspectorLayer 在主区顶层渲染单一右侧检查器及其拖动条：开关时整体沿右缘滑入滑出，
// 扩展与还原时浮在对话区上方平滑伸缩至全宽，全程保持同一父容器不丢失焦点或滚动状态。
func (a *App) inspectorLayer(
	c *ui.Context, t *ui.Theme, ch *chat, mainW, shown, expanded float32,
) {
	normalTop := cardTop(c)
	expandedTop := normalTop + (1-a.nav.shown)*max(titleBarHeight(c)-normalTop, 0)
	top := normalTop + (expandedTop-normalTop)*expanded
	fullW := max(mainW-2*edge, sideMin)
	cardW := a.sideWidth + (fullW-a.sideWidth)*expanded

	if expanded >= 1 {
		ui.Row(c.Key("expanded-drag")).Absolute().Top(0).Left(0).Right(0).
			Height(top).DragWindow()
	}
	if shown >= 1 && expanded == 0 {
		a.sideHandle(c, t)
	}
	panel := ui.Column(c.Key("side")).Absolute().Top(top).Bottom(edge).Right(edge)
	if expanded >= 1 && shown >= 1 {
		panel.Left(edge)
	} else {
		panel.Width(cardW)
	}
	if shown < 1 {
		panel.Translate((1-shown)*(cardW+handleWidth+edge), 0)
	}
	panel.Children(func() { a.inspectorCard(c, t, ch, cardW) })
}

// inspectorCard 渲染单一右侧检查器浮动卡片：无框顶栏 + 当前面板正文。
func (a *App) inspectorCard(c *ui.Context, t *ui.Theme, ch *chat, cardW float32) {
	applyCardShadow(
		ui.Column(c.Key(ch.key)).Grow(1).MinHeight(0).Radius(radiusMD).
			Background(surfaceCanvas(t)).Border(1, borderDefault(t)).Clip(),
		t,
	).Children(func() {
		switch ch.inspectorTab {
		case changesPanel:
			a.changesCard(c, t, ch, cardW)
		case filesPanel:
			a.filesCard(c, t, ch, cardW)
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
