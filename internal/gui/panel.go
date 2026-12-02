package gui

import "slices"

// sidePanel 是主区右侧的一个面板：终端、更改或文件。
type sidePanel int

const (
	noPanel sidePanel = iota
	termPanel
	changesPanel
	filesPanel
)

// panelOpen 报告面板 p 是否开着。
func (ch *chat) panelOpen(p sidePanel) bool { return slices.Contains(ch.order, p) }

// openPanel 打开面板 p，排在已开着的面板之后；本来就开着时不动。
func (ch *chat) openPanel(p sidePanel) {
	if !ch.panelOpen(p) {
		ch.order = append(ch.order, p)
	}
}

// closePanel 关闭面板 p，其余面板保持原来的先后。
func (ch *chat) closePanel(p sidePanel) {
	ch.order = slices.DeleteFunc(ch.order, func(q sidePanel) bool { return q == p })
	if ch.sideActive == p {
		ch.sideActive = noPanel
	}
	if ch.expanded == p {
		ch.expanded = noPanel
	}
}

// preparePanelSwitching 选中切换布局的初始面板，并作废平铺打开面板时记下的宽度。
func (ch *chat) preparePanelSwitching() {
	ch.sideActive = ch.expanded
	if ch.sideActive == noPanel && len(ch.order) > 0 {
		ch.sideActive = ch.order[len(ch.order)-1]
	}
	if ch.files != nil {
		ch.files.prevWidth = 0
	}
	if ch.changes != nil {
		ch.changes.prevWidth = 0
	}
}

// panelVisible 报告 p 是否显示。切换布局中，仍打开的面板也可以留在后台。
func (a *App) panelVisible(ch *chat, p sidePanel) bool {
	if ch.expanded != noPanel {
		return ch.expanded == p
	}
	if a.prefs.SidePanelLayout == sideLayoutSwitch {
		return ch.sideActive == p
	}
	return ch.panelOpen(p)
}

// togglePanel 收起当前显示的面板，或显示目标面板。open 和 close 只在打开状态变化时调用。
func (a *App) togglePanel(p sidePanel, open, close func()) {
	ch := a.current
	if a.panelVisible(ch, p) {
		ch.closePanel(p)
		if close != nil {
			close()
		}
		a.syncWatch(ch)
		return
	}
	ch.expanded = noPanel
	if a.prefs.SidePanelLayout == sideLayoutSwitch {
		ch.sideActive = p
		if p == termPanel {
			ch.focusTerm()
		}
	}
	if !ch.panelOpen(p) {
		ch.openPanel(p)
		if open != nil {
			open()
		}
		a.syncWatch(ch)
	}
}

// toggleExpand 把面板 p 扩展到整个主区，已经扩展了就还原。终端换了位置，键盘交还给它。
func (ch *chat) toggleExpand(p sidePanel) {
	if ch.expanded == p {
		ch.expanded = noPanel
	} else {
		ch.expanded = p
	}
	if p == termPanel {
		ch.focusTerm()
	}
}
