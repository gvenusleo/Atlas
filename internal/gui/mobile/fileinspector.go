package mobile

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/ws"
)

// mobileFileView 保存移动端只读文件面板里单个打开文件的状态与缓存。
type mobileFileView struct {
	rel            string
	seq            int
	used           uint64
	loading        bool
	loaded         bool
	contentVer     uint64 // 内容实质变化时递增，驱动 DynamicOn 精确重建预览
	stat           ws.FileStat
	kind           ws.FileKind
	text           string
	ed             *editor.State
	img            *ui.Bitmap
	imgW, imgH     int
	svg            *ui.SVG
	csv            kit.CSVTable
	note           string
	renderSig      *ui.Signal[bool]
	sortSig        *ui.Signal[ui.SortOrder]
	mermaid        kit.MermaidLayouts
	mdImages       kit.MarkdownImages
	pendingPos     *editor.Pos           // 0 起始目标源码行列，加载完成后自动定位
	pendingHeading string                // Markdown 标题锚点，加载完成后在预览中滚动定位
	anchorSig      *ui.Signal[string]    // 供 markdown.Options.Anchor 监听的当前标题锚点
	mdView         *markdown.ViewElement // 当前挂载的 Markdown 预览，供重复跳转同一锚点
	rev            *ui.Signal[int]
	dlSeq          int
	dlActive       bool
	dlAction       fileExportAction
	dlWritten      int64
	dlTotal        int64
	dlCancel       context.CancelFunc
	dlCachedStat   ws.FileStat
	dlRev          *ui.Signal[int]
}

func newMobileFileView(rel string) *mobileFileView {
	return &mobileFileView{
		rel:       rel,
		renderSig: ui.NewSignal(false),
		sortSig:   ui.NewSignal(ui.SortOrder{}),
		anchorSig: ui.NewSignal(""),
		rev:       ui.NewSignal(0),
		dlRev:     ui.NewSignal(0),
	}
}

func (a *App) openInspectorFilesTab(ch *chatSession, ins *mobileInspector, reloadActive bool) {
	a.readInspectorDir(ch, "")
	for _, dir := range ins.openDirs.PeekKeys() {
		if ins.isDir[dir] {
			a.readInspectorDir(ch, dir)
		}
	}
	if ins.searchDirty {
		if q := strings.TrimSpace(ins.fileFilter.Peek()); q != "" {
			ins.searchDirty = false
			a.scheduleInspectorFileSearch(ch, q)
		} else {
			ins.searchDirty = false
		}
	}
	if reloadActive && ins.activeFile != "" {
		a.openInspectorFile(ch, ins.activeFile, 0)
	}
}

func (a *App) refreshInspectorFiles(ch *chatSession) {
	ins := a.ensureInspector(ch)
	if a.client == nil || ch.cwd == "" {
		ins.filesRefreshing.Set(false)
		return
	}
	ins.filesRefreshing.Set(true)
	a.readInspectorDir(ch, "")
	for _, dir := range ins.openDirs.PeekKeys() {
		if ins.isDir[dir] {
			a.readInspectorDir(ch, dir)
		}
	}
	if q := strings.TrimSpace(ins.fileFilter.Peek()); q != "" {
		a.scheduleInspectorFileSearch(ch, q)
	}
}

func (a *App) readInspectorDir(ch *chatSession, rel string) {
	cli := a.client
	if cli == nil || ch == nil || ch.cwd == "" {
		if ch != nil && ch.inspector != nil && rel == "" {
			ch.inspector.filesRefreshing.Set(false)
		}
		return
	}
	ins := a.ensureInspector(ch)
	cwd, gen, cgen := ins.cwd, ins.fileGen, a.connGen
	ins.dirGen[rel]++
	dgen := ins.dirGen[rel]
	if rel == "" {
		ins.filesErr = ""
		if len(ins.kids[""]) == 0 {
			ins.filesLoading = true
			bump(ins.treeRev)
		}
	}
	go func() {
		ctx, cancel := withTimeout()
		resp, err := cli.ReadWorkspaceTree(ctx, ws.ReadWorkspaceTreeRequest{Cwd: cwd, Rel: rel})
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.inspector != ins ||
				ins.fileGen != gen || ins.dirGen[rel] != dgen {
				return
			}
			a.finishInspectorDir(ch, ins, rel, resp, err)
		})
	}()
}

func (a *App) finishInspectorDir(
	ch *chatSession, ins *mobileInspector, rel string,
	resp ws.ReadWorkspaceTreeResponse, err error,
) {
	if rel == "" {
		ins.filesLoading = false
		ins.filesRefreshing.Set(false)
	}
	if err != nil {
		if rel == "" {
			if len(ins.kids[""]) == 0 {
				ins.filesErr = err.Error()
			} else if a.current == ch {
				a.showToast("刷新目录失败：" + err.Error())
			}
		} else {
			// 子目录首次展开失败时清除打开标记与目录缓存，防止后续刷新反复重试并弹错。
			if _, loaded := ins.kids[rel]; !loaded {
				delete(ins.opened, rel)
				ins.openDirs.Delete(rel)
				delete(ins.isDir, rel)
			}
			if a.current == ch {
				a.showToast("读取目录失败：" + err.Error())
			}
		}
		bump(ins.treeRev)
		return
	}
	if rel == "" {
		ins.filesErr = ""
	}
	kids := make([]string, len(resp.Entries))
	present := make(map[string]bool, len(resp.Entries))
	for i, e := range resp.Entries {
		p := path.Join(rel, e.Name)
		kids[i] = p
		present[p] = true
		ins.isDir[p] = e.IsDir
	}
	ins.pruneRemovedChildren(rel, present)
	ins.kids[rel] = kids
	bump(ins.treeRev)
}

// pruneRemovedChildren 清理磁盘上已消失或变为普通文件的旧子目录缓存，防止后续刷新重复请求。
func (ins *mobileInspector) pruneRemovedChildren(parent string, present map[string]bool) {
	for _, old := range ins.kids[parent] {
		if present[old] && ins.isDir[old] {
			continue
		}
		prefix := old + "/"
		for _, dir := range ins.openDirs.PeekKeys() {
			if dir == old || strings.HasPrefix(dir, prefix) {
				ins.openDirs.Delete(dir)
			}
		}
		maps.DeleteFunc(ins.kids, func(k string, _ []string) bool {
			return k == old || strings.HasPrefix(k, prefix)
		})
		maps.DeleteFunc(ins.opened, func(k string, _ bool) bool {
			return k == old || strings.HasPrefix(k, prefix)
		})
		maps.DeleteFunc(ins.isDir, func(k string, _ bool) bool {
			return (!present[old] && k == old) || strings.HasPrefix(k, prefix)
		})
	}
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
		ins.searchErr = ""
		ins.searchDirty = false
		bump(ins.searchRev)
		return
	}
	ins.searchGen++
	sgen, fgen, cgen := ins.searchGen, ins.fileGen, a.connGen
	ins.searchLoading = true
	ins.searchErr = ""
	ins.searchDirty = false
	bump(ins.searchRev)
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
		ins.searchLoading = false
		ins.searchDirty = true
		bump(ins.searchRev)
		return
	}
	ctx, cancel := withTimeout()
	ins.searchCancel = cancel
	cwd := ins.cwd
	go func() {
		resp, err := cli.SearchWorkspacePaths(ctx, ws.SearchWorkspacePathsRequest{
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
			if err != nil {
				if errors.Is(err, context.Canceled) {
					ins.searchDirty = true
				} else {
					ins.searchErr = err.Error()
				}
			} else {
				ins.searchErr = ""
				ins.searchResults = resp.Paths
			}
			bump(ins.searchRev)
		})
	}()
}

func (a *App) openInspectorDir(ch *chatSession, ins *mobileInspector, rel string) {
	ins.activeFile = ""
	ins.fileFilter.Set("")
	clean := path.Clean(strings.Trim(rel, "/"))
	if clean != "" && clean != "." {
		cur := ""
		for seg := range strings.SplitSeq(clean, "/") {
			if seg == "" || seg == "." {
				continue
			}
			cur = path.Join(cur, seg)
			ins.isDir[cur] = true
			ins.openDirs.Add(cur)
			if !ins.opened[cur] {
				ins.opened[cur] = true
				a.readInspectorDir(ch, cur)
			}
		}
	}
	bump(ins.treeRev)
	bump(ins.rev)
}

func (a *App) openInspectorFile(ch *chatSession, rel string, line int) {
	var pos *editor.Pos
	if line > 0 {
		pos = new(editor.Pos{Line: line - 1})
	}
	a.openInspectorFileTarget(ch, rel, pos, "")
}

func (a *App) openInspectorFileTarget(
	ch *chatSession, rel string, pos *editor.Pos, heading string,
) {
	cli := a.client
	if cli == nil || ch == nil || rel == "" {
		return
	}
	ins := a.ensureInspector(ch)
	if ins.fileCancel != nil {
		ins.fileCancel()
		ins.fileCancel = nil
	}
	if ins.activeFile != "" && ins.activeFile != rel {
		ins.fileViews[ins.activeFile].cancelDownload()
	}
	a.fileActionsOpen.Set(false)
	fv := ins.fileViews[rel]
	if fv == nil {
		fv = newMobileFileView(rel)
		ins.fileViews[rel] = fv
	}
	ins.fileClock++
	fv.used = ins.fileClock
	ins.activeFile = rel
	if pos != nil {
		fv.pendingPos = new(*pos)
		fv.pendingHeading = ""
		fv.anchorSig.Set("")
		if fv.loaded && fv.ed != nil {
			fv.applyPendingLocation()
		}
	} else if heading != "" {
		fv.pendingPos = nil
		fv.pendingHeading = heading
		if fv.loaded && fv.ed != nil {
			fv.applyPendingLocation()
		}
	} else {
		fv.pendingPos = nil
		fv.pendingHeading = ""
		fv.anchorSig.Set("")
	}
	fv.seq++
	if !fv.loaded {
		fv.loading = true
	}
	ins.pruneFileViews()
	bump(fv.rev)
	bump(ins.rev)
	a.fetchInspectorFile(cli, ch, ins, fv, fv.seq, ins.fileGen, a.connGen)
}

func (a *App) fetchInspectorFile(
	cli *ws.Client, ch *chatSession, ins *mobileInspector,
	fv *mobileFileView, seq, fgen, cgen int,
) {
	ctx, cancel := withTimeout()
	ins.fileCancel = cancel
	cwd, rel, known := ins.cwd, fv.rel, fv.stat
	go func() {
		res, err := cli.ReadWorkspaceFile(ctx, ws.ReadWorkspaceFileRequest{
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
			a.finishInspectorFile(ch, ins, fv, res, decodedImg, err)
		})
	}()
}

func (a *App) finishInspectorFile(
	ch *chatSession, ins *mobileInspector, fv *mobileFileView,
	res ws.FileContent, img *ui.Bitmap, err error,
) {
	fv.loading = false
	if err != nil {
		if !errors.Is(err, context.Canceled) && !fv.loaded {
			fv.kind = ws.FileNote
			fv.note = "读取文件失败：" + err.Error()
			fv.contentVer++
		}
		bump(fv.rev)
		return
	}
	if res.Kind == ws.FileDir && isWorkspaceRelPath(fv.rel) {
		delete(ins.fileViews, fv.rel)
		if ins.activeFile == fv.rel {
			a.openInspectorDir(ch, ins, fv.rel)
		}
		return
	}
	if res.Unchanged && fv.loaded {
		fv.applyPendingLocation()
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
	wasLoaded := fv.loaded
	prevRender := fv.renderSig.Peek()
	fv.loaded = true
	fv.contentVer++
	fv.kind = res.Kind
	fv.note = res.Note
	fv.stat = ws.FileStat{}
	fv.dlCachedStat = ws.FileStat{}
	fv.img, fv.svg, fv.text = nil, nil, ""
	fv.csv = kit.CSVTable{}
	fv.mermaid = kit.MermaidLayouts{}
	fv.mdImages.ForgetLocalImages()
	switch res.Kind {
	case ws.FilePDF:
		fv.ed, fv.pendingPos, fv.pendingHeading = nil, nil, ""
		fv.anchorSig.Set("")
		fv.stat = res.Stat
		if fv.note == "" {
			fv.note = "移动端暂不支持 PDF 预览"
		}
	case ws.FileImage:
		fv.ed, fv.pendingPos, fv.pendingHeading = nil, nil, ""
		fv.anchorSig.Set("")
		fv.stat = res.Stat
		if img == nil {
			fv.kind = ws.FileNote
			fv.note = "无法解码图片"
			return
		}
		fv.img = img
		fv.imgW, fv.imgH = res.Width, res.Height
	case ws.FileText:
		fv.stat = res.Stat
		fv.applyTextContent(a, wrap, res.Text, wasLoaded, prevRender)
	default:
		fv.ed, fv.pendingPos, fv.pendingHeading = nil, nil, ""
		fv.anchorSig.Set("")
		if res.Stat.Mtime != 0 {
			fv.stat = res.Stat
		}
	}
}

func (fv *mobileFileView) applyTextContent(
	a *App, wrap bool, text string, wasLoaded, prevRender bool,
) {
	fv.text = text
	if fv.ed != nil && fv.ed.Buffer != nil {
		if fv.ed.Buffer.String() != text {
			fv.ed.Buffer.Reset(text)
		}
		fv.ed.SoftWrap = wrap || ws.IsMarkdown(fv.rel)
		fv.ed.Theme = kit.CanvasCodeTheme(a.peekScheme())
		fv.ed.Refresh()
	} else {
		buf := editor.NewBuffer(text)
		buf.SetLanguage(editor.LanguageFor(fv.rel))
		fv.ed = &editor.State{
			Buffer:        buf,
			ReadOnly:      true,
			SoftWrap:      wrap || ws.IsMarkdown(fv.rel),
			GutterDigits:  2,
			NoFolding:     true,
			NoInputMethod: true,
			Font:          editor.Font{Family: mCodeFontFamily, Size: mCodeSize},
			Theme:         kit.CanvasCodeTheme(a.peekScheme()),
			Label:         path.Base(fv.rel),
		}
	}
	if ws.IsSVG(fv.rel) {
		if parsed, err := ui.ParseSVG([]byte(text)); err == nil {
			fv.svg = parsed
		}
	}
	if ws.IsCSV(fv.rel) {
		fv.csv = kit.ParseCSV(text, kit.CSVComma(fv.rel))
	}
	canRender := ws.IsMarkdown(fv.rel) || ws.IsCSV(fv.rel) ||
		(ws.IsSVG(fv.rel) && fv.svg != nil)
	if !wasLoaded {
		fv.renderSig.Set(canRender && fv.pendingPos == nil)
	} else if !canRender {
		fv.renderSig.Set(false)
	} else if fv.pendingPos == nil {
		fv.renderSig.Set(prevRender)
	}
	fv.applyPendingLocation()
}

func (fv *mobileFileView) applyPendingLocation() {
	if fv.ed == nil {
		return
	}
	pos, heading := fv.pendingPos, fv.pendingHeading
	fv.pendingPos, fv.pendingHeading = nil, ""
	if pos != nil {
		fv.renderSig.Set(false)
		fv.anchorSig.Set("")
		fv.ed.GoTo(*pos)
	} else if heading != "" && ws.IsMarkdown(fv.rel) {
		fv.renderSig.Set(true)
		if fv.anchorSig.Peek() == heading && fv.mdView != nil {
			fv.mdView.ScrollToAnchor(heading)
		} else {
			fv.anchorSig.Set(heading)
		}
	}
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
	pruneLRU(ins.fileViews, mFileCacheLimit,
		func(p string, fv *mobileFileView) bool {
			return p == ins.activeFile || fv.loading || fv.dlActive
		},
		func(fv *mobileFileView) uint64 { return fv.used },
	)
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
