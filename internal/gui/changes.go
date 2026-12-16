package gui

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const (
	changeDebounce       = 300 * time.Millisecond
	changeViewCacheLimit = 20
	diffSplitMinWidth    = 640
)

// diffReadSem 限制后台并发读取单个文件对比的数量，避免全部文件模式同时拉起过多 git 进程。
var diffReadSem = make(chan struct{}, 4)

// changeOptions 是单个会话的更改面板视图选项；首次打开时继承全局默认，后续调整仅影响本会话。
type changeOptions struct {
	split            bool
	allFiles         bool
	flatList         bool
	noWrap           bool
	ignoreWhitespace bool
}

func newChangeOptions(d diffPrefs) changeOptions {
	return changeOptions{
		split:    d.Split,
		allFiles: d.AllFiles,
		flatList: d.FlatList,
		noWrap:   d.NoWrap,
	}
}

// changePanel 是会话的只读差异查看工作台状态。
type changePanel struct {
	cwd         string
	gen         int
	scope       changeScope
	opts        changeOptions
	set         changeSet
	loaded      bool
	loading     bool
	again       bool
	debounce    *time.Timer
	debounceGen uint64

	filterSig *ui.Signal[string]
	filterBox *ui.TextInputElement
	roots     []string
	kids      map[string][]string // 目录键统一以 "/" 结尾，避免与同名已删文件冲突
	labels    map[string]string   // 压缩后的目录显示标签（如 "internal/gui"）
	files     map[string]fileChange
	seen      map[string]bool
	openDirs  *ui.Set[string]
	chosenSig *ui.Signal[string]

	selected      string
	view          *changeView
	views         map[string]*changeView
	scrollY       map[string]float64 // 淘汰缓存后保留轻量滚动位置
	collapsed     map[string]bool    // 全部文件连续视图下被手动折叠的文件
	useClock      uint64
	paths         []string // 当前过滤条件下的有序文件列表
	reveal        bool
	scrollTo      string // 全部文件视图下待滚动定位的文件路径
	focus         ui.Element
	treeScroll    *ui.ScrollState
	flatScroll    *ui.ScrollState
	allScroll     *ui.ScrollState
	treeHiddenSig *ui.Signal[bool]
	treeWidthSig  *ui.Signal[float32]
	rev           *ui.Signal[int]
}

func newChangePanel(opts changeOptions) *changePanel {
	return &changePanel{
		opts:          opts,
		filterSig:     ui.NewSignal(""),
		openDirs:      ui.NewSet[string](),
		chosenSig:     ui.NewSignal(""),
		collapsed:     map[string]bool{},
		treeScroll:    ui.NewScrollState(),
		flatScroll:    ui.NewScrollState(),
		allScroll:     ui.NewScrollState(),
		treeHiddenSig: ui.NewSignal(false),
		treeWidthSig:  ui.NewSignal[float32](treeDefault),
		rev:           ui.NewSignal(0),
	}
}

func (cp *changePanel) bump() { bump(cp.rev) }

type changeView struct {
	path             string
	seq              int
	used             uint64
	loading          bool
	loaded           bool
	fingerprint      string
	ignoreWS         bool
	forceLoad        bool
	kind             diffContentKind
	title            string
	detail           string
	canForce         bool
	wsNoDiff         bool
	oldImg           *changeImage
	newImg           *changeImage
	diff             *editor.DiffState
	isPatch          bool
	oldLines         []int
	newLines         []int
	firstHunkPending bool
	pendingScrollY   float64
	hasPendingScroll bool
	rev              *ui.Signal[int]
	hunkRev          *ui.Signal[int]
}

func (v *changeView) bump()     { bump(v.rev) }
func (v *changeView) bumpHunk() { bump(v.hunkRev) }

func isDirNode(item string) bool { return strings.HasSuffix(item, "/") }

func dirNodeKey(dir string) string { return dir + "/" }

func canOpenChangeFile(chg fileChange) bool {
	return chg.worktreeExists && chg.kind != changeDeleted &&
		chg.newMode != "160000" && chg.newMode != "120000"
}

func (a *App) toggleChanges() { a.togglePanel(changesPanel) }

func (a *App) openChangesPanel(ch *chat) {
	if ch.changes == nil {
		ch.changes = newChangePanel(newChangeOptions(a.prefs.Diff))
	}
	cp := ch.changes
	if cp.views == nil || cp.cwd != ch.cwd {
		cp.reset(ch.cwd)
	}
	ch.bump()
	a.refreshChanges(ch)
}

func (cp *changePanel) stopDebounce() {
	cp.debounceGen++
	if cp.debounce != nil {
		cp.debounce.Stop()
		cp.debounce = nil
	}
}

func (cp *changePanel) reset(cwd string) {
	cp.stopDebounce()
	cp.cwd = cwd
	cp.gen++
	cp.scope = changeScope{kind: scopeUncommitted}
	cp.set, cp.loaded, cp.loading, cp.again = changeSet{}, false, false, false
	setSig(cp.filterSig, "")
	cp.roots, cp.kids, cp.labels = nil, nil, map[string]string{}
	cp.files, cp.seen = nil, map[string]bool{}
	cp.openDirs.Clear()
	cp.chosenSig.Set("")
	cp.selected, cp.view, cp.paths = "", nil, nil
	cp.views = map[string]*changeView{}
	cp.scrollY = map[string]float64{}
	cp.collapsed = map[string]bool{}
	cp.treeScroll = ui.NewScrollState()
	cp.flatScroll = ui.NewScrollState()
	cp.allScroll = ui.NewScrollState()
	cp.reveal, cp.scrollTo = false, ""
	cp.bump()
}

// scheduleRefreshChanges 以防抖方式合并来自文件监视与 Git 索引的连续刷新事件。
func (a *App) scheduleRefreshChanges(ch *chat) {
	if !a.chatActive(ch) || ch.changes == nil {
		return
	}
	cp := ch.changes
	cp.stopDebounce()
	gen, dgen := cp.gen, cp.debounceGen
	cp.debounce = time.AfterFunc(changeDebounce, func() {
		a.post(func() {
			if cp.gen != gen || cp.debounceGen != dgen ||
				!a.chatActive(ch) || ch.changes != cp {
				return
			}
			cp.debounce = nil
			if ch.panelOpen(changesPanel) {
				a.refreshChanges(ch)
			}
		})
	})
}

func (a *App) setChangeScope(ch *chat, scope changeScope) {
	cp := ch.changes
	if cp == nil || cp.scope == scope {
		return
	}
	cp.stopDebounce()
	cp.gen++
	cp.scope = scope
	cp.loading, cp.again, cp.loaded = false, false, false
	// 保留范围菜单所需的仓库级摘要，清空旧范围文件列表，避免切范围期间闪现过期内容。
	cp.set = changeSet{
		multiRepo:   cp.set.multiRepo,
		hasStaged:   cp.set.hasStaged,
		hasUnstaged: cp.set.hasUnstaged,
		defaultBase: cp.set.defaultBase,
		commits:     cp.set.commits,
	}
	cp.roots, cp.kids, cp.labels = nil, nil, map[string]string{}
	cp.files, cp.paths, cp.selected = nil, nil, ""
	cp.chosenSig.Set("")
	cp.views = map[string]*changeView{}
	cp.scrollY = map[string]float64{}
	cp.collapsed = map[string]bool{}
	cp.treeScroll = ui.NewScrollState()
	cp.flatScroll = ui.NewScrollState()
	cp.allScroll = ui.NewScrollState()
	cp.view, cp.scrollTo = nil, ""
	cp.bump()
	a.refreshChanges(ch)
}

func (a *App) refreshChanges(ch *chat) {
	if !a.chatActive(ch) || ch.changes == nil {
		return
	}
	cp := ch.changes
	cp.stopDebounce()
	a.refreshBranch(ch, false)
	if cp.loading {
		cp.again = true
		return
	}
	cp.loading = true
	cp.bump()
	cwd, gen, scope := cp.cwd, cp.gen, cp.scope
	go func() {
		set := loadChanges(cwd, scope)
		a.post(func() {
			if cp.gen != gen || !a.chatActive(ch) || ch.changes != cp {
				return
			}
			cp.loading = false
			// 多子仓库汇总模式不支持切换基准或提交，同步回退为未提交范围。
			if set.multiRepo && cp.scope.kind != scopeUncommitted {
				cp.scope = changeScope{kind: scopeUncommitted}
			}
			// 暂存/未暂存细分在已无暂存改动时自动平滑回到「未提交的更改」。
			if (cp.scope.kind == scopeStaged || cp.scope.kind == scopeUnstaged) &&
				!set.hasStaged && set.err == "" {
				cp.again = false
				cp.scope = changeScope{kind: scopeUncommitted}
				a.refreshChanges(ch)
				return
			}
			cp.set, cp.loaded = set, true
			cp.updateFiles()
			a.loadActiveDiffs(ch)
			cp.bump()
			if cp.again {
				cp.again = false
				a.refreshChanges(ch)
			}
		})
	}()
}

func (a *App) onChangeFilterChanged(ch *chat) {
	cp := ch.changes
	if cp == nil || !cp.loaded {
		return
	}
	if cp.filterSig == nil {
		return
	}
	cp.rebuildVisible()
	a.loadActiveDiffs(ch)
	cp.bump()
}

func (a *App) loadActiveDiffs(ch *chat) {
	cp := ch.changes
	if cp == nil {
		return
	}
	if cp.opts.allFiles {
		a.loadAllExpandedDiffs(ch)
		return
	}
	a.loadDiffFor(ch, cp.selected, false)
}

func (a *App) loadAllExpandedDiffs(ch *chat) {
	cp := ch.changes
	for _, rel := range cp.paths {
		if cp.isExpanded(rel) {
			a.loadDiffFor(ch, rel, false)
		}
	}
	if cp.selected != "" && cp.isExpanded(cp.selected) {
		cp.view = cp.views[cp.selected]
	} else {
		cp.view = nil
	}
}

func (cp *changePanel) isExpanded(rel string) bool {
	return !cp.collapsed[rel]
}

func (cp *changePanel) hasExpanded() bool {
	return slices.ContainsFunc(cp.paths, cp.isExpanded)
}

func (cp *changePanel) hasCollapsed() bool {
	return slices.ContainsFunc(cp.paths, func(rel string) bool { return cp.collapsed[rel] })
}

func (a *App) toggleChangeSection(ch *chat, rel string) {
	cp := ch.changes
	if cp.isExpanded(rel) {
		cp.collapsed[rel] = true
		if cp.view != nil && cp.view.path == rel {
			cp.view = nil
		}
	} else {
		delete(cp.collapsed, rel)
		cp.selected = rel
		cp.choose(rel)
		a.loadDiffFor(ch, rel, false)
	}
	cp.bump()
}

func (a *App) setAllChangesExpanded(ch *chat, expanded bool) {
	cp := ch.changes
	if cp == nil {
		return
	}
	if expanded {
		for _, rel := range cp.paths {
			delete(cp.collapsed, rel)
		}
		a.loadAllExpandedDiffs(ch)
	} else {
		for _, rel := range cp.paths {
			cp.collapsed[rel] = true
		}
		if cp.view != nil && cp.collapsed[cp.view.path] {
			cp.view = nil
		}
	}
	cp.bump()
}

func (cp *changePanel) choose(rel string) {
	if cp.chosenSig != nil {
		cp.chosenSig.Set(rel)
	}
}

func (a *App) selectChangeFile(ch *chat, rel string, scrollTo bool) {
	cp := ch.changes
	if _, ok := cp.files[rel]; !ok {
		return
	}
	cp.selected = rel
	cp.choose(rel)
	if cp.opts.allFiles {
		delete(cp.collapsed, rel)
		if scrollTo {
			cp.scrollTo = rel
		}
	}
	a.loadDiffFor(ch, rel, false)
	cp.bump()
}

func (a *App) showChosen(ch *chat) {
	cp := ch.changes
	item := cp.chosenSig.Peek()
	if _, ok := cp.files[item]; ok && item != cp.selected {
		a.selectChangeFile(ch, item, true)
	}
}

func (a *App) stepFile(ch *chat, delta int) {
	cp := ch.changes
	if len(cp.paths) == 0 {
		return
	}
	index := slices.Index(cp.paths, cp.selected) + delta
	if index < 0 || index >= len(cp.paths) {
		return
	}
	cp.selected = cp.paths[index]
	cp.choose(cp.selected)
	cp.revealFile()
	if cp.opts.allFiles {
		delete(cp.collapsed, cp.selected)
		cp.scrollTo = cp.selected
	}
	a.loadDiffFor(ch, cp.selected, false)
	cp.bump()
}

func (a *App) openChangeFile(ch *chat, rel string) {
	cp := ch.changes
	chg, ok := cp.files[rel]
	if !ok || !canOpenChangeFile(chg) {
		return
	}
	a.showFile(ch, rel)
	v := cp.views[rel]
	if v != nil && v.diff != nil && !v.firstHunkPending && !v.diff.Comparing() {
		tb := ch.files.tabs[ch.files.active]
		tb.showPosition(v.findSourcePosition())
	}
}

// activeChangeView 返回当前应响应快捷键（⌘L/⌘F/⌥↑/⌥↓）的对比视图：
// 全部文件模式下优先定位有行选区的展开视图，避免快捷键错作用在已滚离或已折叠的旧视图上。
func (cp *changePanel) activeChangeView() *changeView {
	if !cp.opts.allFiles {
		return cp.view
	}
	for _, rel := range cp.paths {
		if !cp.isExpanded(rel) {
			continue
		}
		if v := cp.views[rel]; v != nil && v.diff != nil {
			if _, hasSel := v.diff.SelectedLines(); hasSel {
				return v
			}
		}
	}
	if cp.view != nil && cp.isExpanded(cp.view.path) {
		return cp.view
	}
	for _, rel := range cp.paths {
		if cp.isExpanded(rel) {
			if v := cp.views[rel]; v != nil && v.diff != nil {
				return v
			}
		}
	}
	return nil
}

func (a *App) quoteDiffToComposer(ch *chat, v *changeView) {
	if v == nil || v.diff == nil || ch.changes == nil {
		return
	}
	cp := ch.changes
	chg, ok := cp.files[v.path]
	if !ok {
		return
	}
	r, ok := v.diff.SelectedLines()
	if !ok {
		a.showToast("请先点击或拖选代码行号，再引用到对话")
		return
	}
	start, end := v.mapLine(r.Side, r.Start)+1, v.mapLine(r.Side, r.End)+1
	if end < start {
		start, end = end, start
	}
	if r.Side == editor.DiffOld {
		target := cmp.Or(chg.origRel, v.path)
		if a.quoteOldLinesToComposer(ch, target, start, end) {
			v.diff.SetSelectedLines(editor.DiffLineRange{}, false)
			v.bump()
		}
		return
	}
	if chg.kind == changeDeleted {
		a.showToast("该文件已删除，请选择旧版一侧的行号引用")
		return
	}
	if cp.scope.kind == scopeCommit {
		short := cp.scope.short
		if short == "" && len(cp.scope.commit) >= 7 {
			short = cp.scope.commit[:7]
		}
		if a.quoteCommitLinesToComposer(ch, v.path, short, start, end) {
			v.diff.SetSelectedLines(editor.DiffLineRange{}, false)
			v.bump()
		}
		return
	}
	if a.quoteLinesToComposer(ch, v.path, start, end) {
		v.diff.SetSelectedLines(editor.DiffLineRange{}, false)
		v.bump()
	}
}

func (a *App) loadDiffFor(ch *chat, rel string, force bool) {
	cp := ch.changes
	chg, ok := cp.files[rel]
	if !ok {
		if rel == cp.selected {
			cp.view = nil
		}
		return
	}
	view := cp.views[rel]
	if view == nil {
		view = &changeView{path: rel, rev: ui.NewSignal(0), hunkRev: ui.NewSignal(0)}
		cp.views[rel] = view
	}
	cp.useClock++
	view.used = cp.useClock
	if rel == cp.selected {
		cp.view = view
	}
	ignoreWS := cp.opts.ignoreWhitespace
	effectiveForce := force || view.forceLoad
	// 文件内容、范围与选项均未变化时跳过重复读取，避免闪烁与无谓 IO。
	if view.loaded && !view.loading && view.fingerprint == chg.fingerprint &&
		view.ignoreWS == ignoreWS && view.forceLoad == effectiveForce {
		return
	}
	cwd, gen := cp.cwd, cp.gen
	view.seq++
	seq := view.seq
	view.loading = true
	view.bump()
	go func() {
		diffReadSem <- struct{}{}
		data := readChange(cwd, chg, ignoreWS, effectiveForce)
		<-diffReadSem
		a.post(func() {
			if cp.gen != gen || view.seq != seq || !a.chatActive(ch) || ch.changes != cp {
				return
			}
			view.loading = false
			view.loaded = true
			view.fingerprint = chg.fingerprint
			view.ignoreWS = ignoreWS
			view.forceLoad = effectiveForce
			savedY, hasSaved := cp.scrollY[rel]
			if hasSaved {
				delete(cp.scrollY, rel)
			}
			view.apply(data, cp.opts, savedY, hasSaved)
			if !cp.opts.allFiles {
				cp.pruneViews()
			}
			// 仅唤醒当前文件对应的 view.rev，避免在「全部文件」模式下每完成一个文件就触发 O(N²) 全量面板重建。
			view.bump()
		})
	}()
}

// pruneViews 在单文件浏览模式下按 LRU 上限裁剪缓存的 DiffState。
func (cp *changePanel) pruneViews() {
	if len(cp.views) <= changeViewCacheLimit {
		return
	}
	type entry struct {
		path string
		used uint64
	}
	var victims []entry
	for p, v := range cp.views {
		if p == cp.selected || v.loading {
			continue
		}
		victims = append(victims, entry{path: p, used: v.used})
	}
	slices.SortFunc(victims, func(x, y entry) int { return cmp.Compare(x.used, y.used) })
	over := len(cp.views) - changeViewCacheLimit
	for i := range min(over, len(victims)) {
		p := victims[i].path
		if v := cp.views[p]; v != nil && v.diff != nil {
			cp.scrollY[p] = v.diff.ScrollY()
		}
		delete(cp.views, p)
	}
}

func (v *changeView) apply(
	data changeData, opts changeOptions, savedScroll float64, hasSaved bool,
) {
	wasPatch := v.isPatch
	v.kind = data.kind
	v.title, v.detail = data.title, data.detail
	v.canForce, v.wsNoDiff = data.canForce, data.wsNoDiff
	v.oldImg, v.newImg = data.oldImg, data.newImg
	v.oldLines, v.newLines = data.oldLines, data.newLines
	v.isPatch = data.patch != nil
	if data.kind != diffViewText {
		v.diff = nil
		v.firstHunkPending = false
		return
	}
	if data.patch != nil {
		d := v.newDiffState(opts)
		d.SetPatch(*data.patch)
		v.diff = d
		v.firstHunkPending = !hasSaved
		if hasSaved {
			v.pendingScrollY, v.hasPendingScroll = savedScroll, true
		}
		return
	}
	if v.diff != nil && !wasPatch {
		if v.diff.Old.String() != data.before {
			v.diff.Old.Reset(data.before)
		}
		if v.diff.New.String() != data.after {
			v.diff.New.Reset(data.after)
		}
		return
	}
	d := v.newDiffState(opts)
	oldBuf, newBuf := editor.NewBuffer(data.before), editor.NewBuffer(data.after)
	lang := editor.LanguageFor(v.path)
	oldBuf.SetLanguage(lang)
	newBuf.SetLanguage(lang)
	d.Old, d.New = oldBuf, newBuf
	v.diff = d
	v.firstHunkPending = !hasSaved
	if hasSaved {
		v.pendingScrollY, v.hasPendingScroll = savedScroll, true
	}
}

func (v *changeView) newDiffState(opts changeOptions) *editor.DiffState {
	return &editor.DiffState{
		Wrap:            !opts.noWrap,
		Font:            codeFont,
		ScrollPastEnd:   !opts.allFiles,
		FitContent:      opts.allFiles,
		LineSelection:   true,
		OnLineSelection: func(editor.DiffLineRange) { v.bump() },
		// 释放 ⌘L 与 ⌘K，让光标在 diff 内时也能由外层快捷键引用选中行或打开启动器。
		Bindings: []editor.Binding{
			{Mods: ui.Cmd, Key: ui.KeyL, Command: editor.NoCommand},
			{Mods: ui.Cmd, Key: ui.KeyK, Command: editor.NoCommand},
		},
	}
}

func (v *changeView) mapLine(side editor.DiffSide, line int) int {
	lines := v.newLines
	if side == editor.DiffOld {
		lines = v.oldLines
	}
	if line >= 0 && line < len(lines) {
		return lines[line]
	}
	return line
}

func (v *changeView) navigateDiff(command editor.Command) {
	d := v.diff
	if d != nil && !v.firstHunkPending && !d.Comparing() && d.Run(command) {
		d.Focus()
		v.bumpHunk()
	}
}

func (v *changeView) findSourcePosition() editor.Pos {
	d := v.diff
	pos := d.CursorPos()
	if len(v.oldLines) > 0 || len(v.newLines) > 0 {
		pos.Line = v.mapLine(d.ActiveSide(), pos.Line)
		return pos
	}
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

func (a *App) applyDiffOptionChange(ch *chat, reload bool) {
	cp := ch.changes
	if cp == nil {
		return
	}
	if reload {
		for _, v := range cp.views {
			v.loaded = false
		}
		a.loadActiveDiffs(ch)
		cp.bump()
		return
	}
	for _, v := range cp.views {
		if v.diff == nil {
			continue
		}
		v.diff.Wrap = !cp.opts.noWrap
		v.diff.FitContent = cp.opts.allFiles
		v.diff.ScrollPastEnd = !cp.opts.allFiles
		v.diff.Refresh()
	}
	if cp.opts.allFiles {
		a.loadAllExpandedDiffs(ch)
		cp.bump()
		return
	}
	cp.pruneViews()
	a.loadDiffFor(ch, cp.selected, false)
	cp.bump()
}

func (cp *changePanel) updateFiles() {
	cp.files = make(map[string]fileChange, len(cp.set.files))
	for _, f := range cp.set.files {
		cp.files[f.path] = f
	}
	maps.DeleteFunc(cp.views, func(rel string, _ *changeView) bool {
		_, ok := cp.files[rel]
		return !ok
	})
	maps.DeleteFunc(cp.scrollY, func(rel string, _ float64) bool {
		_, ok := cp.files[rel]
		return !ok
	})
	maps.DeleteFunc(cp.collapsed, func(rel string, _ bool) bool {
		_, ok := cp.files[rel]
		return !ok
	})
	cp.rebuildVisible()
}

// rebuildVisible 按当前筛选词重建压缩目录树与有序文件列表，并保持合理选中项。
func (cp *changePanel) rebuildVisible() {
	q := strings.ToLower(strings.TrimSpace(peekSig(cp.filterSig)))
	var matched []fileChange
	for _, f := range cp.set.files {
		if q == "" || strings.Contains(strings.ToLower(f.path), q) ||
			(f.origRel != "" && strings.Contains(strings.ToLower(f.origRel), q)) {
			matched = append(matched, f)
		}
	}
	cp.buildCompactTree(matched)
	visible := make(map[string]bool, len(matched))
	for _, f := range matched {
		visible[f.path] = true
	}
	_, present := visible[cp.selected]
	if !present {
		cp.selected = cp.findRemainingIn(visible)
	}
	cp.paths = cp.paths[:0]
	cp.appendFiles(cp.roots)
	if !present {
		if cp.selected == "" && len(cp.paths) > 0 {
			cp.selected = cp.paths[0]
		}
		cp.revealFile()
	}
	cp.choose(cp.selected)
}

// buildCompactTree 构造单支目录压缩树：目录键统一以 "/" 结尾，避免与同名已删文件冲突。
func (cp *changePanel) buildCompactTree(files []fileChange) {
	rawKids, rawTop := buildRawTree(files)
	cp.kids, cp.labels = map[string][]string{}, map[string]string{}
	var compact func(node string) string
	compact = func(node string) string {
		if !isDirNode(node) {
			return node
		}
		cur, label := node, path.Base(strings.TrimSuffix(node, "/"))
		kids := rawKids[cur]
		for len(kids) == 1 && isDirNode(kids[0]) {
			cur = kids[0]
			label += "/" + path.Base(strings.TrimSuffix(cur, "/"))
			kids = rawKids[cur]
		}
		cp.labels[cur] = label
		out := make([]string, 0, len(kids))
		for _, k := range kids {
			out = append(out, compact(k))
		}
		cp.kids[cur] = out
		return cur
	}
	top := make([]string, 0, len(rawTop))
	for _, item := range rawTop {
		top = append(top, compact(item))
	}
	cp.sortTree(top)
}

func buildRawTree(files []fileChange) (rawKids map[string][]string, rawTop []string) {
	rawKids = map[string][]string{}
	linked := map[string]bool{}
	for _, f := range files {
		item := f.path
		for !linked[item] {
			linked[item] = true
			dir := path.Dir(strings.TrimSuffix(item, "/"))
			if dir == "." {
				rawTop = append(rawTop, item)
				break
			}
			dirKey := dirNodeKey(dir)
			rawKids[dirKey] = append(rawKids[dirKey], item)
			item = dirKey
		}
	}
	return rawKids, rawTop
}

func (cp *changePanel) sortTree(top []string) {
	byName := func(x, y string) int {
		if dx, dy := isDirNode(x), isDirNode(y); dx != dy {
			if dx {
				return -1
			}
			return 1
		}
		lx, ly := cp.nodeLabel(x), cp.nodeLabel(y)
		return cmp.Or(cmp.Compare(strings.ToLower(lx), strings.ToLower(ly)), cmp.Compare(x, y))
	}
	slices.SortFunc(top, byName)
	cp.roots = top
	for dir, items := range cp.kids {
		slices.SortFunc(items, byName)
		if !cp.seen[dir] {
			cp.seen[dir] = true
			if cp.openDirs != nil {
				cp.openDirs.Add(dir)
			}
		}
	}
}

func (cp *changePanel) nodeLabel(item string) string {
	if label, ok := cp.labels[item]; ok {
		return label
	}
	return path.Base(strings.TrimSuffix(item, "/"))
}

func (cp *changePanel) findRemainingIn(visible map[string]bool) string {
	index := slices.Index(cp.paths, cp.selected)
	if index >= 0 {
		for _, rel := range cp.paths[index+1:] {
			if visible[rel] {
				return rel
			}
		}
		for i := index - 1; i >= 0; i-- {
			rel := cp.paths[i]
			if visible[rel] {
				return rel
			}
		}
	}
	return ""
}

func (cp *changePanel) appendFiles(items []string) {
	for _, item := range items {
		if isDirNode(item) {
			cp.appendFiles(cp.kids[item])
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
		key := dirNodeKey(dir)
		if cp.kids[key] != nil && cp.openDirs != nil {
			cp.openDirs.Add(key)
		}
	}
	cp.reveal = true
}

func (cp *changePanel) children(item string) []string { return cp.kids[item] }
