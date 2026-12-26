// Package imaging 整理要交给模型的图片：限制格式与大小，太大的缩小，按 EXIF 方向转正；
// 也给界面解码预览用的图。
package imaging

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // image.Decode 识别 GIF
	"image/jpeg"
	"image/png"
	"io"
	"slices"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // image.Decode 识别 WebP
)

// Image 是整理好、可直接发送或外置存储的图片数据。
type Image struct {
	Data     string // base64 编码的图片数据
	MIMEType string
}

// 图片的限制。每次请求都会把历史里的图片重传一遍，所以进来时就要缩小。
const (
	maxSource = 20 << 20   // 原始数据的大小上限
	maxPixels = 40_000_000 // 解码前按尺寸拦下像素太多的图，免得一张压得很小的巨幅图占满内存
	// MaxEdge 是交给模型的图片的长边上限（像素），也是大图预览保持一致清晰度的上限。
	MaxEdge     = 2048
	keepBytes   = 1 << 20 // 长边不超限、不超过这个大小、方向正确的图原样保留
	jpegQuality = 85
)

// formats 是接受的格式，取 image.DecodeConfig 报的格式名。
var formats = []string{"png", "jpeg", "webp", "gif"}

// ErrUnsupported 表示数据不是接受的图片格式。
var ErrUnsupported = errors.New("不支持的图片格式，只收 PNG、JPEG、WebP 与 GIF")

// Prepare 把用户给的图片整理成可直接使用的图片数据：只收 PNG、JPEG、WebP 与 GIF。
// 太大的图缩到长边 MaxEdge 以内，不透明的编成 JPEG，有透明度的编成 PNG；带旋转标记的
// JPEG 转正；GIF 只取首帧。不需要处理的图原样保留。
func Prepare(r io.Reader) (Image, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxSource+1))
	if err != nil {
		return Image{}, fmt.Errorf("读取图片失败: %w", err)
	}
	return PrepareBytes(data)
}

// PrepareBytes 直接从已有字节切片整理图片，避免调用方已经读入内存后再次整份拷贝。
func PrepareBytes(data []byte) (Image, error) {
	out, mime, _, _, err := fitBytes(data, MaxEdge, false)
	if err != nil {
		return Image{}, err
	}
	return block(out, mime), nil
}

// FitPreview 为远程预览整理图片：按 EXIF 转正并把长边缩到 edge 以内，返回紧凑编码字节与
// 原始像素尺寸（已按 EXIF 方向校正）。小图且无需旋转时校验完整性后保留原字节避免无谓重编码。
func FitPreview(data []byte, edge int) (encoded []byte, width, height int, err error) {
	if edge <= 0 || edge > MaxEdge {
		edge = MaxEdge
	}
	encoded, _, width, height, err = fitBytes(data, edge, true)
	return encoded, width, height, err
}

// FitDimensions 读取图片头部并返回按 EXIF 方向校正且长边约束到 edge 以内后的像素宽高，不解码像素。
func FitDimensions(data []byte, edge int) (width, height int, err error) {
	size, _, err := decodeConfig(data)
	if err != nil {
		return 0, 0, err
	}
	width, height = size.Width, size.Height
	if ori := exifOrientation(data); ori >= 5 && ori <= 8 {
		width, height = height, width
	}
	width, height = fitSize(width, height, edge)
	return width, height, nil
}

func decodeConfig(data []byte) (image.Config, string, error) {
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if errors.Is(err, image.ErrFormat) {
		return image.Config{}, "", ErrUnsupported
	}
	if err != nil {
		return image.Config{}, "", fmt.Errorf("无法读取图片: %w", err)
	}
	if size.Width <= 0 || size.Height <= 0 || int64(size.Width)*int64(size.Height) > maxPixels {
		return image.Config{}, "", fmt.Errorf("图片 %d×%d 太大", size.Width, size.Height)
	}
	return size, format, nil
}

func fitBytes(
	data []byte, edge int, verifySmall bool,
) (out []byte, mime string, width, height int, err error) {
	if len(data) > maxSource {
		return nil, "", 0, 0, fmt.Errorf("图片超过 %d MB", maxSource>>20)
	}
	size, format, err := decodeConfig(data)
	if err != nil {
		return nil, "", 0, 0, err
	}
	if !slices.Contains(formats, format) {
		return nil, "", 0, 0, ErrUnsupported
	}
	ori := exifOrientation(data)
	width, height = size.Width, size.Height
	if ori >= 5 && ori <= 8 {
		width, height = height, width
	}
	if format != "gif" && len(data) <= keepBytes && max(width, height) <= edge && ori == 1 {
		if verifySmall {
			if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
				return nil, "", 0, 0, fmt.Errorf("无法读取图片: %w", err)
			}
		}
		return data, "image/" + format, width, height, nil
	}
	img, err := Decode(data, edge)
	if err != nil {
		return nil, "", 0, 0, err
	}
	out, mime, err = reencode(img)
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("编码图片失败: %w", err)
	}
	return out, mime, width, height, nil
}

// Decode 解码图片：按 EXIF 方向转正，长边缩到 edge 以内，不放大。
func Decode(data []byte, edge int) (image.Image, error) {
	if _, _, err := decodeConfig(data); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("无法读取图片: %w", err)
	}
	// 缩小之后再转，要处理的像素少得多。
	return orient(fit(img, edge), exifOrientation(data)), nil
}

// block 把图片数据编码成 Image。
func block(data []byte, mime string) Image {
	return Image{Data: base64.StdEncoding.EncodeToString(data), MIMEType: mime}
}

// reencode 重新编码图片：不透明的用 JPEG，有透明度的用 PNG。
func reencode(img image.Image) (data []byte, mime string, err error) {
	var out bytes.Buffer
	if opaque, ok := img.(interface{ Opaque() bool }); ok && opaque.Opaque() {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: jpegQuality})
		return out.Bytes(), "image/jpeg", err
	}
	err = png.Encode(&out, img)
	return out.Bytes(), "image/png", err
}

// fitSize 按等比缩放将长边约束到 edge 以内，不放大。
func fitSize(w, h, edge int) (int, int) {
	long := max(w, h)
	if edge <= 0 || long <= edge {
		return w, h
	}
	return max(1, w*edge/long), max(1, h*edge/long)
}

// fit 把长边缩到 edge 以内，不放大；目标画布为新分配画布，直接用 draw.Src 跳过源图透明度扫描。
func fit(img image.Image, edge int) image.Image {
	b := img.Bounds()
	w, h := fitSize(b.Dx(), b.Dy(), edge)
	if w == b.Dx() && h == b.Dy() {
		return img
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}
