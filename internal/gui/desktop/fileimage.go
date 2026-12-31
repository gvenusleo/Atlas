package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/workspace"
)

// 图片的限制。位图解码后长边缩到 imageEdge 以内，高分屏也够清楚。
const (
	imageMaxBytes = workspace.ImageMaxBytes
	imageEdge     = 2048
)

var errImageTooBig = workspace.ErrImageTooBig

func isRaster(p string) bool { return workspace.IsRaster(p) }
func isSVG(p string) bool    { return workspace.IsSVG(p) }

// svgImage 是把 SVG 文本解析成图的结果：src 不为空时画它，note 不为空时是解析失败的原因。
type svgImage struct {
	src  ui.ImageSource
	note string
}

// parseSVG 把 SVG 文本解析成可以画的图。预览跟着缓冲区走，所以按文本解析，而不是按文件。
func parseSVG(text string) svgImage {
	img, err := decodePreviewImage([]byte(text), true)
	if err != nil {
		return svgImage{note: err.Error()}
	}
	return svgImage{src: img}
}

// readImage 将图片读取结果整理成文件标签所需的数据与错误提示。
func readImage(p string) tabContent {
	img, stat, err := readImageFile(context.Background(), p)
	content := tabContent{img: img, stat: stat}
	switch {
	case errors.Is(err, errImageTooBig):
		content.note = fmt.Sprintf("%s 文件大小超过 %d MiB 限制",
			filepath.Base(p), imageMaxBytes>>20)
	case err != nil:
		content.note = noteOf(p, err)
	}
	return content
}

// readImageFile 只读普通文件。位图按 EXIF 方向转正，长边缩到 imageEdge 以内。
func readImageFile(ctx context.Context, p string) (ui.ImageSource, fileStat, error) {
	if err := ctx.Err(); err != nil {
		return nil, fileStat{}, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, fileStat{}, err
	}
	stat := fileStat{mtime: info.ModTime(), size: info.Size()}
	if !info.Mode().IsRegular() {
		return nil, stat, fmt.Errorf("%s 不是普通文件", filepath.Base(p))
	}
	file, err := os.Open(p)
	if err != nil {
		return nil, stat, err
	}
	defer file.Close()
	data, err := readImageData(file)
	if err != nil {
		return nil, stat, err
	}
	if err := ctx.Err(); err != nil {
		return nil, stat, err
	}
	img, err := decodePreviewImage(data, isSVG(p))
	return img, stat, err
}

func decodePreviewImage(data []byte, svg bool) (ui.ImageSource, error) {
	return kit.DecodePreviewImage(data, svg, imageEdge)
}

// readImageData 委托 workspace.ReadImageData 限制实际读取大小。
func readImageData(r io.Reader) ([]byte, error) { return workspace.ReadImageData(r) }

// decodeImagePath 从磁盘重新读取并缩放解码位图，供 ReleasePixelsWith 按需恢复像素。
func decodeImagePath(p string, edge int) (image.Image, error) {
	file, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := readImageData(file)
	if err != nil {
		return nil, err
	}
	return imaging.Decode(data, edge)
}

// releaseBitmapAfterShow 在首帧绘制完成上传纹理后释放位图 CPU 侧像素缓冲，降低内存常驻。
func releaseBitmapAfterShow(c *ui.Context, src ui.ImageSource, restore func() (image.Image, error)) {
	bmp, ok := src.(*ui.Bitmap)
	if !ok || bmp == nil || restore == nil {
		return
	}
	c.Post(func() { bmp.ReleasePixelsWith(restore) })
}

// releaseBitmapFromPath 为来自磁盘路径的位图安排首帧显示后的像素释放。
func releaseBitmapFromPath(c *ui.Context, src ui.ImageSource, p string, edge int) {
	// 恢复回调只接收 image.Image，无法复用 MyGo 对有损 WebP 的颜色校正。
	if p == "" || strings.EqualFold(filepath.Ext(p), ".webp") {
		return
	}
	releaseBitmapAfterShow(c, src, func() (image.Image, error) {
		return decodeImagePath(p, edge)
	})
}

// noteOf 委托 workspace.NoteOf 隐藏完整目录路径。
func noteOf(p string, err error) string { return workspace.NoteOf(p, err) }
