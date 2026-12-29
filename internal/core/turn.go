package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/skills"
	"github.com/gvenusleo/atlas/internal/store"
)

// saveTimeout 限制单条消息的保存耗时；保存不受取消影响。
const saveTimeout = 5 * time.Second

// maxRequests 是一轮最多请求模型的次数：模型反复调用失败的工具时，由它拦住失控的循环。
const maxRequests = 200

// titleRunes 是自动生成的会话标题的最大字数。
const titleRunes = 30

type turn struct {
	id             uint64
	kind           protocol.RunKind
	since          time.Time
	ctx            context.Context
	cancel         context.CancelFunc
	accepting      bool // 由会话锁保护
	queued         protocol.QueuedPrompt
	pendingSubIDs  []uint64 // 本轮已领取但尚未写库的子代理结果通知 ID，由会话锁保护
	droppedPrompts []string // 子代理异常结束时作废的未发送插队指令
	onEvent        func(agent.Event)
	onFinish       func(protocol.RunStateUpdate, []agent.Message, []string)
}

func (s *session) sendPrompt(req protocol.SendPromptRequest) error {
	switch req.Delivery {
	case protocol.PromptInTurn, protocol.PromptNextTurn:
		return s.enqueuePrompt(req)
	case "":
		return s.startTurn(req.Prompt)
	default:
		return fmt.Errorf("不认识的消息投递方式 %q", req.Delivery)
	}
}

func promptKind(blocks []protocol.ContentBlock) (protocol.RunKind, error) {
	trimmed := strings.TrimSpace(agent.TextOf(userMessage(blocks).Content))
	if trimmed == "" {
		return "", errors.New("请输入消息或添加图片")
	}
	if trimmed == "/compact" {
		return protocol.RunCompaction, nil
	}
	return protocol.RunConversation, nil
}

func (s *session) startTurn(blocks []protocol.ContentBlock) error {
	kind, err := promptKind(blocks)
	if err != nil {
		return err
	}
	s.mu.Lock()
	switch {
	case s.runState.Invalidated:
		s.mu.Unlock()
		return protocol.ErrNotFound
	case s.busy != nil:
		s.mu.Unlock()
		return protocol.ErrBusy
	}
	t := s.reserveTurn(kind)
	s.mu.Unlock()
	in, user, err := s.prepareTurn(t, blocks)
	if err != nil {
		t.cancel()
		s.mu.Lock()
		s.busy = nil
		paused := s.scheduleSubagentWakeLocked()
		if paused {
			s.markSubagentMetaDirtyLocked()
		}
		s.mu.Unlock()
		if paused {
			s.publishSubagentDirty()
		}
		s.core.unloadIfIdle(s)
		return err
	}
	s.mu.Lock()
	initial, subChanged := s.consumePendingSubagentsLocked(t, kind, user)
	s.mu.Unlock()
	// 客户端收到受理响应后即可发下一条消息，此前须公布本轮的标识；
	// 先推 RunStateUpdate 再推 SubagentUpdate，避免前端在衔接期误判为空闲而重置连续计时。
	s.publishTurnStart(t)
	if subChanged {
		s.publishSubagentDirty()
	}
	s.core.working.Go(func() { s.runTurns(t, in, initial) })
	return nil
}

// reserveTurn 在会话锁内完成占用。运行随会话而非请求取消，交接时可直接换成下一轮。
func (s *session) reserveTurn(kind protocol.RunKind) *turn {
	ctx, cancel := context.WithCancel(s.core.ctx)
	t := &turn{id: s.core.versions.Add(1), kind: kind, since: time.Now(), ctx: ctx, cancel: cancel}
	s.busy = &busy{turn: t}
	return t
}

func (s *session) prepareTurn(
	t *turn, blocks []protocol.ContentBlock,
) (agent.Input, agent.UserMessage, error) {
	if err := checkCwd(s.cwd); err != nil {
		return agent.Input{}, agent.UserMessage{}, err
	}
	if err := s.ensureModel(t.ctx); err != nil {
		return agent.Input{}, agent.UserMessage{}, err
	}
	s.mu.Lock()
	in := agent.Input{
		Model: s.model, Thinking: s.thinking, SystemPrompt: s.systemPrompt,
		Tools: s.tools, Messages: s.messages, MaxRequests: maxRequests,
		CacheTTL: s.cacheTTL, ReadModel: s.readModel,
		CompactionRange: s.compactionRange,
	}
	s.mu.Unlock()
	if t.kind == protocol.RunCompaction {
		if t.ctx.Err() != nil {
			return agent.Input{}, agent.UserMessage{}, t.ctx.Err()
		}
		if !agent.Compactable(in.Messages, in.Model.ContextWindow) {
			return agent.Input{}, agent.UserMessage{}, protocol.ErrNothingToCompact
		}
		return in, agent.UserMessage{}, nil
	}
	user, err := s.prepareUserPrompt(blocks, !in.Model.Images)
	if err == nil {
		err = t.ctx.Err()
	}
	return in, user, err
}

func (s *session) prepareUserPrompt(
	blocks []protocol.ContentBlock, checkImages bool,
) (agent.UserMessage, error) {
	if checkImages {
		for _, block := range blocks {
			if block.Type == protocol.ContentImage {
				return agent.UserMessage{}, errors.New("当前模型不接受图片")
			}
		}
	}
	user := userMessage(blocks)
	return withSkills(user, skills.Invoked(s.skills, agent.TextOf(user.Content)))
}

// runTurns 串行交接已预留的轮次。下一轮的预检失败时，队首仍留在队列中。
func (s *session) runTurns(t *turn, in agent.Input, initial []agent.Message) {
	defer s.core.unloadIfIdle(s)
	for t != nil {
		if t.queued.ID != 0 {
			var user agent.UserMessage
			var err error
			in, user, err = s.prepareTurn(t, t.queued.Prompt)
			if err != nil {
				if errors.Is(err, protocol.ErrNothingToCompact) {
					s.broadcast(s.promptSaved(t.queued.ID))
				}
				s.finishTurn(t, turnResult(t, nil, false, err, nil))
				return
			}
			s.mu.Lock()
			var subChanged bool
			initial, subChanged = s.consumePendingSubagentsLocked(t, t.kind, user)
			s.mu.Unlock()
			if subChanged {
				s.publishSubagentDirty()
			}
		}
		state, msgs := s.runTurn(t, in, initial)
		onFinish := t.onFinish
		next := s.finishTurn(t, state)
		if onFinish != nil {
			onFinish(state, msgs, t.droppedPrompts)
		}
		t = next
	}
}

func (s *session) publishTurnStart(t *turn) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	s.mu.Lock()
	state := s.activateTurn(t, protocol.RunStateUpdate{})
	s.mu.Unlock()
	s.publishRun(state)
}

// 调用方持有 runMu。先记录结果，再通知各连接，保证收到结束通知即可读取新快照。
func (s *session) publishRun(state protocol.RunStateUpdate) {
	if s.sessionType == protocol.SessionInteractive && s.isSaved() {
		if s.organizer != nil {
			s.organizer.RecordSessionRun(s.id, state)
		}
		s.mu.Lock()
		stillActive := !state.Invalidated && s.hasRunningSubagentLocked()
		s.mu.Unlock()
		if state.Running && state.PreviousRunID == 0 || !state.Running && !stillActive {
			s.broadcastListUpdate(new(state.Running))
		}
	}
	s.broadcast(state)
}

// activateTurn 的调用方持有会话锁。预留下轮时同时更新状态，取消与提交看到同一个目标。
func (s *session) activateTurn(t *turn, previous protocol.RunStateUpdate) protocol.RunStateUpdate {
	t.accepting = true
	s.runState = protocol.RunStateUpdate{Version: s.core.versions.Add(1), Running: true,
		RunID: t.id, Kind: t.kind, Since: t.since,
		PreviousRunID: previous.PreviousRunID, StopReason: previous.StopReason}
	return s.runState
}

func (s *session) finishTurn(t *turn, state protocol.RunStateUpdate) *turn {
	if state.Invalidated {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	s.runMu.Lock()
	s.mu.Lock()
	if t.ctx.Err() != nil && state.Error == "" {
		state.StopReason = protocol.StopCancelled
	}
	t.accepting = false
	t.cancel()
	restored := s.restoreUnsavedSubagentsLocked(t)
	normal := state.Error == "" && state.StopReason == protocol.StopEndTurn
	var queue *protocol.PromptQueueUpdate
	if len(s.queue.Items) != 0 {
		if !normal {
			if s.sessionType == protocol.SessionSubagent {
				for _, item := range s.queue.Items {
					txt := strings.TrimSpace(
						agent.TextOf(userMessage(item.Prompt).Content),
					)
					if txt != "" {
						t.droppedPrompts = append(t.droppedPrompts, txt)
					}
				}
				s.queue.Items = nil
				queue = new(s.queueChanged())
			} else {
				queue = new(s.pausePromptQueue(state.Error))
			}
		} else if !s.queue.Paused {
			next := s.reserveQueuedTurn()
			run := s.activateTurn(next, state)
			update := s.queueChanged()
			if restored {
				s.markSubagentMetaDirtyLocked()
			}
			s.mu.Unlock()
			s.publishRun(run)
			s.broadcast(update)
			s.runMu.Unlock()
			if restored {
				s.publishSubagentDirty()
			}
			return next
		}
	}
	s.busy = nil
	state.Version = s.core.versions.Add(1)
	s.runState = state
	var sideSubs []*conn
	var sideTerm *protocol.SideChatUpdate
	if state.Invalidated {
		sideSubs, sideTerm = s.invalidateSideChatLocked()
	}
	subChanged, cancelChildren := s.settleSubagentsOnTurnEndLocked(
		state.Invalidated, normal, restored,
	)
	s.mu.Unlock()
	for _, ch := range cancelChildren {
		ch.cancelTurn(0)
	}
	if state.Invalidated {
		s.core.forget(s)
	}
	if sideTerm != nil {
		s.deliverRaw(sideSubs, *sideTerm)
	}
	if queue != nil {
		s.broadcast(*queue)
	}
	s.publishRun(state)
	s.runMu.Unlock()
	if state.Invalidated {
		// 先等已取消的活跃子代理彻底收尾，再摘除并标失效，防止子代理竞态覆写状态或重开双实例冲突。
		_ = s.core.stopOwnedSubagentsAndWait(context.Background(), s.id)
		s.core.forgetSubagents(s.id)
	} else if subChanged {
		s.publishSubagentDirty()
	}
	return nil
}

// settleSubagentsOnTurnEndLocked 在一轮结束时收敛子代理唤醒、暂缓或定时任务收尾状态。
// 调用方持有 s.mu。
func (s *session) settleSubagentsOnTurnEndLocked(
	invalidated, normal, restored bool,
) (subChanged bool, cancelChildren []*session) {
	subChanged = restored
	switch {
	case invalidated:
		s.cancelSubagentWakeLocked()
		s.cancelSubagentProgressLocked()
		s.subagents.pending = nil
		cancelChildren = s.markAllSubagentsStoppedLocked()
	case !normal && s.sessionType == protocol.SessionScheduled:
		// 无人值守的定时任务异常结束时直接收尾名下子代理并清空待唤醒队列，避免永久锁死后续定时触发。
		hadPending := len(s.subagents.pending) > 0 || s.subagents.autoWakePaused
		s.cancelSubagentWakeLocked()
		s.subagents.pending = nil
		s.subagents.autoWakePaused = false
		cancelChildren = s.markAllSubagentsStoppedLocked()
		if len(cancelChildren) > 0 || restored || hadPending {
			subChanged = true
		}
	case !normal:
		if s.hasRunningSubagentLocked() || s.hasUnsentPendingSubagentsLocked() {
			s.subagents.autoWakePaused = true
			s.cancelSubagentWakeLocked()
			subChanged = true
		}
	case s.hasUnsentPendingSubagentsLocked() && !s.subagents.autoWakePaused:
		if s.scheduleSubagentWakeLocked() {
			subChanged = true
		}
	}
	if subChanged && !invalidated {
		s.markSubagentMetaDirtyLocked()
	}
	return subChanged, cancelChildren
}

// runTurn 的队列项在对应的用户消息写库后才移出。失败时取消循环，剩余项由 finishTurn 恢复。
func (s *session) runTurn(
	t *turn, in agent.Input, initial []agent.Message,
) (protocol.RunStateUpdate, []agent.Message) {
	var runErr error
	var pendingIDs []uint64
	if t.queued.ID != 0 {
		pendingIDs = append(pendingIDs, t.queued.ID)
	}
	in.PollSystem = func(ending, atLimit bool) ([]agent.SystemMessage, bool) {
		return s.takeSubagentNotifications(t, ending, atLimit)
	}
	in.PollPrompts = func(acceptsImages, ending, atLimit bool) ([]agent.UserMessage, bool) {
		items, waiting := s.takeTurnPrompts(t, ending, atLimit)
		var prompts []agent.UserMessage
		for _, item := range items {
			prompt, err := s.prepareUserPrompt(item.Prompt, !acceptsImages)
			if err != nil {
				runErr = err
				t.cancel()
				return nil, waiting
			}
			pendingIDs = append(pendingIDs, item.ID)
			prompts = append(prompts, prompt)
		}
		return prompts, waiting
	}
	limited := false
	tr := &translator{s: s}
	emit := func(e agent.Event) {
		if runErr != nil {
			return
		}
		if t.onEvent != nil {
			t.onEvent(e)
		}
		limited = limited || e.Type == agent.EventLimit
		var seq int64
		var queue *protocol.PromptQueueUpdate
		if e.Type == agent.EventMessageEnd {
			if seq, runErr = s.save(t.ctx, e.Message); runErr != nil {
				t.cancel()
				return
			}
			if sm, ok := e.Message.(agent.SystemMessage); ok &&
				sm.Type == agent.SystemMessageTypeSubagent {
				s.markSubagentPendingSaved(t)
			}
			if len(pendingIDs) != 0 && completesQueuedPrompt(t.kind, e.Message) {
				queue = new(s.promptSaved(pendingIDs[0]))
				pendingIDs = pendingIDs[1:]
			}
		}
		s.broadcastRecord(seq, tr.event(e, seq)...)
		if queue != nil {
			s.broadcast(*queue)
		}
	}
	messages, crashed := s.guarded(func() []agent.Message {
		defer func() { s.broadcast(tr.finish()...) }()
		if t.ctx.Err() != nil && t.queued.ID != 0 {
			return nil
		}
		if t.kind == protocol.RunCompaction {
			return agent.Compact(t.ctx, in, emit)
		}
		return agent.RunMessages(t.ctx, in, initial, emit)
	})
	return turnResult(t, messages, limited, runErr, crashed), messages
}

func turnResult(
	t *turn, messages []agent.Message, limited bool, runErr error, crashed any,
) protocol.RunStateUpdate {
	state := protocol.RunStateUpdate{PreviousRunID: t.id}
	switch {
	case crashed != nil:
		state.Error, state.Invalidated = fmt.Sprintf("内部错误：%v", crashed), true
	case errors.Is(runErr, context.Canceled):
		state.StopReason = protocol.StopCancelled
	case runErr != nil:
		state.Error, state.Invalidated = runErr.Error(), invalidSessionError(runErr)
	case t.ctx.Err() != nil:
		state.StopReason = protocol.StopCancelled
	case limited:
		state.StopReason = protocol.StopMaxTurnRequests
	default:
		if t.kind == protocol.RunCompaction {
			for _, message := range messages {
				if m, ok := message.(agent.SystemMessage); ok &&
					m.Type == agent.SystemMessageTypeNotice {
					state.Error = m.Content
					return state
				}
			}
		}
		reason, err := stopReason(messages)
		state.StopReason = reason
		if err != nil {
			state.Error = err.Error()
		}
	}
	return state
}

func completesQueuedPrompt(kind protocol.RunKind, m agent.Message) bool {
	if kind == protocol.RunCompaction {
		sm, ok := m.(agent.SystemMessage)
		return ok && sm.Type == agent.SystemMessageTypeCompaction
	}
	_, ok := m.(agent.UserMessage)
	return ok
}

func invalidSessionError(err error) bool {
	return errors.Is(err, protocol.ErrConflict) || errors.Is(err, protocol.ErrNotFound)
}

// guarded 运行一轮：事件的转换与保存、订阅者的 Receive、模型适配里的 panic 不让整个进程
// 退出，记下现场后作为 crashed 返回。工具的 panic 在 agent 里已经收敛为错误结果。
func (s *session) guarded(run func() []agent.Message) (messages []agent.Message, crashed any) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("会话 %s 的一轮 panic: %v\n%s", s.id, r, debug.Stack())
			crashed = r
		}
	}()
	return run(), nil
}

// save 写库并把消息并进上下文，返回它的序号。新会话的第一条消息（总是用户消息）连同系统提示词
// 快照一起建会话，标题取这条消息的开头。保存不受这一轮取消的影响，但有独立的超时。
func (s *session) save(ctx context.Context, m agent.Message) (int64, error) {
	entry, err := encode(m)
	if err != nil {
		return 0, err
	}
	seq, title, newlySaved, usageChanged, err := s.writeAndFold(ctx, m, entry)
	if err != nil {
		return 0, err
	}
	if newlySaved {
		s.broadcast(protocol.SessionInfoUpdate{Title: title})
		s.broadcastListUpdate(nil)
	}
	if usageChanged {
		s.publishUsage()
	}
	return seq, nil
}

// writeAndFold 在 writeMu 保护下完成持久化与上下文折叠，便于释放写锁后再广播与推送用量。
func (s *session) writeAndFold(
	ctx context.Context, m agent.Message, entry store.Entry,
) (seq int64, title string, newlySaved, usageChanged bool, err error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer stop()
	s.mu.Lock()
	if s.runState.Invalidated {
		s.mu.Unlock()
		return 0, "", false, false, protocol.ErrNotFound
	}
	saved := s.saved
	seq = s.seq
	info := store.Info{ID: s.id, Cwd: s.cwd, Model: s.model.Ref, Thinking: string(s.thinking),
		Type: string(s.sessionType), OwnerID: s.ownerID, Meta: s.initialMeta}
	systemPrompt := s.systemPrompt
	if sm, ok := m.(agent.SystemMessage); ok && sm.Type == agent.SystemMessageTypeCompaction {
		entry.ContextFrom = s.contextFrom(sm)
	}
	s.mu.Unlock()
	if saved {
		seq, err = s.core.db.Append(ctx, s.id, seq, entry)
	} else {
		var snapshot store.Entry
		if snapshot, err = encode(systemPromptSnapshot(systemPrompt)); err != nil {
			return 0, "", false, false, err
		}
		if s.presetTitle != "" {
			info.Title = s.presetTitle
		} else if user, ok := m.(agent.UserMessage); ok {
			info.Title = titleOf(user.Content)
		}
		info, err = s.core.db.Create(ctx, info, snapshot, entry)
		seq = info.LastSeq
	}
	if err != nil {
		return 0, "", false, false, mapStoreError(err)
	}
	s.mu.Lock()
	s.saved, s.seq = true, seq
	s.fold(m, seq)
	usageChanged = changesUsage(m)
	s.mu.Unlock()
	return seq, info.Title, !saved, usageChanged, nil
}

// changesUsage 报告消息会不会改变上下文占用的读数：进入上下文的消息、压缩和折叠都会影响占用。
func changesUsage(m agent.Message) bool {
	switch m := m.(type) {
	case agent.UserMessage, agent.ToolResultMessage:
		return true
	case agent.AssistantMessage:
		return m.StopReason != agent.StopReasonError && m.StopReason != agent.StopReasonCanceled
	case agent.SystemMessage:
		return m.Type == agent.SystemMessageTypeCompaction ||
			m.Type == agent.SystemMessageTypeMask ||
			m.Type == agent.SystemMessageTypeSubagent
	}
	return false
}

// stopReason 按最后一条助手消息给出这一轮的结束原因；模型调用失败返回错误。
func stopReason(messages []agent.Message) (protocol.StopReason, error) {
	for i := len(messages) - 1; i >= 0; i-- {
		last, ok := messages[i].(agent.AssistantMessage)
		if !ok {
			continue
		}
		switch last.StopReason {
		case agent.StopReasonError:
			return "", fmt.Errorf("模型调用失败: %s", last.ErrorMessage)
		case agent.StopReasonCanceled:
			return protocol.StopCancelled, nil
		case agent.StopReasonMaxOutputTokens:
			return protocol.StopMaxTokens, nil
		}
		break
	}
	return protocol.StopEndTurn, nil
}

// userMessage 把客户端给的内容转成用户消息。
func userMessage(blocks []protocol.ContentBlock) agent.UserMessage {
	m := agent.UserMessage{Timestamp: time.Now()}
	for _, b := range blocks {
		switch b.Type {
		case protocol.ContentText:
			m.Content = append(m.Content, agent.TextContent{Text: b.Text})
		case protocol.ContentImage:
			m.Content = append(m.Content, agent.ImageContent{Data: b.Data, MIMEType: b.MimeType})
		}
	}
	return m
}

// withSkills 在原文后附上显式调用的技能块，让模型直接得到技能内容。
func withSkills(m agent.UserMessage, list []skills.Skill) (agent.UserMessage, error) {
	content := m.Content
	for _, skill := range list {
		block, err := skills.InvocationBlock(skill)
		if err != nil {
			return m, err
		}
		content = append(content, agent.TextContent{Text: block, Skill: skill.Name})
	}
	m.Content = content
	return m, nil
}

// titleOf 取第一段非空文本的前 titleRunes 个字，空白折叠为单个空格；没有文字只有图片时
// 叫“图片”。
func titleOf(content []agent.Content) string {
	hasImage := false
	for _, block := range content {
		switch b := block.(type) {
		case agent.TextContent:
			if title := []rune(strings.Join(strings.Fields(b.Text), " ")); len(title) > 0 {
				return string(title[:min(len(title), titleRunes)])
			}
		case agent.ImageContent:
			hasImage = true
		}
	}
	if hasImage {
		return "图片"
	}
	return ""
}
