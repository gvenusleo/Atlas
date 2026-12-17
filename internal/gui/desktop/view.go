package desktop

import (
	"cmp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

var (
	sidebarToggleStyle = s.Of(
		s.Position(s.Absolute), s.Width(barButton), s.Height(barButton),
		s.Radius(radiusSM), s.Justify(s.Center), s.Align(s.Center),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	agentPillStyle = s.Of(
		s.Height(agentTitlePillH), s.Padding(0, space2), s.Radius(radiusXS),
		s.Align(s.Center), s.Gap(space1), s.NoShrink(true),
		s.Background(tokenFillSubtle),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	diagnosticsBtnStyle = s.Of(
		s.Height(controlHeightSM), s.Padding(0, space2), s.Radius(radiusSM),
		s.Align(s.Center), s.Gap(space1),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
	)
	jumpLatestBtnStyle = s.Of(
		s.Radius((controlHeightMD+space1)/2),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		popoverShadowAttr,
	)
)

// view 构建主窗口：左侧会话列表，右侧当前会话与单一检查器，以及全局弹层。
func (a *App) view() {
	c := ui.Current()
	a.mainCtx = c
	a.syncWindowTheme(true)

	// 每分钟推进相对时间基准，刷新侧栏、消息和任务页的相对时间戳。
	var cancelTick func()
	var tick func()
	tick = func() {
		bump(a.clockTick)
		cancelTick = c.After(time.Minute, tick)
	}
	cancelTick = c.After(time.Minute, tick)
	ui.OnCleanup(func() {
		if cancelTick != nil {
			cancelTick()
		}
	})

	// 会话切换、任务视图切换或仓库/大纲变化时同步原生菜单项可用态。
	ui.Effect(func() {
		ch := a.currentSig.Get()
		a.showTasksSig.Get()
		if ch != nil {
			ch.stateRev.Get()
			ch.blocksSig.Get()
			a.syncMenuState(ch)
		}
	})

	ui.Shortcut(ui.Cmd, ui.KeyB, a.toggleSidebar)
	ui.Shortcut(ui.Cmd, ui.KeyN, a.newChat)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if !a.terminalFocused(a.current) {
			a.openLauncher()
		}
	})
	if runtime.GOOS != "darwin" {
		ui.Shortcut(ui.Cmd, ui.KeyComma, a.openSettings)
	}
	ui.Shortcut(ui.Ctrl, ui.KeyBackquote, a.toggleTerminal)
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyG, func() {
		if ch := a.current; ch != nil && a.hasRepos(ch) {
			a.toggleChanges()
		}
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyE, a.toggleFiles)
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, func() {
		if !a.showTasks && a.current != nil {
			a.current.toggleOutline()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyL, a.focusComposer)
	ui.Shortcut(ui.Cmd, ui.KeyPeriod, func() {
		if !a.showTasks && a.current != nil && a.current.run.Running {
			a.cancelTurn(a.current)
		}
	})

	navShown := ui.AnimateTo(func() float32 {
		if a.nav.hiddenSig.Get() {
			return 0
		}
		return 1
	}, ui.Animation{Duration: 200 * time.Millisecond})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.panes(navShown)
	})
	a.sidebarToggle()
	a.dialogs()
	a.launcherDialog()
	a.taskFormDialog()
	a.taskDialogs()
	a.quitDialog()
}

func (a *App) focusComposer() {
	a.setShowTasks(false)
	if a.current != nil {
		setSig(a.current.inspectorExpandedSig, false)
		ui.Flush()
		a.current.focusComposerNow()
	}
}

func (a *App) terminalFocused(ch *chat) bool {
	return !a.showTasks && ch != nil && ch.panelOpen(termPanel) && len(ch.terms) > 0 &&
		ch.termTab >= 0 && ch.termTab < len(ch.terms) && ch.terms[ch.termTab].el.FocusWithin()
}

func clampSidebar(w float32) float32 {
	return min(max(w, sidebarMin), sidebarMax)
}

func (a *App) panes(navShown *ui.Animated) {
	ui.Row().Style(s.Grow(1), s.Align(s.Stretch)).Children(func() {
		ui.Show(func() bool { return navShown.Get() > 0 }, func() {
			ui.Column().Key("sidebar").Style(
				s.Width(func() float32 { return (a.nav.widthSig.Get() + 1) * navShown.Get() }),
				s.NoShrink(true), s.Overflow(s.ClipX),
				s.BorderColor(s.Palette.Border), s.BorderWidth(0, 1, 0, 0),
			).Children(func() {
				ui.Column().Style(s.Width(a.nav.widthSig), s.NoShrink(true), s.Grow(1), s.MinHeight(0)).Children(func() {
					a.sidebar()
				})
			})
		})
		ui.Column().Key("main").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			a.main(navShown)
		})
		// 侧栏完全展开时在右缘叠加 6px 拖动热区，拖动或方向键调整宽度而不卸载主区内容。
		ui.Show(func() bool { return navShown.Get() >= 1 }, func() {
			var dragging bool
			var startX, startW float32
			ui.Box().Key("sidebar-divider").Focusable().Role(ui.RoleSplitter).Label("调整侧栏宽度").Style(
				s.Position(s.Absolute), s.Top(0), s.Bottom(0),
				s.Left(func() float32 { return a.nav.widthSig.Get() - 3 }),
				s.Width(6), s.Cursor(s.CursorResizeEW),
			).OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					if ev.Clicks >= 2 {
						a.nav.widthSig.Set(sidebarDefault)
						return
					}
					dragging, startX, startW = true, ev.Window.X, a.nav.widthSig.Peek()
				case ui.PointerMove:
					if dragging {
						a.nav.widthSig.Set(clampSidebar(startW + ev.Window.X - startX))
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
					a.nav.widthSig.Set(clampSidebar(a.nav.widthSig.Peek() - step))
					return true
				case ui.KeyRight:
					a.nav.widthSig.Set(clampSidebar(a.nav.widthSig.Peek() + step))
					return true
				case ui.KeyHome:
					a.nav.widthSig.Set(sidebarDefault)
					return true
				}
				return false
			})
		})
	})
}

func titleBarHeight(c *ui.Context) float32 {
	return max(c.TitleBar().Get().Height, titleBarMin)
}

func titleBarHeightAttr() s.Attr {
	c := ui.Current()
	return s.Height(func() float32 { return titleBarHeight(c) })
}

func (a *App) sidebarToggle() {
	c := ui.Current()
	ui.ButtonBase().Style(
		sidebarToggleStyle,
		s.Top(func() float32 { return (titleBarHeight(c) - barButton) / 2 }),
		s.Left(func() float32 { return c.TitleBar().Get().Left + space1 + 2 }),
	).Label("切换侧栏").Tooltip("切换侧栏 (⌘B)").OnClick(a.toggleSidebar).Children(func() {
		ui.Icon(sidebarIcon).Style(s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted))
	})
}

// titleBar 画主区全宽顶栏：左侧是标题/面包屑，右侧是条件诊断警告按钮与固定槽位检查器开关。
func (a *App) titleBar(ch *chat, navShown *ui.Animated, showTitle bool) ui.Element {
	c := ui.Current()
	return ui.Row().Style(
		titleBarHeightAttr(), s.NoShrink(true), s.Align(s.Center), s.Gap(space2),
		s.Padding(func() s.Edges {
			bar := c.TitleBar().Get()
			left := gutter + (1-navShown.Get())*max(bar.Left+40-gutter, 0)
			right := bar.Right + barInset
			return s.Pad(0, right, 0, left)
		}),
	).DragWindow().Children(func() {
		ui.Show(a.fromTasksSig, func() {
			a.runCrumbs(ch)
		})
		ui.Show(func() bool { return !a.fromTasksSig.Get() && showTitle }, func() {
			ui.Text(func() string {
				return cmp.Or(ch.titleSig.Get(), "新会话")
			}).Style(s.FontSize(uiSize), s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
			ui.Show(func() bool {
				ch.stateRev.Get()
				return ch.agentID != ""
			}, func() {
				a.titleAgentPill(ch)
			})
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(0))
		a.diagnosticsButton(ch)
		a.panelButtons(ch)
	})
}

func (a *App) titleAgentPill(ch *chat) {
	info := func() (protocol.AgentInfo, bool, string, protocol.AgentStatus) {
		ch.stateRev.Get()
		a.agentsRev.Get()
		ag, ok := a.agentInfo(ch.agentID)
		return ag, ok, cmp.Or(ch.agentName, ag.Name, ch.agentID), cmp.Or(ch.agentStatus, ag.Status)
	}
	nameFn := func() string {
		_, _, name, _ := info()
		return name
	}
	iconFn := func() *ui.SVG {
		_, _, name, _ := info()
		return a.agentIconByID(ch.agentID, name)
	}
	disconnectedFn := func() bool {
		_, _, _, st := info()
		return st == protocol.AgentDisconnected || st == protocol.AgentError
	}
	btn := ui.ButtonBase().Key("title-agent-pill").Style(agentPillStyle).
		Style(s.When(ch.agentStatusOpen, selectedFillStyle)).
		Label(func() string { return "外部 Agent：" + nameFn() }).
		Tooltip("查看外部 Agent 连接状态").
		OnClick(func() {
			next := !ch.agentStatusOpen.Peek()
			ch.agentStatusOpen.Set(next)
			if next {
				a.refreshAgents()
			}
		})
	btn.Children(func() {
		ui.Show(disconnectedFn, func() {
			ui.Row().Style(
				s.Width(statusDotSize), s.Height(statusDotSize),
				s.Radius(radiusXS), s.Background(s.Palette.Danger),
			)
		})
		ui.Icon(iconFn).Style(
			s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
		ui.Text(nameFn).Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
	})
	ui.PopoverBase(btn, ch.agentStatusOpen, func(panel ui.Element) {
		stderrOpen := ui.NewSignal(false)
		popupPanel(panel).Style(
			s.Width(agentPopoverW),
			s.Padding(space3), s.Gap(space3),
		).Children(func() {
			ui.Dynamic(func() {
				ag, hasAgent, name, status := info()
				a.drawAgentStatusPopover(ch, ag, hasAgent, name, status, stderrOpen)
			})
		})
	}, ui.Placement{Offset: space1})
}

func (a *App) drawAgentStatusPopover(
	ch *chat, ag protocol.AgentInfo, hasAgent bool,
	name string, status protocol.AgentStatus, stderrOpen *ui.Signal[bool],
) {
	statusText, statusColor := agentStatusBadge(status)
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

	ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1+2)).Children(func() {
			agentIconSlot(a.agentIconByID(ch.agentID, name), iconSM, iconXS)
			ui.Text(name).Style(
				s.FontSize(uiSize), s.FontWeight(s.Bold), s.SingleLine(true),
				s.MinWidth(0), s.Shrink(1),
			)
			if version != "" {
				ui.Text(version).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoShrink(true),
				)
			}
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(space1), s.NoShrink(true)).Children(func() {
			ui.Row().Style(
				s.Width(statusDotSize), s.Height(statusDotSize),
				s.Radius(radiusXS), s.Background(statusColor),
			)
			ui.Text(statusText).Style(
				s.FontSize(captionSize), s.TextColor(statusColor), s.SingleLine(true),
			)
		})
	})
	if errText != "" || stderr != "" {
		a.drawAgentStatusDiagnostics(errText, stderr, stderrOpen)
	}
	if len(capLabels) > 0 {
		drawAgentCapabilities(capLabels)
	}
	ui.Divider().Key("agent-status-sep")
	ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
		uiButton(btnGhost, settingsIcon, "配置…", false, func() {
			ch.agentStatusOpen.Set(false)
			a.openAgentConfig(ch.agentID)
		}).Style(s.Padding(0, space2))
		ui.Box().Style(s.Grow(1))
		uiButton(btnSecondary, rotateCCWIcon, "重新连接",
			ch.reconnecting || status == protocol.AgentStarting, func() {
				ch.agentStatusOpen.Set(false)
				a.reconnectAgent(ch)
			})
	})
}

func (a *App) drawAgentStatusDiagnostics(errText, stderr string, stderrOpen *ui.Signal[bool]) {
	ui.Column().Key("agent-status-stderr").Style(s.Gap(space1)).Children(func() {
		if errText != "" {
			ui.Text(errText).Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger)).Selectable()
		}
		if stderr == "" {
			return
		}
		label := func() string {
			if stderrOpen.Get() {
				return "收起日志"
			}
			return "查看日志"
		}
		ui.Row().Children(func() {
			uiTextButton(label, "查看进程错误输出", false, func() {
				stderrOpen.Set(!stderrOpen.Peek())
			})
		})
		ui.Show(stderrOpen, func() {
			ui.Box().Style(
				s.Radius(radiusSM), s.Background(tokenSurfaceCode),
				s.BorderWidth(1), s.BorderColor(tokenBorderSubtle), s.Padding(space2),
			).Children(func() {
				ui.ScrollView().Style(s.MaxHeight(120)).Children(func() {
					ui.Text(stderr).Style(
						s.Font(a.codeFontFamily),
						s.FontSize(codeSize), s.TextColor(s.Palette.TextMuted),
					).Selectable()
				})
			})
		})
	})
}

func drawAgentCapabilities(labels []string) {
	ui.Column().Key("agent-status-caps").Style(s.Gap(space1 + 2)).Children(func() {
		ui.Text("支持能力").Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
		)
		ui.Row().Style(s.Wrap(true), s.Gap(space1)).Children(func() {
			for _, label := range labels {
				ui.Row().Key("cap-"+label).Style(
					s.Height(agentTitlePillH), s.Padding(0, space2), s.Align(s.Center),
					s.Radius(radiusXS), s.Background(tokenFillSubtle),
				).Children(func() {
					ui.Text(label).Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
				})
			}
		})
	})
}

func agentStatusBadge(status protocol.AgentStatus) (string, s.Color) {
	switch status {
	case protocol.AgentReady:
		return "已连接", s.Palette.Success
	case protocol.AgentStarting:
		return "正在连接…", s.Palette.TextMuted
	case protocol.AgentAuthRequired:
		return "需要鉴权", s.Palette.Warning
	case protocol.AgentDisconnected, protocol.AgentError:
		return "已断开", s.Palette.Danger
	default:
		return "未连接", s.Palette.TextMuted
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

func (a *App) diagnosticsButton(ch *chat) {
	hasDiags := func() bool {
		ch.stateRev.Get()
		return len(ch.diagnostics) > 0
	}
	ui.Watch(hasDiags, func(has, _ bool) {
		if !has && ch.diagnosticsOpen.Peek() {
			ch.diagnosticsOpen.Set(false)
		}
	})
	ui.Show(hasDiags, func() {
		btn := ui.ButtonBase().Key("diagnostics-btn").Style(diagnosticsBtnStyle).
			Style(s.When(ch.diagnosticsOpen,
				s.Background(bannerBg(s.Palette.Warning)),
				s.Hover(s.Background(bannerBg(s.Palette.Warning))),
				s.Pressed(s.Background(bannerBg(s.Palette.Warning))),
			)).
			Label("资源诊断").Tooltip("查看未加载的指令或技能").
			OnClick(func() { ch.diagnosticsOpen.Set(!ch.diagnosticsOpen.Peek()) })
		btn.Children(func() {
			ui.Icon(scrollIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Warning))
			ui.Text(func() string {
				ch.stateRev.Get()
				return strconv.Itoa(len(ch.diagnostics))
			}).ContentTransition(ui.ContentTransition{Numeric: true}).
				Style(s.FontSize(captionSize), s.TextColor(s.Palette.Warning), s.SingleLine(true))
		})
		ui.PopoverBase(btn, ch.diagnosticsOpen, func(panel ui.Element) {
			popupPanel(panel).Style(
				s.Width(360), s.Padding(space3), s.Gap(space2),
			).Children(func() {
				ui.Text("有指令或技能未加载").Style(s.FontSize(uiSize), s.FontWeight(s.Bold))
				ui.ScrollView().Style(s.MaxHeight(180)).Children(func() {
					ui.Column().Style(s.Gap(space1)).Children(func() {
						ui.Dynamic(func() {
							ch.stateRev.Get()
							for _, message := range ch.diagnostics {
								ui.Text(message).Style(
									s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
								).Selectable()
							}
						})
					})
				})
			})
		}, ui.Placement{Offset: space1})
	})
}

func column(vertical float32, fn func()) ui.Element {
	return columnPad(vertical, vertical, fn)
}

func columnPad(top, bottom float32, fn func()) ui.Element {
	return ui.Row().Style(s.Justify(s.Center), s.Padding(top, gutter, bottom, gutter)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(contentWidth)).Children(fn)
	})
}

// main 构建主区：在定时任务视图与当前会话间切换，最近查看的少量会话视图保持挂载并隐藏非当前项。
func (a *App) main(navShown *ui.Animated) {
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(a.showTasksSig, func() {
			a.tasksView(navShown)
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).
			Hidden(a.showTasksSig).Children(func() {
			ui.For(a.mountedChatsSig, func(ch *chat) string { return ch.key }, func(ch *chat) {
				a.chatMain(ch, navShown)
			})
		})
	})
}

func (a *App) chatMain(ch *chat, navShown *ui.Animated) {
	c := ui.Current()
	shown := ui.AnimateTo(func() float32 {
		if ch.inspectorOpenSig.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 150 * time.Millisecond})
	expanded := ui.AnimateTo(func() float32 {
		if ch.inspectorOpenSig.Get() && ch.inspectorExpandedSig.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 180 * time.Millisecond})

	root := ui.Box().Key("main-"+ch.key).Ref(&ch.mainBox).
		Hidden(func() bool { return a.currentSig.Get() != ch }).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
		s.When(func() bool { v := shown.Get(); return v > 0 && v < 1 }, s.Overflow(s.ClipX)),
	)
	mainW := func() float32 {
		if w := ch.mainBox.Size().Get().Width; w > 0 {
			return w
		}
		return max(c.Size().Get().Width-a.nav.widthSig.Get()*navShown.Get(), sideMin)
	}
	sideW := func() float32 {
		return clampSideSlot(a.sideWidthSig.Get(), mainW())
	}
	root.Children(func() {
		// 底层对话区仅扣除停靠态检查器宽度；扩展或还原期间保持挂载不重排。
		ui.Row().Key("chat-layer").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
		).Hidden(func() bool { return expanded.Get() >= 1 }).Children(func() {
			ui.Column().Key("chat").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				a.conversation(ch, navShown)
			})
			ui.Box().Style(
				s.Width(func() float32 { return sideW() * shown.Get() }),
				s.NoShrink(true),
			)
		})
		ui.Show(func() bool { return shown.Get() > 0 }, func() {
			a.inspectorLayer(ch, navShown, mainW, sideW, shown, expanded)
		})
	})
}

// conversation 构建当前会话：新会话居中欢迎，其余为标题栏、消息列表与底部输入区。
func (a *App) conversation(ch *chat, navShown *ui.Animated) {
	runTarget := func() float32 {
		r := ch.runSig.Get()
		ch.blocksSig.Get()
		if r.Running && r.Kind != protocol.RunCompaction && !ch.isCompacting() {
			return 1
		}
		return 0
	}
	runAlpha := ui.AnimateTo(runTarget, actionFadeIn)
	showRun := ui.NewMemo(func() bool {
		return runTarget() > 0 || runAlpha.Get() > 0
	})
	isWelcome := ui.NewMemo(func() bool {
		ch.stateRev.Get()
		return len(ch.blocksSig.Get()) == 0 && !ch.loading && !ch.runSig.Get().Running && !showRun.Get()
	})

	ui.Column().Key(ch.key).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		ui.Show(isWelcome, func() {
			a.titleBar(ch, navShown, false)
			a.welcome(ch)
		}, func() {
			a.titleBar(ch, navShown, true)
			ui.Box().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				a.messages(ch, showRun, runAlpha)
			})
			column(0, func() { a.composer(ch) })
			ui.Column().Style(s.Height(space3))
		})
	})
}

func (a *App) welcome(ch *chat) {
	ui.Column().Style(s.Grow(1), s.Justify(s.Center)).Children(func() {
		column(0, func() {
			ui.Text("今天想做点什么？").Style(
				s.FontSize(titleSize), s.TextAlign(s.Center),
				s.Padding(0, 0, space6+space1, 0),
			)
			a.composer(ch)
		})
	})
}

var runStatusRow = &chatBlock{id: 0}

// messages 构建消息列表，跟随末尾直到用户上滚。
func (a *App) messages(ch *chat, showRun *ui.Memo[bool], runAlpha *ui.Animated) {
	attachedRun := ui.NewMemo(func() bool {
		if !showRun.Get() {
			return false
		}
		blocks := ch.blocksSig.Get()
		return len(blocks) > 0 && blocks[len(blocks)-1].kind == blockReplyActions
	})
	rows := ui.NewMemoFunc(func() []*chatBlock {
		blocks := ch.blocksSig.Get()
		if !showRun.Get() {
			return blocks
		}
		if attachedRun.Get() {
			out := make([]*chatBlock, len(blocks))
			copy(out, blocks[:len(blocks)-1])
			out[len(blocks)-1] = runStatusRow
			return out
		}
		out := make([]*chatBlock, len(blocks)+1)
		copy(out, blocks)
		out[len(blocks)] = runStatusRow
		return out
	}, nil)

	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.ClipY),
	).OnScroll(ch.handleMessageScroll).Children(func() {
		ui.Show(func() bool {
			ch.stateRev.Get()
			return ch.loading
		}, func() {
			panelLoadingSpinner("正在载入会话", loading.Gather)
		})
		ui.Show(func() bool {
			ch.stateRev.Get()
			return !ch.loading
		}, func() {
			ui.Show(func() bool {
				ch.stateRev.Get()
				return ch.paging
			}, func() {
				ui.Row().Style(s.Justify(s.Center), s.Padding(space2, 0)).Children(func() {
					ui.Text("正在加载更早记录…").Style(
						s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
					)
				})
			})
			if ch.listScroll == nil {
				ch.listScroll = ui.NewScrollState()
			}
			list := ui.List(rows, func(cb *chatBlock) int { return cb.id },
				func(cb *chatBlock, r ui.ListRow) {
					a.messageRow(ch, cb, r, rows, attachedRun, runAlpha)
				}).FollowEnd().FollowAnimation(ui.Smooth).Style(s.Grow(1))
			ch.listEl = list
			list.TrackScroll(ch.listScroll)
			list.ScrollbarInsets(s.Pad(edgeHeight, 0, edgeHeight, 0))
			ui.Watch(func() [4]int {
				ch.stateRev.Get()
				_ = ch.listScroll.Y()
				first, last := list.Visible()
				return [4]int{first, last, int(ch.seekSeq), len(ch.blocksSig.Get())}
			}, func(_, _ [4]int) {
				ch.seek(ch.blocksSig.Peek())
				a.loadOlder(ch)
			})
			edges()
			ui.Show(func() bool {
				return len(rows.Get()) > 0 && !list.AtEnd()
			}, func() {
				a.jumpToLatest(ch, list)
			})
			a.outlineRail(ch)
		})
	})
}

func (a *App) messageRow(
	ch *chat, cb *chatBlock, r ui.ListRow,
	rows *ui.Memo[[]*chatBlock], attachedRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
	marginAttr := s.Margin(func() s.Edges {
		i := r.Index()
		n := len(rows.Get())
		var top, bottom float32
		if i == 0 {
			top = edgePad
		}
		if i == n-1 {
			bottom = edgePad
		}
		return s.Pad(top, 0, bottom, 0)
	})
	if cb == runStatusRow {
		ui.Row().Style(
			s.Justify(s.Center), marginAttr,
			s.Padding(func() s.Edges {
				padTop := float32(space1 + 1)
				if attachedRun.Get() {
					padTop = 0
				}
				return s.Pad(padTop, gutter, space1+1, gutter)
			}),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(contentWidth)).Children(func() {
				a.runStatus(ch, runAlpha)
			})
		})
		return
	}
	// 垂直间距放在挂载悬停监听的内容列上，避免同一回复相邻段落间的空隙导致底栏闪烁。
	var colPad s.Attr
	switch cb.kind {
	case blockReplyPart:
		colPad = s.Padding(func() s.Edges {
			padTop := float32(space1 + 1)
			if i := r.Index(); i > 0 {
				if all := rows.Get(); i < len(all) && all[i-1].reply == cb.reply {
					padTop = space2 + 2
				}
			}
			return s.Pad(padTop, 0, 0, 0)
		})
	case blockReplyActions:
		colPad = s.Padding(0, 0, space1+1, 0)
	default:
		colPad = s.Padding(space1+1, 0)
	}
	ui.Row().Style(s.Justify(s.Center), marginAttr, s.Padding(0, gutter)).Children(func() {
		col := ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(contentWidth), colPad)
		if cb.reply != nil {
			bindReplyRow(col, cb.reply, cb.id)
		}
		col.Children(func() { a.blockView(ch, cb) })
	})
}

func bindReplyRow(col ui.Element, rg *replyGroup, rowID int) {
	c := ui.Current()
	col.OnHover(func(in bool) { rg.setHover(rowID, in) })
	ui.Watch(col.FocusWithin, func(in, _ bool) { rg.setFocus(rowID, in) })
	ui.OnCleanup(func() {
		if rg.dropRow(rowID) {
			c.Post(rg.syncActive)
		}
	})
}

func (ch *chat) handleMessageScroll(ev ui.ScrollEvent) bool {
	if ev.DY == 0 || ev.DX == 0 && ev.Mods&ui.Shift != 0 {
		return false
	}
	if ev.Momentum {
		return ch.ignoreScrollMomentum && ev.DY < 0
	}
	const wheelPause = 150 * time.Millisecond
	now := time.Now()
	lastWheelUp := ch.lastWheelUp
	ch.lastWheelUp = time.Time{}
	if !ev.Precise && ev.DY < 0 {
		ch.lastWheelUp = now
		if ch.ignoreScrollMomentum && now.Sub(lastWheelUp) < wheelPause {
			return true
		}
	}
	ch.ignoreScrollMomentum = false
	return false
}

func edges() {
	c := ui.Current()
	for _, bottom := range []bool{false, true} {
		angle := float32(180)
		posAttr := s.Top(0)
		if bottom {
			angle = 0
			posAttr = s.Bottom(0)
		}
		ui.Box().Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), posAttr, s.Height(edgeHeight),
			s.Dynamic(func() s.Attr {
				t := c.Theme()
				const steps = 8
				fade := make([]ui.GradientStop, steps+1)
				for i := range fade {
					u := float32(i) / steps
					fade[i] = ui.GradientStop{Color: t.Background.Alpha((1 - u) * (1 - u)), At: u}
				}
				return ui.GradientFill(ui.LinearGradient{Angle: angle, Stops: fade})
			}),
		).PassThrough(true)
	}
}

func (a *App) jumpToLatest(ch *chat, list *ui.ListElement[*chatBlock, int]) {
	c := ui.Current()
	const gap = space2 + 2
	size := float32(controlHeightMD + space1)
	ui.Column().Key("jump-to-latest").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0),
		s.Height(size+gap), s.MaxHeight(s.Percent(100)), s.Align(s.Center),
	).Children(func() {
		ui.ButtonBase().Style(
			jumpLatestBtnStyle,
			s.Dynamic(func() s.Attr {
				t := c.Theme()
				base := t.Resolve(tokenSurfaceElevated)
				return s.Of(
					s.Background(base),
					s.Hover(s.Background(t.SurfaceHover.Over(base))),
					s.Pressed(s.Background(t.SurfacePressed.Over(base))),
				)
			}),
			s.Width(size), s.Height(size), s.MaxHeight(s.Percent(100)),
		).Label("回到最新").Tooltip("回到最新").OnClick(func() {
			ch.ignoreScrollMomentum = true
			list.ScrollToEnd()
		}).Children(func() {
			ui.Icon(arrowDownIcon).Style(s.FontSize(iconMD), s.TextColor(s.Palette.TextMuted))
		})
	})
}
