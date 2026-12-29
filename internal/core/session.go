package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
	"uuid"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/skills"
	"github.com/gvenusleo/atlas/internal/store"
	"github.com/gvenusleo/atlas/internal/systemprompt"
	"github.com/gvenusleo/atlas/internal/tools"
)

// session 是一个加载了的会话。mu 保护内存状态，writeMu 串行持久化、折叠与配置/删除，
// usageMu 串行推送上下文占用更新。
type session struct {
	id    string
	core  *Core
	epoch uint64 // 同一会话卸载再加载时区分在途通知

	mu             sync.Mutex
	writeMu        sync.Mutex // 串行保存消息、修改配置与删除，首次写库时才能取到正确的配置
	cwd            string
	sessionType    protocol.SessionType
	ownerID        string // 会话的属主，见 protocol.NewSessionRequest
	presetTitle    string // 建库时优先采用的固定标题（仅子代理会话使用）
	initialMeta    string // 建库时写入 sessions.meta 的初始 JSON（仅子代理会话使用）
	saved          bool   // 已写进库；之前只在内存里
	seq            int64  // 本进程写入或读到的最后序号
	busy           *busy  // 占用会话的操作，nil 表示没有独占操作
	configuring    bool   // 配置保存期间，即使最后一位订阅者离开也要保留会话
	runState       protocol.RunStateUpdate
	queue          protocol.PromptQueue
	runMu          sync.Mutex // 使运行状态按发布顺序送达，避免前一轮的收尾晚于新一轮开始
	usageMu        sync.Mutex // 使上下文占用按发布顺序送达，避免并发配置刷新覆盖新消息用量
	subMu          sync.Mutex // 使子代理状态按版本顺序送达，避免并发回调乱序覆盖
	model          agent.Model
	thinking       agent.ThinkingLevel
	cacheTTL       time.Duration
	systemPrompt   string
	subagentPrompt string // 派发或恢复子代理时使用的系统提示词（仅非子代理会话持有）
	skillsPrompt   string
	tools          []agent.Tool
	staticUsage    agent.UsageEstimate
	usageRaw       agent.UsageEstimate
	usageModel     string
	usageValid     bool
	skills         []skills.Skill
	diagnostics    []string
	messages       []agent.Message // 上下文 = Fold(历史)
	// seqs 是上下文里每条消息在历史中的序号，与 messages 一一对应；压缩时用它定出新的上下文起点。
	seqs        []int64
	organizer   protocol.SessionOrganizer
	subscribers []*conn // 订阅该会话的连接
	ids         int     // 已分配的消息 ID 数
	side        sideChat
	subagents   subagentHost
}

// busy 是占用会话的操作。删除不关联可取消的运行。
type busy struct {
	turn *turn
}

// create 建一个新会话：选好模型，按工作目录组装系统提示词与工具，还只在内存里，也还没有登记。
func (c *Core) create(req protocol.NewSessionRequest) (*session, error) {
	cwd := req.Cwd
	if err := checkCwd(cwd); err != nil {
		return nil, err
	}
	sessionType, err := checkSessionType(req.Type, req.OwnerID)
	if err != nil {
		return nil, err
	}
	settings, err := config.Load()
	if err != nil {
		return nil, err
	}
	resources, err := systemprompt.Build(cwd)
	if err != nil {
		return nil, err
	}
	id := uuid.NewV7().String()
	thinking, model := c.chooseModel(settings, req.Model, agent.ThinkingLevel(req.Thinking))
	return c.newSession(newSessionParams{
		id:             id,
		cwd:            cwd,
		sessionType:    sessionType,
		ownerID:        req.OwnerID,
		model:          model,
		thinking:       thinking,
		cacheTTL:       settings.EffectiveCacheTTL(),
		systemPrompt:   resources.SystemPrompt,
		subagentPrompt: resources.SubagentSystemPrompt,
		skillsPrompt:   resources.SkillsPrompt,
		skills:         resources.Skills,
		diagnostics:    resources.Diagnostics,
	}), nil
}

type newSessionParams struct {
	id             string
	cwd            string
	sessionType    protocol.SessionType
	ownerID        string
	presetTitle    string
	initialMeta    string
	model          agent.Model
	thinking       agent.ThinkingLevel
	cacheTTL       time.Duration
	systemPrompt   string
	subagentPrompt string
	skillsPrompt   string
	skills         []skills.Skill
	diagnostics    []string
}

func (c *Core) newSession(p newSessionParams) *session {
	s := &session{
		id:             p.id,
		core:           c,
		cwd:            p.cwd,
		sessionType:    p.sessionType,
		ownerID:        p.ownerID,
		presetTitle:    p.presetTitle,
		initialMeta:    p.initialMeta,
		model:          p.model,
		thinking:       p.thinking,
		cacheTTL:       p.cacheTTL,
		systemPrompt:   p.systemPrompt,
		subagentPrompt: p.subagentPrompt,
		skillsPrompt:   p.skillsPrompt,
		usageModel:     p.model.Ref,
		usageValid:     true,
		skills:         p.skills,
		diagnostics:    p.diagnostics,
		side:           sideChat{gen: 1},
	}
	s.attachTools()
	s.staticUsage = agent.EstimateStatic(p.systemPrompt, p.skillsPrompt, s.tools)
	s.usageRaw = s.staticUsage
	return s
}

// checkSessionType 检查建会话请求里的类型与属主：类型缺省是普通会话；定时任务的会话必须有
// 属主，普通会话没有。
func checkSessionType(
	sessionType protocol.SessionType, ownerID string,
) (protocol.SessionType, error) {
	sessionType = cmp.Or(sessionType, protocol.SessionInteractive)
	switch {
	case sessionType != protocol.SessionInteractive && sessionType != protocol.SessionScheduled:
		return "", fmt.Errorf("不认识的会话类型 %q", sessionType)
	case sessionType == protocol.SessionScheduled && ownerID == "":
		return "", errors.New("定时任务的会话必须有属主")
	case sessionType == protocol.SessionInteractive && ownerID != "":
		return "", errors.New("普通会话没有属主")
	}
	return sessionType, nil
}

// load 从库里加载会话：读出上下文起点之后的记录，折叠得到上下文；上次的模型失效了就退到别的
// 并存下来；系统提示词与最后一份快照不同时追加一份新快照。
func (c *Core) load(ctx context.Context, id string) (*session, error) {
	info, records, err := c.db.Context(ctx, id)
	if err != nil {
		return nil, mapStoreError(err)
	}
	if err := checkCwd(info.Cwd); err != nil {
		return nil, err
	}
	s := &session{id: id, core: c, cwd: info.Cwd, saved: true, seq: info.LastSeq,
		sessionType: protocol.SessionType(info.Type), ownerID: info.OwnerID,
		side: sideChat{gen: 1}}
	for _, r := range records {
		m, err := c.decodeWithImages(ctx, id, r)
		if err != nil {
			return nil, err
		}
		s.fold(m, r.Seq)
	}
	settings, err := config.Load()
	if err != nil {
		return nil, err
	}
	thinking, model := c.chooseModel(settings, info.Model, agent.ThinkingLevel(info.Thinking))
	readOnly := s.sessionType == protocol.SessionSubagent
	if !readOnly && (model.Ref != info.Model || string(thinking) != info.Thinking) {
		if err := c.db.SetModel(ctx, id, model.Ref, string(thinking)); err != nil {
			return nil, mapStoreError(err)
		}
	}
	resources, err := systemprompt.Build(info.Cwd)
	if err != nil {
		return nil, err
	}
	prompt := resources.SystemPrompt
	if readOnly {
		prompt = resources.SubagentSystemPrompt
	}
	if !readOnly {
		last, err := c.lastSystemPrompt(ctx, id)
		if err != nil {
			return nil, err
		}
		if prompt != last {
			entry, err := encode(systemPromptSnapshot(prompt))
			if err != nil {
				return nil, err
			}
			if s.seq, err = c.db.Append(ctx, id, s.seq, entry); err != nil {
				return nil, mapStoreError(err)
			}
		}
	}
	s.model, s.thinking, s.cacheTTL = model, thinking, settings.EffectiveCacheTTL()
	s.systemPrompt, s.skillsPrompt = prompt, resources.SkillsPrompt
	s.skills = resources.Skills
	if readOnly {
		s.presetTitle = info.Title
	} else {
		s.subagentPrompt = resources.SubagentSystemPrompt
	}
	s.attachTools()
	s.staticUsage = agent.EstimateStatic(s.systemPrompt, s.skillsPrompt, s.tools)
	s.usageValid = false
	s.diagnostics = resources.Diagnostics
	if err := s.loadHistoricalSubagents(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// lastSystemPrompt 取历史里最后一份系统提示词快照的内容，没有时为空。
func (c *Core) lastSystemPrompt(ctx context.Context, id string) (string, error) {
	r, err := c.db.Latest(ctx, id, kindSystemPrompt)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	m, err := decode(id, r)
	if err != nil {
		return "", err
	}
	return m.(agent.SystemMessage).Content, nil
}

// fold 把一条已保存的记录并进上下文，seq 是它的序号。调用方保证独占 s。
func (s *session) fold(m agent.Message, seq int64) {
	if sm, ok := m.(agent.SystemMessage); ok {
		switch sm.Type {
		case agent.SystemMessageTypeCompaction:
			s.foldCompaction(sm, seq)
			s.usageValid = false
			return
		case agent.SystemMessageTypeMask:
			s.messages = agent.Fold(s.messages, m)
			s.usageValid = false
			return
		}
	}
	before := len(s.messages)
	s.messages = agent.Fold(s.messages, m)
	if len(s.messages) > before {
		s.seqs = append(s.seqs, seq)
		if s.usageValid && s.usageModel == s.model.Ref {
			s.usageRaw.Add(s.messages[len(s.messages)-1], s.model.Ref)
		} else {
			s.usageValid = false
		}
	}
}

func (s *session) foldCompaction(sm agent.SystemMessage, seq int64) {
	if len(sm.Prior) == 0 {
		kept := min(sm.Kept, len(s.seqs))
		s.seqs = append([]int64{seq}, s.seqs[len(s.seqs)-kept:]...)
		s.messages = agent.Fold(s.messages, sm)
		return
	}
	prefix := agent.SummaryPrefixLen(s.messages)
	kept := min(sm.Kept, max(0, len(s.seqs)-prefix))
	nextSeqs := make([]int64, 0, len(sm.Prior)+1+kept)
	for i := range len(sm.Prior) {
		if i < prefix {
			nextSeqs = append(nextSeqs, s.seqs[i])
		} else {
			nextSeqs = append(nextSeqs, 0)
		}
	}
	nextSeqs = append(nextSeqs, seq)
	nextSeqs = append(nextSeqs, s.seqs[len(s.seqs)-kept:]...)
	s.seqs = nextSeqs
	s.messages = agent.Fold(s.messages, sm)
}

// contextFrom 给出压缩记录 m 追加之后的上下文起点：保留段里第一条消息的序号；
// 没有保留的消息时，是这条压缩记录自己的序号。调用方持有 mu。
func (s *session) contextFrom(m agent.SystemMessage) int64 {
	kept := min(m.Kept, len(s.seqs))
	if len(m.Prior) > 0 {
		prefix := agent.SummaryPrefixLen(s.messages)
		kept = min(m.Kept, max(0, len(s.seqs)-prefix))
	}
	if kept == 0 {
		return s.seq + 1
	}
	return s.seqs[len(s.seqs)-kept]
}

// compactionRange 返回上下文切片 [start:end) 对应的历史起止序号。
func (s *session) compactionRange(start, end int) (int64, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if start < 0 || end <= start || end > len(s.seqs) {
		return 0, 0
	}
	return s.seqs[start], s.seqs[end-1]
}

// systemPromptSnapshot 是一份系统提示词快照。
func systemPromptSnapshot(content string) agent.SystemMessage {
	return agent.SystemMessage{
		Type: agent.SystemMessageTypeSystemPrompt, Content: content, Timestamp: time.Now(),
	}
}

// baseToolset 是基础工作区工具，以工作目录 cwd 为根并向 shell 注入会话标识与数据库路径。
func baseToolset(cwd, sessionID, dbPath string) []agent.Tool {
	env := []string{"ATLAS_SESSION_ID=" + sessionID}
	if dbPath != "" {
		env = append(env, "ATLAS_DB="+dbPath)
	}
	var pathDir string
	if cli := tools.LocateCLI(); cli != "" {
		pathDir = filepath.Dir(cli)
	}
	return []agent.Tool{
		tools.Read(cwd),
		tools.Write(cwd),
		tools.Edit(cwd),
		tools.ShellWithOptions(cwd, tools.ShellOptions{Env: env, PathDir: pathDir}),
	}
}

func (s *session) attachTools() {
	list := baseToolset(s.cwd, s.id, s.core.db.Path())
	if s.sessionType != protocol.SessionSubagent {
		list = append(list, s.subagentTool())
	}
	s.tools = list
}

// subscribe 让 cn 收到这个会话的更新，并在同一边界取得历史位置。
func (s *session) subscribe(
	cn *conn, title string,
) (protocol.SessionState, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runState.Invalidated {
		return protocol.SessionState{}, 0, protocol.ErrNotFound
	}
	if !slices.Contains(s.subscribers, cn) {
		s.subscribers = append(s.subscribers, cn)
	}
	return s.state(title), s.seq, nil
}

// unsubscribe 让 cn 不再收到更新。
func (s *session) unsubscribe(cn *conn) {
	s.mu.Lock()
	s.subscribers = slices.DeleteFunc(s.subscribers, func(c *conn) bool {
		return c == cn
	})
	s.mu.Unlock()
}

// subscribed 报告 cn 是否订阅着这个会话。
func (s *session) subscribed(cn *conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.subscribers, cn)
}

// isSaved 报告会话是否已在数据库中创建记录。
func (s *session) isSaved() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saved
}

// idle 报告会话能否卸载。没有订阅者时也保留队列与活跃子代理工作，直到处理完毕。
func (s *session) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.subscribers) == 0 && s.busy == nil && s.side.turn == nil && s.side.active == 0 &&
		!s.configuring && len(s.queue.Items) == 0 && !s.hasActiveSubagentWorkLocked()
}

// broadcast 把更新推送给每个订阅该会话的连接。
func (s *session) broadcast(updates ...protocol.Update) {
	s.broadcastRecord(0, updates...)
}

func (s *session) broadcastRecord(seq int64, updates ...protocol.Update) {
	s.mu.Lock()
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()
	for _, u := range updates {
		n := protocol.Notification{SessionID: s.id, Epoch: s.epoch, Seq: seq, Update: u}
		for _, cn := range subs {
			if cn.sub != nil {
				cn.sub.Receive(n)
			}
		}
	}
}

// broadcastListUpdate 向本进程内未订阅该会话的其他连接推送交互会话的列表与运行态变化。
// 即使所有订阅者中途断开导致 s.subscribers 为空，轮次结束时仍能通知其他连接更新侧栏状态。
func (s *session) broadcastListUpdate(running *bool) {
	if s.sessionType != protocol.SessionInteractive {
		return
	}
	s.mu.Lock()
	subs := slices.Clone(s.subscribers)
	s.mu.Unlock()

	s.core.mu.Lock()
	conns := slices.Clone(s.core.conns)
	s.core.mu.Unlock()

	n := protocol.Notification{
		Update: protocol.SessionListUpdate{SessionID: s.id, Running: running},
	}
	for _, cn := range conns {
		if cn.sub == nil || slices.Contains(subs, cn) {
			continue
		}
		cn.sub.Receive(n)
	}
}

// newID 分配一个消息 ID。
func (s *session) newID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids++
	return "m" + strconv.Itoa(s.ids)
}

func subagentCapabilities() protocol.SessionCapabilities {
	return protocol.SessionCapabilities{HistoryPaging: true, CanReload: true}
}

// state 是会话随打开响应给出的状态。调用方持有 mu。
func (s *session) state(title string) protocol.SessionState {
	caps := protocol.BuiltinCapabilities()
	if s.sessionType == protocol.SessionSubagent {
		caps = subagentCapabilities()
	}
	return protocol.SessionState{
		Epoch: s.epoch, AgentName: "Atlas", AgentStatus: protocol.AgentReady,
		Capabilities: caps, Cwd: s.cwd, Title: cmp.Or(title, s.presetTitle),
		Commands: commands(s.skills), Diagnostics: s.diagnostics,
		Usage: s.usage(), Run: s.runState, Queue: s.queueSnapshot(),
		SideChat: s.sideStateLocked(), Subagents: s.subagentStateLocked(),
	}
}

// usageSnapshotLocked 在持有 mu 时刷新增量估算并返回只读快照，供锁外汇总。
func (s *session) usageSnapshotLocked() (
	window int64, modelRef string, raw agent.UsageEstimate, msgs []agent.Message,
) {
	if !s.usageValid || s.usageModel != s.model.Ref {
		raw = s.staticUsage
		for _, m := range s.messages {
			raw.Add(m, s.model.Ref)
		}
		s.usageRaw = raw
		s.usageModel = s.model.Ref
		s.usageValid = true
	}
	return s.model.ContextWindow, s.model.Ref, s.usageRaw, slices.Clip(s.messages)
}

func usageOf(
	window int64, modelRef string, raw agent.UsageEstimate, msgs []agent.Message,
) protocol.Usage {
	b := raw.Breakdown(window, modelRef, msgs)
	return protocol.Usage{
		Used:          b.Used,
		ContextWindow: window,
		Reserved:      b.Reserved,
		Segments: []protocol.ContextSegment{
			{Kind: protocol.ContextSegmentSystem, Tokens: b.System},
			{Kind: protocol.ContextSegmentSkills, Tokens: b.Skills},
			{Kind: protocol.ContextSegmentTools, Tokens: b.Tools},
			{Kind: protocol.ContextSegmentMessages, Tokens: b.Messages},
		},
	}
}

// usage 是上下文的占用与分类明细；调用方持有 mu。
func (s *session) usage() protocol.Usage {
	window, modelRef, raw, msgs := s.usageSnapshotLocked()
	return usageOf(window, modelRef, raw, msgs)
}

// publishUsage 串行读取最新上下文占用并推送给订阅者。调用方不得持有 mu。
func (s *session) publishUsage() {
	s.usageMu.Lock()
	defer s.usageMu.Unlock()
	s.mu.Lock()
	window, modelRef, raw, msgs := s.usageSnapshotLocked()
	s.mu.Unlock()
	s.broadcast(protocol.UsageUpdate{Usage: usageOf(window, modelRef, raw, msgs)})
}

// commands 是可用的斜杠命令：/compact、/btw，加上会话的技能。
func commands(list []skills.Skill) []protocol.Command {
	commands := []protocol.Command{
		{Name: "compact", Description: "把较早的对话压缩成摘要"},
		{Name: "btw", Description: "在只读旁白中提问", Input: &protocol.CommandInput{Hint: "问题"}},
	}
	for _, s := range list {
		commands = append(commands, protocol.Command{
			Name: s.Name, Description: s.Description, Input: &protocol.CommandInput{Hint: "参数"},
		})
	}
	return commands
}

// begin 占用会话以便删除；调用方必须已持有该会话的 core.lockSession。
func (s *session) begin() (end func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runState.Invalidated {
		return nil, protocol.ErrNotFound
	}
	if s.busy != nil || s.side.turn != nil || s.side.active > 0 {
		return nil, protocol.ErrBusy
	}
	s.busy = &busy{}
	return func() {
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
		// 调用方仍持有该会话的 lockSession，直接检查 idle 后 forget，不可重入 unloadIfIdle。
		if s.idle() {
			s.core.forget(s)
		}
	}, nil
}

// cancelTurn 在会话锁内校验目标，避免迟到的停止请求取消已接手的下一轮。
func (s *session) cancelTurn(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy != nil && s.busy.turn != nil && (id == 0 || s.busy.turn.id == id) {
		s.busy.turn.cancel()
	}
}
