package kit

import (
	"encoding/base64"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
)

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
