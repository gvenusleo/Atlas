package mobile

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

func (a *App) inspectorFileDetailBar(ch *chatSession, ins *mobileInspector, rel string) {
	ui.Row().Style(
		s.Width(s.Fill), s.MinHeight(mTopBarHeight), s.Padding(kit.Space1, kit.Space2),
		s.Align(s.Center), s.Gap(kit.Space1),
	).Children(func() {
		ui.ButtonBase().Label("返回文件列表").OnClick(func() {
			ins.cancelDownload()
			a.fileActionsOpen.Set(false)
			ins.activeFile = ""
			bump(ins.rev)
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.ChevronLeftIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.Text))
		})
		inspectorDetailPathTitle(ins.cwd, rel)
		ui.Row().Style(s.Align(s.Center), s.Gap(0), s.NoShrink(true)).Children(func() {
			ui.DynamicOn(func() *mobileFileView {
				ins.rev.Get()
				return ins.fileViews[rel]
			}, func(fv *mobileFileView) {
				if fv != nil {
					a.inspectorFileDetailActions(ch, ins, fv)
				}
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

func (a *App) inspectorFileDetailActions(
	ch *chatSession, ins *mobileInspector, fv *mobileFileView,
) {
	canTogglePreview := func() bool {
		fv.rev.Get()
		return fv.ed != nil && (ws.IsMarkdown(fv.rel) || ws.IsCSV(fv.rel) ||
			(ws.IsSVG(fv.rel) && fv.svg != nil))
	}
	ui.Show(canTogglePreview, func() {
		ui.ButtonBase().Label(func() string {
			if fv.renderSig.Get() {
				return "查看源码"
			}
			return "查看预览"
		}).OnClick(func() {
			fv.renderSig.Set(!fv.renderSig.Peek())
		}).Style(mIconButtonStyle).Children(func() {
			ui.DynamicOn(fv.renderSig.Get, func(rendered bool) {
				glyph := kit.EyeIcon
				if rendered {
					glyph = kit.CodeIcon
				}
				ui.Icon(glyph).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
	ui.Show(func() bool {
		fv.rev.Get()
		return fv.ed != nil && !fv.renderSig.Get() && !ws.IsMarkdown(fv.rel)
	}, func() {
		ui.ButtonBase().Label("切换自动换行").OnClick(func() {
			ins.fileWrap = !ins.fileWrap
			a.applyInspectorFileWrap(ch)
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.ScrollIcon).Style(
				s.FontSize(mIconMD),
				s.TextColor(func() s.Color {
					ins.rev.Get()
					if ins.fileWrap {
						return s.Palette.Accent
					}
					return s.Palette.TextMuted
				}),
			)
		})
	})
	ui.Show(func() bool {
		fv.rev.Get()
		return fv.canExport()
	}, func() {
		ui.ButtonBase().Label("文件操作").OnClick(func() {
			a.fileActionsOpen.Set(true)
		}).Style(mIconButtonStyle).Children(func() {
			ui.Icon(kit.MoreIcon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func (a *App) inspectorFilesBody(
	c *ui.Context, ch *chatSession, ins *mobileInspector,
) {
	activeFn := func() string {
		ins.rev.Get()
		return ins.activeFile
	}
	ui.DynamicOn(activeFn, func(rel string) {
		if rel != "" {
			a.inspectorFileDetailBody(c, ch, ins, rel)
			return
		}
		a.inspectorFilesListBody(c, ch, ins)
	})
}

func (a *App) inspectorFilesListBody(
	c *ui.Context, ch *chatSession, ins *mobileInspector,
) {
	mounted := false
	ui.Watch(ins.fileFilter.Get, func(q, _ string) {
		if !mounted {
			mounted = true
			return
		}
		a.scheduleInspectorFileSearch(ch, q)
	})
	loadingNow := func() bool {
		ins.treeRev.Get()
		return ins.filesLoading && len(ins.kids[""]) == 0
	}
	showSpinner := delayedFlag(c, loadingNow, mLoadingDelay)

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr).Children(func() {
		ui.Box().Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(kit.Space3, kit.Space4, kit.Space2, kit.Space4),
		).Children(func() {
			mSearchField(ins.fileFilter, "搜索工作区文件…", "搜索工作区文件")
		})
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			ui.Show(func() bool {
				return strings.TrimSpace(ins.fileFilter.Get()) != ""
			}, func() {
				a.inspectorFileSearchList(ch, ins)
			}, func() {
				a.inspectorFileTreeList(ch, ins, showSpinner)
			})
		})
		a.inspectorListDownloadBar(ins)
	})
}

func (a *App) inspectorFileSearchList(ch *chatSession, ins *mobileInspector) {
	ui.Dynamic(func() {
		ins.searchRev.Get()
		if ins.searchLoading && len(ins.searchResults) == 0 {
			kit.PanelLoadingSpinner("正在搜索文件…", loading.Ring)
			return
		}
		if ins.searchErr != "" && len(ins.searchResults) == 0 {
			kit.PanelError("搜索文件失败", ins.searchErr, mBodySize, mCaptionSize, func() {
				mSegmentButton(kit.BtnSecondary, kit.RotateCCWIcon, "重试", false, func() {
					a.scheduleInspectorFileSearch(ch, ins.fileFilter.Peek())
				})
			})
			return
		}
		if len(ins.searchResults) == 0 {
			kit.PanelEmpty(
				kit.SearchIcon, "没有匹配的文件", "", mIconLG, mBodySize, mCaptionSize, nil,
			)
			return
		}
		ui.ScrollView().
			KeyboardDismiss().
			TrackScroll(ins.filterScroll).
			Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
			Children(func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(0, kit.Space2, kit.Space4, kit.Space2),
				).Children(func() {
					for _, rel := range ins.searchResults {
						a.inspectorFileSearchRow(ch, rel)
					}
				})
			})
	})
}

func (a *App) inspectorFileSearchRow(ch *chatSession, rel string) {
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	ui.ButtonBase().Key("file-hit-"+rel).Label(rel).
		OnClick(func() {
			a.openInspectorFile(ch, rel, 0)
		}).
		OnLongPress(func() {
			a.openInspectorFilePathMenu(ch, rel, false)
		}).Style(
		s.Width(s.Fill), s.MinHeight(mTreeRowH),
		s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space2),
		s.Radius(kit.RadiusSM), s.Align(s.Center), s.Justify(s.Start), s.Gap(kit.Space2),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(rel), mIconSM)
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(name).Style(s.FontSize(mUISize), s.SingleLine(true), s.MinWidth(0))
			if dir != "" {
				ui.Text(dir).Style(
					s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.MinWidth(0),
				)
			}
		})
	})
}

func (a *App) inspectorFileTreeList(
	ch *chatSession, ins *mobileInspector, showSpinner *ui.Signal[bool],
) {
	type treeMode uint8
	const (
		tmLoading treeMode = iota
		tmError
		tmEmpty
		tmReady
	)
	mode := func() treeMode {
		ins.treeRev.Get()
		roots, loaded := ins.kids[""]
		switch {
		case ins.filesErr != "" && len(roots) == 0:
			return tmError
		case !loaded:
			return tmLoading
		case len(roots) == 0:
			return tmEmpty
		default:
			return tmReady
		}
	}
	ui.DynamicOn(mode, func(m treeMode) {
		switch m {
		case tmLoading:
			ui.Show(showSpinner, func() {
				kit.PanelLoadingSpinner("正在读取目录…", loading.Ring)
			})
		case tmError:
			kit.PanelError("无法读取目录", func() string {
				ins.treeRev.Get()
				return ins.filesErr
			}, mBodySize, mCaptionSize, func() {
				mSegmentButton(kit.BtnSecondary, kit.RotateCCWIcon, "重试", false, func() {
					a.refreshInspectorFiles(ch)
				})
			})
		case tmEmpty:
			kit.PanelEmpty(kit.FolderIcon, "目录为空", "", mIconLG, mBodySize, mCaptionSize, nil)
		case tmReady:
			ui.ScrollView().
				KeyboardDismiss().
				TrackScroll(ins.treeScroll).
				PullToRefresh(ins.filesRefreshing, func() { a.refreshInspectorFiles(ch) }).
				Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
				Children(func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(0, kit.Space2, kit.Space4, kit.Space2),
					).Children(func() {
						a.renderInspectorDirChildren(ch, ins, "", 0)
					})
				})
		}
	})
}

type inspectorTreeEntry struct {
	path  string
	isDir bool
}

func (e inspectorTreeEntry) key() string {
	if e.isDir {
		return "d:" + e.path
	}
	return "f:" + e.path
}

func (a *App) renderInspectorDirChildren(
	ch *chatSession, ins *mobileInspector, dir string, depth int,
) {
	itemsMemo := ui.NewMemoFunc(func() []inspectorTreeEntry {
		ins.treeRev.Get()
		kids := ins.kids[dir]
		out := make([]inspectorTreeEntry, len(kids))
		for i, p := range kids {
			out[i] = inspectorTreeEntry{path: p, isDir: ins.isDir[p]}
		}
		return out
	}, slices.Equal)
	ui.For(itemsMemo, func(item inspectorTreeEntry) string { return item.key() },
		func(item inspectorTreeEntry) {
			if item.isDir {
				a.renderInspectorDirRow(ch, ins, item.path, depth)
				return
			}
			a.renderInspectorFileRow(ch, item.path, depth)
		})
}

func (a *App) renderInspectorDirRow(
	ch *chatSession, ins *mobileInspector, p string, depth int,
) {
	isOpen := func() bool { return ins.openDirs.Has(p) }
	indent := float32(depth) * kit.Space4
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.ButtonBase().Key("ft-dir-"+p).Label(path.Base(p)).
			OnClick(func() {
				a.toggleInspectorDir(ch, p)
			}).
			OnLongPress(func() {
				a.openInspectorFilePathMenu(ch, p, true)
			}).Style(
			s.Width(s.Fill), s.MinHeight(mTreeRowH),
			s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space2+indent),
			s.Radius(kit.RadiusSM), s.Align(s.Center), s.Justify(s.Start), s.Gap(kit.Space2),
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
			ui.Text(path.Base(p)).Style(
				s.FontSize(mUISize), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		})
		ui.Show(isOpen, func() {
			a.renderInspectorDirChildren(ch, ins, p, depth+1)
		})
	})
}

func (a *App) renderInspectorFileRow(ch *chatSession, p string, depth int) {
	indent := float32(depth) * kit.Space4
	ui.ButtonBase().Key("ft-file-"+p).Label(path.Base(p)).
		OnClick(func() {
			a.openInspectorFile(ch, p, 0)
		}).
		OnLongPress(func() {
			a.openInspectorFilePathMenu(ch, p, false)
		}).Style(
		s.Width(s.Fill), s.MinHeight(mTreeRowH),
		s.Padding(kit.Space1, kit.Space2, kit.Space1, kit.Space2+indent+kit.IconSM+kit.Space2),
		s.Radius(kit.RadiusSM), s.Align(s.Center), s.Justify(s.Start), s.Gap(kit.Space2),
		s.Hover(s.Background(kit.TokenFillHover)),
		s.Pressed(s.Background(kit.TokenFillPressed)),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(p), mIconSM)
		ui.Text(path.Base(p)).Style(
			s.FontSize(mUISize), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
	})
}

// ---- 只读文件详情态 ----

func (a *App) inspectorFileDetailBody(
	c *ui.Context, ch *chatSession, ins *mobileInspector, rel string,
) {
	fvFn := func() *mobileFileView {
		ins.rev.Get()
		return ins.fileViews[rel]
	}
	if fv := ins.fileViews[rel]; fv == nil || (!fv.loaded && !fv.loading && fv.note == "") {
		c.Post(func() {
			if a.current == ch && ch.inspector == ins && ins.activeFile == rel {
				a.openInspectorFile(ch, rel, 0)
			}
		})
	}
	ui.DynamicOn(fvFn, func(fv *mobileFileView) {
		if fv == nil {
			kit.PanelLoadingSpinner("正在读取文件…", loading.Ring)
			return
		}
		ui.Column().Key("m-file-detail-"+rel).Style(
			s.Width(s.Fill), s.Height(s.Fill), mPageFadeAttr,
		).Children(func() {
			ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				a.inspectorFileContent(ch, ins, fv)
			})
			a.inspectorFileDownloadBar(ins, fv)
			a.inspectorFileFooter(ch, fv)
		})
	})
}

type mFileBodyKey struct {
	mode       uint8 // 0=loading, 1=note/pdf, 2=image, 3=md, 4=csv, 5=svg, 6=source
	ed         *editor.State
	render     bool
	contentVer uint64 // 内容变化时可靠重建预览，选区变化不重建只读编辑器
}

func (a *App) inspectorFileContent(
	ch *chatSession, ins *mobileInspector, fv *mobileFileView,
) {
	keyFn := func() mFileBodyKey {
		fv.rev.Get()
		render := fv.renderSig.Get()
		switch {
		case !fv.loaded && (fv.loading || fv.note == ""):
			return mFileBodyKey{mode: 0}
		case fv.kind == ws.FileNote || fv.kind == ws.FilePDF || fv.note != "":
			return mFileBodyKey{mode: 1, contentVer: fv.contentVer}
		case fv.kind == ws.FileImage && fv.img != nil:
			return mFileBodyKey{mode: 2, contentVer: fv.contentVer}
		case fv.ed == nil:
			return mFileBodyKey{mode: 1, contentVer: fv.contentVer}
		case render && ws.IsMarkdown(fv.rel):
			return mFileBodyKey{mode: 3, ed: fv.ed, render: true, contentVer: fv.contentVer}
		case render && ws.IsCSV(fv.rel):
			return mFileBodyKey{mode: 4, ed: fv.ed, render: true, contentVer: fv.contentVer}
		case render && ws.IsSVG(fv.rel) && fv.svg != nil:
			return mFileBodyKey{mode: 5, ed: fv.ed, render: true, contentVer: fv.contentVer}
		default:
			return mFileBodyKey{mode: 6, ed: fv.ed, render: false}
		}
	}
	ui.DynamicOn(keyFn, func(k mFileBodyKey) {
		switch k.mode {
		case 0:
			kit.PanelLoadingSpinner("正在读取文件…", loading.Ring)
		case 1:
			a.inspectorFileNoteView(ch, ins, fv)
		case 2:
			a.inspectorRasterPreview(fv)
		case 3:
			a.inspectorMarkdownPreview(ch, fv)
		case 4:
			a.inspectorCSVPreview(fv)
		case 5:
			a.inspectorSVGPreview(fv)
		case 6:
			a.inspectorSourcePreview(fv)
		}
	})
}

func (a *App) inspectorFileNoteView(
	ch *chatSession, ins *mobileInspector, fv *mobileFileView,
) {
	msg := fv.note
	if msg == "" {
		msg = "无法预览此文件"
	}
	if !fv.canExport() {
		kit.PanelEmpty(kit.FolderIcon, msg, "", mIconLG, mBodySize, mCaptionSize, nil)
		return
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Justify(s.Center), s.Align(s.Center),
		s.Padding(kit.Space6), s.Gap(kit.Space3),
	).Children(func() {
		kit.RenderFileIconSized(kit.FileIcon(fv.rel), mIconLG)
		ui.Text(msg).Style(
			s.FontSize(mBodySize), s.FontWeight(s.Medium), s.TextAlign(s.Center),
		)
		ui.Text(func() string {
			ins.dl.rev.Get()
			if ins.isDownloadingFile(fv.rel) {
				return formatDownloadProgress(ins.dl.written, ins.dl.total, fv.stat.Size)
			}
			return "文件大小 " + ws.FormatBytes(fv.stat.Size)
		}).Style(
			s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center),
		)
		ui.Show(func() bool {
			ins.dl.rev.Get()
			return ins.isDownloadingFile(fv.rel)
		}, func() {
			mSegmentButton(kit.BtnSecondary, kit.CloseIcon, "取消下载", false, ins.cancelDownload)
		}, func() {
			ui.Row().Style(
				s.Gap(kit.Space2), s.Wrap(true), s.Justify(s.Center),
			).Children(func() {
				mSegmentButton(kit.BtnPrimary, kit.OpenFileIcon, "用其他应用打开", false, func() {
					a.exportInspectorFile(ch, ins, fv, fileExportOpen)
				})
				mSegmentButton(kit.BtnSecondary, kit.DownloadIcon, "保存到本机", false, func() {
					a.exportInspectorFile(ch, ins, fv, fileExportSave)
				})
			})
		})
	})
}

func (a *App) inspectorListDownloadBar(ins *mobileInspector) {
	ui.Show(func() bool {
		ins.dl.rev.Get()
		return ins.isDownloadingList()
	}, func() {
		downloadProgressBar(func() string {
			ins.dl.rev.Get()
			return formatListDownloadProgress(ins.cwd, ins.dl.rel, ins.dl.written, ins.dl.total)
		}, ins.cancelDownload)
	})
}

func (a *App) inspectorFileDownloadBar(ins *mobileInspector, fv *mobileFileView) {
	ui.Show(func() bool {
		fv.rev.Get()
		ins.dl.rev.Get()
		return ins.isDownloadingFile(fv.rel) && fv.isPreviewable()
	}, func() {
		downloadProgressBar(func() string {
			ins.dl.rev.Get()
			return formatDownloadProgress(ins.dl.written, ins.dl.total, fv.stat.Size)
		}, ins.cancelDownload)
	})
}

func downloadProgressBar(textFn func() string, onCancel func()) {
	ui.Row().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(kit.Space2, kit.Space3),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(kit.Space2),
		s.Background(kit.TokenFillSubtle),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.TokenBorderSubtle),
	).Children(func() {
		ui.Text(textFn).Style(
			s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		mCompactButton(kit.BtnSecondary, kit.CloseIcon, "取消", false, onCancel)
	})
}

func (a *App) inspectorSourcePreview(fv *mobileFileView) {
	fv.ed.Theme = kit.CanvasCodeTheme(a.peekScheme())
	fv.ed.Font = editor.Font{Family: mCodeFontFamily, Size: mCodeSize}
	editor.View(fv.ed).Style(s.Width(s.Fill), s.Height(s.Fill))
}

func (a *App) inspectorMarkdownPreview(ch *chatSession, fv *mobileFileView) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Padding(kit.Space4)).Children(func() {
			ui.DynamicOn(func() string { return a.themeCfg.Get().Palette }, func(palette string) {
				baseDir := kit.LinkBaseDir(ch.cwd, fv.rel)
				opts := a.makeMarkdownOptions(
					&a.md, palette, ch, &fv.mdImages, baseDir, fv.anchorSig, &fv.mermaid,
				)
				view := markdown.View(fv.text, opts)
				fv.mdView = view
				ui.OnCleanup(func() {
					if fv.mdView == view {
						fv.mdView = nil
					}
				})
			})
		})
	})
}

func (a *App) inspectorCSVPreview(fv *mobileFileView) {
	tbl := fv.csv
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		if note := tbl.Note(); note != "" {
			ui.Text(note).Style(
				s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
				s.Padding(kit.Space2, kit.Space4),
			)
		}
		if len(tbl.Head) == 0 {
			if tbl.Note() == "" {
				kit.PanelEmpty(
					kit.FolderIcon, "文件是空的", "", mIconLG, mBodySize, mCaptionSize, nil,
				)
			}
			return
		}
		orderMemo := ui.NewMemoFunc(func() []int {
			ord := fv.sortSig.Get()
			col, err := strconv.Atoi(ord.Column)
			if err != nil {
				col = -1
			}
			return tbl.Order(col, ord.Descending)
		}, nil)
		cols := make([]ui.TableColumn, tbl.Width())
		for i := range cols {
			title := ""
			if i < len(tbl.Head) {
				title = tbl.Head[i]
			}
			cols[i] = ui.TableColumn{
				Title: title, ID: strconv.Itoa(i), Sortable: true, Width: mCSVColW,
			}
		}
		ui.Table(orderMemo, func(rowIdx int) int { return rowIdx }, cols,
			func(rowIdx, col int) {
				ui.Text(tbl.Cell(rowIdx, col)).Style(s.FontSize(mCaptionSize), s.SingleLine(true))
			}).Sort(fv.sortSig).VirtualColumns().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
	})
}

func (a *App) inspectorRasterPreview(fv *mobileFileView) {
	c := ui.Current()
	pw, ph := fv.img.Size()
	imgScale := func() float32 {
		winW := c.Size().Get().Width
		maxW := float32(mSVGMaxW)
		if winW > 0 {
			maxW = max(mImageMinW, winW-kit.Space4*2)
		}
		return min(1, maxW/float32(max(pw, 1)), mFileImageMaxH/float32(max(ph, 1)))
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Padding(kit.Space4), s.Gap(kit.Space3),
	).Children(func() {
		ui.ButtonBase().Label("查看大图").OnClick(func() {
			a.openLightbox(fv.img)
		}).Style(s.Radius(kit.RadiusMD)).Children(func() {
			frame := ui.Box().Style(
				s.Radius(kit.RadiusMD), s.BorderWidth(1),
				s.BorderColor(kit.TokenBorderSubtle), s.Overflow(s.Clip),
			)
			frame.Draw(func(p *ui.Painter, r ui.Rect) {
				kit.DrawCheckerboard(p, r, kit.CheckerCell)
			})
			frame.Children(func() {
				ui.Image(fv.img).Style(
					s.Width(func() float32 { return float32(pw) * imgScale() }),
					s.Height(func() float32 { return float32(ph) * imgScale() }),
				)
			})
		})
		ui.Textf("%d×%d · %s · 轻点缩放查看", fv.imgW, fv.imgH, ws.FormatBytes(fv.stat.Size)).Style(
			s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
		)
	})
}

func (a *App) inspectorSVGPreview(fv *mobileFileView) {
	ui.Box().Style(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Padding(kit.Space4),
	).Children(func() {
		frame := ui.Box().Style(
			s.Padding(kit.Space3), s.Radius(kit.RadiusMD), s.BorderWidth(1),
			s.BorderColor(kit.TokenBorderSubtle), s.Overflow(s.Clip),
		)
		frame.Draw(func(p *ui.Painter, r ui.Rect) {
			kit.DrawCheckerboard(p, r, kit.CheckerCell)
		})
		frame.Children(func() {
			ui.Image(fv.svg).Style(s.MaxWidth(mSVGMaxW), s.MaxHeight(mSVGMaxH))
		})
	})
}

func (a *App) inspectorFileFooter(ch *chatSession, fv *mobileFileView) {
	ui.Row().Style(
		s.Width(s.Fill), s.NoShrink(true),
		s.Padding(kit.Space2, kit.Space3),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(kit.Space2),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.TokenBorderSubtle),
	).Children(func() {
		ui.Text(func() string {
			fv.rev.Get()
			if fv.stat.Mtime != 0 {
				return "只读 · " + ws.FormatBytes(fv.stat.Size)
			}
			return "只读"
		}).Style(s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted))
		mCompactButton(kit.BtnPrimary, nil, func() string {
			fv.rev.Get()
			return quoteFileButtonLabel(fv)
		}, false, func() {
			a.quoteInspectorFile(ch, fv)
		})
	})
}

func (a *App) fileActionsSheet() {
	uimobile.Sheet(a.fileActionsOpen, uimobile.SheetOptions{
		Detents: []float32{0.34},
		Label:   "文件操作",
	}, func() {
		ui.DynamicOn(a.currentSig.Get, func(ch *chatSession) {
			if ch == nil || ch.inspector == nil {
				return
			}
			ins := ch.inspector
			ui.DynamicOn(func() *mobileFileView {
				ins.rev.Get()
				if ins.activeFile == "" {
					return nil
				}
				return ins.fileViews[ins.activeFile]
			}, func(fv *mobileFileView) {
				if fv == nil {
					return
				}
				name := path.Base(kit.CleanWorkspaceRel(ins.cwd, fv.rel))
				sheetScaffold(name, nil, func() {
					sheetDoneButton("完成", func() { a.fileActionsOpen.Set(false) })
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(kit.Space3)).Children(func() {
						ui.Text(func() string {
							fv.rev.Get()
							if fv.stat.Mtime != 0 {
								return "文件大小 " + ws.FormatBytes(fv.stat.Size)
							}
							return ""
						}).Style(
							s.FontSize(mCaptionSize), s.TextColor(s.Palette.TextMuted),
							s.Padding(0, kit.Space1),
						)
						ui.Column().Style(mCardGroupStyle).Children(func() {
							fileActionSheetRow(
								kit.OpenFileIcon, "用其他应用打开",
								func() { a.exportInspectorFile(ch, ins, fv, fileExportOpen) },
							)
							ui.Divider()
							fileActionSheetRow(
								kit.DownloadIcon, "保存到本机",
								func() { a.exportInspectorFile(ch, ins, fv, fileExportSave) },
							)
						})
					})
				})
			})
		})
	})
}

func fileActionSheetRow(icon *ui.SVG, label string, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(mSheetRowStyle).Children(func() {
		ui.Icon(icon).Style(s.FontSize(mIconMD), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(mUISize), s.Grow(1), s.MinWidth(0))
	})
}
