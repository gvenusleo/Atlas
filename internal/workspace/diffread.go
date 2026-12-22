package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/shellenv"
)

// DiffContentKind 是单个文件差异区的渲染形态。
type DiffContentKind uint8

const (
	DiffViewText  DiffContentKind = iota // 正常文本对比
	DiffViewImage                        // 图片新旧预览对比
	DiffViewInfo                         // 纯重命名、权限变更、符号链接或子模块
	DiffViewNote                         // 大文件按需加载、二进制或读取错误提示
)

// DiffFlag 标出工作区新侧需要告警高亮的冲突行区间（0 起始闭区间）。
type DiffFlag struct {
	First int `json:"first"`
	Last  int `json:"last"`
}

// DiffImageData 保存单侧变更图片的传输编码字节或本地原始字节与尺寸信息。
type DiffImageData struct {
	Data        string `json:"data,omitempty"` // 远程模式：服务端缩放编码后的 base64 字节
	Width       int    `json:"width,omitzero"`
	Height      int    `json:"height,omitzero"`
	Size        int64  `json:"size,omitzero"`
	Raw         []byte `json:"-"` // 本地模式：原始图片字节，避免桌面端二次编解码与有损压缩
	RestorePath string `json:"-"` // 桌面本地使用，远程不序列化
}

// DiffData 是 ReadChange 返回的结构化差异结果，同时服务桌面端与远程 WS。
type DiffData struct {
	Unchanged   bool            `json:"unchanged,omitzero"`
	Fingerprint string          `json:"fingerprint,omitempty"`
	Kind        DiffContentKind `json:"kind,omitzero"`
	Before      string          `json:"before,omitempty"`
	After       string          `json:"after,omitempty"`
	Flags       []DiffFlag      `json:"flags,omitempty"`
	OldImg      *DiffImageData  `json:"oldImg,omitempty"`
	NewImg      *DiffImageData  `json:"newImg,omitempty"`
	Title       string          `json:"title,omitempty"`
	Detail      string          `json:"detail,omitempty"`
	CanForce    bool            `json:"canForce,omitzero"`
}

// ReadChange 读取单个变更文件的远程对比数据：图片按 maxEdge 预缩放并编码为 base64；
// 服务端会现场复算当前工作区指纹（图片同时纳入 maxEdge），与 knownFingerprint 一致且非强制时返回 Unchanged。
func ReadChange(
	ctx context.Context, cwd string, c FileChange, force bool, maxEdge int,
	knownFingerprint string,
) DiffData {
	edge := ClampImageEdge(maxEdge)
	return readChange(ctx, cwd, c, force, edge, knownFingerprint, true)
}

// ReadChangeRaw 读取单个变更文件的本地对比数据：图片保留原始字节（Raw），
// 供桌面端直接单次解码位图，避免无谓的重编码与 base64 膨胀。
func ReadChangeRaw(
	ctx context.Context, cwd string, c FileChange, force bool, knownFingerprint string,
) DiffData {
	return readChange(ctx, cwd, c, force, 0, knownFingerprint, false)
}

func liveChangeFingerprint(cwd string, c FileChange, edge int, encodeImages bool) string {
	var size, mtime int64
	if c.NewRef == RefWorktree {
		if info, err := os.Lstat(filepath.Join(cwd, c.Path)); err == nil {
			size = info.Size()
			mtime = info.ModTime().UnixNano()
		}
	}
	fp := formatChangeFingerprint(c, size, mtime)
	if encodeImages && IsRaster(c.Path) {
		fp = fmt.Sprintf("%s|e%d", fp, edge)
	}
	return fp
}

func readChange(
	ctx context.Context, cwd string, c FileChange, force bool, maxEdge int,
	knownFingerprint string, encodeImages bool,
) DiffData {
	liveFP := liveChangeFingerprint(cwd, c, maxEdge, encodeImages)
	if knownFingerprint != "" && !force && knownFingerprint == liveFP {
		return DiffData{Unchanged: true, Fingerprint: liveFP}
	}
	ctx, cancel := withGitTimeout(ctx)
	defer cancel()
	repoDir := filepath.Join(cwd, c.Repo)
	if c.Kind == ChangeConflict && (c.OldRef == RefIndex || c.NewRef == RefIndex) {
		return DiffData{
			Fingerprint: liveFP,
			Kind:        DiffViewInfo,
			Title:       "文件存在合并冲突",
			Detail:      "暂存区没有可用的合并结果，请在「未提交的更改」中查看冲突内容",
		}
	}
	if c.NewRef == RefWorktree {
		if info, err := os.Lstat(filepath.Join(cwd, c.Path)); err == nil {
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				c.NewMode = "120000"
			case !info.Mode().IsRegular():
				return DiffData{
					Fingerprint: liveFP,
					Kind:        DiffViewNote,
					Title:       "不支持对比此类型文件",
					Detail:      "该路径不是普通文件（如管道、套接字或目录）",
				}
			}
		}
	}
	var out DiffData
	switch {
	case c.OldMode == "160000" || c.NewMode == "160000":
		out = readSubmoduleChange(c)
	case c.OldMode == "120000" || c.NewMode == "120000":
		out = readSymlinkChange(ctx, cwd, repoDir, c)
	case IsRaster(c.Path):
		out = readImageChange(ctx, cwd, repoDir, c, maxEdge, encodeImages)
	default:
		out = readTextChange(ctx, cwd, repoDir, c, force)
	}
	out.Fingerprint = liveFP
	return out
}

func readSubmoduleChange(c FileChange) DiffData {
	oldShort, newShort := shortHash(c.OldHash), shortHash(c.NewHash)
	switch c.Kind {
	case ChangeAdded:
		return DiffData{
			Kind:   DiffViewInfo,
			Title:  "新增子模块",
			Detail: fmt.Sprintf("子模块指向提交 %s", newShort),
		}
	case ChangeDeleted:
		return DiffData{
			Kind:   DiffViewInfo,
			Title:  "删除子模块",
			Detail: fmt.Sprintf("原指向提交 %s", oldShort),
		}
	default:
		detail := fmt.Sprintf("提交指针由 %s 变更为 %s", oldShort, newShort)
		if oldShort == newShort && oldShort != "" {
			detail = fmt.Sprintf("子模块 %s 工作区存在未提交改动", oldShort)
		}
		return DiffData{Kind: DiffViewInfo, Title: "子模块变更", Detail: detail}
	}
}

func shortHash(h string) string {
	if strings.Trim(h, "0") == "" {
		return "无"
	}
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func readSymlinkChange(ctx context.Context, cwd, repoDir string, c FileChange) DiffData {
	readTarget := func(mode, ref, repoPath, workPath string) string {
		if ref == "" || mode != "120000" {
			return ""
		}
		if ref == RefWorktree {
			target, err := os.Readlink(filepath.Join(cwd, workPath))
			if err != nil {
				return ""
			}
			return target
		}
		if sz, ok := GitRefSize(ctx, repoDir, ref, repoPath); ok && sz > 4096 {
			return ""
		}
		out, err := ReadGitRefBytesLimit(ctx, repoDir, ref, repoPath, 4096)
		if err != nil {
			return ""
		}
		return string(out)
	}
	oldIsLink, newIsLink := c.OldMode == "120000", c.NewMode == "120000"
	oldTarget := readTarget(c.OldMode, c.OldRef, c.Orig, c.Path)
	newTarget := readTarget(c.NewMode, c.NewRef, c.RepoPath, c.Path)
	switch {
	case !oldIsLink && newIsLink && c.OldRef != "":
		return DiffData{
			Kind:   DiffViewInfo,
			Title:  "文件类型变更为符号链接",
			Detail: "由普通文件变为指向 " + newTarget + " 的符号链接",
		}
	case oldIsLink && !newIsLink && c.NewRef != "":
		return DiffData{
			Kind:   DiffViewInfo,
			Title:  "符号链接变更为普通文件",
			Detail: "原指向 " + oldTarget + "，现已替换为普通文件",
		}
	case c.Kind == ChangeAdded || !oldIsLink:
		return DiffData{Kind: DiffViewInfo, Title: "新增符号链接", Detail: "指向 " + newTarget}
	case c.Kind == ChangeDeleted || !newIsLink:
		return DiffData{Kind: DiffViewInfo, Title: "删除符号链接", Detail: "原指向 " + oldTarget}
	default:
		return DiffData{
			Kind:   DiffViewInfo,
			Title:  "符号链接变更",
			Detail: fmt.Sprintf("目标由 %s 变更为 %s", oldTarget, newTarget),
		}
	}
}

func readImageChange(
	ctx context.Context, cwd, repoDir string, c FileChange, maxEdge int, encode bool,
) DiffData {
	var oldImg, newImg *DiffImageData
	if c.OldRef != "" {
		img, note := loadSideImage(ctx, cwd, repoDir, c.OldRef, c.Orig, c.Path, maxEdge, encode)
		if note != "" {
			return DiffData{Kind: DiffViewNote, Title: "无法预览旧版本图片", Detail: note}
		}
		oldImg = img
	}
	if c.NewRef != "" {
		img, note := loadSideImage(ctx, cwd, repoDir, c.NewRef, c.RepoPath, c.Path, maxEdge, encode)
		if note != "" {
			return DiffData{Kind: DiffViewNote, Title: "无法预览图片", Detail: note}
		}
		newImg = img
	}
	if oldImg == nil && newImg == nil {
		return DiffData{Kind: DiffViewNote, Title: "无法预览图片", Detail: "未读取到有效的图片内容"}
	}
	return DiffData{Kind: DiffViewImage, OldImg: oldImg, NewImg: newImg}
}

func loadSideImage(
	ctx context.Context, cwd, repoDir, ref, repoPath, rel string, maxEdge int, encode bool,
) (*DiffImageData, string) {
	data, restorePath, note := readSideImageBytes(ctx, cwd, repoDir, ref, repoPath, rel)
	if note != "" {
		return nil, note
	}
	if !encode {
		return &DiffImageData{
			Raw:         data,
			Size:        int64(len(data)),
			RestorePath: restorePath,
		}, ""
	}
	encoded, w, h, err := imaging.FitPreview(data, ClampImageEdge(maxEdge))
	if err != nil {
		return nil, err.Error()
	}
	return &DiffImageData{
		Data:        base64.StdEncoding.EncodeToString(encoded),
		Width:       w,
		Height:      h,
		Size:        int64(len(data)),
		RestorePath: restorePath,
	}, ""
}

func readSideImageBytes(
	ctx context.Context, cwd, repoDir, ref, repoPath, rel string,
) (data []byte, restorePath, note string) {
	if ref == RefWorktree {
		p := filepath.Join(cwd, rel)
		info, statErr := os.Lstat(p)
		if statErr != nil {
			return nil, "", NoteOf(p, statErr)
		}
		if !info.Mode().IsRegular() {
			return nil, "", "不是普通图片文件"
		}
		if info.Size() > ImageMaxBytes {
			return nil, "", fmt.Sprintf("图片大小超过 %d MiB 限制", ImageMaxBytes>>20)
		}
		file, err := os.Open(p)
		if err != nil {
			return nil, "", NoteOf(p, err)
		}
		defer file.Close()
		data, err = ReadImageData(file)
		if errors.Is(err, ErrImageTooBig) {
			return nil, "", fmt.Sprintf("图片大小超过 %d MiB 限制", ImageMaxBytes>>20)
		}
		if err != nil {
			return nil, "", NoteOf(p, err)
		}
		return data, p, ""
	}
	if sz, ok := GitRefSize(ctx, repoDir, ref, repoPath); ok && sz > ImageMaxBytes {
		return nil, "", fmt.Sprintf("图片大小超过 %d MiB 限制", ImageMaxBytes>>20)
	}
	data, err := ReadGitRefBytesLimit(ctx, repoDir, ref, repoPath, ImageMaxBytes)
	if errors.Is(err, errRefTooBig) {
		return nil, "", fmt.Sprintf("图片大小超过 %d MiB 限制", ImageMaxBytes>>20)
	}
	if err != nil {
		return nil, "", GitError(err)
	}
	return data, "", ""
}

func readTextChange(
	ctx context.Context, cwd, repoDir string, c FileChange, force bool,
) DiffData {
	limit := int64(DiffSoftBytes)
	if force {
		limit = DiffMaxBytes
	}
	before, note := readTextSide(ctx, cwd, repoDir, c.OldRef, c.Orig, c.Path, limit)
	if note != nil {
		return *note
	}
	after, note := readTextSide(ctx, cwd, repoDir, c.NewRef, c.RepoPath, c.Path, limit)
	if note != nil {
		return *note
	}
	if before == after && c.OldRef != "" && c.NewRef != "" {
		return metadataOnlyInfo(c)
	}
	var flags []DiffFlag
	if c.Kind == ChangeConflict && c.NewRef == RefWorktree {
		flags = ConflictFlags(after)
	}
	return DiffData{Kind: DiffViewText, Before: before, After: after, Flags: flags}
}

// ConflictFlags 扫描工作区文件中的 Git 合并冲突标记区间。
func ConflictFlags(text string) []DiffFlag {
	var flags []DiffFlag
	start := -1
	lineNo := 0
	for line := range strings.SplitSeq(text, "\n") {
		switch {
		case strings.HasPrefix(line, "<<<<<<<"):
			if start >= 0 {
				flags = append(flags, DiffFlag{First: start, Last: start})
			}
			start = lineNo
		case start >= 0 && strings.HasPrefix(line, ">>>>>>>"):
			flags = append(flags, DiffFlag{First: start, Last: lineNo})
			start = -1
		}
		lineNo++
	}
	if start >= 0 {
		flags = append(flags, DiffFlag{First: start, Last: start})
	}
	return flags
}

func readTextSide(
	ctx context.Context, cwd, repoDir, ref, repoPath, rel string, limit int64,
) (string, *DiffData) {
	if ref == "" {
		return "", nil
	}
	var (
		data []byte
		err  error
	)
	if ref == RefWorktree {
		p := filepath.Join(cwd, rel)
		info, statErr := os.Lstat(p)
		if statErr != nil {
			return "", &DiffData{
				Kind: DiffViewNote, Title: "无法读取文件", Detail: NoteOf(p, statErr),
			}
		}
		if !info.Mode().IsRegular() {
			return "", &DiffData{
				Kind:   DiffViewNote,
				Title:  "不支持对比此类型文件",
				Detail: "该路径不是普通文件",
			}
		}
		if note := checkSizeLimit(info.Size(), limit); note != nil {
			return "", note
		}
		file, openErr := os.Open(p)
		if openErr != nil {
			return "", &DiffData{
				Kind: DiffViewNote, Title: "无法读取文件", Detail: NoteOf(p, openErr),
			}
		}
		data, err = io.ReadAll(io.LimitReader(file, limit+1))
		_ = file.Close()
		if err != nil {
			return "", &DiffData{
				Kind: DiffViewNote, Title: "无法读取文件", Detail: NoteOf(p, err),
			}
		}
		if note := checkSizeLimit(int64(len(data)), limit); note != nil {
			return "", note
		}
	} else {
		if sz, ok := GitRefSize(ctx, repoDir, ref, repoPath); ok {
			if note := checkSizeLimit(sz, limit); note != nil {
				return "", note
			}
		}
		data, err = ReadGitRefBytesLimit(ctx, repoDir, ref, repoPath, limit)
		if errors.Is(err, errRefTooBig) {
			return "", checkSizeLimit(limit+1, limit)
		}
		if err != nil {
			return "", &DiffData{
				Kind: DiffViewNote, Title: "无法读取历史版本", Detail: GitError(err),
			}
		}
		if note := checkSizeLimit(int64(len(data)), limit); note != nil {
			return "", note
		}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "", &DiffData{
			Kind:   DiffViewNote,
			Title:  "二进制或非 UTF-8 文件",
			Detail: fmt.Sprintf("文件大小 %s，不支持文本对比", FormatBytes(int64(len(data)))),
		}
	}
	return string(data), nil
}

func checkSizeLimit(size, limit int64) *DiffData {
	if size > DiffMaxBytes {
		return &DiffData{
			Kind:  DiffViewNote,
			Title: "文件过大，不显示对比",
			Detail: fmt.Sprintf("文件大小 %s，超过 %d MiB 上限",
				FormatBytes(size), DiffMaxBytes>>20),
		}
	}
	if size > limit {
		return &DiffData{
			Kind:     DiffViewNote,
			Title:    "文件较大，已暂缓自动对比",
			Detail:   fmt.Sprintf("文件大小 %s，大文件直接渲染可能影响流畅度", FormatBytes(size)),
			CanForce: true,
		}
	}
	return nil
}

func metadataOnlyInfo(c FileChange) DiffData {
	var parts []string
	if c.Kind == ChangeRenamed && c.OrigRel != "" {
		parts = append(parts, fmt.Sprintf("已由 %s 重命名为 %s，文本内容无变化", c.OrigRel, c.Path))
	}
	if c.OldMode != "" && c.NewMode != "" && c.OldMode != c.NewMode {
		parts = append(parts, fmt.Sprintf("文件权限由 %s 变更为 %s",
			ShortMode(c.OldMode), ShortMode(c.NewMode)))
	}
	if len(parts) == 0 {
		return DiffData{Kind: DiffViewInfo, Title: "没有文本差异", Detail: "文件前后文本内容一致"}
	}
	title := "仅文件属性变更"
	if c.Kind == ChangeRenamed {
		title = "纯重命名，内容无变化"
	}
	return DiffData{Kind: DiffViewInfo, Title: title, Detail: strings.Join(parts, "；")}
}

var errRefTooBig = errors.New("git 对象超过大小上限")

func validGitRef(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "-") {
		return false
	}
	for i := range len(ref) {
		b := ref[i]
		if b < 0x20 || b == 0x7f || b == ':' {
			return false
		}
	}
	return true
}

func gitRefSpec(ref, repoPath string) (string, error) {
	if strings.ContainsRune(repoPath, 0) {
		return "", errors.New("无效的文件路径")
	}
	if ref == RefIndex {
		return ":0:" + repoPath, nil
	}
	if !validGitRef(ref) {
		return "", errors.New("无效的 git 引用")
	}
	return ref + ":" + repoPath, nil
}

// ReadGitRefBytes 从指定 git ref（或暂存区 RefIndex）读取文件原始字节（默认上限 DiffMaxBytes）。
func ReadGitRefBytes(ctx context.Context, repoDir, ref, repoPath string) ([]byte, error) {
	return ReadGitRefBytesLimit(ctx, repoDir, ref, repoPath, DiffMaxBytes)
}

// ReadGitRefBytesLimit 以 cat-file blob 安全读取指定 git 对象并限制最大字节数，避免参数注入与 OOM。
func ReadGitRefBytesLimit(
	ctx context.Context, repoDir, ref, repoPath string, limit int64,
) ([]byte, error) {
	spec, err := gitRefSpec(ref, repoPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(
		ctx, "git", "-C", repoDir, "cat-file", "blob", "--end-of-options", spec,
	)
	cmd.Env = append(shellenv.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	if int64(len(data)) > limit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errRefTooBig
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, waitErr
	}
	return data, nil
}

// GitRefSize 查询 git 对象字节数，提前拦截超大二进制文件。
func GitRefSize(ctx context.Context, repoDir, ref, repoPath string) (int64, bool) {
	spec, err := gitRefSpec(ref, repoPath)
	if err != nil {
		return 0, false
	}
	out, err := GitOut(ctx, repoDir, "cat-file", "-s", "--end-of-options", spec)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return n, err == nil
}
