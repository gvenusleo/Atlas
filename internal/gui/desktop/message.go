package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
)

const (
	badgeHeight = controlHeightSM - space1
	copiedFor   = kit.CopiedFor
)

var (
	codeFont     = editor.Font{Family: monoFamily, Size: codeSize}
	actionFadeIn = kit.ActionFadeIn
	runStatusRow = kit.RunStatusRow
)

func diffPill(counts func() (int, int)) ui.Element { return kit.DiffPill(counts) }
func truncate(str string, n int) string            { return kit.Truncate(str, n) }
func readOnlyCode(text string, lang *editor.Language, label string) *editor.State {
	return kit.ReadOnlyCode(text, lang, codeFont, label)
}

func (a *App) streamViewOptions(ch *chat) *kit.StreamViewOptions {
	return &kit.StreamViewOptions{
		TouchMode: false,
		Cwd:       ch.cwd,
		RunSig:    ch.runSig,
		ClockTick: a.clockTick,
		Visible: func() bool {
			return a.currentSig.Get() == ch && !a.showTasksSig.Get()
		},
		HoldPlace: func() {
			if ch.listEl != nil {
				ch.listEl.HoldPlace()
			}
		},
		CodeTheme:      func() *editor.Theme { return codeTheme(a.peekScheme()) },
		CodeFont:       func() editor.Font { return codeFont },
		CodeFontFamily: a.codeFontFamily,
		RenderMarkdown: func(it *kit.Item) {
			a.showItemMarkdown(ch, it)
		},
		RenderPictures: func(pics []*kit.Picture, user bool) {
			if user {
				for _, p := range pics {
					a.userPicture(p)
				}
				return
			}
			if len(pics) > 0 {
				a.picturePreview(pics[0])
			}
		},
		OnOpenFile: func(target string, line int) {
			a.openLinkPath(target, line, 0, "")
		},
		OnRefillInput: func(text string) {
			ch.setInput(text)
			ch.focusComposerNow()
		},
		SubagentsSig: ch.subagentsSig,
		OnOpenSubagent: func(id string) {
			a.openSubagentPanel(ch, id)
		},
	}
}

// blockView 构建消息列表的一行，直接复用 kit.RenderBlock。
func (a *App) blockView(ch *chat, cb *chatBlock) {
	kit.RenderBlock(cb, a.streamViewOptions(ch))
}

func (a *App) showItemMarkdown(ch *chat, it *item) {
	base := &a.mdNote
	if it.Kind == kit.ItemAssistant {
		base = &a.md
	}
	// MyGo markdown.build 挂载时按值拷贝主题并缓存代码块 spans，仅在配色或代码字体变化时重建。
	ui.DynamicOn(a.codeThemeKey, func(codeThemeKey) {
		opts := a.makeMarkdownOptions(
			base, &ch.mdImages, nil, ch.cwd, &it.Mermaid, nil, nil,
		)
		if it.Kind == kit.ItemAssistant && !it.DoneSig.Peek() {
			if it.StreamRendered {
				opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
			}
			it.StreamRendered = true
		}
		markdown.Stream(it.TextSig, it.DoneSig, opts)
	})
}

// runStatus 复用 kit.RunStatusView 渲染列表尾项加载动画与整轮连续运行时长。
func (a *App) runStatus(ch *chat, alpha *ui.Animated) {
	kit.RunStatusView(ch.taskRunSig, &ch.lastRunText, func() bool {
		return a.currentSig.Get() == ch && !a.showTasksSig.Get()
	}, alpha)
}
