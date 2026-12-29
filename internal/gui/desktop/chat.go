package desktop

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/gui/kit"
	"github.com/gvenusleo/atlas/internal/protocol"
)

type (
	item       = kit.Item
	chatBlock  = kit.ChatBlock
	replyGroup = kit.ReplyGroup
)

// chat 是一个会话的界面状态；每个会话各有一份，可以同时运行。
//
// 会话的视图（对话、配置项、命令、占用、标题、是否在运行）只由核心的响应与更新写入，
// 界面从不自己决定或推算；其余是界面自己的状态。
type chat struct {
	key string // 本地稳定标识，会话建好前后保持不变
	id  string // 会话 ID；空表示新会话还没建好
	cwd string // 会话的工作目录，建会话时定下

	// 归属 Agent 与后端能力。
	agentID         string
	agentName       string
	agentStatus     protocol.AgentStatus
	agentError      string
	agentStderr     string
	agentStderrOpen bool
	agentStatusOpen *ui.Signal[bool]
	auth            *protocol.AuthChallenge
	authErr         string
	authenticating  bool
	reconnecting    bool
	caps            protocol.SessionCapabilities
	plans           []protocol.PlanState
	planOpen        *ui.Signal[bool]
	planMermaid     mermaidLayouts
	starting        bool // 正在启动或连接外部 Agent 会话
	lastPrompt      []protocol.ContentBlock
	lastPromptMsg   string

	// 会话的视图。
	used         uint64    // 最近一次被查看的序号，用于后台空闲会话回收
	idleSince    time.Time // 切离当前会话且进入空闲态的时间起点，零值表示当前活跃或运行中
	ready        bool      // 核心已经打开了这个会话
	saved        bool      // 已从历史打开，或收到首条用户消息入库后的会话信息
	title        string
	titleSig     *ui.Signal[string]
	options      []protocol.ConfigOption
	commands     []protocol.Command
	diagnostics  []string
	usage        protocol.Usage
	run          protocol.RunStateUpdate
	runSig       *ui.Signal[protocol.RunStateUpdate]
	taskRunSince time.Time
	taskRunSig   *ui.Signal[protocol.RunStateUpdate]
	runPromptSeq int64 // 本轮首条已保存的用户消息，用于重试
	loadingRetry bool
	queue        protocol.PromptQueue
	stream       *kit.Stream
	side         *kit.SideChat
	subagents    protocol.SubagentState
	subagentsSig *ui.Signal[protocol.SubagentState]
	subagentView *kit.SubagentObserver
	retry        string // 正在重试时的提示，下一个增量或这一轮结束时清掉
	next         int    // 本地附件与待发草稿的自增键

	// 界面自己的状态。
	stateRev        *ui.Signal[int]
	needsReopen     bool // 核心已使会话失效，错误只在恢复对话框中显示
	diagnosticsOpen *ui.Signal[bool]
	usageOpen       *ui.Signal[bool]
	lastRunText     string // 结束瞬间定格的运行时长，供运行态淡出期间保持文案不跳变

	refreshingOptions int // 正在刷新的模型清单版本，零表示空闲

	cwdGone        bool  // 工作目录已不存在：由打开或发送的错误判断写入，只用来决定是否提示
	starts         int   // 让核心打开它的次数，用来认出过时的响应，见 App.start
	historyEnd     int64 // 打开时历史已经覆盖到的记录序号
	listUserSeq    int64 // 已请求刷新侧栏的最后一条用户消息
	epoch          uint64
	pendingUpdates []protocol.Notification
	loading        bool // 正在加载最近一页历史
	paging         bool // 正在加载更早的记录
	// seekSeq 是大纲要跳到的提问的记录序号：它还没加载时，一路加载到它为止，到了就滚过去；
	// 0 表示没有。
	seekSeq     int64
	listEl      *ui.ListElement[*chatBlock, int]
	listScroll  *ui.ScrollState
	sideListEl  *ui.ListElement[*chatBlock, int]
	sideScroll  *ui.ScrollState
	sideCardEl  ui.Element
	sideInputEl *ui.TextAreaElement
	mainBox     ui.Element // 当前会话主区容器，用于读取精确可用宽度
	sideFocus   ui.Element // 当前会话右侧检查器焦点容器
	outline     outline    // 会话大纲
	mdImages    markdownImages

	lastWheelUp          time.Time
	ignoreScrollMomentum bool // 点击「回到最新」后，忽略上一段滚动的惯性
	promptDraft
	picking      int // 正在打开系统文件选择框，尚未选中图片，不渲染占位方块
	inputSig     *ui.Signal[string]
	composerEl   *ui.TextAreaElement
	submissions  []promptSubmission
	failedDrafts []failedPrompt
	queueEditing *promptQueueEdit
	resuming     bool
	choosing     bool // 正在保存模型或思考深度
	err          string
	unread       bool     // 在别的会话时运行结束，用户还没回来看过
	job          *taskRun // 定时任务触发的会话：用户消息与标题由 gui 代为处理；其余会话为空

	menu    menuState    // 输入框上方补全列表的状态
	index   pathIndex    // 工作目录下的路径，@ 补全与文件面板的筛选共用
	files   *filePanel   // 文件面板，第一次打开时才建
	changes *changePanel // 更改面板，第一次打开时才建
	repo    repoCheck    // 工作目录是不是 git 工作树
	subs    repoCheck    // 工作目录不在 git 工作树里时，其下有没有子仓库
	branch  branchState  // 工作目录所在仓库的当前分支

	// 会话的终端面板：各个标签、当前标签，以及创建失败的原因。
	terms         []*shell
	termTab       int
	termTabsSig   *ui.Signal[[]*shell]
	termActiveSig *ui.Signal[int]
	termErrSig    *ui.Signal[string]

	inspectorOpen        bool // 右侧检查器是否打开
	inspectorOpenSig     *ui.Signal[bool]
	inspectorTab         sidePanel // 右侧检查器当前页签
	inspectorTabSig      *ui.Signal[sidePanel]
	inspectorExpandedSig *ui.Signal[bool]
	unwatch              context.CancelFunc // 停止监视工作目录；没在监视时为空
	unwatchHead          context.CancelFunc // 停止监视 Git 目录；未监视时为空，见 App.watchHead
}

func newChat(key, id, cwd, agentID, agentName string) *chat {
	st := kit.NewStream()
	st.External = agentID != ""
	return &chat{
		key:                  key,
		id:                   id,
		cwd:                  cwd,
		agentID:              agentID,
		agentName:            agentName,
		stream:               st,
		side:                 kit.NewSideChat(),
		subagentsSig:         ui.NewSignalFunc(protocol.SubagentState{}, kit.SubagentStateEqual),
		inspectorTab:         changesPanel,
		stateRev:             ui.NewSignal(0),
		titleSig:             ui.NewSignal(""),
		runSig:               ui.NewSignal(protocol.RunStateUpdate{}),
		taskRunSig:           ui.NewSignal(protocol.RunStateUpdate{}),
		inputSig:             ui.NewSignal(""),
		inspectorOpenSig:     ui.NewSignal(false),
		inspectorTabSig:      ui.NewSignal(changesPanel),
		inspectorExpandedSig: ui.NewSignal(false),
		agentStatusOpen:      ui.NewSignal(false),
		diagnosticsOpen:      ui.NewSignal(false),
		usageOpen:            ui.NewSignal(false),
		planOpen:             ui.NewSignal(false),
		termTabsSig:          ui.NewSignalFunc([]*shell(nil), nil),
		termActiveSig:        ui.NewSignal(0),
		termErrSig:           ui.NewSignal(""),
		outline:              newOutline(),
		menu:                 newMenuState(),
	}
}

func (ch *chat) bump() { bump(ch.stateRev) }

func (ch *chat) setTitle(title string) { ch.title = title; setSig(ch.titleSig, title) }
func (ch *chat) setRun(u protocol.RunStateUpdate) {
	ch.run = u
	setSig(ch.runSig, u)
	ch.syncTaskRun()
}
func (ch *chat) syncTaskRun() {
	next, since := kit.ComputeTaskRun(ch.taskRunSince, ch.run, ch.subagents)
	ch.taskRunSince = since
	setSig(ch.taskRunSig, next)
}
func (ch *chat) setInput(text string) { ch.input = text; setSig(ch.inputSig, text) }

func (ch *chat) inputText() string {
	if ch.inputSig != nil {
		return ch.inputSig.Peek()
	}
	return ch.input
}

func (ch *chat) setInspectorOpen(v bool) { ch.inspectorOpen = v; setSig(ch.inspectorOpenSig, v) }
func (ch *chat) setInspectorTab(tab sidePanel) {
	ch.inspectorTab = tab
	setSig(ch.inspectorTabSig, tab)
}

func (ch *chat) focusComposerNow() {
	if ch.composerEl != nil && !ch.loading {
		ch.composerEl.Focus()
	}
}

func (ch *chat) focusSideInput() {
	if ch.sideInputEl != nil {
		ch.sideInputEl.Focus()
	}
}

func (ch *chat) focusComposerEnd() {
	if ch.composerEl != nil && !ch.loading {
		end := utf8.RuneCountInString(ch.inputText())
		ch.composerEl.SetTextSelection(end, end).Focus()
	}
}

// unsavedDraft 报告会话是否尚未写库且没有主对话历史（离开时应释放，避免成为侧栏不可达的孤立会话）。
func (ch *chat) unsavedDraft() bool {
	return ch.job == nil && !ch.saved && !ch.loading && !ch.run.Running &&
		len(ch.submissions) == 0 && ch.stream.Oldest == 0 && len(ch.stream.Items) == 0
}

// fresh 报告会话是不是还没发过消息或旁白的新会话：它还没写进库，换工作目录就是换一个新会话。
func (ch *chat) fresh() bool {
	return ch.unsavedDraft() && !ch.side.HasContent()
}

// isLazyExternal 报告该会话是否处于外部 Agent 懒启动等待态（首次发消息时再建会话）。
func (ch *chat) isLazyExternal() bool {
	return ch.id == "" && ch.agentID != "" && ch.job == nil && !ch.starting && ch.fresh()
}

// canConnect 报告外部 Agent 懒启动新会话当前是否适合在底栏提供手动连接入口。
func (ch *chat) canConnect() bool {
	return ch.isLazyExternal() && !ch.reconnecting && ch.auth == nil &&
		ch.agentStatus != protocol.AgentDisconnected && ch.agentStatus != protocol.AgentError
}

// canSend 报告输入是否就绪。内置新会话先等配置项就绪，懒启动外部会话可直接发首条消息。
func (ch *chat) canSend() bool {
	return (ch.id != "" || ch.isLazyExternal()) && !ch.loading && !ch.starting &&
		ch.queueEditing == nil && !ch.imageBusy() &&
		(ch.job == nil || ch.saved || ch.run.Running) &&
		(!ch.choosing || !ch.fresh()) &&
		(ch.run.Running || len(ch.submissions) == 0 && !ch.resuming)
}

// attach 记下后端打开会话时给的配置项与状态。
func (ch *chat) attach(options []protocol.ConfigOption, state protocol.SessionState) {
	newEpoch := state.Epoch != 0 && ch.epoch != 0 && state.Epoch != ch.epoch
	if newEpoch {
		// 后端跨代重建后版本号从零重新计数，先退回旧代待发队列再重置版本基线。
		ch.recoverQueue()
		ch.setRun(protocol.RunStateUpdate{})
		ch.setSubagents(protocol.SubagentState{})
		ch.queue = protocol.PromptQueue{}
		ch.runPromptSeq, ch.lastPrompt, ch.lastPromptMsg = 0, nil, ""
	}
	ch.options, ch.commands, ch.diagnostics = options, state.Commands, state.Diagnostics
	ch.epoch = state.Epoch
	ch.agentID = state.AgentID
	ch.stream.External = ch.agentID != ""
	if state.AgentName != "" {
		ch.agentName = state.AgentName
	}
	ch.agentStatus = state.AgentStatus
	ch.agentError = state.AgentError
	ch.agentStderr = state.AgentStderr
	ch.auth = state.Auth
	ch.caps = state.Capabilities
	ch.plans = slices.Clone(state.Plans)
	ch.side.Attach(state.SideChat)
	if newEpoch {
		ch.setSubagents(state.Subagents)
	} else {
		ch.applySubagentsSnapshot(state.Subagents)
	}
	ch.usage = state.Usage
	joinedMidRun := state.Run.Running && state.Run.RunID != ch.run.RunID
	ch.apply(state.Run)
	if joinedMidRun && ch.run.RunID == state.Run.RunID {
		// 订阅之前可能已经发送了本轮首条消息，后续插入消息不能代替它。
		ch.runPromptSeq = -1
	}
	if newEpoch {
		ch.queue = state.Queue
	} else {
		ch.apply(protocol.PromptQueueUpdate{PromptQueue: state.Queue})
	}
	ch.cwd = state.Cwd
	ch.setTitle(state.Title)
	ch.cwdGone, ch.needsReopen, ch.ready = false, ch.run.Invalidated, !ch.run.Invalidated
	ch.bump()
}

func (ch *chat) isCompacting() bool { return ch.stream.IsCompacting() }

// load 用一页历史重建对话；oldest 是这一页最早一条的记录序号。
func (ch *chat) load(updates []protocol.Update, oldest int64) {
	ch.outline.reset(ch.outline.gen + 1)
	ch.stream.External = ch.agentID != ""
	ch.stream.Load(updates, oldest)
	ch.bump()
}

// prepend 把更早的一页历史排到已有显示项之前。
func (ch *chat) prepend(updates []protocol.Update, oldest int64) {
	ch.stream.External = ch.agentID != ""
	ch.stream.Prepend(updates, oldest)
	ch.bump()
}

// apply 应用核心推来的一个更新。打开会话时的历史与运行中的实时更新走的都是这里。
func (ch *chat) apply(u protocol.Update) {
	ch.stream.External = ch.agentID != ""
	if u, ok := u.(protocol.UserMessageChunk); ok && ch.agentID != "" && ch.run.Running && u.Skill == "" {
		if ch.lastPromptMsg == "" {
			ch.lastPromptMsg = u.MessageID
		}
		if ch.lastPromptMsg == u.MessageID {
			ch.lastPrompt = append(ch.lastPrompt, u.Content)
		}
	}
	if res := ch.stream.Apply(u); res.Handled {
		retryChanged := false
		if res.RetryCleared && ch.retry != "" {
			ch.retry = ""
			retryChanged = true
		}
		if res.RetryMessage != "" {
			ch.retry = res.RetryMessage
			retryChanged = true
		}
		switch u.(type) {
		case protocol.AgentMessageChunk, protocol.AgentThoughtChunk,
			protocol.ToolCall, protocol.ToolCallUpdate:
			if res.StructureChanged || retryChanged {
				ch.bump()
			}
		default:
			ch.bump()
		}
		return
	}
	switch u := u.(type) {
	case protocol.SideChatUpdate:
		ch.side.Apply(u)
		return
	case protocol.SubagentUpdate:
		ch.applySubagentUpdate(u)
		return
	case protocol.PlanUpdate:
		ch.applyPlan(u)
	case protocol.AvailableCommandsUpdate:
		ch.commands = slices.Clone(u.Commands)
	case protocol.AgentStateUpdate:
		if u.AgentID == ch.agentID {
			ch.agentStatus = u.Status
			ch.agentError = u.Error
			ch.agentStderr = u.Stderr
			ch.auth = u.Auth
		}
	case protocol.UsageUpdate:
		ch.usage = u.Usage
	case protocol.SessionInfoUpdate:
		ch.setTitle(u.Title)
		ch.saved = true
	case protocol.ConfigOptionUpdate:
		ch.options = u.ConfigOptions
	case protocol.PromptQueueUpdate:
		if u.Version > ch.queue.Version {
			ch.queue = u.PromptQueue
		}
	case protocol.RunStateUpdate:
		if !ch.acceptsRunState(u) {
			return
		}
		if u.Running && u.RunID != ch.run.RunID {
			ch.runPromptSeq = 0
			ch.lastPrompt = nil
			ch.lastPromptMsg = ""
		}
		ch.setRun(u)
		if !u.Running || u.PreviousRunID != 0 {
			ch.retry = ""
			ch.stream.Settle("已中断")
			if u.Error != "" {
				ch.err = u.Error
			}
		}
	}
	ch.bump()
}

func (ch *chat) acceptsRunState(u protocol.RunStateUpdate) bool {
	return kit.AcceptsRunState(ch.run, u)
}

func (ch *chat) applyPlan(u protocol.PlanUpdate) {
	ch.plans = kit.ApplyPlan(ch.plans, u)
	if len(ch.plans) == 0 {
		setSig(ch.planOpen, false)
	}
}

// option 返回会话的一个配置项。
func (ch *chat) option(id string) (protocol.ConfigOption, bool) {
	i := slices.IndexFunc(ch.options, func(o protocol.ConfigOption) bool { return o.ID == id })
	if i < 0 {
		return protocol.ConfigOption{}, false
	}
	return ch.options[i], true
}

// acceptsImages 报告当前会话是否接受图片输入。
func (ch *chat) acceptsImages() bool {
	return kit.AcceptsImages(ch.agentID, ch.caps, ch.options)
}
