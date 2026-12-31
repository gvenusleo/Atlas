package kit

import (
	"encoding/base64"
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// Picture 保存单张消息或工具结果图片的延迟解码状态，供桌面端与移动端共享。
type Picture struct {
	Data    protocol.ContentBlock
	Edge    int
	Started bool
	Bitmap  *ui.Bitmap
	Raw     []byte // 保留原始压缩字节，供查看大图按完整清晰度解码及像素回收后恢复
	FullW   int    // 按 imaging.MaxEdge 约束后的完整像素宽，与发给模型的清晰度一致
	FullH   int    // 按 imaging.MaxEdge 约束后的完整像素高
	Err     string
	Rev     *ui.Signal[int]
}

// StartDecode 在后台解码图片并经 post 回到主线程刷新信号。
func (p *Picture) StartDecode(post func(func())) {
	if p.Started {
		return
	}
	p.Started = true
	data, edge := p.Data, p.Edge
	go func() {
		bitmap, raw, fullW, fullH, err := decodePicture(data, edge)
		post(func() {
			p.Data = protocol.ContentBlock{}
			if err != nil {
				p.Err = err.Error()
			} else {
				p.Bitmap, p.Raw = bitmap, raw
				p.FullW, p.FullH = fullW, fullH
			}
			if p.Rev != nil {
				p.Rev.Set(p.Rev.Peek() + 1)
			}
		})
	}()
}

// CanReleasePixels 报告释放缩略图 CPU 像素缓冲后靠 Raw 重解码是否更省内存。
func (p *Picture) CanReleasePixels() bool {
	if p == nil || p.Bitmap == nil || len(p.Raw) == 0 {
		return false
	}
	w, h := p.Bitmap.Size()
	return len(p.Raw) < 2*w*h
}

// NeedsFullDecode 报告缩略图是否被缩小、点开查看大图时需要从 Raw 按完整清晰度重解码。
func (p *Picture) NeedsFullDecode() bool {
	if p == nil || p.Bitmap == nil || len(p.Raw) == 0 {
		return false
	}
	w, h := p.Bitmap.Size()
	return p.FullW > w || p.FullH > h
}

// DecodePicture 解码并按 edge 缩放协议中的 Base64 图片内容块。
func DecodePicture(img protocol.ContentBlock, edge int) (*ui.Bitmap, error) {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil, err
	}
	return DecodePreviewBitmap(data, edge)
}

// DecodeFullBitmap 将压缩图片字节按与模型一致的清晰度上限解码为位图。
func DecodeFullBitmap(raw []byte) (*ui.Bitmap, error) {
	return DecodePreviewBitmap(raw, imaging.MaxEdge)
}

// DecodePreviewBitmap 在 MyGo 解码前沿用 Atlas 对源图像素数的限制。
func DecodePreviewBitmap(data []byte, edge int) (*ui.Bitmap, error) {
	if _, _, err := imaging.FitDimensions(data, edge); err != nil {
		return nil, err
	}
	return ui.DecodeBitmapScaled(data, edge)
}

// DecodePreviewImage 保留 SVG 的矢量数据，只对位图限制长边。
func DecodePreviewImage(data []byte, svg bool, edge int) (ui.ImageSource, error) {
	if svg {
		img, err := ui.ParseSVG(data)
		if err != nil {
			return nil, fmt.Errorf("无法解析 SVG：%w", err)
		}
		return img, nil
	}
	bmp, err := DecodePreviewBitmap(data, edge)
	if err != nil {
		return nil, err
	}
	return bmp, nil
}

// decodePicture 解码缩略图并计算完整清晰度尺寸；当需要大图重解码或压缩字节显著小于展开 RGBA 时
// 保留压缩字节。
func decodePicture(
	img protocol.ContentBlock, edge int,
) (bmp *ui.Bitmap, raw []byte, fullW, fullH int, err error) {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	fullW, fullH, err = imaging.FitDimensions(data, imaging.MaxEdge)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	bmp, err = ui.DecodeBitmapScaled(data, edge)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	w, h := bmp.Size()
	if len(data) < 2*w*h || fullW > w || fullH > h {
		return bmp, data, fullW, fullH, nil
	}
	return bmp, nil, fullW, fullH, nil
}
