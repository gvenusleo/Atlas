package desktop

import (
	"cmp"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	subagentPickerMaxW  = 220
	subagentMenuMinW    = 240
	subagentMenuMaxW    = 320
	subagentMenuMaxH    = 260
	subagentStreamPadX  = space4
	subagentStreamEdgeH = space3
)

// subagentBar 仅在后台触发暂缓自动唤醒且有待交付结果时渲染输入卡上方提示条。
func (a *App) subagentBar(ch *chat) {
	kit.SubagentPendingBar(ch.subagentsSig, false, nil, func() { a.flushSubagentResults(ch) })
}

// subagentCard 渲染右侧检查器中的「子代理」只读观察面板。
func (a *App) subagentCard(ch *chat) {
	v := ch.ensureSubagentView()
	ui.Column().Key("subagent-card").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		a.subagentHeaderBar(ch, v)
		a.subagentBody(ch, v)
	})
}

func (a *App) subagentVisible(ch *chat) bool {
	return a.currentSig.Get() == ch && !a.showTasksSig.Get() &&
		ch.inspectorOpenSig.Get() && ch.inspectorTabSig.Get() == subagentPanel
}

func (a *App) subagentHeaderBar(ch *chat, v *kit.SubagentObserver) {
	c := ui.Current()
	readActive := func(peek bool) (protocol.SubagentSummary, bool) {
		var st protocol.SubagentState
		if peek {
			v.Rev.Peek()
			st = ch.subagentsSig.Peek()
		} else {
			v.Rev.Get()
			st = ch.subagentsSig.Get()
		}
		return kit.ResolveActiveSubagent(st, v.ActiveID)
	}
	activeItem := func() (protocol.SubagentSummary, bool) { return readActive(false) }
	tick := kit.SubagentRunTick(c, func() bool {
		return kit.RunningSubagents(ch.subagentsSig.Get()) > 0
	}, func() bool { return a.subagentVisible(ch) })

	ui.Row().Style(
		tabBarHeightAttr(), s.NoShrink(true), s.Align(s.Center),
		s.Gap(barGap), s.Padding(0, tabInset),
	).DragWindow().Children(func() {
		a.subagentPicker(ch, v, activeItem, tick)
		ui.Show(func() bool {
			sum, ok := activeItem()
			return ok && (sum.DurationMS > 0 || sum.Status == protocol.SubagentRunning)
		}, func() {
			ui.Text(func() string {
				tick.Get()
				sum, ok := activeItem()
				if !ok {
					return ""
				}
				return kit.SubagentDurationText(sum)
			}).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoShrink(true),
			)
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(0))
		ui.Show(func() bool {
			sum, ok := activeItem()
			return ok && sum.Status == protocol.SubagentRunning
		}, func() {
			iconButton(stopIcon, "停止此子代理", barButton, func() {
				if sum, ok := readActive(true); ok {
					a.stopSubagent(ch, sum.SessionID)
				}
			}).Key("subagent-stop-btn")
		})
		a.inspectorActions(ch)
	})
}

func (a *App) subagentPicker(
	ch *chat, v *kit.SubagentObserver,
	activeItem func() (protocol.SubagentSummary, bool), tick *ui.Signal[int],
) {
	multi := func() bool { return len(ch.subagentsSig.Get().Items) > 1 }
	activeStatus := func() protocol.SubagentStatus {
		sum, ok := activeItem()
		if !ok {
			return ""
		}
		return sum.Status
	}
	activeTitle := func() string {
		sum, ok := activeItem()
		if !ok {
			return "子代理"
		}
		return cmp.Or(sum.Title, "子代理")
	}
	renderActiveLabel := func() {
		ui.DynamicOn(activeStatus, kit.SubagentStatusDot)
		ui.Text(activeTitle).Style(
			s.FontSize(uiSize), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
		)
	}
	ui.Show(multi, func() {
		btn := ui.ButtonBase().Key("subagent-picker-btn").Style(
			scopeTriggerStyle, s.MaxWidth(subagentPickerMaxW),
			s.When(v.PickerOpen, activeFillStyle),
		).Label("切换子代理").OnClick(func() {
			v.PickerOpen.Set(!v.PickerOpen.Peek())
		})
		btn.Children(func() {
			renderActiveLabel()
			ui.Icon(chevronDownIcon).Style(
				s.FontSize(iconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		})
		a.subagentPickerPopover(ch, v, btn, tick)
	}, func() {
		ui.Row().Style(
			s.Align(s.Center), s.Gap(space1+2), s.MinWidth(0), s.Shrink(1),
			s.Padding(0, space1+2),
		).Children(renderActiveLabel)
	})
}

func (a *App) subagentPickerPopover(
	ch *chat, v *kit.SubagentObserver, anchor ui.Element, tick *ui.Signal[int],
) {
	ids := ui.NewMemoFunc(func() []string {
		items := ch.subagentsSig.Get().Items
		out := make([]string, len(items))
		for i, it := range items {
			out[i] = it.SessionID
		}
		return out
	}, slices.Equal)
	ui.PopoverBase(anchor, v.PickerOpen, func(panel ui.Element) {
		popupPanel(panel).Style(
			s.MinWidth(subagentMenuMinW), s.MaxWidth(subagentMenuMaxW),
			s.Padding(space1),
		).Children(func() {
			ui.ScrollView().Style(s.MaxHeight(subagentMenuMaxH)).Children(func() {
				ui.Column().Style(s.Gap(space1 / 2)).Children(func() {
					ui.For(ids, func(id string) string { return id }, func(id string) {
						a.subagentPickerRow(ch, v, id, tick)
					})
				})
			})
		})
	}, ui.Placement{Offset: space1})
}

func (a *App) subagentPickerRow(
	ch *chat, v *kit.SubagentObserver, id string, tick *ui.Signal[int],
) {
	itemFn := func() protocol.SubagentSummary {
		sum, _ := kit.FindSubagent(ch.subagentsSig.Get(), id)
		return sum
	}
	titleFn := func() string { return cmp.Or(itemFn().Title, "子代理") }
	metaFn := func() string {
		tick.Get()
		return kit.SubagentDurationText(itemFn())
	}
	row := ui.ButtonBase().Key("subagent-opt-"+id).Style(
		s.Align(s.Center), s.Gap(space2), s.Padding(space1+2, space2), s.Radius(radiusSM),
		s.Hover(s.Background(tokenFillHover)),
		s.Pressed(s.Background(tokenFillPressed)),
		s.When(func() bool {
			v.Rev.Get()
			return v.ActiveID == id
		}, selectedFillStyle),
	).Label(titleFn).OnClick(func() {
		v.PickerOpen.Set(false)
		a.selectSubagent(ch, id)
	})
	row.Children(func() {
		ui.DynamicOn(func() protocol.SubagentStatus { return itemFn().Status },
			kit.SubagentStatusDot)
		ui.Text(titleFn).Style(
			s.FontSize(uiSize), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.Shrink(1),
		)
		ui.Show(func() bool { return metaFn() != "" }, func() {
			ui.Text(metaFn).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoShrink(true),
			)
		})
	})
}

func (a *App) subagentBody(ch *chat, v *kit.SubagentObserver) {
	type bodyMode int
	const (
		modeEmpty bodyMode = iota
		modeLoading
		modeError
		modeStream
	)
	mode := func() bodyMode {
		v.Rev.Get()
		switch {
		case v.ActiveID == "":
			return modeEmpty
		case v.Loading:
			return modeLoading
		case v.Err != "" && len(v.Stream.BlocksSig.Get()) == 0:
			return modeError
		default:
			return modeStream
		}
	}
	ui.DynamicOn(mode, func(m bodyMode) {
		switch m {
		case modeEmpty:
			panelEmpty(kit.BotIcon, "暂无子代理", "主会话派发子代理后可在此查看执行过程", "", nil)
		case modeLoading:
			panelLoading("正在载入子代理记录…")
		case modeError:
			panelError("无法载入子代理记录", func() string {
				v.Rev.Get()
				return v.Err
			}, "重试", func() { a.selectSubagent(ch, v.ActiveID) })
		case modeStream:
			a.subagentStreamView(ch, v)
		}
	})
}

func (a *App) subagentStreamView(ch *chat, v *kit.SubagentObserver) {
	rows, attachedRun, runAlpha := kit.SubagentRows(v, true)
	opts := a.subagentStreamOptions(ch, v)
	if v.Scroll == nil {
		v.Scroll = ui.NewScrollState()
	}
	errText := func() string {
		v.Rev.Get()
		sum, _ := kit.ResolveActiveSubagent(ch.subagentsSig.Get(), v.ActiveID)
		return kit.SubagentActiveError(sum, v.RunSig.Get(), v.Err)
	}
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.ClipY)).Children(func() {
		kit.SubagentErrorBanner(errText, false)
		list := ui.List(rows, func(cb *chatBlock) int { return cb.ID },
			func(cb *chatBlock, r ui.ListRow) {
				a.subagentStreamRow(ch, v, cb, r, rows, attachedRun, runAlpha, opts)
			}).EstimatedRowHeight(chatEstimatedRowHeight).
			FollowEnd().FollowAnimation(ui.Smooth).Style(s.Grow(1))
		v.ListEl = list
		ui.OnCleanup(func() {
			if v.ListEl == list {
				v.ListEl = nil
			}
		})
		list.TrackScroll(v.Scroll)
		ui.Watch(func() [3]int {
			v.Rev.Get()
			_ = v.Scroll.Y()
			first, last := list.Visible()
			return [3]int{first, last, len(v.Stream.BlocksSig.Get())}
		}, func(_, _ [3]int) {
			a.loadOlderSubagent(ch, v)
		})
		ui.Show(func() bool {
			v.Rev.Get()
			return v.Paging
		}, func() {
			kit.PagingToastCapsule("正在加载更早记录…", captionSize)
		})
	})
}

func (a *App) subagentStreamRow(
	ch *chat, v *kit.SubagentObserver, cb *chatBlock, r ui.ListRow,
	rows *ui.Memo[[]*chatBlock], attachedRun *ui.Memo[bool],
	runAlpha *ui.Animated, opts *kit.StreamViewOptions,
) {
	if cb == kit.OlderStatusRow {
		kit.OlderStatusView(
			func() bool {
				v.Rev.Get()
				return v.Paging
			},
			func() string {
				v.Rev.Get()
				return v.PagingErr
			},
			func() { a.fetchOlderSubagent(ch, v) },
			captionSize,
		)
		return
	}
	marginAttr := chatRowMargin(r, rows, subagentStreamEdgeH)
	if cb == runStatusRow {
		ui.Column().Style(marginAttr, s.Padding(func() s.Edges {
			padTop := float32(space1 + 1)
			if attachedRun.Get() {
				padTop = 0
			}
			return s.Pad(padTop, subagentStreamPadX, space1+1, subagentStreamPadX)
		})).Children(func() {
			kit.RunStatusView(v.RunSig, &v.LastRunText, opts.Visible, runAlpha)
		})
		return
	}
	colPad := chatRowPadding(cb, r, rows, subagentStreamPadX)
	col := ui.Column().Style(marginAttr, colPad)
	if cb.Reply != nil {
		bindReplyRow(col, cb.Reply, cb.ID)
	}
	col.Children(func() {
		kit.RenderBlock(cb, opts)
	})
}

func (a *App) subagentStreamOptions(ch *chat, v *kit.SubagentObserver) *kit.StreamViewOptions {
	return &kit.StreamViewOptions{
		TouchMode: false,
		Cwd:       ch.cwd,
		RunSig:    v.RunSig,
		ClockTick: a.clockTick,
		Visible:   func() bool { return a.subagentVisible(ch) },
		HoldPlace: func() {
			if v.ListEl != nil {
				v.ListEl.HoldPlace()
			}
		},
		CodeTheme:      func() *editor.Theme { return codeTheme(a.peekScheme()) },
		CodeFont:       func() editor.Font { return codeFont },
		CodeFontFamily: a.codeFontFamily,
		RenderMarkdown: func(it *kit.Item) {
			a.showItemMarkdown(ch, it)
		},
		RenderPictures: func(pics []*kit.Picture, user bool) {
			if user {
				for _, p := range pics {
					a.userPicture(p)
				}
				return
			}
			if len(pics) > 0 {
				a.picturePreview(pics[0])
			}
		},
		OnOpenFile: func(target string, line int) {
			a.openLinkPath(target, line, 0, "")
		},
	}
}
