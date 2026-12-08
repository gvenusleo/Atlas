package gui

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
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
func (a *App) filesCard(c *ui.Context, t *ui.Theme, ch *chat, cardW float32) {
	fp := ch.files
	ui.Column(c.Key("files-card")).Grow(1).MinHeight(0).Focusable().Bind(&fp.focus).
		Children(func() {
			a.fileShortcuts(c, ch)
			a.fileTabs(c, t, ch)
			if fp.treeHidden {
				a.fileContent(c, t, ch)
				return
			}
			maxTree := max(cardW*0.45, treeMin)
			fp.treeWidth = min(max(fp.treeWidth, treeMin), maxTree)
			quietSplit(c, t, &fp.treeWidth, t.Border, func() { a.fileTree(c, t, ch) },
				func() { a.fileContent(c, t, ch) }).SplitReset(treeDefault).Grow(1).MinHeight(0)
		})
}

func (a *App) fileShortcuts(c *ui.Context, ch *chat) {
	fp := ch.files
	c.OnShortcut(ui.Cmd, ui.KeyW, func() {
		if len(fp.tabs) > 0 && a.unsaved.ch == nil {
			a.closeFileTab(ch, fp.tabs[fp.active])
			if !a.unsaved.open {
				fp.focus.Focus(c)
			}
		}
	})
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft, func() { a.stepFileTab(ch, -1) })
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight, func() { a.stepFileTab(ch, 1) })
}

func (a *App) fileTabs(c *ui.Context, t *ui.Theme, ch *chat) {
	fp := ch.files
	busy := a.unsaved.ch != nil
	labels := fp.tabLabels()
	items := make([]tabItem, len(fp.tabs))
	for i, tb := range fp.tabs {
		if tb.preview && tb.dirty() {
			tb.preview = false
		}
		items[i] = tabItem{
			id: tb.id, icon: fileIcon(tb.path), label: labels[i],
			dirty: tb.dirty(), preview: tb.preview, closeLabel: "关闭文件",
			pick: func() {
				fp.active, fp.bar.reveal = i, tb.id
				a.syncTab(tb)
			},
			pin:  func() { tb.preview = false },
			menu: func(m *ui.Menu) func() { return a.fileTabMenu(m, ch, tb, busy) },
		}
		if !busy {
			items[i].close = func() { a.closeFileTab(ch, tb) }
		}
	}
	ui.Row(c).Height(tabBarHeight(c)).Shrink(0).AlignItems(ui.Center).Gap(space1/2).
		Padding(0, tabInset).DragWindow().
		Children(func() {
			treeToggle(c, t, &fp.treeHidden)
			if len(items) == 0 {
				ui.Text(c, "文件").FontSize(uiSize).TextColor(t.Text).
					Padding(0, space1+2).SingleLine()
			}
			a.tabStrip(c.Key(&fp.bar), t, "file", items, fp.active, &fp.bar, func(from, gap int) {
				fp.moveTab(fp.tabs[from], gap)
			})
			ui.Box(c).Grow(1).MinWidth(0)
			a.inspectorActions(c, t, ch)
		})
}

func (a *App) fileTabMenu(m *ui.Menu, ch *chat, tb *fileTab, busy bool) func() {
	switch {
	case m.Item("固定页签").Disabled(!tb.preview).Chosen():
		return func() { tb.preview = false }
	case m.Item("关闭").Shortcut(ui.Cmd, ui.KeyW).Disabled(busy).Chosen():
		return func() { a.closeFileTab(ch, tb) }
	case m.Item("关闭其他标签页").Disabled(busy || len(ch.files.tabs) < 2).Chosen():
		return func() { a.closeFileTabs(ch, func(tab *fileTab) bool { return tab != tb }) }
	case m.Item("关闭全部标签页").Disabled(busy).Chosen():
		return func() { a.closeFileTabs(ch, func(*fileTab) bool { return true }) }
	}
	return nil
}

func (a *App) fileContent(c *ui.Context, t *ui.Theme, ch *chat) {
	fp := ch.files
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		if len(fp.tabs) == 0 {
			panelEmpty(c, t, folderIcon, "打开的文件显示在这里", "请在左侧文件树中选择一个文件", "", nil)
			return
		}
		tb := fp.tabs[fp.active]
		ui.Column(c.Key("file-" + strconv.Itoa(tb.id))).Grow(1).MinHeight(0).Children(func() {
			a.fileHeader(c, t, ch, relOrAbs(ch.cwd, tb.path), tb)
			a.fileBanner(c, t, ch, tb)
			a.fileBody(c, t, ch, tb)
		})
	})
}

func (a *App) fileHeader(c *ui.Context, t *ui.Theme, ch *chat, rel string, tb *fileTab) {
	ui.Row(c).Height(controlHeightMD+space1).AlignItems(ui.Center).Gap(space1).
		Padding(0, space2, 0, space3).
		BorderWidth(0, 0, 1, 0).BorderColor(borderSubtle(t)).Children(func() {
		pathLabel(c, t, filepath.ToSlash(rel))
		if tb.ed != nil && !tb.render && !tb.gone {
			if start, end, hasSel := tb.selectedLines(); hasSel {
				textButton(c.Key("quote-file"), t, quoteLinesLabel(start, end),
					"引用选中行到对话 (⌘L)", func() { a.quoteFileToComposer(ch, tb) })
			}
		}
		if tb.ed != nil && a.worktreeBlocked(tb.path) {
			ui.Text(c, "只读").FontSize(captionSize).TextColor(t.TextMuted).
				Padding(1, space1+2).Radius(radiusXS).Background(fillSubtle(t)).SingleLine()
		}
		if tb.dirty() {
			uiTextButton(c, t, "放弃", "放弃未保存修改并重新载入", tb.saving || tb.reloading, func() {
				a.reloadTab(tb, true)
			})
			uiButton(c, t, btnPrimary, nil, "保存", tb.saving || tb.reloading, func() {
				a.saveTab(ch, tb, nil)
			}).Height(controlHeightSM)
		}
		renderToggle(c, t, tb)
	})
}

func renderToggle(c *ui.Context, t *ui.Theme, tb *fileTab) {
	if tb.ed == nil || !(isMarkdown(tb.path) || isSVG(tb.path) || isCSV(tb.path)) {
		return
	}
	glyph, label := codeIcon, "查看源码"
	if !tb.render {
		glyph, label = eyeIcon, "预览"
		if isCSV(tb.path) {
			label = "查看表格"
		}
	}
	iconButton(c, t, glyph, label, barButton, func() { tb.render = !tb.render })
}

// pathLabel 画文件路径：目录在左可收缩省略，文件名在末尾保持完整可见。
func pathLabel(c *ui.Context, t *ui.Theme, rel string) {
	dir, name := path.Split(rel)
	dir = strings.ReplaceAll(strings.TrimSuffix(dir, "/"), "/", " / ")
	ui.Row(c).Grow(1).MinWidth(0).Gap(space1).AlignItems(ui.Center).ClipX().Children(func() {
		if dir != "" {
			ui.Text(c, dir+" /").FontSize(captionSize).TextColor(t.TextMuted).
				SingleLine().MinWidth(0).Shrink(1)
		}
		ui.Text(c, name).FontSize(captionSize).SingleLine().Shrink(0)
	})
}

func (a *App) fileBanner(c *ui.Context, t *ui.Theme, ch *chat, tb *fileTab) {
	msg, color := "", t.Warning
	switch {
	case tb.err != "":
		msg, color = tb.err, t.Danger
	case tb.changed:
		msg = "文件已在磁盘上更改"
	case tb.gone:
		msg = "文件已被删除，保存会重新创建它"
	default:
		return
	}
	ui.Column(c).Gap(space1+2).Padding(space2, space3).Background(bannerBg(color)).
		BorderWidth(0, 0, 1, 0).BorderColor(color).Children(func() {
		ui.Text(c, msg).FontSize(captionSize)
		if tb.changed && tb.err == "" {
			ui.Row(c).Gap(space2).Children(func() {
				uiButton(c, t, btnSecondary, nil, "重新加载", tb.reloading, func() {
					a.reloadTab(tb, true)
				})
				uiButton(c, t, btnPrimary, nil, "覆盖保存", tb.saving || tb.reloading, func() {
					tb.keep()
					a.saveTab(ch, tb, nil)
				})
			})
		}
	})
}

func (a *App) fileBody(c *ui.Context, t *ui.Theme, ch *chat, tb *fileTab) {
	switch {
	case tb.loading:
		panelLoading(c, t, "正在读取文件…")
	case tb.img != nil:
		imagePreview(c, t, tb, tb.img)
	case tb.ed == nil:
		panelEmpty(c, t, folderIcon, "无法内置预览", tb.note, "在默认应用中打开", func() {
			if tb.gone {
				return
			}
			if err := mygo.Shell.OpenPath(tb.path); err != nil {
				a.toast = "打开失败：" + err.Error()
			}
		})
	case tb.render && isCSV(tb.path):
		a.fileTable(c, t, tb)
	case tb.render && isSVG(tb.path):
		a.svgPreview(c, t, tb)
	case tb.render:
		a.markdownFile(c, ch, tb)
	default:
		theme := codeTheme(t)
		theme.Background = surfaceCanvas(t)
		tb.ed.Theme = theme
		tb.ed.Font = codeFont
		tb.ed.ReadOnly = a.worktreeBlocked(tb.path)
		if tb.gone {
			tb.ed.ContextMenu = nil
		} else {
			tb.ed.ContextMenu = func(m *ui.Menu) {
				label := "引用当前行到对话"
				if _, _, hasSel := tb.selectedLines(); hasSel {
					label = "引用选中行到对话"
				}
				if m.Item(label).Shortcut(ui.Cmd, ui.KeyL).Chosen() {
					a.quoteFileToComposer(ch, tb)
				}
			}
		}
		editor.View(c, tb.ed).Grow(1).MinHeight(0)
	}
}

func (a *App) markdownFile(c *ui.Context, ch *chat, tb *fileTab) {
	scroll := ui.Scroll(c).TrackScroll(&tb.scroll).Grow(1).MinHeight(0)
	o := &a.mdFile
	o.OnTask = nil
	if a.canEditMarkdown(ch, tb) {
		buf := tb.ed.Buffer
		version := buf.Version()
		ext := o.Extensions
		o.OnTask = func(line int, checked bool) {
			a.win.Update(func() {
				if a.canEditMarkdown(ch, tb) && tb.ed.Buffer == buf && buf.Version() == version {
					editMarkdownTask(buf, ext, line, checked)
				}
			})
		}
		scroll.OnShortcut(ui.Cmd, ui.KeyZ, func() {
			if a.canEditMarkdown(ch, tb) {
				buf.Undo()
			}
		}).OnShortcut(ui.Cmd|ui.Shift, ui.KeyZ, func() {
			if a.canEditMarkdown(ch, tb) {
				buf.Redo()
			}
		})
	}
	scroll.OnShortcut(ui.Cmd, ui.KeyS, func() {
		if tb.dirty() && a.canEditMarkdown(ch, tb) {
			tb.onSave()
		}
	})
	scroll.Children(func() {
		ui.Column(c).Padding(space1, space6+space1, space6+space1).Children(func() {
			doc := tb.previewMarkdown()
			a.useMarkdown(
				o, &tb.mdImages, &tb.anchor, filepath.Dir(tb.path),
				&doc.diagrams, &tb.scroll,
			)
			if o.Anchor != "" {
				tb.anchorVersion++
			}
			o.AnchorVersion = tb.anchorVersion
			markdown.View(c, doc.text, o)
		})
	})
}

func imagePreview(c *ui.Context, t *ui.Theme, tb *fileTab, src ui.ImageSource) {
	w, _ := ui.ImageSize(src)
	light, dark := checkerLight(t), checkerDark(t)
	ui.Scroll(c).TrackScroll(&tb.scroll).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(imageInset).AlignItems(ui.Center).Children(func() {
			frame := ui.Column(c).Radius(radiusMD).Border(1, borderDefault(t)).Clip()
			frame.Draw(func(p *ui.Painter, r ui.Rect) {
				drawCheckerboard(p, r, checkerCell, light, dark)
			})
			frame.Children(func() {
				ui.Image(c, src).FillWidth().MaxWidth(w).Label(filepath.Base(tb.path))
			})
		})
	})
}

func drawCheckerboard(p *ui.Painter, r ui.Rect, cell float32, light, dark ui.Color) {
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

func (a *App) svgPreview(c *ui.Context, t *ui.Theme, tb *fileTab) {
	img := tb.svg.get(tb.ed.Buffer.Version(), func() svgImage {
		return parseSVG(tb.ed.Buffer.String())
	})
	if img.note != "" {
		ui.Text(c, img.note).FontSize(captionSize).TextColor(t.TextMuted).Padding(space2, space3)
		return
	}
	imagePreview(c, t, tb, img.src)
}

func (a *App) fileTable(c *ui.Context, t *ui.Theme, tb *fileTab) {
	table := tb.csv.get(tb.ed.Buffer.Version(), func() csvTable {
		return parseCSV(tb.ed.Buffer.String(), csvComma(tb.path))
	})
	tb.table.Sort = &tb.sort
	if tb.sorted != tb.sort {
		tb.sorted = tb.sort
		tb.table.ScrollTo(0, ui.Start)
	}
	key := orderKey{
		version:    tb.ed.Buffer.Version(),
		column:     tb.sort.Column,
		descending: tb.sort.Descending,
	}
	order := tb.order.get(key, func() []int {
		col, err := strconv.Atoi(tb.sort.Column)
		if err != nil {
			col = -1
		}
		return table.order(col, tb.sort.Descending)
	})
	tb.table.Key = func(row int) any { return order[row] }
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		note := table.note()
		if note != "" {
			ui.Text(c, note).FontSize(captionSize).TextColor(t.TextMuted).Padding(space1+2, space3)
		}
		if len(table.head) == 0 {
			if note == "" {
				panelEmpty(c, t, folderIcon, "文件是空的", "", "", nil)
			}
			return
		}
		cols := tableColumns(table)
		tb.table.VirtualColumns = len(cols) >= csvVirtualMinCols
		if tb.table.VirtualColumns {
			for i := range cols {
				cols[i].Width = csvColumnWidth
			}
		}
		ui.Table(c, &tb.table, cols, len(order), func(row, col int) {
			ui.Text(c, table.cell(order[row], col)).FontSize(uiSize).SingleLine()
		}).Grow(1).MinHeight(0).BorderWidth(1, 0, 0, 0).BorderColor(borderDefault(t))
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
