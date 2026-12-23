package desktop

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

func (a *App) canSideChat(ch *chat) bool {
	return ch != nil && ch.ready && ch.id != "" && !ch.loading && !ch.needsReopen &&
		!ch.cwdGone && ch.caps.SideChat
}

// ensureSideChatReady 统一校验旁白入口状态，区分不支持、目录缺失、需重开与准备中。
func (a *App) ensureSideChatReady(ch *chat) bool {
	if ch == nil {
		return false
	}
	switch {
	case ch.cwdGone:
		a.askCwdGone(ch)
		return false
	case ch.needsReopen:
		a.askReopen(ch)
		return false
	case ch.agentID != "" && !ch.caps.SideChat:
		a.showToast("当前 Agent 暂不支持旁白")
		return false
	case !a.canSideChat(ch):
		a.showToast("会话正在准备中，请稍候")
		return false
	default:
		return true
	}
}

func (a *App) toggleSideChat() {
	if a.showTasks || a.current == nil {
		return
	}
	ch := a.current
	if ch.inspectorOpen && peekSig(ch.inspectorExpandedSig) {
		if !a.ensureSideChatReady(ch) {
			return
		}
		a.openSideChat(ch)
		return
	}
	if ch.side.OpenSig.Peek() {
		a.closeSideChat(ch)
		return
	}
	if !a.ensureSideChatReady(ch) {
		return
	}
	a.openSideChat(ch)
}

func (a *App) openSideChat(ch *chat) {
	if !a.ensureSideChatReady(ch) {
		return
	}
	setSig(ch.inspectorExpandedSig, false)
	ch.side.OpenSig.Set(true)
	ui.Flush()
	ch.focusSideInput()
}

func (a *App) closeSideChat(ch *chat) {
	if ch == nil {
		return
	}
	ch.side.OpenSig.Set(false)
	ui.Flush()
	ch.focusComposerNow()
}

func (a *App) sideFocused(ch *chat) bool {
	return ch != nil && ch.side.OpenSig.Peek() &&
		((ch.sideInputEl != nil && ch.sideInputEl.FocusWithin()) ||
			(ch.sideCardEl.Valid() && ch.sideCardEl.FocusWithin()))
}

func (a *App) sendSidePrompt(ch *chat, raw string) bool {
	text := strings.TrimSpace(raw)
	if text == "" || !a.ensureSideChatReady(ch) {
		return false
	}
	if ch.side.Run.Running || ch.side.Sending {
		a.showToast("旁白正在回复中，请稍候")
		return false
	}
	ch.side.Sending = true
	ch.side.Err = ""
	ch.side.Bump()
	a.openSideChat(ch)

	id, starts, opGen := ch.id, ch.starts, ch.side.OpGen
	service := a.service
	req := protocol.SendSidePromptRequest{
		SessionID: id,
		Prompt:    []protocol.ContentBlock{protocol.Text(text)},
	}
	go func() {
		_, err := service.SendSidePrompt(context.Background(), req)
		a.post(func() {
			if ch.starts != starts || ch.id != id || ch.side.OpGen != opGen {
				return
			}
			ch.side.Sending = false
			if err != nil {
				ch.side.Err = err.Error()
				if strings.TrimSpace(ch.side.InputSig.Peek()) == "" {
					ch.side.InputSig.Set(text)
				}
			}
			ch.side.Bump()
		})
	}()
	return true
}

func (a *App) cancelSideTurn(ch *chat) {
	if ch == nil || ch.id == "" || !ch.side.Run.Running {
		return
	}
	service := a.service
	req := protocol.CancelSideTurnRequest{SessionID: ch.id, RunID: ch.side.Run.RunID}
	go func() { _ = service.CancelSideTurn(context.Background(), req) }()
}

func (a *App) clearSideChat(ch *chat) {
	if ch == nil {
		return
	}
	wasOpen := ch.side.OpenSig.Peek()
	ch.side.OpenSig.Set(false)
	ch.side.InputSig.Set("")
	ch.side.Reset()
	ch.sideScroll = nil
	if ch.id != "" && ch.caps.SideChat {
		id, starts, opGen := ch.id, ch.starts, ch.side.OpGen
		service := a.service
		req := protocol.ClearSideChatRequest{SessionID: id}
		go func() {
			err := service.ClearSideChat(context.Background(), req)
			a.post(func() {
				if ch.starts != starts || ch.id != id || ch.side.OpGen != opGen {
					return
				}
				if err != nil {
					ch.side.Err = err.Error()
					ch.side.Bump()
				}
			})
		}()
	}
	if wasOpen {
		ui.Flush()
		ch.focusComposerNow()
	}
}
