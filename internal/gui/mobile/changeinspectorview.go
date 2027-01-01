package mobile

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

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
		inspectorDetailPathTitle(ins.cwd, rel)
		ui.Show(func() bool {
			ins.rev.Get()
			chg := ins.filesByPath[rel]
			return chg.Added+chg.Removed > 0
		}, func() {
			kit.DiffPillSized(func() (int, int) {
				ins.rev.Get()
				chg := ins.filesByPath[rel]
				return chg.Added, chg.Removed
			}, mBadgeHeight, mCaptionSize)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(0), s.NoShrink(true)).Children(func() {
			ui.ButtonBase().Label("对比选项").OnClick(func() {
				a.changeOptionsOpen.Set(true)
			}).Style(mIconButtonStyle).Children(func() {
				ui.Icon(kit.MoreIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted))
			})
			ui.ButtonBase().Label("关闭工作区面板").OnClick(a.closeInspector).
				Style(mIconButtonStyle).Children(func() {
				ui.Icon(kit.CloseIcon).Style(
					s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted),
				)
			})
		})
	})
}

func (a *App) inspectorChangesBody(
	c *ui.Context, ch *chatSession, ins *mobileInspector,
) {
	selectedFn := func() string {
		ins.rev.Get()
		return ins.selectedChange
	}
	ui.DynamicOn(selectedFn, func(rel string) {
		if rel != "" {
			a.inspectorChangeDetailBody(c, ch, ins, rel)
			return
		}
		a.inspectorChangesListBody(c, ch, ins)
	})
}

func (a *App) inspectorChangesListBody(
	c *ui.Context, ch *chatSession, ins *mobileInspector,
) {
	mounted := false
	ui.Watch(ins.changeFilter.Get, func(_, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if ins.changesLoaded {
			ins.rebuildVisibleChanges()
			bump(ins.changeListRev)
		}
	})
	loadingNow := func() bool {
		ins.changeListRev.Get()
		return !ins.changesLoaded && ins.changesLoading
	}
	showSpinner := delayedFlag(c, loadingNow, mLoadingDelay)

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr).Children(func() {
		a.inspectorChangeToolbar(ch, ins)
		a.inspectorChangeBanners(ins)
		a.inspectorChangeBodySwitch(ch, ins, showSpinner)
	})
}

func (a *App) inspectorChangeBodySwitch(
	ch *chatSession, ins *mobileInspector, showSpinner *ui.Signal[bool],
) {
	type listMode uint8
	const (
		cmLoading listMode = iota
		cmError
		cmEmpty
		cmList
	)
	mode := func() listMode {
		ins.changeListRev.Get()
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
				ins.changeListRev.Get()
				return ins.set.Err
			}, mBodySize, mCaptionSize, func() {
				mSegmentButton(kit.BtnSecondary, kit.RotateCCWIcon, "重试", false, func() {
					a.refreshInspectorChanges(ch, true)
				})
			})
		case cmEmpty:
			a.inspectorChangeEmpty(ch, ins)
		case cmList:
			a.inspectorChangeFileList(ch, ins)
		}
	})
}

func (a *App) inspectorChangeToolbar(ch *chatSession, ins *mobileInspector) {
	ui.Show(func() bool {
		ch.rev.Get()
		ins.changeListRev.Get()
		if ch.repoProbed && !ch.hasRepos {
			return false
		}
		return !ins.changesLoaded || !ins.set.NoRepo
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(kit.Space3, kit.Space4, kit.Space2, kit.Space4), s.Gap(kit.Space2),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
				a.inspectorScopeTrigger(ins)
				a.inspectorChangeSummaryBadges(ins)
				ui.Box().Style(s.Grow(1), s.MinWidth(0))
				a.inspectorFlatListToggle(ins)
			})
			ui.Show(func() bool {
				ins.changeListRev.Get()
				return len(ins.set.Files) > 0
			}, func() {
				mSearchField(ins.changeFilter, "筛选更改路径…", "筛选更改路径")
			})
		})
	})
}

func (a *App) inspectorScopeTrigger(ins *mobileInspector) {
	multiRepo := func() bool {
		ins.changeListRev.Get()
		return ins.set.MultiRepo
	}
	ui.Show(multiRepo, func() {
		ui.Text("未提交").Style(
			s.FontSize(mCaptionSize), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text),
		)
	}, func() {
		labelFn := func() string {
			ins.changeListRev.Get()
			return inspectorScopeLabel(ins.scope, ins.set)
		}
		ui.ButtonBase().Key("m-scope-btn").
			Label(func() string { return "审阅范围：" + labelFn() }).
			OnClick(func() {
				a.changeBasePicking.Set(false)
				a.changeScopeOpen.Set(true)
			}).Style(
			mInspectorCtrlStyle,
			s.Padding(0, kit.Space2),
			s.Gap(kit.Space1), s.MinWidth(0),
			s.NoShrink(false), s.Shrink(1),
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
		ins.changeListRev.Get()
		return len(ins.set.Files) > 0
	}, func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
			ui.Row().Style(
				s.Height(mInspectorBarH), s.Padding(0, kit.Space2),
				s.Radius(kit.RadiusXS), s.Background(kit.TokenFillSubtle),
				s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Text(func() string {
					ins.changeListRev.Get()
					return strconv.Itoa(len(ins.set.Files))
				}).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			})
			ui.Show(func() bool {
				ins.changeListRev.Get()
				return ins.set.TotalAdded+ins.set.TotalRemoved > 0
			}, func() {
				kit.DiffPillSized(func() (int, int) {
					ins.changeListRev.Get()
					return ins.set.TotalAdded, ins.set.TotalRemoved
				}, mInspectorBarH, mCaptionSize)
			})
		})
	})
}

func (a *App) inspectorFlatListToggle(ins *mobileInspector) {
	isFlat := func() bool {
		ins.changeListRev.Get()
		return ins.flatList
	}
	ui.ButtonBase().Label(func() string {
		if isFlat() {
			return "切换为目录树"
		}
		return "切换为平铺列表"
	}).OnClick(func() {
		ins.flatList = !ins.flatList
		bump(ins.changeListRev)
	}).Style(mInspectorToggleBtnStyle, s.When(isFlat, kit.ActiveFillStyle)).Children(func() {
		ui.Icon(kit.ListIcon).Style(
			s.FontSize(mIconSM),
			s.TextColor(func() s.Color {
				if isFlat() {
					return s.Palette.Accent
				}
				return s.Palette.TextMuted
			}),
		)
	})
}

func (a *App) inspectorChangeBanners(ins *mobileInspector) {
	ui.Show(func() bool {
		ins.changeListRev.Get()
		return ins.set.Err != "" && len(ins.set.Files) > 0
	}, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(kit.Space2, kit.Space4),
			s.Background(kit.BannerBg(s.Palette.Danger)),
			s.BorderColor(s.Palette.Danger), s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Text(func() string {
				ins.changeListRev.Get()
				return ins.set.Err
			}).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.Danger))
		})
	})
	ui.Show(func() bool {
		ins.changeListRev.Get()
		return ins.set.Truncated
	}, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(kit.Space2, kit.Space4),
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
		ins.changeListRev.Get()
		if ins.set.NoRepo {
			kit.PanelEmpty(
				kit.DiffIcon, "不是 Git 仓库", "当前工作目录未包含 Git 仓库",
				mIconLG, mBodySize, mCaptionSize, nil,
			)
			return
		}
		title, hint := kit.ChangeEmptyCopy(mobileChangeScope(ins.scope.Kind), ins.set.ResolvedBase)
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

type mobileChangeRow struct {
	key   string
	rel   string
	depth int
	isDir bool
	flat  bool
}

func (ins *mobileInspector) visibleChangeRows() []mobileChangeRow {
	ins.changeListRev.Get()
	if ins.flatList {
		rows := make([]mobileChangeRow, len(ins.tree.Order))
		for i, rel := range ins.tree.Order {
			rows[i] = mobileChangeRow{key: "p:" + rel, rel: rel, flat: true}
		}
		return rows
	}
	var rows []mobileChangeRow
	var walk func(nodes []string, depth int)
	walk = func(nodes []string, depth int) {
		for _, node := range nodes {
			if !kit.IsDirNode(node) {
				rows = append(rows, mobileChangeRow{key: "f:" + node, rel: node, depth: depth})
				continue
			}
			rows = append(rows, mobileChangeRow{
				key: "d:" + node, rel: node, depth: depth, isDir: true,
			})
			if ins.changeOpenDirs.Has(node) {
				walk(ins.tree.Kids[node], depth+1)
			}
		}
	}
	walk(ins.tree.Roots, 0)
	return rows
}

func (a *App) inspectorChangeFileList(ch *chatSession, ins *mobileInspector) {
	hasMatches := func() bool {
		ins.changeListRev.Get()
		return len(ins.tree.Order) > 0
	}
	ui.Show(hasMatches, func() {
		rowsMemo := ui.NewMemoFunc(ins.visibleChangeRows, slices.Equal)
		list := ui.List(rowsMemo, func(row mobileChangeRow) string { return row.key },
			func(row mobileChangeRow, _ ui.ListRow) {
				if row.isDir {
					a.inspectorChangeDirRow(ch, ins, row)
					return
				}
				a.inspectorChangeRow(ch, ins, row.rel, row.depth, row.flat)
			}).EstimatedRowHeight(mTreeRowH)
		list.KeyboardDismiss().
			TrackScroll(ins.changeListScroll).
			PullToRefresh(ins.changesRefreshing, func() {
				ins.changesRefreshing.Set(true)
				a.refreshInspectorChanges(ch, true)
			}).
			Style(
				s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
				s.Padding(0, kit.Space2, kit.Space4, kit.Space2),
			)
	}, func() {
		ui.ScrollView().
			KeyboardDismiss().
			PullToRefresh(ins.changesRefreshing, func() {
				ins.changesRefreshing.Set(true)
				a.refreshInspectorChanges(ch, true)
			}).
			Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
			Children(func() {
				kit.PanelEmpty(
					kit.SearchIcon, "没有匹配的更改", "", mIconLG, mBodySize, mCaptionSize,
					func() {
						mSegmentButton(kit.BtnSecondary, nil, "清除筛选", false, func() {
							ins.changeFilter.Set("")
						})
					},
				)
			})
	})
}

func (a *App) inspectorChangeDirRow(ch *chatSession, ins *mobileInspector, row mobileChangeRow) {
	node := row.rel
	isOpen := func() bool { return ins.changeOpenDirs.Has(node) }
	labelFn := func() string {
		ins.changeListRev.Get()
		return ins.tree.NodeLabel(node)
	}
	indent := float32(row.depth) * kit.Space4
	ui.ButtonBase().Key("chg-dir-"+node).Label(labelFn).
		OnClick(func() {
			if ins.changeOpenDirs.PeekHas(node) {
				ins.changeOpenDirs.Delete(node)
			} else {
				ins.changeOpenDirs.Add(node)
			}
		}).
		OnLongPress(func() {
			a.openInspectorChangeMenu(ch, node)
		}).Style(
		s.Width(s.Fill), s.MinHeight(mTreeRowH),
		s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space2+indent),
		s.Radius(kit.RadiusSM), s.Align(s.Center), s.Justify(s.Start), s.Gap(kit.Space2),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		kit.TreeChevron(isOpen, kit.IconSM)
		kit.TreeDirContent(isOpen, labelFn, mTreeRowMetrics)
	})
}

func (a *App) inspectorChangeRow(
	ch *chatSession, ins *mobileInspector, rel string, depth int, showDir bool,
) {
	chgFn := func() ws.FileChange {
		ins.changeListRev.Get()
		return ins.filesByPath[rel]
	}
	indent := float32(depth) * kit.Space4
	padLeft := kit.Space2 + indent
	if !showDir {
		padLeft += mTreeArrowSlot
	}
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	ui.ButtonBase().Key("chg-file-"+rel).Label(rel).
		OnClick(func() {
			a.openInspectorChange(ch, rel)
		}).
		OnLongPress(func() {
			a.openInspectorChangeMenu(ch, rel)
		}).Style(
		s.Width(s.Fill), s.MinHeight(mTreeRowH),
		s.Padding(kit.Space1, kit.Space2, kit.Space1, padLeft),
		s.Radius(kit.RadiusSM), s.Align(s.Center), s.Justify(s.Start), s.Gap(kit.Space2),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(rel), mIconSM)
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(name).Style(s.FontSize(mUISize), s.SingleLine(true), s.MinWidth(0))
			if showDir && dir != "" {
				ui.Text(dir).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.MinWidth(0),
				)
			} else {
				ui.Show(func() bool {
					chg := chgFn()
					return chg.Kind == ws.ChangeRenamed && chg.OrigRel != "" &&
						chg.OrigRel != chg.Path
				}, func() {
					ui.Text(func() string { return "← " + chgFn().OrigRel }).Style(
						s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.MinWidth(0),
					)
				})
			}
		})
		ui.Show(func() bool {
			chg := chgFn()
			return chg.Added+chg.Removed > 0
		}, func() {
			kit.DiffPillSized(func() (int, int) {
				chg := chgFn()
				return chg.Added, chg.Removed
			}, mRowBadgeH, kit.CaptionSize)
		})
		kit.ChangeKindTag(
			func() string { return chgFn().Kind.Letter() },
			func() kit.ChangeStatus { return mobileChangeStatus(chgFn().Kind) },
			mCaptionSize, s.Semibold,
		)
	})
}

func mobileChangeScope(k ws.ChangeScopeKind) kit.ChangeScope {
	switch k {
	case ws.ScopeUncommitted:
		return kit.ChangeScopeUncommitted
	case ws.ScopeStaged:
		return kit.ChangeScopeStaged
	case ws.ScopeUnstaged:
		return kit.ChangeScopeUnstaged
	case ws.ScopeBranch:
		return kit.ChangeScopeBranch
	case ws.ScopeCommit:
		return kit.ChangeScopeCommit
	default:
		return kit.ChangeScopeUnknown
	}
}

func mobileChangeStatus(k ws.ChangeKind) kit.ChangeStatus {
	switch k {
	case ws.ChangeModified:
		return kit.ChangeStatusModified
	case ws.ChangeAdded:
		return kit.ChangeStatusAdded
	case ws.ChangeDeleted:
		return kit.ChangeStatusDeleted
	case ws.ChangeRenamed:
		return kit.ChangeStatusRenamed
	case ws.ChangeConflict:
		return kit.ChangeStatusConflict
	default:
		return kit.ChangeStatusUnknown
	}
}

// ---- 更改详情态 ----

func (a *App) inspectorChangeDetailBody(
	c *ui.Context, ch *chatSession, ins *mobileInspector, rel string,
) {
	dvFn := func() *mobileDiffView {
		ins.rev.Get()
		return ins.diffViews[rel]
	}
	dv := ins.diffViews[rel]
	if dv == nil || (!dv.loaded && !dv.loading && dv.kind != ws.DiffViewNote) {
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
			a.inspectorDiffFooter(ch, ins, dv, chgFn)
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
		case ins.ignoreWSSig.Get() && chg.OldRef != "" && chg.NewRef != "" &&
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
				ins.ignoreWSSig.Set(false)
				a.applyInspectorDiffOptions(ch)
			})
		},
	)
}

func (a *App) inspectorDiffText(c *ui.Context, dv *mobileDiffView) {
	dv.diff.Theme = kit.CanvasCodeTheme(a.peekScheme())
	dv.diff.Font = editor.Font{Family: mCodeFontFamily, Size: mCodeSize}
	editor.DiffView(dv.diff).Style(s.Width(s.Fill), s.Height(s.Fill))
	ui.Watch(func() bool {
		return !dv.diff.Comparing()
	}, func(ready, _ bool) {
		if ready && dv.firstHunkPending {
			dv.firstHunkPending = false
			dv.diff.GoToHunk(0)
			bump(dv.rev)
		}
	})
	if dv.firstHunkPending {
		c.Post(func() {
			if dv.diff != nil && !dv.diff.Comparing() && dv.firstHunkPending {
				dv.firstHunkPending = false
				dv.diff.GoToHunk(0)
				bump(dv.rev)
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
		maxW := float32(mSVGMaxW)
		if winW > 0 {
			maxW = max(mImageMinW, winW-kit.Space4*4)
		}
		return min(1, maxW/float32(max(pw, 1)), mDiffImageMaxH/float32(max(ph, 1)))
	}
	ui.Column().Style(
		mCardGroupStyle, s.Padding(kit.Space3), s.Gap(kit.Space2),
	).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center),
		).Children(func() {
			ui.Text(label).Style(s.FontSize(mCaptionSize), s.FontWeight(s.Semibold))
			ui.Textf("%d×%d · %s", img.width, img.height, ws.FormatBytes(img.size)).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.ButtonBase().Label("查看"+label+"大图").OnClick(func() {
			a.openLightbox(img.bmp)
		}).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			frame := ui.Box().Style(
				s.Radius(kit.RadiusMD), s.BorderWidth(1),
				s.BorderColor(kit.TokenBorderSubtle), s.Overflow(s.Clip),
			)
			frame.Draw(func(p *ui.Painter, r ui.Rect) {
				kit.DrawCheckerboard(p, r, kit.CheckerCell)
			})
			frame.Children(func() {
				ui.Image(img.bmp).Style(
					s.Width(func() float32 { return float32(pw) * imgScale() }),
					s.Height(func() float32 { return float32(ph) * imgScale() }),
				)
			})
		})
	})
}

func (a *App) inspectorDiffFooter(
	ch *chatSession, ins *mobileInspector, dv *mobileDiffView,
	chgFn func() ws.FileChange,
) {
	ui.Row().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(kit.Space2, kit.Space3),
		s.Align(s.Center), s.Gap(kit.Space2),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.TokenBorderSubtle),
	).Children(func() {
		a.inspectorDiffNavButtons(ch, ins, dv)
		ui.Box().Style(s.Grow(1), s.MinWidth(0))
		ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space2), s.NoShrink(true)).Children(func() {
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
	})
}

func (a *App) inspectorDiffNavButtons(
	ch *chatSession, ins *mobileInspector, dv *mobileDiffView,
) {
	canPrevFile := func() bool {
		ins.changeListRev.Get()
		return slices.Index(ins.tree.Order, dv.rel) > 0
	}
	canNextFile := func() bool {
		ins.changeListRev.Get()
		idx := slices.Index(ins.tree.Order, dv.rel)
		return idx >= 0 && idx < len(ins.tree.Order)-1
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(0), s.NoShrink(true)).Children(func() {
		diffFooterIconBtn("上一个文件", kit.ChevronLeftIcon,
			func() bool { return !canPrevFile() },
			func() { a.stepInspectorChange(ch, -1) })
		diffFooterIconBtn("下一个文件", kit.ChevronIcon,
			func() bool { return !canNextFile() },
			func() { a.stepInspectorChange(ch, 1) })
		ui.Show(func() bool {
			dv.rev.Get()
			return dv.diff != nil && !dv.diff.Comparing() && len(dv.diff.Hunks()) > 1
		}, func() {
			diffFooterIconBtn("上一处改动", kit.ArrowUpIcon, false, func() {
				if dv.diff != nil {
					dv.diff.Run(editor.PreviousHunk)
				}
			})
			diffFooterIconBtn("下一处改动", kit.ArrowDownIcon, false, func() {
				if dv.diff != nil {
					dv.diff.Run(editor.NextHunk)
				}
			})
		})
	})
}

func diffFooterIconBtn[D ui.BoolValue](
	label string, glyph *ui.SVG, disabled D, onClick func(),
) {
	ui.ButtonBase().Label(label).Disabled(disabled).OnClick(onClick).
		Style(mCompactIconBtnStyle).Children(func() {
		ui.Icon(glyph).Style(s.FontSize(mIconSM), s.TextColor(s.Palette.Text))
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
			ins.changeListRev.Get()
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
			selected := ins.scope.Kind == ws.ScopeCommit && ins.scope.Commit == cm.Hash
			scopeSheetRow(cm.Short+" · "+cm.Subject, kit.Ago(cm.At), selected, func() {
				pick(ws.ChangeScope{
					Kind:    ws.ScopeCommit,
					Commit:  cm.Hash,
					Short:   cm.Short,
					Subject: cm.Subject,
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
			ins.changeListRev.Get()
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
					sub := "本地分支"
					if opt.Kind == ws.BranchRemote {
						sub = "远程分支"
					} else if opt.Kind == ws.BranchDetached {
						sub = "分离 HEAD"
					}
					scopeSheetRow(opt.Name, sub, opt.Name == target, func() {
						a.changeBasePicking.Set(false)
						a.changeScopeOpen.Set(false)
						a.setInspectorChangeScope(ch, ws.ChangeScope{
							Kind:    ws.ScopeBranch,
							BaseRef: opt.Name,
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
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(kit.Space1)).Children(func() {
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
							a.applyInspectorDiffOptions(ch)
						})
					})
					ui.Divider()
					ui.Row().Style(mSheetRowStyle).Children(func() {
						ui.Text("忽略空白差异").Style(s.FontSize(mUISize), s.Grow(1))
						mSwitch(ins.ignoreWSSig, "忽略空白差异", false, func() {
							a.applyInspectorDiffOptions(ch)
						})
					})
				})
			})
		})
	})
}
