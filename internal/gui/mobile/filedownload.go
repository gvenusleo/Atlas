package mobile

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	mDownloadCacheDirName  = "atlas-downloads"
	mDownloadCacheMaxBytes = 256 << 20
	mDownloadProgressTick  = 80 * time.Millisecond
)

type fileExportAction uint8

const (
	fileExportOpen fileExportAction = iota + 1
	fileExportSave
)

// inspectorDownload 保存单个工作区检查器当前唯一在途的文件下载状态（供文件详情与文件列表共用）。
type inspectorDownload struct {
	seq      int
	active   bool
	fromList bool
	rel      string
	written  int64
	total    int64
	cancel   context.CancelFunc
	rev      *ui.Signal[int]
}

// downloadCacheCoord 串行化本地下载缓存的落盘、清理与活跃目录钉扎，
// 避免并发下载或原生打开/保存对话框读取期间误删缓存文件。
type downloadCacheCoord struct {
	mu         sync.Mutex
	pinned     map[string]int
	activeTmps map[string]struct{}
}

func (c *downloadCacheCoord) pinLocked(dir string) func() {
	if c.pinned == nil {
		c.pinned = make(map[string]int)
	}
	c.pinned[dir]++
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			if n := c.pinned[dir] - 1; n > 0 {
				c.pinned[dir] = n
			} else {
				delete(c.pinned, dir)
			}
			c.mu.Unlock()
		})
	}
}

func (c *downloadCacheCoord) isPinnedLocked(dir string) bool {
	return c.pinned[dir] > 0
}

func (fv *mobileFileView) canExport() bool {
	return fv != nil && fv.loaded && fv.stat.Mtime != 0 && fv.kind != ws.FileDir
}

func (fv *mobileFileView) isPreviewable() bool {
	if fv == nil || !fv.loaded {
		return false
	}
	if fv.kind == ws.FileImage && fv.img != nil {
		return true
	}
	return fv.kind == ws.FileText && fv.ed != nil && fv.note == ""
}

func (fv *mobileFileView) exportStat() ws.FileStat {
	if fv == nil {
		return ws.FileStat{}
	}
	if fv.dlCachedStat.Mtime != 0 {
		return fv.dlCachedStat
	}
	return fv.stat
}

func (ins *mobileInspector) isDownloadingFile(rel string) bool {
	return ins != nil && ins.dl.active && !ins.dl.fromList && ins.dl.rel == rel
}

func (ins *mobileInspector) isDownloadingList() bool {
	return ins != nil && ins.dl.active && ins.dl.fromList
}

func (ins *mobileInspector) cancelDownload() {
	if ins == nil {
		return
	}
	wasActive := ins.dl.active || ins.dl.cancel != nil
	if ins.dl.cancel != nil {
		ins.dl.cancel()
		ins.dl.cancel = nil
	}
	ins.dl.seq++
	ins.dl.active = false
	ins.dl.fromList = false
	ins.dl.rel = ""
	ins.dl.written = 0
	ins.dl.total = 0
	if wasActive && ins.dl.rev != nil {
		bump(ins.dl.rev)
	}
}

func (a *App) exportInspectorListFile(
	ch *chatSession, ins *mobileInspector, rel string, action fileExportAction,
) {
	a.startInspectorDownload(ch, ins, rel, nil, action)
}

func (a *App) exportInspectorFile(
	ch *chatSession, ins *mobileInspector, fv *mobileFileView, action fileExportAction,
) {
	if fv == nil || !fv.canExport() {
		return
	}
	a.fileActionsOpen.Set(false)
	a.startInspectorDownload(ch, ins, fv.rel, fv, action)
}

func (a *App) startInspectorDownload(
	ch *chatSession, ins *mobileInspector, rel string, fv *mobileFileView, action fileExportAction,
) {
	fromList := fv == nil
	if ch == nil || ins == nil || rel == "" || a.exportingNative.Load() {
		return
	}
	if a.current != ch || !a.inspectorOpen.Peek() || a.inspectorTab.Peek() != mInspectorFilesTab {
		return
	}
	if (fromList && ins.activeFile != "") || (!fromList && ins.activeFile != rel) {
		return
	}
	cli := a.client
	if cli == nil {
		a.showToast("未连接到桌面端")
		return
	}
	ins.cancelDownload()

	ins.dl.seq++
	seq, fgen, cgen := ins.dl.seq, ins.fileGen, a.connGen
	cwd := ins.cwd
	var stat ws.FileStat
	initialTotal := int64(-1)
	if !fromList {
		stat = fv.exportStat()
		initialTotal = stat.Size
	}
	baseName := sanitizeDownloadName(path.Base(kit.CleanWorkspaceRel(cwd, rel)))
	dlCtx, cancel := context.WithCancel(context.Background())

	ins.dl.active = true
	ins.dl.fromList = fromList
	ins.dl.rel = rel
	ins.dl.written = 0
	ins.dl.total = initialTotal
	ins.dl.cancel = cancel
	bump(ins.dl.rev)

	cacheDirFn := a.downloadCacheDir
	go func() {
		defer cancel()
		localPath, actualStat, release, err := a.prepareDownloadedFile(
			dlCtx, cli, cacheDirFn, cwd, rel, baseName, stat,
			func(written, total int64) {
				a.post(func() {
					if a.connGen != cgen || ch.inspector != ins ||
						ins.fileGen != fgen || ins.dl.seq != seq || !ins.dl.active {
						return
					}
					ins.dl.written = written
					if total >= 0 {
						ins.dl.total = total
					}
					bump(ins.dl.rev)
				})
			},
		)
		a.post(func() {
			a.finishInspectorDownload(
				ch, ins, rel, fv, baseName, action, seq, fgen, cgen,
				localPath, actualStat, release, err,
			)
		})
	}()
}

func (a *App) finishInspectorDownload(
	ch *chatSession, ins *mobileInspector, rel string, fv *mobileFileView,
	baseName string, action fileExportAction, seq, fgen, cgen int,
	localPath string, actualStat ws.FileStat, release func(), err error,
) {
	fromList := fv == nil
	owns := a.connGen == cgen && ch.inspector == ins &&
		ins.fileGen == fgen && ins.dl.seq == seq
	if owns {
		ins.dl.active = false
		ins.dl.fromList = false
		ins.dl.cancel = nil
		ins.dl.rel = ""
		bump(ins.dl.rev)
	}
	stillVisible := owns && a.current == ch && a.inspectorOpen.Peek() &&
		a.inspectorTab.Peek() == mInspectorFilesTab &&
		((fromList && ins.activeFile == "") || (!fromList && ins.activeFile == rel))
	if !stillVisible {
		if release != nil {
			release()
		}
		return
	}
	if err != nil {
		if release != nil {
			release()
		}
		if !errors.Is(err, context.Canceled) {
			a.showToast(formatDownloadError(err))
		}
		return
	}
	if actualStat.Mtime != 0 {
		targetFV := fv
		if targetFV == nil {
			targetFV = ins.fileViews[rel]
		}
		if targetFV != nil {
			targetFV.dlCachedStat = actualStat
			// 仅在详情页已加载且确定为不可预览文件时同步展示大小，避免列表导出污染未加载或错误态的 Known 缓存。
			if !fromList && targetFV.loaded && !targetFV.isPreviewable() &&
				targetFV.stat.Mtime != 0 && targetFV.stat != actualStat {
				targetFV.stat = actualStat
				bump(targetFV.rev)
			}
		}
	}
	a.dispatchExportedFile(localPath, baseName, action, release)
}

func (a *App) dispatchExportedFile(
	localPath, baseName string, action fileExportAction, release func(),
) {
	if !a.exportingNative.CompareAndSwap(false, true) {
		if release != nil {
			release()
		}
		return
	}
	openFn := a.openLocalFile
	if openFn == nil {
		openFn = mygo.Shell.OpenPath
	}
	saveFn := a.saveLocalFile
	if saveFn == nil {
		saveFn = mygo.Dialog.SaveCopy
	}
	go func() {
		var toastMsg string
		defer func() {
			if release != nil {
				release()
			}
			// 原生弹窗返回后立即解除防重入标记，避免异步回主线程前误拦截紧随其后的导出操作。
			a.exportingNative.Store(false)
			if toastMsg != "" {
				msg := toastMsg
				a.post(func() { a.showToast(msg) })
			}
		}()
		switch action {
		case fileExportOpen:
			if err := openFn(localPath); err != nil && !errors.Is(err, mygo.ErrCanceled) {
				toastMsg = "无法打开文件：" + err.Error()
			}
		case fileExportSave:
			saved, err := saveFn(localPath, baseName)
			if err != nil {
				if !errors.Is(err, mygo.ErrCanceled) {
					toastMsg = "保存文件失败：" + err.Error()
				}
				return
			}
			if saved != "" {
				toastMsg = "已保存到本机"
			}
		}
	}()
}

func (a *App) prepareDownloadedFile(
	ctx context.Context,
	cli *ws.Client,
	cacheDirFn func() (string, error),
	cwd, rel, baseName string,
	stat ws.FileStat,
	onProgress func(written, total int64),
) (string, ws.FileStat, func(), error) {
	root, err := resolveDownloadCacheRoot(cacheDirFn)
	if err != nil {
		return "", ws.FileStat{}, nil, err
	}
	a.dlCache.mu.Lock()
	if stat.Mtime != 0 {
		target := cachedDownloadPath(root, cwd, rel, baseName, stat)
		if hitCachedDownload(target, stat.Size) {
			release := a.dlCache.pinLocked(filepath.Dir(target))
			a.dlCache.mu.Unlock()
			return target, stat, release, nil
		}
	}
	tmp, err := os.CreateTemp(root, ".downloading-*")
	var tmpPath string
	if err == nil {
		tmpPath = tmp.Name()
		if a.dlCache.activeTmps == nil {
			a.dlCache.activeTmps = make(map[string]struct{})
		}
		a.dlCache.activeTmps[tmpPath] = struct{}{}
	}
	a.dlCache.mu.Unlock()
	if err != nil {
		return "", ws.FileStat{}, nil, err
	}
	cleanupTmp := true
	defer func() {
		a.dlCache.mu.Lock()
		delete(a.dlCache.activeTmps, tmpPath)
		a.dlCache.mu.Unlock()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	report := makeProgressThrottle(mDownloadProgressTick, onProgress)
	res, err := cli.DownloadWorkspaceFile(ctx, ws.DownloadWorkspaceFileRequest{
		Cwd: cwd,
		Rel: rel,
	}, tmp, report)
	closeErr := tmp.Close()
	if err != nil {
		return "", ws.FileStat{}, nil, err
	}
	if closeErr != nil {
		return "", ws.FileStat{}, nil, closeErr
	}

	finalStat := ws.FileStat{
		Mtime: cmp.Or(res.Mtime, stat.Mtime),
		Size:  res.Size,
	}
	finalPath := cachedDownloadPath(root, cwd, rel, baseName, finalStat)
	finalDir := filepath.Dir(finalPath)

	a.dlCache.mu.Lock()
	if err := os.MkdirAll(finalDir, 0o700); err != nil {
		a.dlCache.mu.Unlock()
		return "", ws.FileStat{}, nil, err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		a.dlCache.mu.Unlock()
		return "", ws.FileStat{}, nil, err
	}
	cleanupTmp = false
	release := a.dlCache.pinLocked(finalDir)
	a.pruneDownloadCacheLocked(root, mDownloadCacheMaxBytes)
	a.dlCache.mu.Unlock()
	return finalPath, finalStat, release, nil
}

func makeProgressThrottle(
	interval time.Duration, onProgress func(written, total int64),
) func(written, total int64) {
	if onProgress == nil {
		return nil
	}
	var lastReport time.Time
	return func(written, total int64) {
		now := time.Now()
		done := total >= 0 && written >= total
		if written == 0 || done || lastReport.IsZero() || now.Sub(lastReport) >= interval {
			lastReport = now
			onProgress(written, total)
		}
	}
}

func resolveDownloadCacheRoot(cacheDirFn func() (string, error)) (string, error) {
	var base string
	var err error
	if cacheDirFn != nil {
		base, err = cacheDirFn()
	} else {
		base, err = os.UserCacheDir()
		if err != nil || strings.TrimSpace(base) == "" {
			base, err = os.TempDir(), nil
		}
	}
	if err != nil {
		return "", err
	}
	root := filepath.Join(base, mDownloadCacheDirName)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return root, nil
}

func cachedDownloadPath(root, cwd, rel, baseName string, stat ws.FileStat) string {
	h := sha256.New()
	_, _ = h.Write([]byte(cwd))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(rel))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strconv.FormatInt(stat.Mtime, 10)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strconv.FormatInt(stat.Size, 10)))
	key := hex.EncodeToString(h.Sum(nil)[:16])
	return filepath.Join(root, key, baseName)
}

func sanitizeDownloadName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	return name
}

func hitCachedDownload(target string, expectedSize int64) bool {
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() || info.Size() != expectedSize {
		return false
	}
	now := time.Now()
	_ = os.Chtimes(target, now, now)
	_ = os.Chtimes(filepath.Dir(target), now, now)
	return true
}

func (a *App) pruneDownloadCacheLocked(root string, maxBytes int64) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	type cacheBucket struct {
		dir     string
		size    int64
		modTime time.Time
		busy    bool
	}
	var buckets []cacheBucket
	var total int64
	for _, e := range entries {
		if !e.IsDir() {
			if strings.HasPrefix(e.Name(), ".downloading-") {
				p := filepath.Join(root, e.Name())
				if _, active := a.dlCache.activeTmps[p]; !active {
					_ = os.Remove(p)
				}
			}
			continue
		}
		dir := filepath.Join(root, e.Name())
		b := cacheBucket{dir: dir, busy: a.dlCache.isPinnedLocked(dir)}
		if info, statErr := e.Info(); statErr == nil {
			b.modTime = info.ModTime()
		}
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			if info, infoErr := d.Info(); infoErr == nil {
				b.size += info.Size()
				if info.ModTime().After(b.modTime) {
					b.modTime = info.ModTime()
				}
			}
			return nil
		})
		total += b.size
		buckets = append(buckets, b)
	}
	if total <= maxBytes {
		return
	}
	slices.SortFunc(buckets, func(x, y cacheBucket) int {
		return x.modTime.Compare(y.modTime)
	})
	for _, b := range buckets {
		if total <= maxBytes {
			break
		}
		if b.busy {
			continue
		}
		if os.RemoveAll(b.dir) == nil {
			total -= b.size
		}
	}
}

func formatDownloadProgress(written, total, fallbackSize int64) string {
	size := total
	if size <= 0 {
		size = fallbackSize
	}
	if size > 0 {
		return fmt.Sprintf("正在下载 %s / %s", ws.FormatBytes(written), ws.FormatBytes(size))
	}
	if written > 0 {
		return fmt.Sprintf("正在下载 %s", ws.FormatBytes(written))
	}
	return "正在下载…"
}

func formatDownloadError(err error) string {
	msg := strings.TrimSpace(err.Error())
	if strings.HasPrefix(msg, "下载文件失败：") {
		return msg
	}
	return "下载文件失败：" + msg
}

func formatListDownloadProgress(cwd, rel string, written, total int64) string {
	name := path.Base(kit.CleanWorkspaceRel(cwd, rel))
	return name + " · " + formatDownloadProgress(written, total, 0)
}
