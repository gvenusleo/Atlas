package mobile

import (
	"context"
	"strings"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// sideSupported 报告该会话所属的 Agent 是否支持旁白（与网络或加载态解耦）。
func (ch *chatSession) sideSupported() bool {
	if ch == nil {
		return false
	}
	if ch.id != "" {
		return ch.caps.SideChat
	}
	return ch.agentID == ""
}

// canSendSideChat 报告当前是否可向远端发起旁白请求。
func (a *App) canSendSideChat(ch *chatSession) bool {
	if ch == nil || a.client == nil || ch.loading || ch.invalidated || !ch.sideSupported() {
		return false
	}
	if ch.id != "" {
		return ch.ready
	}
	return strings.TrimSpace(ch.cwd) != ""
}

// canOpenSideChat 报告当前是否允许展开旁白 Sheet（断连时允许查看已有缓存内容）。
func (a *App) canOpenSideChat(ch *chatSession) bool {
	if ch == nil || !ch.sideSupported() {
		return false
	}
	if ch.side.HasContent() {
		return true
	}
	return a.canSendSideChat(ch)
}

func (a *App) openSideChat(ch *chatSession) {
	if ch == nil {
		return
	}
	if !ch.sideSupported() {
		a.showToast("当前 Agent 暂不支持旁白")
		return
	}
	if !a.canOpenSideChat(ch) {
		switch {
		case a.client == nil:
			a.showToast("尚未连接到桌面端")
		case ch.invalidated:
			a.showToast("会话已失效，请重新加载")
		default:
			a.showToast("会话正在准备中，请稍候")
		}
		return
	}
	a.closeAllPickers()
	ch.side.OpenSig.Set(true)
	a.sideChatOpen.Set(true)
}

func (a *App) closeSideChat() {
	a.sideChatOpen.Set(false)
	if ch := a.current; ch != nil {
		ch.side.OpenSig.Set(false)
	}
}

func (a *App) sendSidePrompt(ch *chatSession, raw string) bool {
	text := strings.TrimSpace(raw)
	if text == "" {
		return false
	}
	if ch == nil || !ch.sideSupported() {
		a.showToast("当前 Agent 暂不支持旁白")
		return false
	}
	if a.client == nil {
		a.showToast("尚未连接到桌面端")
		return false
	}
	if !a.canSendSideChat(ch) {
		if ch.invalidated {
			a.showToast("会话已失效，请重新加载")
		} else {
			a.showToast("会话正在准备中，请稍候")
		}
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

	cli := a.client
	cgen, opGen := a.connGen, ch.side.OpGen
	needCreate := ch.id == ""
	if needCreate {
		ch.starts++
		ch.starting = false
	}
	id, starts, cwd := ch.id, ch.starts, ch.cwd
	go a.dispatchSendSidePrompt(cli, cgen, ch, id, starts, opGen, needCreate, cwd, text)
	return true
}

func (a *App) dispatchSendSidePrompt(
	cli protocol.Service, cgen int, ch *chatSession,
	id string, starts int, opGen uint64, needCreate bool, cwd, text string,
) {
	ctx, cancel := withTimeout()
	defer cancel()
	if needCreate {
		createdID, ok := a.createSessionForSideChat(ctx, cli, cgen, ch, starts, opGen, cwd, text)
		if !ok {
			return
		}
		id = createdID
	}
	_, err := cli.SendSidePrompt(ctx, protocol.SendSidePromptRequest{
		SessionID: id,
		Prompt:    []protocol.ContentBlock{protocol.Text(text)},
	})
	a.post(func() {
		if a.connGen != cgen || ch.starts != starts || ch.id != id || ch.side.OpGen != opGen {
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
}

// createSessionForSideChat 为空白会话先创建远端会话；若期间界面已切换则立即关闭新建会话。
func (a *App) createSessionForSideChat(
	ctx context.Context, cli protocol.Service, cgen int, ch *chatSession,
	starts int, opGen uint64, cwd, text string,
) (string, bool) {
	resp, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		a.post(func() {
			if a.connGen != cgen || ch.starts != starts || ch.side.OpGen != opGen {
				return
			}
			ch.side.Sending = false
			ch.side.Err = "创建会话失败：" + err.Error()
			if strings.TrimSpace(ch.side.InputSig.Peek()) == "" {
				ch.side.InputSig.Set(text)
			}
			ch.side.Bump()
		})
		return "", false
	}
	adopted := make(chan bool, 1)
	a.post(func() {
		valid := a.connGen == cgen && ch.starts == starts && ch.side.OpGen == opGen
		if !valid {
			adopted <- false
			return
		}
		ch.id = resp.SessionID
		ch.ready = true
		ch.attach(resp.ConfigOptions, resp.State)
		a.chats[ch.id] = ch
		a.probeSessionRepos(ch)
		bump(ch.rev)
		adopted <- true
	})
	if !<-adopted {
		closeCtx, closeCancel := withTimeout()
		_ = cli.CloseSession(closeCtx, protocol.CloseSessionRequest{SessionID: resp.SessionID})
		closeCancel()
		return "", false
	}
	return resp.SessionID, true
}

func (a *App) cancelSideTurn(ch *chatSession) {
	cli := a.client
	if cli == nil || ch == nil || ch.id == "" || !ch.side.Run.Running {
		return
	}
	req := protocol.CancelSideTurnRequest{SessionID: ch.id, RunID: ch.side.Run.RunID}
	go func() {
		ctx, cancel := withTimeout()
		_ = cli.CancelSideTurn(ctx, req)
		cancel()
	}()
}

func (a *App) clearSideChat(ch *chatSession) {
	if ch == nil {
		return
	}
	if ch.id != "" && a.client == nil {
		a.showToast("尚未连接到桌面端")
		return
	}
	ch.side.InputSig.Set("")
	a.closeSideChat()
	ch.side.Reset()
	cli := a.client
	if cli == nil || ch.id == "" || !ch.caps.SideChat {
		return
	}
	cgen, id, starts, opGen := a.connGen, ch.id, ch.starts, ch.side.OpGen
	req := protocol.ClearSideChatRequest{SessionID: id}
	go func() {
		ctx, cancel := withTimeout()
		err := cli.ClearSideChat(ctx, req)
		cancel()
		a.post(func() {
			if a.connGen != cgen || ch.starts != starts || ch.id != id || ch.side.OpGen != opGen {
				return
			}
			if err != nil {
				ch.side.Err = err.Error()
				ch.side.Bump()
			}
		})
	}()
}
