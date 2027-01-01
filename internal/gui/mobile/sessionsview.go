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

const drawerMaxW = 312

// disconnectedLanding 在未配对或尚未连上桌面端时呈现精简配对引导页，右上角可进入独立设置页。
func (a *App) disconnectedLanding() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.MinHeight(mTopBarHeight),
				s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space4),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
			).Children(func() {
				ui.Text("Atlas").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Bold))
				ui.ButtonBase().Label("设置").OnClick(a.openSettings).
					Style(mIconButtonStyle).Children(func() {
					ui.Icon(kit.SettingsIcon).Style(
						s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted),
					)
				})
			})
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(kit.Space6+kit.Space4, kit.Space4, kit.Space6, kit.Space4),
					s.Gap(kit.Space4),
				).Children(func() {
					a.remoteConnectionCard(true)
				})
			})
		})
}

// drawerOverlay 渲染从左边缘滑出的会话抽屉栏，支持在主页面向右滑动跟手拉出、
// 手指左滑跟手拖关、Esc 与点遮罩关闭，顶部与底部安全区自动留白。
func (a *App) drawerOverlay() {
	c := ui.Current()
	wFn := func() float32 {
		if w := c.Size().Get().Width; w > 0 {
			return min(drawerMaxW, w*0.84)
		}
		return drawerMaxW
	}
	canOpen := func() bool {
		return a.router.Path() == "/" && !a.booting &&
			(a.currentSig.Peek() != nil || a.connState == connConnected)
	}
	ui.DynamicOn(wFn, func(w float32) {
		mountSwipeDrawer(a.drawerOpen, w, false, a.leftDrawerPull, canOpen, func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
				s.Padding(kit.Space2, 0, 0, 0),
			).Children(func() {
				a.drawerEntries()
				a.sidebarControls()
				a.drawerSessionList()
				a.drawerFooter()
			})
		})
	})
}

// drawerEntries 复刻桌面端侧栏顶部固定入口：图标与下方会话行左缘对齐，搜索跳转独立全屏页；
// 启用外部 Agent 时长按「新建会话」可按指定 Agent 新建。
func (a *App) drawerEntries() {
	ui.Column().Style(
		s.Width(s.Fill), s.Padding(0, kit.Space2, kit.Space1, kit.Space2),
		s.NoShrink(true),
	).Children(func() {
		drawerEntryButton(kit.PlusIcon, "新建会话", true, func() {
			a.startBlankSession(a.preferredWorkspace(), "")
		}).OnLongPress(a.openNewSessionAgentMenu)
		drawerEntryButton(kit.SearchIcon, "搜索", false, a.openSearch)
	})
}

func drawerEntryButton(icon *ui.SVG, label string, primary bool, onClick func()) ui.Element {
	return ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Width(s.Fill), s.MinHeight(mDrawerRowH), s.Padding(kit.Space1, kit.Space2),
		s.Radius(kit.RadiusSM), s.Direction(s.Horizontal),
		s.Justify(s.Start), s.Align(s.Center), s.Gap(kit.Space2),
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
				s.Gap(kit.Space2),
			).Children(func() {
				a.sessionsListContent()
			})
		})
}

func (a *App) drawerFooter() {
	ui.Column().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(kit.Space2),
	).Children(func() {
		ui.ButtonBase().OnClick(a.openSettings).Label("设置").Style(
			s.Width(s.Fill), s.MinHeight(mDrawerRowH), s.Padding(kit.Space1, kit.Space2),
			s.Radius(kit.RadiusSM), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(kit.Space2),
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
			ui.DynamicOn(a.currentConnStatusKey, func(connStatusKey) {
				dotColor := a.connStatusDotColor()
				ui.Row().Style(
					s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true),
				).Children(func() {
					kit.InlineStatusDot(dotColor)
					ui.Text(a.connStatusText()).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.NoWrap(true),
					)
				})
			})
		})
	})
}

func (a *App) sessionsListContent() {
	c := ui.Current()
	mode := func() sessionsListMode { return a.currentSessionsListMode() }
	showLoading := delayedFlag(
		c, func() bool { return a.currentSessionsListMode() == modeLoading }, mLoadingDelay,
	)
	day := ui.NewMemo(func() string {
		a.clockTick.Get()
		return time.Now().Format(time.DateOnly)
	})
	groupsMemo := ui.NewMemoFunc(func() []kit.SidebarGroup {
		a.sessionsRev.Get()
		v := a.sidebar.Get()
		if v.Mode == kit.ByTime {
			day.Get()
		}
		return v.Groups(a.sessions, a.prefs.ProjectOrder, time.Now())
	}, nil)
	groupKeys := ui.NewMemoFunc(func() []string {
		gs := groupsMemo.Get()
		keys := make([]string, len(gs))
		for i, g := range gs {
			keys[i] = g.Key
		}
		return keys
	}, slices.Equal)

	ui.DynamicOn(mode, func(m sessionsListMode) {
		switch m {
		case modeLoading:
			ui.Show(showLoading, func() {
				ui.Box().Style(s.Width(s.Fill), mPageFadeAttr).Children(func() {
					kit.PanelLoadingSpinner("正在读取会话…", loading.Ring)
				})
			})
		case modeError:
			ui.Box().Style(s.Width(s.Fill), mPageFadeAttr).Children(func() {
				kit.PanelError("读取会话失败", func() string {
					a.sessionsRev.Get()
					return a.sessionsErr
				}, mBodySize, mCaptionSize, func() {
					mSegmentButton(
						kit.BtnSecondary, kit.RotateCCWIcon, "重试", false, a.refreshSessions,
					)
				})
			})
		case modeEmpty:
			ui.Box().Style(s.Width(s.Fill), mPageFadeAttr).Children(func() {
				kit.PanelEmpty(
					nil, "没有会话", "发送消息后，会话会列在这里", mIconLG, mBodySize, mCaptionSize, nil,
				)
			})
		case modeList:
			ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space2), mPageFadeAttr).Children(func() {
				ui.For(groupKeys, func(key string) string { return key }, func(key string) {
					a.drawerGroup(key, groupsMemo)
				})
				ui.Show(func() bool { return len(groupKeys.Get()) == 0 }, func() {
					a.drawerFilteredEmpty()
				})
				a.sessionsListErrorBar()
			})
		}
	})
}

func (a *App) drawerFilteredEmpty() {
	ui.DynamicOn(func() string {
		a.sessionsRev.Get()
		if filter := a.sidebar.Get().Filter; filter != "" {
			return filter
		}
		if kit.HasArchived(a.sessions) {
			return "archived-only"
		}
		return ""
	}, func(state string) {
		switch state {
		case "archived-only":
			kit.PanelEmpty(
				nil, "没有活跃会话", "所有会话均已归档", mIconLG, mBodySize, mCaptionSize,
				func() {
					mSegmentButton(kit.BtnSecondary, nil, "查看已归档", false, func() {
						a.setSidebarFilter(kit.FilterArchived)
					})
				},
			)
		case kit.FilterArchived:
			kit.PanelEmpty(
				nil, "没有已归档的会话", "", mIconLG, mBodySize, mCaptionSize,
				func() {
					mSegmentButton(kit.BtnSecondary, nil, "返回全部会话", false, func() {
						a.setSidebarFilter("")
					})
				},
			)
		default:
			kit.PanelEmpty(
				nil, "没有符合条件的会话", "", mIconLG, mBodySize, mCaptionSize,
				func() {
					mSegmentButton(kit.BtnSecondary, nil, "清除筛选", false, func() {
						a.setSidebarFilter("")
					})
				},
			)
		}
	})
}

type sessionsListMode uint8

const (
	modeLoading sessionsListMode = iota
	modeError
	modeEmpty
	modeList
)

func (a *App) currentSessionsListMode() sessionsListMode {
	a.sessionsRev.Get()
	switch {
	case a.sessionsLoading && len(a.sessions) == 0:
		return modeLoading
	case a.sessionsErr != "" && len(a.sessions) == 0:
		return modeError
	case len(a.sessions) == 0:
		return modeEmpty
	default:
		return modeList
	}
}

func (a *App) sessionsListErrorBar() {
	ui.Show(func() bool {
		a.sessionsRev.Get()
		return a.sessionsErr != ""
	}, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2),
			s.Padding(kit.Space2, kit.Space3),
		).Children(func() {
			ui.Text(func() string {
				a.sessionsRev.Get()
				return "读取会话列表失败：" + a.sessionsErr
			}).Style(
				s.Grow(1), s.MinWidth(0),
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
			)
			mCompactButton(kit.BtnGhost, kit.RotateCCWIcon, "重试", false, a.refreshSessions).
				Style(s.NoShrink(true))
		})
	})
}

func (a *App) drawerGroup(key string, groups *ui.Memo[[]kit.SidebarGroup]) {
	findGroup := func() kit.SidebarGroup {
		for _, g := range groups.Get() {
			if g.Key == key {
				return g
			}
		}
		return kit.SidebarGroup{}
	}
	open := ui.NewSignal(!a.collapsedFor(a.sidebar.Peek()).PeekHas(key))
	ui.Watch(func() bool {
		return !a.collapsedFor(a.sidebar.Get()).Has(key)
	}, func(want, _ bool) { open.Set(want) })
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(kit.Space1/2)).Children(func() {
		ui.DynamicOn(func() bool { return findGroup().Title != "" }, func(hasTitle bool) {
			if !hasTitle {
				a.drawerGroupRows(findGroup)
				return
			}
			co := ui.CollapsibleBase(open)
			a.drawerGroupTrigger(co.Trigger, key, open, findGroup)
			co.Panel(func(panel ui.Element) {
				panel.Style(s.NoShrink(true), s.Gap(kit.Space1/2), kit.CollapsiblePanelAttr)
				a.drawerGroupRows(findGroup)
			})
		})
	})
}

func (a *App) drawerGroupTrigger(
	trigger ui.Element, key string, open *ui.Signal[bool], findGroup func() kit.SidebarGroup,
) {
	headerText := func() string {
		g := findGroup()
		if !open.Get() {
			return g.Title + " · " + strconv.Itoa(len(g.Infos))
		}
		return g.Title
	}
	trigger.Label(func() string { return "切换分组 " + findGroup().Title }).
		OnChange(func() { a.setGroupCollapsed(key, !open.Peek()) }).
		OnLongPress(func() { a.openGroupMenu(findGroup(), !open.Peek()) }).
		Style(
			s.Width(s.Fill), s.MinHeight(mGroupHeaderH), s.Padding(kit.Space1, kit.Space2),
			s.Radius(kit.RadiusSM), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(kit.Space2),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
		).Children(func() {
		ui.Text(headerText).Style(
			s.FontSize(mCaptionSize), s.FontWeight(s.Bold),
			s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0),
		)
		ui.Show(func() bool { return !open.Get() }, func() {
			ui.Dynamic(func() { collapsedSummary(findGroup()) })
		})
		ui.Icon(kit.ChevronIcon).Style(
			s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted),
			kit.ChevronAnimAttr,
			s.Rotate(func() float32 {
				if open.Get() {
					return 90
				}
				return 0
			}),
		)
	})
}

func (a *App) drawerGroupRows(findGroup func() kit.SidebarGroup) {
	pages := ui.NewSignal(0)
	visibleIDs := ui.NewMemoFunc(func() []string {
		g := findGroup()
		selectedID := ""
		if ch := a.currentSig.Get(); ch != nil {
			selectedID = ch.id
		}
		list := kit.SidebarPage(g.Infos, selectedID, pages.Get())
		ids := make([]string, len(list))
		for i, info := range list {
			ids[i] = info.SessionID
		}
		return ids
	}, slices.Equal)
	ui.For(visibleIDs, func(id string) string { return id }, func(id string) {
		a.sessionRow(id)
	})
	canMore := func() bool {
		return len(findGroup().Infos) > len(visibleIDs.Get())
	}
	canCollapse := func() bool {
		return pages.Get() > 0 && len(findGroup().Infos) > kit.GroupSessionLimit
	}
	ui.Show(func() bool { return canMore() || canCollapse() }, func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Show(canMore, func() {
				label := func() string {
					if hidden := len(findGroup().Infos) - len(visibleIDs.Get()); hidden > 0 {
						return fmt.Sprintf("显示更多（%d）", hidden)
					}
					return "显示更多"
				}
				mCompactButton(kit.BtnGhost, nil, label, false, func() { bump(pages) })
			})
			ui.Show(canCollapse, func() {
				mCompactButton(kit.BtnGhost, nil, "收起", false, func() { pages.Set(0) })
			})
		})
	})
}

func (a *App) sessionRow(id string) {
	infoFn := func() (protocol.SessionInfo, bool) {
		a.sessionsRev.Get()
		return a.findSessionInfo(id)
	}
	titleFn := func() string {
		info, _ := infoFn()
		return cmp.Or(strings.TrimSpace(info.Title), "新会话")
	}
	detailFn := func() string {
		info, ok := infoFn()
		if !ok {
			return ""
		}
		return a.sidebar.Get().Detail(info)
	}
	isActive := func() bool {
		ch := a.currentSig.Get()
		return ch != nil && ch.id == id
	}
	type agentIconKey struct {
		show      bool
		agentID   string
		agentName string
	}
	agentIconFn := func() agentIconKey {
		info, ok := infoFn()
		if !ok || !(a.hasExternalAgents() || kit.HasExternalSession(a.sessions)) {
			return agentIconKey{}
		}
		return agentIconKey{show: true, agentID: info.AgentID, agentName: info.AgentName}
	}
	ui.ButtonBase().Key(id).
		OnClick(func() {
			if info, ok := a.findSessionInfo(id); ok {
				a.openSessionInfo(info)
			}
		}).
		OnLongPress(func() {
			if info, ok := a.findSessionInfo(id); ok {
				a.openSessionMenu(info)
			}
		}).
		Label(titleFn).
		Style(
			s.Width(s.Fill), s.MinHeight(mDrawerRowH), s.Padding(kit.Space3/2, kit.Space2),
			s.Radius(kit.RadiusSM), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(kit.Space2),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
			s.When(isActive, kit.SelectedFillStyle),
		).Children(func() {
		ui.DynamicOn(agentIconFn, func(k agentIconKey) {
			if !k.show {
				return
			}
			ui.Icon(kit.AgentIcon(k.agentID, k.agentName)).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				s.When(isActive, s.TextColor(s.Palette.Text)),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(titleFn).Style(s.FontSize(mUISize), s.SingleLine(true))
			ui.Show(func() bool { return detailFn() != "" }, func() {
				ui.Text(detailFn).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			})
		})
		ui.Dynamic(func() {
			if info, ok := infoFn(); ok {
				a.drawerSessionTrail(info)
			}
		})
	})
}

func (a *App) drawerSessionTrail(info protocol.SessionInfo) {
	switch {
	case info.Running:
		loading.Pulse(loading.Options{
			Size: mRunningSize, Color: s.Palette.TextMuted,
		}).Label("运行中")
	case info.Failed:
		kit.StatusDot(mRunningSize, s.Palette.Danger).Label("异常")
	case info.Unread:
		kit.StatusDot(mRunningSize, s.Palette.Accent).Label("未读")
	case !info.UpdatedAt.IsZero():
		ui.Text(func() string {
			a.clockTick.Get()
			return kit.Ago(info.UpdatedAt)
		}).Style(
			s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoShrink(true),
		)
	}
}

func (a *App) reconnectBanner() {
	msg := cmp.Or(a.connErr, "连接已断开")
	actionLabel := "重新连接"
	action := a.connectCurrent
	if a.connState == connConnecting {
		msg = "正在连接桌面端…"
		actionLabel = "连接中…"
	} else if a.authRevoked {
		actionLabel = "重新配对"
		action = a.openSettings
	}
	disabled := a.connState == connConnecting
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4),
		s.Background(kit.BannerBg(s.Palette.Warning)),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.TokenBorderSubtle),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(kit.Space2),
		s.NoShrink(true),
	).Children(func() {
		ui.Text(msg).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(mCaptionSize), s.TextColor(s.Palette.Text),
		)
		mCompactButton(kit.BtnSecondary, nil, actionLabel, disabled, action).Style(s.NoShrink(true))
	})
}

// actionMenuSheet 以 Atlas 统一固定顶栏与圆角卡片风格展示长按菜单与顶栏会话操作菜单。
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
		titleFn := func() string {
			a.menuRev.Get()
			return cmp.Or(a.menuTitle, "操作")
		}
		subtitleFn := func() string {
			a.menuRev.Get()
			return a.menuSubtitle
		}
		sheetScaffold(titleFn, subtitleFn, nil, func() {
			ui.Dynamic(func() {
				a.menuRev.Get()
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
}

func (a *App) renderMenuActionRow(idx int, act menuAction) {
	iconColor := s.Palette.TextMuted
	textColor := s.Palette.Text
	if act.danger {
		iconColor = s.Palette.Danger
		textColor = s.Palette.Danger
	}
	btn := ui.ButtonBase().Key(fmt.Sprintf("menu-%d-%s", idx, act.label)).
		Label(act.label)
	if act.disabled != nil {
		btn.Disabled(act.disabled)
	}
	btn.OnClick(func() {
		if !a.menuOpen.Peek() {
			return
		}
		a.menuOpen.Set(false)
		if act.onTap != nil {
			act.onTap()
		}
	}).Style(mSheetRowStyle, s.Disabled(s.Opacity(kit.DisabledAlpha))).Children(func() {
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
		Label:   "重命名会话",
	}, func() {
		var inputEl ui.Element
		hasErr := func() bool { return a.renameErr.Get() != "" }
		saveDisabled := func() bool {
			a.connRev.Get()
			return a.renameBusy.Get() || a.client == nil
		}
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4, kit.Space6, kit.Space4),
			s.Gap(kit.Space3),
		).Children(func() {
			ui.Text("重命名会话").Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
			mTextField("m-rename-input", a.renameInput, "输入新标题", hasErr).
				ReturnKey(ui.ReturnDone).
				OnSubmit(a.submitRename).
				Style(s.Width(s.Fill)).
				Ref(&inputEl)
			ui.Show(hasErr, func() {
				ui.Text(a.renameErr).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger),
				)
			})
			mButton(kit.BtnPrimary, nil, "保存", saveDisabled, a.submitRename).
				Style(s.Width(s.Fill))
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
				s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4, kit.Space6, kit.Space4),
				s.Gap(kit.Space3),
			).Children(func() {
				ui.Text(title).Style(s.FontSize(mHeadingSize), s.FontWeight(s.Semibold))
				ui.Text(desc).Style(s.FontSize(mBodySize), s.TextColor(s.Palette.TextMuted))
				ui.Row().Style(s.Width(s.Fill), s.Gap(kit.Space2)).Children(func() {
					equalHalf := s.Of(
						s.Grow(1), s.Basis(0), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
					)
					mButton(kit.BtnSecondary, nil, "取消", false, func() {
						a.deleteConfirmOpen.Set(false)
					}).AutoFocus().Style(equalHalf)
					mButton(kit.BtnDanger, nil, action, false, func() {
						id := a.deleteConfirmID
						a.deleteConfirmOpen.Set(false)
						a.deleteSession(id, removeOnly)
					}).Style(equalHalf)
				})
			})
		})
	})
}
