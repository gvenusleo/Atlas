package mobile

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/imaging"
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

// mobileFileView 保存移动端只读文件面板里单个打开文件的状态与缓存。
type mobileFileView struct {
	rel         string
	seq         int
	used        uint64
	loading     bool
	loaded      bool
	contentVer  uint64 // 内容实质变化时递增，驱动 DynamicOn 精确重建预览
	stat        ws.FileStat
	kind        ws.FileKind
	text        string
	ed          *editor.State
	img         *ui.Bitmap
	imgW, imgH  int
	svg         *ui.SVG
	csv         kit.CSVTable
	note        string
	renderSig   *ui.Signal[bool]
	sortSig     *ui.Signal[ui.SortOrder]
	mermaid     kit.MermaidLayouts
	pendingLine int // 1 起始目标行号，加载完成后自动跳转到源码对应行
	rev         *ui.Signal[int]
}

func newMobileFileView(rel string) *mobileFileView {
	return &mobileFileView{
		rel:       rel,
		renderSig: ui.NewSignal(false),
		sortSig:   ui.NewSignal(ui.SortOrder{}),
		rev:       ui.NewSignal(0),
	}
}

// mobileDiffImage 保存图片对比单侧的解码位图与尺寸。
type mobileDiffImage struct {
	bmp           *ui.Bitmap
	width, height int
	size          int64
}

// mobileDiffView 保存移动端更改面板里单个文件差异的状态与缓存。
type mobileDiffView struct {
	rel              string
	seq              int
	used             uint64
	loading          bool
	loaded           bool
	contentVer       uint64 // 对比内容或提示文案变化时递增，驱动 DynamicOn 刷新
	fingerprint      string
	forceLoad        bool
	kind             ws.DiffContentKind
	title            string
	detail           string
	canForce         bool
	oldImg           *mobileDiffImage
	newImg           *mobileDiffImage
	diff             *editor.DiffState
	firstHunkPending bool
	rev              *ui.Signal[int]
	hunkRev          *ui.Signal[int]
}

func newMobileDiffView(rel string) *mobileDiffView {
	return &mobileDiffView{
		rel:     rel,
		rev:     ui.NewSignal(0),
		hunkRev: ui.NewSignal(0),
	}
}

// mobileInspector 是单个会话绑定的右侧全宽抽屉状态（同时承载更改与只读文件浏览）。
type mobileInspector struct {
	cwd string

	// 文件树与模糊搜索状态。
	fileGen         int
	kids            map[string][]string
	isDir           map[string]bool
	openDirs        *ui.Set[string]
	opened          map[string]bool
	filesLoading    bool
	filesRefreshing *ui.Signal[bool]
	fileFilter      *ui.Signal[string]
	searchResults   []string
	searchLoading   bool
	searchGen       int
	searchTimer     *time.Timer
	searchCancel    context.CancelFunc
	fileCancel      context.CancelFunc
	treeScroll      *ui.ScrollState
	filterScroll    *ui.ScrollState
	treeRev         *ui.Signal[int] // 目录树条目变更专用，避免触发顶栏或搜索区重建

	// 只读文件详情状态与 LRU 缓存。
	activeFile string
	fileViews  map[string]*mobileFileView
	fileClock  uint64
	fileWrap   bool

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
	diffWrap          bool
	ignoreWS          bool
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

	rev *ui.Signal[int]
}

func newMobileInspector(cwd string) *mobileInspector {
	return &mobileInspector{
		cwd:               cwd,
		kids:              map[string][]string{},
		isDir:             map[string]bool{},
		openDirs:          ui.NewSet[string](),
		opened:            map[string]bool{},
		filesRefreshing:   ui.NewSignal(false),
		fileFilter:        ui.NewSignal(""),
		treeScroll:        ui.NewScrollState(),
		filterScroll:      ui.NewScrollState(),
		treeRev:           ui.NewSignal(0),
		fileViews:         map[string]*mobileFileView{},
		fileWrap:          true,
		changesRefreshing: ui.NewSignal(false),
		changeFilter:      ui.NewSignal(""),
		diffWrap:          true,
		diffWrapSig:       ui.NewSignal(true),
		ignoreWSSig:       ui.NewSignal(false),
		filesByPath:       map[string]ws.FileChange{},
		changeOpenDirs:    ui.NewSet[string](),
		changeSeen:        map[string]bool{},
		diffViews:         map[string]*mobileDiffView{},
		changeListScroll:  ui.NewScrollState(),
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
	if ins.fileCancel != nil {
		ins.fileCancel()
		ins.fileCancel = nil
	}
	if ins.diffCancel != nil {
		ins.diffCancel()
		ins.diffCancel = nil
	}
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
	bump(ins.rev)
}

func (ins *mobileInspector) resetForCwd(cwd string) {
	ins.cancelInFlight()
	ins.cwd = cwd
	ins.fileGen++
	ins.kids = map[string][]string{}
	ins.isDir = map[string]bool{}
	ins.openDirs.Clear()
	ins.opened = map[string]bool{}
	ins.filesLoading = false
	ins.filesRefreshing.Set(false)
	ins.fileFilter.Set("")
	ins.searchResults = nil
	ins.searchLoading = false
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

// probeSessionRepos 异步探测会话工作目录是否包含 Git 仓库，决定顶栏「更改」入口可用状态。
func (a *App) probeSessionRepos(ch *chatSession) {
	cli := a.client
	if cli == nil || ch == nil || ch.cwd == "" {
		return
	}
	cwd, cgen := ch.cwd, a.connGen
	ch.repoProbeGen++
	pgen := ch.repoProbeGen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		resp, err := cli.HasWorkspaceRepos(ctx, ws.WorkspaceHasReposRequest{Cwd: cwd})
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.repoProbeGen != pgen || ch.cwd != cwd || err != nil {
				return
			}
			if ch.hasRepos != resp.HasRepos || !ch.repoProbed {
				ch.hasRepos = resp.HasRepos
				ch.repoProbed = true
				bump(ch.rev)
			}
		})
	}()
}

// openInspector 从会话右侧打开全宽工作区抽屉并切换到指定页签（0=更改，1=文件）。
func (a *App) openInspector(ch *chatSession, tab int) {
	if ch == nil || ch.cwd == "" || a.client == nil {
		return
	}
	a.drawerOpen.Set(false)
	a.closeAllPickers()
	ins := a.ensureInspector(ch)
	a.inspectorTab.Set(tab)
	a.inspectorOpen.Set(true)
	if tab == mInspectorChangesTab {
		a.refreshInspectorChanges(ch)
	} else {
		a.openInspectorFilesTab(ch, ins)
	}
}

func (a *App) closeInspector() {
	a.changeScopeOpen.Set(false)
	a.changeOptionsOpen.Set(false)
	a.inspectorOpen.Set(false)
	if ch := a.current; ch != nil && ch.inspector != nil {
		ch.inspector.cancelInFlight()
	}
}

func (a *App) switchInspectorTab(ch *chatSession, tab int) {
	if ch == nil {
		return
	}
	ins := a.ensureInspector(ch)
	a.inspectorTab.Set(tab)
	if tab == mInspectorChangesTab {
		if !ins.changesLoaded && !ins.changesLoading {
			a.refreshInspectorChanges(ch)
		}
		return
	}
	a.openInspectorFilesTab(ch, ins)
}

// openInspectorFileAt 打开右侧抽屉的文件页签并读取指定路径，line > 0 时定位到源码该行。
func (a *App) openInspectorFileAt(ch *chatSession, target string, line int) {
	if ch == nil || ch.cwd == "" || a.client == nil || strings.TrimSpace(target) == "" {
		return
	}
	rel := kit.NormalizeRelativePath(ch.cwd, target)
	a.drawerOpen.Set(false)
	a.closeAllPickers()
	ins := a.ensureInspector(ch)
	a.inspectorTab.Set(mInspectorFilesTab)
	a.inspectorOpen.Set(true)
	a.openInspectorFilesTab(ch, ins)
	a.openInspectorFile(ch, rel, line)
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
		a.refreshInspectorChanges(ch)
		return
	}
	a.readInspectorDir(ch, "")
	if ins.activeFile != "" {
		a.openInspectorFile(ch, ins.activeFile, 0)
	}
}

// ---- 文件页签操作 ----

func (a *App) openInspectorFilesTab(ch *chatSession, ins *mobileInspector) {
	a.readInspectorDir(ch, "")
	for _, dir := range ins.openDirs.PeekKeys() {
		if ins.isDir[dir] {
			a.readInspectorDir(ch, dir)
		}
	}
	if ins.activeFile != "" {
		a.openInspectorFile(ch, ins.activeFile, 0)
	}
}

func (a *App) refreshInspectorFiles(ch *chatSession) {
	ins := a.ensureInspector(ch)
	ins.filesRefreshing.Set(true)
	a.readInspectorDir(ch, "")
	for _, dir := range ins.openDirs.PeekKeys() {
		if ins.isDir[dir] {
			a.readInspectorDir(ch, dir)
		}
	}
}

func (a *App) readInspectorDir(ch *chatSession, rel string) {
	cli := a.client
	if cli == nil || ch == nil || ch.cwd == "" {
		return
	}
	ins := a.ensureInspector(ch)
	cwd, gen, cgen := ins.cwd, ins.fileGen, a.connGen
	if rel == "" && len(ins.kids[""]) == 0 {
		ins.filesLoading = true
		bump(ins.treeRev)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		resp, err := cli.ReadWorkspaceTree(ctx, ws.WorkspaceTreeRequest{Cwd: cwd, Rel: rel})
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.inspector != ins || ins.fileGen != gen {
				return
			}
			if rel == "" {
				ins.filesLoading = false
				ins.filesRefreshing.Set(false)
			}
			if err != nil {
				if rel == "" && len(ins.kids[""]) == 0 {
					a.showToast("读取目录失败：" + err.Error())
				}
				bump(ins.treeRev)
				return
			}
			kids := make([]string, len(resp.Entries))
			for i, e := range resp.Entries {
				p := path.Join(rel, e.Name)
				kids[i] = p
				ins.isDir[p] = e.IsDir
			}
			ins.kids[rel] = kids
			bump(ins.treeRev)
		})
	}()
}

func (a *App) toggleInspectorDir(ch *chatSession, dir string) {
	ins := a.ensureInspector(ch)
	if ins.openDirs.PeekHas(dir) {
		ins.openDirs.Delete(dir)
		return
	}
	ins.openDirs.Add(dir)
	if !ins.opened[dir] {
		ins.opened[dir] = true
		a.readInspectorDir(ch, dir)
	}
}

func (a *App) scheduleInspectorFileSearch(ch *chatSession, query string) {
	ins := a.ensureInspector(ch)
	if ins.searchTimer != nil {
		ins.searchTimer.Stop()
		ins.searchTimer = nil
	}
	if ins.searchCancel != nil {
		ins.searchCancel()
		ins.searchCancel = nil
	}
	q := strings.TrimSpace(query)
	if q == "" {
		ins.searchResults = nil
		ins.searchLoading = false
		bump(ins.rev)
		return
	}
	ins.searchGen++
	sgen, fgen, cgen := ins.searchGen, ins.fileGen, a.connGen
	ins.searchLoading = true
	bump(ins.rev)
	ins.searchTimer = time.AfterFunc(mSearchDebounce, func() {
		a.post(func() {
			if a.connGen != cgen || ch.inspector != ins ||
				ins.fileGen != fgen || ins.searchGen != sgen {
				return
			}
			ins.searchTimer = nil
			a.runInspectorFileSearch(ch, ins, q, sgen, fgen, cgen)
		})
	})
}

func (a *App) runInspectorFileSearch(
	ch *chatSession, ins *mobileInspector, q string, sgen, fgen, cgen int,
) {
	cli := a.client
	if cli == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	ins.searchCancel = cancel
	cwd := ins.cwd
	go func() {
		resp, err := cli.SearchWorkspacePaths(ctx, ws.WorkspaceSearchRequest{
			Cwd:       cwd,
			Query:     q,
			Limit:     mSearchResultLimit,
			FilesOnly: true,
		})
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.inspector != ins ||
				ins.fileGen != fgen || ins.searchGen != sgen {
				return
			}
			ins.searchLoading = false
			if err == nil {
				ins.searchResults = resp.Paths
			}
			bump(ins.rev)
		})
	}()
}

func (a *App) openInspectorFile(ch *chatSession, rel string, line int) {
	cli := a.client
	if cli == nil || ch == nil || rel == "" {
		return
	}
	ins := a.ensureInspector(ch)
	if ins.fileCancel != nil {
		ins.fileCancel()
		ins.fileCancel = nil
	}
	fv := ins.fileViews[rel]
	if fv == nil {
		fv = newMobileFileView(rel)
		ins.fileViews[rel] = fv
	}
	ins.fileClock++
	fv.used = ins.fileClock
	ins.activeFile = rel
	if line > 0 {
		fv.pendingLine = line
		if fv.loaded && fv.ed != nil {
			fv.applyPendingLine()
		}
	}
	fv.seq++
	if !fv.loaded {
		fv.loading = true
	}
	bump(fv.rev)
	bump(ins.rev)
	a.fetchInspectorFile(cli, ch, ins, fv, fv.seq, ins.fileGen, a.connGen)
}

func (a *App) fetchInspectorFile(
	cli *ws.Client, ch *chatSession, ins *mobileInspector,
	fv *mobileFileView, seq, fgen, cgen int,
) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	ins.fileCancel = cancel
	cwd, rel, known := ins.cwd, fv.rel, fv.stat
	go func() {
		res, err := cli.ReadWorkspaceFile(ctx, ws.WorkspaceReadRequest{
			Cwd:     cwd,
			Rel:     rel,
			MaxEdge: mImageMaxEdge,
			Known:   known,
		})
		cancel()
		var decodedImg *ui.Bitmap
		if err == nil && !res.Unchanged && res.Kind == ws.FileImage && res.ImageData != "" {
			if raw, dErr := base64.StdEncoding.DecodeString(res.ImageData); dErr == nil {
				if img, iErr := imaging.Decode(raw, mImageMaxEdge); iErr == nil {
					decodedImg = ui.NewBitmap(img)
				}
			}
		}
		a.post(func() {
			if a.connGen != cgen || ch.inspector != ins ||
				ins.fileGen != fgen || fv.seq != seq {
				return
			}
			a.finishInspectorFile(ins, fv, res, decodedImg, err)
		})
	}()
}

func (a *App) finishInspectorFile(
	ins *mobileInspector, fv *mobileFileView,
	res ws.FileContent, img *ui.Bitmap, err error,
) {
	fv.loading = false
	if err != nil {
		// 主动切换或关闭抽屉导致的取消不应落成错误页，保留未加载态以便下次重读。
		if !errors.Is(err, context.Canceled) && !fv.loaded {
			fv.kind = ws.FileNote
			fv.note = "读取文件失败：" + err.Error()
			fv.contentVer++
		}
		bump(fv.rev)
		return
	}
	if res.Unchanged && fv.loaded {
		fv.applyPendingLine()
		bump(fv.rev)
		return
	}
	fv.applyContent(a, ins.fileWrap, res, img)
	ins.pruneFileViews()
	bump(fv.rev)
	bump(ins.rev)
}

func (fv *mobileFileView) applyContent(
	a *App, wrap bool, res ws.FileContent, img *ui.Bitmap,
) {
	fv.loaded = true
	fv.contentVer++
	fv.stat = res.Stat
	fv.kind = res.Kind
	fv.note = res.Note
	fv.img, fv.svg, fv.ed, fv.text = nil, nil, nil, ""
	fv.csv = kit.CSVTable{}
	fv.mermaid = kit.MermaidLayouts{}
	switch res.Kind {
	case ws.FileImage:
		if img == nil {
			fv.kind = ws.FileNote
			fv.note = "无法解码图片"
			return
		}
		fv.img = img
		fv.imgW, fv.imgH = res.Width, res.Height
	case ws.FileText:
		fv.text = res.Text
		buf := editor.NewBuffer(res.Text)
		buf.SetLanguage(editor.LanguageFor(fv.rel))
		fv.ed = &editor.State{
			Buffer:        buf,
			ReadOnly:      true,
			SoftWrap:      wrap || ws.IsMarkdown(fv.rel),
			GutterDigits:  2,
			NoFolding:     true,
			NoInputMethod: true,
			Font:          editor.Font{Family: mCodeFontFamily, Size: mCodeSize},
			Theme:         kit.CodeTheme(a.peekScheme()),
			Label:         path.Base(fv.rel),
		}
		if ws.IsSVG(fv.rel) {
			if parsed, err := ui.ParseSVG([]byte(res.Text)); err == nil {
				fv.svg = parsed
			}
		}
		if ws.IsCSV(fv.rel) {
			fv.csv = kit.ParseCSV(res.Text, kit.CSVComma(fv.rel))
		}
		canRender := ws.IsMarkdown(fv.rel) || ws.IsCSV(fv.rel) ||
			(ws.IsSVG(fv.rel) && fv.svg != nil)
		fv.renderSig.Set(canRender && fv.pendingLine <= 0)
		fv.applyPendingLine()
	}
}

func (fv *mobileFileView) applyPendingLine() {
	if fv.pendingLine <= 0 || fv.ed == nil {
		return
	}
	line := max(fv.pendingLine-1, 0)
	fv.pendingLine = 0
	fv.renderSig.Set(false)
	fv.ed.GoTo(editor.Pos{Line: line})
}

func (fv *mobileFileView) selectedLines() (start, end int, hasSel bool) {
	if fv.ed == nil || fv.ed.Buffer == nil {
		return 0, 0, false
	}
	sel := fv.ed.Selection()
	if sel.Empty() {
		return 0, 0, false
	}
	from := fv.ed.Buffer.Pos(sel.Start())
	to := fv.ed.Buffer.Pos(sel.End())
	endLine := to.Line
	if to.Line > from.Line && to.Col == 0 {
		endLine--
	}
	return from.Line + 1, endLine + 1, true
}

func (ins *mobileInspector) pruneFileViews() {
	if len(ins.fileViews) <= mFileCacheLimit {
		return
	}
	type entry struct {
		rel  string
		used uint64
	}
	var victims []entry
	for p, fv := range ins.fileViews {
		if p == ins.activeFile || fv.loading {
			continue
		}
		victims = append(victims, entry{rel: p, used: fv.used})
	}
	slices.SortFunc(victims, func(x, y entry) int { return cmp.Compare(x.used, y.used) })
	over := len(ins.fileViews) - mFileCacheLimit
	for i := range min(over, len(victims)) {
		delete(ins.fileViews, victims[i].rel)
	}
}

// ---- 更改页签操作 ----

func (a *App) refreshInspectorChanges(ch *chatSession) {
	cli := a.client
	if cli == nil || ch == nil || ch.cwd == "" {
		return
	}
	ins := a.ensureInspector(ch)
	if ins.changesLoading {
		ins.changesAgain = true
		return
	}
	ins.changesLoading = true
	bump(ins.rev)
	cwd, gen, cgen, scope := ins.cwd, ins.changeGen, a.connGen, ins.scope
	needBranches := !ins.branchesLoaded

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		set, err := cli.LoadWorkspaceChanges(ctx, ws.WorkspaceChangesRequest{
			Cwd: cwd, Scope: scope,
		})
		var branches ws.BranchList
		var branchErr error
		if needBranches && err == nil && !set.MultiRepo {
			branches, branchErr = cli.ListWorkspaceBranches(ctx, ws.WorkspaceBranchesRequest{
				Cwd: cwd,
			})
		}
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.inspector != ins || ins.changeGen != gen {
				return
			}
			a.finishInspectorChanges(ch, ins, set, err, needBranches, branches, branchErr)
		})
	}()
}

func (a *App) finishInspectorChanges(
	ch *chatSession, ins *mobileInspector, set ws.ChangeSet, err error,
	needBranches bool, branches ws.BranchList, branchErr error,
) {
	ins.changesLoading = false
	ins.changesRefreshing.Set(false)
	if err != nil {
		if !ins.changesLoaded {
			ins.set = ws.ChangeSet{Err: err.Error()}
			ins.changesLoaded = true
		} else {
			a.showToast("刷新更改失败：" + err.Error())
		}
		bump(ins.rev)
		return
	}
	if set.MultiRepo && ins.scope.Kind != ws.ScopeUncommitted {
		ins.scope = ws.ChangeScope{Kind: ws.ScopeUncommitted}
	}
	if (ins.scope.Kind == ws.ScopeStaged || ins.scope.Kind == ws.ScopeUnstaged) &&
		!set.HasStaged && set.Err == "" {
		ins.changesAgain = false
		ins.scope = ws.ChangeScope{Kind: ws.ScopeUncommitted}
		a.refreshInspectorChanges(ch)
		return
	}
	if needBranches && branchErr == nil && len(branches.Options) > 0 {
		ins.branches = branches
		ins.branchesLoaded = true
	}
	ch.hasRepos = set.Err != "工作目录下没有 git 仓库"
	ch.repoProbed = true
	ins.set = set
	ins.changesLoaded = true
	ins.updateChanges()
	if ins.selectedChange != "" {
		if _, ok := ins.filesByPath[ins.selectedChange]; ok {
			a.loadInspectorDiff(ch, ins.selectedChange, false)
		} else {
			ins.selectedChange = ""
		}
	}
	bump(ch.rev)
	bump(ins.rev)
	if ins.changesAgain {
		ins.changesAgain = false
		a.refreshInspectorChanges(ch)
	}
}

func (a *App) setInspectorChangeScope(ch *chatSession, scope ws.ChangeScope) {
	ins := a.ensureInspector(ch)
	if ins.scope == scope {
		return
	}
	if ins.diffCancel != nil {
		ins.diffCancel()
		ins.diffCancel = nil
	}
	ins.changeGen++
	ins.scope = scope
	ins.changesLoading, ins.changesAgain, ins.changesLoaded = false, false, false
	ins.set = ws.ChangeSet{
		MultiRepo:   ins.set.MultiRepo,
		HasStaged:   ins.set.HasStaged,
		HasUnstaged: ins.set.HasUnstaged,
		DefaultBase: ins.set.DefaultBase,
		Commits:     ins.set.Commits,
	}
	ins.selectedChange = ""
	ins.diffViews = map[string]*mobileDiffView{}
	ins.tree = kit.CompactTree{}
	ins.filesByPath = map[string]ws.FileChange{}
	bump(ins.rev)
	a.refreshInspectorChanges(ch)
}

func (ins *mobileInspector) updateChanges() {
	ins.filesByPath = make(map[string]ws.FileChange, len(ins.set.Files))
	for _, f := range ins.set.Files {
		ins.filesByPath[f.Path] = f
	}
	maps.DeleteFunc(ins.diffViews, func(rel string, _ *mobileDiffView) bool {
		_, ok := ins.filesByPath[rel]
		return !ok
	})
	ins.rebuildVisibleChanges()
}

func (ins *mobileInspector) rebuildVisibleChanges() {
	q := strings.ToLower(strings.TrimSpace(ins.changeFilter.Peek()))
	var paths []string
	for _, f := range ins.set.Files {
		if q == "" || strings.Contains(strings.ToLower(f.Path), q) ||
			(f.OrigRel != "" && strings.Contains(strings.ToLower(f.OrigRel), q)) {
			paths = append(paths, f.Path)
		}
	}
	ins.tree = kit.BuildCompactTree(paths)
	for dir := range ins.tree.Kids {
		if !ins.changeSeen[dir] {
			ins.changeSeen[dir] = true
			ins.changeOpenDirs.Add(dir)
		}
	}
}

func (a *App) openInspectorChange(ch *chatSession, rel string) {
	ins := a.ensureInspector(ch)
	if _, ok := ins.filesByPath[rel]; !ok {
		return
	}
	ins.selectedChange = rel
	bump(ins.rev)
	a.loadInspectorDiff(ch, rel, false)
}

func (a *App) stepInspectorChange(ch *chatSession, delta int) {
	ins := a.ensureInspector(ch)
	paths := ins.tree.Order
	if len(paths) == 0 {
		return
	}
	idx := slices.Index(paths, ins.selectedChange) + delta
	if idx < 0 || idx >= len(paths) {
		return
	}
	a.openInspectorChange(ch, paths[idx])
}

func (a *App) loadInspectorDiff(ch *chatSession, rel string, force bool) {
	cli := a.client
	if cli == nil || ch == nil {
		return
	}
	ins := a.ensureInspector(ch)
	chg, ok := ins.filesByPath[rel]
	if !ok {
		return
	}
	if ins.diffCancel != nil {
		ins.diffCancel()
		ins.diffCancel = nil
	}
	dv := ins.diffViews[rel]
	if dv == nil {
		dv = newMobileDiffView(rel)
		ins.diffViews[rel] = dv
	}
	ins.diffClock++
	dv.used = ins.diffClock
	effectiveForce := force || dv.forceLoad
	if dv.loaded && !dv.loading && dv.fingerprint == chg.Fingerprint &&
		dv.forceLoad == effectiveForce {
		bump(dv.rev)
		return
	}
	dv.seq++
	knownFP := ""
	if dv.loaded && !effectiveForce {
		knownFP = dv.fingerprint
	}
	if !dv.loaded {
		dv.loading = true
	}
	bump(dv.rev)
	a.fetchInspectorDiff(
		cli, ch, ins, dv, chg, effectiveForce, knownFP, dv.seq, ins.changeGen, a.connGen,
	)
}

func (a *App) fetchInspectorDiff(
	cli *ws.Client, ch *chatSession, ins *mobileInspector, dv *mobileDiffView,
	chg ws.FileChange, force bool, knownFP string, seq, gen, cgen int,
) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	ins.diffCancel = cancel
	cwd := ins.cwd
	go func() {
		raw, err := cli.ReadWorkspaceDiff(ctx, ws.WorkspaceDiffRequest{
			Cwd:              cwd,
			Change:           chg,
			Force:            force,
			MaxEdge:          mImageMaxEdge,
			KnownFingerprint: knownFP,
		})
		cancel()
		var oldImg, newImg *mobileDiffImage
		if err == nil && !raw.Unchanged && raw.Kind == ws.DiffViewImage {
			oldImg = decodeMobileDiffImage(raw.OldImg)
			newImg = decodeMobileDiffImage(raw.NewImg)
		}
		a.post(func() {
			if a.connGen != cgen || ch.inspector != ins ||
				ins.changeGen != gen || dv.seq != seq {
				return
			}
			a.finishInspectorDiff(ins, dv, chg, force, raw, oldImg, newImg, err)
		})
	}()
}

func (a *App) finishInspectorDiff(
	ins *mobileInspector, dv *mobileDiffView, chg ws.FileChange, force bool,
	raw ws.DiffData, oldImg, newImg *mobileDiffImage, err error,
) {
	dv.loading = false
	if err != nil {
		// 主动取消或网络失败不标记 dv.loaded，保证重开或重连后可自动重新拉取。
		if !errors.Is(err, context.Canceled) && !dv.loaded {
			dv.contentVer++
			dv.kind = ws.DiffViewNote
			dv.title = "读取对比失败"
			dv.detail = err.Error()
		}
		bump(dv.rev)
		return
	}
	if raw.Unchanged && dv.loaded {
		bump(dv.rev)
		return
	}
	dv.loaded = true
	dv.fingerprint = chg.Fingerprint
	dv.forceLoad = force
	dv.apply(a, ins, raw, oldImg, newImg)
	ins.pruneDiffViews()
	bump(dv.rev)
}

func decodeMobileDiffImage(src *ws.DiffImageData) *mobileDiffImage {
	if src == nil || src.Data == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(src.Data)
	if err != nil {
		return nil
	}
	bmp, err := imaging.Decode(raw, mImageMaxEdge)
	if err != nil {
		return nil
	}
	return &mobileDiffImage{
		bmp:    ui.NewBitmap(bmp),
		width:  src.Width,
		height: src.Height,
		size:   src.Size,
	}
}

func (dv *mobileDiffView) apply(
	a *App, ins *mobileInspector, raw ws.DiffData, oldImg, newImg *mobileDiffImage,
) {
	dv.contentVer++
	dv.kind = raw.Kind
	dv.title, dv.detail = raw.Title, raw.Detail
	dv.canForce = raw.CanForce
	dv.oldImg, dv.newImg = oldImg, newImg
	if raw.Kind == ws.DiffViewImage && oldImg == nil && newImg == nil {
		dv.kind = ws.DiffViewNote
		dv.title = "无法预览图片"
		dv.detail = "图片数据解码失败"
	}
	if dv.kind != ws.DiffViewText {
		dv.diff = nil
		dv.firstHunkPending = false
		return
	}
	var flags []editor.DiffFlag
	if len(raw.Flags) > 0 {
		flags = make([]editor.DiffFlag, len(raw.Flags))
		for i, f := range raw.Flags {
			flags[i] = editor.DiffFlag{Side: editor.DiffNew, First: f.First, Last: f.Last}
		}
	}
	if dv.diff != nil {
		if dv.diff.Old.String() != raw.Before {
			dv.diff.Old.Reset(raw.Before)
		}
		if dv.diff.New.String() != raw.After {
			dv.diff.New.Reset(raw.After)
		}
		if !slices.Equal(dv.diff.Flagged, flags) {
			dv.diff.Flagged = flags
			dv.diff.Refresh()
		}
		return
	}
	oldBuf, newBuf := editor.NewBuffer(raw.Before), editor.NewBuffer(raw.After)
	lang := editor.LanguageFor(dv.rel)
	oldBuf.SetLanguage(lang)
	newBuf.SetLanguage(lang)
	dv.diff = &editor.DiffState{
		Old:              oldBuf,
		New:              newBuf,
		Layout:           editor.DiffUnified,
		Wrap:             ins.diffWrap,
		IgnoreWhitespace: ins.ignoreWS,
		Flagged:          flags,
		Font:             editor.Font{Family: mCodeFontFamily, Size: mCodeSize},
		Theme:            kit.CodeTheme(a.peekScheme()),
		ScrollPastEnd:    true,
		LineSelection:    true,
		OnLineSelection:  func(editor.DiffLineRange) { bump(dv.rev) },
	}
	dv.firstHunkPending = true
}

func (ins *mobileInspector) pruneDiffViews() {
	if len(ins.diffViews) <= mDiffCacheLimit {
		return
	}
	type entry struct {
		rel  string
		used uint64
	}
	var victims []entry
	for p, dv := range ins.diffViews {
		if p == ins.selectedChange || dv.loading {
			continue
		}
		victims = append(victims, entry{rel: p, used: dv.used})
	}
	slices.SortFunc(victims, func(x, y entry) int { return cmp.Compare(x.used, y.used) })
	over := len(ins.diffViews) - mDiffCacheLimit
	for i := range min(over, len(victims)) {
		delete(ins.diffViews, victims[i].rel)
	}
}

func (a *App) applyInspectorDiffOptions(ch *chatSession) {
	ins := a.ensureInspector(ch)
	ins.diffWrapSig.Set(ins.diffWrap)
	ins.ignoreWSSig.Set(ins.ignoreWS)
	for _, dv := range ins.diffViews {
		if dv.diff == nil {
			continue
		}
		dv.diff.Wrap = ins.diffWrap
		dv.diff.IgnoreWhitespace = ins.ignoreWS
		dv.diff.Refresh()
		bump(dv.rev)
	}
	bump(ins.rev)
}

func (a *App) applyInspectorFileWrap(ch *chatSession) {
	ins := a.ensureInspector(ch)
	for _, fv := range ins.fileViews {
		if fv.ed == nil {
			continue
		}
		fv.ed.SoftWrap = ins.fileWrap || ws.IsMarkdown(fv.rel)
		fv.ed.Refresh()
		bump(fv.rev)
	}
	bump(ins.rev)
}

func (a *App) openChangeInFileTab(ch *chatSession, rel string) {
	ins := a.ensureInspector(ch)
	chg, ok := ins.filesByPath[rel]
	if !ok || !chg.CanOpenFile() {
		return
	}
	line := 0
	if dv := ins.diffViews[rel]; dv != nil && dv.diff != nil && !dv.diff.Comparing() {
		line = diffTargetSourceLine(dv.diff) + 1
	}
	a.inspectorTab.Set(mInspectorFilesTab)
	a.openInspectorFilesTab(ch, ins)
	a.openInspectorFile(ch, rel, line)
}

func diffTargetSourceLine(d *editor.DiffState) int {
	pos := d.CursorPos()
	if d.ActiveSide() != editor.DiffOld {
		return pos.Line
	}
	delta := 0
	for _, h := range d.Hunks() {
		if pos.Line < h.OldStart {
			break
		}
		if pos.Line < h.OldEnd {
			return h.NewStart
		}
		delta = h.NewEnd - h.OldEnd
	}
	return max(0, pos.Line+delta)
}

// ---- 引用回填输入框 ----

func (a *App) appendRefToComposer(ch *chatSession, ref string) {
	if ch == nil || ref == "" {
		return
	}
	cur := ch.inputSig.Peek()
	if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
		cur += " "
	}
	ch.inputSig.Set(cur + ref + " ")
	a.closeInspector()
	if ch.composerEl.Valid() {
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
		short := ins.scope.Short
		if short == "" && len(ins.scope.Commit) >= 7 {
			short = ins.scope.Commit[:7]
		}
		ref := kit.QuoteCommitLinesRef(ch.cwd, dv.rel, short, start, end)
		a.appendRefToComposer(ch, ref)
		return
	}
	a.appendRefToComposer(ch, kit.QuoteLinesRef(ch.cwd, dv.rel, start, end))
}

func inspectorScopeLabel(scope ws.ChangeScope, set ws.ChangeSet) string {
	switch scope.Kind {
	case ws.ScopeStaged:
		return "已暂存"
	case ws.ScopeUnstaged:
		return "未暂存"
	case ws.ScopeBranch:
		base := cmp.Or(scope.BaseRef, set.ResolvedBase, set.DefaultBase)
		if base == "" {
			return "分支更改"
		}
		return "相对 " + base
	case ws.ScopeCommit:
		short := scope.Short
		if short == "" && len(scope.Commit) >= 7 {
			short = scope.Commit[:7]
		}
		return short
	default:
		return "未提交"
	}
}

func quoteFileButtonLabel(fv *mobileFileView) string {
	if !fv.renderSig.Get() {
		if start, end, ok := fv.selectedLines(); ok && start > 0 {
			if end > start {
				return fmt.Sprintf("引用 L%d-L%d", start, end)
			}
			return fmt.Sprintf("引用 L%d", start)
		}
	}
	return "引用"
}

func quoteDiffButtonLabel(dv *mobileDiffView) string {
	if dv.diff != nil {
		if r, ok := dv.diff.SelectedLines(); ok {
			start, end := r.Start+1, r.End+1
			if end < start {
				start, end = end, start
			}
			prefix := "引用 "
			if r.Side == editor.DiffOld {
				prefix = "引用旧版 "
			}
			if end > start {
				return fmt.Sprintf("%sL%d-L%d", prefix, start, end)
			}
			return fmt.Sprintf("%sL%d", prefix, start)
		}
	}
	return "引用"
}
