package mobile

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	mInspectorChangesTab = 0
	mInspectorFilesTab   = 1

	mFileCacheLimit    = 16
	mDiffCacheLimit    = 20
	mSearchDebounce    = 180 * time.Millisecond
	mSearchResultLimit = 50
	mImageMaxEdge      = 1600
)

// mobileInspector 是单个会话绑定的右侧全宽抽屉状态（同时承载更改与只读文件浏览）。
type mobileInspector struct {
	cwd string

	// 文件树与模糊搜索状态。
	fileGen         int
	kids            map[string][]string
	isDir           map[string]bool
	dirGen          map[string]int
	openDirs        *ui.Set[string]
	opened          map[string]bool
	filesLoading    bool
	filesErr        string
	filesRefreshing *ui.Signal[bool]
	fileFilter      *ui.Signal[string]
	searchResults   []string
	searchLoading   bool
	searchErr       string
	searchDirty     bool // 搜索被取消后重开文件页签需自动重搜
	searchGen       int
	searchTimer     *time.Timer
	searchCancel    context.CancelFunc
	fileCancel      context.CancelFunc
	treeScroll      *ui.ScrollState
	filterScroll    *ui.ScrollState
	treeRev         *ui.Signal[int] // 目录树条目变更专用，避免触发顶栏或搜索区重建
	searchRev       *ui.Signal[int] // 搜索结果专用，避免与详情/顶栏互相干扰

	// 只读文件详情状态、LRU 缓存与统一文件下载状态。
	activeFile string
	fileViews  map[string]*mobileFileView
	fileClock  uint64
	fileWrap   bool
	dl         inspectorDownload

	// 更改列表与差异详情状态。
	changeGen         int
	scope             ws.ChangeScope
	set               ws.ChangeSet
	changesLoaded     bool
	changesLoading    bool
	changesAgain      bool
	changesRefreshing *ui.Signal[bool]
	branches          ws.BranchList
	branchesLoaded    bool
	changeFilter      *ui.Signal[string]
	flatList          bool
	diffWrapSig       *ui.Signal[bool]
	ignoreWSSig       *ui.Signal[bool]
	tree              kit.CompactTree
	filesByPath       map[string]ws.FileChange
	changeOpenDirs    *ui.Set[string]
	changeSeen        map[string]bool
	selectedChange    string
	diffViews         map[string]*mobileDiffView
	diffClock         uint64
	diffCancel        context.CancelFunc
	changeListScroll  *ui.ScrollState
	changeListRev     *ui.Signal[int] // 更改列表专用，避免不相关状态变化整表重建

	rev *ui.Signal[int]
}

func newMobileInspector(cwd string) *mobileInspector {
	return &mobileInspector{
		cwd:               cwd,
		kids:              map[string][]string{},
		isDir:             map[string]bool{},
		dirGen:            map[string]int{},
		openDirs:          ui.NewSet[string](),
		opened:            map[string]bool{},
		filesRefreshing:   ui.NewSignal(false),
		fileFilter:        ui.NewSignal(""),
		treeScroll:        ui.NewScrollState(),
		filterScroll:      ui.NewScrollState(),
		treeRev:           ui.NewSignal(0),
		searchRev:         ui.NewSignal(0),
		fileViews:         map[string]*mobileFileView{},
		fileWrap:          true,
		dl:                inspectorDownload{rev: ui.NewSignal(0)},
		changesRefreshing: ui.NewSignal(false),
		changeFilter:      ui.NewSignal(""),
		diffWrapSig:       ui.NewSignal(true),
		ignoreWSSig:       ui.NewSignal(false),
		filesByPath:       map[string]ws.FileChange{},
		changeOpenDirs:    ui.NewSet[string](),
		changeSeen:        map[string]bool{},
		diffViews:         map[string]*mobileDiffView{},
		changeListScroll:  ui.NewScrollState(),
		changeListRev:     ui.NewSignal(0),
		rev:               ui.NewSignal(0),
	}
}

func (ins *mobileInspector) cancelInFlight() {
	if ins.searchTimer != nil {
		ins.searchTimer.Stop()
		ins.searchTimer = nil
	}
	if ins.searchCancel != nil {
		ins.searchCancel()
		ins.searchCancel = nil
	}
	if ins.searchLoading {
		ins.searchLoading = false
		if strings.TrimSpace(ins.fileFilter.Peek()) != "" {
			ins.searchDirty = true
		}
		bump(ins.searchRev)
	}
	if ins.fileCancel != nil {
		ins.fileCancel()
		ins.fileCancel = nil
	}
	if ins.diffCancel != nil {
		ins.diffCancel()
		ins.diffCancel = nil
	}
	ins.cancelDownload()
}

// resetInFlight 在断连或切服时清理全部被中断的在途加载态，防止重连后抽屉永久卡死在加载中。
func (ins *mobileInspector) resetInFlight() {
	ins.cancelInFlight()
	ins.fileGen++
	ins.changeGen++
	ins.searchGen++
	ins.filesLoading = false
	ins.filesRefreshing.Set(false)
	ins.searchLoading = false
	if strings.TrimSpace(ins.fileFilter.Peek()) != "" {
		ins.searchDirty = true
	}
	ins.changesLoading = false
	ins.changesAgain = false
	ins.changesRefreshing.Set(false)
	for _, fv := range ins.fileViews {
		if fv.loading {
			fv.loading = false
			bump(fv.rev)
		}
	}
	for _, dv := range ins.diffViews {
		if dv.loading {
			dv.loading = false
			bump(dv.rev)
		}
	}
	bump(ins.treeRev)
	bump(ins.searchRev)
	bump(ins.changeListRev)
	bump(ins.rev)
}

func (ins *mobileInspector) resetForCwd(cwd string) {
	ins.cancelInFlight()
	ins.cwd = cwd
	ins.fileGen++
	ins.kids = map[string][]string{}
	ins.isDir = map[string]bool{}
	ins.dirGen = map[string]int{}
	ins.openDirs.Clear()
	ins.opened = map[string]bool{}
	ins.filesLoading = false
	ins.filesErr = ""
	ins.filesRefreshing.Set(false)
	ins.fileFilter.Set("")
	ins.searchResults = nil
	ins.searchLoading = false
	ins.searchErr = ""
	ins.searchDirty = false
	ins.activeFile = ""
	ins.fileViews = map[string]*mobileFileView{}
	ins.changeGen++
	ins.scope = ws.ChangeScope{Kind: ws.ScopeUncommitted}
	ins.set = ws.ChangeSet{}
	ins.changesLoaded, ins.changesLoading, ins.changesAgain = false, false, false
	ins.changesRefreshing.Set(false)
	ins.branches = ws.BranchList{}
	ins.branchesLoaded = false
	ins.changeFilter.Set("")
	ins.tree = kit.CompactTree{}
	ins.filesByPath = map[string]ws.FileChange{}
	ins.changeOpenDirs.Clear()
	ins.changeSeen = map[string]bool{}
	ins.selectedChange = ""
	ins.diffViews = map[string]*mobileDiffView{}
	bump(ins.treeRev)
	bump(ins.searchRev)
	bump(ins.changeListRev)
	bump(ins.rev)
}

func (a *App) ensureInspector(ch *chatSession) *mobileInspector {
	if ch.inspector == nil {
		ch.inspector = newMobileInspector(ch.cwd)
	} else if ch.inspector.cwd != ch.cwd {
		ch.inspector.resetForCwd(ch.cwd)
	}
	return ch.inspector
}

// refreshInspectorThemes 在切换配色方案时同步更新缓存中的只读文件与差异对比主题，
// 避免在视图 ui.Effect 中调用 Refresh() 间接写信号。
func refreshInspectorThemes(ch *chatSession, theme *editor.Theme) {
	if ch == nil || ch.inspector == nil {
		return
	}
	ins := ch.inspector
	for _, fv := range ins.fileViews {
		if fv.ed != nil {
			fv.ed.Theme = theme
			fv.ed.Refresh()
		}
	}
	for _, dv := range ins.diffViews {
		if dv.diff != nil {
			dv.diff.Theme = theme
			dv.diff.Refresh()
		}
	}
}

// probeSessionRepos 异步探测会话工作目录是否包含 Git 仓库，决定右侧工作区抽屉「更改」页签可用状态。
func (a *App) probeSessionRepos(ch *chatSession) {
	cli := a.client
	if cli == nil || ch == nil || ch.cwd == "" {
		return
	}
	cwd, cgen := ch.cwd, a.connGen
	ch.repoProbeGen++
	pgen := ch.repoProbeGen
	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.HasWorkspaceRepos(ctx, ws.HasWorkspaceReposRequest{Cwd: cwd})
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.repoProbeGen != pgen || ch.cwd != cwd || err != nil {
				return
			}
			if ch.hasRepos != resp.HasRepos || !ch.repoProbed {
				ch.hasRepos = resp.HasRepos
				ch.repoProbed = true
				bump(ch.rev)
				a.reconcileInspectorTab(ch)
			}
		})
	}()
}

// resolvedInspectorTab 解析打开工作区抽屉时的目标页签：记住上次页签，非 Git 目录自动回退到文件页签。
func (a *App) resolvedInspectorTab(ch *chatSession) int {
	tab := a.inspectorTab.Peek()
	if tab == mInspectorChangesTab && ch != nil && ch.repoProbed && !ch.hasRepos {
		return mInspectorFilesTab
	}
	return tab
}

// reconcileInspectorTab 在确认当前会话工作目录不含 Git 仓库时，将页签同步迁至「文件」，
// 避免抽屉打开态或手势拉出途中停留在已禁用的「更改」页签。
func (a *App) reconcileInspectorTab(ch *chatSession) {
	if ch == nil || a.current != ch || !ch.repoProbed || ch.hasRepos {
		return
	}
	if a.inspectorTab.Peek() != mInspectorChangesTab {
		return
	}
	a.inspectorTab.Set(mInspectorFilesTab)
	if a.inspectorOpen.Peek() && a.client != nil && ch.cwd != "" {
		a.openInspectorFilesTab(ch, a.ensureInspector(ch), true)
	}
}

func (a *App) openInspectorSignal() {
	if !a.inspectorOpen.Peek() {
		a.inspectorOpeningByCode = true
	}
	a.inspectorOpen.Set(true)
}

// openInspectorDefault 按上次停留页签从会话右侧打开工作区抽屉。
func (a *App) openInspectorDefault(ch *chatSession) {
	a.openInspector(ch, a.resolvedInspectorTab(ch))
}

// openInspectorQuickMenu 长按顶栏「工作区」按钮弹出直达菜单，供一键进入指定检查器页签。
func (a *App) openInspectorQuickMenu(ch *chatSession) {
	if ch == nil || ch.cwd == "" || a.client == nil {
		return
	}
	a.openActionMenu("", "工作区", kit.DirShortName(ch.cwd), []menuAction{
		{
			icon:  kit.DiffIcon,
			label: "更改",
			disabled: func() bool {
				ch.rev.Get()
				return ch.repoProbed && !ch.hasRepos
			},
			onTap: func() { a.openInspector(ch, mInspectorChangesTab) },
		},
		{
			icon:  kit.FolderIcon,
			label: "文件",
			onTap: func() { a.openInspector(ch, mInspectorFilesTab) },
		},
	})
}

// openInspector 从会话右侧打开全宽工作区抽屉并切换到指定页签（0=更改，1=文件）。
func (a *App) openInspector(ch *chatSession, tab int) {
	if ch == nil || ch.cwd == "" || a.client == nil {
		return
	}
	if tab == mInspectorChangesTab && ch.repoProbed && !ch.hasRepos {
		tab = mInspectorFilesTab
	}
	a.drawerOpen.Set(false)
	a.closeOverlaysExceptInspector()
	ins := a.ensureInspector(ch)
	a.inspectorTab.Set(tab)
	a.openInspectorSignal()
	if tab == mInspectorChangesTab {
		a.refreshInspectorChanges(ch, false)
	} else {
		a.openInspectorFilesTab(ch, ins, true)
	}
}

// onInspectorSwipeOpened 在用户通过手势左滑拉出右侧工作区抽屉时同步拉取当前页签数据。
func (a *App) onInspectorSwipeOpened() {
	ch := a.current
	if ch == nil || ch.cwd == "" || a.client == nil {
		// 经 Post 异步回落关闭，确保抽屉内部 Watch 先观测到 true 再收到 false，避免残留 shown 状态。
		a.post(func() {
			if a.inspectorOpen.Peek() &&
				(a.current == nil || a.current.cwd == "" || a.client == nil) {
				a.closeInspector()
			}
		})
		return
	}
	ins := a.ensureInspector(ch)
	tab := a.resolvedInspectorTab(ch)
	if a.inspectorTab.Peek() != tab {
		a.inspectorTab.Set(tab)
	}
	if tab == mInspectorChangesTab {
		a.refreshInspectorChanges(ch, false)
		return
	}
	a.openInspectorFilesTab(ch, ins, true)
}

func (a *App) onInspectorClosed() {
	a.changeScopeOpen.Set(false)
	a.changeOptionsOpen.Set(false)
	a.fileActionsOpen.Set(false)
	a.menuOpen.Set(false)
	a.menuSessionID = ""
	if ch := a.current; ch != nil && ch.inspector != nil {
		ch.inspector.cancelInFlight()
	}
}

func (a *App) closeInspector() {
	a.inspectorOpeningByCode = false
	a.onInspectorClosed()
	a.inspectorOpen.Set(false)
}

func (a *App) switchInspectorTab(ch *chatSession, tab int) {
	if ch == nil {
		return
	}
	ins := a.ensureInspector(ch)
	a.inspectorTab.Set(tab)
	if tab == mInspectorChangesTab {
		a.fileActionsOpen.Set(false)
		ins.cancelDownload()
		if !ins.changesLoaded && !ins.changesLoading {
			a.refreshInspectorChanges(ch, false)
			return
		}
		if ins.selectedChange != "" {
			if dv := ins.diffViews[ins.selectedChange]; dv == nil || (!dv.loaded && !dv.loading) {
				a.loadInspectorDiff(ch, ins.selectedChange, false)
			}
		}
		return
	}
	a.openInspectorFilesTab(ch, ins, true)
}

// openInspectorFileAt 打开右侧抽屉的文件页签并读取指定路径，line > 0 时定位到源码该行。
func (a *App) openInspectorFileAt(ch *chatSession, target string, line int) {
	a.openInspectorLink(ch, kit.LinkTarget{Path: target, Line: line})
}

// openInspectorLink 打开右侧抽屉的文件页签并读取链接目标；
// 指向工作区目录时展开文件树，指向文件时按行列号或 Markdown 标题锚点定位。
func (a *App) openInspectorLink(ch *chatSession, target kit.LinkTarget) {
	if ch == nil || ch.cwd == "" || strings.TrimSpace(target.Path) == "" {
		return
	}
	if a.client == nil {
		a.showToast("未连接到桌面端")
		return
	}
	rel := kit.NormalizeRelativePath(ch.cwd, target.Path)
	a.drawerOpen.Set(false)
	a.closeOverlaysExceptInspector()
	ins := a.ensureInspector(ch)
	a.inspectorTab.Set(mInspectorFilesTab)
	a.openInspectorSignal()
	if rel == "." {
		ins.activeFile = ""
		ins.fileFilter.Set("")
		bump(ins.rev)
		a.openInspectorFilesTab(ch, ins, false)
		return
	}
	if isWorkspaceRelPath(rel) && ins.isDir[rel] {
		a.openInspectorFilesTab(ch, ins, false)
		a.openInspectorDir(ch, ins, rel)
		return
	}
	a.openInspectorFilesTab(ch, ins, false)
	var pos *editor.Pos
	if target.Line > 0 {
		pos = new(editor.Pos{Line: target.Line - 1, Col: max(target.Col-1, 0)})
	}
	a.openInspectorFileTarget(ch, rel, pos, target.Heading)
}

func isWorkspaceRelPath(rel string) bool {
	return rel != "" && rel != "." && rel != ".." &&
		!kit.IsAbsPath(rel) && !strings.HasPrefix(rel, "../")
}

// refreshInspectorOnReconnect 在断连自动重连后刷新仍处于打开状态的右侧工作区抽屉。
func (a *App) refreshInspectorOnReconnect(ch *chatSession) {
	if ch == nil || a.current != ch || ch.cwd == "" || a.client == nil {
		return
	}
	if !a.inspectorOpen.Peek() || ch.inspector == nil {
		return
	}
	ins := ch.inspector
	if a.inspectorTab.Peek() == mInspectorChangesTab {
		a.refreshInspectorChanges(ch, false)
		return
	}
	a.openInspectorFilesTab(ch, ins, true)
}

// refreshInspectorOnTurnEnd 在当前轮结束后，若右侧抽屉处于打开态则按指纹静默刷新。
func (a *App) refreshInspectorOnTurnEnd(ch *chatSession) {
	if ch == nil || a.current != ch || ch.cwd == "" || a.client == nil {
		return
	}
	if !ch.repoProbed {
		a.probeSessionRepos(ch)
	}
	if !a.inspectorOpen.Peek() || ch.inspector == nil {
		return
	}
	ins := ch.inspector
	if a.inspectorTab.Peek() == mInspectorChangesTab {
		a.refreshInspectorChanges(ch, false)
		return
	}
	a.openInspectorFilesTab(ch, ins, true)
}

// pruneLRU 按最后访问时钟淘汰超出 limit 的非活跃、非加载条目，统一供文件与差异缓存复用。
func pruneLRU[T any](
	items map[string]T, limit int, keep func(string, T) bool, used func(T) uint64,
) {
	if len(items) <= limit {
		return
	}
	type entry struct {
		key  string
		used uint64
	}
	var victims []entry
	for k, v := range items {
		if keep(k, v) {
			continue
		}
		victims = append(victims, entry{key: k, used: used(v)})
	}
	slices.SortFunc(victims, func(x, y entry) int { return cmp.Compare(x.used, y.used) })
	over := len(items) - limit
	for i := range min(over, len(victims)) {
		delete(items, victims[i].key)
	}
}

func (a *App) openInspectorFilePathMenu(ch *chatSession, rel string, isDir bool) {
	if ch == nil || rel == "" {
		return
	}
	ins := a.ensureInspector(ch)
	title, subtitle := inspectorPathMenuHeader(ch.cwd, rel)
	actions := make([]menuAction, 0, 6)
	actions = append(actions, menuAction{
		icon:  kit.PlusIcon,
		label: "引用到输入框",
		onTap: func() {
			a.appendRefToComposer(ch, kit.QuotePathRef(ch.cwd, rel))
		},
	})
	if !isDir {
		disconnected := func() bool {
			a.connRev.Get()
			return a.client == nil
		}
		actions = append(actions,
			menuAction{
				icon:     kit.OpenFileIcon,
				label:    "用其他应用打开",
				disabled: disconnected,
				onTap: func() {
					a.exportInspectorListFile(ch, ins, rel, fileExportOpen)
				},
			},
			menuAction{
				icon:     kit.DownloadIcon,
				label:    "保存到本机",
				disabled: disconnected,
				onTap: func() {
					a.exportInspectorListFile(ch, ins, rel, fileExportSave)
				},
			},
		)
	}
	actions = append(actions, a.inspectorPathCopyActions(ch.cwd, rel, isDir)...)
	a.openActionMenu("", title, subtitle, actions)
}

func (a *App) openInspectorChangeMenu(ch *chatSession, node string) {
	if ch == nil || node == "" {
		return
	}
	ins := a.ensureInspector(ch)
	isDir := kit.IsDirNode(node)
	rel := strings.TrimSuffix(node, "/")
	if rel == "" {
		return
	}
	title, subtitle := inspectorPathMenuHeader(ch.cwd, rel)
	actions := make([]menuAction, 0, 5)
	if !isDir {
		chg, ok := ins.filesByPath[rel]
		if !ok {
			return
		}
		actions = append(actions,
			menuAction{
				icon:  kit.OpenFileIcon,
				label: "在文件面板打开",
				disabled: func() bool {
					a.connRev.Get()
					ins.changeListRev.Get()
					return a.client == nil || !ins.filesByPath[rel].CanOpenFile()
				},
				onTap: func() { a.openChangeInFileTab(ch, rel) },
			},
			menuAction{
				icon:  kit.PlusIcon,
				label: "引用到输入框",
				onTap: func() {
					target := rel
					if chg.Kind == ws.ChangeDeleted {
						target = cmp.Or(chg.OrigRel, rel)
					}
					a.appendRefToComposer(ch, kit.QuotePathRef(ch.cwd, target))
				},
			},
		)
	} else {
		actions = append(actions, menuAction{
			icon:  kit.PlusIcon,
			label: "引用到输入框",
			onTap: func() {
				a.appendRefToComposer(ch, kit.QuotePathRef(ch.cwd, rel))
			},
		})
	}
	actions = append(actions, a.inspectorPathCopyActions(ch.cwd, rel, isDir)...)
	a.openActionMenu("", title, subtitle, actions)
}

func inspectorPathMenuHeader(cwd, rel string) (string, string) {
	clean := kit.CleanWorkspaceRel(cwd, rel)
	name := path.Base(clean)
	if dir := path.Dir(clean); dir != "" && dir != "." {
		return name, clean
	}
	return name, ""
}

func (a *App) inspectorPathCopyActions(cwd, rel string, isDir bool) []menuAction {
	clean := kit.CleanWorkspaceRel(cwd, rel)
	name := path.Base(clean)
	nameLabel := "复制文件名"
	if isDir {
		nameLabel = "复制目录名"
	}
	abs := kit.JoinWorkspacePath(cwd, clean)
	return []menuAction{
		{
			icon:  kit.CopyIcon,
			label: "复制相对路径",
			onTap: func() { a.copyText(clean) },
		},
		{
			icon:  kit.CopyIcon,
			label: nameLabel,
			onTap: func() { a.copyText(name) },
		},
		{
			icon:  kit.CopyIcon,
			label: "复制绝对路径",
			onTap: func() { a.copyText(abs) },
		},
	}
}

// ---- 引用回填输入框 ----

func (a *App) appendRefToComposer(ch *chatSession, ref string) {
	if ch == nil || ref == "" || ch.queueEditSaving() {
		return
	}
	cur := ch.inputSig.Peek()
	if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
		cur += " "
	}
	ch.inputSig.Set(cur + ref + " ")
	a.closeInspector()
	if ch.composerEl != nil && ch.composerEl.Valid() {
		ch.composerEl.Focus()
	}
	a.showToast("已引用到输入框")
}

func (a *App) quoteInspectorFile(ch *chatSession, fv *mobileFileView) {
	if ch == nil || fv == nil {
		return
	}
	if !fv.renderSig.Peek() {
		if start, end, ok := fv.selectedLines(); ok && start > 0 {
			a.appendRefToComposer(ch, kit.QuoteLinesRef(ch.cwd, fv.rel, start, end))
			return
		}
	}
	a.appendRefToComposer(ch, kit.QuotePathRef(ch.cwd, fv.rel))
}

func (a *App) quoteInspectorDiff(ch *chatSession, dv *mobileDiffView) {
	if ch == nil || dv == nil {
		return
	}
	ins := a.ensureInspector(ch)
	chg, ok := ins.filesByPath[dv.rel]
	if !ok {
		return
	}
	if dv.diff != nil {
		if r, hasSel := dv.diff.SelectedLines(); hasSel {
			a.quoteInspectorDiffRange(ch, ins, dv, chg, r)
			return
		}
	}
	target := dv.rel
	if chg.Kind == ws.ChangeDeleted {
		target = cmp.Or(chg.OrigRel, dv.rel)
	}
	a.appendRefToComposer(ch, kit.QuotePathRef(ch.cwd, target))
}

func (a *App) quoteInspectorDiffRange(
	ch *chatSession, ins *mobileInspector, dv *mobileDiffView,
	chg ws.FileChange, r editor.DiffLineRange,
) {
	start, end := r.Start+1, r.End+1
	if end < start {
		start, end = end, start
	}
	if r.Side == editor.DiffOld {
		dv.diff.SetSelectedLines(editor.DiffLineRange{}, false)
		bump(dv.rev)
		target := cmp.Or(chg.OrigRel, dv.rel)
		a.appendRefToComposer(ch, kit.QuoteOldLinesRef(ch.cwd, target, start, end))
		return
	}
	if chg.Kind == ws.ChangeDeleted {
		a.showToast("该文件已删除，请选择旧版一侧的行号引用")
		return
	}
	dv.diff.SetSelectedLines(editor.DiffLineRange{}, false)
	bump(dv.rev)
	if ins.scope.Kind == ws.ScopeCommit {
		short := commitShortHash(ins.scope.Short, ins.scope.Commit)
		ref := kit.QuoteCommitLinesRef(ch.cwd, dv.rel, short, start, end)
		a.appendRefToComposer(ch, ref)
		return
	}
	a.appendRefToComposer(ch, kit.QuoteLinesRef(ch.cwd, dv.rel, start, end))
}

func commitShortHash(short, hash string) string {
	if short != "" {
		return short
	}
	if len(hash) >= 7 {
		return hash[:7]
	}
	return hash
}

func quoteFileButtonLabel(fv *mobileFileView) string {
	if !fv.renderSig.Get() {
		if start, end, ok := fv.selectedLines(); ok && start > 0 {
			return kit.QuoteLinesLabel(start, end)
		}
	}
	return "引用"
}

func quoteDiffButtonLabel(dv *mobileDiffView) string {
	if dv.diff != nil {
		if r, ok := dv.diff.SelectedLines(); ok {
			start, end := r.Start+1, r.End+1
			if r.Side == editor.DiffOld {
				return kit.QuoteOldLinesLabel(start, end)
			}
			return kit.QuoteLinesLabel(start, end)
		}
	}
	return "引用"
}
