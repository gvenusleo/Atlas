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
	"runtime"
	"slices"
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
	historyPage    = 200
	olderNear      = 5
	connectTimeout = 10 * time.Second
	requestTimeout = 15 * time.Second
	probeTimeout   = 2 * time.Second
	toastDuration  = 2200 * time.Millisecond
)

var autoReconnectDelays = [...]time.Duration{
	time.Second,
	2 * time.Second,
	4 * time.Second,
}

type connState int

const (
	connDisconnected connState = iota
	connConnecting
	connConnected
	connError
)

type mobilePrefs struct {
	Theme           mygo.ThemeSource `json:"theme,omitempty"`
	Palette         string           `json:"palette,omitempty"`
	Sidebar         *kit.SidebarView `json:"sidebar"`
	ProjectOrder    []string         `json:"project_order,omitempty"`
	CollapsedGroups []string         `json:"collapsed_groups,omitempty"`
}

type remoteCredentials struct {
	ServerURL   string `json:"serverUrl,omitempty"`
	ServerName  string `json:"serverName,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Token       string `json:"token,omitempty"`
	DeviceID    string `json:"deviceId,omitempty"`
}

type savedRoute struct {
	SessionID string `json:"sessionId,omitempty"`
}

// App 持有移动端远程控制界面的全部状态：连接后主区默认展示新建会话空白主页，
// 左侧抽屉栏镜像桌面端侧边栏用于切换、搜索与管理会话。
type App struct {
	win          *mygo.Window
	mainCtx      *ui.Context
	router       *ui.Router
	persistPrefs bool
	prefsSet     func(string, any) error
	prefs        mobilePrefs
	restored     savedRoute

	themeCfg   *ui.Signal[kit.ThemeConfig]
	themeSrc   *ui.Signal[mygo.ThemeSource]
	themeIdx   *ui.Signal[int]
	paletteSig *ui.Signal[string]
	clockTick  *ui.Signal[int]
	md         markdown.Options
	mdNote     markdown.Options
	mermaid    *kit.MermaidRenderer

	// 远程连接与配对鉴权状态。
	booting            bool
	bootCancel         func()
	inForeground       bool
	silentReconnecting bool
	hapticOnConnect    bool
	probing            bool
	dialing            bool
	autoRetryAttempt   int
	reconnectCancel    func()
	client             *ws.Client
	connGen            int
	pairGen            int
	manualDisconnect   bool
	authRevoked        bool
	pairing            bool
	readingQR          bool
	qrReadGen          int
	pickQRImage        func(context.Context) ([]string, error)
	pickChatImages     func(context.Context) ([]string, error)
	openLocalFile      func(path string) error
	saveLocalFile      func(path, name string) (string, error)
	downloadCacheDir   func() (string, error)
	writeClipboard     func(string)
	dlCache            downloadCacheCoord
	exportingNative    atomic.Bool
	pairErr            string
	serverURL          string
	serverName         string
	fingerprint        string
	token              string
	deviceID           string
	deviceInfo         func() ws.DeviceInfo
	localDevice        ws.DeviceInfo
	localDeviceLoading bool
	pairInput          *ui.Signal[string]
	connState          connState
	connErr            string
	connRev            *ui.Signal[int]
	connectGoHome      bool
	clearPairOpen      *ui.Signal[bool]
	connDetailsOpen    *ui.Signal[bool]
	repairOpen         *ui.Signal[bool]
	scannerCam         *ui.Signal[*camera.Camera]
	scannerOpen        *ui.Signal[bool]
	secretsMu          sync.Mutex
	secretsWG          sync.WaitGroup
	secretsGen         atomic.Uint64

	// 左侧会话抽屉、搜索、工作目录与 Agent 状态。
	drawerOpen         *ui.Signal[bool]
	leftDrawerPull     *drawerPullHost
	rightDrawerPull    *drawerPullHost
	sidebar            *ui.Signal[kit.SidebarView]
	sidebarOpen        *ui.Signal[bool]
	hasPrefs           bool
	filteredCollapsed  *ui.Set[string]
	collapsedGroups    *ui.Set[string]
	sessions           []protocol.SessionInfo
	workspaces         []string
	defaultCwd         string
	agents             []protocol.AgentInfo
	sessionsLoading    bool
	sessionsReadAgain  bool
	sessionsErr        string
	sessionsRefreshing *ui.Signal[bool]
	sessionsRev        *ui.Signal[int]
	searchQuery        *ui.Signal[string]

	// 独立配置选择器、操作菜单、重命名与删除确认弹窗状态。
	workspaceOpen           *ui.Signal[bool]
	workspaceQuery          *ui.Signal[string]
	workspaceInput          *ui.Signal[string]
	workspaceCustomOpen     *ui.Signal[bool]
	agentPickerOpen         *ui.Signal[bool]
	modelPickerOpen         *ui.Signal[bool]
	modelQuery              *ui.Signal[string]
	configPickerOpen        *ui.Signal[bool]
	configPickerID          string
	configPickerRev         *ui.Signal[int]
	menuOpen                *ui.Signal[bool]
	menuSessionID           string
	menuTitle               string
	menuSubtitle            string
	menuActions             []menuAction
	menuRev                 *ui.Signal[int]
	renameOpen              *ui.Signal[bool]
	renameGen               int
	renameID                string
	groupName               *ui.Signal[string]
	groupFormOpen           *ui.Signal[bool]
	groupSessionID          string
	groupOriginal           string
	renameInput             *ui.Signal[string]
	renameBusy              *ui.Signal[bool]
	renameErr               *ui.Signal[string]
	deleteConfirmOpen       *ui.Signal[bool]
	deleteConfirmID         string
	deleteConfirmRemoveOnly bool
	deleteConfirmRev        *ui.Signal[int]
	prefsMu                 sync.Mutex
	prefsWG                 sync.WaitGroup
	prefsGen                atomic.Uint64

	// 当前会话工作区、用量、右侧工作区抽屉与浮层。
	chats                  map[string]*chatSession
	sessionOps             map[string]chan struct{} // 同一会话的打开与退订按主线程发起顺序串行
	chatUse                uint64
	current                *chatSession
	currentSig             *ui.Signal[*chatSession]
	nextChatKey            int
	inspectorOpen          *ui.Signal[bool]
	inspectorOpeningByCode bool // 区分代码打开与手势拉出，在 ui.Watch 刷出时消费
	inspectorTab           *ui.Signal[int]
	changeScopeOpen        *ui.Signal[bool]
	changeBasePicking      *ui.Signal[bool]
	changeBaseQuery        *ui.Signal[string]
	changeOptionsOpen      *ui.Signal[bool]
	fileActionsOpen        *ui.Signal[bool]
	usageOpen              *ui.Signal[bool]
	sideChatOpen           *ui.Signal[bool]
	subagentView           *mobileSubagentView
	quotas                 *kit.QuotaStore
	lightboxSig            *ui.Signal[ui.ImageSource]
	lightboxZoom           *ui.Signal[uimobile.Zoom]
	lightboxGen            uint64
	lightboxW              int // 大图预览预设完整像素宽，避免宽屏后台高清图替换时尺寸跳动
	lightboxH              int
	mermaidOpen            *ui.Signal[bool]
	mermaidJob             *ui.Signal[*kit.MermaidLayout]
	mermaidMode            *ui.Signal[int]
	mermaidZoom            *ui.Signal[uimobile.Zoom]
	lifecycleOff           []func()
	sessionsReqGen         int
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

func loadMobilePrefs(get func(string, any) bool) (mobilePrefs, bool) {
	p := mobilePrefs{Theme: mygo.ThemeSystem, Palette: kit.DefaultScheme}
	p.Sidebar = &kit.SidebarView{RecentProjects: true}
	var saved mobilePrefs
	if get == nil || !get(prefsKey, &saved) {
		p.Sidebar.Mode = kit.ByRecent
		return p, false
	}
	if saved.Theme == mygo.ThemeLight || saved.Theme == mygo.ThemeDark {
		p.Theme = saved.Theme
	}
	if saved.Palette != "" {
		p.Palette = kit.SchemeChoices[kit.SchemeIndex(saved.Palette)].ID
	}
	if saved.Sidebar != nil {
		p.Sidebar = saved.Sidebar
	}
	p.ProjectOrder = saved.ProjectOrder
	p.CollapsedGroups = saved.CollapsedGroups
	return p, true
}

func newApp(persist bool) *App {
	if !persist {
		return newAppWithPrefs(false, nil, nil)
	}
	return newAppWithPrefs(true, preferences.Get, preferences.Set)
}

func newAppWithPrefs(
	persistSecrets bool,
	prefsGet func(string, any) bool,
	prefsSet func(string, any) error,
) *App {
	registerEmbeddedFonts()
	p, hasPrefs := loadMobilePrefs(prefsGet)
	router := newMobileRouter()
	a := &App{
		router:       router,
		persistPrefs: persistSecrets,
		prefsSet:     prefsSet,
		prefs:        p,
		booting:      persistSecrets,
		inForeground: true,
		themeCfg: ui.NewSignal(kit.ThemeConfig{
			Palette:  p.Palette,
			CodeFont: mCodeFontFamily,
		}),
		themeSrc:           ui.NewSignal(p.Theme),
		themeIdx:           ui.NewSignal(kit.ThemeOptionIndex(p.Theme)),
		paletteSig:         ui.NewSignal(p.Palette),
		clockTick:          ui.NewSignal(0),
		pairInput:          ui.NewSignal(""),
		connRev:            ui.NewSignal(0),
		clearPairOpen:      ui.NewSignal(false),
		connDetailsOpen:    ui.NewSignal(false),
		repairOpen:         ui.NewSignal(false),
		scannerCam:         ui.NewSignal[*camera.Camera](nil),
		scannerOpen:        ui.NewSignal(false),
		drawerOpen:         ui.NewSignal(false),
		leftDrawerPull:     &drawerPullHost{},
		rightDrawerPull:    &drawerPullHost{},
		sidebar:            ui.NewSignal(*p.Sidebar),
		sidebarOpen:        ui.NewSignal(false),
		hasPrefs:           hasPrefs,
		filteredCollapsed:  ui.NewSet[string](),
		collapsedGroups:    ui.NewSet(p.CollapsedGroups...),
		sessionsRefreshing: ui.NewSignal(false),
		sessionsRev:        ui.NewSignal(0),
		searchQuery:        ui.NewSignal(""),
		chats:              make(map[string]*chatSession),
		currentSig:         ui.NewSignal[*chatSession](nil),
		usageOpen:          ui.NewSignal(false),
		sideChatOpen:       ui.NewSignal(false),
		quotas:             kit.NewQuotaStore(),
		lightboxSig:        ui.NewSignal[ui.ImageSource](nil),
		lightboxZoom:       ui.NewSignal(uimobile.Zoom{Scale: 1}),
		mermaidOpen:        ui.NewSignal(false),
		mermaidJob:         ui.NewSignal[*kit.MermaidLayout](nil),
		mermaidMode:        ui.NewSignal(0),
		mermaidZoom:        ui.NewSignal(uimobile.Zoom{Scale: 1}),
	}
	a.initPickerSignals()
	// 离开设置页时关闭确认弹层并收起页内折叠区，防止浮层残留或下次进入停在展开态。
	router.BeforeNavigate = func(ev ui.NavigationEvent) bool {
		if ev.From == "/settings" && ev.To != "/settings" {
			a.clearPairOpen.Set(false)
			a.connDetailsOpen.Set(false)
			a.repairOpen.Set(false)
		}
		return true
	}
	a.initRenderers()
	return a
}

func newMobileRouter() *ui.Router {
	router := ui.NewRouter("/")
	if runtime.GOOS == "android" {
		router.Transition = ui.PageSlideFade
	} else {
		router.Transition = ui.PageSlide
	}
	return router
}

func (a *App) initPickerSignals() {
	a.workspaceOpen = ui.NewSignal(false)
	a.workspaceQuery = ui.NewSignal("")
	a.workspaceInput = ui.NewSignal("")
	a.workspaceCustomOpen = ui.NewSignal(false)
	a.agentPickerOpen = ui.NewSignal(false)
	a.modelPickerOpen = ui.NewSignal(false)
	a.modelQuery = ui.NewSignal("")
	a.configPickerOpen = ui.NewSignal(false)
	a.configPickerRev = ui.NewSignal(0)
	a.menuOpen = ui.NewSignal(false)
	a.menuRev = ui.NewSignal(0)
	a.groupFormOpen = ui.NewSignal(false)
	a.groupName = ui.NewSignal("")
	a.renameOpen = ui.NewSignal(false)
	a.renameInput = ui.NewSignal("")
	a.renameBusy = ui.NewSignal(false)
	a.renameErr = ui.NewSignal("")
	a.deleteConfirmOpen = ui.NewSignal(false)
	a.deleteConfirmRev = ui.NewSignal(0)
	a.inspectorOpen = ui.NewSignal(false)
	a.inspectorTab = ui.NewSignal(mInspectorChangesTab)
	a.changeScopeOpen = ui.NewSignal(false)
	a.changeBasePicking = ui.NewSignal(false)
	a.changeBaseQuery = ui.NewSignal("")
	a.changeOptionsOpen = ui.NewSignal(false)
	a.fileActionsOpen = ui.NewSignal(false)
}

func (a *App) openSettings() {
	a.drawerOpen.Set(false)
	a.closeAllPickers()
	a.ensureLocalDeviceInfo()
	if a.router.Path() != "/settings" {
		a.router.Push("/settings")
	}
}

func (a *App) closeSettings() {
	if a.router.Path() == "/settings" {
		a.navigateBack()
	}
}

func (a *App) openSearch() {
	a.drawerOpen.Set(false)
	a.closeAllPickers()
	a.searchQuery.Set("")
	if a.router.Path() != "/search" {
		a.router.Push("/search")
	}
}

func (a *App) closeSearch() {
	if a.router.Path() == "/search" {
		a.navigateBack()
	}
}

func (a *App) navigateBack() {
	if a.router.CanGoBack() {
		a.router.Back()
		return
	}
	if a.router.Path() != "/" {
		a.router.Replace("/")
	}
}

func (a *App) goHome() {
	for a.router.CanGoBack() && a.router.Path() != "/" {
		a.router.Back()
	}
	if a.router.Path() != "/" {
		a.router.Replace("/")
	}
}

func (a *App) closeAllPickers() {
	a.closeInspector()
	a.closeOverlaysExceptInspector()
}

func (a *App) closeOverlaysExceptInspector() {
	a.changeScopeOpen.Set(false)
	a.changeOptionsOpen.Set(false)
	a.fileActionsOpen.Set(false)
	a.workspaceOpen.Set(false)
	a.agentPickerOpen.Set(false)
	a.modelPickerOpen.Set(false)
	a.configPickerOpen.Set(false)
	a.usageOpen.Set(false)
	a.sideChatOpen.Set(false)
	if ch := a.current; ch != nil {
		ch.side.OpenSig.Set(false)
	}
	if a.subagentView != nil {
		a.subagentView.obs.PickerOpen.Set(false)
	}
	a.menuOpen.Set(false)
	a.menuSessionID = ""
	a.sidebarOpen.Set(false)
	a.groupFormOpen.Set(false)
	a.closeLightbox()
	a.mermaidOpen.Set(false)
}

func (a *App) initRenderers() {
	math := kit.NewMathRenderer()
	kit.InitMarkdownOptions(&a.md, mBodySize, mCodeSize, math)
	kit.InitMarkdownOptions(&a.mdNote, mCaptionSize, mCodeSize, math)
	a.mermaid = kit.NewMermaidRenderer(a.themeCfg, func(job *kit.MermaidLayout) {
		a.mermaidJob.Set(job)
		a.mermaidMode.Set(0)
		a.mermaidZoom.Set(uimobile.Zoom{Scale: 1})
		a.mermaidOpen.Set(true)
	})
	a.mermaid.TouchMode = true
}

func (a *App) bindLifecycle() {
	a.lifecycleOff = append(a.lifecycleOff,
		mygo.App.OnActivate(func(visible bool) {
			if visible {
				a.onEnterForeground()
			}
		}),
		mygo.App.OnDidBecomeActive(func() {
			a.onEnterForeground()
		}),
		mygo.App.OnDidResignActive(func() {
			a.onEnterBackground()
		}),
		mygo.Power.OnResume(func() {
			a.onEnterForeground()
		}),
		mygo.Power.OnSuspend(func() {
			a.onEnterBackground()
		}),
		mygo.Network.OnChanged(func(st mygo.NetworkStatus) {
			if st.Online && a.inForeground {
				a.autoRetryAttempt = 0
				a.ensureConnected()
			}
		}),
	)
}

func (a *App) closeAll() {
	a.stopBootTimer()
	a.stopReconnectTimer()
	a.closeScanner()
	for _, ch := range a.chats {
		if ch.inspector != nil {
			ch.inspector.cancelInFlight()
		}
	}
	if a.current != nil && a.current.inspector != nil &&
		(a.current.id == "" || a.chats[a.current.id] != a.current) {
		a.current.inspector.cancelInFlight()
	}
	for _, off := range a.lifecycleOff {
		off()
	}
	a.lifecycleOff = nil
	a.connGen++
	if cli := a.client; cli != nil {
		a.client = nil
		go func() { _ = cli.Close() }()
	}
	a.prefsWG.Wait()
	a.secretsWG.Wait()
}

func (a *App) startBootGrace(c *ui.Context) {
	if !a.booting {
		return
	}
	a.stopBootTimer()
	a.bootCancel = c.After(mBootGracePeriod, func() {
		a.bootCancel = nil
		a.finishBoot()
	})
	ui.OnCleanup(a.stopBootTimer)
}

func (a *App) stopBootTimer() {
	if a.bootCancel != nil {
		a.bootCancel()
		a.bootCancel = nil
	}
}

func (a *App) finishBoot() {
	a.stopBootTimer()
	if !a.booting {
		return
	}
	a.booting = false
	bump(a.connRev)
}

// post 把后台结果安全投递回主线程。
func (a *App) post(fn func()) {
	_ = a.postOK(fn)
}

func (a *App) postOK(fn func()) bool {
	if a.win != nil {
		a.win.Update(fn)
		return true
	}
	if a.mainCtx != nil {
		a.mainCtx.Post(fn)
		return true
	}
	return false
}

func (a *App) savePrefs() {
	if a.prefsSet == nil {
		return
	}
	a.hasPrefs = true
	p := a.prefs
	p.Sidebar = new(a.sidebar.Peek())
	p.ProjectOrder = slices.Clone(p.ProjectOrder)
	p.CollapsedGroups = a.collapsedGroups.PeekKeys()
	slices.Sort(p.CollapsedGroups)
	set := a.prefsSet
	gen := a.prefsGen.Add(1)
	a.prefsWG.Go(func() {
		a.prefsMu.Lock()
		defer a.prefsMu.Unlock()
		if a.prefsGen.Load() != gen {
			return
		}
		_ = set(prefsKey, p)
	})
}

func (a *App) loadCredentialsAndConnect() {
	if !a.persistPrefs {
		a.finishBoot()
		return
	}
	go func() {
		a.secretsMu.Lock()
		raw, err := mygo.Secrets.Get(secretCredsKey)
		a.secretsMu.Unlock()
		if err != nil {
			a.post(func() {
				a.finishBoot()
				if !errors.Is(err, mygo.ErrSecretNotFound) &&
					!errors.Is(err, errors.ErrUnsupported) {
					a.showToast("读取已保存配对凭据失败：" + err.Error())
				}
			})
			return
		}
		var creds remoteCredentials
		if json.Unmarshal(raw, &creds) != nil || strings.TrimSpace(creds.ServerURL) == "" {
			a.post(a.finishBoot)
			return
		}
		a.post(func() {
			busy := a.pairing || a.serverURL != "" || a.dialing ||
				a.connState == connConnected || a.connState == connConnecting
			if busy {
				a.finishBoot()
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
		ServerName:  a.serverName,
		Fingerprint: a.fingerprint,
		Token:       a.token,
		DeviceID:    a.deviceID,
	}
	if creds.ServerURL == "" {
		a.deleteSavedCredentials()
		return
	}
	raw, err := json.Marshal(creds)
	if err != nil {
		return
	}
	gen := a.secretsGen.Add(1)
	a.secretsWG.Go(func() {
		a.secretsMu.Lock()
		defer a.secretsMu.Unlock()
		if a.secretsGen.Load() != gen {
			return
		}
		if err := mygo.Secrets.Set(
			secretCredsKey, raw, mygo.SecretOptions{ThisDeviceOnly: true},
		); err != nil &&
			!errors.Is(err, errors.ErrUnsupported) {
			a.post(func() { a.showToast("保存配对凭据失败：" + err.Error()) })
		}
	})
}

func (a *App) deleteSavedCredentials() {
	if !a.persistPrefs {
		return
	}
	gen := a.secretsGen.Add(1)
	a.secretsWG.Go(func() {
		a.secretsMu.Lock()
		defer a.secretsMu.Unlock()
		if a.secretsGen.Load() != gen {
			return
		}
		if err := mygo.Secrets.Delete(secretCredsKey); err != nil &&
			!errors.Is(err, mygo.ErrSecretNotFound) &&
			!errors.Is(err, errors.ErrUnsupported) {
			a.post(func() { a.showToast("清除配对凭据失败：" + err.Error()) })
		}
	})
}

func (a *App) setThemeSource(src mygo.ThemeSource) {
	a.prefs.Theme = src
	a.themeSrc.Set(src)
	if idx := kit.ThemeOptionIndex(src); a.themeIdx.Peek() != idx {
		a.themeIdx.Set(idx)
	}
	if a.win != nil {
		a.post(func() { mygo.Theme.SetSource(src) })
	}
	a.savePrefs()
}

func (a *App) setPalette(id string) {
	a.prefs.Palette = id
	cfg := a.themeCfg.Peek()
	cfg.Palette = id
	a.themeCfg.Set(cfg)
	if a.paletteSig.Peek() != id {
		a.paletteSig.Set(id)
	}
	a.refreshOpenToolThemes(kit.SchemeByID(id))
	a.savePrefs()
}

func (a *App) refreshOpenToolThemes(sc kit.Scheme) {
	theme := kit.CodeTheme(sc)
	canvasTheme := kit.CanvasCodeTheme(sc)
	for _, ch := range a.chats {
		kit.RefreshToolThemes(ch.stream, theme, nil)
		kit.RefreshToolThemes(ch.side.Stream, theme, nil)
		refreshInspectorThemes(ch, canvasTheme)
	}
	if a.current != nil && (a.current.id == "" || a.chats[a.current.id] != a.current) {
		kit.RefreshToolThemes(a.current.stream, theme, nil)
		kit.RefreshToolThemes(a.current.side.Stream, theme, nil)
		refreshInspectorThemes(a.current, canvasTheme)
	}
}

func (a *App) showToast(msg string) {
	if a.mainCtx == nil || msg == "" {
		return
	}
	a.mainCtx.AddToast(ui.Toast{
		ID:      msg,
		Title:   msg,
		Timeout: toastDuration,
	})
}

func (a *App) showToastAction(msg, action string, onAction func()) {
	if a.mainCtx == nil || msg == "" {
		return
	}
	a.mainCtx.AddToast(ui.Toast{
		ID:       msg,
		Title:    msg,
		Action:   action,
		OnAction: onAction,
		Timeout:  2 * toastDuration,
	})
}

func (a *App) peekScheme() kit.Scheme {
	return kit.SchemeByID(a.themeCfg.Peek().Palette)
}

func bump(sig *ui.Signal[int]) { kit.Bump(sig) }

func withTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), requestTimeout)
}

func (a *App) nextLocalChatKey() string {
	a.nextChatKey++
	return "m-" + strconv.Itoa(a.nextChatKey)
}
