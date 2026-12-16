package gui

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

var (
	// 外层吸顶容器保持不透明底色，避免滚动时下方代码透出；内层整行叠加半透明悬停底色。
	sectionHeaderStyle = s.Of(
		s.Height(changeSectionHeadH), s.NoShrink(true),
		s.Background(s.Palette.Surface), s.BorderColor(tokenBorderSubtle),
		s.Position(s.Sticky), s.Top(0), s.BorderWidth(0, 0, 1, 0),
	)
	sectionHeaderRowStyle = s.Of(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(space1),
		s.Padding(0, space2, 0, 0),
		s.Hover(s.Background(tokenFillHover)),
	)
	sectionToggleStyle = s.Of(
		s.Grow(1), s.MinWidth(0), s.NoShrink(false), s.Shrink(1),
		s.Height(s.Fill), s.Padding(0, space1, 0, space3),
		s.Align(s.Center), s.Justify(s.Start), s.Gap(space1),
	)
)

func (a *App) changeContent(
	ch *chat, contentW func() float32, effectiveSplit, hasBanner func() bool,
) {
	cp := ch.changes
	isAll := func() bool {
		cp.rev.Get()
		return cp.opts.allFiles
	}
	ui.Show(isAll, func() {
		a.changeAllFilesContent(ch, effectiveSplit, hasBanner)
	}, func() {
		a.changeSingleContent(ch, contentW, effectiveSplit)
	})
}

func (a *App) changeSingleContent(
	ch *chat, contentW func() float32, effectiveSplit func() bool,
) {
	cp := ch.changes
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		curKey := func() string {
			cp.rev.Get()
			if len(cp.paths) == 0 && peekSig(cp.filterSig) != "" {
				return "__empty_filter__"
			}
			if cp.view == nil {
				return "__none__"
			}
			return cp.view.path
		}
		ui.DynamicOn(curKey, func(key string) {
			switch key {
			case "__empty_filter__":
				panelEmpty(searchIcon, "没有匹配的更改", "", "清除筛选", func() {
					cp.filterSig.Set("")
					a.onChangeFilterChanged(ch)
				})
			case "__none__":
				panelEmpty(diffIcon, "未选择文件", "从左侧更改列表选择一个文件查看对比", "", nil)
			default:
				v := cp.view
				if v == nil {
					return
				}
				chgFn := func() fileChange {
					cp.rev.Get()
					return cp.files[v.path]
				}
				ui.Column().Key("change-"+v.path).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
					a.changeHeader(ch, v, chgFn, contentW)
					a.changeViewBody(ch, v, chgFn, effectiveSplit, false)
				})
			}
		})
	})
}

func (a *App) changeAllFilesContent(
	ch *chat, effectiveSplit, hasBanner func() bool,
) {
	cp := ch.changes
	ui.Column().Key("change-all-files").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		hasPaths := func() bool {
			cp.rev.Get()
			return len(cp.paths) > 0
		}
		ui.Show(hasPaths, func() {
			scroll := ui.ScrollView().Key("change-all-scroll").TrackScroll(cp.allScroll).Style(
				s.Grow(1), s.MinHeight(0),
				s.When(func() bool { return !hasBanner() }, topSubtleBorderStyle),
			)
			scroll.Children(func() {
				ui.Column().Children(func() {
					ui.For(func() []string {
						cp.rev.Get()
						return cp.paths
					}, func(rel string) string { return rel }, func(rel string) {
						a.changeFileSection(ch, rel, effectiveSplit)
					})
				})
			})
		}, func() {
			panelEmpty(searchIcon, "没有匹配的更改", "", "清除筛选", func() {
				cp.filterSig.Set("")
				a.onChangeFilterChanged(ch)
			})
		})
	})
}

func (a *App) changeFileSection(ch *chat, rel string, effectiveSplit func() bool) {
	cp := ch.changes
	isOpen := func() bool {
		cp.rev.Get()
		return cp.isExpanded(rel)
	}
	section := ui.Column().Key("all-section-"+rel).Style(
		s.Background(s.Palette.Background),
		s.Dynamic(func() s.Attr {
			if isOpen() {
				return s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(tokenBorderSubtle))
			}
			return s.Attr{}
		}),
	)
	ui.Effect(func() {
		cp.rev.Get()
		if cp.scrollTo == rel {
			section.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start})
			cp.scrollTo = ""
		}
	})
	section.Children(func() {
		a.changeSectionHeader(ch, rel, isOpen)
		ui.Show(isOpen, func() {
			chgFn := func() fileChange {
				cp.rev.Get()
				return cp.files[rel]
			}
			ui.DynamicOn(func() *changeView {
				cp.rev.Get()
				return cp.views[rel]
			}, func(v *changeView) {
				if v == nil {
					panelLoading("正在读取对比…")
					return
				}
				a.changeViewBody(ch, v, chgFn, effectiveSplit, true)
			})
		})
	})
}

func (a *App) changeSectionHeader(ch *chat, rel string, isOpen func() bool) {
	cp := ch.changes
	chgFn := func() fileChange {
		cp.rev.Get()
		return cp.files[rel]
	}
	ui.Box().Key("sec-head-" + rel).Style(sectionHeaderStyle).Children(func() {
		ui.Row().Style(sectionHeaderRowStyle).Children(func() {
			ui.ButtonBase().Key("toggle-" + rel).Style(sectionToggleStyle).
				Label(func() string {
					if isOpen() {
						return "折叠 " + rel
					}
					return "展开 " + rel
				}).
				OnClick(func() { a.toggleChangeSection(ch, rel) }).
				Children(func() {
					ui.Icon(chevronIcon).Style(
						s.FontSize(iconSM), s.TextColor(s.Palette.TextMuted),
						s.NoShrink(true), chevronAnimAttr,
						s.Rotate(func() float32 {
							if isOpen() {
								return 90
							}
							return 0
						}),
					)
					renderFileIcon(fileIcon(rel))
					ui.Dynamic(func() {
						changePathTitle(chgFn())
					})
					ui.Show(func() bool {
						chg := chgFn()
						return chg.added+chg.removed > 0
					}, func() {
						diffPill(func() (int, int) {
							chg := chgFn()
							return chg.added, chg.removed
						})
					})
					changeStatusTagReactive(chgFn)
				})
			type secActKey struct {
				v       *changeView
				open    bool
				canOpen bool
			}
			ui.DynamicOn(func() secActKey {
				cp.rev.Get()
				return secActKey{
					v:       cp.views[rel],
					open:    cp.isExpanded(rel),
					canOpen: canOpenChangeFile(cp.files[rel]),
				}
			}, func(k secActKey) {
				if k.v != nil && k.open {
					a.changeActions(ch, k.v, chgFn, false)
				} else {
					changeButton(openFileIcon, "在文件面板打开",
						!k.canOpen, func() { a.openChangeFile(ch, rel) })
				}
			})
		})
	})
}

func (a *App) changeHeader(
	ch *chat, v *changeView, chgFn func() fileChange, contentW func() float32,
) {
	compact := func() bool { return contentW() < changeHeaderCompactW }
	ui.Row().Style(
		s.Height(changeSectionHeadH), s.NoShrink(true), s.Align(s.Center), s.Gap(space1), s.Padding(0, space2),
		s.BorderColor(tokenBorderSubtle), s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		a.changeFiles(ch)
		ui.Dynamic(func() {
			changePathTitle(chgFn())
		})
		a.changeStats(v, compact)
		ui.DynamicOn(compact, func(isCompact bool) {
			a.changeActions(ch, v, chgFn, !isCompact)
		})
	})
}

// changePathTitle 使用左端省略路径展示当前文件，重命名时同时标明源路径。
func changePathTitle(chg fileChange) {
	if chg.kind == changeRenamed && chg.origRel != "" && chg.origRel != chg.path {
		tip := chg.origRel + " → " + chg.path
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(space1), s.Overflow(s.ClipX),
		).Tooltip(tip).Children(func() {
			ui.Text(path.Base(chg.origRel)).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.MinWidth(0), s.Shrink(1),
			)
			ui.Text("→").Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.NoShrink(true),
			)
			pathLabel(chg.path)
		})
		return
	}
	ui.Box().Style(s.Grow(1), s.MinWidth(0)).Tooltip(chg.path).Children(func() {
		pathLabel(chg.path)
	})
}

func (a *App) changeFiles(ch *chat) {
	cp := ch.changes
	indexFn := func() (int, int) {
		cp.rev.Get()
		return slices.Index(cp.paths, cp.selected), len(cp.paths)
	}
	uiIconButton(chevronLeftIcon, "上一个文件 (⌘[)", barButton, false, func() bool {
		idx, _ := indexFn()
		return idx <= 0
	}, func() {
		a.stepFile(ch, -1)
		cp.focus.Focus()
	})
	ui.Text(func() string {
		idx, n := indexFn()
		return fmt.Sprintf("%d/%d", idx+1, n)
	}).Style(
		s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
		s.SingleLine(true), s.NoShrink(true),
	).ContentTransition(ui.ContentTransition{Numeric: true})
	uiIconButton(chevronIcon, "下一个文件 (⌘])", barButton, false, func() bool {
		idx, n := indexFn()
		return idx+1 >= n
	}, func() {
		a.stepFile(ch, 1)
		cp.focus.Focus()
	})
}

func (a *App) changeStats(v *changeView, compact func() bool) {
	comparing := func() bool {
		v.rev.Get()
		return v.diff != nil && (v.firstHunkPending || v.diff.Comparing())
	}
	ready := func() bool {
		v.rev.Get()
		return v.diff != nil && !v.firstHunkPending && !v.diff.Comparing()
	}
	ui.Show(comparing, func() {
		ui.Text("正在比较…").Style(
			s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.NoShrink(true),
		)
	})
	ui.Show(ready, func() {
		ui.Show(func() bool {
			v.rev.Get()
			if compact() || v.diff == nil {
				return false
			}
			added, removed := v.diff.Stats()
			return added+removed > 0
		}, func() {
			diffPill(func() (int, int) {
				v.rev.Get()
				if v.diff == nil {
					return 0, 0
				}
				return v.diff.Stats()
			})
		})
		hasHunks := func() bool {
			v.rev.Get()
			return v.diff != nil && len(v.diff.Hunks()) > 0
		}
		ui.Show(hasHunks, func() {
			ui.Show(func() bool { return !compact() }, func() {
				ui.Text(func() string {
					v.rev.Get()
					v.hunkRev.Get()
					if v.diff == nil {
						return ""
					}
					hunks := v.diff.Hunks()
					if i, inside := v.diff.CurrentHunk(); inside {
						return fmt.Sprintf("%d/%d", i+1, len(hunks))
					}
					return fmt.Sprintf("共 %d 处改动", len(hunks))
				}).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true), s.NoShrink(true),
				).ContentTransition(ui.ContentTransition{Numeric: true})
			})
			changeButton(arrowUpIcon, "上一处改动 (⌥↑)", false,
				func() { v.navigateDiff(editor.PreviousHunk) })
			changeButton(arrowDownIcon, "下一处改动 (⌥↓)", false,
				func() { v.navigateDiff(editor.NextHunk) })
		})
	})
}

func (a *App) changeActions(
	ch *chat, v *changeView, chgFn func() fileChange, showFind bool,
) {
	ui.Dynamic(func() {
		v.rev.Get()
		chg := chgFn()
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
					textButton(label, "引用旧版选中行到对话 (⌘L)",
						func() { a.quoteDiffToComposer(ch, v) })
				case chg.kind != changeDeleted:
					label := quoteLinesLabel(start, end)
					textButton(label, "引用选中行到对话 (⌘L)",
						func() { a.quoteDiffToComposer(ch, v) })
				}
			}
			if showFind {
				changeButton(searchIcon, "在文件中查找 (⌘F)", false,
					func() { v.diff.Run(editor.Find) })
			}
		}
		changeButton(openFileIcon, "在文件面板打开",
			!canOpenChangeFile(chg), func() { a.openChangeFile(ch, v.path) })
	})
}

func (a *App) changeViewBody(
	ch *chat, v *changeView, chgFn func() fileChange,
	effectiveSplit func() bool, fitContent bool,
) {
	type bodyKey struct {
		mode uint8 // 0=loading, 1=image, 2=info, 3=note, 4=text
		diff *editor.DiffState
	}
	keyFn := func() bodyKey {
		v.rev.Get()
		switch {
		case !v.loaded && v.loading:
			return bodyKey{mode: 0}
		case v.kind == diffViewImage:
			return bodyKey{mode: 1}
		case v.kind == diffViewInfo:
			return bodyKey{mode: 2}
		case v.kind == diffViewNote:
			return bodyKey{mode: 3}
		case v.diff == nil:
			return bodyKey{mode: 0}
		default:
			return bodyKey{mode: 4, diff: v.diff}
		}
	}
	ui.DynamicOn(keyFn, func(k bodyKey) {
		switch k.mode {
		case 0:
			panelLoading("正在读取对比…")
		case 1:
			type imgKey struct {
				rev   int
				split bool
			}
			ui.DynamicOn(func() imgKey {
				return imgKey{rev: v.rev.Get(), split: effectiveSplit()}
			}, func(ik imgKey) {
				changeImageCompare(v, ik.split, fitContent)
			})
		case 2:
			ui.Dynamic(func() {
				v.rev.Get()
				a.changeInfoCard(ch, v, chgFn())
			})
		case 3:
			ui.Dynamic(func() {
				v.rev.Get()
				a.changeNoteCard(ch, v, chgFn())
			})
		case 4:
			a.renderTextDiff(ch.changes, v, effectiveSplit, fitContent)
		}
	})
}

func (a *App) renderTextDiff(
	cp *changePanel, v *changeView, effectiveSplit func() bool, fitContent bool,
) {
	c := ui.Current()
	layoutFn := func() editor.DiffLayout {
		if effectiveSplit() {
			return editor.DiffSplit
		}
		return editor.DiffUnified
	}
	// DiffLayout 切换（并排 ↔ 合并）需要重新挂载 DiffView。
	ui.DynamicOn(layoutFn, func(layout editor.DiffLayout) {
		v.diff.Wrap = !cp.opts.noWrap
		v.diff.FitContent = fitContent
		v.diff.ScrollPastEnd = !fitContent
		v.diff.Layout = layout
		if fitContent {
			// 全部文件连续视图下让内嵌查找条与跳行条避开吸顶文件头，避免遮挡与点击被拦截。
			v.diff.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
				bar.Style(s.Top(changeSectionHeadH + space1))
				editor.DefaultFindBar(bar, f)
			}
			v.diff.RenderGoToLine = func(bar ui.Element, g *editor.GoToLineBar) {
				bar.Style(s.Top(changeSectionHeadH + space1))
				editor.DefaultGoToLine(bar, g)
			}
		} else {
			v.diff.RenderFindBar = nil
			v.diff.RenderGoToLine = nil
		}
		a.bindDiffTheme(v.diff)
		el := editor.DiffView(v.diff).Style(s.Width(s.Fill))
		if !fitContent {
			el.Style(s.Grow(1), s.MinHeight(0))
		}
		el.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerRelease {
				c.Post(v.bumpHunk)
			}
		}).OnKey(func(ui.KeyEvent) bool {
			c.Post(v.bumpHunk)
			return false
		})
		ui.Watch(func() bool {
			return !v.diff.Comparing()
		}, func(ready, _ bool) {
			if !ready {
				return
			}
			if v.hasPendingScroll {
				v.hasPendingScroll = false
				v.firstHunkPending = false
				v.diff.SetScrollY(v.pendingScrollY)
				v.bump()
			} else if v.firstHunkPending {
				v.firstHunkPending = false
				if !fitContent {
					v.diff.GoToHunk(0)
				}
				v.bump()
			}
		})
		// 同步完成的比较在挂载后直接定位到首个改动块或恢复滚动位置。
		if v.hasPendingScroll || v.firstHunkPending {
			c.Post(func() {
				if v.diff == nil || v.diff.Comparing() {
					return
				}
				if v.hasPendingScroll {
					v.hasPendingScroll = false
					v.firstHunkPending = false
					v.diff.SetScrollY(v.pendingScrollY)
					v.bump()
				} else if v.firstHunkPending {
					v.firstHunkPending = false
					if !fitContent {
						v.diff.GoToHunk(0)
					}
					v.bump()
				}
			})
		}
	})
}

func (a *App) bindDiffTheme(diff *editor.DiffState) {
	c := ui.Current()
	type diffThemeKey struct {
		cfg   themeConfig
		theme *ui.Theme
	}
	applyTheme := func(t *ui.Theme) {
		theme := codeTheme(t)
		theme.Background = surfaceCanvas(t)
		diff.Theme = theme
		diff.Font = codeFont
	}
	applyTheme(ui.Untrack(c.Theme))
	ui.Watch(func() diffThemeKey {
		return diffThemeKey{cfg: a.themeCfg.Get(), theme: c.Theme()}
	}, func(cur, _ diffThemeKey) {
		applyTheme(cur.theme)
		diff.Refresh()
	})
}

func (a *App) changeInfoCard(ch *chat, v *changeView, chg fileChange) {
	panelEmptyActions(diffIcon, v.title, v.detail, func() {
		if v.wsNoDiff {
			uiButton(btnSecondary, nil, "显示空白差异", false, func() {
				ch.changes.opts.ignoreWhitespace = false
				a.applyDiffOptionChange(ch, true)
			})
		}
		if canOpenChangeFile(chg) {
			uiButton(btnSecondary, nil, "在文件面板打开", false, func() {
				a.openChangeFile(ch, v.path)
			})
		}
	})
}

func (a *App) changeNoteCard(ch *chat, v *changeView, chg fileChange) {
	panelEmptyActions(diffIcon, v.title, v.detail, func() {
		if v.canForce {
			uiButton(btnPrimary, nil, "仍然加载对比", false, func() {
				a.loadDiffFor(ch, v.path, true)
			})
		}
		if canOpenChangeFile(chg) {
			uiButton(btnSecondary, nil, "在文件面板打开", false, func() {
				a.openChangeFile(ch, v.path)
			})
		}
		if chg.worktreeExists {
			uiButton(btnSecondary, nil, revealLabel(), false, func() {
				mygo.Shell.ShowItemInFolder(filepath.Join(ch.cwd, v.path))
			})
		}
	})
}

func changeImageCompare(v *changeView, sideBySide, fitContent bool) {
	body := func() {
		both := v.oldImg != nil && v.newImg != nil
		if both && sideBySide {
			ui.Row().Style(s.Gap(space4), s.Padding(space4), s.Align(s.Start)).Children(func() {
				imageDiffPane("变更前", v.path, v.oldImg, true)
				imageDiffPane("变更后", v.path, v.newImg, true)
			})
			return
		}
		ui.Column().Style(s.Gap(space4), s.Padding(space4), s.Align(s.Center)).Children(func() {
			if v.oldImg != nil {
				label := "变更前"
				if v.newImg == nil {
					label = "已删除"
				}
				imageDiffPane(label, v.path, v.oldImg, false)
			}
			if v.newImg != nil {
				label := "变更后"
				if v.oldImg == nil {
					label = "新增图片"
				}
				imageDiffPane(label, v.path, v.newImg, false)
			}
		})
	}
	if fitContent {
		body()
		return
	}
	ui.ScrollView().Key("img-diff-scroll-"+v.path).Style(s.Grow(1), s.MinHeight(0)).Children(body)
}

func imageDiffPane(title, rel string, img *changeImage, grow bool) {
	c := ui.Current()
	releaseBitmapFromPath(c, img.src, img.restorePath, imageEdge)
	col := ui.Column().Key("img-pane-"+title).Style(s.Gap(space2), s.Align(s.Center))
	if grow {
		col.Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
	} else {
		col.Style(s.Width(s.Fill))
	}
	w, h := ui.ImageSize(img.src)
	col.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			ui.Text(title).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.Text), s.SingleLine(true),
			)
			meta := fmt.Sprintf("%d × %d · %s", img.width, img.height, formatBytes(img.size))
			ui.Text(meta).Style(
				s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
		frame := ui.Column().Style(
			s.Width(s.Fill), s.MaxWidth(w),
			s.Radius(radiusMD), s.BorderWidth(1),
			s.BorderColor(s.Palette.Border), s.Overflow(s.Clip),
		)
		frame.Draw(func(p *ui.Painter, r ui.Rect) {
			t := p.Theme()
			drawCheckerboard(p, r, checkerCell, checkerLight(t), checkerDark(t))
		})
		frame.Children(func() {
			el := ui.Image(func() ui.ImageSource { return img.src }).Style(s.Width(s.Fill))
			if w > 0 && h > 0 {
				el = el.Style(s.Height(s.Auto), s.AspectRatio(w/h))
			}
			el.Label(path.Base(rel))
		})
	})
}

func changeButton(glyph *ui.SVG, label string, disabled bool, click func()) ui.Element {
	return uiIconButton(glyph, label, barButton, false, disabled, click)
}
