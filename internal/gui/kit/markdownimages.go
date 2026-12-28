package kit

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/gvenusleo/atlas/internal/imaging"
)

const (
	markdownImageMaxBytes   = 20 << 20
	markdownImageTimeout    = 10 * time.Second
	markdownImageRetryGap   = 10 * time.Second
	markdownImageCacheLimit = 64
	defaultImageMaxEdge     = 2048
)

var (
	markdownImageClient = &http.Client{Timeout: markdownImageTimeout}
	errMarkdownImgBig   = errors.New("图片太大")
)

// MarkdownImageOptions 配置跨端 Markdown 图片段落的加载、样式与预览回调。
type MarkdownImageOptions struct {
	// PrepareLocal 在主线程调用，根据解析后的本地/远端文件路径返回后台加载函数。
	// 返回 nil 函数与错误时直接记为加载失败，不启动后台协程。
	PrepareLocal func(path string) (func() (ui.ImageSource, error), error)
	MaxEdge      int
	CaptionSize  float32
	OnPreview    func(src ui.ImageSource, title string)
}

// MarkdownImages 管理单个会话或文档视图的 Markdown 图片缓存，所有字段仅在主线程读写。
type MarkdownImages struct {
	base    string
	order   uint64
	entries map[string]*markdownImageEntry
}

type markdownImageEntry struct {
	src     ui.ImageSource
	loading bool
	err     string
	retryAt time.Time
	used    uint64
	rev     *ui.Signal[int]
}

// BindMarkdownBlocks 统一绑定开放公式块回退与纯图片段落渲染，供桌面端与移动端共用。
func BindMarkdownBlocks(
	o *markdown.Options, images *MarkdownImages, baseDir string, opts MarkdownImageOptions,
) {
	if images != nil && images.base != baseDir {
		*images = MarkdownImages{base: baseDir}
	}
	o.Block = func(d *parser.Document, i int) bool {
		c := ui.Current()
		block := d.Block(i)
		if block.Kind == parser.MathBlock && block.Open && o.Math != nil {
			// 开放的公式块仍会继续增长，闭合后再交给排版器。
			ShowMathSource(o, strings.TrimRight(d.Lines(i), "\n"))
			return true
		}
		if images == nil || block.Kind != parser.Paragraph {
			return false
		}
		in := d.Inlines(i)
		if !IsImageParagraph(in) {
			return false
		}
		size := cmp.Or(c.Theme().FontSize, float32(14))
		if o.Theme != nil {
			size = cmp.Or(o.Theme.FontSize, size)
		}
		images.showParagraph(c, in, size, opts)
		return true
	}
}

// ForgetLocalImages 随文档重读或保存丢弃旧的本地/远端工作区图片，保留已下载的网络图片。
func (m *MarkdownImages) ForgetLocalImages() {
	maps.DeleteFunc(m.entries, func(dest string, _ *markdownImageEntry) bool {
		u, err := url.Parse(dest)
		return err != nil || !isWebImageURL(u)
	})
}

// Clear 释放当前视图缓存的全部已解码图片，重新渲染时按需再次加载。
func (m *MarkdownImages) Clear() {
	clear(m.entries)
}

func (m *MarkdownImages) evictOverflow(keep string) {
	for len(m.entries) > markdownImageCacheLimit {
		var oldestKey string
		var oldestUsed uint64
		for k, e := range m.entries {
			if k == keep || e.loading {
				continue
			}
			if oldestKey == "" || e.used < oldestUsed {
				oldestKey, oldestUsed = k, e.used
			}
		}
		if oldestKey == "" {
			return
		}
		delete(m.entries, oldestKey)
	}
}

func (m *MarkdownImages) entry(
	c *ui.Context, dest string, opts MarkdownImageOptions,
) *markdownImageEntry {
	if m.entries == nil {
		m.entries = make(map[string]*markdownImageEntry)
	}
	m.order++
	entry := m.entries[dest]
	if entry == nil {
		entry = &markdownImageEntry{rev: ui.NewSignal(0)}
		m.entries[dest] = entry
		m.evictOverflow(dest)
	}
	entry.used = m.order
	if entry.src != nil || entry.loading || time.Now().Before(entry.retryAt) {
		return entry
	}
	fetch, err := prepareMarkdownImageFetch(m.base, dest, opts)
	if err != nil {
		entry.err = err.Error()
		entry.retryAt = time.Now().Add(markdownImageRetryGap)
		return entry
	}
	entry.loading = true
	entry.err = ""
	go func() {
		src, loadErr := fetch()
		msg := ""
		if loadErr != nil {
			msg = loadErr.Error()
		}
		c.Post(func() {
			if m.entries[dest] != entry {
				return
			}
			entry.loading = false
			entry.src = src
			entry.err = msg
			if entry.src == nil {
				entry.err = cmp.Or(entry.err, "无法加载图片")
				entry.retryAt = time.Now().Add(markdownImageRetryGap)
			}
			m.evictOverflow(dest)
			entry.rev.Set(entry.rev.Peek() + 1)
		})
	}()
	return entry
}

func (m *MarkdownImages) retry(dest string, entry *markdownImageEntry) {
	if entry == nil || entry.loading {
		return
	}
	if m.entries == nil {
		m.entries = make(map[string]*markdownImageEntry)
	}
	// 失败条目可能已被 LRU 淘汰出缓存表；点击重试时重新挂回并触发加载，避免重试按钮失效。
	if cur := m.entries[dest]; cur != nil && cur != entry {
		entry = cur
		if entry.loading {
			return
		}
	} else if cur == nil {
		m.order++
		entry.used = m.order
		m.entries[dest] = entry
		m.evictOverflow(dest)
	}
	entry.src = nil
	entry.err = ""
	entry.retryAt = time.Time{}
	entry.rev.Set(entry.rev.Peek() + 1)
}

// showParagraph 渲染纯图片段落：支持流式占位、后台加载、失败点击重试与等比缩放预览。
func (m *MarkdownImages) showParagraph(
	c *ui.Context, in []parser.Inline, size float32, opts MarkdownImageOptions,
) {
	capSize := cmp.Or(opts.CaptionSize, float32(CaptionSize))
	ui.Row().Style(s.Wrap(true), s.Gap(size*0.5), s.AlignSelf(s.Stretch)).Children(func() {
		for i := 0; i < len(in); i = in[i].Next {
			n := in[i]
			if n.Kind != parser.Image {
				continue
			}
			alt := cmp.Or(parser.PlainText(in[i+1:n.Next]), "图片")
			title := cmp.Or(n.Title, alt)
			dest := n.Dest
			if n.Pending || dest == "" {
				renderImageLoadingPill(i, alt, capSize)
				continue
			}
			entry := m.entry(c, dest, opts)
			ui.Dynamic(func() {
				entry.rev.Get()
				if entry.src == nil && !entry.loading && entry.retryAt.IsZero() {
					entry = m.entry(c, dest, opts)
				}
				renderMarkdownImageSlot(i, alt, title, capSize, entry, func() {
					m.retry(dest, entry)
				}, opts.OnPreview)
			})
		}
	})
}

func renderMarkdownImageSlot(
	key int, alt, title string, capSize float32,
	entry *markdownImageEntry, onRetry func(), onPreview func(ui.ImageSource, string),
) {
	src := entry.src
	if src == nil {
		if entry.err != "" && !entry.loading {
			renderImageErrorButton(key, alt, entry.err, capSize, onRetry)
		} else {
			renderImageLoadingPill(key, alt, capSize)
		}
		return
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Radius(RadiusSM), s.NoShrink(false), s.Shrink(1),
		s.MinWidth(0), s.MaxWidth(s.Percent(100)),
	).Label(title).Tooltip("点击查看大图").OnClick(func() {
		if onPreview != nil {
			onPreview(src, title)
		}
	})
	btn.Children(func() {
		imgStyle := s.Of(s.Radius(RadiusSM), s.MaxWidth(s.Percent(100)))
		if w, h := ui.ImageSize(src); w > 0 && h > 0 {
			// 覆盖 ui.Image 默认写入 baseStyle 的自然高度，使宽度受限时按宽高比等比缩放。
			imgStyle = s.Of(imgStyle, s.Height(s.Auto), s.AspectRatio(w/h))
		}
		ui.Image(func() ui.ImageSource { return src }).Style(imgStyle).Label(alt)
	})
}

func renderImageLoadingPill(key int, alt string, capSize float32) {
	ui.Row().Key(key).Style(
		s.Padding(Space1, Space2+2), s.Radius(RadiusSM),
		s.NoShrink(false), s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
		s.Align(s.Center), s.Gap(Space1+2), s.Background(TokenFillSubtle),
	).Role(ui.RoleImage).Label(alt).Children(func() {
		ui.Text("正在加载："+alt).Style(
			s.TextColor(s.Palette.TextMuted), s.FontSize(capSize), s.MinWidth(0), s.Shrink(1),
		)
	})
}

func renderImageErrorButton(key int, alt, errText string, capSize float32, onRetry func()) {
	ui.ButtonBase().Key(key).Style(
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

func isWebImageURL(u *url.URL) bool { return u.Scheme == "http" || u.Scheme == "https" }

func prepareMarkdownImageFetch(
	base, dest string, opts MarkdownImageOptions,
) (func() (ui.ImageSource, error), error) {
	maxEdge := cmp.Or(opts.MaxEdge, defaultImageMaxEdge)
	// Windows 盘符会被 URL 解析器认成协议。
	if hasWindowsDrive(dest) && IsAbsPath(dest) {
		p, err := url.PathUnescape(dest)
		if err != nil {
			return nil, err
		}
		return prepareLocalImage(opts.PrepareLocal, p)
	}
	u, err := url.Parse(dest)
	if err != nil {
		return nil, err
	}
	if isWebImageURL(u) {
		return func() (ui.ImageSource, error) {
			return fetchWebMarkdownImage(u, maxEdge)
		}, nil
	}
	p, err := resolveLocalImagePath(base, u)
	if err != nil {
		return nil, err
	}
	return prepareLocalImage(opts.PrepareLocal, p)
}

func resolveLocalImagePath(base string, u *url.URL) (string, error) {
	switch u.Scheme {
	case "file":
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", errors.New("图片文件地址须指向本机")
		}
		// file:///C:/… 比 Windows 的绝对路径多一个斜杠。
		if trimmed, ok := strings.CutPrefix(u.Path, "/"); ok && hasWindowsDrive(trimmed) {
			u.Path = trimmed
		}
		if !IsAbsPath(u.Path) {
			return "", errors.New("图片文件地址缺少绝对路径")
		}
	case "":
		if u.Host != "" || u.Path == "" {
			return "", errors.New("图片地址缺少本地路径或 HTTP(S) 协议")
		}
	default:
		return "", fmt.Errorf("不支持的图片地址协议：%s", u.Scheme)
	}
	p := joinBasePath(base, u.Path)
	if strings.Contains(base, "\\") && !strings.HasPrefix(p, "/") {
		p = strings.ReplaceAll(p, "/", "\\")
	}
	return p, nil
}

func prepareLocalImage(
	prepare func(string) (func() (ui.ImageSource, error), error), p string,
) (func() (ui.ImageSource, error), error) {
	if prepare == nil {
		return nil, errors.New("当前环境不支持读取本地图片")
	}
	return prepare(p)
}

func fetchWebMarkdownImage(u *url.URL, maxEdge int) (ui.ImageSource, error) {
	resp, err := markdownImageClient.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载图片失败，HTTP 状态码 %d", resp.StatusCode)
	}
	data, err := readLimitedImage(resp.Body)
	if err != nil {
		return nil, err
	}
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isSVG := kind == "image/svg+xml" ||
		strings.EqualFold(path.Ext(resp.Request.URL.Path), ".svg")
	return DecodePreviewImage(data, isSVG, maxEdge)
}

func readLimitedImage(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, markdownImageMaxBytes+1))
	if err == nil && len(data) > markdownImageMaxBytes {
		return nil, errMarkdownImgBig
	}
	return data, err
}

// DecodePreviewImage 将原始字节解码为 SVG 或按 maxEdge 预缩放的位图预览。
func DecodePreviewImage(data []byte, svg bool, maxEdge int) (ui.ImageSource, error) {
	if svg {
		img, err := ui.ParseSVG(data)
		if err != nil {
			return nil, fmt.Errorf("无法解析 SVG：%w", err)
		}
		return img, nil
	}
	img, err := imaging.Decode(data, cmp.Or(maxEdge, defaultImageMaxEdge))
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(img), nil
}
