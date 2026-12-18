package kit

import (
	"encoding/base64"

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
	Raw     []byte // 压缩字节显著小于解码像素时保留，供显示后按需恢复像素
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
		bitmap, raw, err := DecodePictureWithRaw(data, edge)
		post(func() {
			p.Data = protocol.ContentBlock{}
			if err != nil {
				p.Err = err.Error()
			} else {
				p.Bitmap, p.Raw = bitmap, raw
			}
			if p.Rev != nil {
				p.Rev.Set(p.Rev.Peek() + 1)
			}
		})
	}()
}

// DecodePicture 解码并按 edge 缩放协议中的 Base64 图片内容块。
func DecodePicture(img protocol.ContentBlock, edge int) (*ui.Bitmap, error) {
	bmp, _, err := DecodePictureWithRaw(img, edge)
	return bmp, err
}

// DecodePictureWithRaw 解码图片；当压缩字节显著小于展开 RGBA 缓冲时同时保留压缩字节供按需重解码。
func DecodePictureWithRaw(img protocol.ContentBlock, edge int) (*ui.Bitmap, []byte, error) {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil, nil, err
	}
	decoded, err := imaging.Decode(data, edge)
	if err != nil {
		return nil, nil, err
	}
	bmp := ui.NewBitmap(decoded)
	w, h := bmp.Size()
	if len(data) < 2*w*h {
		return bmp, data, nil
	}
	return bmp, nil, nil
}
