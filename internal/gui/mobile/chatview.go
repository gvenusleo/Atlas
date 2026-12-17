package mobile

import (
	"fmt"
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) chatView(rawID string) {
	c := ui.Current()
	safe := c.SafeArea()
	id, err := url.PathUnescape(rawID)
	if err != nil {
		id = rawID
	}
	ch := a.ensureChat(id, protocol.SessionInfo{SessionID: id})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			ui.Box().Style(s.Dynamic(func() s.Attr {
				return s.Of(s.Height(safe.Get().Top), s.NoShrink(true),
					s.Background(s.Palette.Background))
			}))
			a.chatTopBar(ch)
			ui.Divider()
			ui.Dynamic(func() {
				a.connRev.Get()
				if a.connState != connConnected {
					a.reconnectBanner()
				}
			})
			a.chatPlanCard(ch)
			a.chatMessagesArea(ch)
			a.chatStatusAndQueue(ch)
			a.chatComposer(ch, safe)
		})
}

func (a *App) chatTopBar(ch *chatSession) {
	ui.Dynamic(func() {
		ch.rev.Get()
		title := strings.TrimSpace(ch.title)
		if title == "" {
			title = "新会话"
		}
		uimobile.TopBar(uimobile.TopBarOptions{
			Title: title,
			Leading: func() {
				ui.ButtonBase().OnClick(a.leaveChat).
					Label("返回").
					Style(s.Width(40), s.Height(36), s.Radius(kit.RadiusSM),
						s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Icon(kit.ChevronLeftIcon).Style(
							s.FontSize(kit.IconMD+4), s.TextColor(s.Palette.Accent),
						)
					})
			},
			Trailing: func() {
				ui.ButtonBase().OnClick(func() {
					a.activeChatID = ch.id
					a.activeChatSig.Set(ch)
					a.optionsOpen.Set(true)
				}).Label("会话设置").
					Style(s.Width(40), s.Height(36), s.Radius(kit.RadiusSM),
						s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Icon(kit.MoreIcon).Style(
							s.FontSize(kit.IconMD+2), s.TextColor(s.Palette.Accent),
						)
					})
			},
		})
	})
}

func (a *App) chatPlanCard(ch *chatSession) {
	ui.Dynamic(func() {
		ch.rev.Get()
		if len(ch.plans) == 0 {
			return
		}
		ui.Column().Style(
			s.Width(s.Fill), s.Background(s.Palette.Surface),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
		).Children(func() {
			p := ui.CollapsibleBase(ch.planOpen)
			p.Trigger.Label("计划").Style(
				s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4),
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
					ui.Icon(kit.ListIcon).Style(
						s.FontSize(kit.IconSM), s.TextColor(s.Palette.Accent),
					)
					ui.Text(fmt.Sprintf("计划（%d）", len(ch.plans))).Style(
						s.FontSize(kit.UISize), s.FontWeight(s.Semibold),
					)
				})
				ui.Icon(kit.ChevronDownIcon).Style(
					s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
				)
			})
			p.Panel(func(panel ui.Element) {
				panel.Style(
					kit.CollapsiblePanelAttr,
					s.Padding(0, kit.Space4, kit.Space3, kit.Space4),
				)
				ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
					for i, pl := range ch.plans {
						a.planItemView(i, pl)
					}
				})
			})
		})
	})
}

func (a *App) planItemView(idx int, pl protocol.PlanState) {
	ui.Column().Key(idx).Style(s.Gap(kit.Space1)).Children(func() {
		if pl.Title != "" {
			ui.Text(pl.Title).Style(
				s.FontSize(kit.CaptionSize), s.FontWeight(s.Semibold),
			)
		}
		for j, e := range pl.Entries {
			mark := "○"
			if e.Status == protocol.PlanCompleted {
				mark = "●"
			} else if e.Status == protocol.PlanInProgress {
				mark = "◐"
			}
			ui.Text(mark+" "+e.Content).Key(j).Style(
				s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
			)
		}
		if pl.Markdown != "" {
			ui.Text(pl.Markdown).Style(
				s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.TextMuted),
			)
		}
	})
}

func (a *App) chatMessagesArea(ch *chatSession) {
	ui.ScrollView().TrackScroll(ch.scroll).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
		Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space3, kit.Space4, kit.Space5, kit.Space4),
				s.Gap(kit.Space3),
			).Children(func() {
				ui.Dynamic(func() {
					ch.rev.Get()
					if ch.loading && len(ch.items) == 0 {
						ui.Box().Style(s.Padding(kit.Space6), s.Align(s.Center)).Children(func() {
							ui.Text("正在加载对话…").Style(
								s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted),
							)
						})
						return
					}
					if ch.oldest > 1 && ch.caps.HistoryPaging {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
							label := "加载更早记录"
							if ch.paging {
								label = "正在加载…"
							}
							ui.Button(label).
								Disabled(ch.paging).
								OnClick(func() { a.loadOlderHistory(ch) })
						})
					}
				})
				ui.For(ch.itemsSig, func(it *chatItem) int { return it.id }, func(it *chatItem) {
					a.renderChatItem(it)
				})
				ui.Dynamic(func() {
					ch.rev.Get()
					if !ch.loading && len(ch.itemsSig.Get()) == 0 {
						ui.Column().Style(
							s.Padding(kit.Space6, kit.Space2), s.Align(s.Center), s.Gap(kit.Space2),
						).Children(func() {
							ui.Text(shortPath(ch.cwd)).Style(
								s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold),
							)
							ui.Text("输入消息以在桌面端运行 Agent").Style(
								s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted),
							)
						})
					}
				})
			})
		})
}

func (a *App) chatStatusAndQueue(ch *chatSession) {
	ui.Dynamic(func() {
		ch.rev.Get()
		if ch.retryNote != "" {
			ui.Box().Style(
				s.Width(s.Fill), s.Padding(kit.Space1+2, kit.Space4),
				s.Background(kit.BannerBg(s.Palette.Warning)),
			).Children(func() {
				ui.Text(ch.retryNote).Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Text),
				)
			})
		}
		if ch.invalidated {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space1+2, kit.Space4), s.Gap(kit.Space2),
				s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.Background(kit.BannerBg(s.Palette.Warning)),
			).Children(func() {
				ui.Text("会话已在别处更新，请重新加载").Style(
					s.Grow(1), s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Text),
				)
				ui.Button("重新加载").OnClick(func() { a.openSavedChat(ch) }).
					Style(s.NoShrink(true))
			})
		}
		if ch.err != "" {
			ui.Box().Style(
				s.Width(s.Fill), s.Padding(kit.Space1+2, kit.Space4),
				s.Background(kit.BannerBg(s.Palette.Danger)),
			).Children(func() {
				ui.Text(ch.err).Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
				)
			})
		}
		if ch.run.Running {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space1+2, kit.Space4), s.Gap(kit.Space2),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.Background(s.Palette.Surface),
			).Children(func() {
				status := "正在运行…"
				if ch.run.Kind == protocol.RunCompaction {
					status = "正在压缩上下文…"
				}
				ui.Text(status).Style(
					s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Warning),
				)
				ui.Button("停止").OnClick(func() { a.cancelTurn(ch) }).Style(s.NoShrink(true))
			})
		}
		if len(ch.queue.Items) > 0 {
			a.queuedPromptsStrip(ch)
		}
	})
}

func (a *App) queuedPromptsStrip(ch *chatSession) {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4), s.Gap(kit.Space1),
		s.Background(s.Palette.Surface), kit.TopSubtleBorderStyle,
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(fmt.Sprintf("待发队列（%d）", len(ch.queue.Items))).Style(
				s.FontSize(kit.CaptionSize), s.FontWeight(s.Semibold),
				s.TextColor(s.Palette.TextMuted),
			)
			if ch.queue.Paused {
				ui.Button("继续发送").OnClick(func() { a.resumePromptQueue(ch) })
			}
		})
		for _, q := range ch.queue.Items {
			ui.Row().Key(q.ID).Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
				ui.Text(queuedSummary(q)).Style(
					s.Grow(1), s.FontSize(kit.CaptionSize), s.MaxLines(1),
				)
				ui.ButtonBase().OnClick(func() { a.deleteQueuedPrompt(ch, q) }).
					Label("移除待发消息").
					Style(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Icon(kit.CloseIcon).Style(
							s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
						)
					})
			})
		}
	})
}

func (a *App) chatComposer(ch *chatSession, safe ui.Reader[ui.Insets]) {
	ui.Column().Style(s.Dynamic(func() s.Attr {
		return s.Of(
			s.Width(s.Fill), s.Background(s.Palette.Background), kit.TopSubtleBorderStyle,
			s.Padding(kit.Space2, kit.Space3, max(kit.Space2, safe.Get().Bottom), kit.Space3),
			s.Gap(kit.Space2), s.NoShrink(true),
		)
	})).Children(func() {
		a.composerAttachments(ch)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(kit.Space2)).Children(func() {
			ui.ButtonBase().OnClick(func() { a.pickImages(ch) }).
				Label("添加图片").
				Style(s.Width(36), s.Height(36), s.Radius(kit.RadiusMD),
					s.Background(s.Palette.Surface), s.Align(s.Center), s.Justify(s.Center),
					s.NoShrink(true)).
				Children(func() {
					ui.Icon(kit.PlusIcon).Style(
						s.FontSize(kit.IconMD), s.TextColor(s.Palette.Text),
					)
				})
			ui.TextAreaBase(ch.inputSig).
				Placeholder("输入消息…").
				Style(
					s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
					s.MinHeight(36), s.MaxHeight(120),
					s.Padding(kit.Space2, kit.Space3), s.Radius(kit.RadiusMD),
					s.Background(s.Palette.Surface),
					s.BorderWidth(1), s.BorderColor(s.Palette.Border),
					s.FontSize(kit.BodySize),
				)
			ui.Dynamic(func() {
				ch.rev.Get()
				ch.attachRev.Get()
				hasContent := strings.TrimSpace(ch.inputSig.Get()) != "" || len(ch.attachments) > 0
				canSend := ch.ready && !ch.sending && a.client != nil && hasContent
				ui.PrimaryButton("发送").
					Disabled(!canSend).
					OnClick(func() { a.sendPrompt(ch) }).
					Style(s.Height(36), s.NoShrink(true))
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
		ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true)).Children(func() {
			for i, att := range ch.attachments {
				ui.Box().Key(i).Style(
					s.Width(56), s.Height(56), s.Radius(kit.RadiusSM),
					s.Background(s.Palette.Surface), s.Overflow(s.Clip),
				).Children(func() {
					if att.bmp != nil {
						ui.Image(att.bmp).Fit(ui.Cover).Style(s.Width(56), s.Height(56))
					}
					ui.ButtonBase().OnClick(func() { a.removeAttachment(ch, i) }).
						Label("移除图片").
						Style(
							s.Position(s.Absolute), s.Top(2), s.Right(2),
							s.Width(18), s.Height(18), s.Radius(9),
							s.Background(kit.OnMediaOverlayBg()),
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
