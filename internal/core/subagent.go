package core

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/store"
)

const (
	// maxConcurrentSubagents 限制单个父会话同时运行的子代理数量，避免失控扇出。
	maxConcurrentSubagents = 6
	// maxAutonomousWakeTurns 限制无人干预时连续自动唤醒的最大轮次，防失控循环消耗额度。
	maxAutonomousWakeTurns = 8
	// subagentWakeDebounce 是父会话空闲时的短防抖合并窗口，把几乎同时完成的子代理合进一轮。
	subagentWakeDebounce = 300 * time.Millisecond
	// subagentProgressGap 限制子代理运行中步数/动作摘要的尾沿合并周期。
	subagentProgressGap = 250 * time.Millisecond
	// subagentTitleRunes 限制子代理标题长度。
	subagentTitleRunes = 40
	// maxSubagentReplyBytes 限制单次子代理回传到父会话的正文字节数（与 read/shell 对齐），
	// 防止多路并发扇入或模型异常复读挤爆父上下文。
	maxSubagentReplyBytes = 50 << 10
	// maxSubagentErrorRunes 限制状态摘要里携带的错误说明长度。
	maxSubagentErrorRunes = 240
)

type pendingSubagent struct {
	id      uint64
	msg     agent.SystemMessage
	sending bool
}

type subagentRecord struct {
	summary        protocol.SubagentSummary
	child          *session
	turnID         uint64
	done           chan struct{}
	runStart       time.Time
	baseDurationMS int64
	stopped        bool
	stopGen        uint64
	dirty          bool
}

type subagentHost struct {
	items          map[string]*subagentRecord
	removed        []string
	pending        []pendingSubagent
	dirty          bool
	autoWakePaused bool
	autoWakes      int
	wakeTimer      *time.Timer
	wakeGen        uint64
	progressTimer  *time.Timer
	progressGen    uint64
	lastProgress   time.Time
	version        uint64
}

// subagentMeta 持久化在 sessions.meta 中，作为子代理重载的唯一权威摘要。
type subagentMeta struct {
	Status     protocol.SubagentStatus `json:"status"`
	Requests   int                     `json:"requests,omitzero"`
	DurationMS int64                   `json:"duration_ms,omitzero"`
	Error      string                  `json:"error,omitempty"`
}

func encodeSubagentMeta(m subagentMeta) string {
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeSubagentMeta(raw string) (subagentMeta, bool) {
	if raw == "" {
		return subagentMeta{}, false
	}
	var m subagentMeta
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m.Status == "" {
		return subagentMeta{}, false
	}
	return m, true
}

func (s *session) snapshotParentConfigLocked() newSessionParams {
	return newSessionParams{
		cwd:          s.cwd,
		model:        s.model,
		thinking:     s.thinking,
		cacheTTL:     s.cacheTTL,
		systemPrompt: cmp.Or(s.subagentPrompt, s.systemPrompt),
		skillsPrompt: s.skillsPrompt,
		skills:       s.skills,
		diagnostics:  s.diagnostics,
	}
}

func (s *session) spawnSubagent(
	_ context.Context, title string,
) (*session, *subagentRecord, *turn, error) {
	s.mu.Lock()
	if s.runState.Invalidated {
		s.mu.Unlock()
		return nil, nil, nil, protocol.ErrNotFound
	}
	if s.runningSubagentsCountLocked() >= maxConcurrentSubagents {
		s.mu.Unlock()
		return nil, nil, nil, subagentConcurrencyErr()
	}
	cfg := s.snapshotParentConfigLocked()
	s.mu.Unlock()

	id := uuid.NewV7().String()
	cfg.id = id
	cfg.sessionType = protocol.SessionSubagent
	cfg.ownerID = s.id
	cfg.presetTitle = title
	cfg.initialMeta = encodeSubagentMeta(subagentMeta{Status: protocol.SubagentRunning})
	// 在锁外组装工具与静态用量，避免持有 s.mu 执行路径探测或 JSON 序列化。
	child := s.core.newSession(cfg)
	s.core.register(child)

	now := time.Now().UTC()
	s.mu.Lock()
	if s.runState.Invalidated {
		s.mu.Unlock()
		s.core.forget(child)
		return nil, nil, nil, protocol.ErrNotFound
	}
	if s.runningSubagentsCountLocked() >= maxConcurrentSubagents {
		s.mu.Unlock()
		s.core.forget(child)
		return nil, nil, nil, subagentConcurrencyErr()
	}
	t := child.reserveTurn(protocol.RunConversation)
	rec := &subagentRecord{
		summary: protocol.SubagentSummary{
			SessionID: id,
			Title:     title,
			Status:    protocol.SubagentRunning,
			StartedAt: now,
			UpdatedAt: now,
		},
		child:    child,
		turnID:   t.id,
		done:     make(chan struct{}),
		runStart: now,
		dirty:    true,
	}
	s.ensureSubagentMapLocked()
	s.subagents.items[id] = rec
	s.markSubagentMetaDirtyLocked()
	doneCh := rec.done
	s.mu.Unlock()

	s.core.trackActiveChild(s.id, &activeSub{child: child, turnID: t.id, done: doneCh})
	s.publishSubagentDirty()
	s.publishListRunning()
	return child, rec, t, nil
}

func subagentConcurrencyErr() error {
	return fmt.Errorf(
		"同时运行的子代理已达上限（%d 个），请等待已有子代理完成或先停止不需要的子代理",
		maxConcurrentSubagents,
	)
}

func (s *session) prepareSubagentResume(
	ctx context.Context, id string, rec *subagentRecord, wantStopGen uint64,
) (*session, *turn, error) {
	s.mu.Lock()
	if err := s.checkResumeAllowedLocked(rec, wantStopGen); err != nil {
		s.mu.Unlock()
		return nil, nil, err
	}
	cfg := s.snapshotParentConfigLocked()
	s.mu.Unlock()

	child, t, err := s.core.openSubagentForResume(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	releaseChild := func() {
		t.cancel()
		child.mu.Lock()
		child.busy = nil
		child.mu.Unlock()
		s.core.unloadIfIdle(child)
	}
	if err := child.syncFromParent(ctx, cfg); err != nil {
		releaseChild()
		return nil, nil, err
	}

	now := time.Now().UTC()
	s.mu.Lock()
	if err := s.checkResumeAllowedLocked(rec, wantStopGen); err != nil {
		s.mu.Unlock()
		releaseChild()
		return nil, nil, err
	}
	rec.stopped = false
	rec.child = child
	rec.turnID = t.id
	rec.done = make(chan struct{})
	rec.runStart = now
	rec.baseDurationMS = rec.summary.DurationMS
	rec.summary.Status = protocol.SubagentRunning
	rec.summary.StartedAt = now.Add(-time.Duration(rec.baseDurationMS) * time.Millisecond)
	rec.summary.UpdatedAt = now
	rec.summary.CurrentAction = ""
	rec.summary.Error = ""
	rec.dirty = true
	s.markSubagentMetaDirtyLocked()
	doneCh := rec.done
	metaJSON := encodeSubagentMeta(subagentMeta{
		Status:     protocol.SubagentRunning,
		Requests:   rec.summary.Requests,
		DurationMS: rec.summary.DurationMS,
	})
	s.mu.Unlock()

	if child.isSaved() && metaJSON != "" {
		_ = s.persistSubagentMeta(ctx, id, metaJSON)
	}
	s.core.trackActiveChild(s.id, &activeSub{child: child, turnID: t.id, done: doneCh})
	s.publishSubagentDirty()
	s.publishListRunning()
	return child, t, nil
}

func (s *session) checkResumeAllowedLocked(rec *subagentRecord, wantStopGen uint64) error {
	if s.runState.Invalidated {
		return protocol.ErrNotFound
	}
	if s.subagents.items[rec.summary.SessionID] != rec {
		return protocol.ErrNotFound
	}
	if rec.stopGen != wantStopGen {
		return errors.New("子代理已被手动停止，未自动恢复")
	}
	if rec.summary.Status == protocol.SubagentRunning || rec.child != nil {
		return protocol.ErrBusy
	}
	if s.runningSubagentsCountLocked() >= maxConcurrentSubagents {
		return subagentConcurrencyErr()
	}
	return nil
}

// syncFromParent 在恢复已有子代理前同步父会话当前模型、思考深度与系统提示词，
// 避免父会话切模型或冷加载回退后子会话库记录滞后。
func (s *session) syncFromParent(ctx context.Context, cfg newSessionParams) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	if s.runState.Invalidated {
		s.mu.Unlock()
		return protocol.ErrNotFound
	}
	saved := s.saved
	seq := s.seq
	s.mu.Unlock()

	if saved && cfg.model.Ref != "" {
		if err := s.core.db.SetModel(ctx, s.id, cfg.model.Ref, string(cfg.thinking)); err != nil {
			return mapStoreError(err)
		}
	}
	if saved && cfg.systemPrompt != "" {
		last, err := s.core.lastSystemPrompt(ctx, s.id)
		if err != nil {
			return err
		}
		if last != cfg.systemPrompt {
			entry, err := encode(systemPromptSnapshot(cfg.systemPrompt))
			if err != nil {
				return err
			}
			if seq, err = s.core.db.Append(ctx, s.id, seq, entry); err != nil {
				return mapStoreError(err)
			}
		}
	}
	s.mu.Lock()
	s.seq = seq
	s.model, s.thinking, s.cacheTTL = cfg.model, cfg.thinking, cfg.cacheTTL
	s.systemPrompt, s.skillsPrompt = cfg.systemPrompt, cfg.skillsPrompt
	s.skills, s.diagnostics = cfg.skills, cfg.diagnostics
	s.staticUsage = agent.EstimateStatic(s.systemPrompt, s.skillsPrompt, s.tools)
	s.usageValid = false
	s.mu.Unlock()
	return nil
}

func (s *session) launchSubagentTurn(
	child *session, rec *subagentRecord, t *turn, prompt string,
) error {
	release := func(err error) error {
		t.cancel()
		child.mu.Lock()
		child.busy = nil
		child.mu.Unlock()
		return err
	}
	s.mu.Lock()
	stopped := rec.stopped || s.runState.Invalidated
	s.mu.Unlock()
	if stopped || t.ctx.Err() != nil {
		return release(context.Canceled)
	}

	blocks := []protocol.ContentBlock{protocol.Text(prompt)}
	in, user, err := child.prepareTurn(t, blocks)
	if err != nil {
		return release(err)
	}
	if settings, loadErr := config.Load(); loadErr == nil {
		in.MaxRequests = settings.EffectiveSubagentMaxRequests()
	} else {
		in.MaxRequests = config.DefaultSubagentMaxRequests
	}

	s.mu.Lock()
	stopped = rec.stopped || s.runState.Invalidated
	s.mu.Unlock()
	if stopped || t.ctx.Err() != nil {
		return release(context.Canceled)
	}

	t.onEvent = func(e agent.Event) { s.onSubagentEvent(rec, e) }
	t.onFinish = func(state protocol.RunStateUpdate, msgs []agent.Message, dropped []string) {
		s.onSubagentFinish(child, rec, t.id, state, msgs, dropped)
	}

	child.publishTurnStart(t)
	s.core.working.Go(func() { child.runTurns(t, in, []agent.Message{user}) })
	return nil
}

func (s *session) abortSubagentLaunch(rec *subagentRecord, err error) {
	s.mu.Lock()
	child := rec.child
	id := rec.summary.SessionID
	doneCh := rec.done
	rec.child = nil
	rec.turnID = 0
	rec.done = nil
	savedChild := child != nil && child.isSaved()
	var metaJSON string
	if !savedChild {
		// 从未落库的新子代理直接从列表清除，避免留下无法打开和续聊的幽灵条目。
		delete(s.subagents.items, id)
		s.subagents.removed = append(s.subagents.removed, id)
	} else {
		if rec.stopped || errors.Is(err, context.Canceled) {
			rec.summary.Status = protocol.SubagentStopped
			rec.summary.Error = ""
		} else {
			rec.summary.Status = protocol.SubagentError
			rec.summary.Error = truncateRunes(err.Error(), maxSubagentErrorRunes, "…")
		}
		rec.summary.CurrentAction = ""
		rec.summary.DurationMS = rec.baseDurationMS
		rec.summary.UpdatedAt = time.Now().UTC()
		rec.dirty = true
		metaJSON = encodeSubagentMeta(subagentMeta{
			Status:     rec.summary.Status,
			Requests:   rec.summary.Requests,
			DurationMS: rec.summary.DurationMS,
			Error:      rec.summary.Error,
		})
	}
	s.markSubagentMetaDirtyLocked()
	stillActive := s.runState.Running || s.hasRunningSubagentLocked()
	s.mu.Unlock()

	if savedChild && metaJSON != "" {
		_ = s.persistSubagentMeta(context.Background(), id, metaJSON)
	}
	s.publishSubagentDirty()
	s.publishListRunning()
	if doneCh != nil {
		close(doneCh)
		s.core.untrackActiveChild(s.id, id, doneCh)
	}
	if child != nil {
		s.core.unloadIfIdle(child)
	}
	if !stillActive {
		s.core.unloadIfIdle(s)
	}
}

func (s *session) onSubagentEvent(rec *subagentRecord, e agent.Event) {
	now := time.Now().UTC()
	publishNow := false
	s.mu.Lock()
	if s.runState.Invalidated || rec.summary.Status != protocol.SubagentRunning {
		s.mu.Unlock()
		return
	}
	changed := false
	switch e.Type {
	case agent.EventMessageStart:
		rec.summary.Requests++
		rec.summary.CurrentAction = "思考中"
		changed = true
	case agent.EventToolStart:
		rec.summary.CurrentAction = formatSubagentAction(e.Call)
		changed = true
	}
	if changed {
		rec.summary.UpdatedAt = now
		if !rec.runStart.IsZero() {
			rec.summary.DurationMS = rec.baseDurationMS + now.Sub(rec.runStart).Milliseconds()
		}
		rec.dirty = true
		s.markSubagentMetaDirtyLocked()
		if now.Sub(s.subagents.lastProgress) >= subagentProgressGap {
			s.subagents.lastProgress = now
			s.cancelSubagentProgressLocked()
			publishNow = true
		} else {
			s.scheduleSubagentProgressLocked()
		}
	}
	s.mu.Unlock()
	if publishNow {
		s.publishSubagentDirty()
	}
}

func (s *session) scheduleSubagentProgressLocked() {
	if s.runState.Invalidated || s.subagents.progressTimer != nil {
		return
	}
	s.subagents.progressGen++
	gen := s.subagents.progressGen
	s.subagents.progressTimer = time.AfterFunc(subagentProgressGap, func() {
		s.fireSubagentProgress(gen)
	})
}

func (s *session) cancelSubagentProgressLocked() {
	s.subagents.progressGen++
	if s.subagents.progressTimer != nil {
		s.subagents.progressTimer.Stop()
		s.subagents.progressTimer = nil
	}
}

func (s *session) fireSubagentProgress(gen uint64) {
	end, err := s.core.begin()
	if err != nil {
		return
	}
	defer end()
	s.mu.Lock()
	if s.subagents.progressGen != gen {
		s.mu.Unlock()
		return
	}
	s.subagents.progressTimer = nil
	s.subagents.lastProgress = time.Now().UTC()
	s.mu.Unlock()
	s.publishSubagentDirty()
	s.core.unloadIfIdle(s)
}

func (s *session) onSubagentFinish(
	child *session, rec *subagentRecord, turnID uint64,
	state protocol.RunStateUpdate, msgs []agent.Message, dropped []string,
) {
	now := time.Now().UTC()
	reply := extractSubagentReply(msgs, state, dropped)
	savedChild := child.isSaved()

	// 先在持有 rec.child 与 doneCh 期间计算并写库 sessions.meta，严格遵守「先写库，再改内存，最后推送」，
	// 防止并发恢复的下一轮抢先写库后被旧轮的延迟写库倒退覆盖。
	s.mu.Lock()
	if rec.turnID != turnID {
		s.mu.Unlock()
		return
	}
	id := rec.summary.SessionID
	status, errText, manualStop := classifySubagentFinish(rec.stopped, state)
	durationMS := rec.summary.DurationMS
	if !rec.runStart.IsZero() {
		durationMS = rec.baseDurationMS + now.Sub(rec.runStart).Milliseconds()
	}
	reqs := rec.summary.Requests
	s.mu.Unlock()

	writeMeta := func(st protocol.SubagentStatus, errStr string) {
		if !savedChild {
			return
		}
		metaJSON := encodeSubagentMeta(subagentMeta{
			Status: st, Requests: reqs, DurationMS: durationMS, Error: errStr,
		})
		if metaJSON == "" {
			return
		}
		child.writeMu.Lock()
		_ = s.persistSubagentMeta(context.Background(), id, metaJSON)
		child.writeMu.Unlock()
	}
	writeMeta(status, errText)

	s.mu.Lock()
	if rec.turnID != turnID {
		s.mu.Unlock()
		return
	}
	if !manualStop && rec.stopped {
		status, errText, manualStop = protocol.SubagentStopped, "", true
		s.mu.Unlock()
		writeMeta(status, errText)
		s.mu.Lock()
		if rec.turnID != turnID {
			s.mu.Unlock()
			return
		}
	}
	doneCh := rec.done
	rec.child = nil
	rec.turnID = 0
	rec.done = nil

	if !savedChild {
		delete(s.subagents.items, id)
		s.subagents.removed = append(s.subagents.removed, id)
	} else {
		rec.summary.Status = status
		rec.summary.Error = errText
		rec.summary.CurrentAction = ""
		rec.summary.UpdatedAt = now
		rec.summary.DurationMS = durationMS
		rec.dirty = true
	}
	if !manualStop && !s.runState.Invalidated {
		s.enqueueSubagentNotificationLocked(rec.summary, status, reply, now)
	}
	s.markSubagentMetaDirtyLocked()
	stillActive := s.runState.Running || s.hasRunningSubagentLocked()
	s.mu.Unlock()

	s.publishSubagentDirty()
	s.publishListRunning()
	if doneCh != nil {
		close(doneCh)
		s.core.untrackActiveChild(s.id, id, doneCh)
	}
	s.core.unloadIfIdle(child)
	if !stillActive {
		s.core.unloadIfIdle(s)
	}
}

func classifySubagentFinish(
	stopped bool, state protocol.RunStateUpdate,
) (status protocol.SubagentStatus, errText string, manualStop bool) {
	manualStop = stopped || state.StopReason == protocol.StopCancelled
	switch {
	case manualStop:
		return protocol.SubagentStopped, "", true
	case state.Error != "":
		return protocol.SubagentError,
			truncateRunes(strings.TrimSpace(state.Error), maxSubagentErrorRunes, "…"), false
	case state.StopReason == protocol.StopMaxTurnRequests:
		return protocol.SubagentMaxRequests, "", false
	default:
		return protocol.SubagentCompleted, "", false
	}
}

func (s *session) enqueueSubagentNotificationLocked(
	summary protocol.SubagentSummary, status protocol.SubagentStatus, reply string, now time.Time,
) {
	msg := agent.SystemMessage{
		Type:      agent.SystemMessageTypeSubagent,
		Content:   reply,
		Timestamp: now,
		Subagent: &agent.SubagentResult{
			SessionID:  summary.SessionID,
			Title:      summary.Title,
			Status:     string(status),
			Requests:   summary.Requests,
			DurationMS: summary.DurationMS,
		},
	}
	s.subagents.pending = append(s.subagents.pending, pendingSubagent{
		id:  s.core.versions.Add(1),
		msg: msg,
	})
	s.scheduleSubagentWakeLocked()
}

func (s *session) persistSubagentMeta(ctx context.Context, id, metaJSON string) error {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	return s.core.db.SetMeta(saveCtx, id, metaJSON)
}

// scheduleSubagentWakeLocked 在父会话空闲且未暂停自动唤醒时预约防抖唤醒；
// 若达到连续自主唤醒上限则置 autoWakePaused=true 并返回 true。调用方持有 s.mu。
func (s *session) scheduleSubagentWakeLocked() bool {
	if s.runState.Invalidated || s.busy != nil || s.subagents.autoWakePaused ||
		!s.hasUnsentPendingSubagentsLocked() {
		return false
	}
	if s.subagents.autoWakes >= maxAutonomousWakeTurns {
		s.cancelSubagentWakeLocked()
		if s.sessionType == protocol.SessionScheduled {
			// 无人值守的定时任务达唤醒上限后直接清空待投递项，避免会话永久滞留内存。
			s.subagents.pending = nil
			s.subagents.autoWakePaused = false
			return true
		}
		s.subagents.autoWakePaused = true
		return true
	}
	if s.subagents.wakeTimer != nil {
		return false
	}
	s.subagents.wakeGen++
	gen := s.subagents.wakeGen
	s.subagents.wakeTimer = time.AfterFunc(subagentWakeDebounce, func() {
		s.fireSubagentWake(gen)
	})
	return false
}

func (s *session) cancelSubagentWakeLocked() {
	s.subagents.wakeGen++
	if s.subagents.wakeTimer != nil {
		s.subagents.wakeTimer.Stop()
		s.subagents.wakeTimer = nil
	}
}

func (s *session) fireSubagentWake(gen uint64) {
	end, err := s.core.begin()
	if err != nil {
		return
	}
	defer end()

	s.mu.Lock()
	if s.subagents.wakeGen != gen || s.runState.Invalidated || s.busy != nil ||
		s.subagents.autoWakePaused || !s.hasUnsentPendingSubagentsLocked() {
		if s.subagents.wakeGen == gen {
			s.subagents.wakeTimer = nil
		}
		s.mu.Unlock()
		return
	}
	s.subagents.wakeTimer = nil
	if s.subagents.autoWakes >= maxAutonomousWakeTurns {
		if s.sessionType == protocol.SessionScheduled {
			s.subagents.pending = nil
			s.subagents.autoWakePaused = false
		} else {
			s.subagents.autoWakePaused = true
		}
		s.markSubagentMetaDirtyLocked()
		s.mu.Unlock()
		s.publishSubagentDirty()
		s.core.unloadIfIdle(s)
		return
	}
	s.subagents.autoWakes++
	t := s.reserveTurn(protocol.RunConversation)
	initial := messagesOf(s.takePendingSubagentsLocked(t))
	s.markSubagentMetaDirtyLocked()
	s.mu.Unlock()

	_ = s.startWakeTurn(t, initial)
}

func (s *session) flushSubagentResults() error {
	s.mu.Lock()
	if s.runState.Invalidated {
		s.mu.Unlock()
		return protocol.ErrNotFound
	}
	if s.busy != nil && s.busy.turn == nil {
		s.mu.Unlock()
		return protocol.ErrBusy
	}
	s.subagents.autoWakePaused = false
	s.subagents.autoWakes = 0
	s.cancelSubagentWakeLocked()
	if !s.hasUnsentPendingSubagentsLocked() || s.busy != nil {
		s.markSubagentMetaDirtyLocked()
		s.mu.Unlock()
		s.publishSubagentDirty()
		return nil
	}
	t := s.reserveTurn(protocol.RunConversation)
	initial := messagesOf(s.takePendingSubagentsLocked(t))
	s.markSubagentMetaDirtyLocked()
	s.mu.Unlock()

	return s.startWakeTurn(t, initial)
}

// startWakeTurn 完成自动唤醒与手动交付共用的预检、失败回滚与启动流程。
func (s *session) startWakeTurn(t *turn, initial []agent.Message) error {
	in, err := s.prepareWakeTurn(t)
	if err != nil {
		t.cancel()
		var cancelChildren []*session
		s.mu.Lock()
		s.busy = nil
		if s.sessionType == protocol.SessionScheduled {
			// 定时任务无人值守：唤醒预检失败直接收尾其余活跃子代理并丢弃待投递项，避免反复触发失败。
			s.subagents.pending = nil
			t.pendingSubIDs = nil
			s.subagents.autoWakePaused = false
			cancelChildren = s.markAllSubagentsStoppedLocked()
		} else {
			s.restoreUnsavedSubagentsLocked(t)
			s.subagents.autoWakePaused = true
		}
		s.markSubagentMetaDirtyLocked()
		s.mu.Unlock()
		for _, ch := range cancelChildren {
			ch.cancelTurn(0)
		}
		s.publishSubagentDirty()
		s.core.unloadIfIdle(s)
		return err
	}
	// 先广播 RunStateUpdate(Running=true)，再广播 PendingCount=0，避免前端连续加载态出现闪断与计时归零。
	s.publishTurnStart(t)
	s.publishSubagentDirty()
	s.core.working.Go(func() { s.runTurns(t, in, initial) })
	return nil
}

func (s *session) prepareWakeTurn(t *turn) (agent.Input, error) {
	if err := checkCwd(s.cwd); err != nil {
		return agent.Input{}, err
	}
	if err := s.ensureModel(t.ctx); err != nil {
		return agent.Input{}, err
	}
	s.mu.Lock()
	in := agent.Input{
		Model: s.model, Thinking: s.thinking, SystemPrompt: s.systemPrompt,
		Tools: s.tools, Messages: s.messages, MaxRequests: maxRequests,
		CacheTTL: s.cacheTTL, ReadModel: s.readModel,
		CompactionRange: s.compactionRange,
	}
	s.mu.Unlock()
	if err := t.ctx.Err(); err != nil {
		return agent.Input{}, err
	}
	return in, nil
}

// consumePendingSubagentsLocked 在发起对话轮次时重置自主唤醒计数并一并带入待投递回报；
// 手动压缩轮次不解除暂缓唤醒标记。调用方持有 s.mu。
func (s *session) consumePendingSubagentsLocked(
	t *turn, kind protocol.RunKind, user agent.UserMessage,
) ([]agent.Message, bool) {
	if kind != protocol.RunConversation {
		return nil, false
	}
	subChanged := s.subagents.autoWakePaused
	s.subagents.autoWakePaused = false
	s.subagents.autoWakes = 0
	s.cancelSubagentWakeLocked()
	var initial []agent.Message
	if pending := s.takePendingSubagentsLocked(t); len(pending) > 0 {
		initial = append(messagesOf(pending), user)
		subChanged = true
	} else {
		initial = []agent.Message{user}
	}
	if subChanged {
		s.markSubagentMetaDirtyLocked()
	}
	return initial, subChanged
}

func (s *session) takeSubagentNotifications(
	t *turn, _ bool, atLimit bool,
) ([]agent.SystemMessage, bool) {
	s.mu.Lock()
	if t.ctx.Err() != nil || !s.hasUnsentPendingSubagentsLocked() {
		s.mu.Unlock()
		return nil, false
	}
	if atLimit {
		s.mu.Unlock()
		return nil, true
	}
	msgs := s.takePendingSubagentsLocked(t)
	s.markSubagentMetaDirtyLocked()
	s.mu.Unlock()
	s.publishSubagentDirty()
	return msgs, true
}

// takePendingSubagentsLocked 将待投递通知标为发送中并绑定到本轮，直到写库成功才移除。
func (s *session) takePendingSubagentsLocked(t *turn) []agent.SystemMessage {
	if !s.hasUnsentPendingSubagentsLocked() {
		return nil
	}
	note := s.activeSubagentsNoteLocked()
	var msgs []agent.SystemMessage
	for i := range s.subagents.pending {
		p := &s.subagents.pending[i]
		if p.sending {
			continue
		}
		p.sending = true
		t.pendingSubIDs = append(t.pendingSubIDs, p.id)
		msg := p.msg
		if msg.Subagent != nil {
			cp := *msg.Subagent
			cp.ActiveNote = note
			msg.Subagent = &cp
		}
		msgs = append(msgs, msg)
	}
	return msgs
}

// markSubagentPendingSaved 在单条子代理回执成功落库后将其从待投递列表移除。
func (s *session) markSubagentPendingSaved(t *turn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(t.pendingSubIDs) == 0 {
		return
	}
	id := t.pendingSubIDs[0]
	t.pendingSubIDs = t.pendingSubIDs[1:]
	s.subagents.pending = slices.DeleteFunc(s.subagents.pending, func(p pendingSubagent) bool {
		return p.id == id
	})
}

// restoreUnsavedSubagentsLocked 将本轮尚未落库的子代理通知恢复为待投递状态，避免异常丢通知。
func (s *session) restoreUnsavedSubagentsLocked(t *turn) bool {
	if len(t.pendingSubIDs) == 0 {
		return false
	}
	restored := false
	for _, id := range t.pendingSubIDs {
		for i := range s.subagents.pending {
			if s.subagents.pending[i].id == id && s.subagents.pending[i].sending {
				s.subagents.pending[i].sending = false
				restored = true
			}
		}
	}
	t.pendingSubIDs = nil
	return restored
}

func (s *session) hasUnsentPendingSubagentsLocked() bool {
	for _, p := range s.subagents.pending {
		if !p.sending {
			return true
		}
	}
	return false
}

func (s *session) unsentPendingCountLocked() int {
	n := 0
	for _, p := range s.subagents.pending {
		if !p.sending {
			n++
		}
	}
	return n
}

func messagesOf(sys []agent.SystemMessage) []agent.Message {
	out := make([]agent.Message, len(sys))
	for i, m := range sys {
		out[i] = m
	}
	return out
}

func (s *session) markSubagentMetaDirtyLocked() {
	s.subagents.dirty = true
	s.subagents.version = s.core.versions.Add(1)
}

func (s *session) drainSubagentUpdateLocked() protocol.SubagentUpdate {
	var changed []protocol.SubagentSummary
	for _, rec := range s.subagents.items {
		if rec.dirty {
			changed = append(changed, rec.summary)
			rec.dirty = false
		}
	}
	removed := s.subagents.removed
	s.subagents.removed = nil
	s.subagents.dirty = false
	return protocol.SubagentUpdate{
		Version:        s.subagents.version,
		Items:          changed,
		Removed:        removed,
		PendingCount:   s.unsentPendingCountLocked(),
		AutoWakePaused: s.subagents.autoWakePaused,
	}
}

// publishSubagentDirty 按版本号串行广播增量变更；会话失效后不再广播。
func (s *session) publishSubagentDirty() {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	s.mu.Lock()
	if s.runState.Invalidated || !s.subagents.dirty {
		s.mu.Unlock()
		return
	}
	u := s.drainSubagentUpdateLocked()
	s.mu.Unlock()
	s.broadcast(u)
}

// publishListRunning 在 runMu 保护下向未订阅连接同步交互会话的运行标记；失效会话不再广播。
func (s *session) publishListRunning() {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	s.mu.Lock()
	if s.runState.Invalidated || !s.saved {
		s.mu.Unlock()
		return
	}
	active := s.runState.Running || s.hasRunningSubagentLocked()
	s.mu.Unlock()
	s.broadcastListUpdate(new(active))
}

func (s *session) activeSubagentsNoteLocked() string {
	var parts []string
	for _, rec := range s.subagents.items {
		if rec.summary.Status == protocol.SubagentRunning {
			parts = append(parts, fmt.Sprintf("%s (%s)", rec.summary.SessionID, rec.summary.Title))
		}
	}
	if len(parts) == 0 {
		return "0"
	}
	slices.Sort(parts)
	return fmt.Sprintf("%d: %s", len(parts), strings.Join(parts, ", "))
}

// stopSubagent 停止指定子代理，id 为空时停止当前会话名下全部运行中子代理。
// 返回目标标题与当前实际状态（已结束的子代理不改写状态）。
func (s *session) stopSubagent(id string) (string, protocol.SubagentStatus, error) {
	type target struct {
		child  *session
		turnID uint64
	}
	var targets []target
	var title string
	var status protocol.SubagentStatus

	s.mu.Lock()
	if id != "" {
		rec := s.subagents.items[id]
		if rec == nil {
			s.mu.Unlock()
			return "", "", protocol.ErrNotFound
		}
		title, status = rec.summary.Title, rec.summary.Status
		if rec.summary.Status == protocol.SubagentRunning {
			rec.stopped = true
			rec.stopGen++
			if rec.child != nil && rec.turnID != 0 {
				targets = append(targets, target{child: rec.child, turnID: rec.turnID})
			}
		}
	} else {
		for _, rec := range s.subagents.items {
			if rec.summary.Status == protocol.SubagentRunning {
				rec.stopped = true
				rec.stopGen++
				if rec.child != nil && rec.turnID != 0 {
					targets = append(targets, target{child: rec.child, turnID: rec.turnID})
				}
			}
		}
	}
	s.mu.Unlock()

	for _, tg := range targets {
		tg.child.cancelTurn(tg.turnID)
	}
	return title, status, nil
}

func (s *session) markAllSubagentsStoppedLocked() []*session {
	var list []*session
	for _, rec := range s.subagents.items {
		rec.stopped = true
		rec.stopGen++
		if rec.child != nil {
			list = append(list, rec.child)
		}
	}
	return list
}

// stopAllSubagentsAndWait 取消全部活跃子代理并等待其收尾，不提前清空待投递队列，
// 避免删除被取消时丢失尚未提交的结果通知。
func (s *session) stopAllSubagentsAndWait(ctx context.Context) error {
	type active struct {
		child  *session
		turnID uint64
		done   chan struct{}
	}
	var list []active
	s.mu.Lock()
	for _, rec := range s.subagents.items {
		rec.stopped = true
		rec.stopGen++
		if rec.child != nil {
			list = append(list, active{child: rec.child, turnID: rec.turnID, done: rec.done})
		}
	}
	s.mu.Unlock()

	for _, a := range list {
		a.child.cancelTurn(a.turnID)
	}
	for _, a := range list {
		if a.done == nil {
			continue
		}
		select {
		case <-a.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (s *session) lookupOwnedSubagent(ctx context.Context, id string) (*subagentRecord, error) {
	s.mu.Lock()
	if rec := s.subagents.items[id]; rec != nil {
		s.mu.Unlock()
		return rec, nil
	}
	s.mu.Unlock()

	info, err := s.core.db.Get(ctx, id)
	if err != nil {
		return nil, mapStoreError(err)
	}
	if protocol.SessionType(info.Type) != protocol.SessionSubagent || info.OwnerID != s.id {
		return nil, protocol.ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureSubagentMapLocked()
	if rec := s.subagents.items[id]; rec != nil {
		return rec, nil
	}
	rec := &subagentRecord{summary: summaryFromInfo(info)}
	s.subagents.items[id] = rec
	return rec, nil
}

// loadHistoricalSubagents 从 sessions 表按索引单次读取最近的子代理权威元信息，不扫描消息正文。
func (s *session) loadHistoricalSubagents(ctx context.Context) error {
	if s.sessionType == protocol.SessionSubagent {
		return nil
	}
	infos, err := s.core.db.List(ctx, store.Filter{
		Type: string(protocol.SessionSubagent), OwnerID: s.id,
	}, nil, protocol.MaxSubagentItems)
	if err != nil || len(infos) == 0 {
		return err
	}
	s.ensureSubagentMapLocked()
	for _, info := range infos {
		s.subagents.items[info.ID] = &subagentRecord{summary: summaryFromInfo(info)}
	}
	s.subagents.version = s.core.versions.Add(1)
	return nil
}

func summaryFromInfo(info store.Info) protocol.SubagentSummary {
	sum := protocol.SubagentSummary{
		SessionID: info.ID,
		Title:     cmp.Or(info.Title, "子代理"),
		Status:    protocol.SubagentCompleted,
		UpdatedAt: info.UpdatedAt,
	}
	if meta, ok := decodeSubagentMeta(info.Meta); ok {
		status := meta.Status
		if status == protocol.SubagentRunning {
			// 冷加载时内存中不存在活跃子代理，上次异常中断留在 running 态的记录归一化为 stopped。
			status = protocol.SubagentStopped
		}
		sum.Status = status
		sum.Requests = meta.Requests
		sum.DurationMS = meta.DurationMS
		sum.Error = meta.Error
	}
	return sum
}

func (s *session) ensureSubagentMapLocked() {
	if s.subagents.items == nil {
		s.subagents.items = make(map[string]*subagentRecord)
	}
}

func (s *session) runningSubagentsCountLocked() int {
	n := 0
	for _, rec := range s.subagents.items {
		if rec.summary.Status == protocol.SubagentRunning {
			n++
		}
	}
	return n
}

func (s *session) hasRunningSubagentLocked() bool {
	return s.runningSubagentsCountLocked() > 0
}

func (s *session) hasActiveSubagentWorkLocked() bool {
	return s.hasRunningSubagentLocked() || len(s.subagents.pending) > 0 ||
		s.subagents.wakeTimer != nil || s.subagents.progressTimer != nil
}

func (s *session) subagentStateLocked() protocol.SubagentState {
	pendingCount := s.unsentPendingCountLocked()
	if len(s.subagents.items) == 0 && pendingCount == 0 && !s.subagents.autoWakePaused &&
		s.subagents.version == 0 {
		return protocol.SubagentState{}
	}
	items := make([]protocol.SubagentSummary, 0, len(s.subagents.items))
	for _, rec := range s.subagents.items {
		items = append(items, rec.summary)
	}
	return protocol.SubagentState{
		Version:        s.subagents.version,
		Items:          protocol.CapSubagentSummaries(items),
		PendingCount:   pendingCount,
		AutoWakePaused: s.subagents.autoWakePaused,
	}
}

func (s *session) subagentStateSnapshot() protocol.SubagentState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.subagentStateLocked()
}
