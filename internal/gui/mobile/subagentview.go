package mobile

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const mSubagentRowHeight = 96

func (a *App) subagentBar(ch *chatSession) {
	disabled := func() bool {
		a.connRev.Get()
		return a.connState != connConnected || a.client == nil
	}
	kit.SubagentPendingBar(
		ch.subagentsSig, true, disabled,
		func() { a.flushMobileSubagentResults(ch) },
	)
}

func (a *App) subagentPage() {
	c := ui.Current()
	safe := c.SafeArea()
	v := a.ensureSubagentView()
	pageGen := v.obs.PageGen
	ui.OnCleanup(func() { a.closeSubagentSubscriptionIf(pageGen) })

	readActive := func(peek bool) (protocol.SubagentSummary, bool) {
		if peek {
			v.obs.Rev.Peek()
		} else {
			v.obs.Rev.Get()
		}
		if v.parent == nil {
			return protocol.SubagentSummary{}, false
		}
		var st protocol.SubagentState
		if peek {
			st = v.parent.subagentsSig.Peek()
		} else {
			st = v.parent.subagentsSig.Get()
		}
		return kit.ResolveActiveSubagent(st, v.obs.ActiveID)
	}

	ui.Column().Key("m-subagent-page").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background),
		s.Padding(func() s.Edges {
			in := safe.Get()
			return s.Pad(in.Top, in.Right, in.Bottom, in.Left)
		}),
	).Children(func() {
		a.subagentPageTopBar(v, readActive)
		a.subagentPageBody(v, readActive)
	})
}

func (a *App) subagentPageTopBar(
	v *mobileSubagentView,
	readActive func(peek bool) (protocol.SubagentSummary, bool),
) {
	c := ui.Current()
	activeSummary := func() (protocol.SubagentSummary, bool) { return readActive(false) }
	multi := func() bool {
		v.obs.Rev.Get()
		return v.parent != nil && len(v.parent.subagentsSig.Get().Items) > 1
	}
	isRunning := func() bool {
		sum, ok := activeSummary()
		return ok && sum.Status == protocol.SubagentRunning
	}
	onPage := func() bool { return a.router != nil && a.router.Path() == "/subagent" }
	tick := kit.SubagentRunTick(c, isRunning, onPage)

	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true),
		s.BorderColor(kit.TokenBorderSubtle), s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.ButtonBase().Key("m-subagent-back").Label("返回").
			OnClick(func() {
				if a.router != nil {
					a.router.Back()
				}
			}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.ChevronLeftIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.Text))
		})
		a.subagentTopBarTitle(v, multi, activeSummary, tick)
		a.subagentTopBarStop(v, isRunning, readActive)
	})
}

func (a *App) subagentTopBarTitle(
	v *mobileSubagentView,
	multi func() bool,
	activeSummary func() (protocol.SubagentSummary, bool),
	tick *ui.Signal[int],
) {
	activeStatus := func() protocol.SubagentStatus {
		sum, ok := activeSummary()
		if !ok {
			return ""
		}
		return sum.Status
	}
	activeTitle := func() string {
		sum, ok := activeSummary()
		if !ok {
			return "子代理"
		}
		return cmp.Or(sum.Title, "子代理")
	}
	activeMeta := func() string {
		tick.Get()
		sum, ok := activeSummary()
		if !ok {
			return ""
		}
		return kit.SubagentDurationText(sum)
	}
	renderInner := func(showChevron bool) {
		ui.Column().Style(s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1+2), s.MinWidth(0)).Children(func() {
				ui.DynamicOn(activeStatus, kit.SubagentStatusDot)
				ui.Text(activeTitle).Style(
					s.FontSize(mUISize), s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
				)
				if showChevron {
					ui.Icon(kit.ChevronDownIcon).Style(
						s.FontSize(kit.IconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
					)
				}
			})
			ui.Show(func() bool { return activeMeta() != "" }, func() {
				ui.Text(activeMeta).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
		})
	}
	ui.Box().Style(
		s.Grow(1), s.MinWidth(0), s.Justify(s.Center), s.Align(s.Center),
	).Children(func() {
		ui.Show(multi, func() {
			ui.ButtonBase().Key("m-subagent-title").Label("切换子代理").
				OnClick(func() { v.obs.PickerOpen.Set(true) }).
				Style(mTitleMenuButtonStyle).
				Children(func() { renderInner(true) })
		}, func() {
			ui.Row().Key("m-subagent-title-static").Style(
				s.Align(s.Center), s.Padding(kit.Space1, kit.Space2),
				s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Shrink(1),
			).Children(func() { renderInner(false) })
		})
	})
}

func (a *App) subagentTopBarStop(
	v *mobileSubagentView,
	isRunning func() bool,
	readActive func(peek bool) (protocol.SubagentSummary, bool),
) {
	disconnected := func() bool {
		a.connRev.Get()
		return a.connState != connConnected || a.client == nil
	}
	ui.Box().Style(
		s.Width(mTouchTarget), s.Height(mTouchTarget), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Show(isRunning, func() {
			ui.ButtonBase().Key("m-subagent-stop").Label("停止此子代理").
				Disabled(disconnected).
				OnClick(func() {
					if disconnected() {
						return
					}
					if sum, ok := readActive(true); ok && v.parent != nil {
						a.stopMobileSubagent(v.parent, sum.SessionID)
					}
				}).Style(mIconButtonStyle).Children(func() {
				ui.Icon(kit.StopIcon).Style(
					s.FontSize(mIconSM), s.TextColor(s.Palette.Danger),
				)
			})
		})
	})
}

func (a *App) subagentPageBody(
	v *mobileSubagentView,
	readActive func(peek bool) (protocol.SubagentSummary, bool),
) {
	type pageMode int
	const (
		modeLoading pageMode = iota
		modeError
		modeStream
	)
	mode := func() pageMode {
		v.obs.Rev.Get()
		switch {
		case v.obs.Loading:
			return modeLoading
		case v.obs.Err != "" && len(v.obs.Stream.BlocksSig.Get()) == 0:
			return modeError
		default:
			return modeStream
		}
	}
	ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
		ui.DynamicOn(mode, func(m pageMode) {
			switch m {
			case modeLoading:
				kit.PanelLoadingSpinner("正在载入子代理记录…", loading.Ring)
			case modeError:
				a.subagentPageError(v)
			case modeStream:
				a.subagentPageStream(v, readActive)
			}
		})
	})
}

func (a *App) subagentPageError(v *mobileSubagentView) {
	kit.PanelError("无法载入子代理记录", func() string {
		v.obs.Rev.Get()
		return v.obs.Err
	}, mUISize, mCaptionSize, func() {
		mCompactButton(kit.BtnSecondary, kit.RotateCCWIcon, "重试", func() bool {
			a.connRev.Get()
			return a.connState != connConnected || a.client == nil
		}, func() {
			if v.parent != nil && v.obs.ActiveID != "" {
				a.selectMobileSubagent(v.parent, v.obs.ActiveID)
			}
		})
	})
}

func (a *App) subagentPageStream(
	v *mobileSubagentView,
	readActive func(peek bool) (protocol.SubagentSummary, bool),
) {
	o := v.obs
	rows, attachedRun, runAlpha := kit.SubagentRows(o, true)
	opts := a.mobileSubagentStreamOptions(v)
	errText := func() string {
		o.Rev.Get()
		sum, _ := readActive(false)
		return kit.SubagentActiveError(sum, o.RunSig.Get(), o.Err)
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
		kit.SubagentErrorBanner(errText, true)
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			list := ui.List(rows, func(cb *kit.ChatBlock) int { return cb.ID },
				func(cb *kit.ChatBlock, r ui.ListRow) {
					a.mobileSubagentRow(v, cb, r, rows, attachedRun, runAlpha, opts)
				}).EstimatedRowHeight(mSubagentRowHeight).
				FollowEnd().FollowAnimation(ui.Smooth).Style(s.Width(s.Fill), s.Height(s.Fill))
			o.ListEl = list
			ui.OnCleanup(func() {
				if o.ListEl == list {
					o.ListEl = nil
				}
			})
			list.TrackScroll(o.Scroll)
			ui.Watch(func() [3]int {
				o.Rev.Get()
				_ = o.Scroll.Y()
				first, last := list.Visible()
				return [3]int{first, last, len(o.Stream.BlocksSig.Get())}
			}, func(_, _ [3]int) {
				a.maybeLoadOlderSubagent(v)
			})
			ui.Show(func() bool {
				o.Rev.Get()
				return o.Paging
			}, func() {
				kit.PagingToastCapsule("正在加载更早记录…", mCaptionSize)
			})
		})
	})
}

func (a *App) mobileSubagentRow(
	v *mobileSubagentView, cb *kit.ChatBlock, r ui.ListRow,
	rows *ui.Memo[[]*kit.ChatBlock], attachedRun *ui.Memo[bool],
	runAlpha *ui.Animated, opts *kit.StreamViewOptions,
) {
	o := v.obs
	if cb == kit.OlderStatusRow {
		kit.OlderStatusView(
			func() bool {
				o.Rev.Get()
				return o.Paging
			},
			func() string {
				o.Rev.Get()
				return o.PagingErr
			},
			func() { a.loadOlderSubagent(v) },
			mCaptionSize,
		)
		return
	}
	marginAttr := s.Margin(func() s.Edges {
		i, n := r.Index(), len(rows.Get())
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
			kit.RunStatusView(o.RunSig, &o.LastRunText, opts.Visible, runAlpha)
		})
		return
	}
	colPad := chatRowPadding(cb, r, rows)
	ui.Column().Style(s.Width(s.Fill), marginAttr, colPad).Children(func() {
		kit.RenderBlock(cb, opts)
	})
}

func (a *App) mobileSubagentStreamOptions(v *mobileSubagentView) *kit.StreamViewOptions {
	parent := v.parent
	o := v.obs
	opts := &kit.StreamViewOptions{
		TouchMode: true,
		RunSig:    o.RunSig,
		ClockTick: a.clockTick,
		Visible:   func() bool { return a.router != nil && a.router.Path() == "/subagent" },
		HoldPlace: func() {
			if o.ListEl != nil {
				o.ListEl.HoldPlace()
			}
		},
		CodeTheme: func() *editor.Theme { return kit.CodeTheme(a.peekScheme()) },
		CodeFont: func() editor.Font {
			return editor.Font{Family: mCodeFontFamily, Size: mCodeSize}
		},
		CodeFontFamily: func() string { return mCodeFontFamily },
		RenderMarkdown: func(it *kit.Item) {
			a.renderItemMarkdown(parent, it)
		},
		RenderPictures: func(pics []*kit.Picture, user bool) {
			a.renderStreamPictures(pics, user)
		},
		OnOpenFile: func(p string, line int) {
			if parent != nil {
				if a.router != nil {
					a.router.Back()
				}
				a.openInspectorFileAt(parent, p, line)
			}
		},
	}
	if parent != nil {
		opts.Cwd = parent.cwd
	}
	return opts
}

func (a *App) subagentPickerSheet() {
	c := ui.Current()
	v := a.ensureSubagentView()
	o := v.obs
	ids := ui.NewMemoFunc(func() []string {
		o.Rev.Get()
		if v.parent == nil {
			return nil
		}
		items := v.parent.subagentsSig.Get().Items
		out := make([]string, len(items))
		for i, it := range items {
			out[i] = it.SessionID
		}
		return out
	}, slices.Equal)
	tick := kit.SubagentRunTick(c, func() bool {
		o.Rev.Get()
		return v.parent != nil && kit.RunningSubagents(v.parent.subagentsSig.Get()) > 0
	}, func() bool {
		return o.PickerOpen.Get() && a.router != nil && a.router.Path() == "/subagent"
	})

	uimobile.Sheet(o.PickerOpen, uimobile.SheetOptions{
		Detents: []float32{0.52, 0.8},
		Label:   "切换子代理",
	}, func() {
		sheetScaffold("切换子代理", nil, func() {
			sheetDoneButton("完成", func() { o.PickerOpen.Set(false) })
		}, func() {
			ui.Column().Style(mCardGroupStyle).Children(func() {
				ui.For(ids, func(id string) string { return id }, func(id string) {
					a.subagentPickerSheetRow(v, id, tick)
				})
			})
		})
	})
}

func (a *App) subagentPickerSheetRow(
	v *mobileSubagentView, id string, tick *ui.Signal[int],
) {
	o := v.obs
	itemFn := func() protocol.SubagentSummary {
		o.Rev.Get()
		if v.parent == nil {
			return protocol.SubagentSummary{}
		}
		sum, _ := kit.FindSubagent(v.parent.subagentsSig.Get(), id)
		return sum
	}
	selectedFn := func() bool {
		o.Rev.Get()
		return o.ActiveID == id
	}
	labelFn := func() string { return cmp.Or(itemFn().Title, "子代理") }
	metaFn := func() string {
		tick.Get()
		return kit.SubagentDurationText(itemFn())
	}
	ui.ButtonBase().Key("m-sub-pick-" + id).Label(labelFn).
		OnClick(func() {
			o.PickerOpen.Set(false)
			if v.parent != nil {
				a.selectMobileSubagent(v.parent, id)
			}
		}).Style(mSheetRowStyle).Children(func() {
		ui.DynamicOn(func() protocol.SubagentStatus { return itemFn().Status },
			kit.SubagentStatusDot)
		ui.Text(labelFn).Style(
			s.FontSize(mUISize), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.Shrink(1),
			s.TextColor(func() s.Color {
				if selectedFn() {
					return s.Palette.Accent
				}
				return s.Palette.Text
			}),
		)
		ui.Show(func() bool { return metaFn() != "" }, func() {
			ui.Text(metaFn).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoShrink(true),
			)
		})
		ui.Show(selectedFn, func() {
			ui.Icon(kit.CheckIcon).Style(
				s.FontSize(mIconMD), s.TextColor(s.Palette.Accent), s.NoShrink(true),
			)
		})
	})
}
