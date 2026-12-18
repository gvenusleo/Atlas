package mobile

import (
	"cmp"
	"fmt"
	"slices"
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

const (
	drawerMaxW       = 312
	drawerGroupLimit = 8 // 与桌面端侧栏一致，每组默认展示最近 8 条会话，其余收在「显示更多」后
)

// disconnectedLanding 在未配对或尚未连上桌面端时呈现精简配对引导页，右上角可进入独立设置页。
func (a *App) disconnectedLanding() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space4),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
			).Children(func() {
				ui.Text("Atlas").Style(s.FontSize(mHeadingSize+1), s.FontWeight(s.Bold))
				ui.ButtonBase().Label("设置").OnClick(func() { a.connectOpen.Set(true) }).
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

// drawerOverlay 渲染从左边缘滑出的会话抽屉栏，视觉结构与桌面端左侧边栏保持一致：
// 顶部「新建会话 / 搜索」入口、按目录分组的会话列表（每组 8 条+显示更多）与底部设置入口。
func (a *App) drawerOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	progress := ui.AnimateTo(func() float32 {
		if a.drawerOpen.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut})
	visible := ui.NewMemo(func() bool {
		return a.drawerOpen.Get() || progress.Get() > 0
	})
	drawerW := func() float32 {
		if w := c.Size().Get().Width; w > 0 {
			return min(drawerMaxW, w*0.84)
		}
		return drawerMaxW
	}

	ui.Show(visible, func() {
		ui.Overlay(func() {
			ui.Box().IgnoreInput(func() bool { return !a.drawerOpen.Get() }).Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			).Children(func() {
				ui.ButtonBase().Label("关闭会话列表").
					OnClick(func() { a.drawerOpen.Set(false) }).
					Style(
						s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						s.Background(kit.TokenOverlayBackdrop),
						ui.LiveOpacity(progress),
					)

				// 左侧抽屉面板（Overlay 占全屏，显式适配上下 SafeArea）。
				ui.Column().Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0),
					s.Left(func() float32 { return -drawerW() * (1 - progress.Get()) }),
					s.Width(drawerW), s.Background(s.Palette.Surface),
					s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.TokenBorderSubtle),
					kit.PopoverShadowAttr,
				).Children(func() {
					ui.Box().Style(s.Dynamic(func() s.Attr {
						return s.Of(s.Height(safe.Get().Top+kit.Space2), s.NoShrink(true))
					}))
					a.drawerEntries()
					a.drawerSessionList()
					a.drawerFooter(safe)
				})
			})
		})
	})
}

// drawerEntries 复刻桌面端侧栏顶部固定入口：图标与下方会话行左缘对齐，搜索按需展开。
func (a *App) drawerEntries() {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(0, kit.Space2, kit.Space2, kit.Space2),
		s.Gap(kit.Space1/2), s.NoShrink(true),
	).Children(func() {
		drawerEntryButton(kit.PlusIcon, "新建会话", true, func() {
			a.startBlankSession(a.preferredWorkspace(), "")
		})
		ui.Show(a.searchOpen, func() {
			ui.Row().Style(
				s.Width(s.Fill), s.Padding(kit.Space1, kit.Space1),
				s.Align(s.Center), s.Gap(kit.Space2),
			).Children(func() {
				ui.TextInput(a.searchQuery).
					Placeholder("搜索会话…").
					Style(s.Grow(1), s.MinWidth(0), s.Height(38), s.FontSize(mUISize))
				ui.ButtonBase().Label("取消搜索").OnClick(func() {
					a.searchQuery.Set("")
					a.searchOpen.Set(false)
				}).Style(
					s.Height(38), s.Padding(0, kit.Space2), s.Radius(kit.RadiusSM),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Hover(s.Background(kit.TokenFillHover)),
					s.Pressed(s.Background(kit.TokenFillPressed)),
				).Children(func() {
					ui.Text("取消").Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted))
				})
			})
		}, func() {
			drawerEntryButton(kit.SearchIcon, "搜索", false, func() {
				a.searchOpen.Set(true)
			})
		})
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
			s.Width(26), s.Height(26), s.NoShrink(true),
			s.Radius(13), s.Justify(s.Center), s.Align(s.Center),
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
		ui.ButtonBase().OnClick(func() {
			a.drawerOpen.Set(false)
			a.connectOpen.Set(true)
		}).Label("设置").Style(
			s.Width(s.Fill), s.MinHeight(mRowHeight), s.Padding(0, kit.Space3),
			s.Radius(kit.RadiusMD), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(kit.Space2+2),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
		).Children(func() {
			ui.Row().Style(
				s.Width(26), s.Height(26), s.NoShrink(true),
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
		q := a.searchQuery.Get()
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
					Style(s.Height(38), s.Padding(0, kit.Space4), s.FontSize(mUISize))
			})
			return
		}
		groups := a.filteredGroups(q)
		if len(groups) == 0 {
			msg := "暂无会话"
			if strings.TrimSpace(q) != "" {
				msg = "没有匹配的会话"
			}
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(kit.Space6, kit.Space3),
				s.Align(s.Center),
			).Children(func() {
				ui.Text(msg).Style(s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted))
			})
			return
		}
		showAgents := a.hasExternalAgents() || hasExternalSession(a.sessions)
		searching := strings.TrimSpace(q) != ""
		selectedID := ""
		if ch := a.currentSig.Get(); ch != nil {
			selectedID = ch.id
		}
		for _, g := range groups {
			collapsed := !searching && a.collapsedGroups.Has(g.cwd)
			expanded := searching || a.expandedGroups.Has(g.cwd)
			a.drawerWorkspaceGroup(g, showAgents, searching, collapsed, expanded, selectedID)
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

func visibleGroupSessions(g workspaceGroup, selectedID string, showAll bool) []protocol.SessionInfo {
	if len(g.sessions) <= drawerGroupLimit || showAll {
		return g.sessions
	}
	if selectedID == "" {
		return g.sessions[:drawerGroupLimit]
	}
	for _, info := range g.sessions[drawerGroupLimit:] {
		if info.SessionID == selectedID {
			return append(slices.Clone(g.sessions[:drawerGroupLimit]), info)
		}
	}
	return g.sessions[:drawerGroupLimit]
}

func (a *App) drawerWorkspaceGroup(
	g workspaceGroup, showAgents, searching, collapsed, expanded bool, selectedID string,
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
			Style(
				s.Width(s.Fill), s.MinHeight(34), s.Padding(kit.Space1, kit.Space3),
				s.Radius(kit.RadiusSM), s.Direction(s.Horizontal),
				s.Align(s.Center), s.Gap(kit.Space2),
				s.Hover(s.Background(kit.TokenFillHover)),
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
		list := visibleGroupSessions(g, selectedID, expanded)
		for _, info := range list {
			a.sessionRow(info, showAgents)
		}
		if !searching && len(g.sessions) > drawerGroupLimit {
			hidden := len(g.sessions) - len(list)
			label := "收起"
			if !expanded && hidden > 0 {
				label = fmt.Sprintf("显示更多（%d）", hidden)
			}
			ui.ButtonBase().Label(label).OnClick(func() {
				a.expandedGroups.Toggle(cwd)
			}).Style(
				s.Width(s.Fill), s.MinHeight(36), s.Padding(kit.Space1, kit.Space3),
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
	removeOnly := info.AgentID != "" && !info.Capabilities.Delete
	delLabel := "删除"
	if removeOnly {
		delLabel = "移除"
	}
	actions := make([]uimobile.SwipeAction, 0, 2)
	if info.AgentID == "" || info.Capabilities.Rename {
		actions = append(actions, uimobile.SwipeAction{
			Label: "重命名",
			Icon:  kit.PencilIcon,
			Color: s.Palette.Accent,
			OnTap: func() { a.openRenameSheet(info.SessionID, info.Title) },
		})
	}
	actions = append(actions, uimobile.SwipeAction{
		Label:       delLabel,
		Icon:        kit.TrashIcon,
		Color:       s.Palette.Danger,
		Destructive: true,
		OnTap:       func() { a.askDeleteSession(info.SessionID, removeOnly) },
	})
	rowContent := func() {
		isActive := func() bool {
			ch := a.currentSig.Get()
			return ch != nil && ch.id == info.SessionID
		}
		// uimobile.SwipeRow 默认以 Palette.Background 填充行底色；用全宽 Surface 容器覆盖，
		// 保证内置会话与外部会话在浅灰抽屉中底色一致，不出现白底块。
		ui.Box().Style(s.Width(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
			ui.ButtonBase().OnClick(func() { a.openSessionInfo(info) }).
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
		})
	}
	uimobile.SwipeRow(nil, uimobile.SwipeOptions{Trailing: actions}, rowContent).Key(info.SessionID)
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
			if ch.run.Running {
				return trailRunning
			}
			if ch.err != "" {
				return trailError
			}
			if ch.unread {
				return trailUnread
			}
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
		action = func() { a.connectOpen.Set(true) }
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
			Style(s.Height(34), s.Padding(0, kit.Space3), s.FontSize(mCaptionSize))
	})
}

func (a *App) renameSheet() {
	uimobile.Sheet(a.renameOpen, uimobile.SheetOptions{
		Detents: []float32{0.38},
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space4, kit.Space4, kit.Space6, kit.Space4),
			s.Gap(kit.Space3),
		).Children(func() {
			ui.Text("重命名会话").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
			ui.TextInput(a.renameInput).
				Placeholder("输入新标题").
				OnSubmit(a.submitRename).
				Style(s.Width(s.Fill), s.Height(mButtonHeight), s.FontSize(mUISize))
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
