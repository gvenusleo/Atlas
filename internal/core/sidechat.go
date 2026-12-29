package core

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// sideMaxRequests 限制单轮旁白最多请求模型的次数，避免旁白演变成失控的长循环。
const sideMaxRequests = 15

// sideMaxHistoryBytes 限制单个会话在内存中保留的旁白回放历史体积上限，
// 避免长对话或大段工具输出无限增长，并保证远程 OpenSession 单帧远低于 WS 读限。
const sideMaxHistoryBytes = 4 << 20

// sidePromptPreamble 注入在首条旁白用户消息之前，约束模型优先直接作答且严禁写操作。
const sidePromptPreamble = "【只读旁白说明】这是与主会话并行的临时旁白对话，不会写入主对话历史。" +
	"请优先直接基于已有上下文回答，尽量不调用工具；仅在必须核实上下文未覆盖的代码或历史事实时，" +
	"才使用只读方式查询；严禁修改任何文件、写入磁盘、调度子代理或更改工作区与 Git 状态。"

// sideChat 保存单个会话内存中的旁白状态，与主会话并行运行且不落盘。
type sideChat struct {
	gen          uint64
	seq          uint64
	active       int // 尚未退出的 runSideTurn 协程数，避免 ClearSideChat 后重入或提前卸载
	hasBase      bool
	base         []agent.Message
	messages     []agent.Message
	history      []protocol.Update
	historyBytes int
	turn         *turn
	runState     protocol.RunStateUpdate
	runMu        sync.Mutex
}

// sendSidePrompt 在会话的只读旁白中启动一轮并行对话。
func (s *session) sendSidePrompt(blocks []protocol.ContentBlock) (protocol.RunStateUpdate, error) {
	for _, b := range blocks {
		if b.Type == protocol.ContentImage {
			return protocol.RunStateUpdate{}, errors.New("旁白暂不支持图片")
		}
	}
	if strings.TrimSpace(agent.TextOf(userMessage(blocks).Content)) == "" {
		return protocol.RunStateUpdate{}, errors.New("请输入旁白内容")
	}
	s.mu.Lock()
	switch {
	case s.runState.Invalidated:
		s.mu.Unlock()
		return protocol.RunStateUpdate{}, protocol.ErrNotFound
	case s.side.turn != nil || s.side.active > 0 || (s.busy != nil && s.busy.turn == nil):
		s.mu.Unlock()
		return protocol.RunStateUpdate{}, protocol.ErrBusy
	}
	ctx, cancel := context.WithCancel(s.core.ctx)
	t := &turn{
		id: s.core.versions.Add(1), kind: protocol.RunConversation,
		since: time.Now(), ctx: ctx, cancel: cancel,
	}
	s.side.turn = t
	if s.side.gen == 0 {
		s.side.gen = 1
	}
	gen := s.side.gen
	s.mu.Unlock()

	displayUser, err := s.prepareSidePrompt(t, blocks)
	if err != nil {
		s.abortSideTurn(t)
		return protocol.RunStateUpdate{}, err
	}
	in, modelUser, state, ok := s.activateSideTurn(t, gen, displayUser)
	if !ok {
		s.abortSideTurn(t)
		s.mu.Lock()
		invalidated := s.runState.Invalidated
		s.mu.Unlock()
		if invalidated {
			return protocol.RunStateUpdate{}, protocol.ErrNotFound
		}
		return protocol.RunStateUpdate{}, errors.New("旁白请求已取消")
	}
	s.core.working.Go(func() { s.runSideTurn(t, gen, in, modelUser, displayUser) })
	return state, nil
}

func (s *session) abortSideTurn(t *turn) {
	t.cancel()
	s.mu.Lock()
	if s.side.turn == t {
		s.side.turn = nil
	}
	s.mu.Unlock()
	s.core.unloadIfIdle(s)
}

func (s *session) prepareSidePrompt(
	t *turn, blocks []protocol.ContentBlock,
) (agent.UserMessage, error) {
	if err := checkCwd(s.cwd); err != nil {
		return agent.UserMessage{}, err
	}
	if err := s.ensureModel(t.ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return agent.UserMessage{}, errors.New("旁白请求已取消")
		}
		return agent.UserMessage{}, err
	}
	s.mu.Lock()
	acceptsImages := s.model.Images
	s.mu.Unlock()

	displayUser, err := s.prepareUserPrompt(blocks, !acceptsImages)
	if err == nil && t.ctx.Err() != nil {
		err = errors.New("旁白请求已取消")
	}
	return displayUser, err
}

// activateSideTurn 在同一临界区内校验代次、冻结主会话上下文快照并发布运行态。
func (s *session) activateSideTurn(
	t *turn, gen uint64, displayUser agent.UserMessage,
) (agent.Input, agent.UserMessage, protocol.RunStateUpdate, bool) {
	s.side.runMu.Lock()
	defer s.side.runMu.Unlock()

	s.mu.Lock()
	if s.side.gen != gen || s.side.turn != t || s.runState.Invalidated || t.ctx.Err() != nil {
		s.mu.Unlock()
		return agent.Input{}, agent.UserMessage{}, protocol.RunStateUpdate{}, false
	}
	if !s.side.hasBase {
		s.side.base = slices.Clone(s.messages)
		s.side.hasBase = true
	}
	firstSide := len(s.side.messages) == 0
	msgs := make([]agent.Message, 0, len(s.side.base)+len(s.side.messages))
	msgs = append(msgs, s.side.base...)
	msgs = append(msgs, s.side.messages...)
	in := agent.Input{
		Model:                     s.model,
		Thinking:                  s.thinking,
		SystemPrompt:              s.systemPrompt,
		Tools:                     sideTools(s.tools),
		Messages:                  msgs,
		MaxRequests:               sideMaxRequests,
		CacheTTL:                  s.cacheTTL,
		DisableContextMaintenance: true,
	}
	state := protocol.RunStateUpdate{
		Version: s.core.versions.Add(1),
		Running: true,
		RunID:   t.id,
		Kind:    t.kind,
		Since:   t.since,
	}
	s.side.runState = state
	s.side.active++
	wrapped := s.wrapSideLocked(gen, state)
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()

	modelUser := displayUser
	if firstSide {
		modelUser.Content = append(
			[]agent.Content{agent.TextContent{Text: sidePromptPreamble}},
			displayUser.Content...,
		)
	}
	s.deliverRaw(subs, wrapped...)
	return in, modelUser, state, true
}

// sideTools 原样保留主会话工具声明以命中提示词缓存，仅在执行层白名单放行只读工具与 shell。
func sideTools(list []agent.Tool) []agent.Tool {
	out := slices.Clone(list)
	for i := range out {
		if out[i].ReadOnly || out[i].Name == "shell" {
			continue
		}
		name := out[i].Name
		out[i].Execute = func(
			context.Context, string, jsontext.Value,
		) (agent.ToolResult, error) {
			if name == "subagent" {
				return agent.ToolResult{}, errors.New("当前是只读旁白，不能调度子代理")
			}
			return agent.ToolResult{},
				errors.New("当前是只读旁白，禁止修改文件；请勿通过 shell 执行写入或变更操作")
		}
	}
	return out
}

func (s *session) runSideTurn(
	t *turn, gen uint64, in agent.Input, modelUser, displayUser agent.UserMessage,
) {
	defer func() {
		s.mu.Lock()
		s.side.active--
		s.mu.Unlock()
		s.core.unloadIfIdle(s)
	}()

	limited := false
	firstUser := true
	tr := &translator{s: s}
	emit := func(e agent.Event) {
		limited = limited || e.Type == agent.EventLimit
		if e.Type == agent.EventMessageEnd {
			stored, visible := e.Message, e.Message
			if firstUser {
				if _, ok := e.Message.(agent.UserMessage); ok {
					firstUser = false
					visible = displayUser
				}
			}
			updates := tr.event(agent.Event{Type: e.Type, Message: visible}, 0)
			s.commitAndBroadcastSide(gen, stored, updates)
			return
		}
		if !s.sideGenMatches(gen) {
			return
		}
		s.broadcastSideGen(gen, tr.event(e, 0)...)
	}

	messages, crashed := s.guarded(func() []agent.Message {
		defer func() { s.broadcastSideGen(gen, tr.finish()...) }()
		return agent.Run(t.ctx, in, modelUser, emit)
	})
	state := turnResult(t, messages, limited, nil, crashed)
	// 旁白异常不使主会话失效。
	state.Invalidated = false
	s.finishSideTurn(t, gen, state)
}

// commitAndBroadcastSide 在同一锁边界写入旁白历史、推进水位并拍下订阅者，避免与 OpenSession 重复投递。
func (s *session) commitAndBroadcastSide(
	gen uint64, stored agent.Message, updates []protocol.Update,
) {
	s.side.runMu.Lock()
	defer s.side.runMu.Unlock()

	s.mu.Lock()
	if s.side.gen != gen {
		s.mu.Unlock()
		return
	}
	s.side.messages = agent.Fold(s.side.messages, stored)
	s.appendSideHistoryLocked(updates)
	wrapped := s.wrapSideLocked(gen, updates...)
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()

	s.deliverRaw(subs, wrapped...)
}

func (s *session) sideGenMatches(gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.side.gen == gen
}

func (s *session) finishSideTurn(t *turn, gen uint64, state protocol.RunStateUpdate) {
	s.side.runMu.Lock()
	defer s.side.runMu.Unlock()
	s.mu.Lock()
	canceled := t.ctx.Err() != nil
	t.cancel()
	if s.side.gen != gen || s.side.turn != t {
		s.mu.Unlock()
		return
	}
	if canceled && state.Error == "" {
		state.StopReason = protocol.StopCancelled
	}
	s.side.turn = nil
	state.Version = s.core.versions.Add(1)
	s.side.runState = state
	wrapped := s.wrapSideLocked(gen, state)
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()
	s.deliverRaw(subs, wrapped...)
}

func (s *session) cancelSideTurn(id uint64) {
	s.mu.Lock()
	if s.side.turn != nil && (id == 0 || s.side.turn.id == id) {
		s.side.turn.cancel()
	}
	s.mu.Unlock()
}

// invalidateSideChatLocked 在主会话删除或失效摘除时中止在途旁白；调用方持有 s.mu。
// 若旁白当时处于运行态，返回需在释放 s.mu 后推送给订阅者的终态通知，避免客户端永久卡在运行中。
func (s *session) invalidateSideChatLocked() ([]*conn, *protocol.SideChatUpdate) {
	s.side.gen++
	s.side.seq = 0
	wasRunning := s.side.runState.Running || s.side.turn != nil
	var prevID uint64
	if s.side.turn != nil {
		prevID = s.side.turn.id
		s.side.turn.cancel()
		s.side.turn = nil
	} else if s.side.runState.Running {
		prevID = s.side.runState.RunID
	}
	if !wasRunning {
		return nil, nil
	}
	state := protocol.RunStateUpdate{
		Version:       s.core.versions.Add(1),
		Running:       false,
		PreviousRunID: prevID,
		StopReason:    protocol.StopCancelled,
	}
	s.side.runState = state
	s.side.seq = 1
	u := protocol.SideChatUpdate{Gen: s.side.gen, Seq: s.side.seq, Update: state}
	return slices.Clone(s.subscribers), &u
}

func (s *session) clearSideChat() {
	s.side.runMu.Lock()
	defer s.side.runMu.Unlock()
	s.mu.Lock()
	s.side.gen++
	s.side.seq = 1
	gen := s.side.gen
	if s.side.turn != nil {
		s.side.turn.cancel()
		s.side.turn = nil
	}
	s.side.hasBase = false
	s.side.base = nil
	s.side.messages = nil
	s.side.history = nil
	s.side.historyBytes = 0
	s.side.runState = protocol.RunStateUpdate{Version: s.core.versions.Add(1)}
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()
	s.deliverRaw(subs, protocol.SideChatUpdate{Gen: gen, Seq: 1, Cleared: true})
}

func (s *session) sideStateLocked() protocol.SideChatState {
	gen := s.side.gen
	if gen == 0 {
		gen = 1
	}
	return protocol.SideChatState{
		Gen:     gen,
		Seq:     s.side.seq,
		Updates: slices.Clone(s.side.history),
		Run:     s.side.runState,
	}
}

func (s *session) broadcastSideGen(gen uint64, updates ...protocol.Update) {
	if len(updates) == 0 {
		return
	}
	s.side.runMu.Lock()
	defer s.side.runMu.Unlock()
	s.mu.Lock()
	if s.side.gen != gen {
		s.mu.Unlock()
		return
	}
	wrapped := s.wrapSideLocked(gen, updates...)
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()
	s.deliverRaw(subs, wrapped...)
}

// wrapSideLocked 为同代旁白更新依次分配单调序号水位；调用方持有 s.mu。
func (s *session) wrapSideLocked(gen uint64, updates ...protocol.Update) []protocol.Update {
	if len(updates) == 0 {
		return nil
	}
	wrapped := make([]protocol.Update, len(updates))
	for i, u := range updates {
		s.side.seq++
		wrapped[i] = protocol.SideChatUpdate{Gen: gen, Seq: s.side.seq, Update: u}
	}
	return wrapped
}

// appendSideHistoryLocked 追加旁白回放记录并在超过体积上限时优先按最早完整轮次裁剪；
// 若仅剩单轮仍超限，保留首条用户提问并从其后最旧的中间步骤开始裁剪。调用方持有 s.mu。
func (s *session) appendSideHistoryLocked(updates []protocol.Update) {
	for _, u := range updates {
		s.side.history = append(s.side.history, u)
		s.side.historyBytes += sideUpdateBytes(u)
	}
	for s.side.historyBytes > sideMaxHistoryBytes && len(s.side.history) > 1 {
		if cut := nextSideUserIndex(s.side.history, 1); cut > 0 {
			for _, dropped := range s.side.history[:cut] {
				s.side.historyBytes -= sideUpdateBytes(dropped)
			}
			s.side.history = slices.Clone(s.side.history[cut:])
			continue
		}
		// 单轮内超限时保留 index 0 的用户提问，从紧随其后的最旧步骤裁剪。
		if len(s.side.history) <= 2 {
			break
		}
		s.side.historyBytes -= sideUpdateBytes(s.side.history[1])
		s.side.history = slices.Delete(s.side.history, 1, 2)
	}
	if s.side.historyBytes < 0 {
		s.side.historyBytes = 0
	}
}

func nextSideUserIndex(list []protocol.Update, from int) int {
	for i := from; i < len(list); i++ {
		if _, ok := list[i].(protocol.UserMessageChunk); ok {
			return i
		}
	}
	return -1
}

func sideUpdateBytes(u protocol.Update) int {
	const baseOverhead = 128
	switch v := u.(type) {
	case protocol.UserMessageChunk:
		return baseOverhead + len(v.Content.Text) + len(v.Content.Data)
	case protocol.AgentMessageChunk:
		return baseOverhead + len(v.Content.Text) + len(v.Content.Data)
	case protocol.AgentThoughtChunk:
		return baseOverhead + len(v.Content.Text)
	case protocol.AssistantMessageSaved:
		n := baseOverhead
		for _, sub := range v.Updates {
			n += sideUpdateBytes(sub)
		}
		return n
	case protocol.ToolCall:
		return baseOverhead + len(v.RawInput) + len(v.Title)
	case protocol.ToolCallUpdate:
		n := baseOverhead + len(v.InputDelta) + len(v.RawOutput)
		for _, c := range v.Content {
			n += len(c.Content.Text) + len(c.Content.Data)
			if c.Diff != nil {
				n += len(c.Diff.NewText)
				if c.Diff.OldText != nil {
					n += len(*c.Diff.OldText)
				}
			}
		}
		return n
	case protocol.Notice:
		return baseOverhead + len(v.Title)
	default:
		return baseOverhead
	}
}

func (s *session) deliverRaw(subs []*conn, updates ...protocol.Update) {
	for _, u := range updates {
		n := protocol.Notification{SessionID: s.id, Epoch: s.epoch, Update: u}
		for _, cn := range subs {
			if cn.sub != nil {
				cn.sub.Receive(n)
			}
		}
	}
}
