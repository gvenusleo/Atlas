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

// downloadCacheCoord 串行化本地下载缓存的落盘、清理与活跃目录钉扎，
// 避免并发下载或原生打开/保存对话框读取期间误删缓存文件。
type downloadCacheCoord struct {
	mu     sync.Mutex
	pinned map[string]int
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

func (fv *mobileFileView) cancelDownload() {
	if fv == nil {
		return
	}
	wasActive := fv.dlActive || fv.dlCancel != nil
	if fv.dlCancel != nil {
		fv.dlCancel()
		fv.dlCancel = nil
	}
	fv.dlSeq++
	fv.dlActive = false
	fv.dlAction = 0
	fv.dlWritten = 0
	fv.dlTotal = 0
	if wasActive && fv.dlRev != nil {
		bump(fv.dlRev)
	}
}

func (a *App) exportInspectorFile(
	ch *chatSession, ins *mobileInspector, fv *mobileFileView, action fileExportAction,
) {
	if ch == nil || ins == nil || fv == nil || !fv.canExport() || a.exportingNative.Load() {
		return
	}
	cli := a.client
	if cli == nil {
		a.showToast("未连接到桌面端")
		return
	}
	a.fileActionsOpen.Set(false)
	fv.cancelDownload()

	fv.dlSeq++
	seq, fgen, cgen := fv.dlSeq, ins.fileGen, a.connGen
	cwd, rel, stat := ins.cwd, fv.rel, fv.exportStat()
	baseName := sanitizeDownloadName(path.Base(strings.ReplaceAll(rel, "\\", "/")))
	dlCtx, cancel := context.WithCancel(context.Background())

	fv.dlActive = true
	fv.dlAction = action
	fv.dlWritten = 0
	fv.dlTotal = stat.Size
	fv.dlCancel = cancel
	bump(fv.dlRev)

	cacheDirFn := a.downloadCacheDir
	go func() {
		defer cancel()
		localPath, actualStat, release, err := a.prepareDownloadedFile(
			dlCtx, cli, cacheDirFn, cwd, rel, baseName, stat,
			func(written, total int64) {
				a.post(func() {
					if a.connGen != cgen || ch.inspector != ins ||
						ins.fileGen != fgen || fv.dlSeq != seq || !fv.dlActive {
						return
					}
					fv.dlWritten = written
					if total >= 0 {
						fv.dlTotal = total
					}
					bump(fv.dlRev)
				})
			},
		)
		a.post(func() {
			stale := a.connGen != cgen || ch.inspector != ins ||
				ins.fileGen != fgen || fv.dlSeq != seq ||
				!a.inspectorOpen.Peek() || ins.activeFile != fv.rel
			if stale {
				if release != nil {
					release()
				}
				return
			}
			fv.dlActive = false
			fv.dlCancel = nil
			fv.dlAction = 0
			bump(fv.dlRev)
			if err != nil {
				if release != nil {
					release()
				}
				if !errors.Is(err, context.Canceled) {
					a.showToast("下载文件失败：" + err.Error())
				}
				return
			}
			if actualStat.Mtime != 0 {
				fv.dlCachedStat = actualStat
				if !fv.isPreviewable() && fv.stat != actualStat {
					fv.stat = actualStat
					bump(fv.rev)
				}
			}
			a.dispatchExportedFile(localPath, baseName, action, release)
		})
	}()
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
	target := cachedDownloadPath(root, cwd, rel, baseName, stat)

	a.dlCache.mu.Lock()
	if hitCachedDownload(target, stat.Size) {
		release := a.dlCache.pinLocked(filepath.Dir(target))
		a.dlCache.mu.Unlock()
		return target, stat, release, nil
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		a.dlCache.mu.Unlock()
		return "", ws.FileStat{}, nil, err
	}
	tmp, err := os.CreateTemp(dir, ".downloading-*")
	a.dlCache.mu.Unlock()
	if err != nil {
		return "", ws.FileStat{}, nil, err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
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
			if strings.HasPrefix(d.Name(), ".downloading-") {
				b.busy = true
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
