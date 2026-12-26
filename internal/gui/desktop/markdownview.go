package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

type markdownImages = kit.MarkdownImages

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
) *markdown.Options {
	k := a.peekCodeThemeKey()
	o := kit.CloneMarkdownOptions(base, k.Palette, k.CodeFont)
	kit.BindMarkdownBlocks(o, images, baseDir, kit.MarkdownImageOptions{
		PrepareLocal: func(p string) (func() (ui.ImageSource, error), error) {
			return func() (ui.ImageSource, error) {
				src, _, err := readImageFile(p)
				return src, err
			}, nil
		},
		MaxEdge:     imageEdge,
		CaptionSize: captionSize,
		OnPreview:   a.openLightbox,
	})
	a.mermaid.UseCodeBlocks(o, layouts, scroll, scrollEl)
	a.useLinks(o, anchor, baseDir)
	return o
}
