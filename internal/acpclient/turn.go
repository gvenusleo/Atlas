package acpclient

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/protocol"
)

var errUserCancelled = errors.New("用户取消")

type disconnectError struct{ msg string }

func (e disconnectError) Error() string { return e.msg }

// SendPrompt 受理一条用户消息：空闲时立即异步运行 session/prompt，运行中仅支持 next_turn 排队。
func (c *Client) SendPrompt(
	ctx context.Context, req protocol.SendPromptRequest,
) (protocol.SendPromptResponse, error) {
	if err := c.validatePromptRequest(req); err != nil {
		return protocol.SendPromptResponse{}, err
	}
	if _, err := c.EnsureConnected(ctx); err != nil {
		return protocol.SendPromptResponse{}, err
	}
	s, err := c.lookupSession(req.SessionID)
	if err != nil {
		return protocol.SendPromptResponse{}, err
	}
	if err := c.checkImagesAllowed(req.Prompt); err != nil {
		return protocol.SendPromptResponse{}, err
	}

	s.emitMu.Lock()
	s.mu.Lock()
	if s.invalidated {
		s.mu.Unlock()
		s.emitMu.Unlock()
		return protocol.SendPromptResponse{}, protocol.ErrNotFound
	}
	if s.replaying {
		s.mu.Unlock()
		s.emitMu.Unlock()
		return protocol.SendPromptResponse{}, protocol.ErrBusy
	}
	if s.runState.Running {
		resp, err := c.enqueueRunningLocked(s, req)
		s.emitMu.Unlock()
		return resp, err
	}
	if req.Delivery != "" {
		s.mu.Unlock()
		s.emitMu.Unlock()
		return protocol.SendPromptResponse{}, protocol.ErrTurnChanged
	}
	launch := s.beginTurnLocked(req.Prompt, 0)
	s.mu.Unlock()

	c.dispatchTurnLocked(s, launch, slices.Clone(req.Prompt))
	s.emitMu.Unlock()
	return protocol.SendPromptResponse{}, nil
}

func (c *Client) validatePromptRequest(req protocol.SendPromptRequest) error {
	switch req.Delivery {
	case "", protocol.PromptNextTurn:
	case protocol.PromptInTurn:
		return protocol.ErrUnsupported
	default:
		return fmt.Errorf("不支持的消息投递方式 %q", req.Delivery)
	}
	if len(req.Prompt) == 0 {
		return errors.New("消息不能为空")
	}
	return nil
}

func (c *Client) checkImagesAllowed(prompt []protocol.ContentBlock) error {
	hasImage := slices.ContainsFunc(prompt, func(b protocol.ContentBlock) bool {
		return b.Type == protocol.ContentImage
	})
	if !hasImage {
		return nil
	}
	c.mu.Lock()
	ok := c.protoCaps.Images
	c.mu.Unlock()
	if !ok {
		return errors.New("当前外部 Agent 不支持图片输入")
	}
	return nil
}

func (c *Client) enqueueRunningLocked(
	s *session, req protocol.SendPromptRequest,
) (protocol.SendPromptResponse, error) {
	if req.Delivery == "" {
		s.mu.Unlock()
		return protocol.SendPromptResponse{}, protocol.ErrBusy
	}
	if req.RunID != 0 && req.RunID != s.runState.RunID {
		s.mu.Unlock()
		return protocol.SendPromptResponse{}, protocol.ErrTurnChanged
	}
	s.nextQueueID++
	s.queue.Version++
	s.queue.Items = append(s.queue.Items, protocol.QueuedPrompt{
		ID:       s.nextQueueID,
		Version:  1,
		Delivery: protocol.PromptNextTurn,
		Prompt:   slices.Clone(req.Prompt),
	})
	qSnap := s.queueSnapshotLocked()
	s.mu.Unlock()
	c.emitLocked(s, protocol.PromptQueueUpdate{PromptQueue: qSnap})
	return protocol.SendPromptResponse{}, nil
}

const cancelGraceTimeout = 10 * time.Second

// CancelTurn 取消当前外部 Agent 轮次：首次发送 session/cancel 并等待远端收尾，
// 再次触发或超时后强制中止本地等待。
func (c *Client) CancelTurn(req protocol.CancelTurnRequest) error {
	s, err := c.lookupSession(req.SessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if !s.runState.Running || (req.RunID != 0 && s.runState.RunID != req.RunID) {
		s.mu.Unlock()
		return nil
	}
	turnCancel := s.turnCancel
	alreadySent := s.cancelSent
	runID := s.runState.RunID
	if !alreadySent {
		s.cancelSent = true
	}
	s.mu.Unlock()

	if alreadySent {
		if turnCancel != nil {
			turnCancel(errUserCancelled)
		}
		return nil
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		if turnCancel != nil {
			turnCancel(errUserCancelled)
		}
		return nil
	}
	cancelCtx, cancel := context.WithTimeout(c.lifeCtx, processWaitDelay)
	defer cancel()
	if err := conn.Cancel(cancelCtx, acp.CancelNotification{
		SessionId: acp.SessionId(s.remoteID),
	}); err != nil {
		if turnCancel != nil {
			turnCancel(errUserCancelled)
		}
		return nil
	}
	s.armCancelFallback(runID, turnCancel)
	return nil
}

func (s *session) armCancelFallback(runID uint64, turnCancel context.CancelCauseFunc) {
	if turnCancel == nil {
		return
	}
	s.mu.Lock()
	if !s.runState.Running || s.runState.RunID != runID {
		s.mu.Unlock()
		return
	}
	if s.cancelTimer != nil {
		s.cancelTimer.Stop()
	}
	s.cancelTimer = time.AfterFunc(cancelGraceTimeout, func() {
		turnCancel(errUserCancelled)
	})
	s.mu.Unlock()
}

// UpdateQueuedPrompt 修改本地待发队列中指定项的内容。
func (c *Client) UpdateQueuedPrompt(req protocol.UpdateQueuedPromptRequest) error {
	if len(req.Prompt) == 0 {
		return errors.New("消息不能为空")
	}
	if err := c.checkImagesAllowed(req.Prompt); err != nil {
		return err
	}
	s, err := c.lookupSession(req.SessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	idx := slices.IndexFunc(s.queue.Items, func(it protocol.QueuedPrompt) bool {
		return it.ID == req.ID
	})
	if idx < 0 || s.queue.Items[idx].Version != req.Version || s.queue.Items[idx].Sending {
		s.mu.Unlock()
		return protocol.ErrQueuedPromptChanged
	}
	s.queue.Items[idx].Prompt = slices.Clone(req.Prompt)
	s.queue.Items[idx].Version++
	s.queue.Version++
	qSnap := s.queueSnapshotLocked()
	s.mu.Unlock()
	c.emit(s, protocol.PromptQueueUpdate{PromptQueue: qSnap})
	return nil
}

// DeleteQueuedPrompt 删除本地待发队列中的指定项。
func (c *Client) DeleteQueuedPrompt(req protocol.DeleteQueuedPromptRequest) error {
	s, err := c.lookupSession(req.SessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	idx := slices.IndexFunc(s.queue.Items, func(it protocol.QueuedPrompt) bool {
		return it.ID == req.ID
	})
	if idx < 0 || s.queue.Items[idx].Version != req.Version || s.queue.Items[idx].Sending {
		s.mu.Unlock()
		return protocol.ErrQueuedPromptChanged
	}
	s.queue.Items = slices.Delete(s.queue.Items, idx, idx+1)
	if len(s.queue.Items) == 0 {
		s.queue.Paused, s.queue.Error = false, ""
	}
	s.queue.Version++
	qSnap := s.queueSnapshotLocked()
	s.mu.Unlock()
	c.emit(s, protocol.PromptQueueUpdate{PromptQueue: qSnap})
	c.unloadIfClosed(s)
	return nil
}

// ResumePromptQueue 恢复因异常或取消暂停的本地待发队列。
func (c *Client) ResumePromptQueue(
	ctx context.Context, req protocol.ResumePromptQueueRequest,
) error {
	if _, err := c.EnsureConnected(ctx); err != nil {
		return err
	}
	s, err := c.lookupSession(req.SessionID)
	if err != nil {
		return err
	}
	s.emitMu.Lock()
	s.mu.Lock()
	if s.invalidated {
		s.mu.Unlock()
		s.emitMu.Unlock()
		return protocol.ErrNotFound
	}
	if s.runState.Running || len(s.queue.Items) == 0 {
		s.queue.Paused, s.queue.Error = false, ""
		s.queue.Version++
		qSnap := s.queueSnapshotLocked()
		s.mu.Unlock()
		c.emitLocked(s, protocol.PromptQueueUpdate{PromptQueue: qSnap})
		s.emitMu.Unlock()
		return nil
	}
	next := s.queue.Items[0]
	s.queue.Items = s.queue.Items[1:]
	s.queue.Paused, s.queue.Error = false, ""
	s.queue.Version++
	qSnap := s.queueSnapshotLocked()
	launch := s.beginTurnLocked(next.Prompt, 0)
	s.mu.Unlock()

	c.emitLocked(s, protocol.PromptQueueUpdate{PromptQueue: qSnap})
	c.dispatchTurnLocked(s, launch, next.Prompt)
	s.emitMu.Unlock()
	return nil
}

type turnLaunch struct {
	ctx        context.Context
	cancel     context.CancelCauseFunc
	runState   protocol.RunStateUpdate
	userChunks []seqUpdate
	infoUpdate *protocol.SessionInfoUpdate
}

func (s *session) beginTurnLocked(
	prompt []protocol.ContentBlock, prevRunID uint64,
) turnLaunch {
	s.runSeq++
	s.activeUserMsg, s.activeAgentMsg = "", ""
	turnCtx, cancel := context.WithCancelCause(s.client.lifeCtx)
	s.turnCancel = cancel
	s.cancelSent = false
	if s.cancelTimer != nil {
		s.cancelTimer.Stop()
		s.cancelTimer = nil
	}

	now := time.Now()
	s.runState = protocol.RunStateUpdate{
		Version:       s.runState.Version + 1,
		Running:       true,
		Since:         now,
		RunID:         s.runSeq,
		Kind:          protocol.RunConversation,
		PreviousRunID: prevRunID,
	}
	if prevRunID != 0 {
		s.runState.StopReason = protocol.StopEndTurn
	}
	var infoUpdate *protocol.SessionInfoUpdate
	if !s.saved {
		s.saved = true
		if s.title == "" {
			s.title = defaultTitle(prompt)
		}
		infoUpdate = &protocol.SessionInfoUpdate{Title: s.title}
	}
	msgID := s.nextMessageIDLocked("u")
	chunks := make([]seqUpdate, 0, len(prompt))
	for _, blk := range prompt {
		ch := protocol.UserMessageChunk{MessageID: msgID, Content: blk, At: now}
		seq := s.appendHistoryLocked(ch)
		chunks = append(chunks, seqUpdate{seq: seq, update: ch})
	}
	return turnLaunch{
		ctx:        turnCtx,
		cancel:     cancel,
		runState:   s.runState,
		userChunks: chunks,
		infoUpdate: infoUpdate,
	}
}

// dispatchTurnLocked 在持有 s.emitMu 时推送新轮开始与列表触达，保证与 finishTurn 严格有序。
func (c *Client) dispatchTurnLocked(
	s *session, launch turnLaunch, prompt []protocol.ContentBlock,
) {
	updates := make([]seqUpdate, 0, 2+len(launch.userChunks))
	updates = append(updates, seqUpdate{update: launch.runState})
	if launch.infoUpdate != nil {
		updates = append(updates, seqUpdate{update: *launch.infoUpdate})
	}
	updates = append(updates, launch.userChunks...)
	c.emitSeqLocked(s, updates...)
	c.touchSessionWithRunning(s, false, true)
	c.turnWG.Go(func() {
		c.runTurn(s, launch.ctx, launch.cancel, launch.runState.RunID, prompt)
	})
}

func (c *Client) runTurn(
	s *session, turnCtx context.Context, turnCancel context.CancelCauseFunc,
	runID uint64, prompt []protocol.ContentBlock,
) {
	defer func() {
		s.mu.Lock()
		if s.runState.RunID == runID {
			s.turnCancel = nil
			if s.cancelTimer != nil {
				s.cancelTimer.Stop()
				s.cancelTimer = nil
			}
		}
		s.mu.Unlock()
		if turnCancel != nil {
			turnCancel(nil)
		}
	}()

	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		s.finishTurn(runID, "", "Agent 进程未连接")
		return
	}

	resp, err := conn.Prompt(turnCtx, acp.PromptRequest{
		SessionId: acp.SessionId(s.remoteID),
		Prompt:    toACPContentBlocks(prompt),
	})
	if err != nil {
		cause := context.Cause(turnCtx)
		if dErr, ok := errors.AsType[disconnectError](cause); ok {
			s.finishTurn(runID, "", dErr.Error())
			return
		}
		if errors.Is(cause, errUserCancelled) {
			s.finishTurn(runID, protocol.StopCancelled, "")
			return
		}
		_ = c.handleRPCError(err)
		s.finishTurn(runID, "", err.Error())
		return
	}
	c.clearAuthRequired()
	s.finishTurn(runID, translateStopReason(resp.StopReason), "")
}

func (s *session) finishTurn(runID uint64, reason protocol.StopReason, errText string) {
	s.emitMu.Lock()
	s.mu.Lock()
	if !s.runState.Running || s.runState.RunID != runID {
		s.mu.Unlock()
		s.emitMu.Unlock()
		return
	}
	cancelRequested := s.clearTurnRuntimeLocked()

	if errText == "" && reason == protocol.StopEndTurn && !cancelRequested &&
		len(s.queue.Items) > 0 && !s.queue.Paused {
		next, qSnap, launch := s.dequeueNextTurnLocked(runID)
		s.mu.Unlock()

		s.client.invalidateQuota()
		s.client.emitLocked(s, protocol.PromptQueueUpdate{PromptQueue: qSnap})
		s.client.dispatchTurnLocked(s, launch, next.Prompt)
		s.emitMu.Unlock()
		return
	}

	items := s.buildFinishUpdatesLocked(runID, reason, errText, cancelRequested)
	s.mu.Unlock()

	s.client.invalidateQuota()
	s.client.emitSeqLocked(s, items...)
	s.client.touchSessionWithRunning(s, false, false)
	s.emitMu.Unlock()
	s.client.unloadIfClosed(s)
}

func (s *session) clearTurnRuntimeLocked() bool {
	s.turnCancel = nil
	cancelRequested := s.cancelSent
	s.cancelSent = false
	if s.cancelTimer != nil {
		s.cancelTimer.Stop()
		s.cancelTimer = nil
	}
	s.activeUserMsg, s.activeAgentMsg = "", ""
	return cancelRequested
}

func (s *session) dequeueNextTurnLocked(
	runID uint64,
) (protocol.QueuedPrompt, protocol.PromptQueue, turnLaunch) {
	next := s.queue.Items[0]
	s.queue.Items = s.queue.Items[1:]
	s.queue.Version++
	return next, s.queueSnapshotLocked(), s.beginTurnLocked(next.Prompt, runID)
}

func (s *session) buildFinishUpdatesLocked(
	runID uint64, reason protocol.StopReason, errText string, cancelRequested bool,
) []seqUpdate {
	items := make([]seqUpdate, 0, 2)
	if len(s.queue.Items) > 0 &&
		(errText != "" || reason != protocol.StopEndTurn || cancelRequested) {
		s.queue.Paused = true
		s.queue.Error = errText
		s.queue.Version++
		items = append(items, seqUpdate{
			update: protocol.PromptQueueUpdate{PromptQueue: s.queueSnapshotLocked()},
		})
	}
	s.runState = protocol.RunStateUpdate{
		Version:    s.runState.Version + 1,
		Running:    false,
		RunID:      runID,
		Kind:       protocol.RunConversation,
		StopReason: reason,
		Error:      errText,
	}
	return append(items, seqUpdate{update: s.runState})
}

func (s *session) abortDisconnected(errText string) {
	s.mu.Lock()
	s.invalidated = true
	cancel := s.turnCancel
	running := s.runState.Running
	runID := s.runState.RunID
	s.mu.Unlock()
	if cancel != nil {
		cancel(disconnectError{msg: errText})
	}
	if running {
		s.finishTurn(runID, "", errText)
	}
}

func (s *session) queueSnapshotLocked() protocol.PromptQueue {
	out := s.queue
	if len(s.queue.Items) > 0 {
		out.Items = make([]protocol.QueuedPrompt, len(s.queue.Items))
		for i, it := range s.queue.Items {
			it.Prompt = slices.Clone(it.Prompt)
			out.Items[i] = it
		}
	}
	return out
}

func defaultTitle(prompt []protocol.ContentBlock) string {
	for _, b := range prompt {
		if b.Type == protocol.ContentText {
			line, _, _ := strings.Cut(strings.TrimSpace(b.Text), "\n")
			if line != "" {
				runes := []rune(line)
				if len(runes) > 40 {
					return string(runes[:40])
				}
				return line
			}
		}
	}
	return "新会话"
}
