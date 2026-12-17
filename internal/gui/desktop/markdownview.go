package desktop

import (
	"cmp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

func (a *App) initMarkdown() {
	math := kit.NewMathRenderer()
	kit.InitMarkdownOptions(&a.md, bodySize, codeSize, math)
	kit.InitMarkdownOptions(&a.mdNote, uiSize, codeSize, math)
	kit.InitMarkdownOptions(&a.mdFile, bodySize, codeSize, math)
	a.mdFile.Theme = a.md.Theme
}

// makeMarkdownOptions 为单个 Markdown 视图生成独立的选项副本，避免不同视图共享回调时相互覆盖。
func (a *App) makeMarkdownOptions(
	base *markdown.Options, images *markdownImages, anchor *ui.Signal[string], baseDir string,
	layouts *mermaidLayouts, scroll *ui.ScrollState, scrollEl *ui.Element,
	getView func() *markdown.ViewElement,
) *markdown.Options {
	k := a.peekCodeThemeKey()
	var mdTheme *markdown.Theme
	if base.Theme != nil {
		th := *base.Theme
		th.Link = s.Palette.Accent
		th.CodeColors = markdownCodeColors(schemeByID(k.Palette))
		th.CodeFont = k.CodeFont
		mdTheme = &th
	}
	o := &markdown.Options{
		Theme:              mdTheme,
		Extensions:         base.Extensions,
		PreserveLineBreaks: base.PreserveLineBreaks,
		Math:               base.Math,
		InlineMath:         base.InlineMath,
		Reveal:             base.Reveal,
		ShareSelection:     base.ShareSelection,
	}
	o.EnableFrontmatter()
	if images.base != baseDir {
		*images = markdownImages{base: baseDir}
	}
	// MyGo 在构建段落时调用 Block。图片在这里逐张处理，地址尚未写完的只显示占位。
	o.Block = func(d *parser.Document, i int) bool {
		c := ui.Current()
		block := d.Block(i)
		if block.Kind == parser.MathBlock && block.Open && o.Math != nil {
			// 开放的公式块仍会继续增长，闭合后再交给排版器。
			kit.ShowMathSource(o, strings.TrimRight(d.Lines(i), "\n"))
			return true
		}
		if block.Kind != parser.Paragraph {
			return false
		}
		in := d.Inlines(i)
		if !kit.IsImageParagraph(in) {
			return false
		}
		size := cmp.Or(c.Theme().FontSize, 14)
		if o.Theme != nil {
			size = cmp.Or(o.Theme.FontSize, size)
		}
		images.showParagraph(in, size, a.openLightbox)
		return true
	}
	a.mermaid.UseCodeBlocks(o, layouts, scroll, scrollEl)
	a.useLinks(o, anchor, baseDir, getView)
	return o
}

func (m *markdownImages) showParagraph(
	in []parser.Inline, size float32, preview func(ui.ImageSource, string),
) {
	ui.Row().Style(s.Wrap(true), s.Gap(size*0.5), s.AlignSelf(s.Stretch)).Children(func() {
		for i := 0; i < len(in); i = in[i].Next {
			n := in[i]
			if n.Kind != parser.Image {
				continue
			}
			alt := cmp.Or(parser.PlainText(in[i+1:n.Next]), "图片")
			title := cmp.Or(n.Title, alt)
			dest := n.Dest
			pending := n.Pending || dest == ""
			key := i
			if pending {
				ui.Row().Key(key).Style(
					s.Padding(space1, space2+2), s.Radius(radiusSM),
					s.Align(s.Center), s.Gap(space1+2), s.Background(tokenFillSubtle),
				).Role(ui.RoleImage).Label(alt).Children(func() {
					ui.Text("正在加载："+alt).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(captionSize))
				})
				continue
			}
			entry := m.entry(dest)
			ui.Dynamic(func() {
				entry.rev.Get()
				if entry.src == nil && !entry.loading && entry.retryAt.IsZero() {
					entry = m.entry(dest)
				}
				src := entry.src
				if src == nil {
					if entry.err != "" && !entry.loading {
						ui.ButtonBase().Key(key).Style(
							s.Padding(space1, space2+2), s.Radius(radiusSM),
							s.Align(s.Center), s.Gap(space1+2),
							s.Background(tokenFillDangerSubtle),
							s.Hover(s.Background(tokenFillDangerHover)),
							s.Pressed(s.Background(tokenFillDangerPressed)),
							s.BorderWidth(1), s.BorderColor(s.Palette.Danger),
						).Label("重试加载图片：" + alt).
							Tooltip(entry.err + "\n点击重试").
							OnClick(func() { m.retry(dest) }).Children(func() {
							ui.Icon(rotateCCWIcon).Style(s.FontSize(iconSM), s.TextColor(s.Palette.Danger))
							ui.Text("加载失败（点击重试）："+alt).Style(
								s.TextColor(s.Palette.Danger), s.FontSize(captionSize),
							)
						})
					} else {
						ui.Row().Key(key).Style(
							s.Padding(space1, space2+2), s.Radius(radiusSM),
							s.Align(s.Center), s.Gap(space1+2), s.Background(tokenFillSubtle),
						).Role(ui.RoleImage).Label(alt).Children(func() {
							ui.Text("正在加载："+alt).Style(
								s.TextColor(s.Palette.TextMuted), s.FontSize(captionSize),
							)
						})
					}
					return
				}
				btn := ui.ButtonBase().Key(key).Style(
					s.Radius(radiusSM), s.NoShrink(false), s.Shrink(1),
					s.MinWidth(0), s.MaxWidth(s.Percent(100)),
				).Label(title).
					Tooltip("点击查看大图").OnClick(func() {
					if preview != nil {
						preview(src, title)
					}
				})
				btn.Children(func() {
					imgStyle := s.Of(s.Radius(radiusSM), s.MaxWidth(s.Percent(100)))
					if w, h := ui.ImageSize(src); w > 0 && h > 0 {
						imgStyle = s.Of(imgStyle, s.AspectRatio(w/h))
					}
					ui.Image(func() ui.ImageSource { return src }).Style(imgStyle).Label(alt)
				})
			})
		}
	})
}
