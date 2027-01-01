package desktop

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

var noKids = []string{}

var filterRowStyle = s.Of(
	s.Justify(s.Start), s.Align(s.Center), s.Gap(space2),
	s.Padding(space1, space1+2), s.Radius(radiusSM),
	s.Hover(s.Background(tokenFillHover)),
)

func (fp *filePanel) children(item string) []string {
	if kids, read := fp.kids[item]; read {
		return kids
	}
	if fp.isDir[item] {
		return noKids
	}
	return nil
}

func (fp *filePanel) activeRel(cwd string) string {
	abs := fp.activePath()
	if abs == "" {
		return ""
	}
	rel, err := filepath.Rel(cwd, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (a *App) fileTree(ch *chat) {
	fp := ch.files
	container := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).
		ContextMenu(func(m *ui.Menu) { a.createItems(m, ch, "") })
	container.Children(func() {
		mounted := false
		ui.Watch(fp.filterSig.Get, func(_, _ string) {
			if !mounted {
				mounted = true
				return
			}
			fp.filterScroll.ScrollTo(0, 0)
		})
		sf := ui.SearchField(fp.filterSig).Placeholder("筛选文件…")
		sf.Label("筛选文件").Style(
			s.FontSize(captionSize), s.Background(s.Transparent),
			s.PaddingY(space1), s.Margin(space2, space2, space1, space2),
		)
		listTooltipScope(func() {
			ui.Show(func() bool { return fp.filterSig.Get() != "" },
				func() { a.filterResults(ch) },
				func() { a.fileOutline(ch) },
			)
		})
	})
}

func (a *App) fileOutline(ch *chat) {
	fp := ch.files
	// 当前标签变化时同步文件树选中项。
	ui.Watch(func() string {
		fp.tabsSig.Get()
		fp.activeSig.Get()
		fp.rev.Get()
		return fp.activeRel(ch.cwd)
	}, func(active, _ string) {
		if active != fp.shown {
			fp.shown = active
			fp.chosen.Set(active)
		}
	})
	// 展开新目录时懒加载其子条目。
	ui.Effect(func() {
		dirs := fp.openDirs.Keys()
		opened := make(map[string]bool, len(dirs))
		for _, dir := range dirs {
			opened[dir] = true
			if !fp.opened[dir] && fp.isDir[dir] {
				a.readDir(ch, dir)
			}
		}
		fp.opened = opened
	})

	roots := func() []string {
		fp.rev.Get()
		return fp.kids[""]
	}
	tree := outlineTree(roots, fp.openDirs, fp.chosen, fp.children, func(item string, r ui.TreeRow) {
		el := r.Element()
		el.ContextMenu(a.pathMenu(ch, item)).Tooltip(item)
		if fp.isDir[item] {
			el.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 1 {
					chooseDir(fp.chosen, fp.openDirs, item)
				}
			})
		}
		a.fileItem(ch, item, r)
	})
	tree.OnActivate(func(item string) { a.activateFileItem(ch, item) }).
		OnChange(func() { a.openChosen(ch) })
	// 若挂载当帧已有待定位项，清掉旧滚动恢复，避免 TrackScroll 覆盖随后的 ScrollTo。
	if fp.reveal != "" && treeRowIndex(fp.kids[""], fp.openDirs, fp.children, fp.reveal) >= 0 {
		fp.treeScroll = ui.NewScrollState()
	}
	tree.TrackScroll(fp.treeScroll)
	a.bindFileEntryShortcuts(tree.Element, ch, func() string { return fp.chosen.Peek() })
	ui.Effect(func() {
		fp.rev.Get()
		_ = fp.openDirs.Keys()
		if fp.reveal == "" {
			return
		}
		if idx := treeRowIndex(fp.kids[""], fp.openDirs, fp.children, fp.reveal); idx >= 0 {
			tree.ScrollTo(idx, s.Center)
			fp.reveal = ""
		}
	})
}

func (a *App) activateFileItem(ch *chat, rel string) {
	fp := ch.files
	if rel == "" {
		return
	}
	if fp.isDir[rel] {
		chooseDir(fp.chosen, fp.openDirs, rel)
		return
	}
	a.openFile(ch, rel)
}

func (a *App) bindFileEntryShortcuts(el ui.Element, ch *chat, getRel func() string) {
	del := func() {
		if rel := getRel(); rel != "" {
			a.beginFileDelete(ch, rel)
		}
	}
	ren := func() {
		if rel := getRel(); rel != "" {
			a.beginFileRename(ch, rel)
		}
	}
	el.OnShortcut(ui.Cmd, ui.KeyBackspace, del).
		OnShortcut(ui.Cmd, ui.KeyDelete, del).
		OnShortcut(ui.Cmd, ui.KeyR, ren).
		OnShortcut(0, ui.KeyF2, ren)
}

func (a *App) openChosen(ch *chat) {
	fp := ch.files
	item := fp.chosen.Peek()
	active := fp.activeRel(ch.cwd)
	if item != "" && !fp.isDir[item] && item != active {
		a.openPreviewFile(ch, item)
	}
}

func (a *App) fileItem(ch *chat, item string, r ui.TreeRow) {
	isDir := ch.files.isDir[item]
	treeItem().Children(func() {
		if isDir {
			kit.TreeDirContent(r.Expanded, path.Base(item), desktopTreeRowMetrics)
			return
		}
		kit.TreeFileContent(item, path.Base(item), desktopTreeRowMetrics)
	})
}

func (a *App) filterResults(ch *chat) {
	fp, ix := ch.files, &ch.index
	ui.Effect(func() {
		ch.stateRev.Get()
		if ix.stale(ch.cwd) {
			a.loadPaths(ch)
		}
	})
	found := ui.NewMemoFunc(func() []string {
		q := fp.filterSig.Get()
		ch.stateRev.Get()
		return fp.found.get(rankKey{q, ix.version}, func() []string {
			return rankPathEntries(ix.entries, q, mentionLimit, true)
		})
	}, slices.Equal)

	ui.Show(func() bool { return len(found.Get()) == 0 }, func() {
		ui.Show(func() bool {
			ch.stateRev.Get()
			return ix.loading
		}, func() {
			panelLoading("正在索引文件…")
		})
		ui.Show(func() bool {
			ch.stateRev.Get()
			return !ix.loading
		}, func() {
			panelEmpty(searchIcon, "没有匹配的文件", "", "", nil)
		})
	})
	ui.Show(func() bool { return len(found.Get()) > 0 }, func() {
		ui.ScrollView().TrackScroll(fp.filterScroll).
			Style(s.Grow(1), s.Padding(space1, space2, space2, space2)).Children(func() {
			ui.For(found, func(p string) string { return p }, func(p string) {
				a.resultRow(ch, p)
			})
		})
	})
}

func (a *App) resultRow(ch *chat, p string) {
	dir, name := path.Split(p)
	abs := filepath.Join(ch.cwd, p)
	row := ui.ButtonBase().Key(p).Style(
		filterRowStyle,
		s.When(func() bool {
			ch.files.tabsSig.Get()
			ch.files.activeSig.Get()
			return ch.files.activePath() == abs
		}, selectedFillStyle),
	).Label(p).ContextMenu(a.pathMenu(ch, p)).
		OnClick(func() { a.openPreviewFile(ch, p) }).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks >= 2 {
				a.openFile(ch, p)
			}
		})
	a.bindFileEntryShortcuts(row, ch, func() string { return p })
	row.Children(func() {
		renderFileIcon(fileIcon(p))
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(name).Style(s.FontSize(uiSize), s.SingleLine(true))
			if dir != "" {
				ui.Text(strings.TrimSuffix(dir, "/")).Style(
					s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			}
		})
	})
}
