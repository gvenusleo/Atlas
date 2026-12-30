package mobile

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/imagepicker"

	"github.com/gvenusleo/atlas/internal/gui/kit"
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

func cleanDisplayLabel(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.TrimSpace(raw) {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
			r == '\u2028' || r == '\u2029' {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	if runes := []rune(s); len(runes) > 48 {
		return strings.TrimSpace(string(runes[:48]))
	}
	return s
}

func (a *App) ensureLocalDeviceInfo() {
	if a.localDevice.Name != "" || a.localDeviceLoading {
		return
	}
	a.localDeviceLoading = true
	getDevice := a.deviceInfo
	go func() {
		dev := loadLocalDeviceInfo(getDevice)
		a.post(func() {
			a.localDeviceLoading = false
			if a.localDevice.Name == "" {
				a.localDevice = dev
				bump(a.connRev)
			}
		})
	}()
}

func (a *App) applyCredentials(creds remoteCredentials, persist bool) {
	url := strings.TrimSpace(creds.ServerURL)
	srvName := cleanDisplayLabel(creds.ServerName)
	fp := strings.TrimSpace(creds.Fingerprint)
	tok := strings.TrimSpace(creds.Token)
	devID := strings.TrimSpace(creds.DeviceID)
	changed := a.serverURL != url || a.serverName != srvName || a.fingerprint != fp ||
		a.token != tok || a.deviceID != devID
	a.serverURL = url
	a.serverName = srvName
	a.fingerprint = fp
	a.token = tok
	a.deviceID = devID
	// 旧版用户可能仅有钥匙串记录。首次配对时保存视图，避免下次启动误判为升级。
	if !a.hasPrefs && url != "" {
		if !persist {
			a.sidebar.Set(kit.SidebarView{Mode: kit.ByProject, RecentProjects: true})
		}
		a.savePrefs()
	}
	if persist && changed {
		a.saveCredentials()
	}
}

func (a *App) connectCurrent() {
	a.stopReconnectTimer()
	a.silentReconnecting = false
	a.autoRetryAttempt = 0
	a.hapticOnConnect = true
	a.connectGoHome = true
	a.connectWith(a.serverURL, a.serverName, a.fingerprint, a.token, a.deviceID, false)
}

func (a *App) connectBackground() {
	a.stopReconnectTimer()
	a.hapticOnConnect = false
	a.connectGoHome = false
	a.connectWith(a.serverURL, a.serverName, a.fingerprint, a.token, a.deviceID, true)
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
// background 为 true 且当前已在 connError 时保持静默探测，不切 connState、不清空 connErr，防止页面闪烁。
func (a *App) connectWith(
	rawURL, serverName, rawFP, rawToken, deviceID string, background bool,
) {
	target, fp, err := validateConnectTarget(rawURL, rawFP)
	if err != nil {
		a.failConnectValidation(err)
		return
	}
	diffHost := a.fingerprint != "" && fp != "" && a.fingerprint != fp
	switchingServer := a.serverURL != "" && (a.serverURL != target || diffHost)
	sameHost := a.fingerprint != "" && fp != "" && a.fingerprint == fp
	tok := strings.TrimSpace(rawToken)
	// 同主机同令牌失败态下保留错误横幅，重新配对换新令牌或切服时清空旧错误。
	sameCreds := !switchingServer && !a.authRevoked && a.token == tok
	a.manualDisconnect = false
	a.authRevoked = false
	a.applyCredentials(remoteCredentials{
		ServerURL: target, ServerName: serverName, Fingerprint: fp, Token: tok, DeviceID: deviceID,
	}, true)
	if switchingServer {
		a.clearServerState(!sameHost)
	}

	a.connGen++
	gen := a.connGen
	a.probing = false
	a.dialing = true
	a.stopReconnectTimer()
	hadClient := a.client != nil
	a.closeActiveClient()
	silentRetry := background && sameCreds && a.connState == connError
	if !silentRetry {
		a.resetInFlightState()
		if !sameCreds || a.connState != connError {
			a.connErr = ""
		}
		a.connState = connConnecting
		a.pairErr = ""
		bump(a.connRev)
	} else if hadClient {
		a.resetInFlightState()
	}

	sub := connSubscriber{app: a, gen: gen}
	getDevice := a.deviceInfo
	go func() {
		dev := loadLocalDeviceInfo(getDevice)
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		cli, err := ws.Dial(ctx, target, sub, ws.ClientOptions{
			Fingerprint: fp,
			Token:       tok,
			Device:      dev,
		})
		cancel()
		a.post(func() { a.finishDial(gen, cli, dev, err) })
	}()
}

func (a *App) failConnectValidation(err error) {
	a.dialing = false
	a.connState = connError
	a.connErr = err.Error()
	a.silentReconnecting = false
	a.hapticOnConnect = false
	a.finishBoot()
	bump(a.connRev)
}

func (a *App) closeActiveClient() {
	if old := a.client; old != nil {
		a.client = nil
		go func() { _ = old.Close() }()
	}
}

func (a *App) finishDial(gen int, cli *ws.Client, dev ws.DeviceInfo, err error) {
	if a.connGen != gen {
		if cli != nil {
			go func() { _ = cli.Close() }()
		}
		return
	}
	a.dialing = false
	a.localDevice = dev
	if err != nil {
		a.handleDialError(err)
		return
	}
	a.client = cli
	if name := cli.ServerName(); name != "" && name != a.serverName {
		a.serverName = name
		a.saveCredentials()
	}
	a.connState = connConnected
	a.connErr = ""
	a.silentReconnecting = false
	a.probing = false
	a.autoRetryAttempt = 0
	a.stopReconnectTimer()
	a.repairOpen.Set(false)
	a.connDetailsOpen.Set(false)
	goHome := a.connectGoHome
	a.connectGoHome = false
	haptic := a.hapticOnConnect
	a.hapticOnConnect = false
	if goHome {
		a.goHome()
	}
	bump(a.connRev)
	if haptic {
		mygo.Haptics.Success()
	}
	a.watchDisconnect(gen, cli)
	a.onConnected()
	a.finishBoot()
}

func (a *App) handleDialError(err error) {
	prevState := a.connState
	prevErr := a.connErr
	prevSilent := a.silentReconnecting
	prevRevoked := a.authRevoked

	a.connState = connError
	a.silentReconnecting = false
	a.hapticOnConnect = false
	a.probing = false
	fatal := false
	switch {
	case errors.Is(err, ws.ErrUnauthorized):
		a.authRevoked = true
		fatal = true
		a.connErr = "设备授权已失效或已被桌面端撤销，请重新配对"
	case errors.Is(err, ws.ErrFingerprintMismatch):
		fatal = true
		a.connErr = "服务端 TLS 证书指纹不匹配，请核对桌面端指纹或重新配对"
	default:
		a.connErr = friendlyConnError(err, true)
	}
	wasBooting := a.booting
	a.finishBoot()
	changed := prevState != a.connState || prevErr != a.connErr ||
		prevSilent != a.silentReconnecting || prevRevoked != a.authRevoked
	if changed && !wasBooting {
		bump(a.connRev)
	}
	if !fatal && a.canScheduleAutoReconnect() {
		a.scheduleAutoReconnect()
	}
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
	a.cancelPairingQRRead()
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

	getDevice := a.deviceInfo
	go func() {
		dev := loadLocalDeviceInfo(getDevice)
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		resp, err := ws.PairDevice(ctx, payload.URL, payload.Fingerprint, payload.Code, dev)
		cancel()
		a.post(func() {
			if a.pairGen != pgen {
				return
			}
			a.pairing = false
			a.localDevice = dev
			if err != nil {
				a.handlePairError(err)
				return
			}
			a.pairInput.Set("")
			a.pairErr = ""
			a.repairOpen.Set(false)
			a.connDetailsOpen.Set(false)
			a.hapticOnConnect = true
			a.connectGoHome = true
			a.connectWith(
				payload.URL, resp.ServerName, payload.Fingerprint, resp.Token, resp.DeviceID, false,
			)
		})
	}()
}

// clearPairing 断开连接并清除系统安全存储中的配对令牌与证书指纹。
func (a *App) clearPairing() {
	a.cancelPairingQRRead()
	a.clearPairOpen.Set(false)
	a.repairOpen.Set(false)
	a.connDetailsOpen.Set(false)
	a.disconnect()
	a.authRevoked = false
	a.applyCredentials(remoteCredentials{}, false)
	a.pairInput.Set("")
	a.deleteSavedCredentials()
	a.clearServerState(true)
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
	a.cancelPairingQRRead()
	a.scannerOpen.Set(false)
	if cam := a.scannerCam.Peek(); cam != nil {
		a.scannerCam.Set(nil)
		cam.Destroy()
	}
}

func (a *App) cancelPairingQRRead() {
	a.qrReadGen++
	if a.readingQR {
		a.readingQR = false
		bump(a.connRev)
	}
}

// pickPairingQRImage 从系统相册选取一张图片，通过 camera.ReadCodes 离线识别配对二维码并配对。
func (a *App) pickPairingQRImage() {
	if a.pairing || a.readingQR {
		return
	}
	a.qrReadGen++
	qgen := a.qrReadGen
	a.readingQR = true
	a.pairErr = ""
	bump(a.connRev)

	pick := a.pickQRImage
	if pick == nil {
		pick = func(ctx context.Context) ([]string, error) {
			return imagepicker.Pick(ctx, imagepicker.Options{
				Kind:  imagepicker.Images,
				Limit: 1,
			})
		}
	}

	go func() {
		paths, err := pick(context.Background())
		if err != nil {
			a.finishPairingQRRead(qgen, "", err, true)
			return
		}
		if len(paths) == 0 {
			a.finishPairingQRRead(qgen, "", nil, false)
			return
		}
		data, err := os.ReadFile(paths[0])
		if err != nil {
			a.finishPairingQRRead(qgen, "", err, false)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		codes, err := camera.ReadCodes(ctx, data)
		cancel()
		if err != nil {
			a.finishPairingQRRead(qgen, "", err, false)
			return
		}
		for _, code := range codes {
			if _, perr := ws.ParsePairingURI(code.Text); perr == nil {
				a.finishPairingQRRead(qgen, code.Text, nil, false)
				return
			}
		}
		a.finishPairingQRRead(qgen, "", errNoPairingQRCode, false)
	}()
}

var errNoPairingQRCode = errors.New("未识别到 Atlas 配对二维码")

func (a *App) finishPairingQRRead(qgen int, uri string, err error, fromPicker bool) {
	a.post(func() {
		if a.qrReadGen != qgen {
			return
		}
		a.readingQR = false
		bump(a.connRev)
		if err != nil {
			switch {
			case fromPicker && errors.Is(err, errors.ErrUnsupported):
				a.showToast("当前平台不支持系统相册选择")
			case errors.Is(err, errors.ErrUnsupported):
				a.showToast("当前设备不支持从图片识别二维码，请粘贴配对码")
			case errors.Is(err, camera.ErrBadImage):
				a.showToast("无法读取所选图片，请换一张清晰的二维码图片")
			case errors.Is(err, errNoPairingQRCode):
				a.showToast("图片中未识别到 Atlas 配对二维码")
			default:
				a.showToast("识别二维码失败：" + err.Error())
			}
			return
		}
		if uri == "" {
			return
		}
		mygo.Haptics.Light()
		a.closeScanner()
		a.pairWithURI(uri)
	})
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
			a.probing = false
			if a.handleServerClose(err) {
				return
			}
			if a.canAutoReconnect() {
				a.startSilentReconnect()
				return
			}
			a.markDisconnected(err)
		})
	}()
}

// handleServerClose 统一处理服务端明确下发的撤销（4003）与主动断开（4004）关闭码，
// 防止断连监控与前台探活两条路径发生分流不一致或抢跑自动重连。
func (a *App) handleServerClose(err error) bool {
	switch {
	case errors.Is(err, ws.ErrUnauthorized):
		a.authRevoked = true
		a.connState = connError
		a.silentReconnecting = false
		a.hapticOnConnect = false
		a.connErr = "设备授权已被桌面端撤销，请重新配对"
		a.resetInFlightState()
		bump(a.connRev)
		return true
	case errors.Is(err, ws.ErrDisconnectedByServer):
		a.manualDisconnect = true
		a.connState = connError
		a.silentReconnecting = false
		a.hapticOnConnect = false
		a.connErr = "已被桌面端断开连接，可点击重新连接"
		a.resetInFlightState()
		bump(a.connRev)
		return true
	default:
		return false
	}
}

func (a *App) markDisconnected(err error) {
	a.connState = connError
	a.silentReconnecting = false
	a.hapticOnConnect = false
	a.connErr = friendlyConnError(err, false)
	a.resetInFlightState()
	bump(a.connRev)
}

// disconnect 主动断开当前桌面端连接，并标记 manualDisconnect 以防回前台立即重连。
func (a *App) disconnect() {
	a.finishBoot()
	a.stopReconnectTimer()
	a.silentReconnecting = false
	a.hapticOnConnect = false
	a.probing = false
	a.dialing = false
	a.autoRetryAttempt = 0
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
	a.sessionsReqGen++
	a.sessionsLoading = false
	a.sessionsReadAgain = false
	a.sessionsRefreshing.Set(false)
	a.renameBusy.Set(false)
	a.quotas.ResetInFlight()
	for _, ch := range a.chats {
		ch.resetInFlight()
	}
	if a.current != nil && (a.current.id == "" || a.chats[a.current.id] != a.current) {
		a.current.resetInFlight()
	}
	a.resetSubagentInFlight()
	bump(a.sessionsRev)
}

// clearServerState 切换目标桌面端地址或清除配对时清空旧主机的会话、额度缓存与关联弹层；
// 同机换地址重连时保留已持久化的抽屉折叠态，待刷新会话列表后再按实际目录裁剪。
func (a *App) clearServerState(resetCollapsed bool) {
	a.closeAllPickers()
	a.leaveSubagentView()
	for _, ch := range a.chats {
		if ch.inspector != nil {
			ch.inspector.cancelInFlight()
		}
	}
	if a.current != nil && a.current.inspector != nil &&
		(a.current.id == "" || a.chats[a.current.id] != a.current) {
		a.current.inspector.cancelInFlight()
	}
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
	a.setSidebarFilter("")
	if resetCollapsed {
		a.collapsedGroups.Clear()
		a.prefs.ProjectOrder = nil
		a.savePrefs()
	}
	a.renameOpen.Set(false)
	a.renameID = ""
	a.renameGen++
	a.deleteConfirmOpen.Set(false)
	a.deleteConfirmID = ""
	a.clearPairOpen.Set(false)
	a.closeLightbox()
	a.mermaidOpen.Set(false)
	a.goHome()
	bump(a.sessionsRev)
}

// onEnterForeground 在应用回到前台时恢复连接，并对看似存活的旧连接做一次短超时探活，
// 防止 Android 后台冻结导致半开僵尸连接或 ECONNABORTED 晚于 onResume 到达而漏重连。
func (a *App) onEnterForeground() {
	a.inForeground = true
	bump(a.clockTick)
	a.confirmCurrentRead()
	a.autoRetryAttempt = 0
	a.ensureConnected()
}

// onEnterBackground 在应用退到后台时停止退避重连定时器，并收紧空闲会话缓存以降低内存占用。
func (a *App) onEnterBackground() {
	a.inForeground = false
	a.stopReconnectTimer()
	a.evictIdleChatsLimit(maxIdleChatsBackground)
}

func (a *App) canAutoReconnect() bool {
	return a.inForeground && !a.manualDisconnect && !a.authRevoked &&
		!a.pairing && a.serverURL != ""
}

// canScheduleAutoReconnect 仅在已进入工作区后发生断连时启用前台退避重连，
// 停留在未连上的连接失败首页时不再循环重试，交由用户操作或回前台/网络恢复触发。
func (a *App) canScheduleAutoReconnect() bool {
	return a.canAutoReconnect() && a.current != nil
}

func (a *App) stopReconnectTimer() {
	if a.reconnectCancel != nil {
		a.reconnectCancel()
		a.reconnectCancel = nil
	}
}

func (a *App) startSilentReconnect() {
	a.silentReconnecting = true
	a.autoRetryAttempt = 0
	a.connectBackground()
}

func (a *App) scheduleAutoReconnect() {
	if a.autoRetryAttempt >= len(autoReconnectDelays) {
		return
	}
	delay := autoReconnectDelays[a.autoRetryAttempt]
	a.autoRetryAttempt++
	a.stopReconnectTimer()
	gen := a.connGen
	fire := func() {
		a.reconnectCancel = nil
		if a.connGen != gen || !a.canScheduleAutoReconnect() ||
			a.connState == connConnected || a.dialing {
			return
		}
		a.connectBackground()
	}
	if a.mainCtx != nil {
		a.reconnectCancel = a.mainCtx.After(delay, fire)
		return
	}
	t := time.AfterFunc(delay, func() { a.post(fire) })
	a.reconnectCancel = func() { t.Stop() }
}

func (a *App) probeActiveConnection() {
	cli := a.client
	if cli == nil || a.probing || a.connState != connConnected {
		return
	}
	gen := a.connGen
	a.probing = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		err := cli.Ping(ctx)
		cancel()
		a.post(func() {
			if a.connGen != gen || a.client != cli {
				return
			}
			a.probing = false
			if err == nil {
				return
			}
			discErr := err
			if !errors.Is(discErr, ws.ErrUnauthorized) &&
				!errors.Is(discErr, ws.ErrDisconnectedByServer) {
				discErr = cmp.Or(cli.Err(), err)
			}
			if errors.Is(discErr, ws.ErrUnauthorized) ||
				errors.Is(discErr, ws.ErrDisconnectedByServer) {
				a.closeActiveClient()
				a.handleServerClose(discErr)
				return
			}
			if a.canAutoReconnect() {
				a.startSilentReconnect()
				return
			}
			a.closeActiveClient()
			a.markDisconnected(discErr)
		})
	}()
}

// ensureConnected 在应用回到前台或网络恢复时自动重连；授权撤销或主动断开时跳过。
func (a *App) ensureConnected() {
	if a.manualDisconnect || a.authRevoked || a.pairing || a.serverURL == "" {
		return
	}
	if a.dialing || a.connState == connConnecting {
		return
	}
	if a.connState == connConnected {
		a.probeActiveConnection()
		return
	}
	a.silentReconnecting = false
	a.connectBackground()
}

// friendlyConnError 将底层 TCP/WebSocket 英文网络错误收敛为简明中文提示，避免裸露底层错误栈。
func friendlyConnError(err error, dialing bool) string {
	if err == nil {
		return "连接已断开"
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return "连接桌面端超时，请检查网络"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "连接桌面端超时，请检查网络"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(msg, "connection refused"):
		return "无法连接到桌面端，请确认桌面端已开启远程连接"
	case errors.Is(err, syscall.ENETUNREACH),
		errors.Is(err, syscall.EHOSTUNREACH),
		strings.Contains(msg, "network is unreachable"),
		strings.Contains(msg, "no route to host"):
		return "网络不可达，请检查局域网连接"
	case errors.Is(err, syscall.ECONNABORTED),
		errors.Is(err, syscall.ECONNRESET),
		errors.Is(err, syscall.EPIPE),
		errors.Is(err, io.EOF),
		errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, net.ErrClosed),
		strings.Contains(msg, "software caused connection abort"),
		strings.Contains(msg, "connection reset by peer"),
		strings.Contains(msg, "broken pipe"):
		return "与桌面端的连接已中断"
	}
	if dialing {
		return "连接失败：" + err.Error()
	}
	return "连接已断开：" + err.Error()
}

func (a *App) onConnected() {
	a.refreshSessions()
	if a.current != nil {
		if a.current.fresh() && len(a.current.lastPrompt) == 0 {
			a.restartDraftSession(a.current)
			a.probeSessionRepos(a.current)
			a.refreshInspectorOnReconnect(a.current)
			return
		}
		if a.current.id != "" {
			a.openSavedChat(a.current)
			a.refreshInspectorOnReconnect(a.current)
			if a.router != nil && a.router.Path() == "/subagent" &&
				a.subagentView != nil && a.subagentView.parent != nil &&
				a.subagentView.obs.ActiveID != "" {
				a.selectMobileSubagent(a.subagentView.parent, a.subagentView.obs.ActiveID)
			}
			return
		}
		if a.current.cwd != "" {
			a.startDraftSession(a.current)
			a.probeSessionRepos(a.current)
			a.refreshInspectorOnReconnect(a.current)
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
