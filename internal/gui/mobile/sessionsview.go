package mobile

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const drawerMaxW = 312

// disconnectedLanding 在未配对或尚未连上桌面端时呈现精简配对引导页，右上角可进入独立设置页。
func (a *App) disconnectedLanding() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space4),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
			).Children(func() {
				ui.Text("Atlas").Style(s.FontSize(mHeadingSize+1), s.FontWeight(s.Bold))
				ui.ButtonBase().Label("设置").OnClick(a.openSettings).
					Style(mIconButtonStyle).Children(func() {
					ui.Icon(kit.SettingsIcon).Style(
						s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted),
					)
				})
			})
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill), s.Padding(kit.Space6+kit.Space4, kit.Space4, kit.Space6, kit.Space4),
					s.Gap(kit.Space4),
				).Children(func() {
					ui.Column().Style(
						s.Width(s.Fill), s.Padding(kit.Space5), s.Gap(kit.Space4),
						s.Radius(kit.RadiusLG+2), s.Background(s.Palette.Surface),
						s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
						kit.CardShadowAttr,
					).Children(func() {
						ui.Column().Style(s.Gap(kit.Space1 + 2)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
								ui.Icon(kit.PlugIcon).Style(
									s.FontSize(mIconLG), s.TextColor(s.Palette.Accent),
								)
								ui.Text("连接桌面端").Style(
									s.FontSize(mHeadingSize+2), s.FontWeight(s.Semibold),
								)
							})
							ui.Text("扫描桌面端二维码，或粘贴配对码").Style(
								s.FontSize(mCaptionSize+1), s.TextColor(s.Palette.TextMuted),
							)
						})
						a.pairingControls()
						ui.Dynamic(func() {
							a.connRev.Get()
							if a.connErr != "" {
								ui.Text(a.connErr).Style(
									s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
								)
							}
						})
					})
				})
			})
		})
}

// drawerOverlay 渲染从左边缘滑出的会话抽屉栏，支持手指左滑跟手拖关、Esc 与点遮罩关闭，
// 视觉结构与桌面端左侧边栏保持一致：顶部「新建会话 / 搜索」、按目录分组列表与底部设置入口。
func (a *App) drawerOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	in := ui.NewSignal(false)
	shown := ui.NewSignal(false)
	dragX := ui.NewSignal[float32](0)
	dragging := ui.NewSignal(false)
	stopTimer := func() {}
	ui.OnCleanup(func() { stopTimer() })
	ui.Watch(a.drawerOpen.Get, func(open, _ bool) {
		stopTimer()
		if open {
			shown.Set(true)
			stopTimer = c.After(0, func() {
				if a.drawerOpen.Peek() {
					in.Set(true)
				}
			})
			return
		}
		dragging.Set(false)
		dragX.Set(0)
		in.Set(false)
		if shown.Peek() {
			stopTimer = c.After(350*time.Millisecond, func() {
				if !a.drawerOpen.Peek() {
					shown.Set(false)
				}
			})
		}
	})
	drawerW := func() float32 {
		if w := c.Size().Get().Width; w > 0 {
			return min(drawerMaxW, w*0.84)
		}
		return drawerMaxW
	}
	ui.Show(shown, func() {
		a.drawerOverlayLayer(c, safe, in, dragX, dragging, drawerW)
	})
}

func (a *App) drawerOverlayLayer(
	c *ui.Context, safe ui.Reader[ui.Insets],
	in *ui.Signal[bool], dragX *ui.Signal[float32], dragging *ui.Signal[bool],
	drawerW func() float32,
) {
	transition := func() *ui.Transition {
		if dragging.Get() {
			return nil
		}
		return &ui.Transition{Animation: ui.Snappy, Pose: true, Opacity: true}
	}
	ui.Overlay(func() {
		ui.Box().
			IgnoreInput(func() bool { return !a.drawerOpen.Get() }).
			AccessHidden(func() bool { return !a.drawerOpen.Get() }).
			OverlayShortcut(0, ui.KeyEscape, func() { a.drawerOpen.Set(false) }).
			Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			).Children(func() {
			// 关闭瞬间通过 Hidden 立即解除 layerModal，让退场动画不阻塞底层点击与焦点。
			ui.Box().Hidden(func() bool { return !a.drawerOpen.Get() }).Modal()
			ui.ButtonBase().Label("关闭会话列表").
				OnClick(func() { a.drawerOpen.Set(false) }).
				Style(s.Dynamic(func() s.Attr {
					w := max(drawerW(), 1)
					alpha := float32(0)
					if in.Get() {
						alpha = max(0, 1+dragX.Get()/w)
					}
					return s.Of(
						s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						s.Background(kit.TokenOverlayBackdrop), s.Opacity(alpha),
						ui.Animate(transition()),
					)
				}))

			// 左侧抽屉面板（Overlay 占全屏，显式适配上下 SafeArea）。
			panel := ui.Column().Style(s.Dynamic(func() s.Attr {
				w := drawerW()
				x := dragX.Get()
				if !in.Get() {
					x = -w
				}
				return s.Of(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0),
					s.Width(w), s.Background(s.Palette.Surface),
					s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.TokenBorderSubtle),
					kit.PopoverShadowAttr, s.X(x), s.Scale(1), ui.Animate(transition()),
				)
			}))
			a.bindDrawerDrag(c, panel, drawerW, dragX, dragging)
			panel.Children(func() {
				ui.Box().Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Height(safe.Get().Top+kit.Space2), s.NoShrink(true))
				}))
				a.drawerEntries()
				a.drawerSessionList()
				a.drawerFooter(safe)
			})
		})
	})
}

type drawerDragSample struct {
	t time.Time
	x float32
}

func (a *App) bindDrawerDrag(
	c *ui.Context, panel ui.Element, drawerW func() float32,
	dragX *ui.Signal[float32], dragging *ui.Signal[bool],
) {
	var startX float32
	var samples [4]drawerDragSample
	var n int
	record := func(now time.Time, x float32) {
		copy(samples[1:], samples[:len(samples)-1])
		samples[0] = drawerDragSample{t: now, x: x}
		n = min(n+1, len(samples))
	}
	velocity := func(now time.Time) float32 {
		if n < 2 || now.Sub(samples[0].t) > 80*time.Millisecond {
			return 0
		}
		last, first := samples[0], samples[0]
		for i := 1; i < n; i++ {
			if now.Sub(samples[i].t) > 100*time.Millisecond {
				break
			}
			first = samples[i]
		}
		if dt := float32(last.t.Sub(first.t).Seconds()); dt > 0 {
			return (last.x - first.x) / dt
		}
		return 0
	}
	panel.DragAxis(s.Horizontal).OnPointer(func(ev ui.PointerEvent) {
		now := c.Now()
		w := drawerW()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			startX, n = ev.Window.X-dragX.Peek(), 0
			record(now, ev.Window.X)
			dragging.Set(true)
		case ui.PointerMove:
			if !dragging.Peek() {
				return
			}
			record(now, ev.Window.X)
			dragX.Set(min(float32(0), max(-w, ev.Window.X-startX)))
		case ui.PointerRelease, ui.PointerCancel:
			if !dragging.Peek() {
				return
			}
			dx := dragX.Peek()
			v := velocity(now)
			dragging.Set(false)
			dragX.Set(0)
			if ev.Kind == ui.PointerRelease && (dx < -w*0.32 || v < -420) {
				a.drawerOpen.Set(false)
			}
		}
	})
}

// drawerEntries 复刻桌面端侧栏顶部固定入口：图标与下方会话行左缘对齐，搜索跳转独立全屏页。
func (a *App) drawerEntries() {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(0, kit.Space2, kit.Space2, kit.Space2),
		s.Gap(kit.Space1/2), s.NoShrink(true),
	).Children(func() {
		drawerEntryButton(kit.PlusIcon, "新建会话", true, func() {
			a.startBlankSession(a.preferredWorkspace(), "")
		})
		drawerEntryButton(kit.SearchIcon, "搜索", false, a.openSearch)
	})
}

func drawerEntryButton(icon *ui.SVG, label string, primary bool, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(s.Fill), s.MinHeight(mDrawerRowH), s.Padding(kit.Space1+2, kit.Space3),
		s.Radius(kit.RadiusMD), s.Direction(s.Horizontal),
		s.Justify(s.Start), s.Align(s.Center), s.Gap(kit.Space2+2),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		slotStyle := s.Of(
			s.Width(mSlotIconBox), s.Height(mSlotIconBox), s.NoShrink(true),
			s.Radius(mSlotIconBox/2), s.Justify(s.Center), s.Align(s.Center),
		)
		iconSize := float32(mIconMD)
		iconColor := s.Palette.TextMuted
		if primary {
			slotStyle = s.Of(slotStyle, s.Background(kit.TokenFillHover))
			iconSize = mIconSM
			iconColor = s.Palette.Text
		}
		ui.Row().Style(slotStyle).Children(func() {
			ui.Icon(icon).Style(s.FontSize(iconSize), s.TextColor(iconColor))
		})
		ui.Text(label).Style(s.FontSize(mUISize), s.SingleLine(true), s.Grow(1))
	})
}

func (a *App) drawerSessionList() {
	ui.ScrollView().
		PullToRefresh(a.sessionsRefreshing, a.refreshSessions).
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
		Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space1, kit.Space2, kit.Space4, kit.Space2),
				s.Gap(kit.Space2+2),
			).Children(func() {
				a.sessionsListContent()
			})
		})
}

func (a *App) drawerFooter(safe ui.Reader[ui.Insets]) {
	ui.Column().Style(s.Dynamic(func() s.Attr {
		return s.Of(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(kit.Space2, kit.Space2, max(kit.Space2, safe.Get().Bottom), kit.Space2),
		)
	})).Children(func() {
		ui.ButtonBase().OnClick(a.openSettings).Label("设置").Style(
			s.Width(s.Fill), s.MinHeight(mRowHeight), s.Padding(0, kit.Space3),
			s.Radius(kit.RadiusMD), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(kit.Space2+2),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
		).Children(func() {
			ui.Row().Style(
				s.Width(mSlotIconBox), s.Height(mSlotIconBox), s.NoShrink(true),
				s.Justify(s.Center), s.Align(s.Center),
			).Children(func() {
				ui.Icon(kit.SettingsIcon).Style(
					s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted),
				)
			})
			ui.Text("设置").Style(s.Grow(1), s.FontSize(mUISize))
			ui.Dynamic(func() {
				a.connRev.Get()
				dotColor := a.connStatusDotColor()
				ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1+2), s.NoShrink(true)).Children(func() {
					ui.Box().Style(
						s.Width(kit.StatusDotSize+1), s.Height(kit.StatusDotSize+1),
						s.Radius((kit.StatusDotSize+1)/2), s.Background(dotColor),
					)
					ui.Text(a.connStatusText()).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.NoWrap(true),
					)
				})
			})
		})
	})
}

func (a *App) sessionsListContent() {
	ui.Dynamic(func() {
		a.sessionsRev.Get()
		if a.sessionsLoading && len(a.sessions) == 0 {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space6), s.Align(s.Center), s.Gap(kit.Space2),
			).Children(func() {
				loading.Ring(loading.Options{Size: mIconMD, Color: s.Palette.TextMuted})
				ui.Text("载入中…").Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				)
			})
			return
		}
		if a.sessionsErr != "" && len(a.sessions) == 0 {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space4), s.Align(s.Center), s.Gap(kit.Space3),
			).Children(func() {
				ui.Text(a.sessionsErr).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
				)
				ui.Button("重试").OnClick(a.refreshSessions).
					Style(s.Height(mInputHeight), s.Padding(0, kit.Space4), s.FontSize(mUISize))
			})
			return
		}
		groups := a.groupedSessions()
		if len(groups) == 0 {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space6, kit.Space3),
				s.Align(s.Center),
			).Children(func() {
				ui.Text("暂无会话").Style(s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted))
			})
			return
		}
		showAgents := a.hasExternalAgents() || hasExternalSession(a.sessions)
		selectedID := ""
		if ch := a.currentSig.Get(); ch != nil {
			selectedID = ch.id
		}
		for _, g := range groups {
			collapsed := a.collapsedGroups.Has(g.cwd)
			expanded := a.expandedGroups.Has(g.cwd)
			a.drawerWorkspaceGroup(g, showAgents, collapsed, expanded, selectedID)
		}
	})
}

func hasExternalSession(list []protocol.SessionInfo) bool {
	for _, info := range list {
		if info.AgentID != "" {
			return true
		}
	}
	return false
}

func (a *App) drawerWorkspaceGroup(
	g workspaceGroup, showAgents, collapsed, expanded bool, selectedID string,
) {
	cwd := g.cwd
	groupTitle := cmp.Or(g.title, kit.DirShortName(cwd))
	title := groupTitle
	if collapsed {
		title += " · " + strconv.Itoa(len(g.sessions))
	}
	ui.Column().Key(cwd).Style(s.Width(s.Fill), s.Gap(kit.Space1/2)).Children(func() {
		ui.ButtonBase().Label("切换分组 "+groupTitle).
			OnClick(func() { a.collapsedGroups.Toggle(cwd) }).
			OnLongPress(func() { a.openGroupMenu(g, collapsed) }).
			Style(
				s.Width(s.Fill), s.MinHeight(mGroupHeaderH), s.Padding(kit.Space1, kit.Space3),
				s.Radius(kit.RadiusSM), s.Direction(s.Horizontal),
				s.Align(s.Center), s.Gap(kit.Space2),
				s.Hover(s.Background(kit.TokenFillHover)),
				s.Pressed(s.Background(kit.TokenFillPressed)),
			).Children(func() {
			ui.Text(title).Style(
				s.FontSize(mCaptionSize), s.FontWeight(s.Bold),
				s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
			)
			ui.Icon(kit.ChevronIcon).Style(
				s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
				kit.ChevronAnimAttr,
				s.Rotate(func() float32 {
					if !collapsed {
						return 90
					}
					return 0
				}),
			)
		})
		if collapsed {
			return
		}
		list := kit.VisibleGroupSessions(g.sessions, selectedID, expanded)
		for _, info := range list {
			a.sessionRow(info, showAgents)
		}
		if len(g.sessions) > kit.GroupSessionLimit {
			hidden := len(g.sessions) - len(list)
			label := "收起"
			if !expanded && hidden > 0 {
				label = fmt.Sprintf("显示更多（%d）", hidden)
			}
			ui.ButtonBase().Label(label).OnClick(func() {
				a.expandedGroups.Toggle(cwd)
			}).Style(
				s.Width(s.Fill), s.MinHeight(mCompactBtnH), s.Padding(kit.Space1, kit.Space3),
				s.Radius(kit.RadiusMD), s.Justify(s.Start), s.Align(s.Center),
				s.Hover(s.Background(kit.TokenFillHover)),
				s.Pressed(s.Background(kit.TokenFillPressed)),
			).Children(func() {
				ui.Text(label).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted))
			})
		}
	})
}

func (a *App) sessionRow(info protocol.SessionInfo, showAgents bool) {
	title := cmp.Or(strings.TrimSpace(info.Title), "新会话")
	isActive := func() bool {
		ch := a.currentSig.Get()
		return ch != nil && ch.id == info.SessionID
	}
	ui.ButtonBase().Key(info.SessionID).
		OnClick(func() { a.openSessionInfo(info) }).
		OnLongPress(func() { a.openSessionMenu(info) }).
		Label(title).
		Style(
			s.Width(s.Fill), s.MinHeight(mDrawerRowH), s.Padding(kit.Space2, kit.Space3),
			s.Radius(kit.RadiusMD), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(kit.Space2),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
			s.When(isActive, kit.SelectedFillStyle),
		).Children(func() {
		if showAgents {
			ui.Icon(kit.AgentIcon(info.AgentID, info.AgentName)).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		}
		ui.Text(title).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mUISize), s.SingleLine(true),
		)
		a.drawerSessionTrail(info)
	})
}

func (a *App) drawerSessionTrail(info protocol.SessionInfo) {
	type trailKind uint8
	const (
		trailTime trailKind = iota
		trailRunning
		trailError
		trailUnread
	)
	kind := func() trailKind {
		a.sessionsRev.Get()
		if ch := a.chats[info.SessionID]; ch != nil {
			ch.runSig.Get()
			ch.rev.Get()
			if ch.ready {
				if ch.run.Running {
					return trailRunning
				}
			} else if info.Running {
				return trailRunning
			}
			if ch.err != "" {
				return trailError
			}
			if ch.unread {
				return trailUnread
			}
			return trailTime
		}
		if info.Running {
			return trailRunning
		}
		return trailTime
	}
	ui.DynamicOn(kind, func(k trailKind) {
		switch k {
		case trailRunning:
			loading.Pulse(loading.Options{Size: mRunningSize, Color: s.Palette.TextMuted}).Label("运行中")
		case trailError:
			kit.StatusDot(mRunningSize, s.Palette.Danger)
		case trailUnread:
			kit.StatusDot(mRunningSize, s.Palette.Accent)
		default:
			if !info.UpdatedAt.IsZero() {
				ui.Text(func() string {
					a.clockTick.Get()
					return kit.Ago(info.UpdatedAt)
				}).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoShrink(true),
				)
			}
		}
	})
}

func (a *App) reconnectBanner() {
	msg := cmp.Or(a.connErr, "连接已断开")
	actionLabel := "重新连接"
	action := a.connectCurrent
	if a.authRevoked {
		actionLabel = "重新配对"
		action = a.openSettings
	}
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(kit.Space2+2, kit.Space4),
		s.Background(kit.BannerBg(s.Palette.Warning)),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(kit.Space2),
		s.NoShrink(true),
	).Children(func() {
		ui.Text(msg).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize), s.TextColor(s.Palette.Text),
		)
		ui.Button(actionLabel).OnClick(action).
			Style(s.Height(mCompactBtnH), s.Padding(0, kit.Space3), s.FontSize(mCaptionSize))
	})
}

// actionMenuSheet 以 Atlas 统一卡片风格展示长按菜单与顶栏会话操作菜单。
func (a *App) actionMenuSheet() {
	uimobile.Sheet(a.menuOpen, uimobile.SheetOptions{
		DetentsFunc: func() []float32 {
			a.menuRev.Get()
			h := float32(0.24) + float32(len(a.menuActions))*0.075
			if a.menuSubtitle != "" {
				h += 0.03
			}
			return []float32{min(max(h, 0.30), 0.72)}
		},
		Label: "操作菜单",
	}, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space3, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space3),
			).Children(func() {
				ui.Dynamic(func() {
					a.menuRev.Get()
					ui.Column().Style(
						s.Width(s.Fill), s.Gap(kit.Space1/2), s.Padding(0, kit.Space1),
					).Children(func() {
						if a.menuTitle != "" {
							ui.Text(a.menuTitle).Style(
								s.FontSize(mHeadingSize), s.FontWeight(s.Semibold),
								s.SingleLine(true),
							)
						}
						if a.menuSubtitle != "" {
							ui.Text(a.menuSubtitle).Style(
								s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
								s.SingleLine(true),
							)
						}
					})
					ui.Column().Style(mCardGroupStyle).Children(func() {
						for i, act := range a.menuActions {
							if i > 0 {
								ui.Divider()
							}
							a.renderMenuActionRow(i, act)
						}
					})
				})
			})
		})
	})
}

func (a *App) renderMenuActionRow(idx int, act menuAction) {
	iconColor := s.Palette.TextMuted
	textColor := s.Palette.Text
	if act.danger {
		iconColor = s.Palette.Danger
		textColor = s.Palette.Danger
	}
	ui.ButtonBase().Key(fmt.Sprintf("menu-%d-%s", idx, act.label)).
		Label(act.label).
		OnClick(func() {
			a.menuOpen.Set(false)
			if act.onTap != nil {
				act.onTap()
			}
		}).Style(mSheetRowStyle).Children(func() {
		if act.icon != nil {
			ui.Icon(act.icon).Style(
				s.FontSize(mIconMD), s.TextColor(iconColor), s.NoShrink(true),
			)
		}
		ui.Text(act.label).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mUISize),
			s.TextColor(textColor), s.SingleLine(true),
		)
	})
}

func (a *App) renameSheet() {
	c := ui.Current()
	uimobile.Sheet(a.renameOpen, uimobile.SheetOptions{
		Detents: []float32{0.38},
	}, func() {
		var inputEl ui.Element
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space4, kit.Space4, kit.Space6, kit.Space4),
			s.Gap(kit.Space3),
		).Children(func() {
			ui.Text("重命名会话").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
			ui.TextInput(a.renameInput).
				Placeholder("输入新标题").
				OnSubmit(a.submitRename).
				Style(s.Width(s.Fill), s.Height(mButtonHeight), s.FontSize(mUISize)).
				Ref(&inputEl)
			ui.Show(func() bool { return a.renameErr.Get() != "" }, func() {
				ui.Text(a.renameErr).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
				)
			})
			ui.PrimaryButton("保存").
				Disabled(a.renameBusy).
				OnClick(a.submitRename).
				Style(s.Width(s.Fill), s.Height(mButtonHeight), s.FontSize(mUISize))
		})
		ui.Effect(func() {
			if a.renameOpen.Get() {
				c.Post(func() {
					if a.renameOpen.Peek() && inputEl.Valid() {
						inputEl.Focus()
					}
				})
			}
		})
	})
}

func (a *App) deleteConfirmSheet() {
	uimobile.Sheet(a.deleteConfirmOpen, uimobile.SheetOptions{
		Detents: []float32{0.34},
		Label:   "确认删除会话",
	}, func() {
		ui.Dynamic(func() {
			a.deleteConfirmRev.Get()
			removeOnly := a.deleteConfirmRemoveOnly
			title := "删除这个会话？"
			desc := "删除后无法恢复"
			action := "删除会话"
			if removeOnly {
				title = "从列表移除这个会话？"
				desc = "仅从 Atlas 侧栏移除记录，不会删除外部 Agent 侧的历史"
				action = "从列表移除"
			}
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space4, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space3),
			).Children(func() {
				ui.Text(title).Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.Text(desc).Style(s.FontSize(mBodySize), s.TextColor(s.Palette.TextMuted))
				ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
					ui.Button("取消").OnClick(func() { a.deleteConfirmOpen.Set(false) }).Style(
						s.Grow(1), s.NoShrink(false), s.Shrink(1),
						s.Height(mButtonHeight), s.FontSize(mUISize),
					)
					ui.Button(action).OnClick(func() {
						id := a.deleteConfirmID
						a.deleteConfirmOpen.Set(false)
						a.deleteSession(id, removeOnly)
					}).Style(
						s.Grow(1), s.NoShrink(false), s.Shrink(1),
						s.Height(mButtonHeight), s.FontSize(mUISize),
						s.Background(kit.TokenFillDangerSubtle), s.TextColor(s.Palette.Danger),
					)
				})
			})
		})
	})
}
