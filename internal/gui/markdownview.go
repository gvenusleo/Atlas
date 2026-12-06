package gui

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func (a *App) initMarkdown() {
	a.md.Theme = &markdown.Theme{
		FontSize:     bodySize,
		CodeSize:     float32(codeSize) / bodySize,
		LineHeight:   1.6,
		BlockSpacing: 0.7,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.55, Weight: 600, Rule: true},
			{Size: 1.35, Weight: 600, Rule: true},
			{Size: 1.15, Weight: 600},
			{Size: 1.0, Weight: 600},
			{Size: 0.95, Weight: 600},
			{Size: 0.9, Weight: 600},
		},
	}
	a.mdNote.Theme = new(*a.md.Theme)
	a.mdNote.Theme.FontSize = uiSize
	// 代码字号用正文字号的比例表示，各处都折算为相同的字号。
	a.mdNote.Theme.CodeSize = float32(codeSize) / uiSize
	a.mdFile.Theme = a.md.Theme
	// 按字显示，让没有词间空格的中文也能匀速出现。
	reveal := &markdown.Reveal{Unit: markdown.ByCharacter}
	for _, o := range []*markdown.Options{&a.md, &a.mdNote, &a.mdFile} {
		o.Reveal = reveal
		o.Extensions = parser.Default | parser.ExtDollarMath
		o.EnableFrontmatter()
	}
	a.initMarkdownMath()
}

func (a *App) useMarkdown(
	o *markdown.Options, images *markdownImages, anchor *string, base string,
	layouts *mermaidLayouts, scroll *ui.ScrollState,
) {
	if images.base != base {
		*images = markdownImages{base: base}
	}
	// MyGo 在构建段落时调用 Block。图片在这里逐张处理，地址尚未写完的只显示占位。
	o.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		block := d.Block(i)
		if block.Kind == parser.MathBlock && block.Open && o.Math != nil {
			// 开放的公式块仍会继续增长，闭合后再交给排版器。
			showMathSource(c, o, strings.TrimRight(d.Lines(i), "\n"))
			return true
		}
		if block.Kind != parser.Paragraph {
			return false
		}
		in := d.Inlines(i)
		if !isImageParagraph(in) {
			return false
		}
		size := cmp.Or(c.Theme().FontSize, 14)
		if o.Theme != nil {
			size = cmp.Or(o.Theme.FontSize, size)
		}
		images.showParagraph(c, in, size, a.openLightbox)
		return true
	}
	a.mermaid.useCodeBlocks(o, layouts, scroll)
	a.useLinks(o, anchor, base)
}

// isImageParagraph 沿用 MyGo 对图片段落的判定，混有文字的段落交给默认渲染器。
func isImageParagraph(in []parser.Inline) bool {
	hasImage := false
	for i := 0; i < len(in); i = in[i].Next {
		switch n := in[i]; n.Kind {
		case parser.Image:
			hasImage = true
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return hasImage
}

func (m *markdownImages) showParagraph(
	c *ui.Context, in []parser.Inline, size float32, preview func(ui.ImageSource, string),
) {
	t := c.Theme()
	ui.Row(c).Wrap().Gap(size * 0.5).AlignSelf(ui.Stretch).Children(func() {
		for i := 0; i < len(in); i = in[i].Next {
			n := in[i]
			if n.Kind != parser.Image {
				continue
			}
			alt := cmp.Or(parser.PlainText(in[i+1:n.Next]), "图片")
			var src ui.ImageSource
			var loadingImg bool
			var loadErr string
			if !n.Pending && n.Dest != "" {
				src, loadingImg, loadErr = m.getImage(c, n.Dest)
			} else {
				loadingImg = true
			}
			if src == nil {
				if loadErr != "" && !loadingImg {
					dest := n.Dest
					btn := ui.ButtonBase(c.Key(i)).Padding(space1, space2+2).Radius(radiusSM).
						AlignItems(ui.Center).Gap(space1+2).Background(bannerBg(t.Danger)).
						Border(1, t.Danger).Role(ui.RoleImage).Label(alt).
						Tooltip(loadErr + "\n点击重试").
						OnClick(func() { m.retry(dest) })
					btn.Children(func() {
						ui.Icon(c, rotateCCWIcon).FontSize(iconSM).TextColor(t.Danger)
						ui.Text(c, "加载失败（点击重试）："+alt).TextColor(t.Danger).
							FontSize(captionSize)
					})
				} else {
					ui.Row(c.Key(i)).Padding(space1, space2+2).Radius(radiusSM).
						AlignItems(ui.Center).Gap(space1 + 2).Background(fillSubtle(t)).
						Role(ui.RoleImage).Label(alt).Children(func() {
						ui.Text(c, "正在加载："+alt).TextColor(t.TextMuted).FontSize(captionSize)
					})
				}
				continue
			}
			title := cmp.Or(n.Title, alt)
			btn := ui.ButtonBase(c.Key(i)).Radius(radiusSM).Label(title).
				Tooltip("点击查看大图").OnClick(func() {
				if preview != nil {
					preview(src, title)
				}
			})
			btn.Children(func() {
				img := ui.Image(c, src).Radius(radiusSM).MaxWidthPercent(100).Label(alt)
				if w, h := ui.ImageSize(src); w > 0 && h > 0 {
					img.AspectRatio(w / h)
				}
			})
		}
	})
}
