package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// planPanel 在输入卡上方以可折叠卡片展示 Agent 推送的活跃计划，直接复用 kit.PlanPanel。
func (a *App) planPanel(ch *chat) {
	kit.PlanPanel(func() []protocol.PlanState {
		ch.stateRev.Get()
		return ch.plans
	}, ch.planOpen, func(md string) {
		ui.DynamicOn(a.codeThemeKey, func(codeThemeKey) {
			var view *markdown.ViewElement
			opts := a.makeMarkdownOptions(
				&a.mdNote, &ch.mdImages, ch.planAnchorSig, ch.cwd, &ch.planMermaid, nil, nil,
				func() *markdown.ViewElement { return view },
			)
			view = markdown.View(md, opts)
		})
	})
}
