package kit

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	// UserPictureEdge 是用户消息图片解码最大边长。
	UserPictureEdge = 640
	// ToolPictureEdge 是工具结果图片解码最大边长。
	ToolPictureEdge = 1600
)

// ItemKind 区分对话流中一块内容的呈现方式。
type ItemKind int

const (
	ItemUser ItemKind = iota
	ItemAssistant
	ItemThinking
	ItemTool
	ItemNotice
	ItemCompaction // 上下文压缩：Text 是摘要，未完成时是进行中的占位
	ItemSkill      // 显式调用的技能：Skill 是技能名，Text 是附给模型的技能正文
)

// Item 是对话流中的一块可显示内容，只在主线程读写。
type Item struct {
	ID             int
	Kind           ItemKind
	Msg            string // 所属消息 ID；重试时同条消息内容一起作废
	Text           string // 用户、助手、思考的文本，或系统通知
	Done           bool   // 文本已定稿
	StreamRendered bool   // 至少渲染过一次，再次滚入视口时不再重播逐字显现
	Skill          string // 技能名称

	TextSig  *ui.Signal[string]
	DoneSig  *ui.Signal[bool]
	OpenSig  *ui.Signal[bool]
	ShownSig *ui.Signal[bool]
	Rev      *ui.Signal[int]

	Mermaid MermaidLayouts

	At        time.Time // 用户与助手消息时间，未知时为零
	StartedAt time.Time // 思考或工具开始时刻
	EndedAt   time.Time // 思考或工具结束时刻
	Seq       int64     // 用户消息记录序号

	CallID     string // 工具卡片：调用 ID、名称、参数与结果
	External   bool   // 外部 ACP 工具，走通用渲染而不套用内置工具私有参数结构
	Call       *CallView
	Tool       string
	TitleText  string
	ToolKind   protocol.ToolKind
	Args       string
	argsStream *strings.Builder
	Result     string
	Details    jsontext.Value // 工具结果附带的结构化数据
	Locations  []protocol.ToolLocation
	ToolDiffs  []protocol.ToolCallDiff
	Pictures   []*Picture // 用户消息或工具结果图片
	Failed     bool
}

// SetText 更新文本内容与对应信号。
func (it *Item) SetText(str string) {
	it.Text = str
	if it.TextSig != nil {
		it.TextSig.Set(str)
	}
}

// SetDone 更新定稿标志与对应信号。
func (it *Item) SetDone(v bool) {
	it.Done = v
	if it.DoneSig != nil {
		it.DoneSig.Set(v)
	}
	it.Bump()
}

// Bump 递增项版本号，通知依赖视图刷新。
func (it *Item) Bump() {
	if it.Rev != nil {
		it.Rev.Set(it.Rev.Peek() + 1)
	}
}

// BlockKind 区分对话列表虚拟行的种类。
type BlockKind uint8

const (
	BlockUser BlockKind = iota
	BlockSystem
	BlockReplyPart
	BlockReplyActions
)

// ReplyGroup 是同一次回复各列表行共享的句柄：汇总本轮所有项供底栏复制与展示时间，
// 桌面端在鼠标悬停或键盘焦点落于本轮任意一行时联动淡入底栏操作。
type ReplyGroup struct {
	ID        int
	ItemsSig  *ui.Signal[[]*Item]
	hovered   map[int]bool
	focused   map[int]bool
	ActiveSig *ui.Signal[bool]
}

// SyncActive 同步当前回复组的悬停与焦点激活状态。
func (g *ReplyGroup) SyncActive() {
	g.ActiveSig.Set(len(g.hovered) > 0 || len(g.focused) > 0)
}

// SetHover 记录某一行是否处于鼠标悬停态。
func (g *ReplyGroup) SetHover(rowID int, in bool) {
	if in {
		g.hovered[rowID] = true
	} else {
		delete(g.hovered, rowID)
	}
	g.SyncActive()
}

// SetFocus 记录某一行是否持有键盘焦点。
func (g *ReplyGroup) SetFocus(rowID int, in bool) {
	if in {
		g.focused[rowID] = true
	} else {
		delete(g.focused, rowID)
	}
	g.SyncActive()
}

// DropRow 在行销毁时移除其悬停与焦点记录。
func (g *ReplyGroup) DropRow(rowID int) bool {
	had := g.hovered[rowID] || g.focused[rowID]
	delete(g.hovered, rowID)
	delete(g.focused, rowID)
	return had
}

// ChatBlock 是对话列表的稳定行对象：首项 ID 不变时沿用同一指针，仅通过 ItemsSig 更新内部项。
type ChatBlock struct {
	ID       int // 0 为运行态尾项，正数为首项 ID，负数为 -reply.ID（回复底栏行）
	Kind     BlockKind
	ItemsSig *ui.Signal[[]*Item]
	Reply    *ReplyGroup // 仅 BlockReplyPart 与 BlockReplyActions 非空
}

// RunStatusRow 是对话列表统一的运行态尾项哨兵；OlderStatusRow 是向上翻页状态首项哨兵。
var (
	RunStatusRow   = &ChatBlock{ID: 0}
	OlderStatusRow = &ChatBlock{ID: -1 << 30}
)

// Stream 维护单会话的对话流状态机，由桌面端与移动端共同使用。
type Stream struct {
	External  bool // 当前会话是否归属外部 ACP Agent
	Items     []*Item
	BlocksSig *ui.Signal[[]*ChatBlock]
	Oldest    int64 // 已加载历史中最早一条记录的序号

	next         int
	streaming    *Item
	streamText   strings.Builder
	loadingBatch bool
	loadTools    map[string]*Item
	blockMap     map[int]*ChatBlock
	replyMap     map[int]*ReplyGroup
}

// NewStream 创建空的对话流状态机。
func NewStream() *Stream {
	return &Stream{
		BlocksSig: ui.NewSignalFunc([]*ChatBlock(nil), nil),
		blockMap:  make(map[int]*ChatBlock),
		replyMap:  make(map[int]*ReplyGroup),
	}
}

// Load 用一页历史重建对话流；oldest 是本页最早记录序号。
func (st *Stream) Load(updates []protocol.Update, oldest int64) {
	st.Items, st.streaming = nil, nil
	st.streamText.Reset()
	st.loadingBatch = true
	st.loadTools = make(map[string]*Item)
	defer func() {
		st.loadingBatch = false
		st.loadTools = nil
	}()
	for _, u := range updates {
		st.applyInner(u)
	}
	st.EndStream()
	st.Oldest = oldest
	st.SyncBlocks()
}

// Prepend 把更早的一页历史排到已有项之前，并合并跨页拆开的工具调用与结果。
func (st *Stream) Prepend(updates []protocol.Update, oldest int64) {
	older := &Stream{next: st.next, External: st.External}
	older.Load(updates, oldest)
	for _, it := range older.Items {
		if it.Kind != ItemTool || it.Done {
			continue
		}
		i := slices.IndexFunc(st.Items, func(o *Item) bool {
			return o.Kind == ItemTool && o.CallID == it.CallID
		})
		if i >= 0 {
			mergeSplitTool(it, st.Items[i])
			st.Items = slices.Delete(st.Items, i, i+1)
		}
	}
	st.Items = slices.Concat(older.Items, st.Items)
	st.next, st.Oldest = older.next, older.Oldest
	st.SyncBlocks()
}

func mergeSplitTool(it, o *Item) {
	if o.Args != "" {
		it.Args = o.Args
	}
	if o.Result != "" {
		it.Result = o.Result
	}
	if len(o.Details) > 0 {
		it.Details = o.Details
	}
	if len(o.Pictures) > 0 {
		it.Pictures = o.Pictures
	}
	it.Failed = o.Failed
	if len(o.ToolDiffs) > 0 {
		it.ToolDiffs = o.ToolDiffs
	}
	if len(o.Locations) > 0 {
		it.Locations = o.Locations
	}
	if o.TitleText != "" {
		it.TitleText = o.TitleText
	}
	if o.ToolKind != "" {
		it.ToolKind = o.ToolKind
	}
	it.Call = nil
	it.SetDone(o.Done)
}

// ApplyResult 描述单条更新对对话流及重试提示的影响。
type ApplyResult struct {
	Handled          bool
	StructureChanged bool
	RetryCleared     bool
	RetryMessage     string
}

// Apply 将单条对话流相关更新合入状态机，结构变化时同步重建 BlocksSig。
func (st *Stream) Apply(u protocol.Update) ApplyResult {
	res := st.applyInner(u)
	if res.StructureChanged {
		st.SyncBlocks()
	}
	return res
}

func (st *Stream) applyInner(u protocol.Update) ApplyResult {
	switch u := u.(type) {
	case protocol.UserMessageChunk:
		changed := st.userChunk(u)
		return ApplyResult{Handled: true, StructureChanged: changed}
	case protocol.AgentMessageChunk:
		it, added := st.stream(ItemAssistant, u.MessageID)
		st.streamText.WriteString(u.Content.Text)
		it.At = u.At
		if !st.loadingBatch {
			it.SetText(st.streamText.String())
		}
		return ApplyResult{Handled: true, StructureChanged: added, RetryCleared: true}
	case protocol.AgentThoughtChunk:
		it, added := st.stream(ItemThinking, u.MessageID)
		st.streamText.WriteString(u.Content.Text)
		if !st.loadingBatch {
			it.SetText(st.streamText.String())
		}
		return ApplyResult{Handled: true, StructureChanged: added, RetryCleared: true}
	case protocol.AssistantMessageSaved:
		st.finishAssistant(u)
		return ApplyResult{Handled: true, StructureChanged: true, RetryCleared: true}
	case protocol.ToolCall:
		it, added := st.tool(u.ToolCallID)
		it.Msg, it.Tool, it.Args = u.MessageID, u.Name, string(u.RawInput)
		if st.External {
			it.External = true
		}
		if u.Title != "" {
			it.TitleText = u.Title
		}
		if u.Kind != "" {
			it.ToolKind = u.Kind
		}
		if len(u.Locations) > 0 {
			it.Locations = slices.Clone(u.Locations)
		}
		if len(u.Content) > 0 {
			it.ApplyToolContent(u.Content)
		}
		if u.Status == protocol.ToolCompleted || u.Status == protocol.ToolFailed {
			it.FinishCall(u.Content, nil, u.Status == protocol.ToolFailed)
		} else {
			it.Bump()
		}
		return ApplyResult{Handled: true, StructureChanged: added}
	case protocol.ToolCallUpdate:
		return ApplyResult{Handled: true, StructureChanged: st.toolUpdate(u)}
	case protocol.CompactionUpdate:
		st.compaction(u)
		return ApplyResult{Handled: true, StructureChanged: true}
	case protocol.Notice:
		st.EndStream()
		st.add(ItemNotice, u.Title)
		return ApplyResult{Handled: true, StructureChanged: true}
	case protocol.SubagentResultChunk:
		// 子代理回执保留在历史与模型上下文中；主对话流按同一完整任务连续衔接，不拆段渲染回执卡片。
		st.EndStream()
		return ApplyResult{Handled: true}
	case protocol.RequestRetryUpdate:
		st.EndStream()
		st.Items = slices.DeleteFunc(st.Items, func(it *Item) bool {
			if it.Msg != u.MessageID || it.Kind == ItemUser {
				return false
			}
			if st.loadTools != nil && it.Kind == ItemTool {
				delete(st.loadTools, it.CallID)
			}
			return true
		})
		return ApplyResult{Handled: true, StructureChanged: true, RetryMessage: RetryNotice(u)}
	}
	return ApplyResult{}
}

func (st *Stream) add(kind ItemKind, text string) *Item {
	st.next++
	it := &Item{
		ID: st.next, Kind: kind, Text: text, Done: true,
		TextSig: ui.NewSignal(text), DoneSig: ui.NewSignal(true),
		OpenSig: ui.NewSignal(false), ShownSig: ui.NewSignal(false),
		Rev: ui.NewSignal(0),
	}
	st.Items = append(st.Items, it)
	return it
}

func (st *Stream) tool(callID string) (*Item, bool) {
	if st.loadTools != nil {
		if it := st.loadTools[callID]; it != nil {
			return it, false
		}
	} else {
		for _, it := range slices.Backward(st.Items) {
			if it.Kind == ItemTool && it.CallID == callID {
				return it, false
			}
		}
	}
	st.EndStream()
	it := st.add(ItemTool, "")
	it.CallID, it.External, it.StartedAt = callID, st.External, time.Now()
	it.SetDone(false)
	if st.loadTools != nil {
		st.loadTools[callID] = it
	}
	return it, true
}

func (st *Stream) stream(kind ItemKind, msg string) (*Item, bool) {
	if it := st.streaming; it != nil && it.Kind == kind && it.Msg == msg {
		return it, false
	}
	st.EndStream()
	it := st.add(kind, "")
	it.Msg = msg
	it.SetDone(false)
	if kind == ItemThinking {
		it.StartedAt = time.Now()
	}
	st.streaming = it
	return it, true
}

// EndStream 结束当前正在流出的文本或思考块。
func (st *Stream) EndStream() {
	if st.streaming != nil {
		if st.loadingBatch {
			st.streaming.SetText(st.streamText.String())
		}
		if st.streaming.Kind == ItemThinking && !st.streaming.StartedAt.IsZero() {
			st.streaming.EndedAt = time.Now()
		}
		st.streaming.SetDone(true)
		st.streaming = nil
		st.streamText.Reset()
	}
}

// Settle 在一轮结束时将所有未完结的流与工具调用收尾。
func (st *Stream) Settle(reason string) {
	st.EndStream()
	for _, it := range st.Items {
		if it.Kind == ItemTool && !it.Done {
			it.FinishCall([]protocol.ToolCallContent{{Content: protocol.Text(reason)}}, nil, true)
		}
	}
}

// IsCompacting 报告当前末尾是否正在显示进行中的上下文压缩占位。
func (st *Stream) IsCompacting() bool {
	if n := len(st.Items); n > 0 {
		it := st.Items[n-1]
		return it.Kind == ItemCompaction && !it.Done
	}
	return false
}

func (st *Stream) userChunk(u protocol.UserMessageChunk) bool {
	st.EndStream()
	if u.Skill != "" {
		it := st.add(ItemSkill, u.Content.Text)
		it.Msg, it.Skill = u.MessageID, u.Skill
		return true
	}
	var it *Item
	added := false
	if n := len(st.Items); n > 0 && st.Items[n-1].Kind == ItemUser &&
		st.Items[n-1].Msg == u.MessageID {
		it = st.Items[n-1]
	} else {
		it = st.add(ItemUser, "")
		it.Msg, it.Seq, it.At = u.MessageID, u.Seq, u.At
		added = true
	}
	switch u.Content.Type {
	case protocol.ContentImage:
		it.Pictures = append(it.Pictures, &Picture{
			Data: u.Content, Edge: UserPictureEdge, Rev: ui.NewSignal(0),
		})
		it.Bump()
	default:
		text := it.Text
		if text != "" {
			text += "\n"
		}
		text += u.Content.Text
		it.SetText(text)
	}
	return added
}

func (st *Stream) toolUpdate(u protocol.ToolCallUpdate) bool {
	it, added := st.tool(u.ToolCallID)
	if u.Title != "" {
		it.TitleText = u.Title
	}
	if u.Kind != "" {
		it.ToolKind = u.Kind
	}
	if len(u.Locations) > 0 {
		it.Locations = slices.Clone(u.Locations)
	}
	if u.RawInput != nil {
		it.Args, it.argsStream = string(u.RawInput), nil
	}
	if u.InputDelta != "" {
		if it.argsStream == nil {
			it.argsStream = &strings.Builder{}
			it.argsStream.WriteString(it.Args)
		}
		it.argsStream.WriteString(u.InputDelta)
		it.Args = it.argsStream.String()
	}
	if len(u.Content) > 0 && u.Status != protocol.ToolCompleted && u.Status != protocol.ToolFailed {
		it.ApplyToolContent(u.Content)
	}
	switch u.Status {
	case protocol.ToolCompleted, protocol.ToolFailed:
		it.FinishCall(u.Content, u.RawOutput, u.Status == protocol.ToolFailed)
	default:
		it.Bump()
	}
	return added
}

func (st *Stream) compaction(u protocol.CompactionUpdate) {
	st.EndStream()
	st.Items = slices.DeleteFunc(st.Items, func(it *Item) bool {
		return it.Kind == ItemCompaction && !it.Done
	})
	switch u.Status {
	case protocol.CompactionInProgress:
		st.add(ItemCompaction, "").SetDone(false)
	case protocol.CompactionCompleted:
		st.add(ItemCompaction, u.Summary)
	case protocol.CompactionFailed:
		st.add(ItemNotice, u.Error)
	}
}

func (st *Stream) finishAssistant(u protocol.AssistantMessageSaved) {
	st.EndStream()
	toolIDs := make(map[string]bool)
	for _, update := range u.Updates {
		if call, ok := update.(protocol.ToolCall); ok {
			toolIDs[call.ToolCallID] = true
		}
	}
	var streamed []*Item
	st.Items = slices.DeleteFunc(st.Items, func(it *Item) bool {
		belongs := it.Msg == u.MessageID ||
			it.Kind == ItemTool && it.Msg == "" && toolIDs[it.CallID]
		if !belongs || it.Kind == ItemUser || it.Kind == ItemSkill {
			return false
		}
		if st.loadTools != nil && it.Kind == ItemTool {
			delete(st.loadTools, it.CallID)
		}
		streamed = append(streamed, it)
		return true
	})
	first := len(st.Items)
	for _, update := range u.Updates {
		st.applyInner(update)
	}
	st.EndStream()
	for _, it := range st.Items[first:] {
		i := slices.IndexFunc(streamed, func(old *Item) bool {
			return old.Kind == it.Kind && old.CallID == it.CallID
		})
		if i < 0 {
			continue
		}
		old := streamed[i]
		it.ID = old.ID
		if old.OpenSig != nil {
			it.OpenSig = old.OpenSig
		}
		if old.ShownSig != nil {
			it.ShownSig = old.ShownSig
		}
		if it.StartedAt.IsZero() {
			it.StartedAt = old.StartedAt
		}
		if it.EndedAt.IsZero() {
			it.EndedAt = old.EndedAt
		}
		if old.Mermaid != nil {
			it.Mermaid = old.Mermaid
		}
		streamed = slices.Delete(streamed, i, i+1)
	}
}

// ApplyToolContent 提取工具内容块中的文本、图片与 diff。
func (it *Item) ApplyToolContent(content []protocol.ToolCallContent) {
	var texts []string
	it.Pictures = nil
	it.ToolDiffs = nil
	for _, c := range content {
		switch c.Type {
		case protocol.ToolContentDiff:
			if c.Diff != nil {
				it.ToolDiffs = append(it.ToolDiffs, *c.Diff)
			}
		case protocol.ToolContentTerminal:
			if c.TerminalID != "" {
				texts = append(texts, "[终端 "+c.TerminalID+"]")
			}
		default:
			if c.Content.Type == protocol.ContentImage {
				it.Pictures = append(it.Pictures, &Picture{
					Data: c.Content, Edge: ToolPictureEdge, Rev: ui.NewSignal(0),
				})
				texts = append(texts, "[图片]")
			} else if c.Content.Text != "" {
				texts = append(texts, c.Content.Text)
			}
		}
	}
	if len(texts) > 0 {
		it.Result = strings.Join(texts, "\n")
	}
	it.Call = nil
}

// FinishCall 记录工具调用的最终结果并标为完成。
func (it *Item) FinishCall(
	content []protocol.ToolCallContent, details jsontext.Value, failed bool,
) {
	if len(content) > 0 {
		it.ApplyToolContent(content)
	}
	it.Details, it.Failed = details, failed
	if it.EndedAt.IsZero() {
		it.EndedAt = time.Now()
	}
	it.Call = nil
	it.SetDone(true)
}

func isStep(k ItemKind) bool   { return k == ItemThinking || k == ItemTool }
func isSystem(k ItemKind) bool { return k == ItemCompaction || k == ItemNotice }

type streamBlock struct{ items []*Item }

func (b streamBlock) isReply() bool {
	k := b.items[0].Kind
	return k != ItemUser && !isSystem(k)
}

func (st *Stream) blocks() []streamBlock {
	var runs [][]*Item
	for _, it := range st.Items {
		n := len(runs)
		if n > 0 && it.Kind == ItemSkill && runs[n-1][0].Kind == ItemUser &&
			(it.Msg == "" || runs[n-1][0].Msg == it.Msg) {
			runs[n-1] = append(runs[n-1], it)
			continue
		}
		if n > 0 && it.Kind != ItemUser && runs[n-1][0].Kind != ItemUser {
			runs[n-1] = append(runs[n-1], it)
			continue
		}
		runs = append(runs, []*Item{it})
	}
	var out []streamBlock
	for _, run := range runs {
		for _, items := range peelSystem(run) {
			out = append(out, streamBlock{items: items})
		}
	}
	return out
}

func peelSystem(items []*Item) [][]*Item {
	var out [][]*Item
	for len(items) > 0 && isSystem(items[0].Kind) {
		out, items = append(out, items[:1]), items[1:]
	}
	end := len(items)
	for end > 0 && isSystem(items[end-1].Kind) {
		end--
	}
	if end > 0 {
		out = append(out, items[:end])
	}
	for _, it := range items[end:] {
		out = append(out, []*Item{it})
	}
	return out
}

func splitReplyParts(items []*Item) [][]*Item {
	var out [][]*Item
	for _, it := range items {
		if n := len(out); n > 0 && isStep(it.Kind) && isStep(out[n-1][0].Kind) {
			out[n-1] = append(out[n-1], it)
			continue
		}
		out = append(out, []*Item{it})
	}
	return out
}

// SyncBlocks 按稳定首项 ID 重建虚拟列表行快照。
func (st *Stream) SyncBlocks() {
	if st.BlocksSig == nil {
		return
	}
	if st.blockMap == nil {
		st.blockMap = make(map[int]*ChatBlock)
	}
	if st.replyMap == nil {
		st.replyMap = make(map[int]*ReplyGroup)
	}
	seenBlocks := make(map[int]bool, len(st.blockMap))
	seenReplies := make(map[int]bool, len(st.replyMap))
	var out []*ChatBlock
	for _, b := range st.blocks() {
		if !b.isReply() {
			kind := BlockSystem
			if b.items[0].Kind == ItemUser {
				kind = BlockUser
			}
			out = append(out, st.syncRow(seenBlocks, b.items[0].ID, kind, b.items, nil))
			continue
		}
		rg := st.syncReplyGroup(seenReplies, b.items)
		for _, p := range splitReplyParts(b.items) {
			out = append(out, st.syncRow(seenBlocks, p[0].ID, BlockReplyPart, p, rg))
		}
		out = append(out, st.syncRow(seenBlocks, -rg.ID, BlockReplyActions, nil, rg))
	}
	maps.DeleteFunc(st.blockMap, func(id int, _ *ChatBlock) bool { return !seenBlocks[id] })
	maps.DeleteFunc(st.replyMap, func(id int, _ *ReplyGroup) bool { return !seenReplies[id] })
	if !slices.Equal(st.BlocksSig.Peek(), out) {
		st.BlocksSig.Set(out)
	}
}

func (st *Stream) syncRow(
	seen map[int]bool, id int, kind BlockKind, items []*Item, reply *ReplyGroup,
) *ChatBlock {
	seen[id] = true
	cb := st.blockMap[id]
	if cb == nil || cb.Kind != kind || cb.Reply != reply {
		var sig *ui.Signal[[]*Item]
		if items != nil {
			sig = ui.NewSignalFunc(items, nil)
		}
		cb = &ChatBlock{ID: id, Kind: kind, ItemsSig: sig, Reply: reply}
		st.blockMap[id] = cb
	} else if items != nil && !slices.Equal(cb.ItemsSig.Peek(), items) {
		cb.ItemsSig.Set(items)
	}
	return cb
}

func (st *Stream) syncReplyGroup(seen map[int]bool, items []*Item) *ReplyGroup {
	id := items[0].ID
	seen[id] = true
	rg := st.replyMap[id]
	if rg == nil {
		rg = &ReplyGroup{
			ID:        id,
			ItemsSig:  ui.NewSignalFunc(items, nil),
			hovered:   make(map[int]bool),
			focused:   make(map[int]bool),
			ActiveSig: ui.NewSignal(false),
		}
		st.replyMap[id] = rg
	} else if !slices.Equal(rg.ItemsSig.Peek(), items) {
		rg.ItemsSig.Set(items)
	}
	return rg
}

// ReplyText 拼接一次回复里的所有助手正文，同时返回最后一条的时间。
func ReplyText(items []*Item) (text string, at time.Time) {
	var texts []string
	for _, it := range items {
		if it.Kind == ItemAssistant && it.Text != "" {
			texts, at = append(texts, it.Text), it.At
		}
	}
	return strings.Join(texts, "\n\n"), at
}

// ReplySummary 判断回复是否含非空正文并返回最后一段非空正文的时间戳。
func ReplySummary(items []*Item) (hasText bool, at time.Time) {
	for _, it := range items {
		if it.Kind == ItemAssistant && it.Text != "" {
			hasText = true
			at = it.At
		}
	}
	return hasText, at
}

// ---- 工具解析与步骤摘要 ----

var toolVerbs = map[string][2]string{
	"shell":          {"已运行", "运行中"},
	"read":           {"已读取", "读取中"},
	"write":          {"已写入", "写入中"},
	"create":         {"已创建", "创建中"},
	"overwrite":      {"已覆盖", "覆盖中"},
	"edit":           {"已编辑", "编辑中"},
	"subagent":       {"已调度", "调度中"},
	"subagent_start": {"已启动", "启动中"},
	"subagent_send":  {"已续发", "续发中"},
	"subagent_stop":  {"已停止", "停止中"},
	"subagent_list":  {"已查询", "查询中"},
}

// SubagentDetailsOf 解析 subagent 工具调用对应的目标子会话与动作。
func SubagentDetailsOf(it *Item) (protocol.SubagentDetails, bool) {
	if it == nil || it.External || it.Tool != "subagent" {
		return protocol.SubagentDetails{}, false
	}
	var d protocol.SubagentDetails
	if len(it.Details) > 0 && json.Unmarshal(it.Details, &d) == nil && d.Action != "" {
		return d, true
	}
	if it.Args != "" {
		var args struct {
			Action      string `json:"action"`
			Description string `json:"description"`
			SubagentID  string `json:"subagent_id"`
		}
		if json.Unmarshal([]byte(it.Args), &args) == nil && args.Action != "" {
			return protocol.SubagentDetails{
				Action:    args.Action,
				SessionID: args.SubagentID,
				Title:     args.Description,
			}, true
		}
	}
	return protocol.SubagentDetails{}, false
}

var toolKindVerbs = map[protocol.ToolKind][2]string{
	protocol.ToolRead:    {"已读取", "读取中"},
	protocol.ToolEdit:    {"已编辑", "编辑中"},
	protocol.ToolDelete:  {"已删除", "删除中"},
	protocol.ToolMove:    {"已移动", "移动中"},
	protocol.ToolSearch:  {"已搜索", "搜索中"},
	protocol.ToolExecute: {"已运行", "运行中"},
	protocol.ToolThink:   {"已思考", "思考中"},
	protocol.ToolFetch:   {"已获取", "获取中"},
}

// ToolArgs 是内置工作区工具的结构化入参。
type ToolArgs struct {
	Command string `json:"command"`
	Path    string `json:"path"`
	Content string `json:"content"`
	Offset  int    `json:"offset"`
	Limit   int    `json:"limit"`
	Edits   []struct {
		OldText string `json:"oldText"`
		NewText string `json:"newText"`
	} `json:"edits"`
}

// CallView 缓存工具项解析出的结构化展示信息与延迟构造的编辑器/Diff 状态。
type CallView struct {
	Src            string
	Args           ToolArgs
	Edits          []EditDiff
	Starts         []int
	Overwrote      bool
	Old            *string
	Window         protocol.ReadDetails
	Added, Removed int
	Code           *editor.State
	Diffs          []*editor.DiffState
}

// IsBuiltinTool 报告该项是否属于内置工具。
func (it *Item) IsBuiltinTool() bool {
	if it.External {
		return false
	}
	_, ok := toolVerbs[it.Tool]
	return ok
}

// VerbKey 返回工具展示动词的索引键。
func (it *Item) VerbKey() string {
	switch it.Tool {
	case "write":
		if it.Done && !it.Failed {
			if it.View().Overwrote {
				return "overwrite"
			}
			return "create"
		}
	case "subagent":
		if d, ok := SubagentDetailsOf(it); ok {
			switch d.Action {
			case "start", "send", "stop", "list":
				return "subagent_" + d.Action
			}
		}
	}
	return it.Tool
}

// View 延迟解析工具入参、详情与增删行统计。
func (it *Item) View() *CallView {
	if it.Call != nil && it.Call.Src == it.Args {
		return it.Call
	}
	v := &CallView{Src: it.Args}
	if it.IsBuiltinTool() {
		if json.Unmarshal([]byte(it.Args), &v.Args) != nil {
			v.Args = ToolArgs{}
		}
		switch it.Tool {
		case "read":
			v.Window = decodeToolDetails[protocol.ReadDetails](it.Details)
		case "write":
			details := decodeToolDetails[protocol.WriteDetails](it.Details)
			v.Overwrote, v.Old = details.Overwrote, details.Old
			if v.Old != nil {
				v.Added, v.Removed = DiffLineStats(*v.Old, v.Args.Content)
			} else {
				v.Added = LineCount(v.Args.Content)
			}
		case "edit":
			for _, e := range v.Args.Edits {
				a, r := DiffLineStats(e.OldText, e.NewText)
				v.Added, v.Removed = v.Added+a, v.Removed+r
			}
			v.Starts = decodeToolDetails[protocol.EditDetails](it.Details).Starts
		}
	} else {
		for _, td := range it.ToolDiffs {
			oldText := ""
			if td.OldText != nil {
				oldText = *td.OldText
			}
			a, r := DiffLineStats(oldText, td.NewText)
			v.Added, v.Removed = v.Added+a, v.Removed+r
		}
	}
	it.Call = v
	return v
}

func decodeToolDetails[T any](raw jsontext.Value) (v T) {
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &v)
	}
	return v
}

// EnsureEdits 仅在用户展开内置 edit 卡片时生成行级补丁。
func (v *CallView) EnsureEdits() {
	if v.Edits != nil || len(v.Args.Edits) == 0 {
		return
	}
	v.Edits = make([]EditDiff, 0, len(v.Args.Edits))
	for _, e := range v.Args.Edits {
		v.Edits = append(v.Edits, DiffEdit(e.OldText, e.NewText))
	}
}

// EnsureToolDiffs 延迟构造外部工具的 DiffState 列表。
func (v *CallView) EnsureToolDiffs(it *Item, font editor.Font) {
	if v.Diffs != nil || len(it.ToolDiffs) == 0 {
		return
	}
	v.Diffs = make([]*editor.DiffState, 0, len(it.ToolDiffs))
	for _, td := range it.ToolDiffs {
		oldText := ""
		if td.OldText != nil {
			oldText = *td.OldText
		}
		v.Diffs = append(v.Diffs, FileDiff(td.Path, oldText, td.NewText, font))
	}
}

// Stats 返回工具调用的增删行统计。
func (it *Item) Stats() (added, removed int) {
	v := it.View()
	if it.Failed || it.VerbKey() == "overwrite" && v.Old == nil {
		return 0, 0
	}
	return v.Added, v.Removed
}

// ToolTitle 返回工具步骤的动词、简短主题与完整悬停提示。
func (it *Item) ToolTitle() (verb, subject, tip string) {
	v := it.View()
	if !it.IsBuiltinTool() {
		verbs, hasKind := toolKindVerbs[it.ToolKind]
		if !hasKind {
			verbs = [2]string{"已调用", "调用中"}
		}
		verb = verbs[0]
		if !it.Done {
			verb = verbs[1]
		}
		if it.TitleText != "" {
			return verb, Truncate(it.TitleText, 64), it.TitleText
		}
		return verb, it.Tool, it.Tool
	}
	verbs := toolVerbs[it.VerbKey()]
	verb = verbs[0]
	if !it.Done {
		verb = verbs[1]
	}
	switch it.Tool {
	case "shell":
		if cmd := strings.TrimSpace(v.Args.Command); cmd != "" {
			firstLine, _, _ := strings.Cut(cmd, "\n")
			subject, tip = Truncate(firstLine, 48), cmd
		}
	case "read", "write", "edit":
		if v.Args.Path != "" {
			subject, tip = filepath.Base(v.Args.Path), v.Args.Path
		}
	case "subagent":
		if d, ok := SubagentDetailsOf(it); ok {
			if d.Action == "list" {
				subject = "子代理列表"
			} else {
				subject = cmp.Or(d.Title, "子代理")
			}
			tip = subject
		}
	}
	return verb, subject, tip
}

// ThinkingLabel 格式化思考步骤的折叠摘要与耗时。
func ThinkingLabel(it *Item) string {
	var d time.Duration
	if !it.StartedAt.IsZero() {
		if it.EndedAt.IsZero() || !it.Done {
			d = max(0, time.Since(it.StartedAt))
		} else {
			d = max(0, it.EndedAt.Sub(it.StartedAt))
		}
	}
	hasElapsed := int(d.Seconds()) > 0
	if !it.Done {
		if hasElapsed {
			return "思考中 " + RunTime(d)
		}
		return "思考中"
	}
	if hasElapsed {
		return "已思考 " + RunTime(d)
	}
	return "已思考"
}

const (
	thinkingKey = "thinking"
	otherKey    = "other"
)

type stepTally struct {
	key     string
	n       int
	running bool
	failed  int
	files   []string
}

func stepGroupKey(it *Item) string {
	if it.Kind == ItemThinking {
		return thinkingKey
	}
	if it.External {
		return otherKey
	}
	key := it.VerbKey()
	if _, known := toolVerbs[key]; !known {
		return otherKey
	}
	return key
}

func (g stepTally) phrase() string {
	verbs := toolVerbs[g.key]
	verb := verbs[0]
	if g.running {
		verb = verbs[1]
	}
	var out string
	switch {
	case g.key == thinkingKey && g.running:
		return "思考中"
	case g.key == thinkingKey:
		return "已思考"
	case g.key == otherKey && g.running:
		out = fmt.Sprintf("调用中 %d 个工具", g.n)
	case g.key == otherKey:
		out = fmt.Sprintf("已调用 %d 个工具", g.n)
	case g.key == "shell":
		out = fmt.Sprintf("%s %d 个命令", verb, g.n)
	case g.key == "subagent_list" && g.running && g.n == 1:
		out = "查询子代理列表中"
	case g.key == "subagent_list" && g.n == 1:
		out = "已查询子代理列表"
	case g.key == "subagent_list":
		out = fmt.Sprintf("%s %d 次子代理列表", verb, g.n)
	case g.key == "subagent" || g.key == "subagent_start" ||
		g.key == "subagent_send" || g.key == "subagent_stop":
		out = fmt.Sprintf("%s %d 个子代理", verb, g.n)
	case len(g.files) == 1:
		out = verb + " " + filepath.Base(g.files[0])
	default:
		out = fmt.Sprintf("%s %d 个文件", verb, max(len(g.files), g.n))
	}
	if g.failed > 0 {
		out += fmt.Sprintf("（%d 个失败）", g.failed)
	}
	return out
}

// GroupSummary 汇总步骤组的自然语言摘要与累计增删行数。
func GroupSummary(items []*Item, running map[string]bool) (label string, added, removed int) {
	var tallies []stepTally
	for _, it := range items {
		a, r := it.Stats()
		added, removed = added+a, removed+r
		key := stepGroupKey(it)
		i := slices.IndexFunc(tallies, func(g stepTally) bool { return g.key == key })
		if i < 0 {
			tallies = append(tallies, stepTally{key: key, running: running[key]})
			i = len(tallies) - 1
		}
		g := &tallies[i]
		g.n++
		if it.Failed {
			g.failed++
		}
		if it.IsBuiltinTool() {
			if path := it.View().Args.Path; path != "" && !slices.Contains(g.files, path) {
				g.files = append(g.files, path)
			}
		}
	}
	phrases := make([]string, len(tallies))
	for i, g := range tallies {
		phrases[i] = g.phrase()
	}
	return strings.Join(phrases, "，"), added, removed
}

// ToolLocationLabel 返回内置工具的文件路径与行号区间展示文案。
func ToolLocationLabel(cwd, tool string, v *CallView) string {
	path := RelOrAbs(cwd, v.Args.Path)
	w := v.Window
	if tool == "read" && w.Start >= 1 && w.End >= w.Start && (w.Start > 1 || w.End < w.Total) {
		path += fmt.Sprintf(":%d", w.Start)
		if w.End > w.Start {
			path += fmt.Sprintf("-%d", w.End)
		}
	}
	return path
}

// ResolveToolPath 解析工具相对路径。
func ResolveToolPath(cwd, path string) string {
	if !filepath.IsAbs(path) && cwd != "" {
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

// ToolPathLabel 格式化带可选行号的工具路径标签。
func ToolPathLabel(cwd, path string, line int) string {
	label := RelOrAbs(cwd, path)
	if line > 0 {
		return fmt.Sprintf("%s:%d", label, line)
	}
	return label
}

// AcceptsRunState 报告新收到的运行态更新版本是否应覆盖当前运行态。
func AcceptsRunState(cur, next protocol.RunStateUpdate) bool {
	return next.Version > cur.Version || next.Version == 0 && cur.Version == 0
}

// ApplyPlan 将单条 PlanUpdate 合入计划列表，并在全部计划移除后返回清空的切片。
func ApplyPlan(plans []protocol.PlanState, u protocol.PlanUpdate) []protocol.PlanState {
	match := func(p protocol.PlanState) bool { return p.ID == u.Plan.ID }
	if u.Removed {
		return slices.DeleteFunc(plans, match)
	}
	if i := slices.IndexFunc(plans, match); i >= 0 {
		plans[i] = u.Plan
		return plans
	}
	return append(plans, u.Plan)
}

// RefreshToolThemes 在配色或代码字体变化后同步对话流中已展开工具的代码块与 Diff 主题。
func RefreshToolThemes(st *Stream, theme *editor.Theme, font *editor.Font) {
	if st == nil {
		return
	}
	for _, it := range st.Items {
		if it.Call == nil {
			continue
		}
		if it.Call.Code != nil {
			it.Call.Code.Theme = theme
			if font != nil {
				it.Call.Code.Font = *font
			}
			it.Call.Code.Refresh()
		}
		for _, d := range it.Call.Diffs {
			d.Theme = theme
			if font != nil {
				d.Font = *font
			}
			d.Refresh()
		}
	}
}
