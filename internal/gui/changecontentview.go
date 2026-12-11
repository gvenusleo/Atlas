package gui

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (a *App) changeContent(
	c *ui.Context, t *ui.Theme, ch *chat, contentW float32, effectiveSplit, hasBanner bool,
) {
	if ch.changes.opts.allFiles {
		a.changeAllFilesContent(c, t, ch, effectiveSplit, hasBanner)
		return
	}
	a.changeSingleContent(c, t, ch, contentW, effectiveSplit)
}

func (a *App) changeSingleContent(
	c *ui.Context, t *ui.Theme, ch *chat, contentW float32, effectiveSplit bool,
) {
	cp := ch.changes
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		if len(cp.paths) == 0 && cp.filter != "" {
			panelEmpty(c, t, searchIcon, "没有匹配的更改", "", "清除筛选", func() {
				cp.filter = ""
				a.onChangeFilterChanged(ch)
			})
			return
		}
		v := cp.view
		if v == nil {
			panelEmpty(c, t, diffIcon, "未选择文件", "从左侧更改列表选择一个文件查看对比", "", nil)
			return
		}
		chg := cp.files[v.path]
		ui.Column(c.Key("change-" + v.path)).Grow(1).MinHeight(0).Children(func() {
			a.changeHeader(c, t, ch, v, chg, contentW)
			a.changeViewBody(c, t, ch, v, chg, effectiveSplit, false)
		})
	})
}

func (a *App) changeAllFilesContent(
	c *ui.Context, t *ui.Theme, ch *chat, effectiveSplit, hasBanner bool,
) {
	cp := ch.changes
	ui.Column(c.Key("change-all-files")).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		if len(cp.paths) == 0 {
			panelEmpty(c, t, searchIcon, "没有匹配的更改", "", "清除筛选", func() {
				cp.filter = ""
				a.onChangeFilterChanged(ch)
			})
			return
		}
		scroll := ui.Scroll(c.Key("change-all-scroll")).TrackScroll(&cp.allScroll).
			Grow(1).MinHeight(0)
		if !hasBanner {
			scroll.BorderWidth(1, 0, 0, 0).BorderColor(borderSubtle(t))
		}
		scroll.Children(func() {
			ui.Column(c).Children(func() {
				for _, rel := range cp.paths {
					a.changeFileSection(c, t, ch, rel, effectiveSplit)
				}
			})
		})
	})
}

func (a *App) changeFileSection(
	c *ui.Context, t *ui.Theme, ch *chat, rel string, effectiveSplit bool,
) {
	cp := ch.changes
	chg := cp.files[rel]
	open := cp.expanded[rel]
	v := cp.views[rel]
	section := ui.Column(c.Key("all-section-" + rel)).Background(surfaceCanvas(t))
	if open {
		section.BorderWidth(0, 0, 1, 0).BorderColor(borderSubtle(t))
	}
	if cp.scrollTo == rel {
		section.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
		cp.scrollTo = ""
	}
	section.Children(func() {
		a.changeSectionHeader(c, t, ch, rel, chg, v, open)
		if open {
			if v == nil {
				panelLoading(c, t, "正在读取对比…")
			} else {
				a.changeViewBody(c, t, ch, v, chg, effectiveSplit, true)
			}
		}
	})
}

func (a *App) changeSectionHeader(
	c *ui.Context, t *ui.Theme, ch *chat, rel string, chg fileChange, v *changeView, open bool,
) {
	cp := ch.changes
	bar := ui.Row(c.Key("sec-head-"+rel)).Height(changeSectionHeadH).AlignItems(ui.Center).
		Gap(space1).Padding(0, space2).Background(surfaceSidebar(t)).
		BorderWidth(0, 0, 1, 0).BorderColor(borderSubtle(t)).
		Sticky().Top(0)
	bar.Children(func() {
		turn := float32(0)
		if open {
			turn = 90
		}
		toggle := ui.ButtonBase(c.Key("toggle-"+rel)).Size(barButton, barButton).Radius(radiusSM).
			Center().Label("展开或折叠文件对比").OnClick(func() {
			cp.expanded[rel] = !open
			cp.expandInit[rel] = true
			if !open {
				cp.selected = rel
				cp.choose(rel)
				a.loadDiffFor(ch, rel, false)
			} else if cp.view != nil && cp.view.path == rel {
				cp.view = nil
			}
		})
		if toggle.Hovered() {
			toggle.Background(fillHover(t))
		}
		toggle.Children(func() {
			ui.Icon(c, chevronIcon).FontSize(iconSM).TextColor(t.TextMuted).Rotate(turn)
		})
		renderFileIcon(c, t, fileIcon(rel))
		changePathTitle(c, t, chg)
		if chg.added+chg.removed > 0 {
			diffPill(c, t, chg.added, chg.removed)
		}
		changeStatusTag(c, t, chg)
		if v != nil && open {
			a.changeActions(c, t, ch, v, chg, false)
		} else {
			changeButton(c.Key("open-sec-"+rel), t, openFileIcon, "在文件面板打开",
				!canOpenChangeFile(chg), func() { a.openChangeFile(ch, rel) })
		}
	})
}

func (a *App) changeHeader(
	c *ui.Context, t *ui.Theme, ch *chat, v *changeView, chg fileChange, contentW float32,
) {
	compact := contentW < changeHeaderCompactW
	ui.Row(c).Height(changeSectionHeadH).AlignItems(ui.Center).Gap(space1).
		Padding(0, space2).BorderWidth(0, 0, 1, 0).BorderColor(borderSubtle(t)).
		Children(func() {
			a.changeFiles(c, t, ch)
			changePathTitle(c, t, chg)
			a.changeStats(c, t, v, compact)
			a.changeActions(c, t, ch, v, chg, !compact)
		})
}

// changePathTitle 使用左端省略路径展示当前文件，重命名时同时标明源路径。
func changePathTitle(c *ui.Context, t *ui.Theme, chg fileChange) {
	if chg.kind == changeRenamed && chg.origRel != "" && chg.origRel != chg.path {
		tip := chg.origRel + " → " + chg.path
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(space1).ClipX().Tooltip(tip).
			Children(func() {
				ui.Text(c, path.Base(chg.origRel)).FontSize(captionSize).TextColor(t.TextMuted).
					SingleLine().MinWidth(0).Shrink(1)
				ui.Text(c, "→").FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Shrink(0)
				pathLabel(c, t, chg.path)
			})
		return
	}
	ui.Box(c).Grow(1).MinWidth(0).Tooltip(chg.path).Children(func() {
		pathLabel(c, t, chg.path)
	})
}

func (a *App) changeFiles(c *ui.Context, t *ui.Theme, ch *chat) {
	cp := ch.changes
	index := slices.Index(cp.paths, cp.selected)
	changeButton(c.Key("previous-file"), t, chevronLeftIcon, "上一个文件 (⌘[)", index <= 0,
		func() {
			a.stepFile(ch, -1)
			cp.focus.Focus(c)
		})
	ui.Text(c, fmt.Sprintf("%d/%d", index+1, len(cp.paths))).
		FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Shrink(0)
	changeButton(c.Key("next-file"), t, chevronIcon, "下一个文件 (⌘])", index+1 >= len(cp.paths),
		func() {
			a.stepFile(ch, 1)
			cp.focus.Focus(c)
		})
}

func (a *App) changeStats(c *ui.Context, t *ui.Theme, v *changeView, compact bool) {
	d := v.diff
	if d == nil {
		return
	}
	if v.firstHunkPending || d.Comparing() {
		ui.Text(c, "正在比较…").FontSize(captionSize).TextColor(t.TextMuted).SingleLine().Shrink(0)
		return
	}
	if !compact {
		if added, removed := d.Stats(); added+removed > 0 {
			diffPill(c, t, added, removed)
		}
	}
	hunks := d.Hunks()
	if len(hunks) == 0 {
		return
	}
	if !compact {
		hunkText := fmt.Sprintf("共 %d 处改动", len(hunks))
		if i, inside := d.CurrentHunk(); inside {
			hunkText = fmt.Sprintf("%d/%d", i+1, len(hunks))
		}
		ui.Text(c, hunkText).FontSize(captionSize).TextColor(t.TextMuted).
			SingleLine().Shrink(0)
	}
	changeButton(c.Key("previous-hunk"), t, arrowUpIcon, "上一处改动 (⌥↑)", false,
		func() { v.navigateDiff(editor.PreviousHunk) })
	changeButton(c.Key("next-hunk"), t, arrowDownIcon, "下一处改动 (⌥↓)", false,
		func() { v.navigateDiff(editor.NextHunk) })
}

func (a *App) changeActions(
	c *ui.Context, t *ui.Theme, ch *chat, v *changeView, chg fileChange, showFind bool,
) {
	if v.diff != nil && !v.firstHunkPending && !v.diff.Comparing() {
		if selection, hasSel := v.diff.SelectedLines(); hasSel {
			start, end := v.mapLine(selection.Side, selection.Start)+1,
				v.mapLine(selection.Side, selection.End)+1
			if end < start {
				start, end = end, start
			}
			switch {
			case selection.Side == editor.DiffOld:
				label := quoteOldLinesLabel(start, end)
				textButton(c.Key("quote-diff-old-"+v.path), t, label, "引用旧版选中行到对话 (⌘L)",
					func() { a.quoteDiffToComposer(ch, v) })
			case chg.kind != changeDeleted:
				label := quoteLinesLabel(start, end)
				textButton(c.Key("quote-diff-"+v.path), t, label, "引用选中行到对话 (⌘L)",
					func() { a.quoteDiffToComposer(ch, v) })
			}
		}
		if showFind {
			changeButton(c.Key("find-in-diff"), t, searchIcon, "在文件中查找 (⌘F)", false,
				func() { v.diff.Run(editor.Find) })
		}
	}
	changeButton(c.Key("open-change-file-"+v.path), t, openFileIcon, "在文件面板打开",
		!canOpenChangeFile(chg), func() { a.openChangeFile(ch, v.path) })
}

func (a *App) changeViewBody(
	c *ui.Context, t *ui.Theme, ch *chat, v *changeView, chg fileChange,
	effectiveSplit, fitContent bool,
) {
	switch {
	case !v.loaded && v.loading:
		panelLoading(c, t, "正在读取对比…")
	case v.kind == diffViewImage:
		changeImageCompare(c, t, v, effectiveSplit, fitContent)
	case v.kind == diffViewInfo:
		a.changeInfoCard(c, t, ch, v, chg)
	case v.kind == diffViewNote:
		a.changeNoteCard(c, t, ch, v, chg)
	case v.diff == nil:
		panelLoading(c, t, "正在读取对比…")
	default:
		a.renderTextDiff(c, t, ch.changes.opts, v, effectiveSplit, fitContent)
	}
}

func (a *App) renderTextDiff(
	c *ui.Context, t *ui.Theme, opts changeOptions, v *changeView, effectiveSplit, fitContent bool,
) {
	theme := codeTheme(t)
	theme.Background = surfaceCanvas(t)
	v.diff.Theme = theme
	v.diff.Font = codeFont
	v.diff.Wrap = !opts.noWrap
	v.diff.FitContent = fitContent
	v.diff.ScrollPastEnd = !fitContent
	v.diff.Layout = editor.DiffUnified
	if effectiveSplit {
		v.diff.Layout = editor.DiffSplit
	}
	if fitContent {
		// 全部文件连续视图下让内嵌查找条与跳行条避开吸顶文件头，避免遮挡与点击被拦截。
		v.diff.RenderFindBar = func(c *ui.Context, bar ui.Element, f *editor.FindBar) {
			bar.Top(changeSectionHeadH + space1)
			editor.DefaultFindBar(c, bar, f)
		}
		v.diff.RenderGoToLine = func(c *ui.Context, bar ui.Element, g *editor.GoToLineBar) {
			bar.Top(changeSectionHeadH + space1)
			editor.DefaultGoToLine(c, bar, g)
		}
	} else {
		v.diff.RenderFindBar = nil
		v.diff.RenderGoToLine = nil
	}
	el := editor.DiffView(c, v.diff).FillWidth()
	if !fitContent {
		el.Grow(1)
	}
	if !v.diff.Comparing() {
		if v.hasPendingScroll {
			v.hasPendingScroll = false
			v.firstHunkPending = false
			v.diff.SetScrollY(v.pendingScrollY)
			c.Invalidate()
		} else if v.firstHunkPending {
			v.firstHunkPending = false
			if !fitContent {
				v.diff.GoToHunk(0)
				c.Invalidate()
			}
		}
	}
}

func (a *App) changeInfoCard(c *ui.Context, t *ui.Theme, ch *chat, v *changeView, chg fileChange) {
	panelEmptyActions(c, t, diffIcon, v.title, v.detail, func() {
		if v.wsNoDiff {
			uiButton(c.Key("show-ws-diff"), t, btnSecondary, nil, "显示空白差异", false, func() {
				ch.changes.opts.ignoreWhitespace = false
				a.applyDiffOptionChange(ch, true)
			})
		}
		if canOpenChangeFile(chg) {
			uiButton(c.Key("info-open-file"), t, btnSecondary, nil, "在文件面板打开", false, func() {
				a.openChangeFile(ch, v.path)
			})
		}
	})
}

func (a *App) changeNoteCard(c *ui.Context, t *ui.Theme, ch *chat, v *changeView, chg fileChange) {
	panelEmptyActions(c, t, diffIcon, v.title, v.detail, func() {
		if v.canForce {
			uiButton(c.Key("force-load-diff"), t, btnPrimary, nil, "仍然加载对比", false, func() {
				a.loadDiffFor(ch, v.path, true)
			})
		}
		if canOpenChangeFile(chg) {
			uiButton(c.Key("note-open-file"), t, btnSecondary, nil, "在文件面板打开", false, func() {
				a.openChangeFile(ch, v.path)
			})
		}
		if chg.worktreeExists {
			uiButton(c.Key("note-reveal-file"), t, btnSecondary, nil, revealLabel(), false, func() {
				mygo.Shell.ShowItemInFolder(filepath.Join(ch.cwd, v.path))
			})
		}
	})
}

func changeImageCompare(
	c *ui.Context, t *ui.Theme, v *changeView, sideBySide, fitContent bool,
) {
	body := func() {
		both := v.oldImg != nil && v.newImg != nil
		if both && sideBySide {
			ui.Row(c).Gap(space4).Padding(space4).AlignItems(ui.Start).Children(func() {
				imageDiffPane(c, t, "变更前", v.path, v.oldImg, true)
				imageDiffPane(c, t, "变更后", v.path, v.newImg, true)
			})
			return
		}
		ui.Column(c).Gap(space4).Padding(space4).AlignItems(ui.Center).Children(func() {
			if v.oldImg != nil {
				label := "变更前"
				if v.newImg == nil {
					label = "已删除"
				}
				imageDiffPane(c, t, label, v.path, v.oldImg, false)
			}
			if v.newImg != nil {
				label := "变更后"
				if v.oldImg == nil {
					label = "新增图片"
				}
				imageDiffPane(c, t, label, v.path, v.newImg, false)
			}
		})
	}
	if fitContent {
		body()
		return
	}
	ui.Scroll(c.Key("img-diff-scroll-" + v.path)).Grow(1).MinHeight(0).Children(body)
}

func imageDiffPane(
	c *ui.Context, t *ui.Theme, title, rel string, img *changeImage, grow bool,
) {
	col := ui.Column(c.Key("img-pane-" + title)).Gap(space2).AlignItems(ui.Center)
	if grow {
		col.Grow(1).Basis(0).MinWidth(0)
	}
	light, dark := checkerLight(t), checkerDark(t)
	w, _ := ui.ImageSize(img.src)
	col.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			ui.Text(c, title).FontSize(captionSize).TextColor(t.Text).SingleLine()
			meta := fmt.Sprintf("%d × %d · %s", img.width, img.height, formatBytes(img.size))
			ui.Text(c, meta).FontSize(captionSize).TextColor(t.TextMuted).SingleLine()
		})
		frame := ui.Column(c).Radius(radiusMD).Border(1, borderDefault(t)).Clip()
		frame.Draw(func(p *ui.Painter, r ui.Rect) {
			drawCheckerboard(p, r, checkerCell, light, dark)
		})
		frame.Children(func() {
			ui.Image(c, img.src).FillWidth().MaxWidth(w).Label(path.Base(rel))
		})
	})
}

func changeButton(
	c *ui.Context, t *ui.Theme, glyph *ui.SVG, label string, disabled bool, click func(),
) ui.Element {
	return uiIconButton(c, t, glyph, label, barButton, false, disabled, click)
}
