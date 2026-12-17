package desktop

import (
	"context"
	"net"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/ws"
)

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
	a.remoteUnsub = srv.OnChange(func() {
		if a.canPost() {
			a.post(func() { bump(a.remoteRev) })
		}
	})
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

func (a *App) setRemoteEnabled(on bool) {
	p := a.prefs
	p.Remote.Enabled = on
	a.remoteErr = ""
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

func (a *App) copyRemoteURL(u string) {
	if u == "" {
		return
	}
	mygo.Clipboard.WriteText(u)
	if a.settingsCtx != nil {
		a.settingsCtx.Toast("已复制连接地址")
		return
	}
	a.showToast("已复制连接地址")
}
