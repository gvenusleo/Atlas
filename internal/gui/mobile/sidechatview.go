package mobile

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

func (a *App) sideChatBar(ch *chatSession) {
	kit.SideChatBar(ch.side, true, func() {
		a.openSideChat(ch)
	}, func() {
		a.clearSideChat(ch)
	})
}

// sideChatSheet 渲染移动端高占比底部旁白 Sheet，并与 ch.side.OpenSig 保持双向同步。
func (a *App) sideChatSheet() {
	ui.Watch(a.sideChatOpen.Get, func(open, _ bool) {
		if !open {
			if ch := a.current; ch != nil {
				ch.side.OpenSig.Set(false)
			}
		}
	})
	ui.Watch(func() bool {
		ch := a.currentSig.Get()
		if ch == nil {
			return false
		}
		return ch.side.OpenSig.Get()
	}, func(open, prev bool) {
		if !open && prev && a.sideChatOpen.Peek() {
			a.sideChatOpen.Set(false)
		}
	})
	uimobile.Sheet(a.sideChatOpen, uimobile.SheetOptions{
		Detents: []float32{0.86},
		Label:   "旁白",
	}, func() {
		ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
			if ch == nil {
				return
			}
			a.sideChatSheetBody(ch)
		})
	})
}

func (a *App) sideChatSheetBody(ch *chatSession) {
	// uimobile.Sheet 已自动为底部安全区留白，这里不再叠加 SafeArea.Bottom，避免软键盘弹起时双倍挤压。
	ui.Column().Key("m-side-sheet-"+ch.key).Style(
		s.Width(s.Fill), s.Height(s.Fill),
	).Children(func() {
		a.sideChatSheetHeader(ch)
		kit.SideChatBanner(ch.side, true)
		a.sideChatMessages(ch)
		a.sideChatComposer(ch)
	})
}

func (a *App) sideChatSheetHeader(ch *chatSession) {
	hasContent := func() bool {
		ch.side.Rev.Get()
		ch.side.RunSig.Get()
		ch.side.Stream.BlocksSig.Get()
		return ch.side.HasContent()
	}
	ui.Column().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.TokenBorderSubtle),
	).Children(func() {
		sheetHeaderBar("旁白", func() string { return "只读并行 · 不写入主历史" }, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
				ui.Show(hasContent, func() {
					ui.ButtonBase().Key("m-side-clear").Label("清空旁白").
						OnClick(func() { a.clearSideChat(ch) }).
						Style(mCompactIconBtnStyle).Children(func() {
						ui.Icon(kit.TrashIcon).Style(
							s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted),
						)
					})
				})
				sheetDoneButton("收起", a.closeSideChat)
			})
		})
	})
}

func (a *App) sideChatMessages(ch *chatSession) {
	rows, attachedRun, runAlpha := kit.SideChatRows(ch.side)
	ui.Box().Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.ClipY),
	).Children(func() {
		ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
			kit.PanelEmpty(
				kit.ScrollIcon,
				"在旁白中快速追问当前会话上下文",
				"与主会话并行运行，不调用写工具也不写入主历史",
				mIconLG, mUISize, mCaptionSize, nil,
			)
		}, func() {
			list := ui.List(rows, func(cb *kit.ChatBlock) int { return cb.ID },
				func(cb *kit.ChatBlock, r ui.ListRow) {
					a.sideChatRow(ch, cb, r, rows, attachedRun, runAlpha)
				}).FollowEnd().FollowAnimation(ui.Smooth)
			list.KeyboardDismiss().Style(s.Width(s.Fill), s.Height(s.Fill))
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
	ch *chatSession, cb *kit.ChatBlock, r ui.ListRow,
	rows *ui.Memo[[]*kit.ChatBlock], attachedRun *ui.Memo[bool], runAlpha *ui.Animated,
) {
	marginAttr := s.Margin(func() s.Edges {
		i, n := r.Index(), len(rows.Get())
		var top, bottom float32
		if i == 0 {
			top = kit.Space2
		}
		if i == n-1 {
			bottom = kit.Space2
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
			kit.RunStatusView(ch.side.RunSig, &ch.side.LastRunText, func() bool {
				return a.currentSig.Get() == ch && a.sideChatOpen.Get()
			}, runAlpha)
		})
		return
	}
	colPad := chatRowPadding(cb, r, rows)
	ui.Column().Style(s.Width(s.Fill), marginAttr, colPad).Children(func() {
		kit.RenderBlock(cb, a.sideStreamViewOptions(ch))
	})
}

func (a *App) sideStreamViewOptions(ch *chatSession) *kit.StreamViewOptions {
	opts := a.streamViewOptions(ch)
	opts.RunSig = ch.side.RunSig
	opts.Visible = func() bool {
		return a.currentSig.Get() == ch && a.sideChatOpen.Get()
	}
	opts.HoldPlace = func() {
		if ch.sideListEl != nil {
			ch.sideListEl.HoldPlace()
		}
	}
	opts.OnRefillInput = func(text string) {
		ch.side.InputSig.Set(text)
		if ch.sideInputEl.Valid() {
			ch.sideInputEl.Focus()
		}
	}
	opts.OnRefillReply = func(text string) {
		if ch.queueEditing != nil {
			a.showToast("请先结束编辑待发消息")
			return
		}
		ch.inputSig.Set(text)
		a.closeSideChat()
		if ch.composerEl != nil && ch.composerEl.Valid() {
			ch.composerEl.Focus()
		}
	}
	return opts
}

func (a *App) sideChatComposer(ch *chatSession) {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space3),
		s.NoShrink(true),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.TokenBorderSubtle),
	).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2),
			s.Padding(kit.Space2, kit.Space2, kit.Space2, kit.Space3),
			kit.ComposerCardStyle,
		).Children(func() {
			ui.TextAreaBase(ch.side.InputSig).
				Placeholder("在旁白中提问…").
				Lines(1, 5).
				Key("m-side-input-"+ch.key).
				FocusRing(false).
				Scrollbars(false).
				Style(
					s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
					s.Padding(kit.Space1, 0), s.FontSize(mBodySize),
				).
				Ref(&ch.sideInputEl)
			disabled := func() bool {
				ch.side.Rev.Get()
				ch.rev.Get()
				a.connRev.Get()
				return !a.canSendSideChat(ch) || ch.side.Sending || ch.side.Clearing ||
					strings.TrimSpace(ch.side.InputSig.Get()) == ""
			}
			kit.SideChatActionButton(ch.side, kit.SideActionOptions{
				StopKey:    "m-side-stop",
				SendKey:    "m-side-send",
				StopStyle:  mComposerStopStyle,
				SendStyle:  mComposerSendStyle,
				DisStyle:   mComposerSendDisabledStyle,
				StopIconSz: mIconSM,
				SendIconSz: mIconMD,
				Disabled:   disabled,
				OnStop:     func() { a.cancelSideTurn(ch) },
				OnSend: func() {
					if a.sendSidePrompt(ch, ch.side.InputSig.Peek()) {
						ch.side.InputSig.Set("")
					}
				},
			})
		})
	})
}
