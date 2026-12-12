package gui

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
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
	id     int
	kind   itemKind
	msg    string // 所属消息的 ID；重试时这条消息的内容一起丢掉
	text   string // 用户、助手、思考的文本，或系统通知
	done   bool   // 文本已定稿；助手文本定稿后改用完整 Markdown 渲染
	open   bool   // 思考、工具、技能卡片与长用户消息是否展开
	skill  string // 技能的名称
	anchor string // 正文的 Markdown 里点过、还没滚过去的 #标题 链接

	streamRendered bool // 这段助手正文是否已在流式输出时显示过
	mermaid        mermaidLayouts

	at        time.Time // 用户与助手消息的时间，未知时为零
	startedAt time.Time // 思考开始时刻
	endedAt   time.Time // 思考或回复结束时刻
	copiedAt  time.Time // 最近一次点复制的时刻，用来短暂显示“已复制”
	seq       int64     // 用户消息的记录序号

	callID     string // 工具卡片：调用 ID、名称、参数与结果
	shown      bool   // 一组步骤是否展开，记在组的第一项上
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

// block 是对话中连续展示的一组显示项：一条用户消息，一次 run 的全部输出，或一个系统事件。
type block struct{ items []*item }

// isReply 报告这一组是否是助手输出（而非用户消息或独立系统事件）。
func (b block) isReply() bool {
	k := b.items[0].kind
	return k != itemUser && !isSystem(k)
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
	agentStatusOpen bool
	auth            *protocol.AuthChallenge
	authErr         string
	authenticating  bool
	reconnecting    bool
	caps            protocol.SessionCapabilities
	plans           []protocol.PlanState
	planOpen        bool
	planAnchor      string
	planMermaid     mermaidLayouts
	starting        bool // 正在启动或连接外部 Agent 会话
	lastPrompt      []protocol.ContentBlock
	lastPromptMsg   string

	// 会话的视图。
	used         uint64 // 最近一次被查看的序号，用于后台空闲会话回收
	ready        bool   // 核心已经打开了这个会话
	saved        bool   // 已从历史打开，或收到首条用户消息入库后的会话信息
	title        string
	options      []protocol.ConfigOption
	commands     []protocol.Command
	diagnostics  []string
	usage        protocol.Usage
	run          protocol.RunStateUpdate
	runPromptSeq int64 // 本轮首条已保存的用户消息，用于重试
	loadingRetry bool
	queue        protocol.PromptQueue
	items        []*item
	streaming    *item // 正在流出的文字或思考
	streamText   strings.Builder
	retry        string // 正在重试时的提示，下一个增量或这一轮结束时清掉
	next         int

	// 界面自己的状态。
	needsReopen     bool // 核心已使会话失效，错误只在恢复对话框中显示
	diagnosticsOpen bool
	usageOpen       bool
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
	seekSeq  int64
	list     ui.ListState
	outline  outline // 会话大纲
	mdImages markdownImages

	lastWheelUp          time.Time
	ignoreScrollMomentum bool // 点击「回到最新」后，忽略上一段滚动的惯性
	promptDraft
	submissions  []promptSubmission
	failedDrafts []failedPrompt
	queueEditing *promptQueueEdit
	focusInput   bool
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
	terms   []*shell
	termTab int
	termBar tabBar
	termErr string

	inspectorOpen     bool               // 右侧检查器是否打开
	inspectorTab      sidePanel          // 右侧检查器当前页签
	inspectorExpanded bool               // 检查器是否扩展到整个主区
	inspectorDocked   bool               // 上一帧是否处于原生 Split 停靠态，用于切父容器时保焦点
	unwatch           context.CancelFunc // 停止监视工作目录；没在监视时为空
	unwatchHead       context.CancelFunc // 停止监视 Git 目录；未监视时为空，见 App.watchHead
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
		ch.run = protocol.RunStateUpdate{}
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
	ch.cwd, ch.title = state.Cwd, state.Title
	ch.cwdGone, ch.needsReopen, ch.ready = false, ch.run.Invalidated, !ch.run.Invalidated
}

// add 追加一个已定稿的显示项。
func (ch *chat) add(kind itemKind, text string) *item {
	ch.next++
	it := &item{id: ch.next, kind: kind, text: text, done: true}
	ch.items = append(ch.items, it)
	return it
}

// tool 返回指定调用对应的工具卡片，没有时创建。
func (ch *chat) tool(callID string) *item {
	for _, it := range slices.Backward(ch.items) {
		if it.kind == itemTool && it.callID == callID {
			return it
		}
	}
	ch.endStream()
	it := ch.add(itemTool, "")
	it.callID, it.external, it.done, it.startedAt = callID, ch.agentID != "", false, time.Now()
	return it
}

// stream 返回 msg 正在流出的同类内容块，没有时开始一个新块。
func (ch *chat) stream(kind itemKind, msg string) *item {
	if it := ch.streaming; it != nil && it.kind == kind && it.msg == msg {
		return it
	}
	ch.endStream()
	it := ch.add(kind, "")
	it.msg, it.done = msg, false
	if kind == itemThinking {
		it.startedAt = time.Now()
	}
	ch.streaming = it
	return it
}

// endStream 结束正在流出的内容块：下一块、工具调用或别的消息开始时，它就已经写完。
func (ch *chat) endStream() {
	if ch.streaming != nil {
		if ch.streaming.kind == itemThinking && !ch.streaming.startedAt.IsZero() {
			ch.streaming.endedAt = time.Now()
		}
		ch.streaming.done = true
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
	ch.outline = outline{gen: ch.outline.gen + 1}
	ch.items, ch.streaming = nil, nil
	ch.streamText.Reset()
	for _, u := range updates {
		ch.apply(u)
	}
	ch.endStream()
	ch.oldest = oldest
}

// prepend 把更早的一页历史排到已有显示项之前。页的边界可能把一次工具调用与它的结果拆开：
// 结果已在后一页里时，调用先在这页里建好，把结果并过来，不重复显示。
func (ch *chat) prepend(updates []protocol.Update, oldest int64) {
	older := &chat{next: ch.next}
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
			it.result, it.details, it.failed, it.done = o.result, o.details, o.failed, true
			it.pictures = o.pictures
			ch.items = slices.Delete(ch.items, i, i+1)
		}
	}
	ch.items = slices.Concat(older.items, ch.items)
	ch.next, ch.oldest = older.next, older.oldest
}

// apply 应用核心推来的一个更新。打开会话时的历史与运行中的实时更新走的都是这里。
func (ch *chat) apply(u protocol.Update) {
	switch u := u.(type) {
	case protocol.UserMessageChunk:
		ch.userChunk(u)
		if ch.agentID != "" && ch.run.Running && u.Skill == "" {
			if ch.lastPromptMsg == "" {
				ch.lastPromptMsg = u.MessageID
			}
			if ch.lastPromptMsg == u.MessageID {
				ch.lastPrompt = append(ch.lastPrompt, u.Content)
			}
		}
	case protocol.AgentMessageChunk:
		ch.retry = ""
		it := ch.stream(itemAssistant, u.MessageID)
		ch.streamText.WriteString(u.Content.Text)
		it.text, it.at = ch.streamText.String(), u.At
	case protocol.AgentThoughtChunk:
		ch.retry = ""
		it := ch.stream(itemThinking, u.MessageID)
		ch.streamText.WriteString(u.Content.Text)
		it.text = ch.streamText.String()
	case protocol.AssistantMessageSaved:
		ch.finishAssistant(u)
	case protocol.ToolCall:
		it := ch.tool(u.ToolCallID)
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
		}
	case protocol.ToolCallUpdate:
		ch.toolUpdate(u)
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
	case protocol.Notice:
		ch.endStream()
		ch.add(itemNotice, u.Title)
	case protocol.UsageUpdate:
		ch.usage = u.Usage
	case protocol.SessionInfoUpdate:
		ch.title, ch.saved = u.Title, true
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
		ch.run = u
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
			return it.msg == u.MessageID && it.kind != itemUser
		})
		ch.retry = retryNotice(u)
	}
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
		streamed = append(streamed, it)
		return true
	})
	first := len(ch.items)
	for _, update := range u.Updates {
		ch.apply(update)
	}
	ch.endStream()
	for _, it := range ch.items[first:] {
		i := slices.IndexFunc(streamed, func(old *item) bool {
			return old.kind == it.kind && old.callID == it.callID
		})
		if i >= 0 {
			old := streamed[i]
			it.id, it.open, it.shown, it.anchor =
				old.id, old.open, old.shown, old.anchor
			if it.startedAt.IsZero() {
				it.startedAt = old.startedAt
			}
			if it.endedAt.IsZero() {
				it.endedAt = old.endedAt
			}
			streamed = slices.Delete(streamed, i, i+1)
		}
	}
}

func (ch *chat) acceptsRunState(u protocol.RunStateUpdate) bool {
	return u.Version > ch.run.Version || u.Version == 0 && ch.run.Version == 0
}

// userChunk 把用户消息的一块排进对话：同一条消息的文字与图片在一项里，技能全文另成一项。
func (ch *chat) userChunk(u protocol.UserMessageChunk) {
	ch.endStream()
	if u.Skill != "" {
		it := ch.add(itemSkill, u.Content.Text)
		it.msg, it.skill = u.MessageID, u.Skill
		return
	}
	var it *item
	if n := len(ch.items); n > 0 && ch.items[n-1].kind == itemUser &&
		ch.items[n-1].msg == u.MessageID {
		it = ch.items[n-1]
	} else {
		it = ch.add(itemUser, "")
		it.msg, it.seq, it.at = u.MessageID, u.Seq, u.At
	}
	switch u.Content.Type {
	case protocol.ContentImage:
		it.pictures = append(it.pictures, &picture{data: u.Content, edge: userPictureEdge})
	default:
		if it.text != "" {
			it.text += "\n"
		}
		it.text += u.Content.Text
	}
}

// toolUpdate 更新工具卡片：流出的参数、标题、位置、开始执行，或者结果。
func (ch *chat) toolUpdate(u protocol.ToolCallUpdate) {
	it := ch.tool(u.ToolCallID)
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
	}
}

func (ch *chat) applyPlan(u protocol.PlanUpdate) {
	match := func(p protocol.PlanState) bool { return p.ID == u.Plan.ID }
	if u.Removed {
		ch.plans = slices.DeleteFunc(ch.plans, match)
		if len(ch.plans) == 0 {
			ch.planOpen = false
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
		ch.add(itemCompaction, "").done = false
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
				it.pictures = append(it.pictures, &picture{data: c.Content, edge: pictureEdge})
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
	it.done = true
	if it.endedAt.IsZero() {
		it.endedAt = time.Now()
	}
	it.call = nil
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
