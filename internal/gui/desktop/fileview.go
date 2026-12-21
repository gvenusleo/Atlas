package desktop

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

const imageInset = space4

const (
	csvVirtualMinCols = 12
	csvColumnWidth    = 120
	checkerCell       = 8
)

// filesCard 渲染检查器中的「文件」面板正文：顶部文件标签栏、左侧文件树、右侧文件内容。
func (a *App) filesCard(ch *chat) {
	fp := ch.files
	if fp == nil {
		return
	}

	activeTab := func() *fileTab {
		if fp.active >= 0 && fp.active < len(fp.tabs) {
			return fp.tabs[fp.active]
		}
		return nil
	}
	card := ui.Column().Key("files-card").Style(s.Grow(1), s.MinHeight(0)).
		Focusable().Ref(&fp.focus)
	card.OnShortcut(ui.Cmd, ui.KeyW, func() {
		if tb := activeTab(); tb != nil && a.unsaved.ch == nil {
			a.closeFileTab(ch, tb)
			if a.unsaved.open == nil || !a.unsaved.open.Peek() {
				fp.focus.Focus()
			}
		}
	}).OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft, func() { a.stepFileTab(ch, -1) }).
		OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight, func() { a.stepFileTab(ch, 1) }).
		OnShortcut(ui.Cmd, ui.KeyF, func() {
			tb := activeTab()
			if tb == nil {
				return
			}
			if tb.pdf != nil {
				tb.pdf.openFind()
				return
			}
			if tb.ed != nil && peekSig(tb.renderSig) &&
				(isMarkdown(tb.path) || isCSV(tb.path)) {
				tb.findOpen.Set(true)
			}
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			tb := activeTab()
			if tb == nil || tb.pdf == nil || !tb.pdf.hasDocument() {
				return false
			}
			switch {
			case (ev.Mods == ui.Cmd || ev.Mods == ui.Cmd|ui.Shift) && ev.Key == ui.KeyEqual:
				tb.pdf.zoomIn()
				return true
			case ev.Mods == ui.Cmd && ev.Key == ui.KeyMinus:
				tb.pdf.zoomOut()
				return true
			case ev.Mods == ui.Cmd && ev.Key == ui.Key0:
				tb.pdf.resetZoom()
				return true
			default:
				return false
			}
		}).
		OnShortcut(ui.Cmd, ui.KeyZ, func() {
			if tb := activeTab(); tb != nil && tb.ed != nil && peekSig(tb.renderSig) &&
				isMarkdown(tb.path) && a.canEditMarkdown(ch, tb) {
				tb.ed.Buffer.Undo()
				tb.bump()
			}
		}).
		OnShortcut(ui.Cmd|ui.Shift, ui.KeyZ, func() {
			if tb := activeTab(); tb != nil && tb.ed != nil && peekSig(tb.renderSig) &&
				isMarkdown(tb.path) && a.canEditMarkdown(ch, tb) {
				tb.ed.Buffer.Redo()
				tb.bump()
			}
		}).
		OnShortcut(ui.Cmd, ui.KeyS, func() {
			if tb := activeTab(); tb != nil && tb.ed != nil && peekSig(tb.renderSig) &&
				isMarkdown(tb.path) && tb.dirty() && a.canEditMarkdown(ch, tb) {
				tb.onSave()
			}
		})

	card.Children(func() {
		a.fileTabs(ch)
		sp := quietSplit(fp.treeWidthSig, func(t *ui.Theme) s.Color { return t.Border },
			func() { a.fileTree(ch) },
			func() { a.fileContent(ch) },
		).Reset(treeDefault).LimitsFunc(func(room float32) ui.SplitLimits {
			return ui.SplitLimits{FirstMin: treeMin, FirstMax: max(room*0.45, treeMin)}
		}).Collapsed(fp.treeHiddenSig)
		sp.Style(s.Grow(1), s.MinHeight(0))
	})
}

func (a *App) fileTabs(ch *chat) {
	fp := ch.files
	labels := ui.NewMemoFunc(func() map[int]string {
		fp.tabsSig.Get()
		fp.rev.Get()
		return fp.tabLabels()
	}, nil)

	ui.Row().Style(
		tabBarHeightAttr(), s.NoShrink(true), s.Align(s.Center),
		s.Gap(space1/2), s.Padding(0, tabInset),
	).DragWindow().Children(func() {
		treeToggle(fp.treeHiddenSig)
		ui.Show(func() bool { return len(fp.tabsSig.Get()) == 0 }, func() {
			ui.Text("文件").Style(
				s.FontSize(uiSize), s.TextColor(s.Palette.Text),
				s.Padding(0, space1+2), s.SingleLine(true),
			)
		})
		tabStrip("file", fp.tabsSig, fp.activeSig, tabSpec[*fileTab]{
			id: func(tb *fileTab) int { return tb.id },
			icon: func(tb *fileTab) *ui.SVG {
				tb.rev.Get()
				return fileIcon(tb.path)
			},
			label: func(tb *fileTab) string {
				if lbl, ok := labels.Get()[tb.id]; ok {
					return lbl
				}
				return filepath.Base(tb.path)
			},
			dirty: func(tb *fileTab) bool {
				return tb.dirtyReactive()
			},
			preview: func(tb *fileTab) bool {
				tb.rev.Get()
				return tb.preview && !tb.dirtyReactive()
			},
			closeLabel: "关闭文件",
			onPick: func(idx int) {
				if idx >= 0 && idx < len(fp.tabs) {
					fp.active = idx
					a.syncTab(fp.tabs[idx])
					fp.bump()
				}
			},
			onPin: func(tb *fileTab) {
				if tb.preview {
					tb.preview = false
					tb.bump()
				}
			},
			onClose: func(idx int) {
				if a.unsaved.ch == nil && idx >= 0 && idx < len(fp.tabs) {
					a.closeFileTab(ch, fp.tabs[idx])
				}
			},
			onReorder: fp.moveTab,
			menu: func(tb *fileTab) func(*ui.Menu) {
				return func(m *ui.Menu) { a.fileTabMenu(m, ch, tb) }
			},
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(0))
		a.inspectorActions(ch)
	})
}

func (a *App) fileTabMenu(m *ui.Menu, ch *chat, tb *fileTab) {
	busy := a.unsaved.ch != nil
	m.Item("固定页签").Disabled(!tb.preview).OnClick(func() {
		tb.preview = false
		tb.bump()
	})
	m.Item("关闭").Shortcut(ui.Cmd, ui.KeyW).Disabled(busy).OnClick(func() {
		a.closeFileTab(ch, tb)
	})
	m.Item("关闭其他标签页").Disabled(busy || len(ch.files.tabs) < 2).OnClick(func() {
		a.closeFileTabs(ch, func(tab *fileTab) bool { return tab != tb })
	})
	m.Item("关闭全部标签页").Disabled(busy).OnClick(func() {
		a.closeFileTabs(ch, func(*fileTab) bool { return true })
	})
}

func (a *App) fileContent(ch *chat) {
	fp := ch.files
	activeTab := func() *fileTab {
		tabs := fp.tabsSig.Get()
		idx := fp.activeSig.Get()
		if idx >= 0 && idx < len(tabs) {
			return tabs[idx]
		}
		return nil
	}
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		ui.DynamicOn(activeTab, func(tb *fileTab) {
			if tb == nil {
				panelEmpty(folderIcon, "打开的文件显示在这里", "请在左侧文件树中选择一个文件", "", nil)
				return
			}
			// 用户修改预览页签时自动固定，防止被下次单击覆盖。
			ui.Watch(tb.dirtyReactive, func(dirty, _ bool) {
				if dirty && tb.preview {
					tb.preview = false
					tb.bump()
				}
				ch.bump()
			})
			ui.Column().Key("file-"+strconv.Itoa(tb.id)).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				a.fileHeader(ch, tb)
				a.fileBanner(ch, tb)
				a.fileBody(ch, tb)
			})
		})
	})
}

func (a *App) fileHeader(ch *chat, tb *fileTab) {
	hasPDF := func() bool {
		tb.rev.Get()
		return tb.pdf != nil
	}
	ui.Row().Style(
		s.Height(controlHeightMD+space1), s.NoShrink(true), s.Align(s.Center), s.Gap(space1),
		s.Padding(0, space2, 0, space3),
		s.When(hasPDF, s.Padding(0, space2)),
		s.BorderColor(tokenBorderSubtle), s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		pdfOutlineToggle(tb)
		ui.Dynamic(func() {
			tb.rev.Get()
			pathLabel(filepath.ToSlash(relOrAbs(ch.cwd, tb.path)))
		})
		hasSel := func() bool {
			tb.rev.Get()
			if tb.ed == nil || tb.renderSig.Get() || tb.gone {
				return false
			}
			_, _, ok := tb.selectedLines()
			return ok
		}
		ui.Show(hasSel, func() {
			textButton(func() string {
				start, end, _ := tb.selectedLines()
				return quoteLinesLabel(start, end)
			}, "引用选中行到对话 (⌘L)", func() { a.quoteFileToComposer(ch, tb) })
		})
		ui.Show(func() bool {
			tb.rev.Get()
			a.wtRev.Get()
			return tb.ed != nil && a.worktreeBlocked(tb.path)
		}, func() {
			ui.Text("只读").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.Padding(1, space1+2), s.Radius(radiusXS),
				s.Background(tokenFillSubtle), s.SingleLine(true),
			)
		})
		ui.Show(tb.dirtyReactive, func() {
			busy := func() bool {
				tb.rev.Get()
				return tb.saving || tb.reloading
			}
			uiTextButton("放弃", "放弃未保存修改并重新载入", busy, func() {
				a.reloadTab(tb, true)
			})
			uiButton(btnPrimary, nil, "保存", busy, func() {
				a.saveTab(ch, tb, nil)
			}).Style(s.Height(controlHeightSM))
		})
		renderToggle(tb)
		a.pdfHeaderControls(tb)
	})
}

func renderToggle(tb *fileTab) {
	canPreview := func() bool {
		tb.rev.Get()
		return tb.ed != nil && (isMarkdown(tb.path) || isSVG(tb.path) || isCSV(tb.path))
	}
	ui.Show(canPreview, func() {
		glyph := func() *ui.SVG {
			if tb.renderSig.Get() {
				return codeIcon
			}
			return eyeIcon
		}
		label := func() string {
			if tb.renderSig.Get() {
				return "查看源码"
			}
			if isCSV(tb.path) {
				return "查看表格"
			}
			return "预览"
		}
		iconButton(glyph, label, barButton, func() {
			tb.setRender(!peekSig(tb.renderSig))
		})
	})
}

// pathLabel 画文件路径：目录在左可收缩省略，文件名在末尾保持完整可见。
func pathLabel(rel string) {
	dir, name := path.Split(rel)
	dir = strings.ReplaceAll(strings.TrimSuffix(dir, "/"), "/", " / ")
	ui.Row().Style(
		s.Grow(1), s.MinWidth(0), s.Gap(space1), s.Align(s.Center), s.Overflow(s.ClipX),
	).Children(func() {
		if dir != "" {
			ui.Text(dir+" /").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			)
		}
		ui.Text(name).Style(s.FontSize(captionSize), s.SingleLine(true), s.NoShrink(true))
	})
}

func (a *App) fileBanner(ch *chat, tb *fileTab) {
	ui.Dynamic(func() {
		tb.rev.Get()
		msg, color := "", s.Palette.Warning
		switch {
		case tb.err != "":
			msg, color = tb.err, s.Palette.Danger
		case tb.changed:
			msg = "文件已在磁盘上更改"
		case tb.gone:
			if tb.ed != nil {
				msg = "文件已被删除，保存会重新创建它"
			} else {
				msg = "文件已被删除"
			}
		default:
			return
		}
		ui.Column().Style(
			s.NoShrink(true), s.Gap(space1+2), s.Padding(space2, space3),
			s.Background(bannerBg(color)), s.BorderColor(color), s.BorderWidth(0, 0, 1, 0),
		).Children(func() {
			ui.Text(msg).Style(s.FontSize(captionSize))
			if tb.changed && tb.err == "" {
				ui.Row().Style(s.Gap(space2)).Children(func() {
					uiButton(btnSecondary, nil, "重新加载", tb.reloading, func() {
						a.reloadTab(tb, true)
					})
					uiButton(btnPrimary, nil, "覆盖保存", tb.saving || tb.reloading, func() {
						tb.keep()
						a.saveTab(ch, tb, nil)
					})
				})
			}
		})
	})
}

func (a *App) fileBody(ch *chat, tb *fileTab) {
	type bodyKind int
	const (
		bodyLoading bodyKind = iota
		bodyImage
		bodyPDF
		bodyNote
		bodyCSV
		bodySVG
		bodyMarkdown
		bodyEditor
	)
	kindFn := func() bodyKind {
		tb.rev.Get()
		render := tb.renderSig.Get()
		switch {
		case tb.loading:
			return bodyLoading
		case tb.img != nil:
			return bodyImage
		case tb.pdf != nil:
			return bodyPDF
		case tb.ed == nil:
			return bodyNote
		case render && isCSV(tb.path):
			return bodyCSV
		case render && isSVG(tb.path):
			return bodySVG
		case render:
			return bodyMarkdown
		default:
			return bodyEditor
		}
	}
	ui.DynamicOn(kindFn, func(k bodyKind) {
		switch k {
		case bodyLoading:
			panelLoading("正在读取文件…")
		case bodyImage:
			imagePreview(tb, tb.img)
		case bodyPDF:
			a.pdfFile(tb)
		case bodyNote:
			panelEmpty(folderIcon, "无法内置预览", tb.note, "在默认应用中打开", func() {
				if tb.gone {
					return
				}
				if err := mygo.Shell.OpenPath(tb.path); err != nil {
					a.showToast("打开失败：" + err.Error())
				}
			})
		case bodyCSV:
			a.fileTable(tb)
		case bodySVG:
			a.svgPreview(tb)
		case bodyMarkdown:
			a.markdownFile(ch, tb)
		case bodyEditor:
			tb.ed.Theme = canvasCodeTheme(a.peekScheme())
			tb.ed.Font = codeFont
			ui.Effect(func() {
				a.wtRev.Get()
				tb.rev.Get()
				tb.ed.ReadOnly = a.worktreeBlocked(tb.path)
				if tb.gone {
					tb.ed.ContextMenu = nil
				} else {
					tb.ed.ContextMenu = func(m *ui.Menu) {
						label := "引用当前行到对话"
						if _, _, hasSel := tb.selectedLines(); hasSel {
							label = "引用选中行到对话"
						}
						m.Item(label).Shortcut(ui.Cmd, ui.KeyL).OnClick(func() {
							a.quoteFileToComposer(ch, tb)
						})
					}
				}
				tb.ed.Refresh()
			})
			editor.View(tb.ed).Style(s.Grow(1), s.MinHeight(0))
		}
	})
}

// markdownFile 渲染 Markdown 预览，并内置 ⌘F 页内查找条与任务清单勾选回写。
func (a *App) markdownFile(ch *chat, tb *fileTab) {
	c := ui.Current()
	findOpen := tb.findOpen
	findQuery := ui.NewSignal("")
	findCurrent := ui.NewSignal(0)
	ui.Watch(findQuery.Get, func(_, _ string) { findCurrent.Set(0) })

	docMemo := ui.NewMemo(func() *markdownPreview {
		return tb.previewMarkdown()
	})
	found := &ui.TextHighlight{
		Terms: func() []string {
			if !findOpen.Get() {
				return nil
			}
			if q := strings.TrimSpace(findQuery.Get()); q != "" {
				return []string{q}
			}
			return nil
		},
		Current: func() int {
			if !findOpen.Get() {
				return -1
			}
			return findCurrent.Get()
		},
	}

	editable := func() bool {
		a.wtRev.Get()
		tb.rev.Get()
		return a.canEditMarkdown(ch, tb)
	}

	mdViewSig := ui.NewSignal[*markdown.ViewElement](nil)
	tracker := newTOCTracker()

	root := ui.Column().Style(s.Grow(1), s.MinHeight(0)).Focusable()
	root.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			root.Focus()
		}
	})
	root.Children(func() {
		atlasFindBar(findOpen, findQuery, found.Count, findCurrent)
		stage := ui.Box().Style(s.Grow(1), s.MinHeight(0))
		stage.Children(func() {
			var scrollEl ui.Element
			a.markdownFileView(
				c, ch, tb, docMemo, found, editable, mdViewSig, tracker, &scrollEl,
			)
			markdownTOCOverlay(tb, mdViewSig, tracker, &scrollEl, stage.Size())
		})
	})
}

func (a *App) markdownFileView(
	c *ui.Context, ch *chat, tb *fileTab, docMemo *ui.Memo[*markdownPreview],
	found *ui.TextHighlight, editable func() bool,
	mdViewSig *ui.Signal[*markdown.ViewElement], tracker *tocTracker, scrollEl *ui.Element,
) {
	ui.ScrollView().Ref(scrollEl).TrackScroll(tb.scroll).
		OnScroll(func(ui.ScrollEvent) bool { tracker.unpin(); return false }).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				tracker.unpin()
			}
		}).
		Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(
			s.Padding(space1, space6+space1, space6+space1, space6+space1),
		).Children(func() {
			type markdownFileKey struct {
				canEdit bool
				code    codeThemeKey
			}
			ui.DynamicOn(func() markdownFileKey {
				return markdownFileKey{canEdit: editable(), code: a.codeThemeKey()}
			}, func(k markdownFileKey) {
				opts := a.makeMarkdownOptions(
					&a.mdFile, &tb.mdImages, tb.anchorSig, filepath.Dir(tb.path),
					&tb.diagrams, tb.scroll, scrollEl,
				)
				attachHeadingTracker(opts, tracker)
				if k.canEdit {
					opts.OnTask = a.markdownTaskHandler(ch, tb, opts)
				}
				view := markdown.View(func() string {
					return docMemo.Get().text
				}, opts)
				view.HighlightText(found)
				tb.mdView = view
				c.Post(func() {
					if tb.mdView == view {
						mdViewSig.Set(view)
					}
				})
				ui.OnCleanup(func() {
					if tb.mdView == view {
						tb.mdView = nil
						c.Post(func() {
							if tb.mdView == nil {
								mdViewSig.Set(nil)
							}
						})
					}
				})
			})
		})
	})
}

func (a *App) markdownTaskHandler(
	ch *chat, tb *fileTab, opts *markdown.Options,
) func(int, bool) {
	ext := opts.Extensions
	return func(line int, checked bool) {
		buf := tb.ed.Buffer
		version := buf.Version()
		a.post(func() {
			if a.canEditMarkdown(ch, tb) &&
				tb.ed.Buffer == buf && buf.Version() == version {
				editMarkdownTask(buf, ext, line, checked)
				tb.bump()
			}
		})
	}
}

func imagePreview(tb *fileTab, src ui.ImageSource) {
	c := ui.Current()
	releaseBitmapFromPath(c, src, tb.path, imageEdge)
	ui.ScrollView().TrackScroll(tb.scroll).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Padding(imageInset), s.Align(s.Center)).Children(func() {
			checkerboardImageFrame(src, filepath.Base(tb.path))
		})
	})
}

// checkerboardImageFrame 绘制带棋盘格底与细边框的图片预览框，按自然宽度封顶并随可用宽度等比缩放。
func checkerboardImageFrame(src ui.ImageSource, label string) {
	w, h := ui.ImageSize(src)
	frame := ui.Column().Style(
		s.Width(s.Fill),
		s.Radius(radiusMD), s.BorderWidth(1),
		s.BorderColor(s.Palette.Border), s.Overflow(s.Clip),
	)
	if w > 0 {
		// MaxWidth 按 border-box 计算，须计入左右各 1 DIP 的边框宽度，避免自然尺寸缩窄或极窄图归零。
		frame.Style(s.MaxWidth(w + 2))
	}
	frame.Draw(func(p *ui.Painter, r ui.Rect) {
		t := p.Theme()
		drawCheckerboard(p, r, checkerCell, checkerLight(t), checkerDark(t))
	})
	frame.Children(func() {
		img := ui.Image(func() ui.ImageSource { return src }).Style(s.Width(s.Fill))
		if w > 0 && h > 0 {
			img = img.Style(s.Height(s.Auto), s.AspectRatio(w/h))
		}
		img.Label(label)
	})
}

func drawCheckerboard(p *ui.Painter, r ui.Rect, cell float32, light, dark s.Color) {
	p.Fill(r, light, 0)
	cols := int(r.W/cell) + 1
	rows := int(r.H/cell) + 1
	for row := range rows {
		for col := range cols {
			if (row+col)%2 == 1 {
				x := r.X + float32(col)*cell
				y := r.Y + float32(row)*cell
				w := min(cell, r.X+r.W-x)
				h := min(cell, r.Y+r.H-y)
				if w > 0 && h > 0 {
					p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, dark, 0)
				}
			}
		}
	}
}

func (a *App) svgPreview(tb *fileTab) {
	ui.Dynamic(func() {
		ver := tb.ed.Version()
		img := tb.svg.get(ver, func() svgImage {
			return parseSVG(tb.ed.Buffer.String())
		})
		if img.note != "" {
			ui.Text(img.note).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.Padding(space2, space3),
			)
			return
		}
		imagePreview(tb, img.src)
	})
}

// fileTable 渲染 CSV/TSV 表格预览，并内置 ⌘F 查找条定位匹配行。
func (a *App) fileTable(tb *fileTab) {
	findOpen := tb.findOpen
	findQuery := ui.NewSignal("")
	findCurrent := ui.NewSignal(0)
	ui.Watch(findQuery.Get, func(_, _ string) { findCurrent.Set(0) })

	activeQuery := ui.NewMemo(func() string {
		if !findOpen.Get() {
			return ""
		}
		return strings.ToLower(strings.TrimSpace(findQuery.Get()))
	})
	tableMemo := ui.NewMemoFunc(func() csvTable {
		ver := tb.ed.Version()
		return tb.csv.get(ver, func() csvTable {
			return parseCSV(tb.ed.Buffer.String(), csvComma(tb.path))
		})
	}, nil)
	orderMemo := ui.NewMemoFunc(func() []int {
		tbl := tableMemo.Get()
		ord := tb.sortSig.Get()
		col, err := strconv.Atoi(ord.Column)
		if err != nil {
			col = -1
		}
		return tbl.order(col, ord.Descending)
	}, nil)
	matchRows := ui.NewMemoFunc(func() []int {
		q := activeQuery.Get()
		if q == "" {
			return nil
		}
		tbl := tableMemo.Get()
		ord := orderMemo.Get()
		cols := tbl.width()
		var rows []int
		for i, rowIdx := range ord {
			for col := range cols {
				if strings.Contains(strings.ToLower(tbl.cell(rowIdx, col)), q) {
					rows = append(rows, i)
					break
				}
			}
		}
		return rows
	}, nil)

	root := ui.Column().Style(s.Grow(1), s.MinHeight(0)).Focusable()
	root.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			root.Focus()
		}
	})
	root.Children(func() {
		atlasFindBar(findOpen, findQuery, func() int {
			return len(matchRows.Get())
		}, findCurrent)

		ui.Show(func() bool { return tableMemo.Get().note() != "" }, func() {
			ui.Text(func() string { return tableMemo.Get().note() }).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.Padding(space1+2, space3),
			)
		})
		ui.Dynamic(func() {
			tbl := tableMemo.Get()
			if len(tbl.head) == 0 {
				if tbl.note() == "" {
					panelEmpty(folderIcon, "文件是空的", "", "", nil)
				}
				return
			}
			cols := tableColumns(tbl)
			virtual := len(cols) >= csvVirtualMinCols
			if virtual {
				for i := range cols {
					cols[i].Width = csvColumnWidth
				}
			}
			tableEl := ui.Table(orderMemo, func(rowIdx int) int { return rowIdx }, cols,
				func(rowIdx, col int) {
					text := tbl.cell(rowIdx, col)
					lower := strings.ToLower(text)
					ui.Text(text).Style(
						s.FontSize(uiSize), s.SingleLine(true),
						s.When(func() bool {
							q := activeQuery.Get()
							return q != "" && strings.Contains(lower, q)
						}, s.TextColor(s.Palette.Accent)),
					)
				}).Sort(tb.sortSig)
			if virtual {
				tableEl.VirtualColumns()
			}
			tableEl.Style(
				s.Grow(1), s.MinHeight(0),
				s.BorderColor(s.Palette.Border), s.BorderWidth(1, 0, 0, 0),
			)
			ui.Watch(tb.sortSig.Get, func(_, _ ui.SortOrder) {
				tableEl.Rows.ScrollTo(0, s.Start)
			})
			ui.Watch(func() [2]any {
				return [2]any{activeQuery.Get(), findCurrent.Get()}
			}, func(_, _ [2]any) {
				rows := matchRows.Peek()
				idx := findCurrent.Peek()
				if len(rows) > 0 && idx >= 0 && idx < len(rows) {
					tableEl.Rows.ScrollTo(rows[idx], s.Center, ui.Smooth)
				}
			})
		})
	})
}

func tableColumns(table csvTable) []ui.TableColumn {
	cols := make([]ui.TableColumn, table.width())
	for i := range cols {
		title := ""
		if i < len(table.head) {
			title = table.head[i]
		}
		cols[i] = ui.TableColumn{Title: title, ID: strconv.Itoa(i), Sortable: true}
	}
	return cols
}
