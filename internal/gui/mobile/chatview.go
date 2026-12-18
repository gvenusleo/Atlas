package mobile

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	uimobile "github.com/egoist/mygo/ui/mobile"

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
		r := ch.runSig.Get()
		ch.stream.BlocksSig.Get()
		if r.Running && r.Kind != protocol.RunCompaction && !ch.stream.IsCompacting() {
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
		return len(ch.stream.BlocksSig.Get()) == 0 && !ch.loading && !ch.runSig.Get().Running && !showRun.Get()
	})

	ui.Column().Key(ch.key).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
	).Children(func() {
		a.workspaceTopBar(ch, isWelcome)
		ui.Show(func() bool { return !isWelcome.Get() }, func() {
			ui.Divider()
		})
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
	ui.Dynamic(func() {
		a.connRev.Get()
		if a.connState != connConnected {
			a.reconnectBanner()
		}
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
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true),
		s.Background(s.Palette.Background),
	).Children(func() {
		// 左侧抽屉入口（44×44dp 触控热区）
		ui.ButtonBase().OnClick(func() { a.drawerOpen.Set(true) }).
			Label("会话列表").
			Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.SidebarIcon).Style(
				s.FontSize(mIconMD), s.TextColor(s.Palette.Text),
			)
			ui.Show(func() bool {
				a.connRev.Get()
				return a.connState != connConnected
			}, func() {
				ui.Box().Style(
					s.Position(s.Absolute), s.Top(8), s.Right(8),
					s.Width(kit.StatusDotSize+1), s.Height(kit.StatusDotSize+1),
					s.Radius((kit.StatusDotSize+1)/2),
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

		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
			ui.Text(titleFn).Style(
				s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
				s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			)
			ui.Show(func() bool {
				if !showChatChrome() {
					return false
				}
				ch.rev.Get()
				return ch.agentID != ""
			}, func() {
				a.topBarAgentPill(ch)
			})
		})

		ui.Show(showChatChrome, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1/2), s.NoShrink(true)).Children(func() {
				ui.ButtonBase().OnClick(func() {
					a.startBlankSession(a.preferredWorkspace(), "")
				}).Label("新建会话").Style(mIconButtonStyle).Children(func() {
					ui.Icon(kit.PlusIcon).Style(
						s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted),
					)
				})
				ui.ButtonBase().OnClick(func() { a.optionsOpen.Set(true) }).
					Label("会话设置").Style(mIconButtonStyle).Children(func() {
					ui.Icon(kit.MoreIcon).Style(
						s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted),
					)
				})
			})
		})
	})
}

func (a *App) topBarAgentPill(ch *chatSession) {
	info := func() (string, *ui.SVG, bool) {
		ch.rev.Get()
		a.sessionsRev.Get()
		ag, _ := a.agentInfo(ch.agentID)
		name := cmp.Or(ch.agentName, ag.Name, ch.agentID)
		disconnected := ag.Status == protocol.AgentDisconnected || ag.Status == protocol.AgentError
		return name, kit.AgentIcon(ch.agentID, name), disconnected
	}
	ui.Row().Key("m-title-agent-pill").Style(mAgentTitlePillStyle).Children(func() {
		ui.Show(func() bool {
			_, _, dis := info()
			return dis
		}, func() {
			ui.Box().Style(
				s.Width(kit.StatusDotSize), s.Height(kit.StatusDotSize),
				s.Radius(kit.StatusDotSize/2), s.Background(s.Palette.Danger),
			)
		})
		ui.Icon(func() *ui.SVG {
			_, icon, _ := info()
			return icon
		}).Style(s.FontSize(kit.IconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		ui.Text(func() string {
			name, _, _ := info()
			return name
		}).Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	})
}

func (a *App) welcomeCenter() {
	ui.Column().Style(
		s.Grow(1), s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center),
		s.Padding(0, kit.Space5, kit.Space6, kit.Space5),
	).Children(func() {
		ui.Text("今天想做点什么？").Style(
			s.FontSize(mTitleSize), s.FontWeight(s.Semibold), s.TextAlign(s.Center),
		)
	})
}

func (a *App) chatMessagesArea(
	ch *chatSession, showRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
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

	ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.ClipY)).Children(func() {
		ui.Show(func() bool {
			ch.rev.Get()
			return ch.loading
		}, func() {
			kit.PanelLoadingSpinner("正在载入会话", loading.Gather)
		})
		ui.Show(func() bool {
			ch.rev.Get()
			return !ch.loading
		}, func() {
			a.chatMessagesList(ch, rows, attachedRun, runAlpha)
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
			}).FollowEnd().FollowAnimation(ui.Smooth).Style(s.Width(s.Fill), s.Height(s.Fill))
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
			kit.JumpToLatestButton(mJumpBtnSize, kit.Space2+2, func() {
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
				padTop := float32(kit.Space1 + 1)
				if attachedRun.Get() {
					padTop = 0
				}
				return s.Pad(padTop, kit.Space4, kit.Space1+1, kit.Space4)
			}),
		).Children(func() {
			kit.RunStatusView(ch.runSig, &ch.lastRunText, func() bool {
				return a.currentSig.Get() == ch
			}, runAlpha)
		})
		return
	}
	var colPad s.Attr
	switch cb.Kind {
	case kit.BlockReplyPart:
		colPad = s.Padding(func() s.Edges {
			padTop := float32(kit.Space1 + 1)
			if i := r.Index(); i > 0 {
				if all := rows.Get(); i < len(all) && all[i-1].Reply == cb.Reply {
					padTop = kit.Space2 + 2
				}
			}
			return s.Pad(padTop, kit.Space4, 0, kit.Space4)
		})
	case kit.BlockReplyActions:
		colPad = s.Padding(0, kit.Space4, kit.Space1+1, kit.Space4)
	default:
		colPad = s.Padding(kit.Space1+1, kit.Space4)
	}
	ui.Column().Style(s.Width(s.Fill), marginAttr, colPad).Children(func() {
		kit.RenderBlock(cb, a.streamViewOptions(ch))
	})
}

func (a *App) composerStack(ch *chatSession) {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3, kit.Space2+2, kit.Space3),
		s.NoShrink(true),
	).Children(func() {
		a.composerInner(ch)
	})
}

func (a *App) composerInner(ch *chatSession) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space1+2)).Children(func() {
		ui.Column().Key("m-composer-stack").Style(s.Width(s.Fill)).Children(func() {
			a.contextBanners(ch)
			a.chatPlanCard(ch)
			a.queuedPromptsStrip(ch)
			a.composerCard(ch)
		})
		a.composerStatusRow(ch)
	})
}

func (a *App) contextBanners(ch *chatSession) {
	ui.Dynamic(func() {
		ch.rev.Get()
		if ch.agentID != "" && ch.auth != nil {
			a.mobileAuthBanner(ch)
			return
		}
		if ch.agentID != "" && (ch.reconnecting ||
			ch.agentStatus == protocol.AgentDisconnected || ch.agentStatus == protocol.AgentError) {
			a.mobileAgentDisconnectedBanner(ch)
			return
		}
		if ch.invalidated {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
				s.Margin(0, 0, kit.Space1, 0), s.Radius(kit.RadiusMD),
				s.Background(kit.BannerBg(s.Palette.Warning)),
				s.BorderWidth(1), s.BorderColor(s.Palette.Warning),
				s.Align(s.Center), s.Gap(kit.Space2),
			).Children(func() {
				ui.Text("会话已被其他端修改并失效").Style(
					s.Grow(1), s.FontSize(kit.CaptionSize),
				)
				ui.Button("重新加载").OnClick(func() { a.openSavedChat(ch) }).Style(
					s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.FontSize(mCaptionSize),
				)
			})
		}
		if ch.err != "" && !ch.invalidated {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
				s.Margin(0, 0, kit.Space1, 0), s.Radius(kit.RadiusMD),
				s.Background(kit.BannerBg(s.Palette.Danger)),
				s.BorderWidth(1), s.BorderColor(s.Palette.Danger),
				s.Align(s.Center), s.Gap(kit.Space2),
			).Children(func() {
				ui.Text(ch.err).Style(
					s.Grow(1), s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
				)
				ui.ButtonBase().Label("关闭错误").OnClick(func() {
					ch.err = ""
					bump(ch.rev)
				}).Style(
					s.Width(mBannerCloseSize), s.Height(mBannerCloseSize),
					s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.Icon(kit.CloseIcon).Style(
						s.FontSize(kit.IconSM), s.TextColor(s.Palette.Danger),
					)
				})
			})
		}
		if ch.retryNote != "" {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
				s.Margin(0, 0, kit.Space1, 0), s.Radius(kit.RadiusMD),
				s.Background(kit.BannerBg(s.Palette.Warning)),
				s.BorderWidth(1), s.BorderColor(s.Palette.Warning),
				s.Align(s.Center), s.Gap(kit.Space2),
			).Children(func() {
				loading.Ring(loading.Options{
					Size: kit.IconSM, Color: s.Palette.Warning,
				}).Style(s.NoShrink(true))
				ui.Text(ch.retryNote).Style(s.Grow(1), s.FontSize(kit.CaptionSize))
			})
		}
	})
}

func (a *App) mobileAuthBanner(ch *chatSession) {
	msg := cmp.Or(ch.auth.Message, "该外部 Agent 需要完成登录后才能继续")
	busy := ch.authenticating || ch.reconnecting
	ui.Column().Key("m-auth-banner").Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
		s.Margin(0, 0, kit.Space1, 0), s.Radius(kit.RadiusMD),
		s.Background(kit.BannerBg(s.Palette.Warning)),
		s.BorderWidth(1), s.BorderColor(s.Palette.Warning), s.Gap(kit.Space2),
	).Children(func() {
		ui.Text(msg).Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Text))
		if ch.authErr != "" {
			ui.Text(ch.authErr).Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger))
		}
		hasTerminalOnly := true
		ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
			for _, m := range ch.auth.Methods {
				if m.Kind == protocol.AuthMethodTerminal {
					continue
				}
				hasTerminalOnly = false
				methodID := m.ID
				ui.Button(cmp.Or(m.Name, "登录鉴权")).Disabled(busy).
					OnClick(func() { a.authenticateAgent(ch, methodID) }).
					Style(s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.FontSize(mCaptionSize))
			}
			ui.Button("重试").Disabled(busy).
				OnClick(func() { a.reconnectAgent(ch) }).
				Style(
					s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.FontSize(mCaptionSize),
				)
		})
		if hasTerminalOnly && len(ch.auth.Methods) > 0 {
			ui.Text("请在桌面端完成终端登录后点击「重试」").Style(
				s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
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
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
		s.Margin(0, 0, kit.Space1, 0), s.Radius(kit.RadiusMD),
		s.Background(kit.BannerBg(s.Palette.Danger)),
		s.BorderWidth(1), s.BorderColor(s.Palette.Danger), s.Gap(kit.Space1),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
			ui.Text(msg).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(kit.CaptionSize),
				s.TextColor(s.Palette.Danger),
			)
			ui.Button("重新连接").Disabled(ch.reconnecting).
				OnClick(func() { a.reconnectAgent(ch) }).
				Style(
					s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.FontSize(mCaptionSize),
				)
		})
		if ch.authErr != "" {
			ui.Text(ch.authErr).Style(s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger))
		}
	})
}

func (a *App) chatPlanCard(ch *chatSession) {
	kit.PlanPanel(func() []protocol.PlanState {
		ch.rev.Get()
		return ch.plans
	}, ch.planOpen, func(md string) {
		ui.DynamicOn(func() string { return a.themeCfg.Get().Palette }, func(palette string) {
			markdown.View(md, a.makeMarkdownOptions(&a.mdNote, palette, nil))
		})
	})
}

func (a *App) queuedPromptsStrip(ch *chatSession) {
	ui.Show(func() bool {
		ch.rev.Get()
		return len(ch.queue.Items) > 0 && !ch.invalidated
	}, func() {
		ui.Column().Key("m-prompt-queue").Style(kit.QueuePanelStyle(kit.Space3, kit.Space2)).Children(func() {
			ui.Show(func() bool {
				ch.rev.Get()
				return ch.queue.Paused && len(ch.queue.Items) > 0
			}, func() {
				reason := func() string {
					ch.rev.Get()
					return cmp.Or(ch.queue.Error, "队列已暂停")
				}
				ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
					ui.Text(reason).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize),
						s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
					ui.Button("继续发送").
						Disabled(func() bool { return ch.runSig.Get().Running }).
						OnClick(func() { a.resumePromptQueue(ch) }).
						Style(s.Height(mPillHeight), s.Padding(0, kit.Space3), s.FontSize(mCaptionSize))
				})
			})
			ui.ScrollView().Style(s.MaxHeight(mQueueMaxH)).Children(func() {
				ui.Column().Style(s.Gap(kit.Space1)).Children(func() {
					ui.Dynamic(func() {
						ch.rev.Get()
						var group protocol.PromptDelivery
						for _, q := range ch.queue.Items {
							if q.Delivery != group {
								group = q.Delivery
								ui.Text(kit.QueueGroupLabel(group)).Style(
									s.Padding(kit.Space1/2, kit.Space1+2),
									s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
								)
							}
							a.queuedPromptRow(ch, q)
						}
					})
				})
			})
		})
	})
}

func (a *App) queuedPromptRow(ch *chatSession, q protocol.QueuedPrompt) {
	ui.Row().Key(q.ID).Style(
		s.MinHeight(mCompactBtnH), s.Align(s.Center), s.Gap(kit.Space2),
		s.Padding(kit.Space1, kit.Space2),
		s.Radius(kit.RadiusSM), s.Background(kit.TokenFillSubtle),
	).Children(func() {
		ui.Text(cmp.Or(kit.PromptPreviewText(q.Prompt), "待发消息")).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize+1), s.SingleLine(true),
		)
		if q.Sending {
			ui.Text("发送中").Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			return
		}
		ui.ButtonBase().OnClick(func() { a.deleteQueuedPrompt(ch, q) }).
			Label("移除待发消息").
			Style(
				s.Width(mBannerCloseSize), s.Height(mBannerCloseSize), s.Radius(kit.RadiusSM),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Hover(s.Background(kit.TokenFillHover)),
				s.Pressed(s.Background(kit.TokenFillPressed)),
			).Children(func() {
			ui.Icon(kit.TrashIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
			)
		})
	})
}

// composerCard 复用静默圆角输入卡视觉，按移动端触控尺寸放大按钮与字号。
func (a *App) composerCard(ch *chatSession) {
	canImg := func() bool {
		ch.rev.Get()
		return ch.acceptsImages()
	}
	ui.Column().Style(s.Width(s.Fill), kit.ComposerCardStyle, s.Radius(kit.RadiusLG+4)).Children(func() {
		a.composerAttachments(ch)
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2),
			s.Padding(kit.Space2, kit.Space2+2),
		).Children(func() {
			ui.ButtonBase().OnClick(func() {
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
			ui.TextAreaBase(ch.inputSig).
				Placeholder("输入消息…").
				Lines(1, 6).
				FocusRing(false).
				Style(
					s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
					s.Padding(kit.Space1+2, 0), s.FontSize(mBodySize),
				)
			a.composerSendOrStop(ch)
		})
	})
}

func (a *App) composerSendOrStop(ch *chatSession) {
	hasContent := func() bool {
		ch.attachRev.Get()
		return strings.TrimSpace(ch.inputSig.Get()) != "" || len(ch.attachments) > 0
	}
	showSend := func() bool {
		running := ch.runSig.Get().Running
		return !running || hasContent()
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1+2), s.NoShrink(true)).Children(func() {
		ui.Show(showSend, func() {
			canSend := func() bool {
				ch.rev.Get()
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
		ui.Show(func() bool { return ch.runSig.Get().Running }, func() {
			ui.ButtonBase().Key("m-stop-btn").Label("停止").OnClick(func() { a.cancelTurn(ch) }).
				Style(mComposerStopStyle).Children(func() {
				ui.Icon(kit.StopIcon).Style(s.FontSize(kit.IconSM), s.TextColor(s.Palette.Danger))
			})
		})
	})
}

func (a *App) composerAttachments(ch *chatSession) {
	ui.Dynamic(func() {
		ch.attachRev.Get()
		if len(ch.attachments) == 0 {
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
						ui.Image(att.bmp).Style(s.Width(kit.ThumbSize), s.Height(kit.ThumbSize))
					}
					ui.ButtonBase().OnClick(func() { a.removeAttachment(ch, i) }).
						Label("移除图片").
						Style(
							s.Position(s.Absolute), s.Top(kit.Space1), s.Right(kit.Space1),
							s.Width(kit.RemoveSize), s.Height(kit.RemoveSize),
							s.Radius(kit.RemoveSize/2), s.Background(kit.OnMediaOverlayBg()),
							s.Align(s.Center), s.Justify(s.Center),
						).Children(func() {
						ui.Icon(kit.CloseIcon).Style(
							s.FontSize(kit.IconXS), s.TextColor(kit.OnMediaOverlayFg()),
						)
					})
				})
			}
		})
	})
}

// composerStatusRow 渲染输入区下方的触控环境胶囊：左置工作目录，右置 Agent、模型+思考深度与上下文圆环。
func (a *App) composerStatusRow(ch *chatSession) {
	ui.Row().Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space1), s.Padding(0, kit.Space1),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			ui.Dynamic(func() {
				ch.rev.Get()
				a.sessionsRev.Get()
				cwdLabel := kit.DirShortName(ch.cwd)
				if ch.fresh() {
					ui.ButtonBase().Label("工作目录").OnClick(a.openWorkspaceSheet).
						Style(mStatusPillStyle).Children(func() {
						ui.Icon(kit.FolderIcon).Style(
							s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
						)
						ui.Text(cwdLabel).Style(
							s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
						)
					})
				} else {
					ui.Row().Style(
						s.Height(mPillHeight), s.Gap(kit.Space1+2), s.Align(s.Center),
						s.Padding(0, kit.Space2), s.MinWidth(0), s.Shrink(1),
					).Children(func() {
						ui.Icon(kit.FolderIcon).Style(
							s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
						)
						ui.Text(cwdLabel).Style(
							s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
						)
					})
				}
			})
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1), s.MinWidth(0), s.Shrink(1)).Children(func() {
			ui.Dynamic(func() {
				ch.rev.Get()
				a.sessionsRev.Get()
				if ch.fresh() && a.hasExternalAgents() {
					ui.ButtonBase().Label("切换 Agent").OnClick(a.openWorkspaceSheet).
						Style(mStatusPillStyle).Children(func() {
						ui.Icon(kit.AgentIcon(ch.agentID, ch.agentName)).Style(
							s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
						)
						ui.Text(a.agentDisplayName(ch.agentID, ch.agentName)).Style(
							s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
						)
					})
				}
				if len(ch.options) > 0 {
					ui.ButtonBase().Label("模型配置").OnClick(func() { a.optionsOpen.Set(true) }).
						Style(mStatusPillStyle).Children(func() {
						ui.Text(kit.SummarizeSessionModel(ch.options)).Style(
							s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
						)
					})
				}
			})
			a.contextUsageRingButton(ch)
		})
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

func (a *App) workspaceSheet() {
	uimobile.Sheet(a.workspaceOpen, uimobile.SheetOptions{
		Detents: []float32{0.62, 0.88},
	}, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space4, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space4),
			).Children(func() {
				ui.Text("工作目录").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.Dynamic(a.workspaceSheetOptions)
				a.workspaceCustomPathBlock()
			})
		})
	})
}

func (a *App) workspaceSheetOptions() {
	a.sessionsRev.Get()
	ch := a.currentSig.Get()
	curCwd := ""
	curAgent := ""
	if ch != nil {
		ch.rev.Get()
		curCwd = ch.cwd
		curAgent = ch.agentID
	}
	if len(a.workspaces) > 0 {
		a.workspaceListCard(curCwd)
	}
	if a.hasExternalAgents() {
		a.workspaceAgentChips(curAgent)
	}
}

func (a *App) workspaceListCard(curCwd string) {
	ui.Column().Style(
		s.Width(s.Fill), s.Radius(kit.RadiusLG), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle), s.Overflow(s.Clip),
	).Children(func() {
		for i, wsPath := range a.workspaces {
			if i > 0 {
				ui.Divider()
			}
			selected := wsPath == curCwd
			ui.ButtonBase().Key(wsPath).OnClick(func() {
				a.selectWorkspace(wsPath)
			}).Label(wsPath).Style(
				s.Width(s.Fill), s.MinHeight(mRowHeight+kit.Space1),
				s.Padding(kit.Space2+2, kit.Space3+2),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space3),
				s.Hover(s.Background(kit.TokenFillHover)),
				s.Pressed(s.Background(kit.TokenFillPressed)),
			).Children(func() {
				ui.Icon(kit.FolderIcon).Style(
					s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1/2)).Children(func() {
					ui.Text(kit.DirShortName(wsPath)).Style(
						s.FontSize(mUISize), s.FontWeight(s.Medium), s.SingleLine(true),
					)
					ui.Text(wsPath).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					)
				})
				if selected {
					ui.Icon(kit.CheckIcon).Style(
						s.FontSize(mIconMD), s.TextColor(s.Palette.Accent), s.NoShrink(true),
					)
				}
			})
		}
	})
}

func (a *App) workspaceAgentChips(curAgent string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		ui.Text("Agent").Style(
			s.FontSize(mCaptionSize), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
		)
		ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
			for _, ag := range a.agents {
				id, name := ag.ID, ag.Name
				if ag.Kind == protocol.AgentBuiltin {
					name = "Atlas"
				}
				st := s.Of(
					s.Height(mChipHeight), s.Padding(0, kit.Space3+2), s.Radius(kit.RadiusMD),
					s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space2),
					s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
					s.Background(kit.TokenFillSubtle),
				)
				if curAgent == id {
					st = s.Of(st, s.Background(kit.TokenFillActive), s.BorderColor(s.Palette.Accent))
				}
				ui.ButtonBase().Key("ag-" + cmp.Or(id, "builtin")).
					OnClick(func() { a.selectAgent(id) }).
					Label(name).Style(st).Children(func() {
					ui.Icon(kit.AgentIcon(id, ag.Name)).Style(
						s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
					)
					ui.Text(name).Style(s.FontSize(mUISize))
				})
			}
		})
	})
}

func (a *App) workspaceCustomPathBlock() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
		ui.Text("自定义路径").Style(
			s.FontSize(mCaptionSize), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
		)
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			ui.TextInput(a.workspaceInput).
				Placeholder("输入绝对路径").
				Style(s.Grow(1), s.MinWidth(0), s.Height(mButtonHeight), s.FontSize(mUISize))
			ui.Button("应用").OnClick(func() {
				a.selectWorkspace(a.workspaceInput.Peek())
			}).Style(s.Height(mButtonHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize))
		})
	})
}

func (a *App) chatOptionsSheet() {
	uimobile.Sheet(a.optionsOpen, uimobile.SheetOptions{
		Detents: []float32{0.6, 0.88},
	}, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space4, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space4),
			).Children(func() {
				ui.Text("会话设置").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.Dynamic(func() {
					ch := a.currentSig.Get()
					if ch == nil {
						return
					}
					ch.rev.Get()
					ui.Column().Style(s.Gap(kit.Space1)).Children(func() {
						if ch.cwd != "" {
							ui.Text("目录："+ch.cwd).Style(
								s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
							)
						}
					})
					for _, opt := range kit.OrderedConfigOptions(ch.options) {
						a.renderConfigOption(ch, opt)
					}
					if ch.id != "" && (ch.saved || len(ch.stream.Items) > 0) {
						ui.Divider()
						canRename := ch.agentID == "" || ch.caps.Rename
						removeOnly := ch.agentID != "" && !ch.caps.Delete
						delLabel := "删除会话"
						if removeOnly {
							delLabel = "从列表移除"
						}
						ui.Row().Style(s.Gap(kit.Space2)).Children(func() {
							if canRename {
								ui.Button("重命名").OnClick(func() {
									a.optionsOpen.Set(false)
									a.openRenameSheet(ch.id, ch.title)
								}).Style(s.Height(mSegmentHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize))
							}
							ui.Button(delLabel).OnClick(func() {
								id := ch.id
								a.optionsOpen.Set(false)
								a.askDeleteSession(id, removeOnly)
							}).Style(
								s.Height(mSegmentHeight), s.Padding(0, kit.Space4),
								s.FontSize(mUISize), s.TextColor(s.Palette.Danger),
							)
						})
					}
				})
			})
		})
	})
}

func (a *App) renderConfigOption(ch *chatSession, opt protocol.ConfigOption) {
	ui.Column().Key(opt.ID).Style(s.Gap(kit.Space2)).Children(func() {
		title := cmp.Or(opt.Name, opt.ID)
		if opt.Type == protocol.ConfigTypeBoolean {
			sig := ch.boolOptionSignal(opt.ID, opt.BoolValue)
			ui.Row().Style(
				s.MinHeight(mRowHeight), s.Align(s.Center), s.Justify(s.SpaceBetween),
			).Children(func() {
				ui.Text(title).Style(s.FontSize(mUISize))
				ui.Switch(sig, "").Label(title).
					Disabled(func() bool {
						ch.rev.Get()
						return ch.choosing || !ch.ready
					}).
					OnChange(func() {
						val := sig.Peek()
						a.setConfigOption(ch, opt.ID, "", &val)
					})
			})
			return
		}
		ui.Text(title).Style(
			s.FontSize(mCaptionSize), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted),
		)
		groups := groupOptionValues(opt)
		for gi, grp := range groups {
			ui.Column().Key(fmt.Sprintf("%s-g%d", opt.ID, gi)).Style(s.Gap(kit.Space1 + 2)).Children(func() {
				if grp.title != "" {
					ui.Text(grp.title).Style(
						s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
					)
				}
				ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
					for _, v := range grp.values {
						val, label := v.Value, cmp.Or(v.Name, v.Value)
						active := opt.CurrentValue == val
						st := s.Of(
							s.MinHeight(mChipHeight), s.Padding(kit.Space2, kit.Space3+2),
							s.Radius(kit.RadiusMD),
							s.Align(s.Center), s.Justify(s.Center),
							s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
							s.Background(kit.TokenFillSubtle),
						)
						if active {
							st = s.Of(st, s.Background(kit.TokenFillActive),
								s.BorderColor(s.Palette.Accent))
						}
						ui.ButtonBase().Key(opt.ID + "-" + val).
							Disabled(ch.choosing || !ch.ready).
							OnClick(func() { a.setConfigOption(ch, opt.ID, val, nil) }).
							Label(label).Style(st).Children(func() {
							ui.Text(label).Style(s.FontSize(mUISize))
						})
					}
				})
			})
		}
	})
}

type optionValueGroup struct {
	title  string
	values []protocol.ConfigValue
}

func groupOptionValues(opt protocol.ConfigOption) []optionValueGroup {
	isModel := opt.ID == protocol.ConfigModel || opt.Category == protocol.ConfigCategoryModel
	groupOf := func(v protocol.ConfigValue) string {
		if v.Group != "" {
			return v.Group
		}
		if isModel {
			return kit.ModelProvider(v.Value)
		}
		return ""
	}
	var groups []optionValueGroup
	index := make(map[string]int)
	for _, v := range opt.Options {
		g := groupOf(v)
		i, ok := index[g]
		if !ok {
			i = len(groups)
			index[g] = i
			groups = append(groups, optionValueGroup{title: g})
		}
		groups[i].values = append(groups[i].values, v)
	}
	if len(groups) == 1 && groups[0].title != "" && !isModel {
		groups[0].title = ""
	}
	return groups
}
