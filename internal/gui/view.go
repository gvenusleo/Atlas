package gui

import (
	"cmp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// view 构建主窗口：左侧会话列表，右侧当前会话与单一检查器，以及全局弹层。
func (a *App) view(c *ui.Context) {
	t := a.applyTheme(c)
	a.nav.keyNav = false
	ch := a.current
	a.sideFocused = a.inspectorFocused(c)
	a.syncMenuState(ch)
	c.OnShortcut(ui.Cmd, ui.KeyB, a.toggleSidebar)
	c.OnShortcut(ui.Cmd, ui.KeyN, a.newChat)
	if !a.terminalFocused(c, ch) {
		c.OnShortcut(ui.Cmd, ui.KeyK, a.openLauncher)
	}
	if runtime.GOOS != "darwin" {
		c.OnShortcut(ui.Cmd, ui.KeyComma, a.openSettings)
	}
	c.OnShortcut(ui.Ctrl, ui.KeyBackquote, a.toggleTerminal)
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyG, func() {
		if a.hasRepos(ch) {
			a.toggleChanges()
		}
	})
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyE, a.toggleFiles)
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyO, func() {
		if !a.showTasks {
			ch.toggleOutline()
		}
	})
	c.OnShortcut(ui.Cmd, ui.KeyL, a.focusComposer)
	c.OnShortcut(ui.Cmd, ui.KeyPeriod, func() {
		if !a.showTasks && ch.run.Running {
			a.cancelTurn(ch)
		}
	})

	ui.Column(c).Fill().Children(func() {
		a.panes(c, t)
	})
	a.sidebarToggle(c, t)
	a.dialogs(c)
	a.launcherDialog(c, t)
	a.taskFormDialog(c, t)
	a.taskDialogs(c)
	a.quitDialog(c)
	for _, toast := range a.pendingToasts {
		c.AddToast(toast)
	}
	a.pendingToasts = nil
	if a.toast != "" {
		c.Toast(a.toast)
		a.toast = ""
	}
}

func (a *App) focusComposer() {
	a.showTasks = false
	a.current.inspectorExpanded = false
	a.current.focusInput = true
}

func (a *App) terminalFocused(c *ui.Context, ch *chat) bool {
	return !a.showTasks && ch.panelOpen(termPanel) && len(ch.terms) > 0 &&
		ch.terms[ch.termTab].focus.Focused(c)
}

func clampSidebar(w float32) float32 {
	return min(max(w, sidebarMin), sidebarMax)
}

func (a *App) panes(c *ui.Context, t *ui.Theme) {
	target := float32(1)
	if a.nav.hidden {
		target = 0
	}
	probe := ui.Box(c.Key("sidebar-anim")).Size(0, 0)
	a.nav.shown = probe.AnimateTo("shown", target, ui.Animation{Duration: 200 * time.Millisecond})

	a.nav.width = clampSidebar(a.nav.width)
	switch {
	case a.nav.shown >= 1:
		quietSplit(c, t, &a.nav.width, t.Border,
			func() { a.sidebar(c, t) }, func() { a.main(c, t) }).
			SplitReset(sidebarDefault).Fill()
		a.nav.width = clampSidebar(a.nav.width)
	case a.nav.shown > 0:
		ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c.Key("sidebar")).Width(a.nav.width*a.nav.shown).Shrink(0).ClipX().
				BorderWidth(0, 1, 0, 0).BorderColor(borderSubtle(t)).Children(func() {
				ui.Column(c).Width(a.nav.width).Shrink(0).Grow(1).Children(func() {
					a.sidebar(c, t)
				})
			})
			ui.Column(c.Key("main")).Grow(1).MinWidth(0).Children(func() {
				a.main(c, t)
			})
		})
	default:
		ui.Column(c).Grow(1).Children(func() { a.main(c, t) })
	}
}

func titleBarHeight(c *ui.Context) float32 {
	return max(c.TitleBar().Height, titleBarMin)
}

func (a *App) sidebarToggle(c *ui.Context, t *ui.Theme) {
	top := (titleBarHeight(c) - barButton) / 2
	btn := ui.ButtonBase(c).Absolute().Top(top).Left(c.TitleBar().Left+space1+2).
		Size(barButton, barButton).Radius(radiusSM).
		Justify(ui.Center).AlignItems(ui.Center).
		Label("切换侧栏").Tooltip("切换侧栏 (⌘B)")
	switch {
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(a.toggleSidebar)
	btn.Children(func() {
		ui.Icon(c, sidebarIcon).FontSize(iconMD).TextColor(t.TextMuted)
	})
}

// titleBar 画主区全宽顶栏：左侧是标题/面包屑，右侧是条件诊断警告按钮与固定槽位检查器开关。
func (a *App) titleBar(c *ui.Context, t *ui.Theme, title string) ui.Element {
	ch := a.current
	bar := c.TitleBar()
	left := gutter + (1-a.nav.shown)*max(bar.Left+40-gutter, 0)
	right := bar.Right + barInset
	return ui.Row(c).Height(titleBarHeight(c)).Shrink(0).AlignItems(ui.Center).Gap(space2).
		Padding(0, right, 0, left).DragWindow().Children(func() {
		if a.fromTasks {
			a.runCrumbs(c, title)
		} else if title != "" {
			ui.Text(c, title).FontSize(uiSize).SingleLine().MinWidth(0).Shrink(1)
			if ch.agentID != "" {
				a.titleAgentPill(c, t, ch)
			}
		}
		ui.Box(c).Grow(1).MinWidth(0)
		a.diagnosticsButton(c, t, ch)
		a.panelButtons(c, t)
	})
}

func (a *App) titleAgentPill(c *ui.Context, t *ui.Theme, ch *chat) {
	ag, hasAgent := a.agentInfo(ch.agentID)
	name := cmp.Or(ch.agentName, ag.Name, ch.agentID)
	status := cmp.Or(ch.agentStatus, ag.Status)
	disconnected := status == protocol.AgentDisconnected || status == protocol.AgentError
	btn := ui.ButtonBase(c.Key("title-agent-pill")).Height(agentTitlePillH).Padding(0, space2).
		Radius(radiusXS).AlignItems(ui.Center).Gap(space1).Shrink(0).
		Background(fillSubtle(t)).Label("外部 Agent：" + name).Tooltip("查看外部 Agent 连接状态")
	switch {
	case ch.agentStatusOpen:
		btn.Background(fillSelected(t))
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() {
		ch.agentStatusOpen = !ch.agentStatusOpen
		if ch.agentStatusOpen {
			a.refreshAgents()
		}
	})
	btn.Children(func() {
		if disconnected {
			ui.Row(c).Size(statusDotSize, statusDotSize).Radius(radiusXS).Background(t.Danger)
		}
		ui.Text(c, name).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
	})
	if !ch.agentStatusOpen {
		return
	}
	ui.PopoverBase(c.Key("agent-status-popover"), btn, &ch.agentStatusOpen, func(panel ui.Element) {
		popupPanel(panel, t).Width(agentPopoverW).Margin(space1, 0, space1, 0).
			Padding(space3).Gap(space3).Children(func() {
			a.drawAgentStatusPopover(c, t, ch, ag, hasAgent, name, status)
		})
	})
}

func (a *App) drawAgentStatusPopover(
	c *ui.Context, t *ui.Theme, ch *chat, ag protocol.AgentInfo, hasAgent bool,
	name string, status protocol.AgentStatus,
) {
	statusText, statusColor := agentStatusBadge(t, status)
	version := formatAgentVersion(ag.Version)
	errText, stderr := "", ""
	if status == protocol.AgentDisconnected || status == protocol.AgentError {
		errText = cmp.Or(ch.agentError, ag.Error)
	}
	if status != protocol.AgentStarting {
		stderr = strings.TrimSpace(cmp.Or(ch.agentStderr, ag.Stderr))
	}
	caps := ch.caps
	if hasAgent && (ag.Status == protocol.AgentReady || caps == (protocol.SessionCapabilities{})) {
		caps = ag.Capabilities
	}
	capLabels := agentCapabilityLabels(caps)

	ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1 + 2).Children(func() {
			ui.Text(c, name).FontSize(uiSize).Bold().SingleLine().MinWidth(0).Shrink(1)
			if version != "" {
				ui.Text(c, version).FontSize(captionSize).TextColor(t.TextMuted).
					SingleLine().Shrink(0)
			}
		})
		ui.Row(c).AlignItems(ui.Center).Gap(space1).Shrink(0).Children(func() {
			ui.Row(c).Size(statusDotSize, statusDotSize).Radius(radiusXS).Background(statusColor)
			ui.Text(c, statusText).FontSize(captionSize).TextColor(statusColor).SingleLine()
		})
	})
	if errText != "" || stderr != "" {
		drawAgentStatusDiagnostics(c, t, errText, stderr)
	}
	if len(capLabels) > 0 {
		drawAgentCapabilities(c, t, capLabels)
	}
	ui.Divider(c.Key("agent-status-sep"))
	ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
		uiButton(c.Key("popover-agent-settings"), t, btnGhost, settingsIcon, "配置…", false,
			func() {
				ch.agentStatusOpen = false
				a.openAgentConfig(ch.agentID)
			}).Padding(0, space2)
		ui.Box(c).Grow(1)
		uiButton(c.Key("popover-reconnect"), t, btnSecondary, rotateCCWIcon, "重新连接",
			ch.reconnecting || status == protocol.AgentStarting, func() {
				ch.agentStatusOpen = false
				a.reconnectAgent(ch)
			})
	})
}

func drawAgentStatusDiagnostics(c *ui.Context, t *ui.Theme, errText, stderr string) {
	box := ui.Column(c.Key("agent-status-stderr")).Gap(space1)
	stderrOpen := ui.Local(box, "open", func() bool { return false })
	box.Children(func() {
		if errText != "" {
			ui.Text(c, errText).FontSize(captionSize).TextColor(t.Danger).Selectable()
		}
		if stderr == "" {
			return
		}
		label := "查看日志"
		if *stderrOpen {
			label = "收起日志"
		}
		ui.Row(c).Children(func() {
			uiTextButton(c.Key("popover-toggle-stderr"), t, label, "查看进程错误输出",
				false, func() { *stderrOpen = !*stderrOpen })
		})
		if *stderrOpen {
			ui.Box(c).Radius(radiusSM).Background(surfaceCode(t)).Border(1, borderSubtle(t)).
				Padding(space2).Children(func() {
				ui.Scroll(c).MaxHeight(120).Children(func() {
					ui.Text(c, stderr).Font(codeFont.Family).FontSize(codeSize).
						TextColor(t.TextMuted).Selectable()
				})
			})
		}
	})
}

func drawAgentCapabilities(c *ui.Context, t *ui.Theme, labels []string) {
	ui.Column(c.Key("agent-status-caps")).Gap(space1 + 2).Children(func() {
		ui.Text(c, "支持能力").FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		ui.Row(c).Wrap().Gap(space1).Children(func() {
			for _, label := range labels {
				ui.Row(c.Key("cap-"+label)).Height(agentTitlePillH).Padding(0, space2).
					AlignItems(ui.Center).Radius(radiusXS).Background(fillSubtle(t)).
					Children(func() {
						ui.Text(c, label).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
					})
			}
		})
	})
}

func agentStatusBadge(t *ui.Theme, status protocol.AgentStatus) (string, ui.Color) {
	switch status {
	case protocol.AgentReady:
		return "已连接", t.Success
	case protocol.AgentStarting:
		return "正在连接…", t.TextMuted
	case protocol.AgentAuthRequired:
		return "需要鉴权", t.Warning
	case protocol.AgentDisconnected, protocol.AgentError:
		return "已断开", t.Danger
	default:
		return "未连接", t.TextMuted
	}
}

func formatAgentVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

func (a *App) diagnosticsButton(c *ui.Context, t *ui.Theme, ch *chat) {
	if len(ch.diagnostics) == 0 {
		ch.diagnosticsOpen = false
		return
	}
	btn := ui.ButtonBase(c.Key("diagnostics-btn")).Height(controlHeightSM).Padding(0, space2).
		Radius(radiusSM).AlignItems(ui.Center).Gap(space1).
		Label("资源诊断").Tooltip("查看未加载的指令或技能")
	switch {
	case ch.diagnosticsOpen:
		btn.Background(bannerBg(t.Warning))
	case btn.Pressed():
		btn.Background(fillPressed(t))
	case btn.Hovered():
		btn.Background(fillHover(t))
	}
	btn.OnClick(func() { ch.diagnosticsOpen = !ch.diagnosticsOpen })
	btn.Children(func() {
		ui.Icon(c, scrollIcon).FontSize(iconSM).TextColor(t.Warning)
		ui.Text(c, strconv.Itoa(len(ch.diagnostics))).FontSize(captionSize).
			TextColor(t.Warning).SingleLine()
	})
	if !ch.diagnosticsOpen {
		return
	}
	ui.PopoverBase(c.Key("diagnostics-popover"), btn, &ch.diagnosticsOpen, func(panel ui.Element) {
		popupPanel(panel, t).Width(360).Margin(space1, 0, space1, 0).Padding(space3).Gap(space2).
			Children(func() {
				ui.Text(c, "有指令或技能未加载").FontSize(uiSize).Bold()
				ui.Scroll(c).MaxHeight(180).Children(func() {
					ui.Column(c).Gap(space1).Children(func() {
						for _, message := range ch.diagnostics {
							ui.Text(c, message).FontSize(captionSize).
								TextColor(t.TextMuted).Selectable()
						}
					})
				})
			})
	})
}

func column(c *ui.Context, vertical float32, fn func()) ui.Element {
	return columnPad(c, vertical, vertical, fn)
}

func columnPad(c *ui.Context, top, bottom float32, fn func()) ui.Element {
	return ui.Row(c).Justify(ui.Center).Padding(top, gutter, bottom, gutter).Children(func() {
		ui.Column(c).Grow(1).MaxWidth(contentWidth).Children(fn)
	})
}

// main 构建主区：停靠态以原生 Split 并排对话与右侧检查器，动画与扩展态以浮层承载检查器。
func (a *App) main(c *ui.Context, t *ui.Theme) {
	if a.showTasks {
		a.tasksView(c, t)
		return
	}
	ch := a.current
	window, _ := c.Size()
	mainW := a.mainBox.Bounds(c).W
	if mainW <= 0 {
		mainW = max(window-a.nav.width*a.nav.shown, sideMin)
	}
	root := ui.Box(c).Bind(&a.mainBox).Fill().Background(surfaceCanvas(t))
	root.Children(func() {
		probe := ui.Box(c.Key("inspector-anim-"+ch.key)).Size(0, 0)
		openTarget, expandTarget := float32(0), float32(0)
		if ch.inspectorOpen {
			openTarget = 1
			if ch.inspectorExpanded {
				expandTarget = 1
			}
		}
		animation := ui.Animation{Duration: 150 * time.Millisecond}
		shown := probe.AnimateTo("shown", openTarget, animation)
		animation.Duration = 180 * time.Millisecond
		expanded := probe.AnimateTo("expanded", expandTarget, animation)
		docked := shown >= 1 && expanded == 0
		if docked != ch.inspectorDocked {
			ch.inspectorDocked = docked
			a.preserveInspectorFocus(c, ch)
		}
		if docked {
			a.dockedMain(c, t, ch, mainW)
			return
		}
		if shown > 0 && shown < 1 {
			root.ClipX()
		}
		sideW := clampSideSlot(a.sideWidth, mainW)
		// 底层对话区仅扣除停靠态检查器宽度；扩展或还原期间对话区宽度不变、零重排。
		if expanded < 1 {
			ui.Row(c.Key("chat-layer")).Fill().AlignItems(ui.Stretch).Children(func() {
				ui.Column(c.Key("chat")).Grow(1).MinWidth(0).Children(func() {
					a.conversation(c, t, ch)
				})
				if shown > 0 {
					ui.Box(c).Width(sideW * shown).Shrink(0)
				}
			})
		}
		if shown > 0 {
			a.inspectorLayer(c, t, ch, mainW, sideW, shown, expanded)
		}
	})
}

// conversation 构建当前会话：新会话居中欢迎，其余为标题栏、消息列表与底部输入区。
func (a *App) conversation(c *ui.Context, t *ui.Theme, ch *chat) {
	ui.Column(c.Key(ch.key)).Fill().Background(surfaceCanvas(t)).Children(func() {
		// 探针放在会话顶层，使新会话从欢迎页切入首条消息时也能平滑淡入运行态。
		runTarget, runAnim := float32(0), actionFadeOut
		if ch.run.Running && ch.run.Kind != protocol.RunCompaction && !ch.isCompacting() {
			runTarget, runAnim = 1, actionFadeIn
		}
		runAlpha := ui.Box(c.Key("run-fade")).Size(0, 0).AnimateTo("alpha", runTarget, runAnim)
		showRun := runTarget > 0 || runAlpha > 0

		if len(ch.items) == 0 && !ch.loading && !ch.run.Running && !showRun {
			a.titleBar(c, t, "")
			a.welcome(c, t, ch)
			return
		}
		a.titleBar(c, t, cmp.Or(ch.title, "新会话"))
		ui.Box(c).Grow(1).Children(func() { a.messages(c, t, ch, showRun, runAlpha) })
		column(c, 0, func() { a.composer(c, t, ch) })
		ui.Column(c).Height(space3)
	})
}

func (a *App) welcome(c *ui.Context, t *ui.Theme, ch *chat) {
	ui.Column(c).Grow(1).Justify(ui.Center).Children(func() {
		column(c, 0, func() {
			ui.Text(c, "今天想做点什么？").FontSize(titleSize).Padding(0, 0, space6+space1).
				TextAlign(ui.Center)
			a.composer(c, t, ch)
		})
	})
}

// messages 构建消息列表，跟随末尾直到用户上滚。
func (a *App) messages(c *ui.Context, t *ui.Theme, ch *chat, showRun bool, runAlpha float32) {
	blocks := ch.blocks()
	attachedRun := showRun && len(blocks) > 0 && blocks[len(blocks)-1].isReply()
	count := len(blocks)
	if showRun {
		count++
	}
	ch.list.Key = func(i int) any {
		if i == len(blocks) {
			return "run-status"
		}
		return blocks[i].items[0].id
	}
	ch.list.FollowEnd = true
	ch.list.FollowAnimation = &ui.Smooth
	ch.seek(blocks)
	a.loadOlder(ch)
	ui.Column(c).Fill().ClipY().HandleInput(ch.handleMessageScroll).Children(func() {
		if ch.loading {
			panelLoadingSpinner(c, t, "正在载入会话", loading.Gather)
			return
		}
		if ch.paging {
			ui.Row(c).Justify(ui.Center).Padding(space2, 0).Children(func() {
				ui.Text(c, "正在加载更早记录…").FontSize(captionSize).TextColor(t.TextMuted)
			})
		}
		ui.List(c, &ch.list, count, func(i int) {
			var top, bottom float32
			if i == 0 {
				top = edgePad
			}
			if i == count-1 {
				bottom = edgePad
			}
			if i == len(blocks) {
				padTop := float32(space1 + 1)
				if attachedRun {
					padTop = 0
				}
				columnPad(c, padTop, space1+1, func() { a.runStatus(c, t, ch, runAlpha) }).
					Margin(top, 0, bottom)
				return
			}
			hideActions := attachedRun && i == len(blocks)-1
			padBottom := float32(space1 + 1)
			if hideActions {
				padBottom = 0
			}
			columnPad(c, space1+1, padBottom, func() { a.block(c, t, blocks[i], hideActions) }).
				Margin(top, 0, bottom)
		}).Grow(1).ScrollbarInsets(edgeHeight, 0, edgeHeight)
		edges(c, t)
		if count > 0 && !ch.list.AtEnd() {
			a.jumpToLatest(c, t, ch)
		}
		a.outlineRail(c, t, ch, blocks)
	})
}

func (ch *chat) handleMessageScroll(ev ui.InputEvent) bool {
	if ev.Kind != ui.InputScroll || ev.DY == 0 || ev.DX == 0 && ev.Mods&ui.Shift != 0 {
		return false
	}
	if ev.Momentum {
		return ch.ignoreScrollMomentum && ev.DY < 0
	}
	const wheelPause = 150 * time.Millisecond
	lastWheelUp := ch.lastWheelUp
	ch.lastWheelUp = time.Time{}
	if !ev.Precise && ev.DY < 0 {
		ch.lastWheelUp = ev.Time
		if ch.ignoreScrollMomentum && ev.Time.Sub(lastWheelUp) < wheelPause {
			return true
		}
	}
	ch.ignoreScrollMomentum = false
	return false
}

func edges(c *ui.Context, t *ui.Theme) {
	const steps = 8
	fade := make([]ui.GradientStop, steps+1)
	for i := range fade {
		u := float32(i) / steps
		fade[i] = ui.GradientStop{Color: fadeStopColor(t, (1-u)*(1-u)), At: u}
	}
	for _, bottom := range []bool{false, true} {
		angle := float32(180)
		strip := ui.Box(c).Absolute().Left(0).Right(0).Height(edgeHeight).PassThrough()
		if bottom {
			angle = 0
			strip.Bottom(0)
		} else {
			strip.Top(0)
		}
		strip.LinearGradient(ui.LinearGradient{Angle: angle, Stops: fade})
	}
}

func (a *App) jumpToLatest(c *ui.Context, t *ui.Theme, ch *chat) {
	const gap = space2 + 2
	size := float32(controlHeightMD + space1)
	ui.Column(c.Key("jump-to-latest")).Absolute().Left(0).Right(0).Bottom(0).
		Height(size + gap).MaxHeightPercent(100).AlignItems(ui.Center).Children(func() {
		btn := applyPopoverShadow(
			ui.ButtonBase(c).Size(size, size).MaxHeightPercent(100).Radius(size/2).
				Background(surfaceElevated(t)).Border(1, borderDefault(t)).
				Label("回到最新").Tooltip("回到最新"),
			t,
		)
		switch {
		case btn.Pressed():
			btn.Background(fillPressed(t).Over(surfaceElevated(t)))
		case btn.Hovered():
			btn.Background(fillHover(t).Over(surfaceElevated(t)))
		}
		btn.OnClick(func() {
			ch.ignoreScrollMomentum = true
			ch.list.ScrollToEnd()
		})
		btn.Children(func() {
			ui.Icon(c, arrowDownIcon).FontSize(iconMD).TextColor(t.TextMuted)
		})
	})
}
