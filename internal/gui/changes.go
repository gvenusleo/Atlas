package gui

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type revertRequest struct {
	ch      *chat
	cp      *changePanel
	file    fileChange
	hunk    int // 小于零时还原整个文件
	version int
	open    bool
}

// changePanel 是会话的更改面板：工作目录下相对 HEAD 的更改文件树，以及选中文件的对比与提交栏。
type changePanel struct {
	cwd     string
	gen     int
	set     changeSet
	loaded  bool
	loading bool
	again   bool

	roots  []string
	kids   map[string][]string
	files  map[string]fileChange
	seen   map[string]bool
	tree   ui.OutlineState[string]
	chosen ui.Selection[string]

	selected   string
	view       *changeView
	views      map[string]*changeView
	paths      []string
	reveal     bool
	focus      ui.Handle
	treeHidden bool
	treeWidth  float32
	split      bool

	commitMsg  string
	committing bool
}

type changeView struct {
	path             string
	seq              int
	version          int
	note             string
	stat             fileStat
	diff             *editor.DiffState
	firstHunkPending bool
}

func (a *App) toggleChanges() { a.togglePanel(changesPanel) }

func (a *App) openChangesPanel(ch *chat) {
	if ch.changes == nil {
		ch.changes = &changePanel{treeWidth: treeDefault}
	}
	cp := ch.changes
	if cp.views == nil || cp.cwd != ch.cwd {
		cp.reset(ch.cwd)
	}
	a.refreshChanges(ch)
}

func (cp *changePanel) reset(cwd string) {
	cp.cwd = cwd
	cp.gen++
	cp.set, cp.loaded, cp.loading, cp.again = changeSet{}, false, false, false
	cp.roots, cp.kids, cp.files, cp.seen = nil, nil, nil, map[string]bool{}
	cp.tree.Open.Clear()
	cp.chosen.Clear()
	cp.selected, cp.view, cp.paths = "", nil, nil
	cp.views = map[string]*changeView{}
	cp.reveal = false
	cp.commitMsg, cp.committing = "", false
}

func (a *App) refreshChanges(ch *chat) {
	if !a.chatActive(ch) {
		return
	}
	a.refreshBranch(ch, false)
	cp := ch.changes
	if cp.loading {
		cp.again = true
		return
	}
	cp.loading = true
	cwd, gen := cp.cwd, cp.gen
	go func() {
		set := loadChanges(cwd)
		a.win.Update(func() {
			if cp.gen != gen || !a.chatActive(ch) {
				return
			}
			cp.loading = false
			cp.set, cp.loaded = set, true
			cp.updateFiles()
			a.loadDiff(ch)
			if cp.again {
				cp.again = false
				a.refreshChanges(ch)
			}
		})
	}()
}

func (cp *changePanel) choose(rel string) {
	cp.chosen.Clear()
	if rel != "" {
		cp.chosen.Add(rel)
	}
}

func (a *App) showChosen(ch *chat) {
	cp := ch.changes
	for item := range cp.chosen.All() {
		if _, ok := cp.files[item]; ok && item != cp.selected {
			cp.selected = item
			a.loadDiff(ch)
			return
		}
	}
}

func (a *App) stepFile(ch *chat, delta int) {
	cp := ch.changes
	index := slices.Index(cp.paths, cp.selected) + delta
	if index < 0 || index >= len(cp.paths) {
		return
	}
	cp.selected = cp.paths[index]
	cp.choose(cp.selected)
	cp.revealFile()
	a.loadDiff(ch)
}

func (a *App) openChangeFile(ch *chat) {
	v := ch.changes.view
	chg, ok := ch.changes.files[ch.changes.selected]
	if !ok || chg.kind == changeDeleted || v == nil {
		return
	}
	a.showFile(ch, v.path)
	if v.diff != nil && !v.firstHunkPending && !v.diff.Comparing() {
		tb := ch.files.tabs[ch.files.active]
		tb.showPosition(v.findSourcePosition())
	}
}

func (a *App) quoteDiffToComposer(ch *chat, v *changeView) {
	if v == nil || v.diff == nil {
		return
	}
	r, ok := v.diff.SelectedLines()
	if !ok {
		a.toast = "请先点击或拖选代码行号，再引用到对话"
		return
	}
	if r.Side != editor.DiffNew {
		a.toast = "请选择工作区一侧的行号，再引用到对话"
		return
	}
	start, end := r.Start+1, r.End+1
	ref := pathMention(fmt.Sprintf("%s#L%d", v.path, start))
	if end > start {
		ref = pathMention(fmt.Sprintf("%s#L%d-L%d", v.path, start, end))
	}
	if ch.input != "" && !strings.HasSuffix(ch.input, " ") && !strings.HasSuffix(ch.input, "\n") {
		ch.input += " "
	}
	ch.input += ref + " "
	ch.focusInput = true
	ch.inspectorExpanded = false
}

func (a *App) confirmRevert(req *revertRequest) {
	ch, cp, file := req.ch, req.cp, req.file
	v := cp.views[file.path]
	current := cp.files[file.path]
	if ch != a.current || ch.changes != cp || cp.cwd != ch.cwd ||
		file.repo != current.repo || !file.sameTarget(current) ||
		req.hunk >= 0 && (v == nil || v.version != req.version) {
		a.toast = "更改已刷新，请重新选择要还原的内容"
		return
	}
	abs := filepath.Join(cp.cwd, file.path)
	if a.wt.recoveries[ch.id].Root != "" || a.branchSwitchPending(ch.cwd, ch.branch.dir) ||
		a.branchHasWrites(filepath.Dir(abs)) || !a.beginFileWrite(abs) {
		a.toast = "工作树不可用，请稍后再试或先恢复工作树"
		return
	}
	cwd := cp.cwd
	var apply func() error
	if req.hunk < 0 {
		apply = func() error { return restoreChange(cwd, file, mygo.Shell.TrashItem) }
	} else {
		apply = v.hunkRevert(cwd, file, req.hunk)
	}
	go func() {
		err := apply()
		a.win.Update(func() {
			a.endFileWrite(abs)
			if err != nil {
				a.toast = "还原失败：" + err.Error()
			} else {
				a.toast = "已还原 " + path.Base(file.path)
			}
			if a.chatActive(ch) && ch.changes == cp {
				a.refreshChanges(ch)
			}
		})
	}()
}

func (v *changeView) hunkRevert(cwd string, file fileChange, index int) func() error {
	if v.diff == nil || v.diff.Comparing() || index < 0 || index >= len(v.diff.Hunks()) {
		return func() error { return errChanged }
	}
	before, after, stat := v.diff.Old.Snapshot(), v.diff.New.Snapshot(), v.stat
	hunk := v.diff.Hunks()[index]
	return func() error {
		abs := filepath.Join(cwd, file.path)
		info, err := os.Lstat(abs)
		if err != nil || !info.Mode().IsRegular() || !stat.same(info) {
			return errChanged
		}
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		head, err := readRepoHead(ctx, filepath.Join(cwd, file.repo))
		if err != nil {
			return err
		}
		if head == "" || head != file.head {
			return errChanged
		}
		oldText, newText, note, _ := readChange(cwd, file)
		if note != "" || !snapshotMatches(before, oldText) || !snapshotMatches(after, newText) {
			return errChanged
		}
		// 在副本上应用改动块，写入失败时保留原对比。
		diff := &editor.DiffState{Old: editor.NewBuffer(oldText), New: editor.NewBuffer(newText)}
		hunks := diff.Hunks()
		if index >= len(hunks) || hunks[index] != hunk {
			return errChanged
		}
		diff.Revert(index)
		_, err = writeFileSnapshot(abs, diff.New.Snapshot(), stat, true)
		return err
	}
}

func snapshotMatches(snap editor.Snapshot, text string) bool {
	var b strings.Builder
	_, _ = snap.WriteTo(&b)
	return b.String() == text
}

func (a *App) commitAll(ch *chat) {
	cp := ch.changes
	if cp == nil || cp.committing || cp.loading {
		return
	}
	msg := strings.TrimSpace(cp.commitMsg)
	if msg == "" || len(cp.set.files) == 0 {
		return
	}
	cwd, gen := ch.cwd, cp.gen
	repos := changesByRepository(cp.set.files)
	var dirs []string
	for repo := range repos {
		dir := filepath.Join(cwd, repo)
		if a.worktreeBlocked(dir) || a.branchSwitchPending(dir, "") || a.branchHasWrites(dir) {
			a.toast = "工作树不可用，请稍后再试"
			return
		}
		dirs = append(dirs, dir)
	}
	if a.wt.recoveries[ch.id].Root != "" {
		a.toast = "请先恢复工作树"
		return
	}
	for _, dir := range dirs {
		a.beginFileWrite(dir)
	}
	cp.committing = true
	go func() {
		message, complete := commitChanges(cwd, msg, repos)
		a.win.Update(func() {
			for _, dir := range dirs {
				a.endFileWrite(dir)
			}
			if cp.gen == gen {
				cp.committing = false
				if complete {
					cp.commitMsg = ""
				}
			}
			a.toast = message
			if a.chatActive(ch) && ch.changes == cp {
				a.refreshChanges(ch)
				a.refreshBranch(ch, true)
			}
		})
	}()
}

func (a *App) loadDiff(ch *chat) {
	cp := ch.changes
	chg, ok := cp.files[cp.selected]
	if !ok {
		cp.view = nil
		return
	}
	cwd, gen := cp.cwd, cp.gen
	if cp.view == nil || cp.view.path != chg.path {
		cp.view = cp.views[chg.path]
		if cp.view == nil {
			cp.view = &changeView{path: chg.path}
			cp.views[chg.path] = cp.view
		}
	}
	view := cp.view
	view.seq++
	seq := view.seq
	go func() {
		before, after, note, stat := readChange(cwd, chg)
		a.win.Update(func() {
			if cp.gen != gen || cp.view != view || view.seq != seq || !a.chatActive(ch) ||
				ch.changes != cp {
				return
			}
			view.stat = stat
			view.show(before, after, note)
		})
	}()
}

func (v *changeView) show(before, after, note string) {
	v.version++
	v.note = note
	if note != "" {
		v.diff = nil
		return
	}
	if v.diff != nil {
		if v.diff.Old.String() != before {
			v.diff.Old.Reset(before)
		}
		if v.diff.New.String() != after {
			v.diff.New.Reset(after)
		}
		return
	}
	old, text := editor.NewBuffer(before), editor.NewBuffer(after)
	lang := editor.LanguageFor(v.path)
	old.SetLanguage(lang)
	text.SetLanguage(lang)
	v.diff = &editor.DiffState{
		Old: old, New: text, Wrap: true, Font: codeFont, ScrollPastEnd: true,
		LineSelection: true,
	}
	v.firstHunkPending = true
}

func (v *changeView) navigateDiff(command editor.Command) {
	d := v.diff
	if !v.firstHunkPending && !d.Comparing() && d.Run(command) {
		d.Focus()
	}
}

func (v *changeView) findSourcePosition() editor.Pos {
	d := v.diff
	pos := d.CursorPos()
	if d.ActiveSide() != editor.DiffOld {
		return pos
	}
	delta := 0
	for _, h := range d.Hunks() {
		if pos.Line < h.OldStart {
			break
		}
		if pos.Line < h.OldEnd {
			return editor.Pos{Line: h.NewStart}
		}
		delta = h.NewEnd - h.OldEnd
	}
	pos.Line += delta
	return pos
}

func (cp *changePanel) buildTree() {
	cp.kids, cp.files = map[string][]string{}, map[string]fileChange{}
	linked := map[string]bool{}
	var top []string
	for _, f := range cp.set.files {
		cp.files[f.path] = f
		item := f.path
		for !linked[item] {
			linked[item] = true
			dir := path.Dir(item)
			if dir == "." {
				top = append(top, item)
				break
			}
			cp.kids[dir] = append(cp.kids[dir], item)
			item = dir
		}
	}
	byName := func(x, y string) int {
		if dx, dy := cp.kids[x] != nil, cp.kids[y] != nil; dx != dy {
			if dx {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(path.Base(x)), strings.ToLower(path.Base(y))),
			cmp.Compare(x, y))
	}
	slices.SortFunc(top, byName)
	cp.roots = top
	for dir, items := range cp.kids {
		slices.SortFunc(items, byName)
		if !cp.seen[dir] {
			cp.seen[dir] = true
			cp.tree.Open.Add(dir)
		}
	}
}

func (cp *changePanel) updateFiles() {
	cp.buildTree()
	_, present := cp.files[cp.selected]
	if !present {
		cp.selected = cp.findRemainingFile()
	}
	cp.paths = cp.paths[:0]
	cp.appendFiles(cp.roots)
	maps.DeleteFunc(cp.views, func(rel string, _ *changeView) bool {
		_, ok := cp.files[rel]
		return !ok
	})
	if !present {
		if cp.selected == "" && len(cp.paths) > 0 {
			cp.selected = cp.paths[0]
		}
		cp.revealFile()
	}
	cp.choose(cp.selected)
}

func (cp *changePanel) findRemainingFile() string {
	index := slices.Index(cp.paths, cp.selected)
	for _, rel := range cp.paths[index+1:] {
		if _, ok := cp.files[rel]; ok {
			return rel
		}
	}
	for i := index - 1; i >= 0; i-- {
		rel := cp.paths[i]
		if _, ok := cp.files[rel]; ok {
			return rel
		}
	}
	return ""
}

func (cp *changePanel) appendFiles(items []string) {
	for _, item := range items {
		if kids := cp.kids[item]; kids != nil {
			cp.appendFiles(kids)
		} else {
			cp.paths = append(cp.paths, item)
		}
	}
}

func (cp *changePanel) revealFile() {
	if cp.selected == "" {
		return
	}
	for dir := path.Dir(cp.selected); dir != "."; dir = path.Dir(dir) {
		cp.tree.Open.Add(dir)
	}
	cp.reveal = true
}

func (cp *changePanel) children(item string) []string { return cp.kids[item] }
