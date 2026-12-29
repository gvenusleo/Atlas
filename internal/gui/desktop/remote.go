package desktop

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/ws"
)

const remotePairingTTL = 5 * time.Minute

type remoteSettingsPage struct {
	on         *ui.Signal[bool]
	advanced   *ui.Signal[bool]
	port       *ui.Signal[string]
	pairURL    *ui.Signal[string]
	addURLOpen *ui.Signal[bool]
	addURLText *ui.Signal[string]
	addURLErr  *ui.Signal[string]
	renameGen  int
	renameID   string
	renameText *ui.Signal[string]
	renameErr  *ui.Signal[string]
	renameBusy *ui.Signal[bool]
	renameOpen *ui.Signal[bool]
	revokeID   string
	revokeName *ui.Signal[string]
	revokeOpen *ui.Signal[bool]
}

func newRemoteSettingsPage(p remotePrefs, localURLs []string) remoteSettingsPage {
	initialURL := resolveSelectedRemoteURL(localURLs, p.CustomURLs, p.SelectedURL)
	return remoteSettingsPage{
		on:         ui.NewSignal(p.Enabled),
		advanced:   ui.NewSignal(false),
		port:       ui.NewSignal(strconv.Itoa(p.effectivePort())),
		pairURL:    ui.NewSignal(initialURL),
		addURLOpen: ui.NewSignal(false),
		addURLText: ui.NewSignal(""),
		addURLErr:  ui.NewSignal(""),
		renameText: ui.NewSignal(""),
		renameErr:  ui.NewSignal(""),
		renameBusy: ui.NewSignal(false),
		renameOpen: ui.NewSignal(false),
		revokeName: ui.NewSignal(""),
		revokeOpen: ui.NewSignal(false),
	}
}

func (r remotePrefs) listenAddr() string {
	return net.JoinHostPort("0.0.0.0", strconv.Itoa(r.effectivePort()))
}

// attachRemote 绑定桌面内置 WebSocket 服务端，并在偏好开启时自动恢复监听。
func (a *App) attachRemote(srv *ws.Server) {
	a.remote = srv
	if srv == nil {
		return
	}
	notify := func() {
		if a.canPost() {
			a.post(func() {
				a.syncRemotePairURL()
				bump(a.remoteRev)
			})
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
		// 关闭远程连接时恢复端口输入框为当前生效端口，避免隐藏高级设置后残留非法端口报错。
		setSig(a.settings.remote.port, strconv.Itoa(p.Remote.effectivePort()))
	}
	a.setPrefs(p)
	a.syncRemoteServer()
}

func parseRemotePort(raw string) (int, string) {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || port < 1 || port > 65535 {
		return 0, "端口需为 1 至 65535 的整数"
	}
	return port, ""
}

func (a *App) applyRemotePort() {
	port, errMsg := parseRemotePort(peekSig(a.settings.remote.port))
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
	opGen := a.remoteOpGen.Add(1)
	enabled := a.prefs.Remote.Enabled
	addr := a.prefs.Remote.listenAddr()
	go func() {
		a.remoteMu.Lock()
		if a.remoteOpGen.Load() != opGen {
			a.remoteMu.Unlock()
			return
		}
		var err error
		if enabled {
			_, err = srv.Start(addr)
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
			err = srv.Stop(ctx)
			cancel()
		}
		a.remoteMu.Unlock()
		if !a.canPost() {
			return
		}
		a.post(func() {
			if a.remoteGen != gen {
				return
			}
			if err != nil {
				if enabled {
					a.remoteErr = "启动远程连接失败：" + err.Error()
				} else {
					a.remoteErr = "停止远程连接失败：" + err.Error()
				}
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
	a.syncRemotePairURL()
	if _, err := auth.CreatePairing(remotePairingTTL); err != nil {
		a.remoteErr = "生成配对码失败：" + err.Error()
		bump(a.remoteRev)
		return
	}
	a.remoteErr = ""
	bump(a.remoteRev)
}

func (a *App) syncRemotePairURL() {
	if a.settings.remote.pairURL == nil {
		return
	}
	local, custom := a.remoteURLGroups(a.remoteStatus().URLs)
	picked := peekSig(a.settings.remote.pairURL)
	if picked == "" {
		picked = a.prefs.Remote.SelectedURL
	}
	next := resolveSelectedRemoteURL(local, custom, picked)
	if peekSig(a.settings.remote.pairURL) != next {
		setSig(a.settings.remote.pairURL, next)
	}
}

func (a *App) cancelRemotePairing() {
	if auth := a.remoteAuth(); auth != nil {
		auth.CancelPairing()
	}
}

func (a *App) remoteURLGroups(localURLs []string) (local, custom []string) {
	local = localURLs
	for _, u := range a.prefs.Remote.CustomURLs {
		if !slices.Contains(local, u) {
			custom = append(custom, u)
		}
	}
	return local, custom
}

func resolveSelectedRemoteURL(local, custom []string, picked string) string {
	if picked != "" && (slices.Contains(local, picked) || slices.Contains(custom, picked)) {
		return picked
	}
	if len(local) > 0 {
		return local[0]
	}
	if len(custom) > 0 {
		return custom[0]
	}
	return ""
}

func normalizeCustomRemoteURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("请输入连接地址")
	}
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "ws://"), strings.HasPrefix(lower, "http://"):
		return "", errors.New("自定义地址必须使用 wss:// 加密连接")
	case strings.HasPrefix(lower, "https://"):
		s = "wss://" + s[len("https://"):]
	case !strings.Contains(s, "://"):
		s = "wss://" + s
	}
	norm, err := ws.NormalizeURL(s)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(norm)
	if err != nil {
		return "", errors.New("连接地址格式无效")
	}
	if u.Scheme != "wss" {
		return "", errors.New("自定义地址必须使用 wss:// 加密连接")
	}
	if u.User != nil {
		return "", errors.New("连接地址不能包含用户信息")
	}
	if u.Hostname() == "" {
		return "", errors.New("连接地址缺少主机名")
	}
	if portStr := u.Port(); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return "", errors.New("端口需为 1 至 65535 的整数")
		}
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("连接地址不能包含查询参数或锚点")
	}
	if u.Path != ws.Path {
		return "", errors.New("暂不支持自定义路径前缀，请填写主机与端口（如 frp.example.com:19527）")
	}
	return norm, nil
}

func (a *App) chooseRemoteURL(target string) {
	if target == "" {
		return
	}
	setSig(a.settings.remote.pairURL, target)
	if a.prefs.Remote.SelectedURL == target {
		return
	}
	p := a.prefs
	p.Remote.SelectedURL = target
	a.setPrefs(p)
}

func (a *App) openAddRemoteURL() {
	rm := &a.settings.remote
	setSig(rm.addURLText, "")
	setSig(rm.addURLErr, "")
	setSig(rm.addURLOpen, true)
}

func (a *App) closeAddRemoteURL() {
	rm := &a.settings.remote
	setSig(rm.addURLErr, "")
	setSig(rm.addURLOpen, false)
}

func (a *App) saveAddRemoteURL() {
	rm := &a.settings.remote
	norm, err := normalizeCustomRemoteURL(peekSig(rm.addURLText))
	if err != nil {
		setSig(rm.addURLErr, err.Error())
		return
	}
	local := a.remoteStatus().URLs
	p := a.prefs
	added := false
	if !slices.Contains(local, norm) && !slices.Contains(p.Remote.CustomURLs, norm) {
		p.Remote.CustomURLs = append(slices.Clone(p.Remote.CustomURLs), norm)
		added = true
	}
	p.Remote.SelectedURL = norm
	setSig(rm.pairURL, norm)
	setSig(rm.addURLErr, "")
	setSig(rm.addURLOpen, false)
	a.setPrefs(p)
	if added {
		a.toastRemote("已添加自定义地址")
	} else {
		a.toastRemote("已切换到该地址")
	}
}

func (a *App) removeCustomRemoteURL(target string) {
	idx := slices.Index(a.prefs.Remote.CustomURLs, target)
	if idx < 0 {
		return
	}
	p := a.prefs
	p.Remote.CustomURLs = slices.Delete(slices.Clone(p.Remote.CustomURLs), idx, idx+1)
	if p.Remote.SelectedURL == target {
		p.Remote.SelectedURL = ""
	}
	local := a.remoteStatus().URLs
	next := resolveSelectedRemoteURL(local, p.Remote.CustomURLs, p.Remote.SelectedURL)
	if p.Remote.SelectedURL == "" && next != "" && slices.Contains(p.Remote.CustomURLs, next) {
		p.Remote.SelectedURL = next
	}
	setSig(a.settings.remote.pairURL, next)
	a.setPrefs(p)
	a.toastRemote("已移除自定义地址")
}

func (a *App) disconnectRemoteDevice(deviceID string) {
	srv := a.remote
	if srv == nil || deviceID == "" {
		return
	}
	go func() {
		srv.DisconnectDevice(deviceID)
		if !a.canPost() {
			return
		}
		a.post(func() {
			a.remoteErr = ""
			a.toastRemote("已断开设备连接")
		})
	}()
}

func (a *App) openRenameRemoteDevice(dev ws.PairedDevice) {
	rm := &a.settings.remote
	rm.renameGen++
	rm.renameID = dev.ID
	setSig(rm.renameText, dev.Name)
	setSig(rm.renameErr, "")
	setSig(rm.renameBusy, false)
	setSig(rm.renameOpen, true)
}

func (a *App) closeRenameRemoteDevice() {
	rm := &a.settings.remote
	rm.renameGen++
	setSig(rm.renameBusy, false)
	setSig(rm.renameErr, "")
	setSig(rm.renameOpen, false)
}

func (a *App) saveRenameRemoteDevice() {
	auth := a.remoteAuth()
	rm := &a.settings.remote
	if auth == nil || rm.renameID == "" {
		a.closeRenameRemoteDevice()
		return
	}
	if peekSig(rm.renameBusy) {
		return
	}
	name := strings.TrimSpace(peekSig(rm.renameText))
	if name == "" {
		setSig(rm.renameErr, "请输入设备名称")
		return
	}
	sgen := a.settings.gen
	rgen := rm.renameGen
	id := rm.renameID
	setSig(rm.renameBusy, true)
	setSig(rm.renameErr, "")
	go func() {
		err := auth.Rename(id, name)
		if !a.canPost() {
			return
		}
		a.post(func() {
			cur := &a.settings.remote
			if a.settings.gen != sgen || cur.renameGen != rgen || cur.renameID != id {
				return
			}
			setSig(cur.renameBusy, false)
			if err != nil {
				setSig(cur.renameErr, err.Error())
				return
			}
			setSig(cur.renameErr, "")
			setSig(cur.renameOpen, false)
			a.toastRemote("已重命名设备")
		})
	}()
}

func (a *App) askRevokeRemoteDevice(dev ws.PairedDevice) {
	rm := &a.settings.remote
	rm.revokeID = dev.ID
	setSig(rm.revokeName, dev.Name)
	setSig(rm.revokeOpen, true)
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
				bump(a.remoteRev)
				return
			}
			a.remoteErr = ""
			a.toastRemote("已撤销设备授权")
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
