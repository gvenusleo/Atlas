package gui

import (
	"encoding/base64"

	"github.com/egoist/mygo/plugins/loading"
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
	err     string
}

func decodePicture(img protocol.ContentBlock, edge int) (*ui.Bitmap, error) {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil, err
	}
	decoded, err := imaging.Decode(data, edge)
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(decoded), nil
}

func (a *App) startDecode(p *picture) {
	if p.started {
		return
	}
	p.started = true
	data, edge := p.data, p.edge
	go func() {
		bitmap, err := decodePicture(data, edge)
		a.win.Update(func() {
			p.bitmap, p.data = bitmap, protocol.ContentBlock{}
			if err != nil {
				p.err = err.Error()
			}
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
	a.lightbox = &imageLightbox{src: src, title: title}
}

func (a *App) userPicture(c *ui.Context, t *ui.Theme, p *picture) {
	a.startDecode(p)
	if p.bitmap == nil {
		ui.Column(c).Size(userPictureWidth/2, userPictureHeight/2).Padding(space2).
			Radius(radiusMD).Background(fillSubtle(t)).Justify(ui.Center).AlignItems(ui.Center).
			Children(func() {
				if p.err != "" {
					note(c, "无法预览："+p.err, captionSize, t.Danger)
				} else {
					loading.Ring(c, loading.Options{Size: iconMD, Color: t.TextMuted})
				}
			})
		return
	}
	pixelsW, pixelsH := p.bitmap.Size()
	scale := min(1, userPictureWidth/float32(pixelsW), userPictureHeight/float32(pixelsH))
	w, h := float32(pixelsW)*scale, float32(pixelsH)*scale
	btn := ui.ButtonBase(c).Radius(radiusMD).Label("查看大图").Tooltip("点击查看大图").
		OnClick(func() { a.openLightbox(p.bitmap, "消息图片") })
	btn.Children(func() {
		ui.Image(c, p.bitmap).Size(w, h).Radius(radiusMD)
	})
}

func (a *App) picturePreview(c *ui.Context, t *ui.Theme, it *item) {
	p := it.pictures[0]
	a.startDecode(p)
	box := ui.Column(c).ClipX()
	var w, h float32
	if p.bitmap != nil {
		pixelsW, pixelsH := p.bitmap.Size()
		maxW := float32(pictureWidth)
		if boxW := box.Bounds().W; boxW > 0 {
			maxW = min(maxW, boxW)
		}
		scale := min(1, maxW/float32(pixelsW), pictureHeight/float32(pixelsH))
		w, h = float32(pixelsW)*scale, float32(pixelsH)*scale
		box.Height(h)
	}
	box.Children(func() {
		switch {
		case p.bitmap != nil:
			btn := ui.ButtonBase(c).Absolute().Top(0).Left(0).Size(w, h).Radius(radiusMD).
				Label("查看大图").Tooltip("点击查看大图").
				OnClick(func() { a.openLightbox(p.bitmap, "图片预览") })
			btn.Children(func() {
				ui.Image(c, p.bitmap).Size(w, h).Radius(radiusMD)
			})
		case p.err != "":
			note(c, "无法预览："+p.err, captionSize, t.Danger)
		default:
			ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
				loading.Ring(c, loading.Options{Size: iconSM, Color: t.TextMuted})
				note(c, it.result, captionSize, t.TextMuted)
			})
		}
	})
}

func (a *App) showImageLightbox(c *ui.Context) {
	lb := a.lightbox
	if lb == nil || lb.src == nil {
		return
	}
	t := c.Theme()
	width, height := c.Size()
	open := true
	showModal(c, "image-lightbox", &open, func() {
		ui.Row(c).AlignItems(ui.Center).Gap(space2).Children(func() {
			ui.Text(c, lb.title).FontSize(headingSize).Bold().SingleLine().Grow(1).MinWidth(0)
			iconButton(c.Key("close-lightbox"), t, closeIcon, "关闭", barButton, func() {
				a.lightbox = nil
			})
		})
		maxW := max(120, width-4*gutter)
		maxH := max(120, height-4*gutter-controlHeightMD-space4)
		ui.Column(c).Grow(1).MinHeight(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			img := ui.Image(c, lb.src).MaxWidth(maxW).MaxHeight(maxH).
				Fit(ui.Contain).Radius(radiusMD)
			if pw, ph := ui.ImageSize(lb.src); pw > 0 && ph > 0 {
				scale := min(1, maxW/float32(pw), maxH/float32(ph))
				img.Size(float32(pw)*scale, float32(ph)*scale)
			}
		})
	}).MaxWidth(width-2*gutter).MaxHeight(height-2*gutter).Padding(space4).Gap(space3).
		Label(lb.title).OnShortcut(0, ui.KeyEscape, func() { a.lightbox = nil })
	if !open {
		a.lightbox = nil
	}
}
