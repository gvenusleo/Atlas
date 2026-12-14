package gui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/imaging"
)

// diffContentKind 是单个文件差异区的渲染形态。
type diffContentKind uint8

const (
	diffViewText  diffContentKind = iota // 正常文本或忽略空白补丁对比
	diffViewImage                        // 图片新旧预览对比
	diffViewInfo                         // 纯重命名、权限变更、符号链接、子模块或忽略空白无差异
	diffViewNote                         // 大文件按需加载、二进制或读取错误提示
)

// changeImage 保存图片对比里单侧的解码结果与尺寸信息。
type changeImage struct {
	src           ui.ImageSource
	width, height int
	size          int64
	restorePath   string // 工作区侧记录原文件路径，用于显示后释放 CPU 像素缓冲
}

// changeData 是 readChange 返回的结构化结果，供 changeView 直接消费。
type changeData struct {
	kind     diffContentKind
	before   string
	after    string
	patch    *editor.FilePatch
	oldLines []int // SetPatch 模式下缓冲区行号到原文件 0 基行号的映射
	newLines []int // SetPatch 模式下缓冲区行号到新文件 0 基行号的映射
	oldImg   *changeImage
	newImg   *changeImage
	title    string
	detail   string
	canForce bool // 超软上限（1 MiB）但未超硬上限（10 MiB），允许用户手动强制加载
	wsNoDiff bool // 忽略空白后无差异，可提供一键关闭忽略空白入口
}

// readChange 按当前比较范围与选项读取单个变更文件的对比数据。
func readChange(cwd string, c fileChange, ignoreWS, force bool) changeData {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	repoDir := filepath.Join(cwd, c.repo)
	if c.kind == changeConflict && (c.oldRef == refIndex || c.newRef == refIndex) {
		return changeData{
			kind:   diffViewInfo,
			title:  "文件存在合并冲突",
			detail: "暂存区没有可用的合并结果，请在「未提交的更改」中查看冲突内容",
		}
	}
	if c.newRef == refWorktree {
		if info, err := os.Lstat(filepath.Join(cwd, c.path)); err == nil {
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				c.newMode = "120000"
			case !info.Mode().IsRegular():
				return changeData{
					kind:   diffViewNote,
					title:  "不支持对比此类型文件",
					detail: "该路径不是普通文件（如管道、套接字或目录）",
				}
			}
		}
	}
	if c.oldMode == "160000" || c.newMode == "160000" {
		return readSubmoduleChange(c)
	}
	if c.oldMode == "120000" || c.newMode == "120000" {
		return readSymlinkChange(ctx, cwd, repoDir, c)
	}
	if isRaster(c.path) {
		return readImageChange(ctx, cwd, repoDir, c)
	}
	return readTextChange(ctx, cwd, repoDir, c, ignoreWS, force)
}

func readSubmoduleChange(c fileChange) changeData {
	oldShort, newShort := shortHash(c.oldHash), shortHash(c.newHash)
	switch c.kind {
	case changeAdded:
		return changeData{
			kind:   diffViewInfo,
			title:  "新增子模块",
			detail: fmt.Sprintf("子模块指向提交 %s", newShort),
		}
	case changeDeleted:
		return changeData{
			kind:   diffViewInfo,
			title:  "删除子模块",
			detail: fmt.Sprintf("原指向提交 %s", oldShort),
		}
	default:
		detail := fmt.Sprintf("提交指针由 %s 变更为 %s", oldShort, newShort)
		if oldShort == newShort && oldShort != "" {
			detail = fmt.Sprintf("子模块 %s 工作区存在未提交改动", oldShort)
		}
		return changeData{kind: diffViewInfo, title: "子模块变更", detail: detail}
	}
}

func shortHash(h string) string {
	h = strings.TrimLeft(h, "0")
	if h == "" {
		return "无"
	}
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func readSymlinkChange(ctx context.Context, cwd, repoDir string, c fileChange) changeData {
	readTarget := func(mode, ref, repoPath, workPath string) string {
		if ref == "" || mode != "120000" {
			return ""
		}
		if ref == refWorktree {
			target, err := os.Readlink(filepath.Join(cwd, workPath))
			if err != nil {
				return ""
			}
			return target
		}
		if sz, ok := gitRefSize(ctx, repoDir, ref, repoPath); ok && sz > 4096 {
			return ""
		}
		out, err := readGitRefBytes(ctx, repoDir, ref, repoPath)
		if err != nil {
			return ""
		}
		return string(out)
	}
	oldIsLink, newIsLink := c.oldMode == "120000", c.newMode == "120000"
	oldTarget := readTarget(c.oldMode, c.oldRef, c.orig, c.path)
	newTarget := readTarget(c.newMode, c.newRef, c.repoPath, c.path)
	switch {
	case !oldIsLink && newIsLink && c.oldRef != "":
		return changeData{
			kind:   diffViewInfo,
			title:  "文件类型变更为符号链接",
			detail: "由普通文件变为指向 " + newTarget + " 的符号链接",
		}
	case oldIsLink && !newIsLink && c.newRef != "":
		return changeData{
			kind:   diffViewInfo,
			title:  "符号链接变更为普通文件",
			detail: "原指向 " + oldTarget + "，现已替换为普通文件",
		}
	case c.kind == changeAdded || !oldIsLink:
		return changeData{kind: diffViewInfo, title: "新增符号链接", detail: "指向 " + newTarget}
	case c.kind == changeDeleted || !newIsLink:
		return changeData{kind: diffViewInfo, title: "删除符号链接", detail: "原指向 " + oldTarget}
	default:
		return changeData{
			kind:   diffViewInfo,
			title:  "符号链接变更",
			detail: fmt.Sprintf("目标由 %s 变更为 %s", oldTarget, newTarget),
		}
	}
}

func readImageChange(ctx context.Context, cwd, repoDir string, c fileChange) changeData {
	var oldImg, newImg *changeImage
	if c.oldRef != "" {
		img, note := loadSideImage(ctx, cwd, repoDir, c.oldRef, c.orig, c.path)
		if note != "" {
			return changeData{kind: diffViewNote, title: "无法预览旧版本图片", detail: note}
		}
		oldImg = img
	}
	if c.newRef != "" {
		img, note := loadSideImage(ctx, cwd, repoDir, c.newRef, c.repoPath, c.path)
		if note != "" {
			return changeData{kind: diffViewNote, title: "无法预览图片", detail: note}
		}
		newImg = img
	}
	if oldImg == nil && newImg == nil {
		return changeData{kind: diffViewNote, title: "无法预览图片", detail: "未读取到有效的图片内容"}
	}
	return changeData{kind: diffViewImage, oldImg: oldImg, newImg: newImg}
}

func loadSideImage(
	ctx context.Context, cwd, repoDir, ref, repoPath, rel string,
) (*changeImage, string) {
	var data []byte
	var err error
	var restorePath string
	if ref == refWorktree {
		p := filepath.Join(cwd, rel)
		info, statErr := os.Lstat(p)
		if statErr != nil {
			return nil, noteOf(p, statErr)
		}
		if !info.Mode().IsRegular() {
			return nil, "不是普通图片文件"
		}
		if info.Size() > imageMaxBytes {
			return nil, fmt.Sprintf("图片大小超过 %d MiB 限制", imageMaxBytes>>20)
		}
		data, err = os.ReadFile(p)
		restorePath = p
	} else {
		if sz, ok := gitRefSize(ctx, repoDir, ref, repoPath); ok && sz > imageMaxBytes {
			return nil, fmt.Sprintf("图片大小超过 %d MiB 限制", imageMaxBytes>>20)
		}
		data, err = readGitRefBytes(ctx, repoDir, ref, repoPath)
	}
	if err != nil {
		return nil, gitError(err)
	}
	if len(data) > imageMaxBytes {
		return nil, fmt.Sprintf("图片大小超过 %d MiB 限制", imageMaxBytes>>20)
	}
	bmp, err := imaging.Decode(data, imageEdge)
	if err != nil {
		return nil, err.Error()
	}
	b := bmp.Bounds()
	w, h := b.Dx(), b.Dy()
	// 优先展示原始像素尺寸，同时沿用 EXIF 转正后的横纵方向。
	if cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(data)); cfgErr == nil &&
		cfg.Width > 0 && cfg.Height > 0 {
		w, h = cfg.Width, cfg.Height
		if (w > h) != (b.Dx() > b.Dy()) {
			w, h = h, w
		}
	}
	return &changeImage{
		src:         ui.NewBitmap(bmp),
		width:       w,
		height:      h,
		size:        int64(len(data)),
		restorePath: restorePath,
	}, ""
}

func readTextChange(
	ctx context.Context, cwd, repoDir string, c fileChange, ignoreWS, force bool,
) changeData {
	limit := int64(diffSoftBytes)
	if force {
		limit = diffMaxBytes
	}
	before, note := readTextSide(ctx, cwd, repoDir, c.oldRef, c.orig, c.path, limit)
	if note != nil {
		return *note
	}
	after, note := readTextSide(ctx, cwd, repoDir, c.newRef, c.repoPath, c.path, limit)
	if note != nil {
		return *note
	}
	if before == after && c.oldRef != "" && c.newRef != "" {
		return metadataOnlyInfo(c)
	}
	if ignoreWS && c.oldRef != "" && c.newRef != "" {
		return readIgnoreWhitespaceChange(ctx, repoDir, c, before, after)
	}
	return changeData{kind: diffViewText, before: before, after: after}
}

func readTextSide(
	ctx context.Context, cwd, repoDir, ref, repoPath, rel string, limit int64,
) (string, *changeData) {
	if ref == "" {
		return "", nil
	}
	var data []byte
	var err error
	if ref == refWorktree {
		p := filepath.Join(cwd, rel)
		info, statErr := os.Lstat(p)
		if statErr != nil {
			return "", &changeData{kind: diffViewNote, title: "无法读取文件", detail: noteOf(p, statErr)}
		}
		if !info.Mode().IsRegular() {
			return "", &changeData{
				kind:   diffViewNote,
				title:  "不支持对比此类型文件",
				detail: "该路径不是普通文件",
			}
		}
		if note := checkSizeLimit(info.Size(), limit); note != nil {
			return "", note
		}
		data, err = os.ReadFile(p)
		if err != nil {
			return "", &changeData{kind: diffViewNote, title: "无法读取文件", detail: noteOf(p, err)}
		}
	} else {
		if sz, ok := gitRefSize(ctx, repoDir, ref, repoPath); ok {
			if note := checkSizeLimit(sz, limit); note != nil {
				return "", note
			}
		}
		data, err = readGitRefBytes(ctx, repoDir, ref, repoPath)
		if err != nil {
			return "", &changeData{kind: diffViewNote, title: "无法读取历史版本", detail: gitError(err)}
		}
		if note := checkSizeLimit(int64(len(data)), limit); note != nil {
			return "", note
		}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "", &changeData{
			kind:   diffViewNote,
			title:  "二进制或非 UTF-8 文件",
			detail: fmt.Sprintf("文件大小 %s，不支持文本对比", formatBytes(int64(len(data)))),
		}
	}
	return string(data), nil
}

func checkSizeLimit(size, limit int64) *changeData {
	if size > diffMaxBytes {
		return &changeData{
			kind:   diffViewNote,
			title:  "文件过大，不显示对比",
			detail: fmt.Sprintf("文件大小 %s，超过 %d MiB 上限", formatBytes(size), diffMaxBytes>>20),
		}
	}
	if size > limit {
		return &changeData{
			kind:     diffViewNote,
			title:    "文件较大，已暂缓自动对比",
			detail:   fmt.Sprintf("文件大小 %s，大文件直接渲染可能影响流畅度", formatBytes(size)),
			canForce: true,
		}
	}
	return nil
}

func metadataOnlyInfo(c fileChange) changeData {
	var parts []string
	if c.kind == changeRenamed && c.origRel != "" {
		parts = append(parts, fmt.Sprintf("已由 %s 重命名为 %s，文本内容无变化", c.origRel, c.path))
	}
	if c.oldMode != "" && c.newMode != "" && c.oldMode != c.newMode {
		parts = append(parts, fmt.Sprintf("文件权限由 %s 变更为 %s",
			shortMode(c.oldMode), shortMode(c.newMode)))
	}
	if len(parts) == 0 {
		return changeData{kind: diffViewInfo, title: "没有文本差异", detail: "文件前后文本内容一致"}
	}
	title := "仅文件属性变更"
	if c.kind == changeRenamed {
		title = "纯重命名，内容无变化"
	}
	return changeData{kind: diffViewInfo, title: title, detail: strings.Join(parts, "；")}
}

func shortMode(mode string) string {
	if len(mode) > 3 {
		return mode[len(mode)-3:]
	}
	return mode
}

func readIgnoreWhitespaceChange(
	ctx context.Context, repoDir string, c fileChange, before, after string,
) changeData {
	args := []string{
		"diff", "-w", "-U3", "--no-ext-diff", "--no-color", "--no-textconv", "-M",
	}
	switch {
	case c.oldRef == refIndex && c.newRef == refWorktree:
		// 暂存区 ↔ 工作区
	case c.newRef == refIndex:
		args = append(args, "--cached")
		if c.oldRef != "" {
			args = append(args, c.oldRef)
		}
	case c.newRef == refWorktree:
		args = append(args, c.oldRef)
	default:
		args = append(args, c.oldRef, c.newRef)
	}
	args = append(args, "--")
	if c.orig != "" && c.orig != c.repoPath {
		args = append(args, ":(top,literal)"+c.orig)
	}
	args = append(args, ":(top,literal)"+c.repoPath)
	out, err := gitOut(ctx, repoDir, args...)
	if err != nil {
		return changeData{kind: diffViewText, before: before, after: after}
	}
	patches, err := editor.ParsePatch(string(out))
	if err != nil {
		return changeData{kind: diffViewText, before: before, after: after}
	}
	p, ok := selectFilePatch(patches, c)
	if !ok || len(p.Hunks) == 0 {
		detail := "仅存在空白字符或缩进差异"
		if c.oldMode != "" && c.newMode != "" && c.oldMode != c.newMode {
			detail += fmt.Sprintf("；文件权限由 %s 变更为 %s",
				shortMode(c.oldMode), shortMode(c.newMode))
		}
		return changeData{
			kind:     diffViewInfo,
			title:    "忽略空白后无内容差异",
			detail:   detail,
			wsNoDiff: true,
		}
	}
	oldLines, newLines := patchLineMaps(p)
	return changeData{
		kind:     diffViewText,
		before:   before,
		after:    after,
		patch:    &p,
		oldLines: oldLines,
		newLines: newLines,
	}
}

func selectFilePatch(patches []editor.FilePatch, c fileChange) (editor.FilePatch, bool) {
	for _, p := range patches {
		if c.kind == changeDeleted {
			if p.OldName == c.orig {
				return p, true
			}
		} else if p.NewName == c.repoPath {
			return p, true
		}
	}
	if len(patches) == 1 {
		return patches[0], true
	}
	return editor.FilePatch{}, false
}

// patchLineMaps 为 SetPatch 生成的局部缓冲区建立“缓冲区 0 基行号 → 文件 0 基行号”映射。
func patchLineMaps(p editor.FilePatch) (oldLines, newLines []int) {
	for _, h := range p.Hunks {
		oldNo := max(0, h.OldStart-1)
		newNo := max(0, h.NewStart-1)
		for _, l := range h.Lines {
			if l == "" || l[0] == '\\' {
				continue
			}
			switch l[0] {
			case '-':
				oldLines = append(oldLines, oldNo)
				oldNo++
			case '+':
				newLines = append(newLines, newNo)
				newNo++
			default:
				oldLines = append(oldLines, oldNo)
				newLines = append(newLines, newNo)
				oldNo++
				newNo++
			}
		}
	}
	return oldLines, newLines
}

func gitRefSpec(ref, repoPath string) string {
	if ref == refIndex {
		return ":0:" + repoPath
	}
	return ref + ":" + repoPath
}

func readGitRefBytes(ctx context.Context, repoDir, ref, repoPath string) ([]byte, error) {
	return gitOut(ctx, repoDir, "show", gitRefSpec(ref, repoPath))
}

func gitRefSize(ctx context.Context, repoDir, ref, repoPath string) (int64, bool) {
	out, err := gitOut(ctx, repoDir, "cat-file", "-s", gitRefSpec(ref, repoPath))
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return n, err == nil
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
