package mobile

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/ws"
)

// connSubscriber 绑定单次连接代次，避免异步关闭中的旧连接通知污染新连接状态。
type connSubscriber struct {
	app *App
	gen int
}

func (s connSubscriber) Receive(n protocol.Notification) {
	s.app.post(func() {
		if s.app.connGen != s.gen {
			return
		}
		s.app.handleNotification(n)
	})
}

func (a *App) applyCredentials(creds remoteCredentials, persist bool) {
	a.serverURL = strings.TrimSpace(creds.ServerURL)
	a.fingerprint = strings.TrimSpace(creds.Fingerprint)
	a.token = strings.TrimSpace(creds.Token)
	a.deviceID = strings.TrimSpace(creds.DeviceID)
	if persist {
		a.saveCredentials()
	}
}

func (a *App) connectCurrent() {
	a.connectGoHome = true
	a.connectWith(a.serverURL, a.fingerprint, a.token, a.deviceID)
}

func (a *App) connectBackground() {
	a.connectGoHome = false
	a.connectWith(a.serverURL, a.fingerprint, a.token, a.deviceID)
}

func validateConnectTarget(rawURL, rawFP string) (target, fp string, err error) {
	target, err = ws.NormalizeURL(rawURL)
	if err != nil {
		return "", "", err
	}
	fp, err = ws.NormalizeFingerprint(rawFP)
	if err != nil {
		return "", "", err
	}
	if fp != "" && strings.HasPrefix(target, "ws://") {
		return "", "", errors.New("配置了证书指纹时必须使用 wss:// 加密连接")
	}
	return target, fp, nil
}

// connectWith 校验地址与指纹并在后台建立到桌面端的 WebSocket 连接。
// 每次调用递增 connGen，连接返回时若代次已过期则立刻关闭新连接，避免旧请求覆盖当前状态。
func (a *App) connectWith(rawURL, rawFP, rawToken, deviceID string) {
	target, fp, err := validateConnectTarget(rawURL, rawFP)
	if err != nil {
		a.connState = connError
		a.connErr = err.Error()
		a.finishBoot()
		bump(a.connRev)
		return
	}
	switchingServer := a.serverURL != "" && a.serverURL != target
	a.manualDisconnect = false
	a.authRevoked = false
	a.applyCredentials(remoteCredentials{
		ServerURL:   target,
		Fingerprint: fp,
		Token:       strings.TrimSpace(rawToken),
		DeviceID:    deviceID,
	}, true)
	if switchingServer {
		a.clearServerState()
	}

	a.connGen++
	gen := a.connGen
	a.closeActiveClient()
	a.resetInFlightState()
	a.connState = connConnecting
	a.connErr = ""
	a.pairErr = ""
	bump(a.connRev)

	tok := a.token
	sub := connSubscriber{app: a, gen: gen}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		cli, err := ws.Dial(ctx, target, sub, ws.ClientOptions{
			Fingerprint: fp,
			Token:       tok,
		})
		cancel()
		a.post(func() { a.finishDial(gen, cli, err) })
	}()
}

func (a *App) closeActiveClient() {
	if old := a.client; old != nil {
		a.client = nil
		go func() { _ = old.Close() }()
	}
}

func (a *App) finishDial(gen int, cli *ws.Client, err error) {
	if a.connGen != gen {
		if cli != nil {
			go func() { _ = cli.Close() }()
		}
		return
	}
	if err != nil {
		a.handleDialError(err)
		return
	}
	a.client = cli
	a.connState = connConnected
	a.connErr = ""
	a.repairOpen.Set(false)
	a.connDetailsOpen.Set(false)
	goHome := a.connectGoHome
	a.connectGoHome = false
	if goHome {
		a.goHome()
	}
	bump(a.connRev)
	mygo.Haptics.Success()
	a.watchDisconnect(gen, cli)
	a.onConnected()
	a.finishBoot()
}

func (a *App) handleDialError(err error) {
	a.connState = connError
	switch {
	case errors.Is(err, ws.ErrUnauthorized):
		a.authRevoked = true
		a.connErr = "设备授权已失效或已被桌面端撤销，请重新配对"
	case errors.Is(err, ws.ErrFingerprintMismatch):
		a.connErr = "服务端 TLS 证书指纹不匹配，请核对桌面端指纹或重新配对"
	default:
		a.connErr = "连接失败：" + err.Error()
	}
	a.finishBoot()
	bump(a.connRev)
}

func (a *App) handlePairError(err error) {
	switch {
	case errors.Is(err, ws.ErrUnauthorized):
		a.pairErr = "配对码无效或已过期，请在桌面端重新生成"
	case errors.Is(err, ws.ErrFingerprintMismatch):
		a.pairErr = "服务端 TLS 证书指纹不匹配，请重新扫码或核对配对码"
	default:
		a.pairErr = "配对失败：" + err.Error()
	}
	bump(a.connRev)
}

// pairWithURI 解析二维码或剪贴板中的 atlas-pair://v1 配对串，向桌面端换取令牌后再切换连接。
// 配对过程使用独立 pairGen，失败时保留现有活跃连接且不误置 authRevoked。
func (a *App) pairWithURI(raw string) {
	if a.pairing {
		return
	}
	payload, err := ws.ParsePairingURI(raw)
	if err != nil {
		a.pairErr = err.Error()
		bump(a.connRev)
		return
	}
	a.pairGen++
	pgen := a.pairGen
	a.pairing = true
	a.pairErr = ""
	bump(a.connRev)

	name := mobileDeviceName()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		resp, err := ws.Pair(ctx, payload.URL, payload.Fingerprint, payload.Code, name)
		cancel()
		a.post(func() {
			if a.pairGen != pgen {
				return
			}
			a.pairing = false
			if err != nil {
				a.handlePairError(err)
				return
			}
			a.pairInput.Set("")
			a.pairErr = ""
			a.repairOpen.Set(false)
			a.connDetailsOpen.Set(false)
			a.connectGoHome = true
			a.connectWith(payload.URL, payload.Fingerprint, resp.Token, resp.DeviceID)
		})
	}()
}

// clearPairing 断开连接并清除系统安全存储中的配对令牌与证书指纹。
func (a *App) clearPairing() {
	a.clearPairOpen.Set(false)
	a.repairOpen.Set(false)
	a.connDetailsOpen.Set(false)
	a.disconnect()
	a.authRevoked = false
	a.applyCredentials(remoteCredentials{}, false)
	a.pairInput.Set("")
	a.deleteSavedCredentials()
	a.clearServerState()
	a.showToast("已清除配对信息")
}

func (a *App) openScanner() {
	if a.win == nil {
		a.showToast("当前设备不支持摄像头扫码，请粘贴配对码")
		return
	}
	a.closeScanner()
	cam, err := camera.New(a.win, camera.Options{
		OnCode: func(code camera.Code) {
			if _, perr := ws.ParsePairingURI(code.Text); perr != nil {
				return
			}
			mygo.Haptics.Light()
			a.closeScanner()
			a.pairWithURI(code.Text)
		},
	})
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			a.showToast("当前设备不支持摄像头扫码，请粘贴配对码")
			return
		}
		a.showToast("无法打开摄像头：" + err.Error())
		return
	}
	a.scannerCam.Set(cam)
	a.scannerOpen.Set(true)
}

func (a *App) closeScanner() {
	a.scannerOpen.Set(false)
	if cam := a.scannerCam.Peek(); cam != nil {
		a.scannerCam.Set(nil)
		cam.Destroy()
	}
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
			switch {
			case errors.Is(err, ws.ErrUnauthorized):
				a.authRevoked = true
				a.connErr = "设备授权已被桌面端撤销，请重新配对"
			case err != nil:
				a.connErr = "连接已断开：" + err.Error()
			default:
				a.connErr = "连接已断开"
			}
			a.resetInFlightState()
			bump(a.connRev)
		})
	}()
}

// disconnect 主动断开当前桌面端连接，并标记 manualDisconnect 以防回前台立即重连。
func (a *App) disconnect() {
	a.finishBoot()
	a.manualDisconnect = true
	a.pairing = false
	a.pairErr = ""
	a.pairGen++
	a.connGen++
	a.closeActiveClient()
	a.connState = connDisconnected
	a.connErr = ""
	a.resetInFlightState()
	bump(a.connRev)
}

// resetInFlightState 清理断连或切服时被中断的在途状态标记，避免按钮与额度视图永久卡在加载态。
func (a *App) resetInFlightState() {
	a.sessionsLoading = false
	a.sessionsRefreshing.Set(false)
	a.renameBusy.Set(false)
	a.quotas.ResetInFlight()
	for _, ch := range a.chats {
		ch.resetInFlight()
	}
	if a.current != nil {
		a.current.resetInFlight()
	}
	bump(a.sessionsRev)
}

// clearServerState 切换目标桌面端地址或清除配对时清空旧主机的会话、额度缓存与关联弹层。
func (a *App) clearServerState() {
	clear(a.chats)
	a.quotas.Clear()
	a.sessions = nil
	a.workspaces = nil
	a.defaultCwd = ""
	a.agents = nil
	a.sessionsErr = ""
	a.current = nil
	a.restored.SessionID = ""
	a.currentSig.Set(nil)
	a.drawerOpen.Set(false)
	a.searchQuery.Set("")
	a.collapsedGroups.Clear()
	a.expandedGroups.Clear()
	a.closeAllPickers()
	a.renameOpen.Set(false)
	a.renameID = ""
	a.renameGen++
	a.deleteConfirmOpen.Set(false)
	a.deleteConfirmID = ""
	a.clearPairOpen.Set(false)
	a.lightboxSig.Set(nil)
	a.mermaidOpen.Set(false)
	a.goHome()
	bump(a.sessionsRev)
}

// ensureConnected 在应用回到前台或网络恢复时自动重连；授权撤销或主动断开时跳过。
func (a *App) ensureConnected() {
	if a.manualDisconnect || a.authRevoked || a.pairing || a.serverURL == "" {
		return
	}
	if a.connState == connConnected || a.connState == connConnecting {
		return
	}
	a.connectBackground()
}

func (a *App) onConnected() {
	a.refreshSessions()
	if a.current != nil {
		if a.current.id != "" {
			a.openSavedChat(a.current)
			return
		}
		if a.current.cwd != "" {
			a.startDraftSession(a.current)
		}
		return
	}
	if a.restored.SessionID != "" {
		id := a.restored.SessionID
		a.restored.SessionID = ""
		a.openChatByID(id)
		return
	}
	a.startBlankSession(a.preferredWorkspace(), "")
}

func (a *App) connStatusText() string {
	switch a.connState {
	case connConnected:
		return "已连接"
	case connConnecting:
		if a.pairing {
			return "配对中…"
		}
		return "连接中…"
	case connError:
		if a.authRevoked {
			return "授权失效"
		}
		return "已断开"
	default:
		return "未连接"
	}
}
