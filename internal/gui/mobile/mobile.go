// Package mobile 实现 Atlas 移动端远程控制界面：不运行本地 Agent 与 SQLite，
// 仅通过 internal/ws 连接远端桌面端实例，按 protocol.Service 驱动会话交互。
//
// 界面状态只在主线程读写；所有网络与文件操作在后台 goroutine 执行，结果经 Window.Update
// 或 ui.Context.Post 回到主线程。
package mobile

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	uimobile "github.com/egoist/mygo/ui/mobile"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	prefsKey       = "atlas.mobile.prefs"
	secretCredsKey = "atlas.mobile.remote.v1"
	historyPage    = 100
	connectTimeout = 10 * time.Second
	requestTimeout = 15 * time.Second
	toastDuration  = 2200 * time.Millisecond
)

type connState int

const (
	connDisconnected connState = iota
	connConnecting
	connConnected
	connError
)

type mobilePrefs struct {
	Theme   mygo.ThemeSource `json:"theme,omitempty"`
	Palette string           `json:"palette,omitempty"`
}

type remoteCredentials struct {
	ServerURL   string `json:"serverUrl,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Token       string `json:"token,omitempty"`
	DeviceID    string `json:"deviceId,omitempty"`
}

type savedRoute struct {
	SessionID string `json:"sessionId,omitempty"`
}

// App 持有移动端远程控制界面的全部状态。
type App struct {
	win          *mygo.Window
	mainCtx      *ui.Context
	persistPrefs bool
	prefs        mobilePrefs
	restored     savedRoute

	router   *ui.Router
	themeCfg *ui.Signal[kit.ThemeConfig]
	themeSrc *ui.Signal[mygo.ThemeSource]
	md       markdown.Options
	mdNote   markdown.Options
	mermaid  *kit.MermaidRenderer

	// 远程连接与配对鉴权状态。
	client           *ws.Client
	connGen          int
	pairGen          int
	manualDisconnect bool
	authRevoked      bool
	pairing          bool
	pairErr          string
	serverURL        string
	fingerprint      string
	token            string
	deviceID         string
	urlInput         *ui.Signal[string]
	fpInput          *ui.Signal[string]
	tokenInput       *ui.Signal[string]
	pairInput        *ui.Signal[string]
	manualOpen       *ui.Signal[bool]
	connState        connState
	connErr          string
	connRev          *ui.Signal[int]
	connectOpen      *ui.Signal[bool]
	scannerCam       *ui.Signal[*camera.Camera]
	scannerOpen      *ui.Signal[bool]
	secretsMu        sync.Mutex
	secretsGen       atomic.Uint64

	// 会话列表、工作目录与 Agent 状态。
	sessions           []protocol.SessionInfo
	workspaces         []string
	defaultCwd         string
	agents             []protocol.AgentInfo
	sessionsLoading    bool
	sessionsErr        string
	sessionsRefreshing *ui.Signal[bool]
	sessionsRev        *ui.Signal[int]
	searchQuery        *ui.Signal[string]

	// 新建与重命名弹窗状态。
	newSheetOpen *ui.Signal[bool]
	newCwdInput  *ui.Signal[string]
	newAgentID   *ui.Signal[string]
	newCreating  *ui.Signal[bool]
	newErr       *ui.Signal[string]

	renameOpen  *ui.Signal[bool]
	renameID    string
	renameInput *ui.Signal[string]
	renameBusy  *ui.Signal[bool]
	renameErr   *ui.Signal[string]

	// 会话详情与弹窗。
	chats          map[string]*chatSession
	activeChatID   string
	activeChatSig  *ui.Signal[*chatSession]
	optionsOpen    *ui.Signal[bool]
	selectOpen     *ui.Signal[bool]
	selectTextSig  *ui.Signal[string]
	mermaidOpen    *ui.Signal[bool]
	mermaidJob     *ui.Signal[*kit.MermaidLayout]
	mermaidZoom    *ui.Signal[uimobile.Zoom]
	toastSig       *ui.Signal[string]
	cancelToast    func()
	lifecycleOff   []func()
	nextItemID     int
	sessionsReqGen int
}

// Run 启动移动端应用：加载偏好、挂载主窗口并注册前后台与网络重连监听。
func Run() error {
	mygo.App.SetLanguages("zh-Hans")
	a := newApp(true)
	mygo.KeepState(&a.restored)
	mygo.Theme.SetSource(a.prefs.Theme)

	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "Atlas",
			Content: ui.View(a.view),
		})
		a.mermaid.Update = a.post
		a.bindLifecycle()
		a.loadCredentialsAndConnect()
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.closeAll()
	})
	return mygo.App.Run()
}

func loadMobilePrefs(persist bool) mobilePrefs {
	p := mobilePrefs{Theme: mygo.ThemeSystem, Palette: kit.DefaultScheme}
	if !persist {
		return p
	}
	var saved mobilePrefs
	if preferences.Get(prefsKey, &saved) {
		if saved.Theme == mygo.ThemeLight || saved.Theme == mygo.ThemeDark {
			p.Theme = saved.Theme
		}
		if saved.Palette != "" {
			p.Palette = kit.SchemeChoices[kit.SchemeIndex(saved.Palette)].ID
		}
	}
	return p
}

func newApp(persist bool) *App {
	p := loadMobilePrefs(persist)
	a := &App{
		persistPrefs:       persist,
		prefs:              p,
		router:             ui.NewRouter("/"),
		themeCfg:           ui.NewSignal(kit.ThemeConfig{Palette: p.Palette}),
		themeSrc:           ui.NewSignal(p.Theme),
		urlInput:           ui.NewSignal(""),
		fpInput:            ui.NewSignal(""),
		tokenInput:         ui.NewSignal(""),
		pairInput:          ui.NewSignal(""),
		manualOpen:         ui.NewSignal(false),
		connRev:            ui.NewSignal(0),
		connectOpen:        ui.NewSignal(false),
		scannerCam:         ui.NewSignal[*camera.Camera](nil),
		scannerOpen:        ui.NewSignal(false),
		sessionsRefreshing: ui.NewSignal(false),
		sessionsRev:        ui.NewSignal(0),
		searchQuery:        ui.NewSignal(""),
		newSheetOpen:       ui.NewSignal(false),
		newCwdInput:        ui.NewSignal(""),
		newAgentID:         ui.NewSignal(""),
		newCreating:        ui.NewSignal(false),
		newErr:             ui.NewSignal(""),
		renameOpen:         ui.NewSignal(false),
		renameInput:        ui.NewSignal(""),
		renameBusy:         ui.NewSignal(false),
		renameErr:          ui.NewSignal(""),
		chats:              make(map[string]*chatSession),
		activeChatSig:      ui.NewSignal[*chatSession](nil),
		optionsOpen:        ui.NewSignal(false),
		selectOpen:         ui.NewSignal(false),
		selectTextSig:      ui.NewSignal(""),
		mermaidOpen:        ui.NewSignal(false),
		mermaidJob:         ui.NewSignal[*kit.MermaidLayout](nil),
		mermaidZoom:        ui.NewSignal(uimobile.Zoom{Scale: 1}),
		toastSig:           ui.NewSignal(""),
	}
	a.initRenderers()
	return a
}

func (a *App) initRenderers() {
	math := kit.NewMathRenderer()
	kit.InitMarkdownOptions(&a.md, kit.BodySize, kit.CodeSize, math)
	kit.InitMarkdownOptions(&a.mdNote, kit.UISize, kit.CodeSize, math)
	a.mermaid = kit.NewMermaidRenderer(a.themeCfg, func(job *kit.MermaidLayout) {
		a.mermaidJob.Set(job)
		a.mermaidZoom.Set(uimobile.Zoom{Scale: 1})
		a.mermaidOpen.Set(true)
	})
	a.router.BeforeNavigate = a.onBeforeNavigate
}

// onBeforeNavigate 同步路由器目标与当前会话状态，确保 iOS 边缘右滑返回与 Android
// 系统返回手势都能正确清理活跃会话与设置面板，而不仅限于点击顶部返回按钮。
func (a *App) onBeforeNavigate(ev ui.NavigationEvent) bool {
	if rawID, ok := strings.CutPrefix(ev.To, "/chat/"); ok && rawID != "" {
		if id, err := url.PathUnescape(rawID); err == nil {
			rawID = id
		}
		a.activeChatID = rawID
		a.restored.SessionID = rawID
		a.activeChatSig.Set(a.chats[rawID])
		return true
	}
	a.activeChatID = ""
	a.restored.SessionID = ""
	a.activeChatSig.Set(nil)
	a.optionsOpen.Set(false)
	return true
}

func (a *App) bindLifecycle() {
	a.lifecycleOff = append(a.lifecycleOff,
		mygo.App.OnActivate(func(visible bool) {
			if visible {
				a.ensureConnected()
			}
		}),
		mygo.Power.OnResume(func() {
			a.ensureConnected()
		}),
		mygo.Network.OnChanged(func(st mygo.NetworkStatus) {
			if st.Online {
				a.ensureConnected()
			}
		}),
	)
}

func (a *App) closeAll() {
	a.closeScanner()
	for _, off := range a.lifecycleOff {
		off()
	}
	a.lifecycleOff = nil
	if a.cancelToast != nil {
		a.cancelToast()
		a.cancelToast = nil
	}
	a.connGen++
	if cli := a.client; cli != nil {
		a.client = nil
		go func() { _ = cli.Close() }()
	}
}

// post 把后台结果安全投递回主线程。
func (a *App) post(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	if a.mainCtx != nil {
		a.mainCtx.Post(fn)
	}
}

// Receive 实现 protocol.Subscriber，由 ws.Client 读循环调用，快速投递到主线程处理。
func (a *App) Receive(n protocol.Notification) {
	a.post(func() { a.handleNotification(n) })
}

func (a *App) savePrefs() {
	if !a.persistPrefs {
		return
	}
	p := a.prefs
	go func() { _ = preferences.Set(prefsKey, p) }()
}

func (a *App) loadCredentialsAndConnect() {
	if !a.persistPrefs {
		return
	}
	go func() {
		a.secretsMu.Lock()
		raw, err := mygo.Secrets.Get(secretCredsKey)
		a.secretsMu.Unlock()
		if err != nil {
			if !errors.Is(err, mygo.ErrSecretNotFound) && !errors.Is(err, errors.ErrUnsupported) {
				a.post(func() { a.showToast("读取已保存配对凭据失败：" + err.Error()) })
			}
			return
		}
		var creds remoteCredentials
		if json.Unmarshal(raw, &creds) != nil || strings.TrimSpace(creds.ServerURL) == "" {
			return
		}
		a.post(func() {
			if a.serverURL != "" || a.connState == connConnected || a.connState == connConnecting {
				return
			}
			a.applyCredentials(creds, false)
			a.connectCurrent()
		})
	}()
}

// saveCredentials 与 deleteSavedCredentials 通过互斥锁加单调代次串行化，防止并发写删乱序覆盖。
func (a *App) saveCredentials() {
	if !a.persistPrefs {
		return
	}
	creds := remoteCredentials{
		ServerURL:   a.serverURL,
		Fingerprint: a.fingerprint,
		Token:       a.token,
		DeviceID:    a.deviceID,
	}
	data, err := json.Marshal(creds)
	if err != nil {
		return
	}
	gen := a.secretsGen.Add(1)
	go func() {
		a.secretsMu.Lock()
		defer a.secretsMu.Unlock()
		if a.secretsGen.Load() != gen {
			return
		}
		if err := mygo.Secrets.Set(secretCredsKey, data); err != nil &&
			!errors.Is(err, errors.ErrUnsupported) {
			a.post(func() { a.showToast("保存配对凭据失败：" + err.Error()) })
		}
	}()
}

func (a *App) deleteSavedCredentials() {
	if !a.persistPrefs {
		return
	}
	gen := a.secretsGen.Add(1)
	go func() {
		a.secretsMu.Lock()
		defer a.secretsMu.Unlock()
		if a.secretsGen.Load() != gen {
			return
		}
		if err := mygo.Secrets.Delete(secretCredsKey); err != nil &&
			!errors.Is(err, errors.ErrUnsupported) {
			a.post(func() { a.showToast("清除已保存凭据失败：" + err.Error()) })
		}
	}()
}

func mobileDeviceName() string {
	switch runtime.GOOS {
	case "ios":
		return "iPhone / iPad"
	case "android":
		return "Android 设备"
	default:
		return "Atlas 移动端"
	}
}

func (a *App) setThemeSource(src mygo.ThemeSource) {
	a.prefs.Theme = src
	a.themeSrc.Set(src)
	if a.win != nil {
		mygo.Theme.SetSource(src)
	}
	a.savePrefs()
}

func (a *App) setPalette(id string) {
	a.prefs.Palette = kit.SchemeChoices[kit.SchemeIndex(id)].ID
	a.themeCfg.Set(kit.ThemeConfig{Palette: a.prefs.Palette})
	a.savePrefs()
}

func (a *App) showToast(msg string) {
	if msg == "" {
		return
	}
	a.toastSig.Set(msg)
	if a.cancelToast != nil {
		a.cancelToast()
		a.cancelToast = nil
	}
	if a.mainCtx != nil {
		a.cancelToast = a.mainCtx.After(toastDuration, func() {
			a.toastSig.Set("")
		})
	}
}

func bump(sig *ui.Signal[int]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

func formatSessionTitle(info protocol.SessionInfo) string {
	if t := strings.TrimSpace(info.Title); t != "" {
		return t
	}
	return "未命名会话"
}

func shortPath(path string) string {
	p := strings.TrimRight(path, "/\\")
	if p == "" {
		return "默认目录"
	}
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 && i+1 < len(p) {
		return p[i+1:]
	}
	return p
}

func formatTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		s := strings.TrimRight(fmt.Sprintf("%.1f", float64(n)/1_000_000), "0")
		return strings.TrimRight(s, ".") + "M"
	case n >= 1_000:
		s := strings.TrimRight(fmt.Sprintf("%.1f", float64(n)/1_000), "0")
		return strings.TrimRight(s, ".") + "k"
	default:
		return strconv.FormatInt(n, 10)
	}
}

func withTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), requestTimeout)
}
