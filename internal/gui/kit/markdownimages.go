package kit

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/netimage"
)

// MarkdownImageOptions 将工作区读取和大图预览留给各端，网络图片共用 MyGo 的缓存。
type MarkdownImageOptions struct {
	WorkspaceImage func(path string) *ui.Async[ui.ImageSource]
	MaxEdge        int
	CaptionSize    float32
	OnPreview      func(src ui.ImageSource, title string)
}

// BindMarkdownBlocks 保留开放公式块的源码和纯图片段落的点击预览。
func BindMarkdownBlocks(o *markdown.Options, baseDir string, opts MarkdownImageOptions) {
	o.Block = func(d *parser.Document, i int) bool {
		block := d.Block(i)
		if block.Kind == parser.MathBlock && block.Open && o.Math != nil {
			// 开放的公式块仍会继续增长，闭合后再交给排版器。
			ShowMathSource(o, strings.TrimRight(d.Lines(i), "\n"))
			return true
		}
		if block.Kind != parser.Paragraph {
			return false
		}
		in := d.Inlines(i)
		if !IsImageParagraph(in) {
			return false
		}
		ui.Row().Style(s.Wrap(true), s.Gap(o.Theme.FontSize/2), s.AlignSelf(s.Stretch)).
			Children(func() {
				// 同段引用共用一次读取和重试，段落卸载后由 MyGo 取消请求。
				local := make(map[string]*ui.Async[ui.ImageSource])
				for j := 0; j < len(in); j = in[j].Next {
					n := in[j]
					if n.Kind == parser.Image {
						alt := cmp.Or(parser.PlainText(in[j+1:n.Next]), "图片")
						opts.showImage(j, baseDir, n, alt, local)
					}
				}
			})
		return true
	}
}

func (opts MarkdownImageOptions) showImage(
	key int, baseDir string, n parser.Inline, alt string, local map[string]*ui.Async[ui.ImageSource],
) {
	loading := func() { opts.showPlaceholder(key, alt, "正在加载："+alt) }
	if n.Pending || n.Dest == "" {
		loading()
		return
	}
	title := cmp.Or(n.Title, alt)
	path, web, err := resolveImagePath(baseDir, n.Dest)
	if err != nil {
		opts.showPlaceholder(key, alt, err.Error())
		return
	}
	if web {
		src := netimage.Load(n.Dest, netimage.Options{MaxSide: opts.MaxEdge})
		ui.Show(func() bool { return src.Get() != nil }, func() {
			opts.showPreview(key, alt, title, src)
		}, func() {
			// 网络图片由 MyGo 自动重试，等待和失败期间都显示替代文字。
			opts.showPlaceholder(key, alt, alt)
		})
		return
	}
	src := local[path]
	if src == nil {
		src = opts.WorkspaceImage(path)
		local[path] = src
	}
	ui.Errored(func(err error, retry func()) {
		renderImageErrorButton(key, alt, err.Error(), opts.CaptionSize, retry)
	}, func() {
		ui.Loading(loading, func() { opts.showPreview(key, alt, title, src) })
	})
}

func (opts MarkdownImageOptions) showPreview(
	key int, alt, title string, src ui.Reader[ui.ImageSource],
) {
	ui.ButtonBase().Key(key).Style(
		s.Radius(RadiusSM), s.NoShrink(false), s.Shrink(1),
		s.MinWidth(0), s.MaxWidth(s.Percent(100)),
	).Label(title).Tooltip("点击查看大图").OnClick(func() {
		opts.OnPreview(src.Peek(), title)
	}).Children(func() {
		ui.Image(src.Get).Style(s.Radius(RadiusSM), s.MaxWidth(s.Percent(100))).Label(alt)
	})
}

func (opts MarkdownImageOptions) showPlaceholder(key int, alt, text string) {
	ui.Row().Key(fmt.Sprintf("placeholder-%d", key)).Style(
		s.Padding(Space1, Space2+2), s.Radius(RadiusSM),
		s.NoShrink(false), s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
		s.Align(s.Center), s.Background(TokenFillSubtle),
	).Role(ui.RoleImage).Label(alt).Children(func() {
		ui.Text(text).Style(
			s.TextColor(s.Palette.TextMuted), s.FontSize(opts.CaptionSize),
			s.MinWidth(0), s.Shrink(1),
		)
	})
}

func renderImageErrorButton(key int, alt, errText string, capSize float32, onRetry func()) {
	ui.ButtonBase().Key(fmt.Sprintf("retry-%d", key)).Style(
		s.Padding(Space1, Space2+2), s.Radius(RadiusSM),
		s.NoShrink(false), s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
		s.Align(s.Center), s.Gap(Space1+2),
		s.Background(TokenFillDangerSubtle),
		s.Hover(s.Background(TokenFillDangerHover)),
		s.Pressed(s.Background(TokenFillDangerPressed)),
		s.BorderWidth(1), s.BorderColor(s.Palette.Danger),
	).Label("重试加载图片：" + alt).Tooltip(errText + "\n点击重试").
		OnClick(onRetry).Children(func() {
		ui.Icon(RotateCCWIcon).Style(
			s.FontSize(IconSM), s.TextColor(s.Palette.Danger), s.NoShrink(true),
		)
		ui.Text("加载失败（点击重试）："+alt).Style(
			s.TextColor(s.Palette.Danger), s.FontSize(capSize), s.MinWidth(0), s.Shrink(1),
		)
	})
}

func resolveImagePath(base, dest string) (path string, web bool, err error) {
	// Windows 盘符会被 URL 解析器认成协议。
	if hasWindowsDrive(dest) && IsAbsPath(dest) {
		p, err := url.PathUnescape(dest)
		return p, false, err
	}
	u, err := url.Parse(dest)
	if err != nil {
		return "", false, errors.New("图片地址无效")
	}
	switch u.Scheme {
	case "http", "https":
		return "", true, nil
	case "file":
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", false, errors.New("图片文件地址须指向本机")
		}
		// file:///C:/… 比 Windows 的绝对路径多一个斜杠。
		if trimmed, ok := strings.CutPrefix(u.Path, "/"); ok && hasWindowsDrive(trimmed) {
			u.Path = trimmed
		}
		if !IsAbsPath(u.Path) {
			return "", false, errors.New("图片文件地址缺少绝对路径")
		}
	case "":
		if u.Host != "" || u.Path == "" {
			return "", false, errors.New("图片地址缺少本地路径或 HTTP(S) 协议")
		}
	default:
		return "", false, fmt.Errorf("不支持的图片地址协议：%s", u.Scheme)
	}
	p := joinBasePath(base, u.Path)
	if strings.Contains(base, "\\") && !strings.HasPrefix(p, "/") {
		p = strings.ReplaceAll(p, "/", "\\")
	}
	return p, false, nil
}
