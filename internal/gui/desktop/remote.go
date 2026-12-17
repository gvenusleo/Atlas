package desktop

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/ws"
)

const remotePairingTTL = 5 * time.Minute

func (r remotePrefs) listenAddr() string {
	host := "127.0.0.1"
	if r.LAN {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, strconv.Itoa(r.effectivePort()))
}

// attachRemote 绑定桌面内置 WebSocket 服务端，并在偏好开启时自动恢复监听。
func (a *App) attachRemote(srv *ws.Server) {
	a.remote = srv
	if srv == nil {
		return
	}
	notify := func() {
		if a.canPost() {
			a.post(func() { bump(a.remoteRev) })
		}
	}
	offSrv := srv.OnChange(notify)
	var offAuth func()
	if auth := srv.Auth(); auth != nil {
		offAuth = auth.OnChange(notify)
	}
	a.remoteUnsub = func() {
		offSrv()
		if offAuth != nil {
			offAuth()
		}
	}
	if a.prefs.Remote.Enabled {
		a.syncRemoteServer()
	}
}

func (a *App) remoteStatus() ws.ServerStatus {
	if a.remote == nil {
		return ws.ServerStatus{}
	}
	return a.remote.Status()
}

func (a *App) remoteAuth() *ws.AuthStore {
	if a.remote == nil {
		return nil
	}
	return a.remote.Auth()
}

func (a *App) setRemoteEnabled(on bool) {
	p := a.prefs
	p.Remote.Enabled = on
	a.remoteErr = ""
	if !on {
		if auth := a.remoteAuth(); auth != nil {
			auth.CancelPairing()
		}
	}
	a.setPrefs(p)
	a.syncRemoteServer()
}

func (a *App) setRemoteScope(scope int) {
	p := a.prefs
	p.Remote.LAN = scope == 1
	a.remoteErr = ""
	a.setPrefs(p)
	if p.Remote.Enabled {
		a.syncRemoteServer()
	}
}

func parseRemotePort(raw string) (int, string) {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port < 1 || port > 65535 {
		return 0, "端口需为 1 至 65535 的整数"
	}
	return port, ""
}

func (a *App) applyRemotePort() {
	port, errMsg := parseRemotePort(peekSig(a.settings.remotePort))
	if errMsg != "" {
		return
	}
	p := a.prefs
	p.Remote.Port = port
	a.remoteErr = ""
	a.setPrefs(p)
	if p.Remote.Enabled {
		a.syncRemoteServer()
	}
}

func (a *App) syncRemoteServer() {
	srv := a.remote
	if srv == nil {
		return
	}
	a.remoteGen++
	gen := a.remoteGen
	enabled := a.prefs.Remote.Enabled
	addr := a.prefs.Remote.listenAddr()
	go func() {
		var err error
		if enabled {
			_, err = srv.Start(addr)
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
			err = srv.Stop(ctx)
			cancel()
		}
		if !a.canPost() {
			return
		}
		a.post(func() {
			if a.remoteGen != gen {
				return
			}
			if err != nil {
				a.remoteErr = "远程访问启动失败：" + err.Error()
			} else {
				a.remoteErr = ""
			}
			bump(a.remoteRev)
		})
	}()
}

func (a *App) startRemotePairing() {
	auth := a.remoteAuth()
	if auth == nil {
		return
	}
	if _, err := auth.CreatePairing(remotePairingTTL); err != nil {
		a.remoteErr = "生成配对码失败：" + err.Error()
		bump(a.remoteRev)
		return
	}
	a.remoteErr = ""
	bump(a.remoteRev)
}

func (a *App) cancelRemotePairing() {
	if auth := a.remoteAuth(); auth != nil {
		auth.CancelPairing()
	}
}

func (a *App) revokeRemoteDevice(deviceID string) {
	srv := a.remote
	if srv == nil || deviceID == "" {
		return
	}
	go func() {
		err := srv.RevokeDevice(deviceID)
		if !a.canPost() {
			return
		}
		a.post(func() {
			if err != nil {
				a.remoteErr = "撤销设备失败：" + err.Error()
			} else {
				a.remoteErr = ""
				a.toastRemote("已撤销设备授权")
			}
			bump(a.remoteRev)
		})
	}()
}

func (a *App) copyRemoteText(text, toast string) {
	if text == "" {
		return
	}
	mygo.Clipboard.WriteText(text)
	a.toastRemote(toast)
}

func (a *App) toastRemote(msg string) {
	if a.settingsCtx != nil {
		a.settingsCtx.Toast(msg)
		return
	}
	a.showToast(msg)
}
