package mobile

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/ws"
)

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
}

func newMobileDiffView(rel string) *mobileDiffView {
	return &mobileDiffView{
		rel: rel,
		rev: ui.NewSignal(0),
	}
}

func (a *App) refreshInspectorChanges(ch *chatSession, forceBranches bool) {
	cli := a.client
	if cli == nil || ch == nil || ch.cwd == "" {
		if ch != nil && ch.inspector != nil {
			ch.inspector.changesRefreshing.Set(false)
		}
		return
	}
	ins := a.ensureInspector(ch)
	if ins.changesLoading {
		ins.changesAgain = true
		return
	}
	ins.changesLoading = true
	bump(ins.changeListRev)
	cwd, gen, cgen, scope := ins.cwd, ins.changeGen, a.connGen, ins.scope
	needBranches := forceBranches || !ins.branchesLoaded

	go func() {
		ctx, cancel := withTimeout()
		set, err := cli.LoadWorkspaceChanges(ctx, ws.LoadWorkspaceChangesRequest{
			Cwd: cwd, Scope: scope,
		})
		var branches ws.BranchList
		var branchErr error
		if needBranches && err == nil && !set.MultiRepo && !set.NoRepo {
			branches, branchErr = cli.ListWorkspaceBranches(ctx, ws.ListWorkspaceBranchesRequest{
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
		ins.changesAgain = false
		if !ins.changesLoaded {
			ins.set = ws.ChangeSet{Err: err.Error()}
			ins.changesLoaded = true
		} else if a.current == ch {
			a.showToast("刷新更改失败：" + err.Error())
		}
		bump(ins.changeListRev)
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
		a.refreshInspectorChanges(ch, false)
		return
	}
	if needBranches && branchErr == nil && len(branches.Options) > 0 {
		ins.branches = branches
		ins.branchesLoaded = true
	}
	ch.hasRepos = !set.NoRepo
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
	bump(ins.changeListRev)
	bump(ins.rev)
	a.reconcileInspectorTab(ch)
	if ins.changesAgain {
		ins.changesAgain = false
		a.refreshInspectorChanges(ch, false)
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
	bump(ins.changeListRev)
	bump(ins.rev)
	a.refreshInspectorChanges(ch, false)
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
	cur := slices.Index(paths, ins.selectedChange)
	if cur < 0 {
		return
	}
	idx := cur + delta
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
	ins.pruneDiffViews()
	bump(dv.rev)
	a.fetchInspectorDiff(
		cli, ch, ins, dv, chg, effectiveForce, knownFP, dv.seq, ins.changeGen, a.connGen,
	)
}

func (a *App) fetchInspectorDiff(
	cli *ws.Client, ch *chatSession, ins *mobileInspector, dv *mobileDiffView,
	chg ws.FileChange, force bool, knownFP string, seq, gen, cgen int,
) {
	ctx, cancel := withTimeout()
	ins.diffCancel = cancel
	cwd := ins.cwd
	go func() {
		raw, err := cli.ReadWorkspaceDiff(ctx, ws.ReadWorkspaceDiffRequest{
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
	dv.fingerprint = cmp.Or(raw.Fingerprint, chg.Fingerprint)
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
		changed := false
		if dv.diff.Old.String() != raw.Before {
			dv.diff.Old.Reset(raw.Before)
			changed = true
		}
		if dv.diff.New.String() != raw.After {
			dv.diff.New.Reset(raw.After)
			changed = true
		}
		if changed {
			dv.diff.SetSelectedLines(editor.DiffLineRange{}, false)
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
		Wrap:             ins.diffWrapSig.Peek(),
		IgnoreWhitespace: ins.ignoreWSSig.Peek(),
		Flagged:          flags,
		Font:             editor.Font{Family: mCodeFontFamily, Size: mCodeSize},
		Theme:            kit.CanvasCodeTheme(a.peekScheme()),
		ScrollPastEnd:    true,
		LineSelection:    true,
		OnLineSelection:  func(editor.DiffLineRange) { bump(dv.rev) },
	}
	dv.firstHunkPending = true
}

func (ins *mobileInspector) pruneDiffViews() {
	pruneLRU(ins.diffViews, mDiffCacheLimit,
		func(p string, dv *mobileDiffView) bool { return p == ins.selectedChange || dv.loading },
		func(dv *mobileDiffView) uint64 { return dv.used },
	)
}

func (a *App) applyInspectorDiffOptions(ch *chatSession) {
	ins := a.ensureInspector(ch)
	wrap, ignoreWS := ins.diffWrapSig.Peek(), ins.ignoreWSSig.Peek()
	for _, dv := range ins.diffViews {
		if dv.diff == nil {
			continue
		}
		dv.diff.Wrap = wrap
		dv.diff.IgnoreWhitespace = ignoreWS
		dv.diff.Refresh()
		bump(dv.rev)
	}
	bump(ins.rev)
}

func (a *App) openChangeInFileTab(ch *chatSession, rel string) {
	if a.client == nil {
		a.showToast("未连接到桌面端")
		return
	}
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
	a.openInspectorFilesTab(ch, ins, false)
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
		return commitShortHash(scope.Short, scope.Commit)
	default:
		return "未提交"
	}
}
