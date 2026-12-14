package gui

import (
	"encoding/base64"
	"image"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	pictureWidth      = 640
	pictureHeight     = 360
	userPictureWidth  = 240
	userPictureHeight = 180

	pictureEdge     = 2 * pictureWidth
	userPictureEdge = 2 * userPictureWidth
)

type imageLightbox struct {
	src   ui.ImageSource
	title string
}

type picture struct {
	data    protocol.ContentBlock
	edge    int
	started bool
	bitmap  *ui.Bitmap
	raw     []byte // 压缩字节显著小于解码像素时保留，供显示后按需恢复像素
	err     string
	rev     *ui.Signal[int]
}

func decodePicture(img protocol.ContentBlock, edge int) (*ui.Bitmap, error) {
	bmp, _, err := decodePictureWithRaw(img, edge)
	return bmp, err
}

func decodePictureWithRaw(img protocol.ContentBlock, edge int) (*ui.Bitmap, []byte, error) {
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
	// 仅在压缩字节远小于展开的 RGBA 缓冲时保留原始字节，确保严格降低内存占用。
	if len(data) < 2*w*h {
		return bmp, data, nil
	}
	return bmp, nil, nil
}

func (p *picture) releaseAfterShow(c *ui.Context) {
	if p.bitmap == nil || len(p.raw) == 0 {
		return
	}
	raw, edge := p.raw, p.edge
	releaseBitmapAfterShow(c, p.bitmap, func() (image.Image, error) {
		return imaging.Decode(raw, edge)
	})
}

func (a *App) startDecode(p *picture) {
	if p.started {
		return
	}
	p.started = true
	data, edge := p.data, p.edge
	go func() {
		bitmap, raw, err := decodePictureWithRaw(data, edge)
		a.win.Update(func() {
			p.bitmap, p.raw, p.data = bitmap, raw, protocol.ContentBlock{}
			if err != nil {
				p.err = err.Error()
			}
			bump(p.rev)
		})
	}()
}

func (a *App) openLightbox(src ui.ImageSource, title string) {
	if src == nil {
		return
	}
	if title == "" {
		title = "图片预览"
	}
	a.lightbox.Set(&imageLightbox{src: src, title: title})
}

func (a *App) userPicture(p *picture) {
	c := ui.Current()
	a.startDecode(p)
	ui.Dynamic(func() {
		p.rev.Get()
		if p.bitmap == nil {
			ui.Column().Style(
				s.Width(userPictureWidth/2), s.Height(userPictureHeight/2), s.Padding(space2),
				s.Radius(radiusMD), s.Background(tokenFillSubtle),
				s.Justify(s.Center), s.Align(s.Center),
			).Children(func() {
				if p.err != "" {
					note("无法预览："+p.err, captionSize, s.Palette.Danger)
				} else {
					loading.Ring(loading.Options{Size: iconMD, Color: s.Palette.TextMuted})
				}
			})
			return
		}
		p.releaseAfterShow(c)
		pixelsW, pixelsH := p.bitmap.Size()
		scale := min(1, userPictureWidth/float32(pixelsW), userPictureHeight/float32(pixelsH))
		w, h := float32(pixelsW)*scale, float32(pixelsH)*scale
		ui.ButtonBase().Style(s.Radius(radiusMD)).Label("查看大图").Tooltip("点击查看大图").
			OnClick(func() { a.openLightbox(p.bitmap, "消息图片") }).
			Children(func() {
				ui.Image(p.bitmap).Style(s.Width(w), s.Height(h), s.Radius(radiusMD))
			})
	})
}

func (a *App) picturePreview(it *item) {
	c := ui.Current()
	p := it.pictures[0]
	a.startDecode(p)

	box := ui.Column().Style(s.Overflow(s.ClipX))
	sizeFn := func() (float32, float32) {
		p.rev.Get()
		if p.bitmap == nil {
			return 0, 0
		}
		pixelsW, pixelsH := p.bitmap.Size()
		maxW := float32(pictureWidth)
		if boxW := box.Size().Get().Width; boxW > 0 {
			maxW = min(maxW, boxW)
		}
		scale := min(1, maxW/float32(pixelsW), pictureHeight/float32(pixelsH))
		return float32(pixelsW) * scale, float32(pixelsH) * scale
	}
	box.Style(s.Dynamic(func() s.Attr {
		_, h := sizeFn()
		if h <= 0 {
			return s.Attr{}
		}
		return s.Height(h)
	}))
	box.Children(func() {
		ui.Dynamic(func() {
			p.rev.Get()
			switch {
			case p.bitmap != nil:
				p.releaseAfterShow(c)
				wFn := func() float32 { w, _ := sizeFn(); return w }
				hFn := func() float32 { _, h := sizeFn(); return h }
				ui.ButtonBase().Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0),
					s.Width(wFn), s.Height(hFn), s.Radius(radiusMD),
				).Label("查看大图").Tooltip("点击查看大图").
					OnClick(func() { a.openLightbox(p.bitmap, "图片预览") }).
					Children(func() {
						ui.Image(p.bitmap).Style(s.Width(wFn), s.Height(hFn), s.Radius(radiusMD))
					})
			case p.err != "":
				note("无法预览："+p.err, captionSize, s.Palette.Danger)
			default:
				ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
					loading.Ring(loading.Options{Size: iconSM, Color: s.Palette.TextMuted})
					note(it.result, captionSize, s.Palette.TextMuted)
				})
			}
		})
	})
}

func (a *App) showImageLightbox() {
	c := ui.Current()
	modalDialogFor("image-lightbox", a.lightbox, func(lb *imageLightbox, panel ui.Element) {
		if lb.src == nil {
			return
		}
		maxW := func() float32 { return max(120, c.Size().Get().Width-4*gutter) }
		maxH := func() float32 { return max(120, c.Size().Get().Height-4*gutter-controlHeightMD-space4) }
		panel.Style(
			s.MaxWidth(func() float32 { return c.Size().Get().Width - 2*gutter }),
			s.MaxHeight(func() float32 { return c.Size().Get().Height - 2*gutter }),
			s.Padding(space4), s.Gap(space3),
		).Label(lb.title).OnShortcut(0, ui.KeyEscape, func() { a.lightbox.Set(nil) })
		ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
			ui.Text(lb.title).Style(
				s.FontSize(headingSize), s.FontWeight(s.Bold),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			iconButton(closeIcon, "关闭", barButton, func() {
				a.lightbox.Set(nil)
			}).Key("close-lightbox")
		})
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Justify(s.Center), s.Align(s.Center),
		).Children(func() {
			img := ui.Image(func() ui.ImageSource { return lb.src }).Fit(ui.Contain)
			if pw, ph := ui.ImageSize(lb.src); pw > 0 && ph > 0 {
				img.Style(
					s.Width(func() float32 {
						scale := min(1, maxW()/pw, maxH()/ph)
						return pw * scale
					}),
					s.Height(func() float32 {
						scale := min(1, maxW()/pw, maxH()/ph)
						return ph * scale
					}),
					s.Radius(radiusMD),
				)
			} else {
				img.Style(s.MaxWidth(maxW), s.MaxHeight(maxH), s.Radius(radiusMD))
			}
		})
	})
}
