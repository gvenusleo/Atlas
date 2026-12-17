package mobile

import (
	"context"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/ws"
)

// connect 校验地址并在后台建立到桌面端的 WebSocket 连接。
// 每次调用递增 connGen，连接返回时若代次已过期则立刻关闭新连接，避免旧请求覆盖当前状态。
func (a *App) connect(rawURL string) {
	target, err := ws.NormalizeURL(rawURL)
	if err != nil {
		a.connState = connError
		a.connErr = err.Error()
		bump(a.connRev)
		return
	}
	switchingServer := a.serverURL != "" && a.serverURL != target
	a.manualDisconnect = false
	a.serverURL = target
	a.urlInput.Set(target)
	a.prefs.ServerURL = target
	a.savePrefs()
	if switchingServer {
		a.clearServerState()
	}

	a.connGen++
	gen := a.connGen
	if old := a.client; old != nil {
		a.client = nil
		go func() { _ = old.Close() }()
	}
	a.resetInFlightState()
	a.connState = connConnecting
	a.connErr = ""
	bump(a.connRev)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		cli, err := ws.Dial(ctx, target, a, ws.ClientOptions{})
		cancel()
		a.post(func() {
			if a.connGen != gen {
				if cli != nil {
					go func() { _ = cli.Close() }()
				}
				return
			}
			if err != nil {
				a.connState = connError
				a.connErr = "连接失败：" + err.Error()
				bump(a.connRev)
				return
			}
			a.client = cli
			a.connState = connConnected
			a.connErr = ""
			a.connectOpen.Set(false)
			bump(a.connRev)
			mygo.Haptics.Success()
			a.watchDisconnect(gen, cli)
			a.onConnected()
		})
	}()
}

func (a *App) watchDisconnect(gen int, cli *ws.Client) {
	go func() {
		<-cli.Done()
		err := cli.Err()
		a.post(func() {
			if a.connGen != gen || a.client != cli {
				return
			}
			a.client = nil
			a.connState = connError
			if err != nil {
				a.connErr = "连接已断开：" + err.Error()
			} else {
				a.connErr = "连接已断开"
			}
			a.resetInFlightState()
			bump(a.connRev)
		})
	}()
}

// disconnect 主动断开当前桌面端连接，并标记 manualDisconnect 以防回前台立即重连。
func (a *App) disconnect() {
	a.manualDisconnect = true
	a.connGen++
	if cli := a.client; cli != nil {
		a.client = nil
		go func() { _ = cli.Close() }()
	}
	a.connState = connDisconnected
	a.connErr = ""
	a.resetInFlightState()
	bump(a.connRev)
}

// resetInFlightState 清理断连或切服时被中断的在途状态标记，避免按钮永久处于禁用态。
func (a *App) resetInFlightState() {
	a.sessionsLoading = false
	a.sessionsRefreshing.Set(false)
	a.newCreating.Set(false)
	a.renameBusy.Set(false)
	for _, ch := range a.chats {
		ch.ready = false
		ch.loading = false
		ch.paging = false
		ch.sending = false
		ch.choosing = false
		ch.pending = nil
		bump(ch.rev)
	}
	bump(a.sessionsRev)
}

// clearServerState 切换目标桌面端地址时清空旧主机的会话与目录缓存。
func (a *App) clearServerState() {
	clear(a.chats)
	a.sessions = nil
	a.workspaces = nil
	a.defaultCwd = ""
	a.agents = nil
	a.sessionsErr = ""
	a.activeChatID = ""
	a.restored.SessionID = ""
	a.activeChatSig.Set(nil)
	a.optionsOpen.Set(false)
	if a.router.Path() != "/" {
		a.router.Replace("/")
	}
	bump(a.sessionsRev)
}

// ensureConnected 在应用回到前台或网络恢复时自动重连，已连接、连接中或用户主动断开时跳过。
func (a *App) ensureConnected() {
	if a.manualDisconnect || a.serverURL == "" {
		return
	}
	if a.connState == connConnected || a.connState == connConnecting {
		return
	}
	a.connect(a.serverURL)
}

func (a *App) onConnected() {
	a.refreshSessions()
	if a.activeChatID != "" {
		if ch := a.chats[a.activeChatID]; ch != nil {
			a.openSavedChat(ch)
		}
		return
	}
	if a.restored.SessionID != "" {
		id := a.restored.SessionID
		a.restored.SessionID = ""
		a.openChatByID(id)
	}
}

func (a *App) connStatusText() string {
	switch a.connState {
	case connConnected:
		return "已连接"
	case connConnecting:
		return "连接中…"
	case connError:
		return "已断开"
	default:
		return "未连接"
	}
}
