package ws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gvenusleo/atlas/internal/workspace"
)

const (
	// FilePath 是只读工作区文件流式下载端点路径。
	FilePath = "/file"

	headerFileMtime  = "X-Atlas-File-Mtime"
	downloadChunkLen = 32 << 10
	maxErrorBodyLen  = 4 << 10
)

// DownloadWorkspaceFileRequest 描述从桌面端流式下载单个工作区文件的参数。
type DownloadWorkspaceFileRequest struct {
	Cwd string
	Rel string
}

// DownloadWorkspaceFileResult 返回流式下载完成后的文件大小与服务端修改时间（纳秒）。
type DownloadWorkspaceFileResult struct {
	Size  int64
	Mtime int64
}

type activeDownload struct {
	deviceID string
	cancel   context.CancelFunc
}

func (s *Server) authenticateRequest(r *http.Request) (string, error) {
	var deviceID string
	if s.opts.Auth != nil {
		id, err := s.opts.Auth.Authenticate(r)
		if err != nil {
			return "", err
		}
		deviceID = id
	}
	if s.opts.Authenticate != nil {
		if err := s.opts.Authenticate(r); err != nil {
			return "", err
		}
	}
	return deviceID, nil
}

func (s *Server) registerDownload(deviceID string, cancel context.CancelFunc) (func(), bool) {
	dl := &activeDownload{deviceID: deviceID, cancel: cancel}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return func() {}, false
	}
	s.downloads[dl] = struct{}{}
	s.wg.Add(1)
	s.mu.Unlock()

	unregister := func() {
		s.mu.Lock()
		delete(s.downloads, dl)
		s.mu.Unlock()
		s.wg.Done()
	}
	// 注册完成后二次确认设备未被并发撤销，消除 Authenticate 与 Revoke 的 TOCTOU 窗口。
	if s.opts.Auth != nil && !s.opts.Auth.HasDevice(deviceID) {
		unregister()
		return func() {}, false
	}
	return unregister, true
}

func (s *Server) acquireDownloadSlot(ctx context.Context) (func(), error) {
	select {
	case s.downloadSem <- struct{}{}:
		return func() { <-s.downloadSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	deviceID, err := s.authenticateRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	target, err := resolveWorkspaceFilePath(q.Get("cwd"), q.Get("rel"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	dlCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	unregister, ok := s.registerDownload(deviceID, cancel)
	if !ok {
		http.Error(w, "设备未授权或服务正在停止", http.StatusUnauthorized)
		return
	}
	defer unregister()

	release, err := s.acquireDownloadSlot(dlCtx)
	if err != nil {
		http.Error(w, "下载已取消", http.StatusServiceUnavailable)
		return
	}
	defer release()

	file, info, status, msg := openDownloadableFile(target)
	if file == nil {
		http.Error(w, msg, status)
		return
	}
	defer file.Close()

	writeDownloadHeaders(w, filepath.Base(target), info)
	streamFileResponse(dlCtx, w, file, info.Size())
}

func openDownloadableFile(target string) (*os.File, os.FileInfo, int, string) {
	// 先 Stat 拦截目录与非普通文件，再用非阻塞打开并经 file.Stat 复检，防止 FIFO/设备节点在内核态永久阻塞。
	preInfo, err := os.Stat(target)
	if err != nil {
		status, msg := mapOpenFileError(target, err)
		return nil, nil, status, msg
	}
	if preInfo.IsDir() {
		return nil, nil, http.StatusBadRequest, filepath.Base(target) + " 是目录"
	}
	if !preInfo.Mode().IsRegular() {
		return nil, nil, http.StatusBadRequest, filepath.Base(target) + " 不是普通文件"
	}
	file, err := openFileNonBlocking(target)
	if err != nil {
		status, msg := mapOpenFileError(target, err)
		return nil, nil, status, msg
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, http.StatusInternalServerError, workspace.NoteOf(target, err)
	}
	if info.IsDir() {
		_ = file.Close()
		return nil, nil, http.StatusBadRequest, filepath.Base(target) + " 是目录"
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, http.StatusBadRequest, filepath.Base(target) + " 不是普通文件"
	}
	return file, info, http.StatusOK, ""
}

func mapOpenFileError(target string, err error) (int, string) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return http.StatusNotFound, workspace.NoteOf(target, err)
	case errors.Is(err, os.ErrPermission):
		return http.StatusForbidden, workspace.NoteOf(target, err)
	default:
		return http.StatusInternalServerError, workspace.NoteOf(target, err)
	}
}

func writeDownloadHeaders(w http.ResponseWriter, name string, info os.FileInfo) {
	ctype := mime.TypeByExtension(filepath.Ext(name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	h.Set("Cache-Control", "no-store")
	h.Set(headerFileMtime, strconv.FormatInt(info.ModTime().UnixNano(), 10))
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": name}); disp != "" {
		h.Set("Content-Disposition", disp)
	}
}

func streamFileResponse(ctx context.Context, w http.ResponseWriter, file *os.File, size int64) {
	buf := make([]byte, downloadChunkLen)
	rc := http.NewResponseController(w)

	var deadlineMu sync.Mutex
	finished := false
	// 在撤销设备或停止服务触发 ctx 取消时，立即把写截止时间设为当前时刻以打断阻塞中的 Write/Flush。
	stopCancel := context.AfterFunc(ctx, func() {
		deadlineMu.Lock()
		defer deadlineMu.Unlock()
		if !finished {
			_ = rc.SetWriteDeadline(time.Now())
		}
	})
	defer func() {
		deadlineMu.Lock()
		finished = true
		deadlineMu.Unlock()
		stopCancel()
	}()

	setChunkDeadline := func() bool {
		deadlineMu.Lock()
		defer deadlineMu.Unlock()
		if ctx.Err() != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		return true
	}

	remaining := size
	for remaining > 0 {
		if ctx.Err() != nil {
			// 已写入响应头后主动中止连接，确保客户端感知下载未完成。
			panic(http.ErrAbortHandler)
		}
		chunk := buf
		if int64(len(chunk)) > remaining {
			chunk = buf[:remaining]
		}
		n, readErr := file.Read(chunk)
		if n > 0 {
			if !setChunkDeadline() {
				panic(http.ErrAbortHandler)
			}
			if _, writeErr := w.Write(chunk[:n]); writeErr != nil {
				panic(http.ErrAbortHandler)
			}
			if flushErr := rc.Flush(); flushErr != nil && !errors.Is(flushErr, http.ErrNotSupported) {
				panic(http.ErrAbortHandler)
			}
			remaining -= int64(n)
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) || remaining > 0 {
				panic(http.ErrAbortHandler)
			}
			break
		}
	}
	// 正常写完后清除写截止时间，避免污染同一 keep-alive 连接的后续请求。
	deadlineMu.Lock()
	finished = true
	_ = rc.SetWriteDeadline(time.Time{})
	deadlineMu.Unlock()
}

func (c *Client) fileDownloadURL(req DownloadWorkspaceFileRequest) (string, error) {
	u, err := url.Parse(c.endpoint)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	default:
		return "", fmt.Errorf("不支持的连接协议：%s", u.Scheme)
	}
	u.Path = FilePath
	q := url.Values{}
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		q.Set("cwd", cwd)
	}
	q.Set("rel", req.Rel)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// DownloadWorkspaceFile 经受 TLS 钉扎与 Bearer 鉴权保护的 HTTP 端点流式下载工作区文件到 dst。
// onProgress 可选，在下载过程中报告已写入字节数与总字节数（未知时 total 为 -1）。
func (c *Client) DownloadWorkspaceFile(
	ctx context.Context, req DownloadWorkspaceFileRequest, dst io.Writer,
	onProgress func(written, total int64),
) (DownloadWorkspaceFileResult, error) {
	if c.closed.Load() {
		return DownloadWorkspaceFileResult{}, cmp.Or(c.Err(), errors.New("连接已关闭"))
	}
	if strings.TrimSpace(req.Rel) == "" {
		return DownloadWorkspaceFileResult{}, errors.New("文件路径不能为空")
	}
	rawURL, err := c.fileDownloadURL(req)
	if err != nil {
		return DownloadWorkspaceFileResult{}, err
	}

	dlCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopWatch := context.AfterFunc(c.ctx, cancel)
	defer stopWatch()

	httpReq, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return DownloadWorkspaceFileResult{}, err
	}
	if tok := strings.TrimSpace(c.opts.Token); tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if c.closed.Load() {
			if c.httpCleanup != nil {
				c.httpCleanup()
			}
			return DownloadWorkspaceFileResult{}, cmp.Or(c.Err(), err)
		}
		return DownloadWorkspaceFileResult{}, err
	}
	defer func() {
		_ = resp.Body.Close()
		if c.closed.Load() && c.httpCleanup != nil {
			c.httpCleanup()
		}
	}()

	if resp.StatusCode == http.StatusUnauthorized {
		return DownloadWorkspaceFileResult{}, ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyLen))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return DownloadWorkspaceFileResult{}, fmt.Errorf("下载文件失败：%s", msg)
	}

	total := resp.ContentLength
	mtime, _ := strconv.ParseInt(resp.Header.Get(headerFileMtime), 10, 64)
	written, err := copyWithProgress(dst, resp.Body, total, onProgress)
	if err != nil {
		return DownloadWorkspaceFileResult{}, err
	}
	if total >= 0 && written != total {
		return DownloadWorkspaceFileResult{}, io.ErrUnexpectedEOF
	}
	return DownloadWorkspaceFileResult{Size: written, Mtime: mtime}, nil
}

func copyWithProgress(
	dst io.Writer, src io.Reader, total int64, onProgress func(written, total int64),
) (int64, error) {
	buf := make([]byte, downloadChunkLen)
	var written int64
	if onProgress != nil {
		onProgress(0, total)
	}
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			nw, writeErr := dst.Write(buf[:n])
			written += int64(nw)
			if writeErr != nil {
				return written, writeErr
			}
			if nw != n {
				return written, io.ErrShortWrite
			}
			if onProgress != nil {
				onProgress(written, total)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return written, nil
			}
			return written, readErr
		}
	}
}
