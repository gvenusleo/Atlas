package gui

import (
	"context"
	_ "embed"
	"log"
	"slices"

	"github.com/caelyreth/untie"
	untiemygo "github.com/caelyreth/untie/contrib/mygo"
	"github.com/caelyreth/untie/render"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

//go:embed mathfonts/NewCMMath-Book.otf
var mathFont []byte

const mathSourceLimit = 4096

func (a *App) initMarkdownMath() {
	fonts, err := untie.LoadMathFont(mathFont)
	if err != nil {
		log.Printf("无法加载数学字体：%v", err)
		return
	}
	r, err := untiemygo.New(fonts, untiemygo.Options{
		BaseSize: bodySize, CacheEntries: 512,
		Draw: untiemygo.DrawOptions{Padding: 4, Align: render.AlignCenter},
		// 首次排版在渲染时完成，限制单个公式的工作量。
		Limits: untie.Limits{
			MaxSourceBytes: mathSourceLimit, MaxTokens: 2048, MaxExpandedTokens: 4096,
			MaxNodes: 1024, MaxMacroExpansions: 256, MaxTableCells: 128,
			MaxOutputItems: 2048, MaxPathSegments: 16384,
		},
	})
	if err != nil {
		log.Printf("无法初始化公式渲染器：%v", err)
		return
	}
	bindMarkdownMath(r, &a.md)
	bindMarkdownMath(r, &a.mdNote)
	bindMarkdownMath(r, &a.mdFile)
}

func bindMarkdownMath(r *untiemygo.Renderer, o *markdown.Options) {
	r.BindMarkdown(o)
	o.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		if !canRenderMath(r, tex, untie.Inline, untie.Style{Size: size}) {
			return markdown.InlineObject{}, false
		}
		return r.InlineMath(tex, size)
	}
	o.Math = func(c *ui.Context, tex string) {
		if canRenderMath(r, tex, untie.Display, untie.Style{GenerateAlt: true}) {
			r.DisplayMath(c, tex)
			return
		}
		showMathSource(c, o, tex)
	}
}

func showMathSource(c *ui.Context, o *markdown.Options, tex string) {
	ui.ScrollHorizontal(c).AlignSelf(ui.Stretch).Children(func() {
		ui.Text(c, tex).Font(o.Theme.CodeFont).FontSize(codeSize).
			TextColor(c.Theme().TextMuted).NoWrap().Selectable()
	})
}

// canRenderMath 区分正常布局与 Untie 用占位符恢复的解析或布局错误。
func canRenderMath(r *untiemygo.Renderer, tex string, mode untie.Mode, style untie.Style) bool {
	if len(tex) > mathSourceLimit {
		return false
	}
	result, err := r.Render(context.Background(), tex, mode, style)
	return err == nil && result.Box != nil && !slices.ContainsFunc(result.Diagnostics,
		func(d untie.Diagnostic) bool { return d.Severity == untie.SeverityError })
}
