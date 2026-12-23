package desktop

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

const (
	sideCardMaxH = 360
	sideCardMinH = 140
)

var sideCardShellStyle = s.Of(
	overlayPanelStyle,
	s.Background(tokenSurfaceElevated),
	upwardPopoverAnimStyle,
	s.Width(s.Fill), s.MaxWidth(contentWidth),
	s.MaxHeight(s.Percent(100)),
	s.Overflow(s.Clip),
)

func (a *App) sideChatBar(ch *chat) {
	kit.SideChatBar(ch.side, false, func() {
		a.openSideChat(ch)
	}, func() {
		a.clearSideChat(ch)
	})
}

func (a *App) sideChatOverlay(ch *chat) {
	ui.Show(func() bool {
		ch.stateRev.Get()
		return ch.caps.SideChat && ch.side.OpenSig.Get()
	}, func() {
		ui.Row().Key("side-chat-overlay").PassThrough(true).Style(
			s.Position(s.Absolute), s.Top(space2), s.Left(0), s.Right(0), s.Bottom(space2),
			s.Justify(s.Center), s.Align(s.End), s.Padding(0, gutter),
		).Children(func() {
			card := ui.Column().Key("side-chat-card").Ref(&ch.sideCardEl).
				OnShortcut(0, ui.KeyEscape, func() { a.closeSideChat(ch) }).
				Style(sideCardShellStyle)
			ui.OnCleanup(func() {
				if ch.sideCardEl == card {
					ch.sideCardEl = ui.Element{}
				}
			})
			card.Children(func() {
				a.sideChatHeader(ch)
				kit.SideChatBanner(ch.side, false)
				a.sideChatBody(ch)
				a.sideChatComposer(ch)
			})
		})
	})
}

func (a *App) sideChatHeader(ch *chat) {
	ui.Row().Style(
		s.Height(controlHeightMD+space2), s.Padding(0, space2, 0, space3),
		s.Align(s.Center), s.Gap(space2), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(tokenBorderSubtle),
	).Children(func() {
		ui.Icon(scrollIcon).Style(
			s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
		)
		ui.Text("旁白").Style(
			s.FontSize(uiSize), s.FontWeight(s.Bold), s.SingleLine(true), s.NoShrink(true),
		)
		ui.Text("只读并行 · 不写入主历史").Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		hasContent := func() bool {
			ch.side.Rev.Get()
			ch.side.RunSig.Get()
			ch.side.Stream.BlocksSig.Get()
			return ch.side.HasContent()
		}
		ui.Show(hasContent, func() {
			iconButton(trashIcon, "清空旁白", barButton, func() {
				a.clearSideChat(ch)
			})
		})
		iconButton(chevronDownIcon, "收起旁白 (Esc)", barButton, func() {
			a.closeSideChat(ch)
		})
	})
}

func (a *App) sideChatBody(ch *chat) {
	rows, attachedRun, runAlpha := kit.SideChatRows(ch.side)
	ui.Box().Style(
		s.Width(s.Fill), s.Shrink(1), s.MinHeight(0), s.MaxHeight(sideCardMaxH),
		s.Overflow(s.ClipY),
	).Children(func() {
		ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
			ui.Column().Style(
				s.Width(s.Fill), s.MinHeight(sideCardMinH),
				s.Align(s.Center), s.Justify(s.Center), s.Padding(space4),
			).Children(func() {
				kit.PanelEmpty(
					scrollIcon,
					"在旁白中快速追问当前会话上下文",
					"与主会话并行运行，不调用写工具也不写入主历史",
					iconMD, uiSize, captionSize, nil,
				)
			})
		}, func() {
			if ch.sideScroll == nil {
				ch.sideScroll = ui.NewScrollState()
			}
			list := ui.List(rows, func(cb *chatBlock) int { return cb.ID },
				func(cb *chatBlock, r ui.ListRow) {
					a.sideChatRow(ch, cb, r, rows, attachedRun, runAlpha)
				}).FollowEnd().FollowAnimation(ui.Smooth).
				Style(s.Width(s.Fill), s.MaxHeight(sideCardMaxH))
			ch.sideListEl = list
			ui.OnCleanup(func() {
				if ch.sideListEl == list {
					ch.sideListEl = nil
				}
			})
			list.TrackScroll(ch.sideScroll)
		})
	})
}

func (a *App) sideChatRow(
	ch *chat, cb *chatBlock, r ui.ListRow,
	rows *ui.Memo[[]*chatBlock], attachedRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
	marginAttr := s.Margin(func() s.Edges {
		i, n := r.Index(), len(rows.Get())
		var top, bottom float32
		if i == 0 {
			top = space2
		}
		if i == n-1 {
			bottom = space2
		}
		return s.Pad(top, 0, bottom, 0)
	})
	if cb == runStatusRow {
		ui.Column().Style(marginAttr, s.Padding(func() s.Edges {
			padTop := float32(space1)
			if attachedRun.Get() {
				padTop = 0
			}
			return s.Pad(padTop, space3, space1, space3)
		})).Children(func() {
			kit.RunStatusView(ch.side.RunSig, &ch.side.LastRunText, func() bool {
				return a.currentSig.Get() == ch && !a.showTasksSig.Get() && ch.side.OpenSig.Get()
			}, runAlpha)
		})
		return
	}
	colPad := sideRowPadding(cb, r, rows)
	col := ui.Column().Style(marginAttr, s.Padding(0, space3), colPad)
	if cb.Reply != nil {
		bindReplyRow(col, cb.Reply, cb.ID)
	}
	col.Children(func() {
		kit.RenderBlock(cb, a.sideStreamViewOptions(ch))
	})
}

func sideRowPadding(cb *chatBlock, r ui.ListRow, rows *ui.Memo[[]*chatBlock]) s.Attr {
	switch cb.Kind {
	case kit.BlockReplyPart:
		return s.Padding(func() s.Edges {
			padTop := float32(space1)
			if i := r.Index(); i > 0 {
				if all := rows.Get(); i < len(all) && all[i-1].Reply == cb.Reply {
					padTop = space2
				}
			}
			return s.Pad(padTop, 0, 0, 0)
		})
	case kit.BlockReplyActions:
		return s.Padding(0, 0, space1, 0)
	default:
		return s.Padding(space1, 0)
	}
}

func (a *App) sideStreamViewOptions(ch *chat) *kit.StreamViewOptions {
	opts := a.streamViewOptions(ch)
	opts.RunSig = ch.side.RunSig
	opts.Visible = func() bool {
		return a.currentSig.Get() == ch && !a.showTasksSig.Get() && ch.side.OpenSig.Get()
	}
	opts.HoldPlace = func() {
		if ch.sideListEl != nil {
			ch.sideListEl.HoldPlace()
		}
	}
	opts.OnRefillInput = func(text string) {
		ch.side.InputSig.Set(text)
		ch.focusSideInput()
	}
	opts.OnRefillReply = func(text string) {
		if ch.queueEditing != nil {
			a.showToast("请先结束编辑待发消息")
			return
		}
		ch.setInput(text)
		ch.side.OpenSig.Set(false)
		ui.Flush()
		ch.focusComposerEnd()
	}
	return opts
}

func (a *App) sideChatComposer(ch *chat) {
	ui.Row().Style(
		s.Align(s.Center), s.Gap(space2), s.Padding(space2, space2, space2, space3),
		s.NoShrink(true),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(tokenBorderSubtle),
	).Children(func() {
		input := ui.TextAreaBase(ch.side.InputSig).
			Placeholder("在旁白中提问…（Enter 发送 · Esc 收起）").
			Lines(1, 4).
			OnTextKey(func(k ui.TextKey) bool {
				switch {
				case k.Key == ui.KeyEscape && k.Mods == 0:
					a.closeSideChat(ch)
					return true
				case k.Key == ui.KeyEnter && (k.Mods == 0 || k.Mods == ui.Cmd):
					if a.sendSidePrompt(ch, k.Text()) {
						k.SetText("")
						ch.side.InputSig.Set("")
					}
					return true
				default:
					return false
				}
			})
		ch.sideInputEl = input
		ui.OnCleanup(func() {
			if ch.sideInputEl == input {
				ch.sideInputEl = nil
			}
		})
		input.Key("side-input-"+ch.key).FocusRing(false).AutoFocus().
			Style(s.Grow(1), s.MinWidth(0), s.Padding(space1, 0))
		disabled := func() bool {
			ch.side.Rev.Get()
			ch.stateRev.Get()
			return !a.canSideChat(ch) || ch.side.Sending || ch.side.Clearing ||
				strings.TrimSpace(ch.side.InputSig.Get()) == ""
		}
		kit.SideChatActionButton(ch.side, kit.SideActionOptions{
			StopKey:     "side-stop",
			SendKey:     "side-send",
			StopTooltip: "停止旁白 (⌘.)",
			SendTooltip: "发送旁白 (Enter)",
			StopStyle:   composerStopStyle,
			SendStyle:   composerSendStyle,
			DisStyle:    composerSendDisabledStyle,
			StopIconSz:  iconMD,
			SendIconSz:  iconMD,
			Disabled:    disabled,
			OnStop:      func() { a.cancelSideTurn(ch) },
			OnSend: func() {
				if a.sendSidePrompt(ch, ch.side.InputSig.Peek()) {
					ch.side.InputSig.Set("")
				}
			},
		})
	})
}
