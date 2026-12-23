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

// sidePromptPreamble 注入在首条旁白用户消息之前，约束模型优先直接作答且严禁写操作。
const sidePromptPreamble = "【只读旁白说明】这是与主会话并行的临时旁白对话，不会写入主对话历史。" +
	"请优先直接基于已有上下文回答，尽量不调用工具；仅在必须核实上下文未覆盖的代码或历史事实时，" +
	"才使用只读方式查询；严禁修改任何文件、写入磁盘或更改工作区与 Git 状态。"

// sideChat 保存单个会话内存中的旁白状态，与主会话并行运行且不落盘。
type sideChat struct {
	gen      uint64
	hasBase  bool
	base     []agent.Message
	messages []agent.Message
	history  []protocol.Update
	turn     *turn
	runState protocol.RunStateUpdate
	runMu    sync.Mutex
}

// sendSidePrompt 在会话的只读旁白中启动一轮并行对话。
func (s *session) sendSidePrompt(blocks []protocol.ContentBlock) error {
	if strings.TrimSpace(agent.TextOf(userMessage(blocks).Content)) == "" {
		return errors.New("请输入旁白内容")
	}
	s.mu.Lock()
	switch {
	case s.runState.Invalidated:
		s.mu.Unlock()
		return protocol.ErrNotFound
	case s.side.turn != nil || (s.busy != nil && s.busy.turn == nil):
		s.mu.Unlock()
		return protocol.ErrBusy
	}
	ctx, cancel := context.WithCancel(s.core.ctx)
	t := &turn{
		id: s.core.versions.Add(1), kind: protocol.RunConversation,
		since: time.Now(), ctx: ctx, cancel: cancel,
	}
	s.side.turn = t
	gen := s.side.gen
	s.mu.Unlock()

	displayUser, err := s.prepareSidePrompt(t, blocks)
	if err != nil {
		s.abortSideTurn(t)
		return err
	}
	in, modelUser, ok := s.activateSideTurn(t, gen, displayUser)
	if !ok {
		s.abortSideTurn(t)
		return context.Canceled
	}
	s.core.working.Go(func() { s.runSideTurn(t, gen, in, modelUser, displayUser) })
	return nil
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
		return agent.UserMessage{}, err
	}
	s.mu.Lock()
	acceptsImages := s.model.Images
	s.mu.Unlock()

	displayUser, err := s.prepareUserPrompt(blocks, !acceptsImages)
	if err == nil {
		err = t.ctx.Err()
	}
	return displayUser, err
}

// activateSideTurn 在同一临界区内校验代次、冻结主会话上下文快照并发布运行态。
func (s *session) activateSideTurn(
	t *turn, gen uint64, displayUser agent.UserMessage,
) (agent.Input, agent.UserMessage, bool) {
	s.side.runMu.Lock()
	defer s.side.runMu.Unlock()

	s.mu.Lock()
	if s.side.gen != gen || s.side.turn != t || s.runState.Invalidated || t.ctx.Err() != nil {
		s.mu.Unlock()
		return agent.Input{}, agent.UserMessage{}, false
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
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()

	modelUser := displayUser
	if firstSide {
		modelUser.Content = append(
			[]agent.Content{agent.TextContent{Text: sidePromptPreamble}},
			displayUser.Content...,
		)
	}
	s.deliverSide(subs, state)
	return in, modelUser, true
}

// sideTools 原样保留主会话工具声明以命中提示词缓存，仅在执行层白名单放行只读工具与 shell。
func sideTools(list []agent.Tool) []agent.Tool {
	out := slices.Clone(list)
	for i := range out {
		if out[i].ReadOnly || out[i].Name == "shell" {
			continue
		}
		out[i].Execute = func(
			context.Context, string, jsontext.Value,
		) (agent.ToolResult, error) {
			return agent.ToolResult{}, errors.New("当前是只读旁白，禁止修改文件")
		}
	}
	return out
}

func (s *session) runSideTurn(
	t *turn, gen uint64, in agent.Input, modelUser, displayUser agent.UserMessage,
) {
	defer s.core.unloadIfIdle(s)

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

// commitAndBroadcastSide 在同一锁边界写入旁白历史并拍下订阅者，避免与 OpenSession 重复投递。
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
	s.side.history = append(s.side.history, updates...)
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()

	s.deliverSide(subs, updates...)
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
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()
	s.deliverSide(subs, state)
}

func (s *session) cancelSideTurn(id uint64) {
	s.mu.Lock()
	if s.side.turn != nil && (id == 0 || s.side.turn.id == id) {
		s.side.turn.cancel()
	}
	s.mu.Unlock()
}

// invalidateSideChatLocked 在主会话删除或失效摘除时中止在途旁白；调用方持有 s.mu。
func (s *session) invalidateSideChatLocked() {
	s.side.gen++
	if s.side.turn != nil {
		s.side.turn.cancel()
		s.side.turn = nil
	}
}

func (s *session) clearSideChat() {
	s.side.runMu.Lock()
	defer s.side.runMu.Unlock()
	s.mu.Lock()
	s.side.gen++
	if s.side.turn != nil {
		s.side.turn.cancel()
		s.side.turn = nil
	}
	s.side.hasBase = false
	s.side.base = nil
	s.side.messages = nil
	s.side.history = nil
	s.side.runState = protocol.RunStateUpdate{Version: s.core.versions.Add(1)}
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()
	s.deliverRaw(subs, protocol.SideChatUpdate{Cleared: true})
}

func (s *session) sideStateLocked() protocol.SideChatState {
	return protocol.SideChatState{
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
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()
	s.deliverSide(subs, updates...)
}

func (s *session) deliverSide(subs []*conn, updates ...protocol.Update) {
	if len(updates) == 0 {
		return
	}
	wrapped := make([]protocol.Update, len(updates))
	for i, u := range updates {
		wrapped[i] = protocol.SideChatUpdate{Update: u}
	}
	s.deliverRaw(subs, wrapped...)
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
