package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/gvenusleo/mygo-pdf/pdf"
)

const (
	pdfMaxBytes             = 128 << 20
	pdfMinZoom              = float32(0.5)
	pdfMaxZoom              = float32(4)
	pdfZoomStep             = float32(1.25)
	pdfOutlineDefault       = float32(220)
	pdfOutlineMin           = float32(150)
	pdfOutlineAutoExpandMax = 60
)

// errPDFTooBig 说明 PDF 文件超过了 pdfMaxBytes 内存读取上限。
var errPDFTooBig = errors.New("PDF 太大")

// isPDF 报告路径是否为 PDF 文件。
func isPDF(p string) bool { return extOf(p) == ".pdf" }

// readPDF 在后台读取 PDF 文件字节与元数据，超出 128 MiB 或非普通文件时返回提示原因。
func readPDF(p string) tabContent {
	data, stat, err := readPDFFile(p)
	content := tabContent{pdfData: data, isPDF: true, stat: stat}
	switch {
	case errors.Is(err, errPDFTooBig):
		content.note = fmt.Sprintf("%s 文件大小超过 %d MiB 限制",
			filepath.Base(p), pdfMaxBytes>>20)
	case err != nil:
		content.note = noteOf(p, err)
	}
	return content
}

func readPDFFile(p string) ([]byte, fileStat, error) {
	info, err := os.Stat(p)
	if err != nil {
		return nil, fileStat{}, err
	}
	stat := fileStat{mtime: info.ModTime(), size: info.Size()}
	if !info.Mode().IsRegular() {
		return nil, stat, fmt.Errorf("%s 不是普通文件", filepath.Base(p))
	}
	if info.Size() > pdfMaxBytes {
		return nil, stat, errPDFTooBig
	}
	file, err := os.Open(p)
	if err != nil {
		return nil, stat, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, pdfMaxBytes+1))
	if err == nil && len(data) > pdfMaxBytes {
		return nil, stat, errPDFTooBig
	}
	return data, stat, err
}

// pdfTab 保存单个 PDF 文件标签的查看器实例、导航/查找/大纲与密码解锁状态。
type pdfTab struct {
	viewer *pdf.Viewer
	ctx    context.Context
	cancel context.CancelFunc
	unsub  func()
	closed bool

	// data 仅在文档尚未成功打开时暂存不可变字节，用于密码重试，成功后立即释放。
	data              []byte
	password          string
	passwordAttempted bool
	resumePage        int // 后台挂起后恢复打开时自动跳回的原页码

	stateSig          *ui.Signal[pdf.State]
	pageEntrySig      *ui.Signal[string]
	pageField         *ui.TextInputElement
	findOpen          *ui.Signal[bool]
	findQuerySig      *ui.Signal[string]
	findField         *ui.TextInputElement
	outlineHiddenSig  *ui.Signal[bool]
	outlineWidthSig   *ui.Signal[float32]
	outlineLoadingSig *ui.Signal[bool]
	outlineSig        *ui.Signal[pdf.OutlineResult]
	outlineExpanded   *ui.Set[string]
	outlineReqID      uint64
	passwordInputSig  *ui.Signal[string]
	passwordWrongSig  *ui.Signal[bool]
}

// newPDFTab 在主线程为文件标签构造独立的 PDF 查看器；无窗口环境降级为不可预览提示。
func (a *App) newPDFTab(tb *fileTab, data []byte) (*pdfTab, string) {
	if a.win == nil {
		return nil, "当前环境不支持内置预览 PDF"
	}
	opts := pdf.Options{
		MinZoom: pdfMinZoom,
		MaxZoom: pdfMaxZoom,
		Labels:  pdf.ChineseLabels(),
		OnLink:  a.openPDFLink,
		OpenExternal: func() {
			if tb.gone {
				return
			}
			if err := mygo.Shell.OpenPath(tb.path); err != nil {
				a.showToast("打开失败：" + err.Error())
			}
		},
		CanOpenExternal: func() bool { return !tb.gone },
	}
	viewer, err := pdf.NewViewer(a.win, opts)
	if err != nil {
		return nil, noteOf(tb.path, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	pt := &pdfTab{
		viewer:            viewer,
		ctx:               ctx,
		cancel:            cancel,
		stateSig:          ui.NewSignalFunc(viewer.State(), nil),
		pageEntrySig:      ui.NewSignal(""),
		findOpen:          tb.findOpen,
		findQuerySig:      ui.NewSignal(""),
		outlineHiddenSig:  ui.NewSignal(true),
		outlineWidthSig:   ui.NewSignal(pdfOutlineDefault),
		outlineLoadingSig: ui.NewSignal(false),
		outlineSig:        ui.NewSignalFunc(pdf.OutlineResult{}, nil),
		outlineExpanded:   ui.NewSet[string](),
		passwordInputSig:  ui.NewSignal(""),
		passwordWrongSig:  ui.NewSignal(false),
	}
	pt.unsub = viewer.OnChange(pt.onStateChange)
	pt.loadBytes(data, pdf.OpenDocument, "")
	return pt, ""
}

func (a *App) openPDFLink(rawURL string) {
	if !ui.SafeToOpen(rawURL) {
		a.showToast("不支持打开这类链接：" + rawURL)
		return
	}
	if err := mygo.Shell.OpenExternal(rawURL); err != nil {
		a.showToast("打开链接失败：" + err.Error())
	}
}

func (pt *pdfTab) loadBytes(data []byte, mode pdf.LoadMode, password string) {
	if pt.closed {
		return
	}
	pt.data = data
	pt.viewer.LoadBytesWithOptions(pt.ctx, data, pdf.LoadOptions{
		Mode:     mode,
		Password: password,
	})
}

// refresh 在磁盘上的 PDF 变更后原地刷新，保留当前页码、缩放与已解锁密码。
func (pt *pdfTab) refresh(data []byte) {
	if pt.closed {
		return
	}
	pt.loadBytes(data, pdf.RefreshDocument, pt.password)
}

// close 停止查看器、取消在途任务并释放暂存字节与密码。
func (pt *pdfTab) close() {
	if pt == nil || pt.closed {
		return
	}
	pt.closed = true
	pt.data = nil
	pt.password = ""
	if pt.unsub != nil {
		pt.unsub()
		pt.unsub = nil
	}
	if pt.cancel != nil {
		pt.cancel()
	}
	if pt.viewer != nil {
		pt.viewer.Close()
	}
}

func (pt *pdfTab) onStateChange(st pdf.State) {
	if pt.closed {
		return
	}
	prev := pt.stateSig.Peek()
	if st.DisplayedGeneration != prev.DisplayedGeneration {
		pt.resetOutline()
		if st.PageCount > 0 {
			pt.data = nil
			pt.passwordAttempted = false
			pt.passwordWrongSig.Set(false)
			pt.passwordInputSig.Set("")
			if pt.resumePage > 1 {
				target := min(pt.resumePage, st.PageCount)
				pt.resumePage = 0
				pt.viewer.GoToPage(target)
			} else {
				pt.resumePage = 0
			}
		}
	}
	if st.Loading && !prev.Loading {
		pt.outlineLoadingSig.Set(false)
	}
	if !st.Loading && st.Err != nil {
		if errors.Is(st.Err, pdf.ErrPassword) {
			pt.passwordWrongSig.Set(pt.passwordAttempted)
		} else {
			// 非密码类错误不会重试原字节，及时释放以避免大文件常驻内存。
			pt.data = nil
		}
	}
	pt.stateSig.Set(st)
	if pt.pageField == nil || !pt.pageField.Focused() {
		pt.pageEntrySig.Set(pdfPageLabel(st.Page))
	}
	if !pt.outlineHiddenSig.Peek() {
		pt.requestOutline()
	}
}

func (pt *pdfTab) resetOutline() {
	pt.outlineSig.Set(pdf.OutlineResult{})
	pt.outlineReqID = 0
	pt.outlineLoadingSig.Set(false)
	pt.outlineExpanded.Clear()
}

func (pt *pdfTab) hasDocument() bool {
	return pt != nil && !pt.closed && pt.stateSig.Peek().PageCount > 0
}

func (pt *pdfTab) submitPassword() {
	if pt.closed || len(pt.data) == 0 {
		return
	}
	pwd := pt.passwordInputSig.Peek()
	pt.password = pwd
	pt.passwordAttempted = true
	pt.passwordWrongSig.Set(false)
	pt.loadBytes(pt.data, pdf.OpenDocument, pwd)
}

func (pt *pdfTab) commitPage() {
	if pt.closed {
		return
	}
	page, err := strconv.Atoi(strings.TrimSpace(pt.pageEntrySig.Peek()))
	if err != nil || !pt.viewer.GoToPage(page) {
		pt.pageEntrySig.Set(pdfPageLabel(pt.stateSig.Peek().Page))
	}
}

func (pt *pdfTab) stepPage(delta int) {
	if pt.closed {
		return
	}
	pt.viewer.GoToPage(pt.stateSig.Peek().Page + delta)
}

func (pt *pdfTab) zoomIn() {
	if pt.hasDocument() {
		pt.viewer.SetZoom(pt.stateSig.Peek().Zoom * pdfZoomStep)
	}
}

func (pt *pdfTab) zoomOut() {
	if pt.hasDocument() {
		pt.viewer.SetZoom(pt.stateSig.Peek().Zoom / pdfZoomStep)
	}
}

func (pt *pdfTab) resetZoom() {
	if pt.hasDocument() {
		pt.viewer.SetZoom(1)
	}
}

func (pt *pdfTab) openFind() {
	if !pt.hasDocument() {
		return
	}
	pt.findOpen.Set(true)
	ui.Flush()
	if pt.findField != nil && pt.findField.Valid() {
		pt.findField.Focus()
		pt.findField.SetTextSelection(0, math.MaxInt)
	}
}

func (pt *pdfTab) closeFind() {
	if pt.closed {
		return
	}
	pt.findOpen.Set(false)
	pt.viewer.ClearFind()
}

func (pt *pdfTab) toggleFind() {
	if pt.findOpen.Peek() {
		pt.closeFind()
	} else {
		pt.openFind()
	}
}

func (pt *pdfTab) find(dir pdf.FindDirection) {
	if pt.closed {
		return
	}
	if q := pt.findQuerySig.Peek(); q != "" {
		pt.viewer.Find(pt.ctx, q, dir)
	}
}

func (pt *pdfTab) toggleOutline() {
	if pt.closed {
		return
	}
	nextHidden := !pt.outlineHiddenSig.Peek()
	pt.outlineHiddenSig.Set(nextHidden)
	if !nextHidden {
		pt.requestOutline()
	}
}

func (pt *pdfTab) requestOutline() {
	st := pt.stateSig.Peek()
	if pt.closed || st.PageCount == 0 || st.Loading || pt.outlineLoadingSig.Peek() ||
		pt.outlineSig.Peek().DisplayedGeneration == st.DisplayedGeneration {
		return
	}
	id := pt.viewer.ReadOutline(pt.ctx, func(res pdf.OutlineResult) {
		if !pt.closed && res.RequestGeneration == pt.outlineReqID {
			pt.initOutlineExpanded(res.Entries)
			pt.outlineSig.Set(res)
			pt.outlineLoadingSig.Set(false)
		}
	})
	pt.outlineReqID = id
	pt.outlineLoadingSig.Set(id != 0)
}

// initOutlineExpanded 为新读取的书签树设置默认展开层级：中小型目录（总计不超过 60 条）
// 全部展开便于一眼纵览，超长目录仅默认展开顶层章以控制信噪比。
func (pt *pdfTab) initOutlineExpanded(entries []pdf.OutlineEntry) {
	pt.outlineExpanded.Clear()
	if len(entries) == 0 {
		return
	}
	maxDepth := math.MaxInt
	if countOutlineEntries(entries) > pdfOutlineAutoExpandMax {
		maxDepth = 1
	}
	pt.expandOutline(entries, "", 0, maxDepth)
}

func countOutlineEntries(entries []pdf.OutlineEntry) int {
	total := len(entries)
	for _, entry := range entries {
		total += countOutlineEntries(entry.Children)
	}
	return total
}

func (pt *pdfTab) expandOutline(entries []pdf.OutlineEntry, parent string, depth, maxDepth int) {
	if depth >= maxDepth {
		return
	}
	for i, entry := range entries {
		if len(entry.Children) == 0 {
			continue
		}
		key := parent + "/" + strconv.Itoa(i)
		pt.outlineExpanded.Add(key)
		pt.expandOutline(entry.Children, key, depth+1, maxDepth)
	}
}

type pdfOutlineRow struct {
	entry pdf.OutlineEntry
	key   string
	depth int
}

func (pt *pdfTab) outlineRows() []pdfOutlineRow {
	entries := pt.outlineSig.Get().Entries
	if len(entries) == 0 {
		return nil
	}
	return pt.flattenOutline(entries, "", 0)
}

func (pt *pdfTab) flattenOutline(
	entries []pdf.OutlineEntry, parent string, depth int,
) []pdfOutlineRow {
	rows := make([]pdfOutlineRow, 0, len(entries))
	for i, entry := range entries {
		key := parent + "/" + strconv.Itoa(i)
		rows = append(rows, pdfOutlineRow{entry: entry, key: key, depth: depth})
		if len(entry.Children) > 0 && pt.outlineExpanded.Has(key) {
			rows = append(rows, pt.flattenOutline(entry.Children, key, depth+1)...)
		}
	}
	return rows
}

func pdfPageLabel(page int) string {
	if page <= 0 {
		return ""
	}
	return strconv.Itoa(page)
}

func pdfFindMessage(st pdf.FindState) string {
	switch {
	case st.Err != nil:
		return st.Err.Error()
	case st.Searching:
		return "搜索中…"
	case st.Page > 0:
		return fmt.Sprintf("第 %d 页", st.Page)
	case st.RequestGeneration > 0:
		return "无匹配"
	default:
		return ""
	}
}

func pdfErrorMessage(p string, err error) string {
	switch {
	case errors.Is(err, pdf.ErrUnsupported), errors.Is(err, pdf.ErrLibrary):
		return "当前环境缺少 PDF 渲染组件，请在默认应用中打开"
	case errors.Is(err, pdf.ErrInvalidPDF):
		return fmt.Sprintf("%s 不是有效的 PDF 文件", filepath.Base(p))
	case errors.Is(err, pdf.ErrLimit):
		return fmt.Sprintf("%s 超出内置预览页数或大小限制", filepath.Base(p))
	default:
		return cmp.Or(noteOf(p, err), "无法打开此 PDF 文件")
	}
}
