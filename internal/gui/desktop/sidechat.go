package desktop

import (
	"context"
	"errors"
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
	case ch.ready && !ch.caps.SideChat:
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
	if a.branchSwitchPending(ch.cwd, ch.branch.dir) {
		a.showToast(branchSwitchWait)
		return false
	}
	if a.worktreeBlocked(ch.cwd) {
		a.showToast("工作树正在维护，请稍后再试")
		return false
	}
	if ch.side.Run.Running || ch.side.Sending || ch.side.Clearing {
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
		resp, err := service.SendSidePrompt(context.Background(), req)
		a.post(func() {
			if ch.starts != starts || ch.id != id || ch.side.OpGen != opGen {
				return
			}
			if err != nil {
				ch.side.Sending = false
				ch.side.Err = err.Error()
				if strings.TrimSpace(ch.side.InputSig.Peek()) == "" {
					ch.side.InputSig.Set(text)
				}
				ch.side.Bump()
				return
			}
			ch.side.ApplyRunStart(resp.Run)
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
	if ch == nil || ch.side.Clearing {
		return
	}
	wasOpen := ch.side.OpenSig.Peek()
	ch.side.InputSig.Set("")
	ch.sideScroll = nil
	// 未打开或已失效的会话仅清理本地状态，避免反复请求远端触发 ErrNotFound 死循环。
	if ch.id == "" || !ch.caps.SideChat || !ch.ready || ch.needsReopen || ch.cwdGone {
		ch.side.ClearLocal()
		if wasOpen {
			ui.Flush()
			ch.focusComposerNow()
		}
		return
	}
	ch.side.Clearing = true
	ch.side.Err = ""
	ch.side.Bump()
	id, starts, opGen := ch.id, ch.starts, ch.side.OpGen
	service := a.service
	req := protocol.ClearSideChatRequest{SessionID: id}
	go func() {
		err := service.ClearSideChat(context.Background(), req)
		a.post(func() {
			if ch.starts != starts || ch.id != id {
				return
			}
			if err != nil {
				if ch.side.OpGen != opGen {
					return
				}
				ch.side.Clearing = false
				if errors.Is(err, protocol.ErrNotFound) {
					ch.side.ClearLocal()
				} else {
					ch.side.Err = err.Error()
					ch.side.Bump()
				}
				return
			}
			ch.side.Clearing = false
			ch.side.Bump()
			if wasOpen && a.current == ch && !ch.side.OpenSig.Peek() {
				ui.Flush()
				ch.focusComposerNow()
			}
		})
	}()
}
