package mobile

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

const mInspectorEdgeHotW = 24

var mInspectorTabLabels = [2]string{"更改", "文件"}

// inspectorDrawerOverlay 渲染从会话右侧滑出的全宽工作区抽屉（承载更改与只读文件面板），
// 列表态整面可右滑关闭，详情态由顶栏与左缘热区触发右滑关闭以避免与代码横向滚动冲突。
func (a *App) inspectorDrawerOverlay() {
	c := ui.Current()
	safe := c.SafeArea()
	in := ui.NewSignal(false)
	shown := ui.NewSignal(false)
	dragX := ui.NewSignal[float32](0)
	dragging := ui.NewSignal(false)
	stopTimer := func() {}
	ui.OnCleanup(func() { stopTimer() })
	ui.Watch(a.inspectorOpen.Get, func(open, _ bool) {
		stopTimer()
		if open {
			shown.Set(true)
			stopTimer = c.After(0, func() {
				if a.inspectorOpen.Peek() {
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
				if !a.inspectorOpen.Peek() {
					shown.Set(false)
				}
			})
		}
	})
	drawerW := func() float32 {
		if w := c.Size().Get().Width; w > 0 {
			return w
		}
		return 390
	}
	ui.Show(shown, func() {
		a.inspectorDrawerLayer(c, safe, in, dragX, dragging, drawerW)
	})
}

func (a *App) inspectorDrawerLayer(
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
			IgnoreInput(func() bool { return !a.inspectorOpen.Get() }).
			AccessHidden(func() bool { return !a.inspectorOpen.Get() }).
			OverlayShortcut(0, ui.KeyEscape, a.handleInspectorEscape).
			Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			).Children(func() {
			ui.Box().Hidden(func() bool { return !a.inspectorOpen.Get() }).Modal()
			ui.ButtonBase().Label("关闭工作区面板").
				OnClick(a.closeInspector).
				Style(s.Dynamic(func() s.Attr {
					w := max(drawerW(), 1)
					alpha := float32(0)
					if in.Get() {
						alpha = max(0, 1-dragX.Get()/w)
					}
					return s.Of(
						s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						s.Background(kit.TokenOverlayBackdrop), s.Opacity(alpha),
						ui.Animate(transition()),
					)
				}))
			a.inspectorDrawerPanel(c, safe, in, dragX, dragging, drawerW, transition)
		})
	})
}

func (a *App) handleInspectorEscape() {
	if a.changeScopeOpen.Peek() {
		a.changeScopeOpen.Set(false)
		return
	}
	if a.changeOptionsOpen.Peek() {
		a.changeOptionsOpen.Set(false)
		return
	}
	if ch := a.current; ch != nil && ch.inspector != nil {
		ins := ch.inspector
		if a.inspectorTab.Peek() == mInspectorChangesTab && ins.selectedChange != "" {
			ins.selectedChange = ""
			bump(ins.rev)
			return
		}
		if a.inspectorTab.Peek() == mInspectorFilesTab && ins.activeFile != "" {
			ins.activeFile = ""
			bump(ins.rev)
			return
		}
	}
	a.closeInspector()
}

func (a *App) inspectorDrawerPanel(
	c *ui.Context, safe ui.Reader[ui.Insets],
	in *ui.Signal[bool], dragX *ui.Signal[float32], dragging *ui.Signal[bool],
	drawerW func() float32, transition func() *ui.Transition,
) {
	inDetail := ui.NewMemo(func() bool {
		ch := a.currentSig.Get()
		if ch == nil || ch.inspector == nil {
			return false
		}
		ch.inspector.rev.Get()
		if a.inspectorTab.Get() == mInspectorChangesTab {
			return ch.inspector.selectedChange != ""
		}
		return ch.inspector.activeFile != ""
	})
	panel := ui.Box().Style(s.Dynamic(func() s.Attr {
		w := drawerW()
		x := dragX.Get()
		if !in.Get() {
			x = w
		}
		return s.Of(
			s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0),
			s.Width(w), s.Background(s.Palette.Background),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(kit.TokenBorderSubtle),
			kit.PopoverShadowAttr, s.X(x), s.Scale(1), ui.Animate(transition()),
		)
	}))
	panel.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
				if ch == nil {
					return
				}
				ins := a.ensureInspector(ch)
				a.inspectorHeader(c, safe, ch, ins, drawerW, dragX, dragging)
				body := ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
				// 列表态允许整面右滑关闭；详情态禁用整面水平抢占，避免与横向代码滚动冲突。
				a.bindRightDrawerDrag(c, body, drawerW, dragX, dragging, func() bool {
					return !inDetail.Peek()
				})
				body.Children(func() {
					ui.DynamicOn(a.inspectorTab.Get, func(tab int) {
						if tab == mInspectorChangesTab {
							a.inspectorChangesBody(ch, ins, safe)
							return
						}
						a.inspectorFilesBody(ch, ins, safe)
					})
				})
			})
		})
		ui.Show(inDetail, func() {
			edge := ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0),
				s.Width(mInspectorEdgeHotW),
			)
			a.bindRightDrawerDrag(c, edge, drawerW, dragX, dragging, func() bool { return true })
		})
	})
}

func (a *App) bindRightDrawerDrag(
	c *ui.Context, el ui.Element, drawerW func() float32,
	dragX *ui.Signal[float32], dragging *ui.Signal[bool], allow func() bool,
) {
	var startX float32
	var tracker drawerDragTracker
	el.DragAxis(s.Horizontal).OnPointer(func(ev ui.PointerEvent) {
		now := c.Now()
		w := drawerW()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 || (allow != nil && !allow()) {
				return
			}
			startX = ev.Window.X - dragX.Peek()
			tracker.reset(now, ev.Window.X)
			dragging.Set(true)
		case ui.PointerMove:
			if !dragging.Peek() {
				return
			}
			tracker.record(now, ev.Window.X)
			dragX.Set(max(float32(0), min(w, ev.Window.X-startX)))
		case ui.PointerRelease, ui.PointerCancel:
			if !dragging.Peek() {
				return
			}
			dx := dragX.Peek()
			v := tracker.velocity(now)
			dragging.Set(false)
			dragX.Set(0)
			if ev.Kind == ui.PointerRelease && (dx > w*0.28 || v > 420) {
				a.closeInspector()
			}
		}
	})
}

type mInspectorHeaderKey struct {
	tab int
	rel string // 空表示列表态顶栏（保留稳定分段控件不随列表刷新重建）
}

func (a *App) inspectorHeader(
	c *ui.Context, safe ui.Reader[ui.Insets], ch *chatSession, ins *mobileInspector,
	drawerW func() float32, dragX *ui.Signal[float32], dragging *ui.Signal[bool],
) {
	header := ui.Column().Style(s.Dynamic(func() s.Attr {
		return s.Of(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(safe.Get().Top, 0, 0, 0),
			s.Background(s.Palette.Background),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.TokenBorderSubtle),
		)
	}))
	a.bindRightDrawerDrag(c, header, drawerW, dragX, dragging, func() bool { return true })
	keyFn := func() mInspectorHeaderKey {
		tab := a.inspectorTab.Get()
		ins.rev.Get()
		if tab == mInspectorChangesTab && ins.selectedChange != "" {
			return mInspectorHeaderKey{tab: tab, rel: ins.selectedChange}
		}
		if tab == mInspectorFilesTab && ins.activeFile != "" {
			return mInspectorHeaderKey{tab: tab, rel: ins.activeFile}
		}
		return mInspectorHeaderKey{tab: -1}
	}
	header.Children(func() {
		ui.DynamicOn(keyFn, func(k mInspectorHeaderKey) {
			if k.tab == mInspectorChangesTab && k.rel != "" {
				a.inspectorChangeDetailBar(ch, ins, k.rel)
				return
			}
			if k.tab == mInspectorFilesTab && k.rel != "" {
				a.inspectorFileDetailBar(ch, ins, k.rel)
				return
			}
			a.inspectorListTopBar(ch)
		})
	})
}

func (a *App) inspectorListTopBar(ch *chatSession) {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		ui.ButtonBase().Label("关闭工作区面板").OnClick(a.closeInspector).
			Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.CloseIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.Text))
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() {
				kit.Segmented(
					"m-inspector-tabs", "工作区面板", a.inspectorTab, len(mInspectorTabLabels),
					76, mCompactBtnH-4,
					func() { a.switchInspectorTab(ch, a.inspectorTab.Peek()) },
					func(i int) {
						ui.Text(mInspectorTabLabels[i]).Style(
							s.FontSize(mCaptionSize), s.FontWeight(s.Medium), s.SingleLine(true),
						)
					},
					func(i int) string { return mInspectorTabLabels[i] },
				)
			})
		ui.ButtonBase().Label("刷新").OnClick(func() {
			if a.inspectorTab.Peek() == mInspectorChangesTab {
				a.refreshInspectorChanges(ch)
			} else {
				a.refreshInspectorFiles(ch)
			}
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.RotateCCWIcon).Style(s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func (a *App) inspectorChangeDetailBar(ch *chatSession, ins *mobileInspector, rel string) {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space1),
	).Children(func() {
		ui.ButtonBase().Label("返回更改列表").OnClick(func() {
			ins.selectedChange = ""
			bump(ins.rev)
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.ChevronLeftIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.Text))
		})
		inspectorDetailPathTitle(rel)
		ui.Show(func() bool {
			ins.rev.Get()
			chg := ins.filesByPath[rel]
			return chg.Added+chg.Removed > 0
		}, func() {
			kit.DiffPill(func() (int, int) {
				ins.rev.Get()
				chg := ins.filesByPath[rel]
				return chg.Added, chg.Removed
			})
		})
		ui.ButtonBase().Label("对比选项").OnClick(func() {
			a.changeOptionsOpen.Set(true)
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.MoreIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted))
		})
		ui.ButtonBase().Label("关闭工作区面板").OnClick(a.closeInspector).
			Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.CloseIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func inspectorDetailPathTitle(rel string) {
	ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(kit.Space2),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(rel), mIconSM)
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(path.Base(rel)).Style(
				s.FontSize(mUISize), s.FontWeight(s.Semibold),
				s.SingleLine(true), s.MinWidth(0),
			)
			if dir := path.Dir(rel); dir != "." {
				ui.Text(dir).Style(
					s.FontSize(mCaptionSize-1), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.MinWidth(0),
				)
			}
		})
	})
}

// ---- 更改页签内容 ----

func (a *App) inspectorChangesBody(
	ch *chatSession, ins *mobileInspector, safe ui.Reader[ui.Insets],
) {
	selectedFn := func() string {
		ins.rev.Get()
		return ins.selectedChange
	}
	ui.DynamicOn(selectedFn, func(rel string) {
		if rel != "" {
			a.inspectorChangeDetailBody(ch, ins, rel, safe)
			return
		}
		a.inspectorChangesListBody(ch, ins, safe)
	})
}

func (a *App) inspectorChangesListBody(
	ch *chatSession, ins *mobileInspector, safe ui.Reader[ui.Insets],
) {
	c := ui.Current()
	ui.Watch(ins.changeFilter.Get, func(_, _ string) {
		if ins.changesLoaded {
			ins.rebuildVisibleChanges()
			bump(ins.rev)
		}
	})
	loadingNow := func() bool {
		ins.rev.Get()
		return !ins.changesLoaded && ins.changesLoading
	}
	showSpinner := delayedFlag(c, loadingNow, mLoadingDelay)

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr).Children(func() {
		a.inspectorChangeToolbar(ch, ins)
		a.inspectorChangeBanners(ins)
		a.inspectorChangeBodySwitch(ch, ins, showSpinner, safe)
	})
}

func (a *App) inspectorChangeBodySwitch(
	ch *chatSession, ins *mobileInspector, showSpinner *ui.Signal[bool],
	safe ui.Reader[ui.Insets],
) {
	type listMode uint8
	const (
		cmLoading listMode = iota
		cmError
		cmEmpty
		cmList
	)
	mode := func() listMode {
		ins.rev.Get()
		switch {
		case !ins.changesLoaded:
			return cmLoading
		case ins.set.Err != "" && len(ins.set.Files) == 0:
			return cmError
		case len(ins.set.Files) == 0:
			return cmEmpty
		default:
			return cmList
		}
	}
	ui.DynamicOn(mode, func(m listMode) {
		switch m {
		case cmLoading:
			ui.Show(showSpinner, func() {
				kit.PanelLoadingSpinner("正在读取工作区更改…", loading.Ring)
			})
		case cmError:
			kit.PanelError("无法读取更改", func() string {
				ins.rev.Get()
				return ins.set.Err
			}, mBodySize, mCaptionSize, func() {
				mSegmentButton(kit.BtnSecondary, kit.RotateCCWIcon, "重试", false, func() {
					a.refreshInspectorChanges(ch)
				})
			})
		case cmEmpty:
			a.inspectorChangeEmpty(ch, ins)
		case cmList:
			a.inspectorChangeFileList(ch, ins, safe)
		}
	})
}

func (a *App) inspectorChangeToolbar(ch *chatSession, ins *mobileInspector) {
	ui.Column().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(kit.Space2, kit.Space3, kit.Space2, kit.Space3), s.Gap(kit.Space2),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
			a.inspectorScopeTrigger(ins)
			a.inspectorChangeSummaryBadges(ins)
			ui.Box().Style(s.Grow(1), s.MinWidth(0))
			a.inspectorFlatListToggle(ins)
		})
		ui.Show(func() bool {
			ins.rev.Get()
			return len(ins.set.Files) > 0
		}, func() {
			mSearchField(ins.changeFilter, "筛选更改路径…", "筛选更改路径")
		})
	})
}

func (a *App) inspectorScopeTrigger(ins *mobileInspector) {
	multiRepo := func() bool {
		ins.rev.Get()
		return ins.set.MultiRepo
	}
	ui.Show(multiRepo, func() {
		ui.Text("未提交").Style(
			s.FontSize(mCaptionSize), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text),
		)
	}, func() {
		labelFn := func() string {
			ins.rev.Get()
			return inspectorScopeLabel(ins.scope, ins.set)
		}
		ui.ButtonBase().Key("m-scope-btn").
			Label(func() string { return "审阅范围：" + labelFn() }).
			OnClick(func() {
				a.changeBasePicking.Set(false)
				a.changeScopeOpen.Set(true)
			}).Style(
			s.Height(mPillHeight), s.Padding(0, kit.Space3), s.Radius(kit.RadiusMD),
			s.Background(kit.TokenFillSubtle),
			s.BorderWidth(1), s.BorderColor(kit.TokenBorderSubtle),
			s.Align(s.Center), s.Gap(kit.Space1), s.MinWidth(0),
			s.NoShrink(false), s.Shrink(1),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
		).Children(func() {
			ui.Text(labelFn).Style(
				s.FontSize(mCaptionSize), s.FontWeight(s.Medium),
				s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			)
			ui.Icon(kit.ChevronDownIcon).Style(
				s.FontSize(kit.IconXS), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
		})
	})
}

func (a *App) inspectorChangeSummaryBadges(ins *mobileInspector) {
	ui.Show(func() bool {
		ins.rev.Get()
		return len(ins.set.Files) > 0
	}, func() {
		ui.Row().Style(
			s.Height(kit.ControlHeightSM), s.Padding(0, kit.Space2),
			s.Radius(kit.RadiusXS), s.Background(kit.TokenFillSubtle),
			s.Align(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Text(func() string {
				ins.rev.Get()
				return strconv.Itoa(len(ins.set.Files))
			}).Style(
				s.FontSize(mCaptionSize-1), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	})
	ui.Show(func() bool {
		ins.rev.Get()
		return ins.set.TotalAdded+ins.set.TotalRemoved > 0
	}, func() {
		kit.DiffPill(func() (int, int) {
			ins.rev.Get()
			return ins.set.TotalAdded, ins.set.TotalRemoved
		})
	})
}

func (a *App) inspectorFlatListToggle(ins *mobileInspector) {
	ui.ButtonBase().Label(func() string {
		ins.rev.Get()
		if ins.flatList {
			return "切换为目录树"
		}
		return "切换为平铺列表"
	}).OnClick(func() {
		ins.flatList = !ins.flatList
		bump(ins.rev)
	}).Style(mIconButtonStyle).Children(func() {
		ui.Icon(kit.ListIcon).Style(
			s.FontSize(mIconSM),
			s.TextColor(func() s.Color {
				ins.rev.Get()
				if ins.flatList {
					return s.Palette.Accent
				}
				return s.Palette.TextMuted
			}),
		)
	})
}

func (a *App) inspectorChangeBanners(ins *mobileInspector) {
	ui.Show(func() bool {
		ins.rev.Get()
		return ins.set.Err != "" && len(ins.set.Files) > 0
	}, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(kit.Space2, kit.Space3),
			s.Background(kit.BannerBg(s.Palette.Danger)),
			s.BorderColor(s.Palette.Danger), s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Text(func() string {
				ins.rev.Get()
				return ins.set.Err
			}).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger))
		})
	})
	ui.Show(func() bool {
		ins.rev.Get()
		return ins.set.Truncated
	}, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(kit.Space2, kit.Space3),
			s.Background(kit.BannerBg(s.Palette.Warning)),
			s.BorderColor(s.Palette.Warning), s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Textf("更改文件过多，仅显示前 %d 个", ws.ChangeLimit).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.Text),
			)
		})
	})
}

func (a *App) inspectorChangeEmpty(ch *chatSession, ins *mobileInspector) {
	ui.Dynamic(func() {
		ins.rev.Get()
		title, hint := "没有更改", "工作目录与 HEAD 一致"
		switch ins.scope.Kind {
		case ws.ScopeStaged:
			title, hint = "没有已暂存更改", "暂存区与 HEAD 一致"
		case ws.ScopeUnstaged:
			title, hint = "没有未暂存更改", "工作区与暂存区一致"
		case ws.ScopeBranch:
			base := cmp.Or(ins.set.ResolvedBase, "基准分支")
			title, hint = "没有分支更改", fmt.Sprintf("当前工作区相对 %s 没有差异", base)
		case ws.ScopeCommit:
			title, hint = "此提交没有文件更改", "该提交在当前目录下未修改文件"
		}
		var action func()
		if ins.scope.Kind != ws.ScopeUncommitted {
			action = func() {
				mSegmentButton(kit.BtnSecondary, nil, "查看未提交更改", false, func() {
					a.setInspectorChangeScope(ch, ws.ChangeScope{Kind: ws.ScopeUncommitted})
				})
			}
		}
		kit.PanelEmpty(kit.DiffIcon, title, hint, mIconLG, mBodySize, mCaptionSize, action)
	})
}

func (a *App) inspectorChangeFileList(
	ch *chatSession, ins *mobileInspector, safe ui.Reader[ui.Insets],
) {
	ui.ScrollView().
		TrackScroll(ins.changeListScroll).
		PullToRefresh(ins.changesRefreshing, func() {
			ins.changesRefreshing.Set(true)
			a.refreshInspectorChanges(ch)
		}).
		Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
		Children(func() {
			ui.Dynamic(func() {
				ins.rev.Get()
				if len(ins.tree.Order) == 0 {
					kit.PanelEmpty(
						kit.SearchIcon, "没有匹配的更改", "", mIconLG, mBodySize, mCaptionSize,
						func() {
							mSegmentButton(kit.BtnSecondary, nil, "清除筛选", false, func() {
								ins.changeFilter.Set("")
							})
						},
					)
					return
				}
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(func() s.Edges {
						return s.Pad(0, kit.Space2, max(kit.Space4, safe.Get().Bottom), kit.Space2)
					}),
					s.Gap(kit.Space1/2),
				).Children(func() {
					if ins.flatList {
						for _, rel := range ins.tree.Order {
							a.inspectorChangeRow(ch, ins, rel, 0, true)
						}
						return
					}
					a.renderCompactChangeNodes(ch, ins, ins.tree.Roots, 0)
				})
			})
		})
}

func (a *App) renderCompactChangeNodes(
	ch *chatSession, ins *mobileInspector, nodes []string, depth int,
) {
	for _, node := range nodes {
		if !kit.IsDirNode(node) {
			a.inspectorChangeRow(ch, ins, node, depth, false)
			continue
		}
		dir := node
		isOpen := func() bool { return ins.changeOpenDirs.Has(dir) }
		indent := float32(depth) * kit.Space4
		ui.ButtonBase().Key("chg-dir-"+dir).Label(ins.tree.NodeLabel(dir)).OnClick(func() {
			if ins.changeOpenDirs.PeekHas(dir) {
				ins.changeOpenDirs.Delete(dir)
			} else {
				ins.changeOpenDirs.Add(dir)
			}
		}).Style(
			s.Width(s.Fill), s.MinHeight(mDrawerRowH),
			s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space2+indent),
			s.Radius(kit.RadiusMD), s.Align(s.Center), s.Justify(s.Start), s.Gap(kit.Space2),
			s.Hover(s.Background(kit.TokenFillHover)),
			s.Pressed(s.Background(kit.TokenFillPressed)),
		).Children(func() {
			ui.Icon(kit.ChevronIcon).Style(
				s.FontSize(kit.IconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
				kit.ChevronAnimAttr,
				s.Rotate(func() float32 {
					if isOpen() {
						return 90
					}
					return 0
				}),
			)
			ui.Icon(kit.FolderIcon).Style(
				s.FontSize(mIconSM), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
			)
			ui.Text(ins.tree.NodeLabel(dir)).Style(
				s.FontSize(mUISize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		})
		ui.Show(isOpen, func() {
			a.renderCompactChangeNodes(ch, ins, ins.tree.Kids[dir], depth+1)
		})
	}
}

func (a *App) inspectorChangeRow(
	ch *chatSession, ins *mobileInspector, rel string, depth int, showDir bool,
) {
	chg := ins.filesByPath[rel]
	indent := float32(depth) * kit.Space4
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	ui.ButtonBase().Key("chg-file-"+rel).Label(rel).OnClick(func() {
		a.openInspectorChange(ch, rel)
	}).Style(
		s.Width(s.Fill), s.MinHeight(mRowHeight),
		s.Padding(kit.Space1, kit.Space3, kit.Space1, kit.Space2+indent),
		s.Radius(kit.RadiusMD), s.Align(s.Center), s.Justify(s.Start), s.Gap(kit.Space2),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(rel), mIconSM)
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(name).Style(s.FontSize(mUISize), s.SingleLine(true), s.MinWidth(0))
			if showDir && dir != "" {
				ui.Text(dir).Style(
					s.FontSize(mCaptionSize-1), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.MinWidth(0),
				)
			} else if chg.Kind == ws.ChangeRenamed && chg.OrigRel != "" && chg.OrigRel != chg.Path {
				ui.Text("← "+chg.OrigRel).Style(
					s.FontSize(mCaptionSize-1), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.MinWidth(0),
				)
			}
		})
		if chg.Added+chg.Removed > 0 {
			kit.DiffPill(func() (int, int) { return chg.Added, chg.Removed })
		}
		ui.Text(chg.Kind.Letter()).Style(
			s.FontSize(mCaptionSize), s.FontWeight(s.Semibold),
			s.TextColor(changeKindColor(chg.Kind)), s.NoShrink(true),
		)
	})
}

func changeKindColor(k ws.ChangeKind) s.Color {
	switch k {
	case ws.ChangeAdded:
		return s.Palette.Success
	case ws.ChangeDeleted, ws.ChangeConflict:
		return s.Palette.Danger
	case ws.ChangeRenamed:
		return s.Palette.Accent
	default:
		return s.Palette.Warning
	}
}

// ---- 更改详情态 ----

func (a *App) inspectorChangeDetailBody(
	ch *chatSession, ins *mobileInspector, rel string, safe ui.Reader[ui.Insets],
) {
	c := ui.Current()
	dvFn := func() *mobileDiffView {
		ins.rev.Get()
		return ins.diffViews[rel]
	}
	if ins.diffViews[rel] == nil {
		// 延迟到帧后创建并拉取，避免在视图构建期间写信号。
		c.Post(func() {
			if a.current == ch && ch.inspector == ins && ins.selectedChange == rel {
				a.loadInspectorDiff(ch, rel, false)
				bump(ins.rev)
			}
		})
	}
	chgFn := func() ws.FileChange {
		ins.rev.Get()
		return ins.filesByPath[rel]
	}
	ui.DynamicOn(dvFn, func(dv *mobileDiffView) {
		if dv == nil {
			kit.PanelLoadingSpinner("正在读取对比…", loading.Ring)
			return
		}
		ui.Column().Key("m-diff-detail-"+rel).Style(
			s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr,
		).Children(func() {
			ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				a.inspectorDiffContent(c, ch, ins, dv, chgFn)
			})
			a.inspectorDiffFooter(ch, ins, dv, chgFn, safe)
		})
	})
}

type mDiffBodyKey struct {
	mode       uint8 // 0=loading, 1=image, 2=info, 3=note, 4=text, 5=wsNoDiff
	diff       *editor.DiffState
	contentVer uint64 // 非文本形态携带内容版本，刷新后可靠重建且不因选区重建 DiffView
}

func (a *App) inspectorDiffContent(
	c *ui.Context, ch *chatSession, ins *mobileInspector,
	dv *mobileDiffView, chgFn func() ws.FileChange,
) {
	keyFn := func() mDiffBodyKey {
		dv.rev.Get()
		ins.rev.Get()
		chg := chgFn()
		switch {
		case !dv.loaded && dv.loading:
			return mDiffBodyKey{mode: 0}
		case dv.kind == ws.DiffViewImage:
			return mDiffBodyKey{mode: 1, contentVer: dv.contentVer}
		case dv.kind == ws.DiffViewInfo:
			return mDiffBodyKey{mode: 2, contentVer: dv.contentVer}
		case dv.kind == ws.DiffViewNote:
			return mDiffBodyKey{mode: 3, contentVer: dv.contentVer}
		case dv.diff == nil:
			return mDiffBodyKey{mode: 0}
		case ins.ignoreWS && chg.OldRef != "" && chg.NewRef != "" &&
			!dv.diff.Comparing() && len(dv.diff.Hunks()) == 0:
			return mDiffBodyKey{mode: 5, diff: dv.diff, contentVer: dv.contentVer}
		default:
			return mDiffBodyKey{mode: 4, diff: dv.diff}
		}
	}
	ui.DynamicOn(keyFn, func(k mDiffBodyKey) {
		switch k.mode {
		case 0:
			kit.PanelLoadingSpinner("正在读取对比…", loading.Ring)
		case 1:
			a.inspectorDiffImages(dv)
		case 2:
			a.inspectorDiffInfoCard(ch, dv, chgFn)
		case 3:
			a.inspectorDiffNoteCard(ch, dv, chgFn)
		case 5:
			a.inspectorDiffWSNoDiffCard(ch, ins, dv)
		case 4:
			a.inspectorDiffText(c, dv)
		}
	})
}

func (a *App) inspectorDiffInfoCard(
	ch *chatSession, dv *mobileDiffView, chgFn func() ws.FileChange,
) {
	kit.PanelEmpty(kit.DiffIcon, dv.title, dv.detail, mIconLG, mBodySize, mCaptionSize, func() {
		ui.Show(func() bool { return chgFn().CanOpenFile() }, func() {
			mSegmentButton(kit.BtnSecondary, nil, "在文件面板打开", false, func() {
				a.openChangeInFileTab(ch, dv.rel)
			})
		})
	})
}

func (a *App) inspectorDiffNoteCard(
	ch *chatSession, dv *mobileDiffView, chgFn func() ws.FileChange,
) {
	kit.PanelEmpty(kit.DiffIcon, dv.title, dv.detail, mIconLG, mBodySize, mCaptionSize, func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true), s.Justify(s.Center)).Children(func() {
			if dv.canForce {
				mSegmentButton(kit.BtnPrimary, nil, "仍然加载对比", false, func() {
					a.loadInspectorDiff(ch, dv.rel, true)
				})
			}
			ui.Show(func() bool { return chgFn().CanOpenFile() }, func() {
				mSegmentButton(kit.BtnSecondary, nil, "在文件面板打开", false, func() {
					a.openChangeInFileTab(ch, dv.rel)
				})
			})
		})
	})
}

func (a *App) inspectorDiffWSNoDiffCard(
	ch *chatSession, ins *mobileInspector, dv *mobileDiffView,
) {
	detail := "仅存在空白字符或缩进差异"
	chg := ins.filesByPath[dv.rel]
	if chg.OldMode != "" && chg.NewMode != "" && chg.OldMode != chg.NewMode {
		detail += fmt.Sprintf("；文件权限由 %s 变更为 %s",
			ws.ShortMode(chg.OldMode), ws.ShortMode(chg.NewMode))
	}
	kit.PanelEmpty(
		kit.DiffIcon, "忽略空白后无内容差异", detail, mIconLG, mBodySize, mCaptionSize,
		func() {
			mSegmentButton(kit.BtnSecondary, nil, "显示空白差异", false, func() {
				ins.ignoreWS = false
				a.applyInspectorDiffOptions(ch)
			})
		},
	)
}

func (a *App) inspectorDiffText(c *ui.Context, dv *mobileDiffView) {
	dv.diff.Theme = kit.CodeTheme(a.peekScheme())
	dv.diff.Font = editor.Font{Family: mCodeFontFamily, Size: mCodeSize}
	ui.Effect(func() {
		palette := a.themeCfg.Get().Palette
		if dv.diff != nil {
			dv.diff.Theme = kit.CodeTheme(kit.SchemeByID(palette))
			dv.diff.Refresh()
		}
	})
	el := editor.DiffView(dv.diff).Style(s.Width(s.Fill), s.Height(s.Fill))
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerRelease {
			c.Post(func() { bump(dv.hunkRev) })
		}
	})
	ui.Watch(func() bool {
		return !dv.diff.Comparing()
	}, func(ready, _ bool) {
		if ready && dv.firstHunkPending {
			dv.firstHunkPending = false
			dv.diff.GoToHunk(0)
			bump(dv.rev)
			bump(dv.hunkRev)
		}
	})
	if dv.firstHunkPending {
		c.Post(func() {
			if dv.diff != nil && !dv.diff.Comparing() && dv.firstHunkPending {
				dv.firstHunkPending = false
				dv.diff.GoToHunk(0)
				bump(dv.rev)
				bump(dv.hunkRev)
			}
		})
	}
}

func (a *App) inspectorDiffImages(dv *mobileDiffView) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Padding(kit.Space4), s.Gap(kit.Space4),
		).Children(func() {
			if dv.oldImg != nil {
				a.inspectorDiffImageCard("旧版本", dv.oldImg)
			}
			if dv.newImg != nil {
				a.inspectorDiffImageCard("新版本", dv.newImg)
			}
		})
	})
}

func (a *App) inspectorDiffImageCard(label string, img *mobileDiffImage) {
	c := ui.Current()
	pw, ph := img.bmp.Size()
	imgScale := func() float32 {
		winW := c.Size().Get().Width
		maxW := float32(320)
		if winW > 0 {
			maxW = max(160, winW-kit.Space4*4)
		}
		return min(1, maxW/float32(max(pw, 1)), 280/float32(max(ph, 1)))
	}
	ui.Column().Style(
		mCardGroupStyle, s.Padding(kit.Space3), s.Gap(kit.Space2),
	).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center),
		).Children(func() {
			ui.Text(label).Style(s.FontSize(mCaptionSize), s.FontWeight(s.Semibold))
			ui.Textf("%d×%d · %s", img.width, img.height, ws.FormatBytes(img.size)).Style(
				s.FontSize(mCaptionSize-1), s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.ButtonBase().Label("查看"+label+"大图").OnClick(func() {
			a.lightboxZoom.Set(uimobile.Zoom{Scale: 1})
			a.lightboxSig.Set(img.bmp)
		}).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Image(img.bmp).Style(
				s.Width(func() float32 { return float32(pw) * imgScale() }),
				s.Height(func() float32 { return float32(ph) * imgScale() }),
				s.Radius(kit.RadiusMD),
			)
		})
	})
}

func (a *App) inspectorDiffFooter(
	ch *chatSession, ins *mobileInspector, dv *mobileDiffView,
	chgFn func() ws.FileChange, safe ui.Reader[ui.Insets],
) {
	ui.Row().Style(s.Dynamic(func() s.Attr {
		return s.Of(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(kit.Space2, kit.Space3, max(kit.Space2, safe.Get().Bottom), kit.Space3),
			s.Align(s.Center), s.Gap(kit.Space2),
			s.Background(s.Palette.Surface),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.TokenBorderSubtle),
		)
	})).Children(func() {
		canPrevFile := func() bool {
			ins.rev.Get()
			return slices.Index(ins.tree.Order, dv.rel) > 0
		}
		canNextFile := func() bool {
			ins.rev.Get()
			idx := slices.Index(ins.tree.Order, dv.rel)
			return idx >= 0 && idx < len(ins.tree.Order)-1
		}
		mCompactButton(kit.BtnGhost, kit.ChevronLeftIcon, "", func() bool {
			return !canPrevFile()
		}, func() { a.stepInspectorChange(ch, -1) })
		mCompactButton(kit.BtnGhost, kit.ChevronIcon, "", func() bool {
			return !canNextFile()
		}, func() { a.stepInspectorChange(ch, 1) })

		ui.Show(func() bool {
			dv.rev.Get()
			dv.hunkRev.Get()
			return dv.diff != nil && !dv.diff.Comparing() && len(dv.diff.Hunks()) > 1
		}, func() {
			mCompactButton(kit.BtnGhost, kit.ArrowUpIcon, "", false, func() {
				if dv.diff != nil {
					dv.diff.Run(editor.PreviousHunk)
					bump(dv.hunkRev)
				}
			})
			mCompactButton(kit.BtnGhost, kit.ArrowDownIcon, "", false, func() {
				if dv.diff != nil {
					dv.diff.Run(editor.NextHunk)
					bump(dv.hunkRev)
				}
			})
		})

		ui.Box().Style(s.Grow(1), s.MinWidth(0))

		ui.Show(func() bool { return chgFn().CanOpenFile() }, func() {
			mCompactButton(kit.BtnSecondary, kit.OpenFileIcon, "文件", false, func() {
				a.openChangeInFileTab(ch, dv.rel)
			})
		})
		mCompactButton(kit.BtnPrimary, nil, func() string {
			dv.rev.Get()
			return quoteDiffButtonLabel(dv)
		}, false, func() {
			a.quoteInspectorDiff(ch, dv)
		})
	})
}

// ---- 审阅范围与选项底部 Sheet ----

func (a *App) changeScopeSheet() {
	uimobile.Sheet(a.changeScopeOpen, uimobile.SheetOptions{
		Detents: []float32{0.62, 0.88},
		Label:   "审阅范围",
	}, func() {
		ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
			if ch == nil || ch.inspector == nil {
				return
			}
			ins := ch.inspector
			ui.Show(a.changeBasePicking, func() {
				a.changeBaseBranchSheetContent(ch, ins)
			}, func() {
				a.changeScopeSheetContent(ch, ins)
			})
		})
	})
}

func (a *App) changeScopeSheetContent(ch *chatSession, ins *mobileInspector) {
	sheetScaffold("审阅范围", nil, func() {
		sheetDoneButton("完成", func() { a.changeScopeOpen.Set(false) })
	}, func() {
		ui.Dynamic(func() {
			ins.rev.Get()
			pick := func(scope ws.ChangeScope) {
				a.changeScopeOpen.Set(false)
				a.setInspectorChangeScope(ch, scope)
			}
			a.changeScopeMainCard(ins, pick)
			if len(ins.set.Commits) > 0 {
				a.changeScopeCommitsCard(ins, pick)
			}
		})
	})
}

func (a *App) changeScopeMainCard(ins *mobileInspector, pick func(ws.ChangeScope)) {
	ui.Column().Style(mCardGroupStyle).Children(func() {
		scopeSheetRow("未提交的更改", "对比 HEAD 与工作区（含未跟踪文件）",
			ins.scope.Kind == ws.ScopeUncommitted, func() {
				pick(ws.ChangeScope{Kind: ws.ScopeUncommitted})
			})
		if ins.set.HasStaged {
			ui.Divider()
			scopeSheetRow("仅已暂存", "对比 HEAD 与暂存区",
				ins.scope.Kind == ws.ScopeStaged, func() {
					pick(ws.ChangeScope{Kind: ws.ScopeStaged})
				})
			ui.Divider()
			scopeSheetRow("仅未暂存", "对比暂存区与工作区",
				ins.scope.Kind == ws.ScopeUnstaged, func() {
					pick(ws.ChangeScope{Kind: ws.ScopeUnstaged})
				})
		}
		if len(ins.set.Commits) > 0 || ins.set.DefaultBase != "" ||
			ins.scope.Kind == ws.ScopeBranch {
			ui.Divider()
			base := cmp.Or(ins.scope.BaseRef, ins.set.DefaultBase)
			title := "对比分支…"
			if base != "" {
				title = "相对 " + base
			}
			scopeSheetRow(title, "按共同祖先对比基准分支与工作区",
				ins.scope.Kind == ws.ScopeBranch, func() {
					if base == "" {
						a.changeBasePicking.Set(true)
						return
					}
					pick(ws.ChangeScope{Kind: ws.ScopeBranch, BaseRef: ins.scope.BaseRef})
				})
			if len(ins.branches.Options) > 0 {
				ui.Divider()
				scopeSheetRow(
					"切换基准分支…", "从本地或远程分支中选择比较基准", false,
					func() {
						a.changeBaseQuery.Set("")
						a.changeBasePicking.Set(true)
					},
				)
			}
		}
	})
}

func (a *App) changeScopeCommitsCard(ins *mobileInspector, pick func(ws.ChangeScope)) {
	ui.Text("最近提交").Style(mSectionTitleStyle)
	ui.Column().Style(mCardGroupStyle).Children(func() {
		for i, cm := range ins.set.Commits {
			if i > 0 {
				ui.Divider()
			}
			c := cm
			selected := ins.scope.Kind == ws.ScopeCommit && ins.scope.Commit == c.Hash
			scopeSheetRow(c.Short+" · "+c.Subject, kit.Ago(c.At), selected, func() {
				pick(ws.ChangeScope{
					Kind:    ws.ScopeCommit,
					Commit:  c.Hash,
					Short:   c.Short,
					Subject: c.Subject,
				})
			})
		}
	})
}

func (a *App) changeBaseBranchSheetContent(ch *chatSession, ins *mobileInspector) {
	sheetScaffold("选择基准分支", nil, func() {
		sheetDoneButton("返回", func() { a.changeBasePicking.Set(false) })
	}, func() {
		mSearchField(a.changeBaseQuery, "搜索基准分支", "搜索基准分支")
		ui.Dynamic(func() {
			ins.rev.Get()
			q := strings.ToLower(strings.TrimSpace(a.changeBaseQuery.Get()))
			target := cmp.Or(ins.scope.BaseRef, ins.set.DefaultBase)
			var filtered []ws.BranchOption
			for _, opt := range ins.branches.Options {
				if q == "" || strings.Contains(strings.ToLower(opt.Name), q) {
					filtered = append(filtered, opt)
				}
			}
			if len(filtered) == 0 {
				kit.PanelEmpty(
					kit.BranchIcon, "没有匹配的分支", "", mIconLG, mUISize, mCaptionSize, nil,
				)
				return
			}
			ui.Column().Style(mCardGroupStyle).Children(func() {
				for i, opt := range filtered {
					if i > 0 {
						ui.Divider()
					}
					o := opt
					sub := "本地分支"
					if o.Kind == ws.BranchRemote {
						sub = "远程分支"
					} else if o.Kind == ws.BranchDetached {
						sub = "分离 HEAD"
					}
					scopeSheetRow(o.Name, sub, o.Name == target, func() {
						a.changeBasePicking.Set(false)
						a.changeScopeOpen.Set(false)
						a.setInspectorChangeScope(ch, ws.ChangeScope{
							Kind:    ws.ScopeBranch,
							BaseRef: o.Name,
						})
					})
				}
			})
		})
	})
}

func scopeSheetRow(title, subtitle string, selected bool, onClick func()) {
	titleColor := s.Palette.Text
	if selected {
		titleColor = s.Palette.Accent
	}
	ui.ButtonBase().Label(title).OnClick(onClick).Style(mSheetRowStyle).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1/2)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(mUISize), s.FontWeight(s.Medium),
				s.TextColor(titleColor), s.SingleLine(true),
			)
			if subtitle != "" {
				ui.Text(subtitle).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			}
		})
		if selected {
			ui.Icon(kit.CheckIcon).Style(
				s.FontSize(mIconMD), s.TextColor(s.Palette.Accent), s.NoShrink(true),
			)
		}
	})
}

func (a *App) changeOptionsSheet() {
	uimobile.Sheet(a.changeOptionsOpen, uimobile.SheetOptions{
		Detents: []float32{0.34},
		Label:   "对比选项",
	}, func() {
		ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
			if ch == nil || ch.inspector == nil {
				return
			}
			ins := ch.inspector
			sheetScaffold("对比选项", nil, func() {
				sheetDoneButton("完成", func() { a.changeOptionsOpen.Set(false) })
			}, func() {
				ui.Column().Style(mCardGroupStyle).Children(func() {
					ui.Row().Style(mSheetRowStyle).Children(func() {
						ui.Text("自动换行").Style(s.FontSize(mUISize), s.Grow(1))
						mSwitch(ins.diffWrapSig, "自动换行", false, func() {
							ins.diffWrap = ins.diffWrapSig.Peek()
							a.applyInspectorDiffOptions(ch)
						})
					})
					ui.Divider()
					ui.Row().Style(mSheetRowStyle).Children(func() {
						ui.Text("忽略空白差异").Style(s.FontSize(mUISize), s.Grow(1))
						mSwitch(ins.ignoreWSSig, "忽略空白差异", false, func() {
							ins.ignoreWS = ins.ignoreWSSig.Peek()
							a.applyInspectorDiffOptions(ch)
						})
					})
				})
			})
		})
	})
}
