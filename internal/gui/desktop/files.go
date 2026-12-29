package desktop

import (
	"context"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/gvenusleo/atlas/internal/tools"
	"github.com/gvenusleo/atlas/internal/workspace"
)

// filePanel 是会话的文件面板：文件树、筛选，以及打开的文件标签。
type filePanel struct {
	treeHiddenSig *ui.Signal[bool]
	treeWidthSig  *ui.Signal[float32]

	// 文件树，见 tree.go。条目是相对工作目录的路径。
	cwd        string              // kids 对应的工作目录
	gen        int                 // 换一次工作目录加一，读目录的结果据此判断是否过时
	kids       map[string][]string // 读过的目录里的条目，键是目录的路径，根是 ""
	isDir      map[string]bool     // 条目是不是目录
	openDirs   *ui.Set[string]     // 展开着的目录
	chosen     *ui.Signal[string]  // 选中的条目
	opened     map[string]bool     // 已发起过读取的展开目录，避免重复读取
	shown      string              // 上次同步的当前标签文件
	reveal     string              // 创建或重命名后待滚入可见范围的项
	treeScroll *ui.ScrollState

	filterSig    *ui.Signal[string]
	filterScroll *ui.ScrollState
	found        memo[rankKey, []string] // 筛选的结果

	tabs      []*fileTab
	tabsSig   *ui.Signal[[]*fileTab]
	active    int // 当前标签
	activeSig *ui.Signal[int]
	focus     ui.Element
	next      int // 已建的标签数，用作标签的标识
	rev       *ui.Signal[int]
}

func newFilePanel() *filePanel {
	return &filePanel{
		treeHiddenSig: ui.NewSignal(false),
		treeWidthSig:  ui.NewSignal[float32](treeDefault),
		openDirs:      ui.NewSet[string](),
		chosen:        ui.NewSignal(""),
		opened:        map[string]bool{},
		treeScroll:    ui.NewScrollState(),
		filterSig:     ui.NewSignal(""),
		filterScroll:  ui.NewScrollState(),
		tabsSig:       ui.NewSignalFunc([]*fileTab(nil), nil),
		activeSig:     ui.NewSignal(0),
		rev:           ui.NewSignal(0),
	}
}

func (fp *filePanel) bump() { bump(fp.rev) }

func (fp *filePanel) syncTabs() {
	setSig(fp.tabsSig, slices.Clone(fp.tabs))
	setSig(fp.activeSig, fp.active)
	fp.bump()
}

func (fp *filePanel) setActive(i int) {
	fp.active = i
	setSig(fp.activeSig, i)
	fp.bump()
}

// fileTab 是文件面板里打开的一个文件。
type fileTab struct {
	id            int
	path          string         // 绝对路径
	preview       bool           // 单击文件树打开的临时预览页签，编辑或双击后固定
	loading       bool           // 还在读
	reloading     bool           // 正在重读，期间继续显示已有内容
	resync        bool           // 重读期间收到文件变化，完成后再次读取
	ed            *editor.State  // 文本的编辑器；不能预览、或是图片/PDF 时为空
	img           ui.ImageSource // 图片；文本、PDF 与不能预览时为空
	pdf           *pdfTab        // PDF 查看器；文本、图片与不能预览时为空
	pdfSuspended  bool           // PDF 查看器因后台空闲被临时挂起，切回标签时自动恢复
	pdfResumePage int            // 挂起前停留的页码，重新打开后自动跳回
	closed        bool           // 标签已关闭或被替换，后台加载结果须丢弃
	note          string         // 不能预览的原因
	position      *editor.Pos    // 异步读完后需要定位到的源码位置
	heading       string         // 异步读完后需要定位到的预览标题

	onSave       func()   // 保存这个标签的文件，在编辑器里按 Cmd+S 时调用
	onQuote      func()   // 引用当前或选中行到对话，在编辑器里按 Cmd+L 时调用
	stat         fileStat // 打开或保存时磁盘上的文件，用来发现外部修改
	saving       bool     // 正在保存
	saveDiverged bool     // 写入期间内容已变化，缓冲区的已保存基准不再可信
	changed      bool     // 文件在磁盘上改过，而这里有未保存的修改
	gone         bool     // 文件在磁盘上没了
	err          string   // 最近一次保存失败的原因

	// 同时有源码和预览的格式默认显示预览。
	renderSig *ui.Signal[bool]
	anchorSig *ui.Signal[string]    // Markdown 预览挂载或切回时要定位的标题
	mdView    *markdown.ViewElement // 当前挂载的 Markdown 预览，供重复跳转同一锚点
	findOpen  *ui.Signal[bool]      // Markdown/CSV/PDF 预览查找条展开状态
	findField *ui.TextInputElement  // 预览查找输入框，供重复按 Cmd+F 重聚焦并全选
	scroll    *ui.ScrollState
	edited    memo[uint64, bool] // 有没有未保存的修改，按缓冲区的 version 缓存
	mdImages  markdownImages
	diagrams  mermaidLayouts // 跨编辑保留的 Mermaid 布局缓存，仅在重新加载文件时清空
	md        memo[uint64, *markdownPreview]
	svg       memo[uint64, svgImage] // SVG 解析出来的图，按缓冲区的 version 缓存
	csv       memo[uint64, csvTable] // 表格，按缓冲区的 version 缓存
	sortSig   *ui.Signal[ui.SortOrder]
	rev       *ui.Signal[int]
}

func newFileTab(id int, abs string, preview bool) *fileTab {
	return &fileTab{
		id:        id,
		path:      abs,
		loading:   true,
		preview:   preview,
		renderSig: ui.NewSignal(false),
		anchorSig: ui.NewSignal(""),
		findOpen:  ui.NewSignal(false),
		scroll:    ui.NewScrollState(),
		sortSig:   ui.NewSignal(ui.SortOrder{}),
		rev:       ui.NewSignal(0),
	}
}

func (tb *fileTab) bump() { bump(tb.rev) }

func (tb *fileTab) setRender(v bool) {
	setSig(tb.renderSig, v)
	if !v {
		setSig(tb.findOpen, false)
	}
}

func (tb *fileTab) closePDF() {
	if tb.pdf != nil {
		tb.pdf.close()
		tb.pdf = nil
	}
}

// suspendPDF 挂起无密码、磁盘仍存在且已打开的只读 PDF 查看器并记录当前页码，释放底层渲染内存；
// 带密码或源文件已删除的文档不挂起，避免切回时要求重输密码或丢失内存副本。
func (tb *fileTab) suspendPDF() bool {
	if tb.pdf == nil || tb.loading || tb.reloading || tb.gone || tb.pdf.closed ||
		tb.pdf.password != "" || !tb.pdf.hasDocument() {
		return false
	}
	tb.pdfResumePage = tb.pdf.stateSig.Peek().Page
	tb.closePDF()
	tb.pdfSuspended = true
	tb.bump()
	return true
}

// close 标记标签已退场并释放 PDF 查看器等原生资源。
func (tb *fileTab) close() {
	tb.closed = true
	tb.pdfSuspended = false
	tb.pdfResumePage = 0
	tb.mdImages.Clear()
	tb.closePDF()
}

// fileStat 是磁盘上一个文件的修改时间与大小，一样就当作没有变过。
type fileStat struct {
	mtime time.Time
	size  int64
}

// tabContent 是读一个文件的结果：文本进编辑器，img 不为空时是图片，isPDF 为真时是
// PDF，note 不为空时是不能预览的原因；四者只有一项成立。
type tabContent struct {
	text    string
	img     ui.ImageSource
	pdfData []byte
	isPDF   bool
	stat    fileStat
	note    string
}

// same 报告磁盘上的文件 info 与 s 一样。
func (s fileStat) same(info fs.FileInfo) bool {
	return info.ModTime().Equal(s.mtime) && info.Size() == s.size
}

// dirty 报告标签里有没保存的修改，按缓冲区 version 缓存。
func (tb *fileTab) dirty() bool {
	return tb.ed != nil && (tb.saveDiverged ||
		tb.edited.get(tb.ed.Buffer.Version(), tb.ed.Buffer.Modified))
}

// dirtyReactive 在响应式绑定中追踪编辑器的版本号与保存状态。
func (tb *fileTab) dirtyReactive() bool {
	tb.rev.Get()
	if tb.ed == nil {
		return false
	}
	ver := tb.ed.Version()
	return tb.saveDiverged || tb.edited.get(ver, tb.ed.Buffer.Modified)
}

// markSaved 把缓冲区现在的文本当作已保存的。
func (tb *fileTab) markSaved() {
	tb.ed.Buffer.MarkSaved()
	tb.saveDiverged = false
	tb.edited.forget()
	tb.bump()
}

type markdownPreview struct {
	text string
}

// previewMarkdown 在缓冲区变化前沿用解析所用的文本与图表布局。
func (tb *fileTab) previewMarkdown() *markdownPreview {
	tb.rev.Get()
	ver := tb.ed.Version()
	return tb.md.get(ver, func() *markdownPreview {
		return &markdownPreview{text: tb.ed.Buffer.String()}
	})
}

// filesOpen 报告文件面板是否开着。
func (ch *chat) filesOpen() bool { return ch.panelOpen(filesPanel) }

// busyFiles 报告会话的文件面板里是否有未保存修改或正在读写的标签。
func (ch *chat) busyFiles() bool {
	if ch.files == nil {
		return false
	}
	return slices.ContainsFunc(ch.files.tabs, func(tb *fileTab) bool {
		return tb.saving || tb.loading || tb.reloading || tb.dirty()
	})
}

// dirtyTabs 返回会话的文件面板里有未保存修改的标签数。
func (ch *chat) dirtyTabs() int {
	if ch.files == nil {
		return 0
	}
	n := 0
	for _, tb := range ch.files.tabs {
		if tb.dirty() {
			n++
		}
	}
	return n
}

func (a *App) toggleFiles() { a.togglePanel(filesPanel) }

func (a *App) openFilesPanel(ch *chat) {
	if ch.files == nil {
		ch.files = newFilePanel()
	}
	fp := ch.files
	if fp.kids == nil || fp.cwd != ch.cwd {
		fp.reset(ch.cwd)
	}
	ch.bump()
	a.refreshFileTree(ch)
	for i, tb := range fp.tabs {
		if tb.pdfSuspended && i != fp.active {
			continue
		}
		a.syncTab(tb)
	}
}

// refreshFileTree 重读根目录与当前展开的子目录，供首次打开或切回会话后衔接目录树状态。
func (a *App) refreshFileTree(ch *chat) {
	fp := ch.files
	if fp == nil {
		return
	}
	a.readDir(ch, "")
	clear(fp.opened)
	for _, dir := range fp.openDirs.PeekKeys() {
		if fp.isDir[dir] {
			fp.opened[dir] = true
			a.readDir(ch, dir)
		}
	}
}

// reset 在换了工作目录时清掉文件树。
func (fp *filePanel) reset(cwd string) {
	fp.cwd = cwd
	fp.gen++
	fp.kids, fp.isDir, fp.opened = map[string][]string{}, map[string]bool{}, map[string]bool{}
	fp.openDirs.Clear()
	fp.chosen.Set("")
	fp.shown, fp.reveal = "", ""
	fp.treeScroll = ui.NewScrollState()
	fp.filterScroll = ui.NewScrollState()
	fp.bump()
}

// readDir 在后台（重新）读取工作目录下相对路径 rel 的目录，读完之前先用旧的条目。
func (a *App) readDir(ch *chat, rel string) {
	fp, cwd, gen := ch.files, ch.cwd, ch.files.gen
	go func() {
		entries, _ := workspace.ReadDir(filepath.Join(cwd, rel))
		a.post(func() {
			if fp.gen != gen { // 读的时候换了工作目录的，结果作废
				return
			}
			kids := make([]string, len(entries)) // 空目录也不是 nil：树据此知道它是目录
			for i, e := range entries {
				kids[i] = path.Join(rel, e.Name)
				fp.isDir[kids[i]] = e.IsDir
			}
			fp.kids[rel] = kids
			fp.bump()
		})
	}()
}

// openFile 以固定页签形式打开文件；若该文件已作为预览页签存在，则固定之。
func (a *App) openFile(ch *chat, p string) {
	a.openFileMode(ch, p, false)
}

// openPreviewFile 以预览页签（斜体）形式打开文件，复用当前未修改的预览页签。
func (a *App) openPreviewFile(ch *chat, p string) {
	a.openFileMode(ch, p, true)
}

func (a *App) openFileMode(ch *chat, p string, preview bool) {
	fp := ch.files
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(ch.cwd, abs)
	}
	if i := slices.IndexFunc(fp.tabs, func(tb *fileTab) bool { return tb.path == abs }); i >= 0 {
		if !preview {
			fp.tabs[i].preview = false
			fp.tabs[i].bump()
		}
		fp.setActive(i)
		a.syncTab(fp.tabs[i])
		return
	}
	var tb *fileTab
	if preview {
		if i := slices.IndexFunc(fp.tabs, func(tab *fileTab) bool {
			return tab.preview && !tab.dirty() && !tab.saving
		}); i >= 0 {
			fp.tabs[i].close()
			fp.next++
			tb = newFileTab(fp.next, abs, true)
			tb.onSave = func() { a.saveTab(ch, tb, nil) }
			tb.onQuote = func() { a.quoteFileToComposer(ch, tb) }
			fp.tabs[i] = tb
			fp.active = i
		}
	}
	if tb == nil {
		fp.next++
		tb = newFileTab(fp.next, abs, preview)
		tb.onSave = func() { a.saveTab(ch, tb, nil) }
		tb.onQuote = func() { a.quoteFileToComposer(ch, tb) }
		fp.tabs = append(fp.tabs, tb)
		fp.active = len(fp.tabs) - 1
	}
	fp.syncTabs()
	ch.bump()
	go func() {
		content := readTab(abs)
		a.post(func() {
			if tb.closed {
				return
			}
			tb.load(a, content)
			fp.bump()
			ch.bump()
		})
	}()
}

// tabLabels 为同名文件标签补充上级目录名用于消歧。
func (fp *filePanel) tabLabels() map[int]string {
	counts := make(map[string]int, len(fp.tabs))
	for _, tb := range fp.tabs {
		counts[filepath.Base(tb.path)]++
	}
	labels := make(map[int]string, len(fp.tabs))
	for _, tb := range fp.tabs {
		base := filepath.Base(tb.path)
		if counts[base] > 1 {
			parent := filepath.Base(filepath.Dir(tb.path))
			if parent != "" && parent != "." && parent != string(filepath.Separator) {
				labels[tb.id] = parent + "/" + base
				continue
			}
		}
		labels[tb.id] = base
	}
	return labels
}

func (a *App) showFile(ch *chat, p string) {
	a.switchInspectorTab(ch, filesPanel)
	a.openFile(ch, p)
}

// readTab 读取标签的文件，st 是读它之前它在磁盘上的样子。图片解码，PDF 读字节，文本读成
// UTF-8；不能预览（太大、不是普通文件、不是 UTF-8 文本）时 note 是原因。
func readTab(p string) tabContent {
	if isRaster(p) {
		return readImage(p)
	}
	if isPDF(p) {
		return readPDF(p)
	}
	text, info, err := tools.ReadText(context.Background(), p)
	content := tabContent{text: text}
	if info != nil {
		content.stat = fileStat{mtime: info.ModTime(), size: info.Size()}
	}
	if err != nil {
		content.text, content.note = "", noteOf(p, err)
	}
	return content
}

// isMarkdown 报告路径是不是 Markdown 文件。
func isMarkdown(p string) bool {
	ext := extOf(p)
	return ext == ".md" || ext == ".markdown"
}

// load 在文件读完后建出编辑器、PDF 查看器或记下图片；note 不空时不能预览。Markdown 与
// CSV/TSV 先显示渲染后的样子，Markdown 与纯文本自动换行。
func (tb *fileTab) load(a *App, content tabContent) {
	tb.closePDF()
	tb.pdfSuspended = false
	tb.loading, tb.note, tb.stat, tb.img = false, content.note, content.stat, content.img
	tb.saveDiverged = false
	tb.edited.forget() // 新的缓冲区，旧的缓存不能用
	tb.md = memo[uint64, *markdownPreview]{}
	tb.diagrams = nil
	tb.mdImages.ForgetLocalImages()
	tb.svg.forget()
	tb.csv.forget()
	setSig(tb.findOpen, false)
	if content.note == "" && content.isPDF {
		tb.ed, tb.position, tb.heading = nil, nil, ""
		setSig(tb.anchorSig, "")
		pt, note := a.newPDFTab(tb, content.pdfData)
		if note != "" {
			tb.note = note
			tb.pdfResumePage = 0
		} else {
			pt.resumePage = tb.pdfResumePage
			tb.pdfResumePage = 0
			tb.pdf = pt
		}
		tb.bump()
		return
	}
	tb.pdfResumePage = 0
	if content.note != "" || content.img != nil {
		tb.ed, tb.position, tb.heading = nil, nil, ""
		setSig(tb.anchorSig, "")
		tb.bump()
		return
	}
	buf := editor.NewBuffer(content.text)
	buf.SetLanguage(editor.LanguageFor(tb.path))
	render := isMarkdown(tb.path) || isCSV(tb.path) || isSVG(tb.path)
	tb.setRender(render)
	tb.ed = &editor.State{
		Buffer:      buf,
		SoftWrap:    (render && isMarkdown(tb.path)) || extOf(tb.path) == ".txt",
		SmoothCaret: true,
		Font:        codeFont, Label: filepath.Base(tb.path),
		// 释放 ⌘K，避免编辑器和弦前缀拦截全局启动器快捷键。
		Bindings: []editor.Binding{{Mods: ui.Cmd, Key: ui.KeyK, Command: editor.NoCommand}},
		OnInput: func(ev editor.InputEvent) bool {
			if ev.Kind == editor.InputKeyDown && ev.Mods == ui.Cmd {
				switch ev.Key {
				case ui.KeyS:
					tb.onSave()
					return true
				case ui.KeyL:
					if tb.onQuote != nil {
						tb.onQuote()
						return true
					}
				}
			}
			return false
		},
	}
	tb.applyFileLocation()
	tb.bump()
}

// showPosition 在源码中定位；文件尚未读完时保留请求，读完后再定位。
func (tb *fileTab) showPosition(pos editor.Pos) {
	tb.position, tb.heading = &pos, ""
	setSig(tb.anchorSig, "")
	tb.applyFileLocation()
	tb.bump()
}

// showHeading 让 Markdown 链接即使从源码模式进入，也在预览中定位。
func (tb *fileTab) showHeading(heading string) {
	tb.position, tb.heading = nil, heading
	tb.applyFileLocation()
	tb.bump()
}

func (tb *fileTab) applyFileLocation() {
	if tb.loading || tb.reloading {
		return
	}
	pos, heading := tb.position, tb.heading
	tb.position, tb.heading = nil, ""
	if tb.ed == nil {
		return
	}
	if pos != nil {
		tb.setRender(false)
		setSig(tb.anchorSig, "")
		tb.ed.GoTo(*pos)
	} else if heading != "" {
		tb.setRender(true)
		if tb.anchorSig.Peek() == heading && tb.mdView != nil {
			tb.mdView.ScrollToAnchor(heading)
		} else {
			tb.anchorSig.Set(heading)
		}
	}
}

// moveTab 将标签移到原顺序的插入位置，不重建标签或切换活动文件。
func (fp *filePanel) moveTab(from, to int) {
	if from < 0 || from >= len(fp.tabs) || to < 0 || to > len(fp.tabs) ||
		to == from || to == from+1 {
		return
	}
	active := fp.tabs[fp.active]
	fp.tabs = ui.MoveItems(slices.Clone(fp.tabs), []int{from}, to)
	fp.active = slices.Index(fp.tabs, active)
	fp.syncTabs()
}

// removeTab 关闭标签。活动标签关闭后优先显示右邻，没有右邻时显示左邻。
func (fp *filePanel) removeTab(tb *fileTab) {
	i := slices.Index(fp.tabs, tb)
	if i < 0 {
		return
	}
	tb.close()
	fp.tabs = slices.Delete(fp.tabs, i, i+1)
	if i < fp.active {
		fp.active--
	}
	fp.active = max(min(fp.active, len(fp.tabs)-1), 0)
	fp.syncTabs()
}

// closeFiles 释放会话文件面板中所有标签持有的本地资源（如 PDF 查看器）。
func (ch *chat) closeFiles() {
	if ch.files == nil {
		return
	}
	for _, tb := range ch.files.tabs {
		tb.close()
	}
}

// activePath 返回当前标签的文件的绝对路径，没有标签时为空。
func (fp *filePanel) activePath() string {
	if fp.active >= 0 && fp.active < len(fp.tabs) {
		return fp.tabs[fp.active].path
	}
	return ""
}

// selectedLines 返回源码编辑器当前选中或光标所在的行号范围（从 1 开始）。
func (tb *fileTab) selectedLines() (start, end int, hasSel bool) {
	if tb.ed == nil || tb.ed.Buffer == nil {
		return 0, 0, false
	}
	sel := tb.ed.Selection()
	if sel.Empty() {
		line := tb.ed.CursorPos().Line + 1
		return line, line, false
	}
	from := tb.ed.Buffer.Pos(sel.Start())
	to := tb.ed.Buffer.Pos(sel.End())
	endLine := to.Line
	// 选区跨行且刚好落在下一行行首时，不包含该空占行。
	if to.Line > from.Line && to.Col == 0 {
		endLine--
	}
	return from.Line + 1, endLine + 1, true
}

func (a *App) quoteFileToComposer(ch *chat, tb *fileTab) {
	if tb == nil || tb.ed == nil || peekSig(tb.renderSig) || tb.gone {
		return
	}
	start, end, _ := tb.selectedLines()
	if start > 0 {
		a.quoteLinesToComposer(ch, tb.path, start, end)
	}
}

func (a *App) stepFileTab(ch *chat, delta int) {
	fp := ch.files
	if fp == nil || len(fp.tabs) < 2 {
		return
	}
	n := len(fp.tabs)
	fp.setActive((fp.active + delta%n + n) % n)
	a.syncTab(fp.tabs[fp.active])
}
