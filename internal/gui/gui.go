// Package gui 是 Atlas 的桌面入口，也是核心的一个客户端：它只通过 protocol.Service 使用核心，
// 会话的状态一律来自核心的响应与更新（见 chat），自己只存界面状态。
//
// 界面状态只在主线程读写：后台 goroutine 调用核心，结果与更新经 Window.Update 回到主线程。
// 多个会话可以同时运行，每个会话有独立的 chat 状态，也有自己的终端标签：它们随会话保留，
// 在会话被删除、丢弃或应用退出时关闭。
package gui

import (
	"context"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/shellenv"
)

const (
	// historyPage 是每次从历史中加载的记录条数：打开会话时取最近一页，向上滚时再往前取。
	historyPage = 200
	// olderNear 是列表顶部离可见区域还有几行时开始加载更早的记录。
	olderNear = 5
	// closeTimeout 限制退出时等待运行收尾的时间。
	closeTimeout = 5 * time.Second
)

// App 持有桌面端的全部界面状态。
type App struct {
	service        protocol.Service
	win            *mygo.Window
	settingsWin    *mygo.Window
	nav            sidebarState
	optionsRefresh int
	chats          map[string]*chat // 已打开的会话，按会话 ID
	chatUse        uint64
	badges         map[string]sessionBadge    // 已回收会话的轻量状态点
	viewCache      map[string]sessionViewMemo // 已回收会话的轻量界面视图状态
	sessionOps     map[string]chan struct{}   // 同一会话的打开与关闭按发起顺序串行
	current        *chat
	newCwd         string // 新建页选择的工作目录
	newAgent       string // 新建页选择的外部 Agent，空表示内置 Atlas
	newAgentPicked bool   // 用户在本次运行中是否手动切换过新建页 Agent
	agents         []protocol.AgentInfo
	agentsLoaded   bool
	quotas         map[string]*agentQuotaState // 外部 Agent 账号级订阅额度缓存，按 agentID
	newModel       string                      // 新建页选择的模型，未选择时由核心决定
	newThinking    string                      // 新建页选择的思考深度
	cwd            string                      // 定时任务表单的默认工作目录
	keys           int
	md             markdown.Options
	mdNote         markdown.Options // 思考详情、压缩摘要与技能正文使用较小的字号
	mdFile         markdown.Options // 文件面板里的 Markdown 预览
	mermaid        mermaidRenderer
	code           *editor.Theme // 代码高亮，内容不变时沿用同一个指针，Markdown 才不会每帧重算
	prefs          prefs
	settings       settingsPage
	tasks          tasksPage
	showTasks      bool // 主区显示定时任务视图，而不是当前会话
	fromTasks      bool // 当前会话是从定时任务视图打开的：标题栏的面包屑通向视图
	crumb          int  // 面包屑上刚点的一项
	launch         launcher
	sideWidth      float32   // 右侧检查器槽宽度（含右缘空隙）
	mainBox        ui.Handle // 主区容器标识，用于读取精确可用宽度
	sideFocus      ui.Handle // 右侧检查器焦点容器
	sideFocused    bool      // 当前焦点是否位于右侧检查器内
	menuChanges    *mygo.MenuItem
	menuOutline    *mygo.MenuItem
	shells         int // 已创建的终端数，用作终端标签的标识
	hasUpdate      bool
	err            string
	toast          string     // 待显示的一次性提示，下一帧弹出后清空
	pendingToasts  []ui.Toast // 主窗口待显示的操作提示（如带撤销）
	settingsToasts []ui.Toast // 设置窗口待显示的操作提示
	lightbox       *imageLightbox

	dialog sessionDialogs

	wt worktreeState

	openingSessions map[string]int // 工作目录对应尚未完成的核心会话打开请求

	fileCreate       *fileCreateForm
	fileDelete       *fileDeleteAsk
	fileRename       *fileRenameForm
	fileWrites       map[string]int // 文件或目录尚在写入，标签或表单关闭后仍需保留
	branchCreate     *branchCreateForm
	closeTermConfirm *closeTermRequest
	diffSplit        bool // 更改面板是否并排对比，本次运行内跨会话记忆

	unsaved   unsavedAsk // 关闭有未保存修改的文件标签时的确认
	quitDirty int        // 等待确认退出时，有未保存修改的文件标签数
	discardOK bool       // 用户确认了丢弃未保存的修改，再退出一次就不再问

	tray     *mygo.Tray // 托盘图标；偏好为不显示、或建不起来时为空
	quitting bool       // 退出已经确认，窗口接着关闭；退出被取消时清除
}

// Run 打开窗口，连接核心，阻塞到应用退出；退出时用 shutdown 关闭核心。
func Run(
	connect func(protocol.Subscriber) protocol.Service, shutdown func(context.Context) error,
) error {
	// 界面是中文的：控件自带的文字（搜索框、编辑菜单等）也用中文。
	mygo.App.SetLanguages("zh-Hans")
	mygo.Use(native.Plugin)
	shellenv.Warm()
	a := newApp()
	mygo.Theme.SetSource(a.prefs.Theme) // 窗口创建之前定下主题，启动时不闪一下系统的
	a.service = connect(a)
	mygo.App.OnBeforeQuit(a.beforeQuit)
	mygo.App.OnQuitCanceled(func() { a.quitting = false })
	mygo.App.OnActivate(func(visible bool) { // 点 Dock 图标：窗口隐藏着就显示它
		if !visible && a.win != nil {
			a.win.Update(a.reveal)
		}
	})
	mygo.App.OnQuit(func() {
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
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Hidden:               mygo.App.WasOpenedAtLogin(), // 登录时启动不弹窗口
			Title:                "Atlas",
			Width:                1160,
			Height:               780,
			MinWidth:             820,
			MinHeight:            460,
			StateKey:             "main",
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 16, Y: 16},
			Content:              ui.View(a.view),
		})
		a.installAppMenu()
		a.mermaid.update = a.win.Update
		a.win.OnClose(a.closeWindow)
		syncUpdate := func() {
			a.hasUpdate = updater.AvailableVersion() != ""
			a.win.Invalidate()
		}
		a.win.OnClosed(updater.OnChange(syncUpdate))
		syncUpdate()
		a.refresh()
		a.refreshAgents()
		a.start(a.current)
		a.watchTasks()
	})
	return mygo.App.Run()
}

// newApp 创建应用状态，打开一个空白的新会话。
func newApp() *App {
	a := &App{
		chats:     map[string]*chat{},
		badges:    map[string]sessionBadge{},
		viewCache: map[string]sessionViewMemo{},
		nav:       sidebarState{width: sidebarDefault, shown: 1, more: map[string]bool{}},
		sideWidth: sideSlotDefault,
	}
	a.initMarkdown()
	a.prefs = loadAppPrefs()
	useScheme(a.prefs.Palette)
	a.applyFonts()
	a.loadTasks()
	a.loadWorktreeRecovery()
	a.cwd, _ = os.UserHomeDir()
	a.newCwd = a.cwd
	a.newChatAtLazy(a.cwd)
	return a
}

// toastUndo 在主窗口弹出带撤销操作的操作提示。
func (a *App) toastUndo(title string, undo func()) {
	a.pendingToasts = append(a.pendingToasts, ui.Toast{
		ID: title, Title: title, Timeout: 8 * time.Second, Action: "撤销", OnAction: undo,
	})
}

// toastSettingsUndo 在设置窗口弹出带撤销操作的操作提示。
func (a *App) toastSettingsUndo(title string, undo func()) {
	a.settingsToasts = append(a.settingsToasts, ui.Toast{
		ID: title, Title: title, Timeout: 8 * time.Second, Action: "撤销", OnAction: undo,
	})
}

// Receive 接收后端推来的更新，交给主线程应用到对应的会话或全局 Agent 状态。
func (a *App) Receive(n protocol.Notification) {
	a.win.Update(func() {
		if u, ok := n.Update.(protocol.AgentStateUpdate); ok {
			a.applyAgentStateUpdate(u)
		}
		if n.SessionID == "" {
			return
		}
		ch := a.chats[n.SessionID]
		if ch == nil {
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
	for i := range a.agents {
		if a.agents[i].ID == u.AgentID {
			a.agents[i].Status = u.Status
			a.agents[i].Error = u.Error
			a.agents[i].Stderr = u.Stderr
			a.agents[i].Auth = u.Auth
		}
	}
	for _, ch := range a.chats {
		if ch.agentID == u.AgentID {
			ch.agentStatus = u.Status
			ch.agentError = u.Error
			ch.agentStderr = u.Stderr
			ch.auth = u.Auth
		}
	}
	if a.current != nil && a.current.agentID == u.AgentID {
		a.current.agentStatus = u.Status
		a.current.agentError = u.Error
		a.current.agentStderr = u.Stderr
		a.current.auth = u.Auth
	}
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
	if u.Status == protocol.AgentReady {
		a.onAgentReadyForQuota(u.AgentID)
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
			ch.recoverQueue()
			a.askReopen(ch)
		}
		if ch.agentID != "" && (!u.Running || u.PreviousRunID != 0) {
			a.markAgentQuotaDirty(ch.agentID)
		}
		if !u.Running {
			// 普通会话出错时侧栏已经有红点。任务会话出错也标为未读。
			ch.unread = ch != a.current && (ch.err == "" || ch.job != nil)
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
	a.dialog.clearTransient()
	a.showTasks, a.fromTasks = false, false
	a.keys++
	a.current = &chat{
		key:          "chat-" + strconv.Itoa(a.keys),
		cwd:          cwd,
		agentID:      agentID,
		agentName:    a.agentDisplayName(agentID),
		inspectorTab: changesPanel,
	}
	a.touchChat(a.current)
	a.evictIdleChats()
	a.startSession(a.current, lazy)
	return true
}

// toggleSidebar 显示或隐藏侧栏。
func (a *App) toggleSidebar() {
	a.nav.hidden = !a.nav.hidden
	if a.nav.hidden && a.endGroupDrag() {
		a.saveSessionGroups()
	}
}
