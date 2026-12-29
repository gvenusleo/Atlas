package desktop

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

var (
	barBtnBaseStyle = s.Of(
		s.Width(barButton), s.Height(barButton), s.Radius(radiusSM),
		s.Justify(s.Center), s.Align(s.Center),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
)

// panelButtons 画标题栏右端的检查器开关：条件出现的子代理，以及固定的终端、更改、文件。
func (a *App) panelButtons(ch *chat) {
	ui.Row().Style(s.Align(s.Center), s.Gap(barGap)).Children(func() {
		a.inspectorButtons(ch, false)
	})
}

func (a *App) inspectorButtons(ch *chat, expanded bool) {
	hasRepo := func() bool {
		ch.stateRev.Get()
		return a.hasRepos(ch)
	}
	changesTip := func() string {
		if !hasRepo() {
			return "当前目录没有 Git 仓库"
		}
		return "更改 (⌘⇧G)"
	}
	pick := func(tab sidePanel, toggle func()) func() {
		if expanded {
			return func() { a.switchInspectorTab(ch, tab) }
		}
		return toggle
	}
	panelOpen := func(tab sidePanel) func() bool {
		return func() bool {
			return ch.inspectorOpenSig.Get() && ch.inspectorTabSig.Get() == tab
		}
	}
	hasSubagents := func() bool {
		return len(ch.subagentsSig.Get().Items) > 0
	}
	ui.Show(hasSubagents, func() {
		panelButton(kit.BotIcon, "子代理", "子代理", panelOpen(subagentPanel),
			func() bool { return false }, func() bool { return false },
			pick(subagentPanel, a.toggleSubagents))
	})
	panelButton(terminalIcon, "终端", "终端 (⌃`)", panelOpen(termPanel),
		func() bool { return false }, func() bool { return false },
		pick(termPanel, a.toggleTerminal))
	panelButton(diffIcon, "更改", changesTip, panelOpen(changesPanel),
		func() bool { return !hasRepo() }, func() bool { return false },
		pick(changesPanel, a.toggleChanges))
	panelButton(folderIcon, "文件", "文件 (⌘⇧E)", panelOpen(filesPanel),
		func() bool { return false }, func() bool {
			ch.stateRev.Get()
			return ch.dirtyTabs() > 0
		},
		pick(filesPanel, a.toggleFiles))
}

func panelButton[T ui.StringValue](
	glyph *ui.SVG, label string, tip T,
	openFn, disabledFn, dotFn func() bool, click func(),
) {
	active := func() bool { return !disabledFn() && openFn() }
	btn := ui.ButtonBase().Key(label).Role(ui.RoleToggleButton).Checked(openFn).
		Style(barBtnBaseStyle, s.When(active, activeFillStyle)).
		Label(label).Tooltip(tip).Disabled(disabledFn).
		OnClick(func() {
			if !disabledFn() {
				click()
			}
		})
	btn.Children(func() {
		ui.Icon(glyph).Style(
			s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted),
			s.When(active, s.TextColor(s.Palette.Accent)),
		)
		ui.Show(dotFn, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(space1-1), s.Right(space1-1),
				s.Width(space1+2), s.Height(space1+2), s.Radius(radiusXS),
				s.Background(s.Palette.Accent),
			).IgnoreInput(true)
		})
	})
}

func compactCount(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

func cardTop(c *ui.Context) float32 {
	if c.TitleBar().Get().Right > 0 {
		return titleBarHeight(c)
	}
	return edge
}

func clampSideSlot(width, mainW float32) float32 {
	return min(max(width, sideSlotMin), max(mainW-chatMin, sideSlotMin))
}

// inspectorFocused 报告当前焦点是否位于当前会话的右侧检查器内。
func (a *App) inspectorFocused() bool {
	ch := a.current
	return ch != nil && ch.sideFocus != (ui.Element{}) && ch.sideFocus.FocusWithin()
}

// inspectorLayer 统一承载右侧检查器的停靠、拖动调宽、滑入滑出与全区扩展，全程不卸载面板内容。
func (a *App) inspectorLayer(
	ch *chat, navShown *ui.Animated,
	mainW, sideW func() float32, shown, expanded *ui.Animated,
) {
	c := ui.Current()
	topFn := func() float32 {
		normalTop := cardTop(c)
		expandedTop := normalTop + (1-navShown.Get())*max(titleBarHeight(c)-normalTop, 0)
		return normalTop + (expandedTop-normalTop)*expanded.Get()
	}
	cardW := func() float32 {
		baseW := max(sideW()-edge, sideMin)
		fullW := max(mainW()-2*edge, sideMin)
		return baseW + (fullW-baseW)*expanded.Get()
	}

	ui.Show(func() bool { return expanded.Get() >= 1 }, func() {
		ui.Row().Key("expanded-drag").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(topFn),
		).DragWindow()
	})
	panel := ui.Column().Key("side").Style(
		s.Position(s.Absolute), s.Top(topFn), s.Bottom(edge), s.Right(edge),
		s.Width(cardW),
		ui.LivePose(func() s.Transform {
			v := shown.Get()
			if v >= 1 {
				return s.Transform{}
			}
			return s.Transform{X: (1 - v) * sideW()}
		}),
	)
	panel.Children(func() { a.inspectorCard(ch, cardW) })

	// 停靠态下在卡片左缘放置 6px 拖动热区，拖动或方向键调整宽度、双击恢复默认宽度。
	ui.Show(func() bool { return shown.Get() >= 1 && expanded.Get() == 0 }, func() {
		var dragging bool
		var startX, startW float32
		ui.Box().Key("side-divider").Focusable().Role(ui.RoleSplitter).Label("调整右侧面板宽度").Style(
			s.Position(s.Absolute), s.Top(topFn), s.Bottom(edge),
			s.Right(func() float32 { return sideW() - 3 }),
			s.Width(6), s.Cursor(s.CursorResizeEW),
		).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				if ev.Clicks >= 2 {
					a.sideWidthSig.Set(sideSlotDefault)
					return
				}
				dragging, startX, startW = true, ev.Window.X, a.sideWidthSig.Peek()
			case ui.PointerMove:
				if dragging {
					a.sideWidthSig.Set(clampSideSlot(startW-(ev.Window.X-startX), mainW()))
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
			}
		}).OnKey(func(ev ui.KeyEvent) bool {
			step := float32(24)
			if ev.Mods&ui.Shift != 0 {
				step = 64
			}
			switch ev.Key {
			case ui.KeyLeft:
				a.sideWidthSig.Set(clampSideSlot(a.sideWidthSig.Peek()+step, mainW()))
				return true
			case ui.KeyRight:
				a.sideWidthSig.Set(clampSideSlot(a.sideWidthSig.Peek()-step, mainW()))
				return true
			case ui.KeyHome:
				a.sideWidthSig.Set(sideSlotDefault)
				return true
			}
			return false
		})
	})
}

// inspectorCard 渲染单一右侧检查器浮动卡片：无框顶栏 + 当前面板正文。
func (a *App) inspectorCard(ch *chat, cardW func() float32) {
	ui.Column().Key(ch.key).Ref(&ch.sideFocus).Style(
		s.Grow(1), s.MinHeight(0), s.Radius(radiusMD),
		s.Background(s.Palette.Background),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Overflow(s.Clip), cardShadowAttr,
	).Children(func() {
		ui.DynamicOn(ch.inspectorTabSig.Get, func(tab sidePanel) {
			switch tab {
			case subagentPanel:
				a.subagentCard(ch)
			case changesPanel:
				ui.Show(func() bool {
					ch.stateRev.Get()
					return ch.changes != nil
				}, func() {
					a.changesCard(ch, cardW)
				})
			case filesPanel:
				ui.Show(func() bool {
					ch.stateRev.Get()
					return ch.files != nil
				}, func() {
					a.filesCard(ch)
				})
			case termPanel:
				a.drawTerminalPanel(ch)
			}
		})
	})
}

// inspectorActions 在当前面板顶栏右端画扩展/还原与收起按钮。
func (a *App) inspectorActions(ch *chat) {
	ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(space1)).Children(func() {
		ui.Show(ch.inspectorExpandedSig, func() {
			a.inspectorButtons(ch, true)
		})
		glyph := func() *ui.SVG {
			if ch.inspectorExpandedSig.Get() {
				return restoreIcon
			}
			return expandIcon
		}
		label := func() string {
			if ch.inspectorExpandedSig.Get() {
				return "还原面板"
			}
			return "扩展面板"
		}
		iconButton(glyph, label, barButton, func() {
			ch.toggleExpand(ch.inspectorTab)
		}).Key("inspector-expand")
		iconButton(closeIcon, "收起检查器", barButton, func() {
			a.closeInspector(ch)
		}).Key("inspector-close")
	})
}
