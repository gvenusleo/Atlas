package desktop

import (
	"image"
	"net/http"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	pictureWidth      = 640
	pictureHeight     = 360
	userPictureWidth  = 240
	userPictureHeight = 180

	userPictureEdge = 2 * userPictureWidth
)

type imageLightbox struct {
	src    *ui.Signal[ui.ImageSource]
	title  string
	width  float32 // 完整清晰度像素宽；非零时预先定框，避免后台高清图替换时弹窗尺寸跳动
	height float32
}

// picture 复用 kit.Picture，并在桌面端扩展显示后自动回收像素缓冲的能力。
type picture = kit.Picture

func decodePicture(img protocol.ContentBlock, edge int) (*ui.Bitmap, error) {
	return kit.DecodePicture(img, edge)
}

func releasePictureAfterShow(c *ui.Context, p *picture) {
	// 保留 MyGo 解码的 WebP 像素，避免重新上传纹理时出现色差。
	if !p.CanReleasePixels() || http.DetectContentType(p.Raw) == "image/webp" {
		return
	}
	raw, edge := p.Raw, p.Edge
	releaseBitmapAfterShow(c, p.Bitmap, func() (image.Image, error) {
		return imaging.Decode(raw, edge)
	})
}

func (a *App) startDecode(p *picture) { p.StartDecode(a.post) }

func (a *App) openLightbox(src ui.ImageSource, title string) {
	if src == nil {
		return
	}
	if title == "" {
		title = "图片预览"
	}
	a.lightbox.Set(&imageLightbox{src: ui.NewSignal(src), title: title})
}

// openPictureLightbox 打开消息或工具图片大图预览：先用缩略图与完整尺寸秒开，再按需后台解码完整清晰度位图。
func (a *App) openPictureLightbox(p *picture, title string) {
	if p == nil || p.Bitmap == nil {
		return
	}
	if title == "" {
		title = "图片预览"
	}
	lb := &imageLightbox{
		src:    ui.NewSignal[ui.ImageSource](p.Bitmap),
		title:  title,
		width:  float32(p.FullW),
		height: float32(p.FullH),
	}
	a.lightbox.Set(lb)
	if !p.NeedsFullDecode() {
		return
	}
	raw := p.Raw
	go func() {
		full, err := kit.DecodeFullBitmap(raw)
		if err != nil {
			return
		}
		a.post(func() {
			if a.lightbox.Peek() == lb {
				lb.src.Set(full)
			}
		})
	}()
}

func (a *App) userPicture(p *picture) {
	c := ui.Current()
	a.startDecode(p)
	ui.Dynamic(func() {
		p.Rev.Get()
		if p.Bitmap == nil {
			ui.Column().Style(
				s.Width(userPictureWidth/2), s.Height(userPictureHeight/2), s.Padding(space2),
				s.Radius(radiusMD), s.Background(tokenFillSubtle),
				s.Justify(s.Center), s.Align(s.Center),
			).Children(func() {
				if p.Err != "" {
					ui.Text("无法预览："+p.Err).Selectable().
						Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
				} else {
					loading.Ring(loading.Options{Size: iconMD, Color: s.Palette.TextMuted})
				}
			})
			return
		}
		releasePictureAfterShow(c, p)
		pixelsW, pixelsH := p.Bitmap.Size()
		scale := min(1, userPictureWidth/float32(pixelsW), userPictureHeight/float32(pixelsH))
		w, h := float32(pixelsW)*scale, float32(pixelsH)*scale
		ui.ButtonBase().Style(s.Radius(radiusMD)).Label("查看大图").Tooltip("点击查看大图").
			OnClick(func() { a.openPictureLightbox(p, "消息图片") }).
			Children(func() {
				ui.Image(p.Bitmap).Style(s.Width(w), s.Height(h), s.Radius(radiusMD))
			})
	})
}

func (a *App) picturePreview(p *picture) {
	c := ui.Current()
	a.startDecode(p)

	box := ui.Column().Style(s.Overflow(s.ClipX))
	sizeFn := func() (float32, float32) {
		p.Rev.Get()
		if p.Bitmap == nil {
			return 0, 0
		}
		pixelsW, pixelsH := p.Bitmap.Size()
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
			p.Rev.Get()
			switch {
			case p.Bitmap != nil:
				releasePictureAfterShow(c, p)
				wFn := func() float32 { w, _ := sizeFn(); return w }
				hFn := func() float32 { _, h := sizeFn(); return h }
				ui.ButtonBase().Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0),
					s.Width(wFn), s.Height(hFn), s.Radius(radiusMD),
				).Label("查看大图").Tooltip("点击查看大图").
					OnClick(func() { a.openPictureLightbox(p, "图片预览") }).
					Children(func() {
						ui.Image(p.Bitmap).Style(s.Width(wFn), s.Height(hFn), s.Radius(radiusMD))
					})
			case p.Err != "":
				ui.Text("无法预览："+p.Err).Selectable().
					Style(s.FontSize(captionSize), s.TextColor(s.Palette.Danger))
			default:
				ui.Row().Style(s.Align(s.Center), s.Gap(space2)).Children(func() {
					loading.Ring(loading.Options{Size: iconSM, Color: s.Palette.TextMuted})
					ui.Text("正在载入图片…").Style(s.FontSize(captionSize), s.TextColor(s.Palette.TextMuted))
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
		// 退场销毁弹窗内容后释放高清位图引用，避免关闭预览后大图常驻内存。
		ui.OnCleanup(func() {
			c.Post(func() {
				if a.lightbox.Peek() != lb {
					lb.src.Set(nil)
				}
			})
		})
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
			img := ui.Image(func() ui.ImageSource { return lb.src.Get() }).
				Fit(ui.Contain).Label(lb.title)
			pw, ph := lb.width, lb.height
			if pw <= 0 || ph <= 0 {
				pw, ph = ui.ImageSize(lb.src.Peek())
			}
			if pw > 0 && ph > 0 {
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
