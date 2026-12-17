package desktop

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// itemKind 区分对话中一块内容的呈现方式。
type itemKind int

const (
	itemUser itemKind = iota
	itemAssistant
	itemThinking
	itemTool
	itemNotice
	itemCompaction // 上下文压缩：text 是摘要，没完成时是进行中的占位
	itemSkill      // 显式调用的技能：skill 是技能名，text 是附给模型的技能块内容
)

// item 是对话中的一块可显示内容，只在主线程读写。
type item struct {
	id             int
	kind           itemKind
	msg            string             // 所属消息的 ID；重试时这条消息的内容一起丢掉
	text           string             // 用户、助手、思考的文本，或系统通知
	done           bool               // 文本已定稿
	streamRendered bool               // 至少在列表中渲染过一次，再次滑入视口时不再重播逐字显现
	skill          string             // 技能的名称
	anchorSig      *ui.Signal[string] // 正文的 Markdown 里点过、还没滚过去的 #标题 链接

	textSig  *ui.Signal[string]
	doneSig  *ui.Signal[bool]
	openSig  *ui.Signal[bool]
	shownSig *ui.Signal[bool]
	rev      *ui.Signal[int]

	mermaid mermaidLayouts

	at        time.Time // 用户与助手消息的时间，未知时为零
	startedAt time.Time // 思考开始时刻
	endedAt   time.Time // 思考或回复结束时刻
	seq       int64     // 用户消息的记录序号

	callID     string // 工具卡片：调用 ID、名称、参数与结果
	external   bool   // 外部 ACP 工具，走通用渲染而不套用内置 4 工具私有参数结构
	call       *callView
	tool       string
	titleText  string
	toolKind   protocol.ToolKind
	args       string
	argsStream *strings.Builder
	result     string
	details    jsontext.Value // 工具随结果附带的结构化数据
	locations  []protocol.ToolLocation
	toolDiffs  []protocol.ToolCallDiff
	pictures   []*picture // 工具结果或用户消息里的图片
	failed     bool
}

func (it *item) setText(s string) {
	it.text = s
	setSig(it.textSig, s)
}

func (it *item) setDone(v bool) {
	it.done = v
	setSig(it.doneSig, v)
	bump(it.rev)
}

func (it *item) bump() { bump(it.rev) }

// block 是对话中连续展示的一组显示项：一条用户消息，一次 run 的全部输出，或一个系统事件。
type block struct{ items []*item }

// isReply 报告这一组是否是助手输出（而非用户消息或独立系统事件）。
func (b block) isReply() bool {
	k := b.items[0].kind
	return k != itemUser && !isSystem(k)
}

type blockKind uint8

const (
	blockUser blockKind = iota
	blockSystem
	blockReplyPart
	blockReplyActions
)

// replyGroup 是同一次回复各虚拟列表行共享的句柄：汇总本轮所有项供底栏复制与展示时间，
// 并在鼠标悬停或键盘焦点落于本轮任意一行时联动淡入底栏操作。
type replyGroup struct {
	id        int
	itemsSig  *ui.Signal[[]*item]
	hovered   map[int]bool
	focused   map[int]bool
	activeSig *ui.Signal[bool]
}

func (g *replyGroup) syncActive() {
	g.activeSig.Set(len(g.hovered) > 0 || len(g.focused) > 0)
}

func (g *replyGroup) setHover(rowID int, in bool) {
	if in {
		g.hovered[rowID] = true
	} else {
		delete(g.hovered, rowID)
	}
	g.syncActive()
}

func (g *replyGroup) setFocus(rowID int, in bool) {
	if in {
		g.focused[rowID] = true
	} else {
		delete(g.focused, rowID)
	}
	g.syncActive()
}

func (g *replyGroup) dropRow(rowID int) bool {
	had := g.hovered[rowID] || g.focused[rowID]
	delete(g.hovered, rowID)
	delete(g.focused, rowID)
	return had
}

// chatBlock 是消息列表的稳定行对象：首项 ID 不变时沿用同一指针，仅通过 itemsSig 更新内部项，
// 避免在流式追加工具调用或回复段落时重建整行视图。
// 一次助手回复按段拆为多行并附带独立底栏行（ID 取负值），让 ui.List 只挂载可见段落。
type chatBlock struct {
	id       int // 0 为运行态尾项，正数为首项 it.id，负数为 -reply.id（回复底栏行）
	kind     blockKind
	itemsSig *ui.Signal[[]*item]
	reply    *replyGroup // 仅 blockReplyPart 与 blockReplyActions 非空
}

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
	planAnchorSig   *ui.Signal[string]
	planMermaid     mermaidLayouts
	starting        bool // 正在启动或连接外部 Agent 会话
	lastPrompt      []protocol.ContentBlock
	lastPromptMsg   string

	// 会话的视图。
	used         uint64 // 最近一次被查看的序号，用于后台空闲会话回收
	ready        bool   // 核心已经打开了这个会话
	saved        bool   // 已从历史打开，或收到首条用户消息入库后的会话信息
	title        string
	titleSig     *ui.Signal[string]
	options      []protocol.ConfigOption
	commands     []protocol.Command
	diagnostics  []string
	usage        protocol.Usage
	run          protocol.RunStateUpdate
	runSig       *ui.Signal[protocol.RunStateUpdate]
	runPromptSeq int64 // 本轮首条已保存的用户消息，用于重试
	loadingRetry bool
	queue        protocol.PromptQueue
	items        []*item
	blockMap     map[int]*chatBlock
	replyMap     map[int]*replyGroup
	blocksSig    *ui.Signal[[]*chatBlock]
	streaming    *item // 正在流出的文字或思考
	streamText   strings.Builder
	loadingBatch bool             // 正在批量回放历史，文本在切块或结束时一次性定稿
	loadTools    map[string]*item // 批量回放期间按 callID 索引工具卡片
	retry        string           // 正在重试时的提示，下一个增量或这一轮结束时清掉
	next         int

	// 界面自己的状态。
	stateRev        *ui.Signal[int]
	needsReopen     bool // 核心已使会话失效，错误只在恢复对话框中显示
	diagnosticsOpen *ui.Signal[bool]
	usageOpen       *ui.Signal[bool]
	lastRunText     string // 结束瞬间定格的运行时长，供运行态淡出期间保持文案不跳变

	refreshingOptions int // 正在刷新的模型清单版本，零表示空闲

	cwdGone        bool  // 工作目录已不存在：由打开或发送的错误判断写入，只用来决定是否提示
	starts         int   // 让核心打开它的次数，用来认出过时的响应，见 App.start
	oldest         int64 // 已加载的最早一条记录的 Seq；大于 1 表示前面还有更早的记录
	historyEnd     int64 // 打开时历史已经覆盖到的记录序号
	listUserSeq    int64 // 已请求刷新侧栏的最后一条用户消息
	epoch          uint64
	pendingUpdates []protocol.Notification
	loading        bool // 正在加载最近一页历史
	paging         bool // 正在加载更早的记录
	// seekSeq 是大纲要跳到的提问的记录序号：它还没加载时，一路加载到它为止，到了就滚过去；
	// 0 表示没有。
	seekSeq    int64
	listEl     *ui.ListElement[*chatBlock, int]
	listScroll *ui.ScrollState
	mainBox    ui.Element // 当前会话主区容器，用于读取精确可用宽度
	sideFocus  ui.Element // 当前会话右侧检查器焦点容器
	outline    outline    // 会话大纲
	mdImages   markdownImages

	lastWheelUp          time.Time
	ignoreScrollMomentum bool // 点击「回到最新」后，忽略上一段滚动的惯性
	promptDraft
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
	return &chat{
		key:                  key,
		id:                   id,
		cwd:                  cwd,
		agentID:              agentID,
		agentName:            agentName,
		inspectorTab:         changesPanel,
		stateRev:             ui.NewSignal(0),
		titleSig:             ui.NewSignal(""),
		runSig:               ui.NewSignal(protocol.RunStateUpdate{}),
		blocksSig:            ui.NewSignalFunc([]*chatBlock(nil), nil),
		blockMap:             make(map[int]*chatBlock),
		replyMap:             make(map[int]*replyGroup),
		inputSig:             ui.NewSignal(""),
		inspectorOpenSig:     ui.NewSignal(false),
		inspectorTabSig:      ui.NewSignal(changesPanel),
		inspectorExpandedSig: ui.NewSignal(false),
		agentStatusOpen:      ui.NewSignal(false),
		diagnosticsOpen:      ui.NewSignal(false),
		usageOpen:            ui.NewSignal(false),
		planOpen:             ui.NewSignal(false),
		planAnchorSig:        ui.NewSignal(""),
		termTabsSig:          ui.NewSignalFunc([]*shell(nil), nil),
		termActiveSig:        ui.NewSignal(0),
		termErrSig:           ui.NewSignal(""),
		outline:              newOutline(),
		menu:                 newMenuState(),
	}
}

func (ch *chat) bump() { bump(ch.stateRev) }

func (ch *chat) setTitle(title string)            { ch.title = title; setSig(ch.titleSig, title) }
func (ch *chat) setRun(u protocol.RunStateUpdate) { ch.run = u; setSig(ch.runSig, u) }
func (ch *chat) setInput(text string)             { ch.input = text; setSig(ch.inputSig, text) }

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

// syncBlocks 在显示项结构变化时同步消息列表行模型；流式文字增量不触发此函数。
func (ch *chat) syncBlocks() {
	if ch.blocksSig == nil {
		return
	}
	raw := ch.blocks()
	if ch.blockMap == nil {
		ch.blockMap = make(map[int]*chatBlock, len(raw))
	}
	if ch.replyMap == nil {
		ch.replyMap = make(map[int]*replyGroup)
	}
	seenBlocks := make(map[int]bool, len(raw))
	seenReplies := make(map[int]bool)
	out := make([]*chatBlock, 0, len(raw))
	for _, b := range raw {
		if !b.isReply() {
			kind := blockSystem
			if b.items[0].kind == itemUser {
				kind = blockUser
			}
			out = append(out, ch.syncRow(seenBlocks, b.items[0].id, kind, b.items, nil))
			continue
		}
		rg := ch.syncReplyGroup(seenReplies, b.items)
		for _, p := range parts(b.items) {
			out = append(out, ch.syncRow(seenBlocks, p[0].id, blockReplyPart, p, rg))
		}
		out = append(out, ch.syncRow(seenBlocks, -rg.id, blockReplyActions, nil, rg))
	}
	maps.DeleteFunc(ch.blockMap, func(id int, _ *chatBlock) bool { return !seenBlocks[id] })
	maps.DeleteFunc(ch.replyMap, func(id int, _ *replyGroup) bool { return !seenReplies[id] })
	if !slices.Equal(ch.blocksSig.Peek(), out) {
		ch.blocksSig.Set(out)
	}
}

func (ch *chat) syncRow(
	seen map[int]bool, id int, kind blockKind, items []*item, reply *replyGroup,
) *chatBlock {
	seen[id] = true
	cb := ch.blockMap[id]
	if cb == nil || cb.kind != kind || cb.reply != reply {
		var sig *ui.Signal[[]*item]
		if items != nil {
			sig = ui.NewSignalFunc(items, nil)
		}
		cb = &chatBlock{id: id, kind: kind, itemsSig: sig, reply: reply}
		ch.blockMap[id] = cb
	} else if items != nil && !slices.Equal(cb.itemsSig.Peek(), items) {
		cb.itemsSig.Set(items)
	}
	return cb
}

func (ch *chat) syncReplyGroup(seen map[int]bool, items []*item) *replyGroup {
	id := items[0].id
	seen[id] = true
	rg := ch.replyMap[id]
	if rg == nil {
		rg = &replyGroup{
			id:        id,
			itemsSig:  ui.NewSignalFunc(items, nil),
			hovered:   make(map[int]bool),
			focused:   make(map[int]bool),
			activeSig: ui.NewSignal(false),
		}
		ch.replyMap[id] = rg
	} else if !slices.Equal(rg.itemsSig.Peek(), items) {
		rg.itemsSig.Set(items)
	}
	return rg
}

// fresh 报告会话是不是还没发过消息的新会话：它还没写进库，换工作目录就是换一个新会话。
func (ch *chat) fresh() bool {
	return ch.job == nil && !ch.saved && !ch.loading && !ch.run.Running &&
		len(ch.submissions) == 0 && ch.oldest == 0 && len(ch.items) == 0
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
		ch.queueEditing == nil && ch.preparing == 0 &&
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
		ch.queue = protocol.PromptQueue{}
		ch.runPromptSeq, ch.lastPrompt, ch.lastPromptMsg = 0, nil, ""
	}
	ch.options, ch.commands, ch.diagnostics = options, state.Commands, state.Diagnostics
	ch.epoch = state.Epoch
	ch.agentID = state.AgentID
	if state.AgentName != "" {
		ch.agentName = state.AgentName
	}
	ch.agentStatus = state.AgentStatus
	ch.agentError = state.AgentError
	ch.agentStderr = state.AgentStderr
	ch.auth = state.Auth
	ch.caps = state.Capabilities
	ch.plans = slices.Clone(state.Plans)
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

// add 追加一个已定稿的显示项。
func (ch *chat) add(kind itemKind, text string) *item {
	ch.next++
	it := &item{
		id: ch.next, kind: kind, text: text, done: true,
		textSig: ui.NewSignal(text), doneSig: ui.NewSignal(true),
		openSig: ui.NewSignal(false), shownSig: ui.NewSignal(false),
		anchorSig: ui.NewSignal(""), rev: ui.NewSignal(0),
	}
	ch.items = append(ch.items, it)
	return it
}

// tool 返回指定调用对应的工具卡片，没有时创建。
func (ch *chat) tool(callID string) (*item, bool) {
	if ch.loadTools != nil {
		if it := ch.loadTools[callID]; it != nil {
			return it, false
		}
	} else {
		for _, it := range slices.Backward(ch.items) {
			if it.kind == itemTool && it.callID == callID {
				return it, false
			}
		}
	}
	ch.endStream()
	it := ch.add(itemTool, "")
	it.callID, it.external, it.startedAt = callID, ch.agentID != "", time.Now()
	it.setDone(false)
	if ch.loadTools != nil {
		ch.loadTools[callID] = it
	}
	return it, true
}

// stream 返回 msg 正在流出的同类内容块，没有时开始一个新块。
func (ch *chat) stream(kind itemKind, msg string) (*item, bool) {
	if it := ch.streaming; it != nil && it.kind == kind && it.msg == msg {
		return it, false
	}
	ch.endStream()
	it := ch.add(kind, "")
	it.msg = msg
	it.setDone(false)
	if kind == itemThinking {
		it.startedAt = time.Now()
	}
	ch.streaming = it
	return it, true
}

// endStream 结束正在流出的内容块：下一块、工具调用或别的消息开始时，它就已经写完。
func (ch *chat) endStream() {
	if ch.streaming != nil {
		if ch.loadingBatch {
			ch.streaming.setText(ch.streamText.String())
		}
		if ch.streaming.kind == itemThinking && !ch.streaming.startedAt.IsZero() {
			ch.streaming.endedAt = time.Now()
		}
		ch.streaming.setDone(true)
		ch.streaming = nil
		ch.streamText.Reset()
	}
}

// settle 在一轮结束时收尾：流出的内容块都已写完；还没有结果的工具调用不会再有结果，
// 标成失败，免得一直停在进行中。
func (ch *chat) settle(reason string) {
	ch.endStream()
	for _, it := range ch.items {
		if it.kind == itemTool && !it.done {
			it.finishCall([]protocol.ToolCallContent{{Content: protocol.Text(reason)}}, nil, true)
		}
	}
}

// isCompacting 报告当前末尾是否正在显示进行中的上下文压缩占位。
func (ch *chat) isCompacting() bool {
	if n := len(ch.items); n > 0 {
		it := ch.items[n-1]
		return it.kind == itemCompaction && !it.done
	}
	return false
}

// isStep 报告显示项是否是过程中的一步：思考或工具调用。
func isStep(k itemKind) bool { return k == itemThinking || k == itemTool }

// isSystem 报告显示项是否是系统事件：上下文压缩或通知。
func isSystem(k itemKind) bool { return k == itemCompaction || k == itemNotice }

// blocks 把显示项分组：用户消息及其调用的技能自成一组，其后到下一条用户消息之前，
// 是一次 run 的全部输出；一次 run 开头与末尾的系统事件不属于它的输出，也各自成组。
func (ch *chat) blocks() []block {
	var runs [][]*item
	for _, it := range ch.items {
		n := len(runs)
		if n > 0 && it.kind == itemSkill && runs[n-1][0].kind == itemUser &&
			(it.msg == "" || runs[n-1][0].msg == it.msg) {
			runs[n-1] = append(runs[n-1], it)
			continue
		}
		if n > 0 && it.kind != itemUser && runs[n-1][0].kind != itemUser {
			runs[n-1] = append(runs[n-1], it)
			continue
		}
		runs = append(runs, []*item{it})
	}
	var out []block
	for _, run := range runs {
		for _, items := range peel(run) {
			out = append(out, block{items: items})
		}
	}
	return out
}

// peel 把一次 run 的输出拆开：开头与末尾的系统事件各自成组，夹在输出中间的留在里面。
func peel(items []*item) [][]*item {
	var out [][]*item
	for len(items) > 0 && isSystem(items[0].kind) {
		out, items = append(out, items[:1]), items[1:]
	}
	end := len(items)
	for end > 0 && isSystem(items[end-1].kind) {
		end--
	}
	if end > 0 {
		out = append(out, items[:end])
	}
	for _, it := range items[end:] {
		out = append(out, []*item{it})
	}
	return out
}

// parts 把一次 run 的输出分段：连续的思考与工具调用成为一组，其余各自成段。
func parts(items []*item) [][]*item {
	var out [][]*item
	for _, it := range items {
		if n := len(out); n > 0 && isStep(it.kind) && isStep(out[n-1][0].kind) {
			out[n-1] = append(out[n-1], it)
			continue
		}
		out = append(out, []*item{it})
	}
	return out
}

// replyText 是一次 run 里所有助手文字，段与段之间空一行，同时返回最后一条的时间。
func replyText(items []*item) (text string, at time.Time) {
	var texts []string
	for _, it := range items {
		if it.kind == itemAssistant && it.text != "" {
			texts, at = append(texts, it.text), it.at
		}
	}
	return strings.Join(texts, "\n\n"), at
}

// load 用一页历史重建对话；oldest 是这一页最早一条的记录序号。
func (ch *chat) load(updates []protocol.Update, oldest int64) {
	// 重建后历史边界可能前移，大纲需要按新的范围重新查询。
	ch.outline.reset(ch.outline.gen + 1)
	ch.items, ch.streaming = nil, nil
	ch.streamText.Reset()
	ch.loadingBatch = true
	ch.loadTools = make(map[string]*item)
	defer func() {
		ch.loadingBatch = false
		ch.loadTools = nil
	}()
	for _, u := range updates {
		ch.applyInner(u)
	}
	ch.endStream()
	ch.oldest = oldest
	ch.syncBlocks()
	ch.bump()
}

// prepend 把更早的一页历史排到已有显示项之前。页的边界可能把一次工具调用与它的结果拆开：
// 结果已在后一页里时，调用先在这页里建好，把结果并过来，不重复显示。
func (ch *chat) prepend(updates []protocol.Update, oldest int64) {
	older := &chat{next: ch.next, agentID: ch.agentID}
	older.load(updates, oldest)
	for _, it := range older.items {
		if it.kind != itemTool || it.done {
			continue
		}
		i := slices.IndexFunc(ch.items, func(o *item) bool {
			return o.kind == itemTool && o.callID == it.callID
		})
		if i >= 0 {
			o := ch.items[i]
			if o.args != "" {
				it.args = o.args
			}
			if o.result != "" {
				it.result = o.result
			}
			if len(o.details) > 0 {
				it.details = o.details
			}
			if len(o.pictures) > 0 {
				it.pictures = o.pictures
			}
			it.failed = o.failed
			if len(o.toolDiffs) > 0 {
				it.toolDiffs = o.toolDiffs
			}
			if len(o.locations) > 0 {
				it.locations = o.locations
			}
			if o.titleText != "" {
				it.titleText = o.titleText
			}
			if o.toolKind != "" {
				it.toolKind = o.toolKind
			}
			it.call = nil
			it.setDone(o.done)
			ch.items = slices.Delete(ch.items, i, i+1)
		}
	}
	ch.items = slices.Concat(older.items, ch.items)
	ch.next, ch.oldest = older.next, older.oldest
	ch.syncBlocks()
	ch.bump()
}

// apply 应用核心推来的一个更新。打开会话时的历史与运行中的实时更新走的都是这里。
func (ch *chat) apply(u protocol.Update) {
	structureChanged := ch.applyInner(u)
	if structureChanged {
		ch.syncBlocks()
	}
	switch u.(type) {
	case protocol.AgentMessageChunk, protocol.AgentThoughtChunk,
		protocol.ToolCall, protocol.ToolCallUpdate:
		if structureChanged {
			ch.bump()
		}
	default:
		ch.bump()
	}
}

// applyInner 应用单条更新，返回 ch.items 的切片结构是否发生变化。
func (ch *chat) applyInner(u protocol.Update) bool {
	switch u := u.(type) {
	case protocol.UserMessageChunk:
		changed := ch.userChunk(u)
		if ch.agentID != "" && ch.run.Running && u.Skill == "" {
			if ch.lastPromptMsg == "" {
				ch.lastPromptMsg = u.MessageID
			}
			if ch.lastPromptMsg == u.MessageID {
				ch.lastPrompt = append(ch.lastPrompt, u.Content)
			}
		}
		return changed
	case protocol.AgentMessageChunk:
		retryCleared := ch.retry != ""
		ch.retry = ""
		it, added := ch.stream(itemAssistant, u.MessageID)
		ch.streamText.WriteString(u.Content.Text)
		it.at = u.At
		if !ch.loadingBatch {
			it.setText(ch.streamText.String())
		}
		return added || retryCleared
	case protocol.AgentThoughtChunk:
		retryCleared := ch.retry != ""
		ch.retry = ""
		it, added := ch.stream(itemThinking, u.MessageID)
		ch.streamText.WriteString(u.Content.Text)
		if !ch.loadingBatch {
			it.setText(ch.streamText.String())
		}
		return added || retryCleared
	case protocol.AssistantMessageSaved:
		ch.finishAssistant(u)
		return true
	case protocol.ToolCall:
		it, added := ch.tool(u.ToolCallID)
		it.msg, it.tool, it.args = u.MessageID, u.Name, string(u.RawInput)
		if ch.agentID != "" {
			it.external = true
		}
		if u.Title != "" {
			it.titleText = u.Title
		}
		if u.Kind != "" {
			it.toolKind = u.Kind
		}
		if len(u.Locations) > 0 {
			it.locations = slices.Clone(u.Locations)
		}
		if len(u.Content) > 0 {
			it.applyToolContent(u.Content)
		}
		if u.Status == protocol.ToolCompleted || u.Status == protocol.ToolFailed {
			it.finishCall(u.Content, nil, u.Status == protocol.ToolFailed)
		} else {
			it.bump()
		}
		return added
	case protocol.ToolCallUpdate:
		return ch.toolUpdate(u)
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
	case protocol.CompactionUpdate:
		ch.compaction(u)
		return true
	case protocol.Notice:
		ch.endStream()
		ch.add(itemNotice, u.Title)
		return true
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
			return false
		}
		if u.Running && u.RunID != ch.run.RunID {
			ch.runPromptSeq = 0
			ch.lastPrompt = nil
			ch.lastPromptMsg = ""
		}
		ch.setRun(u)
		if !u.Running || u.PreviousRunID != 0 {
			ch.retry = ""
			ch.settle("已中断")
			if u.Error != "" {
				ch.err = u.Error
			}
		}
	case protocol.RequestRetryUpdate:
		// 这条回复作废：丢掉它已流出的文字、思考与半截的工具调用，等重新请求。
		ch.endStream()
		ch.items = slices.DeleteFunc(ch.items, func(it *item) bool {
			if it.msg != u.MessageID || it.kind == itemUser {
				return false
			}
			if ch.loadTools != nil && it.kind == itemTool {
				delete(ch.loadTools, it.callID)
			}
			return true
		})
		ch.retry = retryNotice(u)
		return true
	}
	return false
}

// finishAssistant 用定稿补齐中途订阅时缺少的内容，同时保留匹配行的界面状态。
func (ch *chat) finishAssistant(u protocol.AssistantMessageSaved) {
	ch.endStream()
	ch.retry = ""
	toolIDs := make(map[string]bool)
	for _, update := range u.Updates {
		if call, ok := update.(protocol.ToolCall); ok {
			toolIDs[call.ToolCallID] = true
		}
	}
	var streamed []*item
	ch.items = slices.DeleteFunc(ch.items, func(it *item) bool {
		// 中途订阅时，工具参数增量创建的占位卡可能缺少所属消息的 ID。
		belongs := it.msg == u.MessageID ||
			it.kind == itemTool && it.msg == "" && toolIDs[it.callID]
		if !belongs || it.kind == itemUser || it.kind == itemSkill {
			return false
		}
		if ch.loadTools != nil && it.kind == itemTool {
			delete(ch.loadTools, it.callID)
		}
		streamed = append(streamed, it)
		return true
	})
	first := len(ch.items)
	for _, update := range u.Updates {
		ch.applyInner(update)
	}
	ch.endStream()
	for _, it := range ch.items[first:] {
		i := slices.IndexFunc(streamed, func(old *item) bool {
			return old.kind == it.kind && old.callID == it.callID
		})
		if i >= 0 {
			old := streamed[i]
			it.id = old.id
			if old.openSig != nil {
				it.openSig = old.openSig
			}
			if old.shownSig != nil {
				it.shownSig = old.shownSig
			}
			if old.anchorSig != nil {
				it.anchorSig = old.anchorSig
			}
			if it.startedAt.IsZero() {
				it.startedAt = old.startedAt
			}
			if it.endedAt.IsZero() {
				it.endedAt = old.endedAt
			}
			if old.mermaid != nil {
				it.mermaid = old.mermaid
			}
			streamed = slices.Delete(streamed, i, i+1)
		}
	}
}

func (ch *chat) acceptsRunState(u protocol.RunStateUpdate) bool {
	return u.Version > ch.run.Version || u.Version == 0 && ch.run.Version == 0
}

// userChunk 把用户消息的一块排进对话：同一条消息的文字与图片在一项里，技能全文另成一项。
func (ch *chat) userChunk(u protocol.UserMessageChunk) bool {
	ch.endStream()
	if u.Skill != "" {
		it := ch.add(itemSkill, u.Content.Text)
		it.msg, it.skill = u.MessageID, u.Skill
		return true
	}
	var it *item
	added := false
	if n := len(ch.items); n > 0 && ch.items[n-1].kind == itemUser &&
		ch.items[n-1].msg == u.MessageID {
		it = ch.items[n-1]
	} else {
		it = ch.add(itemUser, "")
		it.msg, it.seq, it.at = u.MessageID, u.Seq, u.At
		added = true
	}
	switch u.Content.Type {
	case protocol.ContentImage:
		it.pictures = append(it.pictures, &picture{
			data: u.Content, edge: userPictureEdge, rev: ui.NewSignal(0),
		})
		it.bump()
	default:
		text := it.text
		if text != "" {
			text += "\n"
		}
		text += u.Content.Text
		it.setText(text)
	}
	return added
}

// toolUpdate 更新工具卡片：流出的参数、标题、位置、开始执行，或者结果。
func (ch *chat) toolUpdate(u protocol.ToolCallUpdate) bool {
	it, added := ch.tool(u.ToolCallID)
	if u.Title != "" {
		it.titleText = u.Title
	}
	if u.Kind != "" {
		it.toolKind = u.Kind
	}
	if len(u.Locations) > 0 {
		it.locations = slices.Clone(u.Locations)
	}
	if u.RawInput != nil {
		it.args, it.argsStream = string(u.RawInput), nil
	}
	if u.InputDelta != "" {
		if it.argsStream == nil {
			it.argsStream = &strings.Builder{}
			it.argsStream.WriteString(it.args)
		}
		it.argsStream.WriteString(u.InputDelta)
		it.args = it.argsStream.String()
	}
	if len(u.Content) > 0 && u.Status != protocol.ToolCompleted && u.Status != protocol.ToolFailed {
		it.applyToolContent(u.Content)
	}
	switch u.Status {
	case protocol.ToolCompleted, protocol.ToolFailed:
		it.finishCall(u.Content, u.RawOutput, u.Status == protocol.ToolFailed)
	default:
		it.bump()
	}
	return added
}

func (ch *chat) applyPlan(u protocol.PlanUpdate) {
	match := func(p protocol.PlanState) bool { return p.ID == u.Plan.ID }
	if u.Removed {
		ch.plans = slices.DeleteFunc(ch.plans, match)
		if len(ch.plans) == 0 {
			setSig(ch.planOpen, false)
		}
		return
	}
	if i := slices.IndexFunc(ch.plans, match); i >= 0 {
		ch.plans[i] = u.Plan
		return
	}
	ch.plans = append(ch.plans, u.Plan)
}

// compaction 画压缩的进展：进行中是一行占位，结束时由摘要取代，失败时由通知取代，
// 取消时消失。
func (ch *chat) compaction(u protocol.CompactionUpdate) {
	ch.endStream()
	ch.items = slices.DeleteFunc(ch.items, func(it *item) bool {
		return it.kind == itemCompaction && !it.done
	})
	switch u.Status {
	case protocol.CompactionInProgress:
		ch.add(itemCompaction, "").setDone(false)
	case protocol.CompactionCompleted:
		ch.add(itemCompaction, u.Summary)
	case protocol.CompactionFailed:
		ch.add(itemNotice, u.Error)
	}
}

// applyToolContent 提取工具内容块中的文本、图片与 diff。
func (it *item) applyToolContent(content []protocol.ToolCallContent) {
	var texts []string
	it.pictures = nil
	it.toolDiffs = nil
	for _, c := range content {
		switch c.Type {
		case protocol.ToolContentDiff:
			if c.Diff != nil {
				it.toolDiffs = append(it.toolDiffs, *c.Diff)
			}
		case protocol.ToolContentTerminal:
			if c.TerminalID != "" {
				texts = append(texts, "[终端 "+c.TerminalID+"]")
			}
		default:
			if c.Content.Type == protocol.ContentImage {
				it.pictures = append(it.pictures, &picture{
					data: c.Content, edge: pictureEdge, rev: ui.NewSignal(0),
				})
				texts = append(texts, "[图片]")
			} else if c.Content.Text != "" {
				texts = append(texts, c.Content.Text)
			}
		}
	}
	if len(texts) > 0 {
		it.result = strings.Join(texts, "\n")
	}
	it.call = nil
}

// finishCall 记录工具调用的结果；展示数据依赖结果，所以丢掉按进行中的状态算出的。
func (it *item) finishCall(
	content []protocol.ToolCallContent, details jsontext.Value, failed bool,
) {
	if len(content) > 0 {
		it.applyToolContent(content)
	}
	it.details, it.failed = details, failed
	if it.endedAt.IsZero() {
		it.endedAt = time.Now()
	}
	it.call = nil
	it.setDone(true)
}

// retryNotice 是重试时给用户的一行提示：等多久、第几次、为什么。
func retryNotice(r protocol.RequestRetryUpdate) string {
	reason, _, _ := strings.Cut(r.Error, "\n")
	return fmt.Sprintf("请求失败，%d 秒后重试（第 %d/%d 次）：%s",
		int(r.Delay.Seconds()), r.Attempt, r.Max, truncate(reason, 80))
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
	if ch.agentID != "" {
		return ch.caps.Images
	}
	model, _ := ch.option(protocol.ConfigModel)
	i := slices.IndexFunc(model.Options, func(v protocol.ConfigValue) bool {
		return v.Value == model.CurrentValue
	})
	return i >= 0 && model.Options[i].Images
}
