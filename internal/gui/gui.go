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
	"github.com/egoist/mygo/ui/markdown/parser"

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
	infos          []protocol.SessionInfo // 侧栏会话，按更新时间倒序
	groups         []group                // 侧栏分组，按保存的顺序排列
	listed         bool                   // 会话列表至少读到过一次；之前列表为空不说明没有会话
	listReading    bool
	listReadAgain  bool
	listDuringDrag *sessionList // 拖动期间最新的查询结果
	sidebarScroll  ui.ScrollState
	groupDrag      groupDragState
	groupSaveRetry bool // 分组偏好上次保存失败，刷新后重试
	foldSaveRetry  bool
	optionsRefresh int
	chats          map[string]*chat // 已打开的会话，按会话 ID
	current        *chat
	newCwd         string // 新建页选择的工作目录
	newModel       string // 新建页选择的模型，未选择时由核心决定
	newThinking    string // 新建页选择的思考深度
	cwd            string // 定时任务表单的默认工作目录
	keys           int
	sidebarWidth   float32
	shown          float32 // 侧栏展开程度：1 完全展开，0 完全收起，动画中取中间值
	md             markdown.Options
	mdNote         markdown.Options // 面板里的小号 Markdown，如压缩的摘要
	mdFile         markdown.Options // 文件面板里的 Markdown 预览
	mermaid        mermaidRenderer
	code           *editor.Theme // 代码高亮，内容不变时沿用同一个指针，Markdown 才不会每帧重算
	keyNav         bool          // 侧栏正在用键盘操作：切换会话时输入框不抢走焦点
	prefs          prefs
	settings       settingsPage
	tasks          tasksPage
	showTasks      bool // 主区显示定时任务视图，而不是当前会话
	fromTasks      bool // 当前会话是从定时任务视图打开的：标题栏的面包屑通向视图
	crumb          int  // 面包屑上刚点的一项
	launch         launcher
	more           map[string]bool // 已点“显示更多”的目录分组
	sideWidth      float32         // 右侧栏的宽度，各面板共用
	stackHeight    float32         // 两个面板上下叠放时，上面那张卡片的高度；0 时各占一半
	leftWidth      float32         // 三个面板时左列的宽度；0 时两列各占一半
	shells         int             // 已创建的终端数，用作终端标签的标识
	sidebarHidden  bool
	hasUpdate      bool
	err            string
	toast          string // 待显示的一次性提示，下一帧弹出后清空

	// 重命名与删除对话框的状态。
	renameID, renameText string
	renameOpen           bool
	deleteID             string
	deleteOpen           bool
	directoryDelete      directoryDeletion

	// 工作目录不存在时的提示：指向打不开的会话，以及上一次新建目录失败的原因。
	cwdGoneChat *chat
	cwdGoneErr  string
	cwdGoneOpen bool

	worktrees            *worktreePicker
	creatingWorktree     bool
	switchingBranches    map[string]string // Git 目录对应正在切换分支的工作目录
	mutatingWorktree     string
	mutatingWorktreeCwds []string
	worktreeRecoveries   map[string]worktreeRecovery

	reopenChat      *chat
	reopenOpen      bool
	openingSessions map[string]int // 工作目录对应尚未完成的核心会话打开请求

	fileCreate *fileCreateForm
	fileWrites map[string]int // 文件或目录尚在写入，标签或表单关闭后仍需保留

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
	// 更新窗口用原生界面画，Linux 与 Windows 不需要网页视图；开发版与包管理器装的不检查。
	mygo.Use(native.Plugin)
	// 从 Dock 启动时没有 shell 配置里的环境变量，后台向登录 shell 要一份给子进程用。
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
		// 窗口隐藏后会话与定时任务仍在运行，App Nap 会拖慢它们；持有到进程结束。
		mygo.Power.KeepRunning("运行会话与定时任务")
		a.syncTray()
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Hidden:    mygo.App.WasOpenedAtLogin(), // 登录时启动不弹窗口
			Title:     "Atlas",
			Width:     1100,
			Height:    760,
			MinWidth:  800,
			MinHeight: 420,
			StateKey:  "main",
			// 隐藏标题栏并固定红绿灯位置：不带工具栏，标题栏区域低而紧凑，
			// c.TitleBar().Height 即红绿灯所在的带，开关按钮据此与它们居中对齐。
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 16, Y: 16},
			Content:              ui.View(a.view),
		})
		a.mermaid.update = a.win.Update
		a.win.OnClose(a.closeWindow)
		syncUpdate := func() {
			a.hasUpdate = updater.AvailableVersion() != ""
			a.win.Invalidate()
		}
		a.win.OnClosed(updater.OnChange(syncUpdate))
		syncUpdate()
		a.refresh()
		a.start(a.current)
		a.watchTasks()
	})
	return mygo.App.Run()
}

// newApp 创建应用状态，打开一个空白的新会话。
func newApp() *App {
	a := &App{chats: map[string]*chat{}, sidebarWidth: sidebarDefault, shown: 1,
		more: map[string]bool{}, sideWidth: sideDefault}
	// 按词显示以空格为界，中文没有空格，一段会整个冒出来；按字符才是匀速的。
	a.md.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter}
	// 模型常把公式写在单个美元符之间；默认的扩展只认 $$ 与 \( \)。
	a.md.Extensions = parser.Default | parser.ExtDollarMath
	a.mdNote.Extensions = a.md.Extensions
	a.md.Theme = &markdown.Theme{
		FontSize:     bodySize,
		CodeFont:     monoFamily,
		CodeSize:     float32(codeSize) / bodySize,
		LineHeight:   1.6,
		BlockSpacing: 0.7,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.55, Weight: 600, Rule: true},
			{Size: 1.35, Weight: 600, Rule: true},
			{Size: 1.15, Weight: 600},
			{Size: 1.0, Weight: 600},
			{Size: 0.95, Weight: 600},
			{Size: 0.9, Weight: 600},
		},
	}
	// 面板里的 Markdown 正文与面板里的其他字一样大，行距与间距更紧凑。各处的代码都是
	// codeSize，所以 CodeSize 按各自的正文字号折算。
	note := markdown.Theme{
		FontSize:     textSize,
		CodeFont:     monoFamily,
		CodeSize:     float32(codeSize) / textSize,
		LineHeight:   1.5,
		BlockSpacing: 0.5,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.25, Weight: 600}, {Size: 1.15, Weight: 600}, {Size: 1.05, Weight: 600},
			{Size: 1, Weight: 600}, {Size: 1, Weight: 600}, {Size: 1, Weight: 600},
		},
	}
	a.mdNote.Theme = &note
	// 文件预览是整篇文档，标题用对话的；H5、H6 与 H4 同大，免得小于 smallSize。
	file := note
	file.Headings = a.md.Theme.Headings
	file.Headings[4], file.Headings[5] = file.Headings[3], file.Headings[3]
	a.mdFile.Theme = &file
	a.mdFile.EnableFrontmatter()
	a.initMarkdownMath()
	a.prefs = loadAppPrefs()
	useScheme(a.prefs.Palette)
	a.applyFonts()
	a.loadTasks()
	a.loadWorktreeRecovery()
	a.cwd, _ = os.UserHomeDir()
	a.newCwd = a.cwd
	a.newChat()
	return a
}

// Receive 接收核心推来的更新，交给主线程应用到对应的会话。
func (a *App) Receive(n protocol.Notification) {
	a.win.Update(func() {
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
		if !u.Running {
			// 普通会话出错时侧栏已经有红点。任务会话出错也标为未读。
			ch.unread = ch != a.current && (ch.err == "" || ch.job != nil)
			if ch.job != nil {
				a.refreshHistory()
			} else {
				a.refresh()
			}
			// Agent 可能用 git 提交或暂存过，文件监视看不到 .git 里的变化。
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
	if a.worktreeBlocked(cwd) || !a.leave() {
		return false
	}
	a.newCwd = cwd
	a.worktrees = nil
	a.cwdGoneOpen, a.reopenOpen = false, false
	a.showTasks, a.fromTasks = false, false
	a.keys++
	a.current = &chat{key: "chat-" + strconv.Itoa(a.keys), cwd: cwd}
	a.start(a.current)
	return true
}

// toggleSidebar 显示或隐藏侧栏。
func (a *App) toggleSidebar() {
	a.sidebarHidden = !a.sidebarHidden
	if a.sidebarHidden && a.endGroupDrag() {
		a.saveSessionGroups()
	}
}
