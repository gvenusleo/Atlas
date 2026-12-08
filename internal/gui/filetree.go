package gui

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

var noKids = []string{}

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

func (a *App) fileTree(c *ui.Context, t *ui.Theme, ch *chat) {
	fp := ch.files
	container := ui.Column(c).Fill()
	container.ContextMenu(func(m *ui.Menu) { a.createItems(m, ch, "") })
	container.Children(func() {
		ui.SearchField(c, &fp.filter).Placeholder("筛选文件…").Label("筛选文件").
			FontSize(captionSize).Background(ui.Transparent).
			Padding(space1, space2).Margin(space2, space2, space1)
		if fp.filter != "" {
			a.filterResults(c, t, ch)
			return
		}
		a.fileOutline(c, t, ch)
	})
}

func (a *App) fileOutline(c *ui.Context, t *ui.Theme, ch *chat) {
	fp := ch.files
	if active := fp.activeRel(ch.cwd); active != fp.shown {
		fp.shown = active
		fp.chosen.Clear()
		if active != "" {
			fp.chosen.Add(active)
		}
	}
	var clicked string
	var prefix ui.Element
	fp.tree.Prefix = func(r ui.OutlineRow) { prefix = filePrefix(c, t, r) }
	tree := outlineTree(c, t, &fp.tree, &fp.chosen, fp.kids[""], fp.children,
		func(item string) {
			prefix.ContextMenu(a.pathMenu(ch, item))
			a.fileItem(c, t, ch, item, &clicked)
		}).OnChange(func() { a.openChosen(ch) }).
		OnSubmit(func() { a.activateFileTreeSelection(ch) })
	a.handleFileEntryShortcuts(tree, ch, ch.files.selectedItem())
	fp.tree.Prefix = nil
	if fp.reveal != "" {
		for i := range fp.tree.Rows() {
			if fp.tree.Item(i) == fp.reveal {
				fp.tree.List.ScrollIntoView(i)
				fp.reveal = ""
				break
			}
		}
	}
	if clicked != "" {
		chooseDir(&fp.chosen, &fp.tree.Open, clicked)
	}
	opened := make(map[string]bool)
	for dir := range fp.tree.Open.All() {
		opened[dir] = true
		if !fp.opened[dir] && fp.isDir[dir] {
			a.readDir(ch, dir)
		}
	}
	fp.opened = opened
}

func (fp *filePanel) selectedItem() string {
	var selected string
	count := 0
	for item := range fp.chosen.All() {
		selected = item
		count++
		if count > 1 {
			return ""
		}
	}
	return selected
}

func (a *App) activateFileTreeSelection(ch *chat) {
	fp := ch.files
	rel := fp.selectedItem()
	if rel == "" {
		return
	}
	if fp.isDir[rel] {
		chooseDir(&fp.chosen, &fp.tree.Open, rel)
		return
	}
	a.openFile(ch, rel)
}

func (a *App) handleFileEntryShortcuts(el ui.Element, ch *chat, rel string) {
	if rel == "" {
		return
	}
	if el.Shortcut(ui.Cmd, ui.KeyBackspace) || el.Shortcut(ui.Cmd, ui.KeyDelete) {
		a.beginFileDelete(ch, rel)
		return
	}
	if el.Shortcut(ui.Cmd, ui.KeyR) || el.Shortcut(0, ui.KeyF2) {
		a.beginFileRename(ch, rel)
	}
}

func (a *App) openChosen(ch *chat) {
	fp := ch.files
	active := fp.activeRel(ch.cwd)
	for item := range fp.chosen.All() {
		if !fp.isDir[item] && item != active {
			a.openPreviewFile(ch, item)
			return
		}
	}
}

func (a *App) fileItem(c *ui.Context, t *ui.Theme, ch *chat, item string, clicked *string) {
	isDir := ch.files.isDir[item]
	row := treeItem(c, t, !isDir).Padding(space1, space2, space1, 0).
		ContextMenu(a.pathMenu(ch, item))
	row.Children(func() {
		if !isDir {
			renderFileIcon(c, t, fileIcon(item))
		}
		ui.Text(c, path.Base(item)).FontSize(uiSize).SingleLine().Grow(1).MinWidth(0)
	})
	if isDir && row.Clicked() {
		*clicked = item
	} else if !isDir && row.RowDoubleClicked() {
		a.openFile(ch, item)
	}
}

func (a *App) filterResults(c *ui.Context, t *ui.Theme, ch *chat) {
	fp, ix := ch.files, &ch.index
	if ix.stale(ch.cwd) {
		a.loadPaths(ch)
	}
	found := fp.found.get(rankKey{fp.filter, ix.version}, func() []string {
		files := slices.DeleteFunc(slices.Clone(ix.paths), func(p string) bool {
			return strings.HasSuffix(p, "/")
		})
		return rankPaths(files, fp.filter, mentionLimit)
	})
	if len(found) == 0 {
		if ix.loading {
			panelLoading(c, t, "正在索引文件…")
		} else {
			panelEmpty(c, t, searchIcon, "没有匹配的文件", "", "", nil)
		}
		return
	}
	ui.Scroll(c).Grow(1).Padding(space1, space2, space2).Children(func() {
		for _, p := range found {
			a.resultRow(c, t, ch, p)
		}
	})
}

func (a *App) resultRow(c *ui.Context, t *ui.Theme, ch *chat, p string) {
	dir, name := path.Split(p)
	row := ui.ButtonBase(c.Key(p)).Justify(ui.Start).AlignItems(ui.Center).Gap(space2).
		Padding(space1, space1+2).Radius(radiusSM).Label(p).ContextMenu(a.pathMenu(ch, p))
	switch {
	case ch.files.activePath() == filepath.Join(ch.cwd, p):
		row.Background(fillSelected(t))
	case row.Hovered():
		row.Background(fillHover(t))
	}
	row.OnClick(func() { a.openPreviewFile(ch, p) })
	if row.DoubleClicked() {
		a.openFile(ch, p)
	}
	a.handleFileEntryShortcuts(row, ch, p)
	row.Children(func() {
		renderFileIcon(c, t, fileIcon(p))
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, name).FontSize(uiSize).SingleLine()
			if dir != "" {
				ui.Text(c, strings.TrimSuffix(dir, "/")).FontSize(captionSize).
					TextColor(t.TextMuted).SingleLine()
			}
		})
	})
}
