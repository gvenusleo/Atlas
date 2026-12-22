package desktop

import (
	"bytes"
	"context"
	"image"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/workspace"
)

type diffContentKind = workspace.DiffContentKind

const (
	diffViewText  = workspace.DiffViewText
	diffViewImage = workspace.DiffViewImage
	diffViewInfo  = workspace.DiffViewInfo
	diffViewNote  = workspace.DiffViewNote
)

// changeImage 保存图片对比里单侧的解码结果与尺寸信息。
type changeImage struct {
	src           ui.ImageSource
	width, height int
	size          int64
	restorePath   string
}

// changeData 是 readChange 返回的结构化结果，供 changeView 直接消费。
type changeData struct {
	kind     diffContentKind
	before   string
	after    string
	flags    []editor.DiffFlag
	oldImg   *changeImage
	newImg   *changeImage
	title    string
	detail   string
	canForce bool
}

// readChange 委托 workspace.ReadChangeRaw 读取本地原始对比数据：图片单次解码为位图，
// 避免桌面端无谓的重编码与 base64 膨胀；任一侧解码失败时转为 diffViewNote 提示。
func readChange(cwd string, c fileChange, force bool) changeData {
	raw := workspace.ReadChangeRaw(context.Background(), cwd, c, force, "")
	out := changeData{
		kind:     raw.Kind,
		before:   raw.Before,
		after:    raw.After,
		title:    raw.Title,
		detail:   raw.Detail,
		canForce: raw.CanForce,
	}
	if len(raw.Flags) > 0 {
		out.flags = make([]editor.DiffFlag, len(raw.Flags))
		for i, f := range raw.Flags {
			out.flags[i] = editor.DiffFlag{Side: editor.DiffNew, First: f.First, Last: f.Last}
		}
	}
	if raw.Kind != diffViewImage {
		return out
	}
	if raw.OldImg != nil {
		img, err := decodeChangeImage(raw.OldImg)
		if err != nil {
			return changeData{
				kind: diffViewNote, title: "无法预览旧版本图片", detail: err.Error(),
			}
		}
		out.oldImg = img
	}
	if raw.NewImg != nil {
		img, err := decodeChangeImage(raw.NewImg)
		if err != nil {
			return changeData{
				kind: diffViewNote, title: "无法预览图片", detail: err.Error(),
			}
		}
		out.newImg = img
	}
	if out.oldImg == nil && out.newImg == nil {
		return changeData{
			kind: diffViewNote, title: "无法预览图片", detail: "未读取到有效的图片内容",
		}
	}
	return out
}

func decodeChangeImage(src *workspace.DiffImageData) (*changeImage, error) {
	bmp, err := imaging.Decode(src.Raw, imageEdge)
	if err != nil {
		return nil, err
	}
	b := bmp.Bounds()
	w, h := b.Dx(), b.Dy()
	// 优先展示原始像素尺寸，同时沿用 EXIF 转正后的横纵方向。
	if cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(src.Raw)); cfgErr == nil &&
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
		size:        src.Size,
		restorePath: src.RestorePath,
	}, nil
}

func shortMode(mode string) string { return workspace.ShortMode(mode) }
func formatBytes(n int64) string   { return workspace.FormatBytes(n) }
