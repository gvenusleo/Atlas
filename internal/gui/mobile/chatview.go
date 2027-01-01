package mobile

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// workspaceView 渲染移动端主工作区：空白新建态居中欢迎（镜像桌面端「今天想做点什么？」），
// 进入会话后展示共享对话流与底部静默输入卡。
func (a *App) workspaceView(ch *chatSession) {
	if ch == nil {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
			Children(func() {
				a.workspaceTopBar(nil, nil)
				kit.PanelLoadingSpinner("正在连接…", loading.Ring)
			})
		return
	}

	runTarget := func() float32 {
		r := ch.taskRunSig.Get()
		ch.stream.BlocksSig.Get()
		if r.Running && !ch.stream.IsCompacting() {
			return 1
		}
		return 0
	}
	runAlpha := ui.AnimateTo(runTarget, kit.ActionFadeIn)
	showRun := ui.NewMemo(func() bool {
		return runTarget() > 0 || runAlpha.Get() > 0
	})
	isWelcome := ui.NewMemo(func() bool {
		ch.rev.Get()
		ch.side.Rev.Get()
		ch.side.RunSig.Get()
		ch.side.Stream.BlocksSig.Get()
		return len(ch.stream.BlocksSig.Get()) == 0 && !ch.loading &&
			!ch.runSig.Get().Running && !ch.taskRunSig.Get().Running &&
			!showRun.Get() && !ch.side.HasContent()
	})

	ui.Column().Key(ch.key).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), mPageFadeAttr,
	).Children(func() {
		a.workspaceTopBar(ch, isWelcome)
		a.connStatusBannerSlot()
		ui.Show(isWelcome, func() {
			a.welcomeCenter()
		}, func() {
			a.chatMessagesArea(ch, showRun, runAlpha)
		})
		a.composerStack(ch)
	})
}

func (a *App) connStatusBannerSlot() {
	type bannerKey struct {
		state   connState
		err     string
		revoked bool
	}
	disconnected := func() bool {
		a.connRev.Get()
		return a.connState != connConnected && !a.silentReconnecting
	}
	key := func() bannerKey {
		a.connRev.Get()
		return bannerKey{
			state:   a.connState,
			err:     a.connErr,
			revoked: a.authRevoked,
		}
	}
	ui.Show(disconnected, func() {
		ui.Box().Style(
			s.Width(s.Fill), s.NoShrink(true), kit.CollapsiblePanelAttr,
		).Children(func() {
			ui.DynamicOn(key, func(bannerKey) {
				if a.connState != connConnected && !a.silentReconnecting {
					a.reconnectBanner()
				}
			})
		})
	})
}

func (a *App) workspaceTopBar(ch *chatSession, isWelcome *ui.Memo[bool]) {
	showChatChrome := func() bool {
		return ch != nil && (isWelcome == nil || !isWelcome.Get())
	}
	titleFn := func() string {
		if !showChatChrome() {
			return ""
		}
		ch.rev.Get()
		return cmp.Or(strings.TrimSpace(ch.title), "新会话")
	}
	showSessionMenu := func() bool {
		if !showChatChrome() {
			return false
		}
		a.connRev.Get()
		ch.rev.Get()
		ch.side.Rev.Get()
		ch.side.RunSig.Get()
		ch.side.Stream.BlocksSig.Get()
		hasSubagents := len(ch.subagentsSig.Get().Items) > 0
		return ch.id != "" &&
			(ch.saved || len(ch.stream.Items) > 0 || a.canOpenSideChat(ch) || hasSubagents)
	}
	showInspectorBtn := func() bool {
		a.connRev.Get()
		if ch == nil || a.connState != connConnected {
			return false
		}
		ch.rev.Get()
		return ch.cwd != ""
	}
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true),
		s.Background(s.Palette.Background),
	).Children(func() {
		a.workspaceDrawerButton()
		a.workspaceTopBarTitle(ch, showChatChrome, showSessionMenu, titleFn)
		a.workspaceInspectorButton(ch, showInspectorBtn)
	})
}

func (a *App) workspaceTopBarTitle(
	ch *chatSession,
	showChatChrome, showSessionMenu func() bool,
	titleFn func() string,
) {
	ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Show(showChatChrome, func() {
			ui.Show(showSessionMenu, func() {
				ui.ButtonBase().Key("m-session-menu").Label("会话操作").
					OnClick(func() { a.openCurrentSessionMenu(ch) }).
					Style(mTitleMenuButtonStyle).Children(func() {
					ui.Text(titleFn).Style(
						s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
						s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
					)
					ui.Icon(kit.ChevronDownIcon).Style(
						s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
						s.NoShrink(true),
					)
				})
			}, func() {
				ui.Text(titleFn).Style(
					s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
					s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
				)
			})
		})
	})
}

func (a *App) workspaceInspectorButton(ch *chatSession, show func() bool) {
	// 右侧保留与左侧抽屉等宽的 44×44 槽位，使居中标题在无工作区入口时也保持几何对称。
	ui.Box().Style(
		s.Width(mTouchTarget), s.Height(mTouchTarget), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Show(show, func() {
			ui.ButtonBase().Key("m-open-inspector").Label("工作区").
				OnClick(func() { a.openInspectorDefault(ch) }).
				OnLongPress(func() { a.openInspectorQuickMenu(ch) }).
				Style(mIconButtonStyle).Children(func() {
				ui.Icon(kit.InspectorIcon).Style(
					s.FontSize(mIconMD), s.TextColor(s.Palette.Text),
				)
			})
		})
	})
}

func (a *App) workspaceDrawerButton() {
	// 左侧抽屉入口（44×44dp 触控热区）
	ui.ButtonBase().OnClick(func() { a.drawerOpen.Set(true) }).
		Label("会话列表").
		Style(mIconButtonStyle).Children(func() {
		ui.Icon(kit.SidebarIcon).Style(
			s.FontSize(mIconMD), s.TextColor(s.Palette.Text),
		)
		ui.Show(func() bool {
			a.connRev.Get()
			return a.connState != connConnected && !a.silentReconnecting
		}, func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(kit.Space2), s.Right(kit.Space2),
				s.Width(kit.StatusDotSize), s.Height(kit.StatusDotSize),
				s.Radius(kit.StatusDotSize/2),
				s.Background(func() s.Color {
					a.connRev.Get()
					if a.connState == connError {
						return s.Palette.Danger
					}
					return s.Palette.Warning
				}),
			)
		})
	})
}

func (a *App) welcomeCenter() {
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center),
		s.Padding(0, kit.Space5, kit.Space6, kit.Space5), mPageFadeAttr,
	).Children(func() {
		ui.Text("今天想做点什么？").Style(
			s.FontSize(mTitleSize), s.TextAlign(s.Center),
		)
	})
}

func (a *App) chatMessagesArea(
	ch *chatSession, showRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
	c := ui.Current()
	loadingNow := func() bool {
		ch.rev.Get()
		return ch.loading
	}
	showSpinner := delayedFlag(c, loadingNow, mLoadingDelay)
	showOlderErr := ui.NewMemo(func() bool {
		ch.rev.Get()
		return !ch.paging && ch.pagingErr != ""
	})
	attachedRun := ui.NewMemo(func() bool {
		if !showRun.Get() {
			return false
		}
		blocks := ch.stream.BlocksSig.Get()
		return len(blocks) > 0 && blocks[len(blocks)-1].Kind == kit.BlockReplyActions
	})
	rows := buildChatRowsMemo(ch, showOlderErr, showRun, attachedRun)

	ui.Box().Style(
		s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.ClipY),
	).Children(func() {
		ui.Show(showSpinner, func() {
			ui.Box().Style(
				s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr,
			).Children(func() {
				kit.PanelLoadingSpinner("正在载入会话", loading.Gather)
			})
		})
		ui.Show(func() bool { return !loadingNow() }, func() {
			ui.Box().Style(
				s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr,
			).Children(func() {
				a.chatMessagesList(ch, rows, attachedRun, runAlpha)
			})
		})
	})
}

func buildChatRowsMemo(
	ch *chatSession, showOlderErr, showRun, attachedRun *ui.Memo[bool],
) *ui.Memo[[]*kit.ChatBlock] {
	return ui.NewMemoFunc(func() []*kit.ChatBlock {
		blocks := ch.stream.BlocksSig.Get()
		hasOlder := showOlderErr.Get()
		hasRun := showRun.Get()
		if !hasOlder && !hasRun {
			return blocks
		}
		n := len(blocks)
		if hasOlder {
			n++
		}
		if hasRun && !attachedRun.Get() {
			n++
		}
		out := make([]*kit.ChatBlock, 0, n)
		if hasOlder {
			out = append(out, kit.OlderStatusRow)
		}
		if hasRun && attachedRun.Get() {
			out = append(out, blocks[:len(blocks)-1]...)
			out = append(out, kit.RunStatusRow)
			return out
		}
		out = append(out, blocks...)
		if hasRun {
			out = append(out, kit.RunStatusRow)
		}
		return out
	}, nil)
}

func (a *App) chatMessagesList(
	ch *chatSession,
	rows *ui.Memo[[]*kit.ChatBlock],
	attachedRun *ui.Memo[bool],
	runAlpha *ui.Animated,
) {
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		list := ui.List(rows, func(cb *kit.ChatBlock) int { return cb.ID },
			func(cb *kit.ChatBlock, r ui.ListRow) {
				a.chatMessageRow(ch, cb, r, rows, attachedRun, runAlpha)
			}).FollowEnd().FollowAnimation(ui.Smooth)
		list.KeyboardDismiss().Style(s.Width(s.Fill), s.Height(s.Fill))
		ch.listEl = list
		ui.OnCleanup(func() {
			if ch.listEl == list {
				ch.listEl = nil
			}
		})
		list.TrackScroll(ch.listScroll)
		ui.Watch(func() [3]int {
			ch.rev.Get()
			_ = ch.listScroll.Y()
			first, last := list.Visible()
			return [3]int{first, last, len(ch.stream.BlocksSig.Get())}
		}, func(_, _ [3]int) {
			a.maybeLoadOlder(ch)
		})
		kit.ListFadeEdges(mListFadeH)
		ui.Show(func() bool {
			ch.rev.Get()
			return ch.paging
		}, func() {
			kit.PagingToastCapsule("正在加载更早记录…", mCaptionSize)
		})
		ui.Show(func() bool {
			return len(rows.Get()) > 0 && !list.AtEnd()
		}, func() {
			kit.JumpToLatestButton(mJumpBtnSize, kit.Space2, func() {
				list.ScrollToEnd()
			})
		})
	})
}

func (a *App) chatMessageRow(
	ch *chatSession, cb *kit.ChatBlock, r ui.ListRow,
	rows *ui.Memo[[]*kit.ChatBlock], attachedRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
	if cb == kit.OlderStatusRow {
		kit.OlderStatusView(
			func() bool {
				ch.rev.Get()
				return ch.paging
			},
			func() string {
				ch.rev.Get()
				return ch.pagingErr
			},
			func() { a.loadOlderHistory(ch) },
			mCaptionSize,
		)
		return
	}
	marginAttr := s.Margin(func() s.Edges {
		i := r.Index()
		n := len(rows.Get())
		var top, bottom float32
		if i == 0 {
			top = kit.Space3
		}
		if i == n-1 {
			bottom = kit.Space3
		}
		return s.Pad(top, 0, bottom, 0)
	})
	if cb == kit.RunStatusRow {
		ui.Column().Style(
			s.Width(s.Fill), marginAttr,
			s.Padding(func() s.Edges {
				padTop := float32(kit.Space1)
				if attachedRun.Get() {
					padTop = 0
				}
				return s.Pad(padTop, kit.Space4, kit.Space1, kit.Space4)
			}),
		).Children(func() {
			kit.RunStatusView(ch.taskRunSig, &ch.lastRunText, func() bool {
				return a.currentSig.Get() == ch && (a.router == nil || a.router.Path() == "/")
			}, runAlpha)
		})
		return
	}
	colPad := chatRowPadding(cb, r, rows)
	ui.Column().Style(s.Width(s.Fill), marginAttr, colPad).Children(func() {
		kit.RenderBlock(cb, a.streamViewOptions(ch))
	})
}

func chatRowPadding(
	cb *kit.ChatBlock, r ui.ListRow, rows *ui.Memo[[]*kit.ChatBlock],
) s.Attr {
	switch cb.Kind {
	case kit.BlockReplyPart:
		return s.Padding(func() s.Edges {
			padTop := float32(kit.Space1)
			if i := r.Index(); i > 0 {
				if all := rows.Get(); i < len(all) && all[i-1].Reply == cb.Reply {
					padTop = kit.Space2
				}
			}
			return s.Pad(padTop, kit.Space4, 0, kit.Space4)
		})
	case kit.BlockReplyActions:
		return s.Padding(0, kit.Space4, kit.Space1, kit.Space4)
	default:
		return s.Padding(kit.Space1, kit.Space4)
	}
}

func (a *App) composerStack(ch *chatSession) {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3, kit.Space2, kit.Space3),
		s.NoShrink(true),
	).Children(func() {
		a.composerInner(ch)
	})
}

func (a *App) composerInner(ch *chatSession) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		ui.Column().Key("m-composer-stack").Style(s.Width(s.Fill)).Children(func() {
			a.contextBanners(ch)
			a.chatPlanCard(ch)
			a.subagentBar(ch)
			a.sideChatBar(ch)
			a.queuedPromptsStrip(ch)
			a.composerCard(ch)
		})
		a.composerStatusRow(ch)
	})
}

type mobileBannerKind uint8

const (
	mBannerNone mobileBannerKind = iota
	mBannerAuth
	mBannerDisconnected
	mBannerInvalidated
	mBannerError
	mBannerRetry
)

func (a *App) contextBanners(ch *chatSession) {
	kindFn := func() mobileBannerKind {
		ch.rev.Get()
		switch {
		case ch.agentID != "" && ch.auth != nil:
			return mBannerAuth
		case ch.agentID != "" && (ch.reconnecting ||
			ch.agentStatus == protocol.AgentDisconnected || ch.agentStatus == protocol.AgentError):
			return mBannerDisconnected
		case ch.invalidated:
			return mBannerInvalidated
		case ch.err != "":
			return mBannerError
		case ch.retryNote != "":
			return mBannerRetry
		default:
			return mBannerNone
		}
	}
	kindMemo := ui.NewMemo(kindFn)
	ui.Show(func() bool { return kindMemo.Get() != mBannerNone }, func() {
		ui.Box().Style(
			s.Width(s.Fill), s.NoShrink(true), kit.CollapsiblePanelAttr,
		).Children(func() {
			ui.DynamicOn(kindMemo.Get, func(k mobileBannerKind) {
				switch k {
				case mBannerAuth:
					ui.Dynamic(func() {
						ch.rev.Get()
						if ch.auth != nil {
							a.mobileAuthBanner(ch)
						}
					})
				case mBannerDisconnected:
					ui.Dynamic(func() {
						ch.rev.Get()
						a.mobileAgentDisconnectedBanner(ch)
					})
				case mBannerInvalidated:
					a.mobileInvalidatedBanner(ch)
				case mBannerError:
					a.mobileErrorBanner(ch)
				case mBannerRetry:
					a.mobileRetryBanner(ch)
				}
			})
		})
	})
}

func (a *App) mobileInvalidatedBanner(ch *chatSession) {
	ui.Row().Key("m-invalidated-banner").Style(
		kit.BannerStyle(s.Palette.Warning, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		ui.Text("会话已被其他端修改并失效").Style(s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize))
		mCompactButton(kit.BtnSecondary, kit.RotateCCWIcon, "重新加载", func() bool {
			ch.rev.Get()
			return ch.loading
		}, func() { a.openSavedChat(ch) }).Style(s.NoShrink(true))
	})
}

func (a *App) mobileErrorBanner(ch *chatSession) {
	ui.Row().Key("m-error-banner").Style(
		kit.BannerStyle(s.Palette.Danger, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		ui.Text(func() string {
			ch.rev.Get()
			return ch.err
		}).Selectable().Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
		)
		ui.Show(func() bool {
			ch.rev.Get()
			return ch.canRetryRun()
		}, func() {
			mCompactButton(kit.BtnGhost, kit.RotateCCWIcon, "重试", func() bool {
				ch.rev.Get()
				a.connRev.Get()
				return !a.canSendChat(ch)
			}, func() { a.retryFailedRun(ch) }).Style(s.NoShrink(true))
		})
		ui.ButtonBase().Label("关闭错误").OnClick(func() {
			ch.err = ""
			bump(ch.rev)
		}).Style(
			mCompactIconBtnStyle,
			s.Hover(s.Background(kit.TokenFillDangerSubtle)),
			s.Pressed(s.Background(kit.TokenFillDangerHover)),
		).Children(func() {
			ui.Icon(kit.CloseIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.Danger),
			)
		})
	})
}

func (a *App) mobileRetryBanner(ch *chatSession) {
	ui.Row().Key("m-retry-banner").Style(
		kit.BannerStyle(s.Palette.Warning, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		loading.Ring(loading.Options{
			Size: kit.IconSM, Color: s.Palette.Warning,
		}).Style(s.NoShrink(true))
		ui.Text(func() string {
			ch.rev.Get()
			return ch.retryNote
		}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize))
	})
}

func (a *App) mobileAuthBanner(ch *chatSession) {
	msg := cmp.Or(ch.auth.Message, "该外部 Agent 需要完成登录后才能继续")
	busy := ch.authenticating || ch.reconnecting
	ui.Column().Key("m-auth-banner").Style(
		kit.BannerStyle(s.Palette.Warning, kit.Space2), s.Gap(kit.Space2),
	).Children(func() {
		ui.Text(msg).Selectable().Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.Text))
		if ch.authErr != "" {
			ui.Text(ch.authErr).Selectable().Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
			)
		}
		hasTerminalOnly := true
		ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
			for _, m := range ch.auth.Methods {
				if m.Kind == protocol.AuthMethodTerminal {
					continue
				}
				hasTerminalOnly = false
				methodID := m.ID
				mCompactButton(kit.BtnSecondary, nil, cmp.Or(m.Name, "登录鉴权"), busy, func() {
					a.authenticateAgent(ch, methodID)
				})
			}
			mCompactButton(kit.BtnGhost, kit.RotateCCWIcon, "重试", busy, func() {
				a.reconnectAgent(ch)
			})
		})
		if hasTerminalOnly && len(ch.auth.Methods) > 0 {
			ui.Text("请在桌面端完成终端登录后点击「重试」").Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
			)
		}
	})
}

func (a *App) mobileAgentDisconnectedBanner(ch *chatSession) {
	msg := cmp.Or(ch.agentError, "外部 Agent 进程已断开连接")
	if ch.reconnecting {
		msg = "正在重新连接外部 Agent…"
	}
	ui.Column().Key("m-agent-disconnect-banner").Style(
		kit.BannerStyle(s.Palette.Danger, kit.Space2), s.Gap(kit.Space2),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
			ui.Text(msg).Selectable().Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize),
				s.TextColor(s.Palette.Danger),
			)
			if ch.agentStderr != "" {
				logLabel := "查看日志"
				if ch.agentStderrOpen {
					logLabel = "收起日志"
				}
				mCompactButton(kit.BtnGhost, nil, logLabel, false, func() {
					ch.agentStderrOpen = !ch.agentStderrOpen
					bump(ch.rev)
				}).Style(s.NoShrink(true))
			}
			mCompactButton(kit.BtnSecondary, kit.RotateCCWIcon, "重新连接", ch.reconnecting, func() {
				a.reconnectAgent(ch)
			}).Style(s.NoShrink(true))
		})
		if ch.agentStderrOpen && ch.agentStderr != "" {
			ui.ScrollView().Style(s.MaxHeight(mPreviewMinEdge)).Children(func() {
				ui.Text(ch.agentStderr).Selectable().Style(
					s.Font(mCodeFontFamily), s.FontSize(mCodeSize),
					s.TextColor(s.Palette.TextMuted),
				)
			})
		}
		if ch.authErr != "" {
			ui.Text(ch.authErr).Selectable().Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
			)
		}
	})
}

func (a *App) chatPlanCard(ch *chatSession) {
	kit.PlanPanelTouch(func() []protocol.PlanState {
		ch.rev.Get()
		return ch.plans
	}, ch.planOpen, func(md string) {
		ui.DynamicOn(func() string { return a.themeCfg.Get().Palette }, func(palette string) {
			markdown.View(md, a.makeMarkdownOptions(&a.mdNote, palette, ch, ch.cwd, nil, nil))
		})
	})
}

func (a *App) queuedPromptsStrip(ch *chatSession) {
	ui.Show(func() bool {
		ch.rev.Get()
		return (len(ch.queue.Items) > 0 && !ch.invalidated) || len(ch.failedDrafts) > 0
	}, func() {
		ui.Column().Key("m-prompt-queue").
			Style(kit.QueuePanelStyle(kit.Space3, kit.Space2)).Children(func() {
			ui.Show(func() bool {
				ch.rev.Get()
				return ch.queue.Paused && !ch.invalidated && len(ch.queue.Items) > 0
			}, func() {
				reason := func() string {
					ch.rev.Get()
					return cmp.Or(ch.queue.Error, "队列已暂停")
				}
				resumeDisabled := func() bool {
					ch.rev.Get()
					return ch.runSig.Get().Running || ch.resuming
				}
				ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
					ui.Text(reason).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize),
						s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
					mCompactButton(kit.BtnSecondary, nil, "继续发送", resumeDisabled, func() {
						a.resumePromptQueue(ch)
					}).Style(s.NoShrink(true))
				})
			})
			ui.ScrollView().Style(s.MaxHeight(mQueueMaxH)).Children(func() {
				ui.Column().Style(s.Gap(kit.Space1)).Children(func() {
					ui.Dynamic(func() {
						ch.rev.Get()
						if !ch.invalidated {
							var group protocol.PromptDelivery
							for _, q := range ch.queue.Items {
								if q.Delivery != group {
									group = q.Delivery
									ui.Text(kit.QueueGroupLabel(group)).Style(
										s.Padding(kit.Space1, kit.Space2),
										s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
									)
								}
								a.queuedPromptRow(ch, q)
							}
						}
						a.failedDraftRows(ch)
					})
				})
			})
		})
	})
}

func (a *App) queuedPromptRow(ch *chatSession, q protocol.QueuedPrompt) {
	editing := ch.queueEditing != nil && ch.queueEditing.item.ID == q.ID
	rowStyle := s.Of(
		s.MinHeight(mCompactBtnH), s.Align(s.Center), s.Gap(kit.Space1),
		s.Padding(kit.Space1, kit.Space2),
		s.Radius(kit.RadiusSM), s.Background(kit.TokenFillSubtle),
	)
	if editing {
		rowStyle = s.Of(rowStyle, kit.SelectedFillStyle)
	}
	ui.Row().Key(q.ID).Style(rowStyle).Children(func() {
		ui.Text(cmp.Or(kit.PromptPreviewText(q.Prompt), "待发消息")).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mUISize), s.SingleLine(true),
		)
		switch {
		case q.Sending:
			ui.Text("发送中").Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			return
		case editing:
			ui.Text("编辑中").Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			return
		}
		ui.ButtonBase().Disabled(func() bool {
			ch.rev.Get()
			ch.attachRev.Get()
			return !ch.canEditQueue()
		}).
			OnClick(func() { a.editQueuedPrompt(ch, q.ID) }).
			Label("编辑待发消息").
			Style(mCompactIconBtnStyle, s.Disabled(s.Opacity(kit.DisabledAlpha))).Children(func() {
			ui.Icon(kit.PencilIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.ButtonBase().OnClick(func() { a.deleteQueuedPrompt(ch, q) }).
			Label("移除待发消息").
			Style(mCompactIconBtnStyle).Children(func() {
			ui.Icon(kit.TrashIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
			)
		})
	})
}

func (a *App) queueEditActions(ch *chatSession) {
	ui.Show(func() bool {
		ch.rev.Get()
		return ch.queueEditing != nil
	}, func() {
		problem := func() string {
			ch.rev.Get()
			return ch.queueEditProblem()
		}
		status := func() string {
			return cmp.Or(problem(), "编辑待发消息")
		}
		canSave := func() bool {
			ch.rev.Get()
			ch.attachRev.Get()
			ch.inputSig.Get()
			return !ch.imageBusy() && ch.hasDraft()
		}
		cancelDisabled := func() bool {
			ch.rev.Get()
			ch.attachRev.Get()
			return ch.queueEditing == nil || ch.queueEditing.saving ||
				ch.imageBusy() || ch.loading
		}
		ui.Row().Key("m-queue-edit-actions").Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space1),
			s.Padding(kit.Space2, kit.Space2, 0, kit.Space3),
		).Children(func() {
			ui.Text(status).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize),
				s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
			mCompactButton(kit.BtnGhost, nil, "取消编辑", cancelDisabled, func() {
				a.cancelQueueEdit(ch)
			}).Style(s.NoShrink(true))
			ui.Show(func() bool { return problem() != "" }, func() {
				mCompactButton(kit.BtnSecondary, nil, "保留为草稿", func() bool {
					return !canSave()
				}, func() {
					a.keepQueueEdit(ch)
				}).Style(s.NoShrink(true))
			}, func() {
				label := func() string {
					ch.rev.Get()
					if ch.queueEditSaving() {
						return "保存中"
					}
					return "保存"
				}
				saveDisabled := func() bool {
					ch.rev.Get()
					a.connRev.Get()
					return a.client == nil || ch.loading || !ch.ready || ch.id == "" ||
						ch.queueEditSaving() || !canSave()
				}
				mCompactButton(kit.BtnPrimary, nil, label, saveDisabled, func() {
					a.saveQueueEdit(ch)
				}).Style(s.NoShrink(true))
			})
		})
	})
}

func (a *App) failedDraftRows(ch *chatSession) {
	if len(ch.failedDrafts) == 0 {
		return
	}
	ui.Text("未发送的草稿").Style(
		s.Padding(kit.Space1, kit.Space2),
		s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
	)
	for _, f := range ch.failedDrafts {
		a.failedDraftRow(ch, f)
	}
}

func (a *App) failedDraftRow(ch *chatSession, f failedDraft) {
	preview := strings.TrimSpace(f.text)
	if preview != "" {
		preview, _, _ = strings.Cut(preview, "\n")
	}
	if n := len(f.attachments); n > 0 {
		if preview != "" {
			preview += " · "
		}
		preview += fmt.Sprintf("%d 张图片", n)
	}
	hasDraft := func() bool {
		ch.attachRev.Get()
		return strings.TrimSpace(ch.inputSig.Get()) != "" || len(ch.attachments) > 0
	}
	ui.Row().Key(f.id).Style(
		s.MinHeight(mCompactBtnH), s.Align(s.Center), s.Gap(kit.Space1),
		s.Padding(kit.Space1, kit.Space2),
		s.Radius(kit.RadiusSM), s.Background(kit.TokenFillSubtle),
	).Children(func() {
		ui.Text(cmp.Or(preview, "未发送的草稿")).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize), s.SingleLine(true),
		)
		if f.text != "" {
			ui.ButtonBase().Label("复制文字").OnClick(func() { a.copyText(f.text) }).
				Style(mCompactIconBtnStyle).Children(func() {
				ui.Icon(kit.CopyIcon).Style(
					s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
				)
			})
		}
		disabled := func() bool {
			ch.rev.Get()
			ch.attachRev.Get()
			return ch.queueEditing != nil || ch.imageBusy()
		}
		ui.Show(hasDraft, func() {
			mCompactButton(kit.BtnGhost, nil, "追加到输入框", disabled, func() {
				a.restoreFailedDraft(ch, f, true)
			}).Style(s.NoShrink(true))
		}, func() {
			mCompactButton(kit.BtnGhost, nil, "替换到输入框", disabled, func() {
				a.restoreFailedDraft(ch, f, false)
			}).Style(s.NoShrink(true))
		})
		ui.ButtonBase().Label("移除草稿").OnClick(func() { a.removeFailedDraft(ch, f) }).
			Style(mCompactIconBtnStyle).Children(func() {
			ui.Icon(kit.TrashIcon).Style(s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// composerCard 复用桌面端静默圆角输入卡（RadiusLG），按移动端触控尺寸放大按钮与字号。
func (a *App) composerCard(ch *chatSession) {
	canImg := func() bool {
		ch.rev.Get()
		return ch.acceptsImages() && !ch.queueEditSaving() && !ch.loading
	}
	lockedFn := func() bool {
		ch.rev.Get()
		return ch.queueEditSaving() || ch.loading
	}
	editingFn := func() bool {
		ch.rev.Get()
		return ch.queueEditing != nil
	}
	ui.Column().Style(s.Width(s.Fill), kit.ComposerCardStyle).Children(func() {
		a.queueEditActions(ch)
		a.composerAttachments(ch)
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2),
			s.Padding(kit.Space2, kit.Space2),
		).Children(func() {
			ui.ButtonBase().Disabled(lockedFn).OnClick(func() {
				if ch.acceptsImages() {
					a.pickImages(ch)
				} else {
					a.showToast(ch.noImagesHint())
				}
			}).Label("添加图片").Style(
				mComposerImageBtnStyle,
				s.Dynamic(func() s.Attr {
					if !canImg() {
						return s.Opacity(kit.DisabledAlpha)
					}
					return mComposerImageEnabledStyle
				}),
			).Children(func() {
				ui.Icon(kit.PlusIcon).Style(
					s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted),
				)
			})
			// 草稿与待发编辑使用独立的 TextArea 实例，隔离两者的撤销栈。
			ui.DynamicOn(editingFn, func(isEdit bool) {
				a.composerTextArea(ch, isEdit, lockedFn)
			})
			a.composerSendOrStop(ch)
		})
	})
}

func (a *App) composerTextArea(ch *chatSession, isEdit bool, lockedFn func() bool) {
	placeholder := func() string {
		ch.rev.Get()
		if ch.queueEditing != nil {
			return "编辑待发消息"
		}
		if ch.runSig.Get().Running {
			return "输入要排队发送的消息…"
		}
		return "输入消息…"
	}
	key := "m-input-" + ch.key
	if isEdit {
		key = "m-queue-edit-" + ch.key
	}
	input := ui.TextAreaBase(ch.inputSig).
		Placeholder(placeholder).
		Lines(1, 6).
		ReadOnly(lockedFn)
	input.Key(key).
		Disabled(func() bool {
			ch.rev.Get()
			return ch.loading
		}).
		FocusRing(false).
		Scrollbars(false).
		Style(
			s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
			s.Padding(kit.Space1, 0), s.FontSize(mBodySize),
		)
	ch.composerEl = input
	ui.OnCleanup(func() {
		if ch.composerEl == input {
			ch.composerEl = nil
		}
	})
}

func (a *App) composerSendOrStop(ch *chatSession) {
	hasContent := func() bool {
		ch.attachRev.Get()
		return strings.TrimSpace(ch.inputSig.Get()) != "" || len(ch.attachments) > 0
	}
	hasRunningSub := func() bool {
		return kit.RunningSubagents(ch.subagentsSig.Get()) > 0
	}
	showSend := func() bool {
		ch.rev.Get()
		if ch.queueEditing != nil {
			return false
		}
		active := ch.runSig.Get().Running || hasRunningSub()
		return !active || hasContent()
	}
	showStop := func() bool { return ch.runSig.Get().Running || hasRunningSub() }
	stopDisabled := func() bool {
		a.connRev.Get()
		return a.connState != connConnected || a.client == nil
	}
	stopLabel := func() string {
		if ch.runSig.Get().Running {
			return "停止当前轮"
		}
		return "停止子代理"
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
		ui.Show(showSend, func() {
			canSend := func() bool {
				ch.rev.Get()
				ch.side.Rev.Get()
				a.connRev.Get()
				return a.canSendChat(ch) && hasContent()
			}
			label := func() string {
				ch.rev.Get()
				if ch.runSig.Get().Running {
					if !ch.caps.NextTurnQueue && ch.caps.InTurnQueue {
						return "插入本轮"
					}
					return "下一轮发送"
				}
				return "发送"
			}
			ui.ButtonBase().Key("m-send-btn").Label(label).
				Disabled(func() bool { return !canSend() }).
				OnClick(func() { a.sendPrompt(ch) }).
				Style(s.Dynamic(func() s.Attr {
					if canSend() {
						return mComposerSendStyle
					}
					return mComposerSendDisabledStyle
				})).Children(func() {
				ui.Icon(kit.SendIcon).Style(s.FontSize(mIconMD), s.TextColor(func() s.Color {
					if canSend() {
						return s.Palette.AccentText
					}
					return s.Palette.TextMuted
				}))
			})
		})
		ui.Show(showStop, func() {
			ui.ButtonBase().Key("m-stop-btn").Label(stopLabel).
				Disabled(stopDisabled).
				OnClick(func() {
					if !stopDisabled() {
						a.stopMobilePrimaryOrSubagents(ch)
					}
				}).
				Style(mComposerStopStyle).Children(func() {
				ui.Icon(kit.StopIcon).Style(s.FontSize(mIconSM), s.TextColor(s.Palette.Danger))
			})
		})
	})
}

func (a *App) composerAttachments(ch *chatSession) {
	ui.Dynamic(func() {
		ch.attachRev.Get()
		if len(ch.attachments) == 0 && ch.preparingImgs == 0 {
			return
		}
		ui.Row().Style(
			s.Wrap(true), s.Gap(kit.Space2),
			s.Padding(kit.Space2, kit.Space2, 0, kit.Space2),
		).Children(func() {
			for i, att := range ch.attachments {
				ui.Box().Key(i).Style(
					s.Width(kit.ThumbSize), s.Height(kit.ThumbSize),
					s.Radius(kit.RadiusMD), s.Background(kit.TokenFillSubtle),
					s.Overflow(s.Clip),
				).Children(func() {
					if att.bmp != nil {
						ui.Image(att.bmp).Fit(ui.Cover).
							Style(s.Width(kit.ThumbSize), s.Height(kit.ThumbSize))
					}
					ui.ButtonBase().Disabled(func() bool {
						ch.rev.Get()
						return ch.queueEditSaving() || ch.loading
					}).OnClick(func() { a.removeAttachment(ch, i) }).
						Label("移除图片").
						Style(
							s.Position(s.Absolute), s.Top(kit.Space1), s.Right(kit.Space1),
							s.Width(kit.RemoveSize), s.Height(kit.RemoveSize), s.HitSlop(6),
							s.Radius(kit.RemoveSize/2), s.Background(kit.OnMediaOverlayBg()),
							s.Align(s.Center), s.Justify(s.Center),
						).Children(func() {
						ui.Icon(kit.CloseIcon).Style(
							s.FontSize(kit.IconXS), s.TextColor(kit.OnMediaOverlayFg()),
						)
					})
				})
			}
			for i := range ch.preparingImgs {
				ui.Box().Key("prep-"+fmt.Sprint(i)).Style(
					s.Width(kit.ThumbSize), s.Height(kit.ThumbSize),
					s.Radius(kit.RadiusMD), s.Background(kit.TokenFillSubtle),
					s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					loading.Ring(loading.Options{Size: kit.IconMD, Color: s.Palette.TextMuted})
				})
			}
		})
	})
}

// composerStatusRow 渲染输入区下方的横向可滚动环境条与右侧固定上下文圆环：
// 左侧以无滚动条的横向滚动容器依次承接工作目录、条件出现的 Agent 选择器与全部配置项，
// 完整展示不截断并在左右超出可视范围时复用文件标签页同款渐隐遮罩。
func (a *App) composerStatusRow(ch *chatSession) {
	scroll := ui.NewScrollState()
	ui.Row().Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space1), s.Padding(0, kit.Space1),
	).Children(func() {
		strip := ui.ScrollView().Key("m-status-strip").
			TrackScroll(scroll).Scrollbars(false).
			Style(
				s.Grow(1), s.MinWidth(0), s.Height(mPillHeight),
				s.Direction(s.Horizontal), s.Overflow(s.ScrollX),
				s.Align(s.Center), s.Gap(kit.Space1),
			)
		kit.BindHorizontalFadeMask(strip, scroll, mStatusFadeW)
		strip.Children(func() {
			a.composerFolderPill(ch)
			a.composerAgentPill(ch)
			a.composerConfigPills(ch)
		})
		a.contextUsageRingButton(ch)
	})
}

func (a *App) composerFolderPill(ch *chatSession) {
	type folderKey struct {
		fresh bool
		cwd   string
	}
	keyFn := func() folderKey {
		ch.rev.Get()
		ch.side.Rev.Get()
		ch.side.RunSig.Get()
		ch.side.Stream.BlocksSig.Get()
		a.sessionsRev.Get()
		return folderKey{fresh: ch.fresh(), cwd: ch.cwd}
	}
	ui.DynamicOn(keyFn, func(k folderKey) {
		cwdLabel := kit.DirShortName(k.cwd)
		if k.fresh {
			ui.ButtonBase().Label("工作目录").OnClick(a.openWorkspaceSheet).
				Style(mStatusPillStyle).Children(func() {
				ui.Icon(kit.FolderIcon).Style(
					s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				)
				ui.Text(cwdLabel).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoWrap(true),
				)
			})
			return
		}
		if k.cwd == "" {
			return
		}
		ui.ButtonBase().Label("复制目录路径").OnClick(func() { a.copyText(k.cwd) }).
			Style(mStatusPillStyle).Children(func() {
			ui.Icon(kit.FolderIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			ui.Text(cwdLabel).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoWrap(true),
			)
		})
	})
}

func (a *App) composerAgentPill(ch *chatSession) {
	type agentKey struct {
		show bool
		id   string
		name string
	}
	keyFn := func() agentKey {
		ch.rev.Get()
		ch.side.Rev.Get()
		ch.side.RunSig.Get()
		ch.side.Stream.BlocksSig.Get()
		a.sessionsRev.Get()
		if !ch.fresh() || !a.hasExternalAgents() {
			return agentKey{}
		}
		return agentKey{
			show: true,
			id:   ch.agentID,
			name: a.agentDisplayName(ch.agentID, ch.agentName),
		}
	}
	ui.DynamicOn(keyFn, func(k agentKey) {
		if !k.show {
			return
		}
		ui.ButtonBase().Label("选择 Agent").OnClick(a.openAgentPicker).
			Style(mStatusPillStyle).Children(func() {
			ui.Icon(kit.AgentIcon(k.id, k.name)).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			ui.Text(k.name).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoWrap(true),
			)
		})
	})
}

type composerConfigKey struct {
	mode     uint8 // 0=empty, 1=builtin, 2=connecting, 3=external
	model    string
	thinking string
	summary  string
	disabled bool
}

func (a *App) composerConfigPillKey(ch *chatSession) composerConfigKey {
	ch.rev.Get()
	disabled := ch.choosing || !ch.ready
	if ch.agentID == "" {
		if len(ch.options) == 0 {
			return composerConfigKey{}
		}
		model, thinking := kit.SplitSessionModelSummary(ch.options)
		return composerConfigKey{
			mode: 1, model: model, thinking: thinking, disabled: disabled,
		}
	}
	ordered := kit.OrderedConfigOptions(ch.options)
	if len(ordered) == 0 {
		a.connRev.Get()
		if ch.starting && a.client != nil && ch.err == "" && ch.auth == nil {
			return composerConfigKey{mode: 2}
		}
		return composerConfigKey{}
	}
	var b strings.Builder
	for i, opt := range ordered {
		if i > 0 {
			b.WriteByte('\x00')
		}
		fmt.Fprintf(&b, "%s:%s:%s:%s:%t",
			opt.ID, opt.Name, opt.Type, kit.CurrentOptionLabel(opt), opt.BoolValue)
	}
	return composerConfigKey{
		mode: 3, summary: b.String(), disabled: disabled,
	}
}

func (a *App) composerConfigPills(ch *chatSession) {
	ui.DynamicOn(func() composerConfigKey {
		return a.composerConfigPillKey(ch)
	}, func(k composerConfigKey) {
		switch k.mode {
		case 1:
			ui.ButtonBase().Label("模型配置").
				Disabled(k.disabled).
				OnClick(a.openModelPicker).
				Style(mStatusPillStyle).Children(func() {
				ui.Text(k.model).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoWrap(true),
				)
				if k.thinking != "" {
					ui.Text(k.thinking).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.NoWrap(true),
					)
				}
			})
		case 2:
			ui.Row().Style(
				s.Align(s.Center), s.Gap(kit.Space1), s.Padding(0, kit.Space2), s.NoShrink(true),
			).Children(func() {
				loading.Ring(loading.Options{Size: kit.IconXS, Color: s.Palette.TextMuted})
				ui.Text("连接中…").Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoWrap(true),
				)
			})
		case 3:
			for _, opt := range kit.OrderedConfigOptions(ch.options) {
				a.composerExternalConfigPill(ch, opt, k.disabled)
			}
		}
	})
}

func (a *App) composerExternalConfigPill(
	ch *chatSession, opt protocol.ConfigOption, disabled bool,
) {
	name := cmp.Or(opt.Name, opt.ID)
	if opt.Type == protocol.ConfigTypeBoolean {
		next := !opt.BoolValue
		st := mStatusPillStyle
		textColor := s.Palette.TextMuted
		if opt.BoolValue && !disabled {
			st = s.Of(st, kit.ActiveFillStyle)
			textColor = s.Palette.Accent
		}
		ui.ButtonBase().Key("m-cfg-bool-" + opt.ID).Label(name).Disabled(disabled).
			OnClick(func() { a.setConfigOption(ch, opt.ID, "", new(next)) }).
			Style(st).Children(func() {
			ui.Text(name).Style(
				s.FontSize(mCaptionSize), s.TextColor(textColor),
				s.SingleLine(true), s.NoWrap(true),
			)
		})
		return
	}
	id := opt.ID
	ui.ButtonBase().Key("m-cfg-sel-" + id).Label(name).Disabled(disabled).
		OnClick(func() { a.openConfigPicker(id) }).
		Style(mStatusPillStyle).Children(func() {
		ui.Text(kit.CurrentOptionLabel(opt)).Style(
			s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoWrap(true),
		)
	})
}

func (a *App) contextUsageRingButton(ch *chatSession) {
	show := func() bool {
		ch.rev.Get()
		a.sessionsRev.Get()
		return ch.usage.ContextWindow > 0 || a.supportsQuota(ch)
	}
	ui.Show(show, func() {
		label := func() string {
			ch.rev.Get()
			if ch.usage.ContextWindow > 0 {
				return fmt.Sprintf("上下文已用 %.0f%%", kit.UsageRatio(ch.usage)*100)
			}
			return "上下文与用量详情"
		}
		ui.ButtonBase().Key("m-usage-btn").Style(mUsageBtnStyle).
			Style(s.When(a.usageOpen, kit.SelectedFillStyle)).
			Label(label).
			OnClick(func() { a.openUsageSheet(ch) }).Children(func() {
			kit.UsageRing(mIconMD, func() { ch.rev.Get() }, func() protocol.Usage {
				return ch.usage
			}, a.themeCfg)
		})
	})
}
