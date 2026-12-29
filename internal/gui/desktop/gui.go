// Package desktop 是 Atlas 的桌面入口，也是核心的一个客户端：它只通过 protocol.Service 使用核心，
// 会话的状态一律来自核心的响应与更新（见 chat），自己只存界面状态。
//
// 界面状态只在主线程读写：后台 goroutine 调用核心，结果与更新经 Window.Update 回到主线程。
// 多个会话可以同时运行，每个会话有独立的 chat 状态，也有自己的终端标签：它们随会话保留，
// 在会话被删除、丢弃或应用退出时关闭。
package desktop

import (
	"context"
	"log"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/shellenv"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	// historyPage 是每次从历史中加载的记录条数：打开会话时取最近一页，向上滚时再往前取。
	historyPage = 200
	// olderNear 是列表顶部离可见区域还有几行时开始加载更早的记录。
	olderNear = 5
	// closeTimeout 限制退出时等待运行收尾的时间。
	closeTimeout = 5 * time.Second
)

// bump 递增版本号信号，通知订阅该模块的绑定刷新。
func bump(sig *ui.Signal[int]) { kit.Bump(sig) }

// setSig 安全写入信号，兼容测试中直接构造的零值结构体。
func setSig[T any](sig *ui.Signal[T], v T) {
	if sig != nil {
		sig.Set(v)
	}
}

// peekSig 安全读取信号当前值，信号未初始化时返回零值。
func peekSig[T any](sig *ui.Signal[T]) T {
	if sig == nil {
		var zero T
		return zero
	}
	return sig.Peek()
}

// App 持有桌面端的全部界面状态。
type App struct {
	service         protocol.Service
	win             *mygo.Window
	settingsWin     *mygo.Window
	mainCtx         *ui.Context
	settingsCtx     *ui.Context
	nav             sidebarState
	optionsRefresh  int
	chats           map[string]*chat // 已打开的会话，按会话 ID
	subagentViews   map[string]*chat // 右侧检查器当前按需订阅的子会话 ID -> 所属父会话
	chatUse         uint64
	nowFn           func() time.Time           // 时钟接缝，空时使用 time.Now
	windowHidden    bool                       // 主窗口是否已隐藏到托盘
	hiddenAt        time.Time                  // 主窗口进入隐藏态的时间起点
	badges          map[string]sessionBadge    // 已回收会话的轻量状态点
	viewCache       map[string]sessionViewMemo // 已回收会话的轻量界面视图状态
	sessionOps      map[string]chan struct{}   // 同一会话的打开与关闭按发起顺序串行
	current         *chat
	currentSig      *ui.Signal[*chat]
	mountedChats    []*chat // 最近查看并保持挂载的会话视图，按 ch.used LRU 淘汰
	mountedChatsSig *ui.Signal[[]*chat]
	newCwd          string // 新建页选择的工作目录
	newAgent        string // 新建页选择的外部 Agent，空表示内置 Atlas
	newAgentPicked  bool   // 用户在本次运行中是否手动切换过新建页 Agent
	agents          []protocol.AgentInfo
	agentCmds       map[string][]string // agents.json 中各外部 Agent 的启动命令与参数，供图标识别
	agentsLoaded    bool
	agentsRev       *ui.Signal[int]
	quotas          *kit.QuotaStore // 外部 Agent 账号级订阅额度缓存，按 agentID
	newModel        string          // 新建页选择的模型，未选择时由核心决定
	newThinking     string          // 新建页选择的思考深度
	cwd             string          // 定时任务表单的默认工作目录
	keys            int
	md              markdown.Options
	mdNote          markdown.Options // 思考详情、压缩摘要与技能正文使用较小的字号
	mdFile          markdown.Options // 文件面板里的 Markdown 预览
	mermaid         *kit.MermaidRenderer
	mermaidPreview  *ui.Signal[*mermaidPreview]
	prefs           prefs
	themeCfg        *ui.Signal[themeConfig]
	clockTick       *ui.Signal[int] // 每分钟递增一次，驱动侧栏与消息相对时间更新
	settings        settingsPage
	settingsRev     *ui.Signal[int]
	tasks           tasksPage
	tasksRev        *ui.Signal[int]
	showTasks       bool // 主区显示定时任务视图，而不是当前会话
	showTasksSig    *ui.Signal[bool]
	fromTasksSig    *ui.Signal[bool]
	launch          launcher
	sideWidthSig    *ui.Signal[float32] // 右侧检查器槽宽度（含右缘空隙）
	menuChanges     *mygo.MenuItem
	menuOutline     *mygo.MenuItem
	menuSideChat    *mygo.MenuItem
	shells          int // 已创建的终端数，用作终端标签的标识
	hasUpdateSig    *ui.Signal[bool]
	errSig          *ui.Signal[string]
	toast           string // 无窗口测试时保留最近一条提示
	lightbox        *ui.Signal[*imageLightbox]

	rolledBackFn      func() string // 读取并消费启动前自动更新回滚版本号的接缝，仅首次显窗后调用一次
	rolledBackChecked bool          // 是否已在主窗口可见后检查过自动更新回滚记录

	dialog          sessionDialogs
	openImageDialog func() ([]string, error) // 选图系统对话框接缝，默认调用 mygo.Dialog.Open

	wt    worktreeState
	wtRev *ui.Signal[int]

	openingSessions map[string]int // 工作目录对应尚未完成的核心会话打开请求

	fileCreate   *fileCreateForm
	fileDelete   *fileDeleteAsk
	fileRename   *fileRenameForm
	fileDlgRev   *ui.Signal[int]
	fileWrites   map[string]int // 文件或目录尚在写入，标签或表单关闭后仍需保留
	branchCreate *branchCreateForm
	branchRev    *ui.Signal[int]

	unsaved      unsavedAsk      // 关闭有未保存修改的文件标签时的确认
	termClose    termCloseAsk    // 关闭正在运行命令的终端标签时的确认
	quitDirtySig *ui.Signal[int] // 等待确认退出时，有未保存修改的文件标签数
	discardOK    bool            // 用户确认了丢弃未保存的修改，再退出一次就不再问

	tray *mygo.Tray // 托盘图标；偏好为不显示、或建不起来时为空

	remote      *ws.Server // 桌面端内置 WebSocket 远程服务，测试时可为空
	remoteMu    sync.Mutex
	remoteOpGen atomic.Uint64
	remoteGen   int
	remoteErr   string
	remoteRev   *ui.Signal[int]
	remoteUnsub func()
}

// canPost 报告主界面是否已就绪，可接收后台 goroutine 投递回主线程的回调。
func (a *App) canPost() bool { return a.win != nil || a.mainCtx != nil || a.settingsCtx != nil }

// post 把后台结果投递回主线程：真实窗口走 Window.Update，无头测试走 mainCtx/settingsCtx.Post。
func (a *App) post(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	if a.mainCtx != nil {
		a.mainCtx.Post(fn)
		return
	}
	if a.settingsCtx != nil {
		a.settingsCtx.Post(fn)
	}
}

// Run 打开窗口，连接核心，阻塞到应用退出；退出时用 shutdown 关闭核心与远程服务。
func Run(
	connect func(protocol.Subscriber) protocol.Service,
	remote *ws.Server,
	shutdown func(context.Context) error,
) error {
	// 界面是中文的：控件自带的文字（搜索框、编辑菜单等）也用中文。
	mygo.App.SetLanguages("zh-Hans")
	mygo.Use(updater.Plugin)
	shellenv.Warm()
	a := newApp()
	mygo.Theme.SetSource(a.prefs.Theme) // 窗口创建之前定下主题，启动时不闪一下系统的
	mygo.App.OnBeforeQuit(a.confirmQuit)
	mygo.App.OnActivate(func(visible bool) { // 点 Dock 图标：窗口隐藏着就显示它
		if !visible && a.win != nil {
			a.post(a.reveal)
		}
	})
	mygo.App.OnQuit(func() {
		if a.remoteUnsub != nil {
			a.remoteUnsub()
			a.remoteUnsub = nil
		}
		a.closeAllPanels()
		ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		defer cancel()
		if err := shutdown(ctx); err != nil {
			log.Printf("关闭核心失败: %v", err)
		}
	})
	mygo.App.WhenReady(func() {
		mygo.Power.KeepRunning("运行会话与定时任务")
		a.syncTray()
		openedHidden := mygo.App.WasOpenedAtLogin()
		if openedHidden {
			a.windowHidden = true
			a.hiddenAt = a.now()
		}
		a.rolledBackFn = mygo.Updater.RolledBack
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Hidden:         openedHidden, // 登录时启动不弹窗口
			Title:          "Atlas",
			Width:          1160,
			Height:         780,
			MinWidth:       820,
			MinHeight:      460,
			StateKey:       "main",
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: titleBarMin,
			Content:        ui.View(a.view),
		})
		a.installAppMenu()
		a.mermaid.Update = a.post
		a.win.OnClose(a.closeWindow)
		syncUpdate := func() {
			a.hasUpdateSig.Set(updater.AvailableVersion() != "")
		}
		a.win.OnClosed(updater.OnChange(syncUpdate))
		syncUpdate()
		// 窗口就绪后再连接后端订阅，确保任何推送到达 Receive 时 a.win 已初始化完成。
		a.service = connect(a)
		a.attachRemote(remote)
		a.refresh()
		a.refreshAgents()
		a.start(a.current)
		a.watchTasks()
		if openedHidden {
			// 登录静默启动不会触发窗口 OnShow，但隐藏窗口仍会挂载视图并完成首帧绘制；
			// 等首帧就绪后再确认本次更新启动成功，既能拦住视图/首帧崩溃，也避免长驻后台遇异常终止误回滚。
			a.win.OnReadyToShow(mygo.Updater.ConfirmStart)
		}
	})
	return mygo.App.Run()
}

// newApp 创建应用状态，打开一个空白的新会话。
func newApp() *App {
	a := &App{
		chats:           map[string]*chat{},
		subagentViews:   map[string]*chat{},
		badges:          map[string]sessionBadge{},
		viewCache:       map[string]sessionViewMemo{},
		currentSig:      ui.NewSignal[*chat](nil),
		mountedChatsSig: ui.NewSignalFunc([]*chat(nil), slices.Equal),
		agentsRev:       ui.NewSignal(0),
		quotas:          kit.NewQuotaStore(),
		themeCfg:        ui.NewSignal(themeConfig{}),
		clockTick:       ui.NewSignal(0),
		settingsRev:     ui.NewSignal(0),
		tasksRev:        ui.NewSignal(0),
		showTasksSig:    ui.NewSignal(false),
		fromTasksSig:    ui.NewSignal(false),
		sideWidthSig:    ui.NewSignal[float32](sideSlotDefault),
		hasUpdateSig:    ui.NewSignal(false),
		errSig:          ui.NewSignal(""),
		lightbox:        ui.NewSignal[*imageLightbox](nil),
		dialog:          newSessionDialogs(),
		wtRev:           ui.NewSignal(0),
		fileDlgRev:      ui.NewSignal(0),
		branchRev:       ui.NewSignal(0),
		unsaved:         newUnsavedAsk(),
		termClose:       newTermCloseAsk(),
		quitDirtySig:    ui.NewSignal(0),
		remoteRev:       ui.NewSignal(0),
		settings: settingsPage{
			models: newModelsPage(),
			agents: newAgentsPage(),
		},
		launch:         newLauncher(),
		nav:            newSidebarState(),
		mermaidPreview: ui.NewSignal[*mermaidPreview](nil),
	}
	a.mermaid = kit.NewMermaidRenderer(a.themeCfg, func(job *mermaidLayout) {
		a.mermaidPreview.Set(newMermaidPreview(job, a.themeCfg))
	})
	a.initMarkdown()
	a.prefs = loadAppPrefs()
	a.applyFonts()
	a.syncThemeConfig()
	a.loadTasks()
	a.loadWorktreeRecovery()
	a.cwd, _ = os.UserHomeDir()
	a.newCwd = a.cwd
	a.newChatAtLazy(a.cwd)
	return a
}

// syncThemeConfig 在配色或字体偏好变更后发布新配置，驱动所有窗口更新主题与代码字体。
func (a *App) syncThemeConfig() {
	setSig(a.themeCfg, themeConfig{
		Palette:  a.prefs.Palette,
		UIFont:   a.prefs.uiFamily(),
		CodeFont: a.prefs.codeFamily(),
	})
}

func (a *App) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *App) setCurrent(ch *chat) {
	prev := a.current
	a.current = ch
	if prev != nil && prev != ch {
		prev.stopWatch()
		prev.stopWatchHead()
		a.closeSubagentSubscription(prev)
		a.markChatIdle(prev)
	}
	if ch != nil {
		ch.idleSince = time.Time{}
	}
	a.touchChat(ch)
	a.syncMountedChats()
	setSig(a.currentSig, ch)
	a.syncSelectedSession()
	if ch != nil && ch != prev {
		a.resumeActiveChat(ch)
		if !a.windowHidden && !a.showTasks && ch.panelOpen(subagentPanel) && ch.hasSubagents() {
			id := ""
			if ch.subagentView != nil {
				id = ch.subagentView.ActiveID
			}
			a.selectSubagent(ch, id)
		}
	}
}

func (a *App) setShowTasks(v bool) {
	was := a.showTasks
	a.showTasks = v
	setSig(a.showTasksSig, v)
	a.syncSelectedSession()
	if v && !was && a.current != nil {
		a.closeSubagentSubscription(a.current)
		a.current.stopWatch()
		a.current.stopWatchHead()
	} else if !v && was && a.current != nil {
		a.resumeActiveChat(a.current)
		if !a.windowHidden && a.current.panelOpen(subagentPanel) && a.current.hasSubagents() {
			id := ""
			if a.current.subagentView != nil {
				id = a.current.subagentView.ActiveID
			}
			a.selectSubagent(a.current, id)
		}
	}
}

func (a *App) syncSelectedSession() {
	sel := ""
	if !a.showTasks && a.current != nil {
		sel = a.current.id
	}
	setSig(a.nav.selectedSig, sel)
}

func (a *App) bumpNav() {
	a.nav.sections = a.prefs.Sidebar.Groups(a.nav.infos, a.prefs.SessionGroupOrder, a.now())
	bump(a.nav.rev)
}

func (a *App) bumpAgents()   { bump(a.agentsRev) }
func (a *App) bumpTasks()    { bump(a.tasksRev) }
func (a *App) bumpSettings() { bump(a.settingsRev) }
func (a *App) bumpWorktree() { bump(a.wtRev) }
func (a *App) bumpFileDlg()  { bump(a.fileDlgRev) }
func (a *App) bumpBranch()   { bump(a.branchRev) }

// showToast 在主窗口弹出轻量提示；无窗口测试时留在 a.toast 供断言检查。
func (a *App) showToast(msg string) {
	if a.mainCtx != nil {
		a.mainCtx.Toast(msg)
		a.toast = ""
		return
	}
	a.toast = msg
}

// flushRolledBackNotice 在主窗口首次可见后再读取并提示一次自动更新回滚结果，
// 避免登录静默启动时提前落盘消费 mygo-rolled-back 导致退出重开后漏看提示。
func (a *App) flushRolledBackNotice() {
	if a.rolledBackChecked || a.rolledBackFn == nil || a.windowHidden || a.mainCtx == nil {
		return
	}
	a.rolledBackChecked = true
	ver := a.rolledBackFn()
	if ver == "" {
		return
	}
	a.mainCtx.AddToast(ui.Toast{
		ID:      "updater-rolled-back",
		Title:   "更新版本 " + ver + " 启动失败，已自动回退到当前版本",
		Timeout: 8 * time.Second,
	})
}

// toastUndo 在主窗口弹出带撤销操作的操作提示。
func (a *App) toastUndo(title string, undo func()) {
	if a.mainCtx != nil {
		a.mainCtx.AddToast(ui.Toast{
			ID: title, Title: title, Timeout: 8 * time.Second, Action: "撤销", OnAction: undo,
		})
	}
}

// toastSettingsUndo 在设置窗口弹出带撤销操作的操作提示。
func (a *App) toastSettingsUndo(title string, undo func()) {
	if a.settingsCtx != nil {
		a.settingsCtx.AddToast(ui.Toast{
			ID: title, Title: title, Timeout: 8 * time.Second, Action: "撤销", OnAction: undo,
		})
	}
}

// revealItem 在系统文件管理器中显示文件或目录，失败时在主窗口提示错误。
func (a *App) revealItem(path string) { go a.revealPathSync(path, false) }

// revealSettingsItem 在系统文件管理器中显示文件或目录，失败时在设置窗口提示错误。
func (a *App) revealSettingsItem(path string) { go a.revealPathSync(path, true) }

func (a *App) revealPathSync(path string, inSettings bool) {
	if err := mygo.Shell.RevealItem(path); err != nil {
		a.post(func() { a.reportRevealErr(err, inSettings) })
	}
}

func (a *App) reportRevealErr(err error, inSettings bool) {
	msg := "无法在文件管理器中显示：" + err.Error()
	if inSettings {
		a.toastSettingsError(msg)
		return
	}
	a.showToast(msg)
}

// refreshOpenEditorsAndTerminals 在配色或代码字体变化后同步已打开编辑器、diff 与终端外观。
func (a *App) refreshOpenEditorsAndTerminals(sc scheme) {
	ct := codeTheme(sc)
	canvasTheme := canvasCodeTheme(sc)
	lightTerm := termTheme(sc.Light, sc.LightANSI)
	darkTerm := termTheme(sc.Dark, sc.DarkANSI)
	for _, ch := range a.allOpenChats() {
		if ch.files != nil {
			for _, tb := range ch.files.tabs {
				if tb.ed != nil {
					tb.ed.Theme, tb.ed.Font = canvasTheme, codeFont
					tb.ed.Refresh()
				}
			}
		}
		if ch.changes != nil {
			for _, entry := range ch.changes.views {
				if entry.diff != nil {
					entry.diff.Theme, entry.diff.Font = canvasTheme, codeFont
					entry.diff.Refresh()
				}
			}
		}
		for _, sh := range ch.terms {
			if sh.term != nil {
				sh.term.SetTheme(lightTerm, darkTerm)
				sh.term.SetFont(termFont)
			}
		}
		kit.RefreshToolThemes(ch.stream, ct, &codeFont)
		kit.RefreshToolThemes(ch.side.Stream, ct, &codeFont)
		if ch.subagentView != nil {
			kit.RefreshToolThemes(ch.subagentView.Stream, ct, &codeFont)
		}
	}
	if a.mermaidPreview != nil {
		if p := a.mermaidPreview.Peek(); p != nil && p.source != nil {
			p.source.Theme, p.source.Font = ct, codeFont
			p.source.Refresh()
		}
	}
}

// refreshOpenEditorScrollbars 在亮暗外观切换时刷新独立 editor.View，同步滚动条拇指色。
func (a *App) refreshOpenEditorScrollbars() {
	for _, ch := range a.allOpenChats() {
		if ch.files != nil {
			for _, tb := range ch.files.tabs {
				if tb.ed != nil {
					tb.ed.Refresh()
				}
			}
		}
		for _, it := range ch.stream.Items {
			if it.Call != nil && it.Call.Code != nil {
				it.Call.Code.Refresh()
			}
		}
		for _, it := range ch.side.Stream.Items {
			if it.Call != nil && it.Call.Code != nil {
				it.Call.Code.Refresh()
			}
		}
		if ch.subagentView != nil {
			for _, it := range ch.subagentView.Stream.Items {
				if it.Call != nil && it.Call.Code != nil {
					it.Call.Code.Refresh()
				}
			}
		}
	}
	if a.mermaidPreview != nil {
		if p := a.mermaidPreview.Peek(); p != nil && p.source != nil {
			p.source.Refresh()
		}
	}
}

// Receive 接收后端推来的更新，交给主线程应用到对应的会话或全局 Agent 状态。
func (a *App) Receive(n protocol.Notification) {
	if !a.canPost() {
		return
	}
	a.post(func() {
		if u, ok := n.Update.(protocol.AgentStateUpdate); ok {
			a.applyAgentStateUpdate(u)
		}
		if u, ok := n.Update.(protocol.SessionListUpdate); ok {
			a.applySessionListUpdate(u)
			return
		}
		if n.SessionID == "" {
			return
		}
		ch := a.chats[n.SessionID]
		if ch == nil {
			if owner := a.subagentViews[n.SessionID]; owner != nil {
				a.applySubagentNotification(owner, n)
				return
			}
			if u, ok := n.Update.(protocol.RunStateUpdate); ok {
				if !a.setSessionInfoRunning(n.SessionID, u.Running) || !u.Running {
					a.refresh()
				}
			}
			return
		}
		if ch.loading {
			ch.pendingUpdates = append(ch.pendingUpdates, n)
			return
		}
		a.applyNotification(ch, n)
	})
}

func (a *App) applyAgentStateUpdate(u protocol.AgentStateUpdate) {
	prevSub := ""
	for i := range a.agents {
		if a.agents[i].ID == u.AgentID {
			prevSub = a.agents[i].Subscription
			a.agents[i].Status = u.Status
			a.agents[i].Error = u.Error
			a.agents[i].Stderr = u.Stderr
			a.agents[i].Subscription = u.Subscription
			if u.Capabilities != nil {
				a.agents[i].Capabilities = *u.Capabilities
			}
			a.agents[i].Auth = u.Auth
		}
	}
	if u.Capabilities != nil {
		navChanged := false
		for i := range a.nav.infos {
			if a.nav.infos[i].AgentID == u.AgentID &&
				a.nav.infos[i].Capabilities != *u.Capabilities {
				a.nav.infos[i].Capabilities = *u.Capabilities
				navChanged = true
			}
		}
		if navChanged {
			a.bumpNav()
		}
	}
	for _, ch := range a.chats {
		if ch.agentID == u.AgentID {
			ch.agentStatus = u.Status
			ch.agentError = u.Error
			ch.agentStderr = u.Stderr
			if u.Capabilities != nil {
				ch.caps = *u.Capabilities
			}
			ch.auth = u.Auth
			ch.bump()
		}
	}
	if a.current != nil && a.current.agentID == u.AgentID {
		a.current.agentStatus = u.Status
		a.current.agentError = u.Error
		a.current.agentStderr = u.Stderr
		if u.Capabilities != nil {
			a.current.caps = *u.Capabilities
		}
		a.current.auth = u.Auth
		a.current.bump()
	}
	a.bumpAgents()
	a.bumpSettings()
	switch u.Status {
	case protocol.AgentReady:
		if u.Subscription != prevSub {
			a.quotas.Invalidate(u.AgentID)
		}
		a.onAgentReadyForQuota(u.AgentID)
	case protocol.AgentAuthRequired:
		a.quotas.Invalidate(u.AgentID)
	case protocol.AgentDisconnected, protocol.AgentError:
		a.quotas.Invalidate(u.AgentID)
		a.refresh()
	}
}

func (a *App) applyNotification(ch *chat, n protocol.Notification) {
	if n.Epoch != 0 && ch.epoch != 0 && n.Epoch != ch.epoch ||
		n.Seq != 0 && n.Seq <= ch.historyEnd {
		return
	}
	switch u := n.Update.(type) {
	case protocol.SessionInfoUpdate:
		ch.apply(u)
		if ch.job != nil {
			a.titleTask(ch)
		} else {
			a.refresh()
		}
	case protocol.UserMessageChunk:
		ch.apply(u)
		if ch.run.Running && ch.run.Kind == protocol.RunConversation && ch.runPromptSeq == 0 {
			ch.runPromptSeq = u.Seq
		}
		if ch.job == nil && u.Seq > ch.listUserSeq {
			ch.listUserSeq = u.Seq
			a.refresh()
		}
	case protocol.RunStateUpdate:
		if !ch.acceptsRunState(u) {
			return
		}
		ch.apply(u)
		if u.Invalidated {
			ch.setSubagents(kit.SettleInvalidatedSubagents(ch.subagents))
			ch.side.SettleInvalidated()
			ch.recoverQueue()
		}
		a.setSessionInfoRunning(ch.id, u.Running || ch.hasRunningSubagent())
		if u.Invalidated {
			a.askReopen(ch)
		}
		if ch.agentID != "" && (!u.Running || u.PreviousRunID != 0) {
			a.markAgentQuotaDirty(ch.agentID)
		}
		if !u.Running {
			// 定时任务的状态点仅在本地维护，交互会话以列表快照为准。
			ch.unread = ch.job != nil && ch != a.current
			if ch != a.current {
				a.markChatIdle(ch)
			}
			if ch.job != nil {
				a.refreshHistory()
			} else {
				a.refresh()
			}
			a.evictIdleChats()
			if a.chats[ch.id] != ch {
				return
			}
			if ch.changes != nil && ch.panelOpen(changesPanel) {
				a.refreshChanges(ch)
			}
			a.refreshBranch(ch, true)
		}
	case protocol.SideChatUpdate:
		ch.apply(u)
		if ch != a.current && !ch.side.Run.Running {
			a.markChatIdle(ch)
			a.evictIdleChats()
		}
	case protocol.SubagentUpdate:
		ch.apply(u)
		a.setSessionInfoRunning(ch.id, ch.run.Running || ch.hasRunningSubagent())
		if !ch.hasSubagents() {
			a.closeSubagentSubscription(ch)
			if ch.subagentView != nil {
				ch.subagentView.Clear()
			}
			if ch.panelOpen(subagentPanel) {
				ch.setInspectorOpen(false)
			}
		} else if ch == a.current && !a.windowHidden && !a.showTasks &&
			ch.panelOpen(subagentPanel) && ch.subagentView != nil &&
			ch.subagentView.ActiveID == "" && len(ch.subagents.Items) > 0 {
			a.selectSubagent(ch, ch.subagents.Items[0].SessionID)
		}
		if ch != a.current && !ch.run.Running && !ch.hasRunningSubagent() {
			a.markChatIdle(ch)
			a.evictIdleChats()
		}
	default:
		ch.apply(u)
	}
}

// newChat 切换到一个新会话：先是空白的，会话在后台建好才能发送。
func (a *App) newChat() { a.newChatAt(a.newCwd) }

func (a *App) newChatAt(cwd string) bool {
	return a.openNewChat(cwd, a.nextNewAgent(), false, false)
}

func (a *App) newChatAtLazy(cwd string) bool {
	return a.openNewChat(cwd, a.nextNewAgent(), false, true)
}

func (a *App) nextNewAgent() string {
	if a.newAgentPicked {
		return a.newAgent
	}
	return a.defaultAgentID()
}

func (a *App) openNewChat(cwd, agentID string, userPicked, lazy bool) bool {
	if a.worktreeBlocked(cwd) || !a.leave() {
		return false
	}
	a.newCwd = cwd
	a.newAgent = agentID
	if userPicked {
		a.newAgentPicked = true
	}
	a.wt.picker = nil
	a.bumpWorktree()
	a.dialog.clearTransient()
	a.setShowTasks(false)
	setSig(a.fromTasksSig, false)
	a.keys++
	ch := newChat("chat-"+strconv.Itoa(a.keys), "", cwd, agentID, a.agentDisplayName(agentID))
	a.setCurrent(ch)
	a.evictIdleChats()
	a.startSession(ch, lazy)
	return true
}

// toggleSidebar 显示或隐藏侧栏。
func (a *App) toggleSidebar() {
	next := !a.nav.hiddenSig.Peek()
	a.nav.hiddenSig.Set(next)
	if next && a.endGroupDrag() {
		a.saveSessionGroups()
	}
}
