// Package workspace 提供无 UI 依赖的工作区文件系统与 Git 更改只读引擎，
// 由桌面端与远程 WebSocket 服务端共同复用。
package workspace

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/tools"
)

const (
	// ImageMaxBytes 是预览图片文件的原始大小上限。
	ImageMaxBytes = 20 << 20
	// DefaultImageEdge 是远程图片预缩放的默认长边上限。
	DefaultImageEdge = 1600
)

var (
	// ErrImageTooBig 表示图片文件超过 ImageMaxBytes 上限。
	ErrImageTooBig = errors.New("图片太大")
	rasterExts     = []string{"png", "jpg", "jpeg", "webp", "gif"}
)

// DirEntry 是工作区目录里的一项条目。
type DirEntry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"isDir,omitzero"`
}

// FileStat 是磁盘文件的修改时间（纳秒）与大小，用于跳过未变更重传。
type FileStat struct {
	Mtime int64 `json:"mtime,omitzero"`
	Size  int64 `json:"size,omitzero"`
}

// Same 报告 stat 是否与磁盘信息一致。
func (s FileStat) Same(info fs.FileInfo) bool {
	return info != nil && info.ModTime().UnixNano() == s.Mtime && info.Size() == s.Size
}

// FileKind 描述读取后的文件内容形态。
type FileKind string

const (
	FileText  FileKind = "text"
	FileImage FileKind = "image"
	FilePDF   FileKind = "pdf"
	FileNote  FileKind = "note"
)

// FileContent 是只读文件的结果：未变更时 Unchanged 为真；其余按 Kind 填充正文、图片或说明。
type FileContent struct {
	Unchanged bool     `json:"unchanged,omitzero"`
	Kind      FileKind `json:"kind,omitempty"`
	Text      string   `json:"text,omitempty"`
	ImageData string   `json:"imageData,omitempty"` // 经服务端缩放编码后的 base64 图片字节
	Width     int      `json:"width,omitzero"`
	Height    int      `json:"height,omitzero"`
	Stat      FileStat `json:"stat,omitzero"`
	Note      string   `json:"note,omitempty"`
}

// Skipped 报告文件树与路径检索统一跳过的条目名。
func Skipped(name string) bool { return name == ".git" || name == ".DS_Store" }

// ExtOf 返回路径的小写扩展名（带点）。
func ExtOf(p string) string { return strings.ToLower(filepath.Ext(p)) }

// IsRaster 报告路径是不是位图图片文件（SVG 走文本路径）。
func IsRaster(p string) bool {
	return slices.Contains(rasterExts, strings.TrimPrefix(ExtOf(p), "."))
}

// IsSVG 报告路径是不是 SVG 文件。
func IsSVG(p string) bool { return ExtOf(p) == ".svg" }

// IsMarkdown 报告路径是不是 Markdown 文件。
func IsMarkdown(p string) bool {
	ext := ExtOf(p)
	return ext == ".md" || ext == ".markdown"
}

// IsCSV 报告路径是不是 CSV 或 TSV 文件。
func IsCSV(p string) bool {
	ext := ExtOf(p)
	return ext == ".csv" || ext == ".tsv"
}

// IsPDF 报告路径是不是 PDF 文件。
func IsPDF(p string) bool { return ExtOf(p) == ".pdf" }

// NoteOf 将错误信息中的完整路径替换为文件名，便于在窄内容区展示。
func NoteOf(p string, err error) string {
	return strings.ReplaceAll(err.Error(), p, filepath.Base(p))
}

// FormatBytes 以人类可读单位格式化字节数。
func FormatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// ReadDir 读取目录条目：目录在前、文件在后，各自按名称不区分大小写排序，不含 Skipped 条目。
func ReadDir(dir string) []DirEntry {
	items, _ := os.ReadDir(dir)
	entries := make([]DirEntry, 0, len(items))
	for _, it := range items {
		if Skipped(it.Name()) {
			continue
		}
		isDir := it.IsDir()
		if it.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(dir, it.Name())); err == nil {
				isDir = info.IsDir()
			}
		}
		entries = append(entries, DirEntry{Name: it.Name(), IsDir: isDir})
	}
	slices.SortFunc(entries, func(x, y DirEntry) int {
		if x.IsDir != y.IsDir {
			if x.IsDir {
				return -1
			}
			return 1
		}
		return cmp.Or(
			cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)),
			cmp.Compare(x.Name, y.Name),
		)
	})
	return entries
}

// ReadImageData 限制读取的图片原始大小，防止超大文件耗尽内存。
func ReadImageData(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, ImageMaxBytes+1))
	if err == nil && len(data) > ImageMaxBytes {
		return nil, ErrImageTooBig
	}
	return data, err
}

// ReadFile 只读读取目标文件；支持按 known 跳过未变更重传，并对位图按 maxEdge 预缩放。
func ReadFile(ctx context.Context, p string, maxEdge int, known FileStat) FileContent {
	info, err := os.Stat(p)
	if err != nil {
		return FileContent{Kind: FileNote, Note: NoteOf(p, err)}
	}
	stat := FileStat{Mtime: info.ModTime().UnixNano(), Size: info.Size()}
	if known.Mtime != 0 && known.Same(info) {
		return FileContent{Unchanged: true, Stat: stat}
	}
	if IsPDF(p) {
		return FileContent{
			Kind: FilePDF,
			Stat: stat,
			Note: "移动端暂不支持 PDF 预览，请在桌面端查看",
		}
	}
	if IsRaster(p) {
		return readRasterPreview(p, info, stat, maxEdge)
	}
	text, readInfo, readErr := tools.ReadText(ctx, p)
	if readInfo != nil {
		stat = FileStat{Mtime: readInfo.ModTime().UnixNano(), Size: readInfo.Size()}
	}
	if readErr != nil {
		return FileContent{Kind: FileNote, Stat: stat, Note: NoteOf(p, readErr)}
	}
	return FileContent{Kind: FileText, Text: text, Stat: stat}
}

func readRasterPreview(p string, info fs.FileInfo, stat FileStat, maxEdge int) FileContent {
	if !info.Mode().IsRegular() {
		return FileContent{Kind: FileNote, Stat: stat, Note: filepath.Base(p) + " 不是普通文件"}
	}
	if info.Size() > ImageMaxBytes {
		return FileContent{
			Kind: FileNote,
			Stat: stat,
			Note: fmt.Sprintf("%s 文件大小超过 %d MiB 限制", filepath.Base(p), ImageMaxBytes>>20),
		}
	}
	file, err := os.Open(p)
	if err != nil {
		return FileContent{Kind: FileNote, Stat: stat, Note: NoteOf(p, err)}
	}
	defer file.Close()
	raw, err := ReadImageData(file)
	if errors.Is(err, ErrImageTooBig) {
		return FileContent{
			Kind: FileNote,
			Stat: stat,
			Note: fmt.Sprintf("%s 文件大小超过 %d MiB 限制", filepath.Base(p), ImageMaxBytes>>20),
		}
	}
	if err != nil {
		return FileContent{Kind: FileNote, Stat: stat, Note: NoteOf(p, err)}
	}
	encoded, w, h, err := imaging.FitPreview(raw, cmp.Or(maxEdge, DefaultImageEdge))
	if err != nil {
		return FileContent{Kind: FileNote, Stat: stat, Note: NoteOf(p, err)}
	}
	return FileContent{
		Kind:      FileImage,
		ImageData: base64.StdEncoding.EncodeToString(encoded),
		Width:     w,
		Height:    h,
		Stat:      stat,
	}
}
