package desktop

import "github.com/egoist/mygo/ui"

// sidePanel 是右侧检查器的四个页签：子代理、终端、更改、文件。
type sidePanel int

const (
	_ sidePanel = iota
	subagentPanel
	termPanel
	changesPanel
	filesPanel
)

// panelOpen 用于渲染和监视，隐藏的页签保留状态。
func (ch *chat) panelOpen(p sidePanel) bool {
	return ch.inspectorOpen && ch.inspectorTab == p
}

func (a *App) togglePanel(p sidePanel) {
	ch := a.current
	if p == changesPanel && !a.hasRepos(ch) {
		return
	}
	if a.showTasks {
		a.setShowTasks(false)
		a.switchInspectorTab(ch, p)
		return
	}
	if ch.panelOpen(p) {
		a.closeInspector(ch)
		return
	}
	a.switchInspectorTab(ch, p)
}

// switchInspectorTab 在检查器顶栏页签间切换，确保目标页签已初始化并同步监视。
func (a *App) switchInspectorTab(ch *chat, p sidePanel) {
	if ch.panelOpen(p) || p == changesPanel && !a.hasRepos(ch) ||
		p == subagentPanel && !ch.hasSubagents() {
		return
	}
	prev := ch.inspectorTab
	ch.setInspectorOpen(true)
	ch.setInspectorTab(p)
	if prev == subagentPanel && p != subagentPanel {
		a.closeSubagentSubscription(ch)
	}
	switch p {
	case subagentPanel:
		id := ""
		if ch.subagentView != nil {
			id = ch.subagentView.ActiveID
		}
		a.selectSubagent(ch, id)
	case changesPanel:
		a.openChangesPanel(ch)
	case filesPanel:
		a.openFilesPanel(ch)
	case termPanel:
		if len(ch.terms) == 0 {
			a.newTerminal(ch)
		}
		ui.Flush()
		ch.focusTerm()
	}
	a.syncWatch(ch)
}

// closeInspector 收起右侧检查器，并取消扩展态。
func (a *App) closeInspector(ch *chat) {
	a.closeSubagentSubscription(ch)
	ch.setInspectorOpen(false)
	setSig(ch.inspectorExpandedSig, false)
	a.syncWatch(ch)
}

// closePanel 关闭指定页签；若是当前页签则收起检查器。
func (ch *chat) closePanel(p sidePanel) {
	if ch.inspectorTab == p {
		ch.setInspectorOpen(false)
		setSig(ch.inspectorExpandedSig, false)
	}
}

// closePanels 释放会话的本地资源，并使在途的会话和文件监视结果失效。
func (ch *chat) closePanels() {
	ch.starts++
	ch.closeTerms()
	ch.closeFiles()
	ch.stopWatch()
	ch.stopWatchHead()
}

func (a *App) closeAllPanels() {
	for _, ch := range a.allOpenChats() {
		a.closeSubagentSubscription(ch)
		ch.closePanels()
	}
}

// toggleExpand 在主区扩展或还原检查器。
func (ch *chat) toggleExpand(p sidePanel) {
	if !ch.inspectorOpen {
		return
	}
	setSig(ch.inspectorExpandedSig, !peekSig(ch.inspectorExpandedSig))
	if p == termPanel {
		ui.Flush()
		ch.focusTerm()
	}
}
