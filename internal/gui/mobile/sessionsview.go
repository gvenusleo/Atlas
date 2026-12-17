package mobile

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) sessionsView() {
	c := ui.Current()
	safe := c.SafeArea()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).
		Children(func() {
			ui.Box().Style(s.Dynamic(func() s.Attr {
				return s.Of(s.Height(safe.Get().Top), s.NoShrink(true),
					s.Background(s.Palette.Background))
			}))
			uimobile.TopBar(uimobile.TopBarOptions{
				Title: "Atlas",
				Leading: func() {
					ui.ButtonBase().OnClick(func() { a.connectOpen.Set(true) }).
						Label("远程连接").
						Style(s.Padding(0, kit.Space2), s.Height(36), s.Radius(kit.RadiusSM),
							s.Align(s.Center), s.Justify(s.Center)).
						Children(func() { a.connStatusPill() })
				},
				Trailing: func() {
					ui.ButtonBase().OnClick(a.openNewSessionSheet).
						Label("新建会话").
						Style(s.Width(40), s.Height(36), s.Radius(kit.RadiusSM),
							s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							ui.Icon(kit.PlusIcon).Style(
								s.FontSize(kit.IconMD+2), s.TextColor(s.Palette.Accent),
							)
						})
				},
			})
			ui.Divider()
			ui.Dynamic(func() {
				a.connRev.Get()
				if a.connState != connConnected && len(a.sessions) == 0 {
					a.disconnectedLanding(safe)
					return
				}
				a.connectedSessionsBody(safe)
			})
		})
}

func (a *App) disconnectedLanding(safe ui.Reader[ui.Insets]) {
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Dynamic(func() s.Attr {
			return s.Of(
				s.Width(s.Fill),
				s.Padding(kit.Space6, kit.Space4, max(kit.Space6, safe.Get().Bottom), kit.Space4),
				s.Gap(kit.Space4),
			)
		})).Children(func() {
			ui.Column().Style(
				s.Padding(kit.Space5), s.Gap(kit.Space3),
				s.Radius(kit.RadiusLG), s.Background(s.Palette.Surface),
				s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
					ui.Icon(kit.PlugIcon).Style(
						s.FontSize(kit.IconMD+4), s.TextColor(s.Palette.Accent),
					)
					ui.Text("连接 Atlas 桌面端").Style(
						s.FontSize(kit.HeadingSize+1), s.FontWeight(s.Semibold),
					)
				})
				ui.Text("在桌面端「设置 → 通用 → 远程访问」中启用远程访问后，输入桌面端地址开始远程控制").Style(
					s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted),
				)
				ui.TextInput(a.urlInput).
					Placeholder("ws://192.168.1.10:3791/ws").
					OnSubmit(func() { a.connect(a.urlInput.Peek()) }).
					Style(s.Width(s.Fill))
				ui.Dynamic(func() {
					a.connRev.Get()
					if a.connErr != "" {
						ui.Text(a.connErr).Style(
							s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
						)
					}
					label := "连接桌面端"
					if a.connState == connConnecting {
						label = "连接中…"
					}
					ui.PrimaryButton(label).
						Disabled(a.connState == connConnecting).
						OnClick(func() { a.connect(a.urlInput.Peek()) }).
						Style(s.Width(s.Fill))
				})
			})
		})
	})
}

func (a *App) connectedSessionsBody(safe ui.Reader[ui.Insets]) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
		ui.Dynamic(func() {
			a.connRev.Get()
			if a.connState != connConnected {
				a.reconnectBanner()
			}
		})
		ui.Box().Style(s.Padding(kit.Space2, kit.Space4)).Children(func() {
			ui.TextInput(a.searchQuery).
				Placeholder("搜索会话或目录…").
				Style(s.Width(s.Fill))
		})
		ui.ScrollView().
			PullToRefresh(a.sessionsRefreshing, a.refreshSessions).
			Style(s.Grow(1), s.Width(s.Fill)).
			Children(func() {
				ui.Column().Style(s.Dynamic(func() s.Attr {
					return s.Of(
						s.Width(s.Fill),
						s.Padding(kit.Space2, 0, max(kit.Space5, safe.Get().Bottom), 0),
						s.Gap(kit.Space4),
					)
				})).Children(func() {
					a.sessionsListContent()
				})
			})
	})
}

func (a *App) sessionsListContent() {
	ui.Dynamic(func() {
		a.sessionsRev.Get()
		query := a.searchQuery.Get()
		if a.sessionsErr != "" {
			ui.Column().Style(
				s.Padding(kit.Space5, kit.Space4), s.Gap(kit.Space3), s.Align(s.Center),
			).Children(func() {
				ui.Text(a.sessionsErr).Style(
					s.FontSize(kit.UISize), s.TextColor(s.Palette.Danger),
				)
				ui.Button("重试").OnClick(a.refreshSessions)
			})
			return
		}
		if a.sessionsLoading && len(a.sessions) == 0 {
			ui.Box().Style(s.Padding(kit.Space6), s.Align(s.Center)).Children(func() {
				ui.Text("正在加载会话…").Style(
					s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted),
				)
			})
			return
		}
		groups := a.filteredGroups(query)
		if len(groups) == 0 {
			a.emptySessionsState(strings.TrimSpace(query) != "")
			return
		}
		for _, g := range groups {
			uimobile.Section(shortPath(g.cwd), func() {
				for i, info := range g.sessions {
					if i > 0 {
						ui.Divider()
					}
					a.sessionRow(info)
				}
			}).Key(g.cwd)
		}
	})
}

func (a *App) emptySessionsState(searching bool) {
	ui.Column().Style(s.Padding(kit.Space6, kit.Space4), s.Gap(kit.Space3), s.Align(s.Center)).
		Children(func() {
			if searching {
				ui.Text("没有匹配的会话").Style(
					s.FontSize(kit.BodySize), s.TextColor(s.Palette.TextMuted),
				)
				return
			}
			ui.Text("暂无会话").Style(
				s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold),
			)
			ui.Text("点击下方按钮在桌面端工作目录新建会话").Style(
				s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted),
			)
			ui.PrimaryButton("新建会话").OnClick(a.openNewSessionSheet)
		})
}

func (a *App) sessionRow(info protocol.SessionInfo) {
	item := info
	title := formatSessionTitle(item)
	subtitle := a.agentDisplayName(item.AgentID, item.AgentName)
	if !item.UpdatedAt.IsZero() {
		subtitle += " · " + item.UpdatedAt.Local().Format("01-02 15:04")
	}
	var actions []uimobile.SwipeAction
	if item.Capabilities.Rename {
		actions = append(actions, uimobile.SwipeAction{
			Label: "重命名",
			Icon:  kit.PencilIcon,
			Color: s.Palette.Accent,
			OnTap: func() { a.openRenameSheet(item.SessionID, item.Title) },
		})
	}
	if item.Capabilities.Delete {
		actions = append(actions, uimobile.SwipeAction{
			Label:       "删除",
			Icon:        kit.TrashIcon,
			Destructive: true,
			OnTap:       func() { a.deleteSession(item.SessionID) },
		})
	}
	row := func() {
		uimobile.ListRow(uimobile.RowOptions{
			Title:      title,
			Subtitle:   subtitle,
			Disclosure: true,
		}).OnClick(func() { a.openSessionInfo(item) })
	}
	if len(actions) > 0 {
		uimobile.SwipeRow(nil, uimobile.SwipeOptions{Trailing: actions}, row).Key(item.SessionID)
		return
	}
	ui.Box().Key(item.SessionID).Children(row)
}

func (a *App) reconnectBanner() {
	ui.Row().Style(
		s.Width(s.Fill), s.Padding(kit.Space2, kit.Space4), s.Gap(kit.Space2),
		s.Align(s.Center), s.Justify(s.SpaceBetween),
		s.Background(kit.BannerBg(s.Palette.Warning)),
	).Children(func() {
		msg := a.connErr
		if msg == "" {
			msg = "与桌面端的连接已断开"
		}
		ui.Text(msg).Style(
			s.Grow(1), s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Text), s.MaxLines(2),
		)
		ui.Button("重新连接").
			Disabled(a.connState == connConnecting).
			OnClick(func() {
				if a.serverURL != "" {
					a.connect(a.serverURL)
				} else {
					a.connectOpen.Set(true)
				}
			}).
			Style(s.NoShrink(true))
	})
}

func (a *App) newSessionSheet() {
	uimobile.Sheet(a.newSheetOpen, uimobile.SheetOptions{
		Detents: []float32{0.68, 0.92},
		Label:   "新建会话",
	}, func() {
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(
				s.Padding(kit.Space3, kit.Space4, kit.Space5, kit.Space4), s.Gap(kit.Space4),
			).Children(func() {
				ui.Text("新建会话").Style(
					s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold),
				)
				ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
					ui.Text("工作目录（桌面端路径）").Style(
						s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted),
					)
					ui.TextInput(a.newCwdInput).
						Placeholder("输入桌面端目录绝对路径").
						Style(s.Width(s.Fill))
					a.workspacePickerList()
				})
				a.agentPickerList()
				ui.Dynamic(func() {
					if msg := a.newErr.Get(); msg != "" {
						ui.Text(msg).Style(
							s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
						)
					}
				})
				ui.PrimaryButton(func() string {
					if a.newCreating.Get() {
						return "正在创建…"
					}
					return "创建会话"
				}).
					Disabled(a.newCreating).
					OnClick(a.createSession).
					Style(s.Width(s.Fill))
			})
		})
	})
}

func (a *App) workspacePickerList() {
	ui.Dynamic(func() {
		a.sessionsRev.Get()
		if len(a.workspaces) == 0 {
			return
		}
		ui.Column().Style(
			s.Background(s.Palette.Surface), s.Radius(kit.RadiusMD), s.Overflow(s.Clip),
		).Children(func() {
			for i, dir := range a.workspaces {
				if i > 0 {
					ui.Divider()
				}
				uimobile.ListRow(uimobile.RowOptions{
					Title:    shortPath(dir),
					Subtitle: dir,
					Trailing: func() {
						ui.Show(func() bool { return a.newCwdInput.Get() == dir }, func() {
							ui.Icon(kit.CheckIcon).Style(
								s.FontSize(kit.IconMD), s.TextColor(s.Palette.Accent),
							)
						})
					},
				}).OnClick(func() { a.newCwdInput.Set(dir) })
			}
		})
	})
}

func (a *App) agentPickerList() {
	ui.Dynamic(func() {
		a.sessionsRev.Get()
		if len(a.agents) <= 1 {
			return
		}
		ui.Column().Style(s.Gap(kit.Space2)).Children(func() {
			ui.Text("Agent").Style(s.FontSize(kit.UISize), s.TextColor(s.Palette.TextMuted))
			ui.Column().Style(
				s.Background(s.Palette.Surface), s.Radius(kit.RadiusMD), s.Overflow(s.Clip),
			).Children(func() {
				for i, ag := range a.agents {
					if i > 0 {
						ui.Divider()
					}
					uimobile.ListRow(uimobile.RowOptions{
						Title:    a.agentDisplayName(ag.ID, ag.Name),
						Subtitle: ag.Subscription,
						Trailing: func() {
							ui.Show(func() bool { return a.newAgentID.Get() == ag.ID }, func() {
								ui.Icon(kit.CheckIcon).Style(
									s.FontSize(kit.IconMD), s.TextColor(s.Palette.Accent),
								)
							})
						},
					}).OnClick(func() { a.newAgentID.Set(ag.ID) })
				}
			})
		})
	})
}

func (a *App) renameSheet() {
	uimobile.Sheet(a.renameOpen, uimobile.SheetOptions{
		Detents: []float32{0.42},
		Label:   "重命名会话",
	}, func() {
		ui.Column().Style(
			s.Padding(kit.Space3, kit.Space4, kit.Space5, kit.Space4), s.Gap(kit.Space3),
		).Children(func() {
			ui.Text("重命名会话").Style(s.FontSize(kit.HeadingSize), s.FontWeight(s.Semibold))
			ui.TextInput(a.renameInput).
				Placeholder("输入会话标题（留空可清除）").
				OnSubmit(a.submitRename).
				Style(s.Width(s.Fill))
			ui.Dynamic(func() {
				if msg := a.renameErr.Get(); msg != "" {
					ui.Text(msg).Style(
						s.FontSize(kit.CaptionSize), s.TextColor(s.Palette.Danger),
					)
				}
			})
			ui.PrimaryButton(func() string {
				if a.renameBusy.Get() {
					return "保存中…"
				}
				return "保存"
			}).
				Disabled(a.renameBusy).
				OnClick(a.submitRename).
				Style(s.Width(s.Fill))
		})
	})
}
