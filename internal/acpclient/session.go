package acpclient

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/protocol"
)

type session struct {
	client   *Client
	remoteID string

	emitMu sync.Mutex // 串行化该会话的状态与队列更新推送，防止解锁后乱序

	mu             sync.Mutex
	epoch          uint64
	cwd            string
	title          string
	saved          bool
	closed         bool // 客户端已取消订阅；空闲且队列为空后自动卸载
	invalidated    bool
	options        []protocol.ConfigOption
	commands       []protocol.Command
	usage          protocol.Usage
	plans          []protocol.PlanState
	compactions    map[string]*compactionState
	runState       protocol.RunStateUpdate
	runSeq         uint64
	turnCancel     context.CancelCauseFunc
	cancelSent     bool
	cancelTimer    *time.Timer
	queue          protocol.PromptQueue
	nextQueueID    uint64
	replaying      bool
	history        []historyEntry
	histSeq        int64
	pendingKind    uint8 // 0=无, 1=agent text, 2=thought text, 3=user text
	pendingMsgID   string
	pendingSeq     int64
	pendingAt      time.Time
	pendingText    strings.Builder
	msgSeq         int
	activeUserMsg  string
	activeAgentMsg string
}

type historyEntry struct {
	seq    int64
	update protocol.Update
}

type seqUpdate struct {
	seq    int64
	update protocol.Update
}

type compactionState struct {
	status  protocol.CompactionStatus
	summary strings.Builder
	errText string
}

// NewSession 在外部 ACP Agent 上创建新会话并登记到内存中。
func (c *Client) NewSession(
	ctx context.Context, req protocol.NewSessionRequest,
) (protocol.NewSessionResponse, error) {
	if err := checkCwd(req.Cwd); err != nil {
		return protocol.NewSessionResponse{}, err
	}
	conn, err := c.EnsureConnected(ctx)
	if err != nil {
		return protocol.NewSessionResponse{}, err
	}
	subGen := c.currentSubscriptionGen()
	resp, err := conn.NewSession(ctx, acp.NewSessionRequest{
		Cwd:        req.Cwd,
		McpServers: []acp.McpServer{},
	})
	if err != nil {
		return protocol.NewSessionResponse{}, c.handleRPCError(err)
	}
	c.applySessionMeta(conn, subGen, resp.Meta)
	remoteID := string(resp.SessionId)
	if remoteID == "" {
		return protocol.NewSessionResponse{}, errors.New("外部 Agent 返回了空的会话标识")
	}
	options := translateConfigOptions(resp.ConfigOptions, resp.Modes)

	c.mu.Lock()
	epoch := c.nextEpochLocked()
	s := &session{
		client:      c,
		remoteID:    remoteID,
		epoch:       epoch,
		cwd:         req.Cwd,
		options:     options,
		compactions: make(map[string]*compactionState),
	}
	c.sessions[remoteID] = s
	state := c.buildSessionStateLocked(s)
	c.mu.Unlock()

	return protocol.NewSessionResponse{
		SessionID:     remoteID,
		ConfigOptions: slices.Clone(options),
		State:         state,
	}, nil
}

// OpenSession 打开已有外部会话：按单会话串行锁防并发重放，复用内存态或走 session/load、session/resume。
func (c *Client) OpenSession(
	ctx context.Context, remoteID, cwd, title string,
) (protocol.OpenSessionResponse, error) {
	unlock := c.lockSession(remoteID)
	defer unlock()

	conn, err := c.EnsureConnected(ctx)
	if err != nil {
		return protocol.OpenSessionResponse{}, err
	}
	if existing := c.reuseSession(remoteID, cwd, title); existing != nil {
		return c.openResponse(existing), nil
	}
	return c.loadRemoteSession(ctx, conn, remoteID, cwd, title)
}

func (c *Client) reuseSession(remoteID, cwd, title string) *session {
	c.mu.Lock()
	existing := c.sessions[remoteID]
	c.mu.Unlock()
	if existing == nil {
		return nil
	}
	existing.mu.Lock()
	if existing.invalidated {
		existing.mu.Unlock()
		return nil
	}
	existing.closed = false
	if cwd != "" && existing.cwd == "" {
		existing.cwd = cwd
	}
	if title != "" && existing.title == "" {
		existing.title = title
	}
	existing.mu.Unlock()
	return existing
}

func (c *Client) openResponse(s *session) protocol.OpenSessionResponse {
	s.mu.Lock()
	// 打开会话返回 LastSeq 前先固化在途流式缓冲，防止后续增量推进 pendingSeq 导致边界内历史丢失。
	s.flushPendingHistoryLocked()
	options := slices.Clone(s.options)
	lastSeq := s.histSeq
	s.mu.Unlock()
	c.mu.Lock()
	state := c.buildSessionStateLocked(s)
	c.mu.Unlock()
	return protocol.OpenSessionResponse{
		ConfigOptions: options, State: state, LastSeq: lastSeq,
	}
}

func (c *Client) loadRemoteSession(
	ctx context.Context, conn *acp.ClientSideConnection, remoteID, cwd, title string,
) (protocol.OpenSessionResponse, error) {
	c.mu.Lock()
	canLoad := c.agentCaps.LoadSession
	canResume := c.agentCaps.SessionCapabilities.Resume != nil
	subGen := c.subscriptionGen
	epoch := c.nextEpochLocked()
	c.mu.Unlock()

	if !canLoad && !canResume {
		return protocol.OpenSessionResponse{}, errors.New("该 Agent 不支持重新加载历史会话")
	}
	if err := checkCwd(cwd); err != nil {
		return protocol.OpenSessionResponse{}, err
	}

	s := &session{
		client:      c,
		remoteID:    remoteID,
		epoch:       epoch,
		cwd:         cwd,
		title:       title,
		saved:       true,
		compactions: make(map[string]*compactionState),
		replaying:   canLoad,
	}
	c.mu.Lock()
	c.sessions[remoteID] = s
	c.mu.Unlock()

	options, meta, err := c.invokeLoadOrResume(ctx, conn, remoteID, cwd, canLoad)
	if err != nil {
		c.forgetSession(remoteID, s)
		return protocol.OpenSessionResponse{}, c.handleRPCError(err)
	}
	c.applySessionMeta(conn, subGen, meta)

	s.mu.Lock()
	s.replaying = false
	s.activeUserMsg, s.activeAgentMsg = "", ""
	s.flushPendingHistoryLocked()
	if len(options) > 0 {
		s.options = options
	}
	s.mu.Unlock()
	return c.openResponse(s), nil
}

func (c *Client) invokeLoadOrResume(
	ctx context.Context, conn *acp.ClientSideConnection, remoteID, cwd string, canLoad bool,
) ([]protocol.ConfigOption, acp.Meta, error) {
	if canLoad {
		resp, err := conn.LoadSession(ctx, acp.LoadSessionRequest{
			SessionId:  acp.SessionId(remoteID),
			Cwd:        cwd,
			McpServers: []acp.McpServer{},
		})
		if err != nil {
			return nil, nil, err
		}
		return translateConfigOptions(resp.ConfigOptions, resp.Modes), resp.Meta, nil
	}
	resp, err := conn.ResumeSession(ctx, acp.ResumeSessionRequest{
		SessionId:  acp.SessionId(remoteID),
		Cwd:        cwd,
		McpServers: []acp.McpServer{},
	})
	if err != nil {
		return nil, nil, err
	}
	return translateConfigOptions(resp.ConfigOptions, resp.Modes), resp.Meta, nil
}

func (c *Client) forgetSession(remoteID string, target *session) {
	c.mu.Lock()
	if c.sessions[remoteID] == target {
		delete(c.sessions, remoteID)
	}
	c.mu.Unlock()
}

// ListSessions 当进程已连接且 Agent 支持 session/list 时查询远端会话列表。
// complete 为真表示已自然翻完所有分页，未因页数上限或重复游标提前截断。
func (c *Client) ListSessions(
	ctx context.Context, cwd string,
) (sessions []protocol.SessionInfo, supported, complete bool, err error) {
	c.mu.Lock()
	conn := c.conn
	canList := c.agentCaps.SessionCapabilities.List != nil
	agentID, agentName, caps := c.cfg.ID, c.cfg.Name, c.protoCaps
	c.mu.Unlock()

	if conn == nil || !canList {
		return nil, false, false, nil
	}
	req := acp.ListSessionsRequest{}
	if cwd != "" {
		req.Cwd = new(cwd)
	}
	seenCursors := make(map[string]bool)
	var out []protocol.SessionInfo
	for range 20 {
		resp, err := conn.ListSessions(ctx, req)
		if err != nil {
			return nil, true, false, c.handleRPCError(err)
		}
		c.clearAuthRequired()
		for _, item := range resp.Sessions {
			if item.SessionId == "" {
				continue
			}
			out = append(out, protocol.SessionInfo{
				SessionID:    string(item.SessionId),
				AgentID:      agentID,
				AgentName:    agentName,
				Capabilities: caps,
				Cwd:          item.Cwd,
				Title:        deref(item.Title),
				UpdatedAt:    parseUpdatedAt(item.UpdatedAt),
				Type:         protocol.SessionInteractive,
			})
		}
		if resp.NextCursor == nil || *resp.NextCursor == "" {
			return out, true, true, nil
		}
		if seenCursors[*resp.NextCursor] {
			return out, true, false, nil
		}
		seenCursors[*resp.NextCursor] = true
		req.Cursor = resp.NextCursor
	}
	return out, true, false, nil
}

// RunningSessions 返回该外部 Agent 当前内存中正在运行一轮的远端会话标识集合。
func (c *Client) RunningSessions() map[string]bool {
	c.mu.Lock()
	loaded := slices.Collect(maps.Values(c.sessions))
	c.mu.Unlock()
	if len(loaded) == 0 {
		return nil
	}
	var running map[string]bool
	for _, s := range loaded {
		s.mu.Lock()
		active := !s.invalidated && s.runState.Running
		s.mu.Unlock()
		if active {
			if running == nil {
				running = make(map[string]bool)
			}
			running[s.remoteID] = true
		}
	}
	return running
}

// CloseSession 取消订阅：空闲且队列为空时卸载并通知远端 session/close；运行中不中止。
func (c *Client) CloseSession(ctx context.Context, remoteID string) error {
	unlock := c.lockSession(remoteID)
	defer unlock()

	c.mu.Lock()
	s := c.sessions[remoteID]
	c.mu.Unlock()
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.closed = true
	idle := !s.runState.Running && len(s.queue.Items) == 0
	s.mu.Unlock()
	if idle {
		c.unloadSession(ctx, s)
	}
	return nil
}

func (c *Client) unloadIfClosed(s *session) {
	s.mu.Lock()
	shouldUnload := s.closed && !s.runState.Running && len(s.queue.Items) == 0
	s.mu.Unlock()
	if shouldUnload {
		c.unloadSession(context.Background(), s)
	}
}

func (c *Client) unloadSession(ctx context.Context, s *session) {
	c.mu.Lock()
	if c.sessions[s.remoteID] != s {
		c.mu.Unlock()
		return
	}
	delete(c.sessions, s.remoteID)
	conn := c.conn
	canClose := c.agentCaps.SessionCapabilities.Close != nil
	c.mu.Unlock()

	if conn != nil && canClose {
		_, _ = conn.CloseSession(ctx, acp.CloseSessionRequest{
			SessionId: acp.SessionId(s.remoteID),
		})
	}
}

// CloseIfIdle 在外部会话空闲且队列为空时按需卸载；若仍在运行或有待发项则返回 ErrBusy。
func (c *Client) CloseIfIdle(ctx context.Context, remoteID string, unload bool) error {
	unlock := c.lockSession(remoteID)
	defer unlock()

	c.mu.Lock()
	s := c.sessions[remoteID]
	if s == nil {
		c.mu.Unlock()
		return nil
	}
	s.mu.Lock()
	if s.busyLocked() {
		s.mu.Unlock()
		c.mu.Unlock()
		return protocol.ErrBusy
	}
	var conn *acp.ClientSideConnection
	var canClose bool
	if unload {
		s.closed = true
		delete(c.sessions, remoteID)
		conn = c.conn
		canClose = c.agentCaps.SessionCapabilities.Close != nil
	}
	s.mu.Unlock()
	c.mu.Unlock()

	if conn != nil && canClose {
		_, _ = conn.CloseSession(ctx, acp.CloseSessionRequest{
			SessionId: acp.SessionId(remoteID),
		})
	}
	return nil
}

// DeleteSession 在 Agent 支持 session/delete 时删除空闲远端会话，否则返回 ErrUnsupported。
// 会话仍在运行或有待发项时始终优先返回 ErrBusy。
func (c *Client) DeleteSession(ctx context.Context, remoteID string) error {
	unlock := c.lockSession(remoteID)
	defer unlock()

	if c.sessionBusy(remoteID) {
		return protocol.ErrBusy
	}
	conn, err := c.EnsureConnected(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	canDelete := c.agentCaps.SessionCapabilities.Delete != nil
	s := c.sessions[remoteID]
	busy := s != nil && s.busy()
	c.mu.Unlock()
	if busy {
		return protocol.ErrBusy
	}
	if !canDelete {
		return protocol.ErrUnsupported
	}
	if _, err := conn.DeleteSession(ctx, acp.DeleteSessionRequest{
		SessionId: acp.SessionId(remoteID),
	}); err != nil {
		return c.handleRPCError(err)
	}
	c.clearAuthRequired()
	if s != nil {
		s.mu.Lock()
		s.invalidated = true
		s.mu.Unlock()
		c.forgetSession(remoteID, s)
	}
	if c.opts.OnSessionRemoved != nil {
		c.opts.OnSessionRemoved(remoteID)
	}
	return nil
}

func (c *Client) sessionBusy(remoteID string) bool {
	c.mu.Lock()
	s := c.sessions[remoteID]
	busy := s != nil && s.busy()
	c.mu.Unlock()
	return busy
}

func (s *session) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busyLocked()
}

func (s *session) busyLocked() bool {
	return s.runState.Running || len(s.queue.Items) > 0 || s.replaying
}

// RenameSession 在 Agent 支持 session/set_title 时修改远端标题，否则返回 ErrUnsupported。
func (c *Client) RenameSession(ctx context.Context, remoteID, title string) error {
	conn, err := c.EnsureConnected(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	canTitle := c.agentCaps.SessionCapabilities.Title != nil
	s := c.sessions[remoteID]
	agentID, agentName, caps := c.cfg.ID, c.cfg.Name, c.protoCaps
	c.mu.Unlock()
	if !canTitle {
		return protocol.ErrUnsupported
	}
	if _, err := conn.UnstableSetSessionTitle(ctx, acp.UnstableSetSessionTitleRequest{
		SessionId: acp.SessionId(remoteID),
		Title:     title,
	}); err != nil {
		return c.handleRPCError(err)
	}
	c.clearAuthRequired()
	if s != nil {
		s.mu.Lock()
		s.title = title
		cwd := s.cwd
		s.mu.Unlock()
		c.emit(s, protocol.SessionInfoUpdate{Title: title})
		if c.opts.OnSessionTouched != nil {
			c.opts.OnSessionTouched(protocol.SessionInfo{
				SessionID: remoteID, AgentID: agentID, AgentName: agentName,
				Capabilities: caps, Cwd: cwd, Title: title,
				UpdatedAt: time.Now(), Type: protocol.SessionInteractive,
			}, true)
		}
		return nil
	}
	if c.opts.OnSessionTouched != nil {
		c.opts.OnSessionTouched(protocol.SessionInfo{
			SessionID: remoteID, AgentID: agentID, AgentName: agentName,
			Capabilities: caps, Title: title,
			UpdatedAt: time.Now(), Type: protocol.SessionInteractive,
		}, true)
	}
	return nil
}

// SetConfigOption 切换外部会话的配置项或模式。
func (c *Client) SetConfigOption(
	ctx context.Context, req protocol.SetConfigOptionRequest,
) (protocol.SetConfigOptionResponse, error) {
	conn, err := c.EnsureConnected(ctx)
	if err != nil {
		return protocol.SetConfigOptionResponse{}, err
	}
	s, err := c.lookupSession(req.SessionID)
	if err != nil {
		return protocol.SetConfigOptionResponse{}, err
	}
	if req.ConfigID == virtualModeConfigID {
		return c.setVirtualMode(ctx, conn, s, req.Value)
	}
	acpReq := buildSetConfigRequest(req)
	resp, err := conn.SetSessionConfigOption(ctx, acpReq)
	if err != nil {
		return protocol.SetConfigOptionResponse{}, c.handleRPCError(err)
	}
	c.clearAuthRequired()
	s.mu.Lock()
	s.options = translateConfigOptions(resp.ConfigOptions, nil)
	options := slices.Clone(s.options)
	s.mu.Unlock()
	c.emit(s, protocol.ConfigOptionUpdate{ConfigOptions: options})
	return protocol.SetConfigOptionResponse{ConfigOptions: options}, nil
}

func (c *Client) setVirtualMode(
	ctx context.Context, conn *acp.ClientSideConnection, s *session, modeID string,
) (protocol.SetConfigOptionResponse, error) {
	if _, err := conn.SetSessionMode(ctx, acp.SetSessionModeRequest{
		SessionId: acp.SessionId(s.remoteID),
		ModeId:    acp.SessionModeId(modeID),
	}); err != nil {
		return protocol.SetConfigOptionResponse{}, c.handleRPCError(err)
	}
	c.clearAuthRequired()
	options := s.applyModeChange(modeID)
	c.emit(s, protocol.ConfigOptionUpdate{ConfigOptions: options})
	return protocol.SetConfigOptionResponse{ConfigOptions: options}, nil
}

func buildSetConfigRequest(req protocol.SetConfigOptionRequest) acp.SetSessionConfigOptionRequest {
	var acpReq acp.SetSessionConfigOptionRequest
	if req.BoolValue != nil {
		acpReq.Boolean = &acp.SetSessionConfigOptionBoolean{
			SessionId: acp.SessionId(req.SessionID),
			ConfigId:  acp.SessionConfigId(req.ConfigID),
			Type:      protocol.ConfigTypeBoolean,
			Value:     *req.BoolValue,
		}
		return acpReq
	}
	acpReq.ValueId = &acp.SetSessionConfigOptionValueId{
		SessionId: acp.SessionId(req.SessionID),
		ConfigId:  acp.SessionConfigId(req.ConfigID),
		Value:     acp.SessionConfigValueId(req.Value),
	}
	return acpReq
}

func (c *Client) lookupSession(remoteID string) (*session, error) {
	c.mu.Lock()
	s := c.sessions[remoteID]
	c.mu.Unlock()
	if s == nil {
		return nil, protocol.ErrNotFound
	}
	s.mu.Lock()
	invalid := s.invalidated
	s.mu.Unlock()
	if invalid {
		return nil, protocol.ErrNotFound
	}
	return s, nil
}

func (c *Client) buildSessionStateLocked(s *session) protocol.SessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return protocol.SessionState{
		Epoch:        s.epoch,
		AgentID:      c.cfg.ID,
		AgentName:    c.cfg.Name,
		AgentStatus:  c.status,
		AgentError:   c.errText,
		AgentStderr:  c.stderr,
		Auth:         cloneAuth(c.auth),
		Capabilities: c.protoCaps,
		Cwd:          s.cwd,
		Title:        s.title,
		Commands:     slices.Clone(s.commands),
		Usage:        s.usage,
		Run:          s.runState,
		Queue:        s.queueSnapshotLocked(),
		Plans:        slices.Clone(s.plans),
	}
}

func (c *Client) emit(s *session, updates ...protocol.Update) {
	if len(updates) == 0 {
		return
	}
	items := make([]seqUpdate, len(updates))
	for i, u := range updates {
		items[i] = seqUpdate{update: u}
	}
	c.emitSeq(s, items...)
}

func (c *Client) emitLocked(s *session, updates ...protocol.Update) {
	if len(updates) == 0 {
		return
	}
	items := make([]seqUpdate, len(updates))
	for i, u := range updates {
		items[i] = seqUpdate{update: u}
	}
	c.emitSeqLocked(s, items...)
}

func (c *Client) emitSeq(s *session, items ...seqUpdate) {
	if c.opts.OnNotify == nil || len(items) == 0 {
		return
	}
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	c.emitSeqLocked(s, items...)
}

func (c *Client) emitSeqLocked(s *session, items ...seqUpdate) {
	if c.opts.OnNotify == nil || len(items) == 0 {
		return
	}
	for _, it := range items {
		c.opts.OnNotify(protocol.Notification{
			SessionID: s.remoteID, Epoch: s.epoch, Seq: it.seq, Update: it.update,
		})
	}
}

func (c *Client) touchSession(s *session, titleExplicit bool) {
	s.mu.Lock()
	running := s.runState.Running
	s.mu.Unlock()
	c.touchSessionWithRunning(s, titleExplicit, running)
}

// touchSessionWithRunning 同步刷新路由层本地索引并向未订阅连接广播列表与运行态变化。
// 轮次启停时在持有 s.emitMu 期间调用，以保证运行态广播与流式状态通知严格有序；
// 该路径只做单条索引更新与轻量转发，不回调会话锁。
func (c *Client) touchSessionWithRunning(s *session, titleExplicit, running bool) {
	if c.opts.OnSessionTouched == nil {
		return
	}
	s.mu.Lock()
	if !s.saved {
		s.mu.Unlock()
		return
	}
	cwd, title := s.cwd, s.title
	s.mu.Unlock()

	c.mu.Lock()
	info := protocol.SessionInfo{
		SessionID:    s.remoteID,
		AgentID:      c.cfg.ID,
		AgentName:    c.cfg.Name,
		Capabilities: c.protoCaps,
		Cwd:          cwd,
		Title:        title,
		UpdatedAt:    time.Now(),
		Running:      running,
		Type:         protocol.SessionInteractive,
	}
	c.mu.Unlock()
	c.opts.OnSessionTouched(info, titleExplicit)
}

func (s *session) applyModeChange(modeID string) []protocol.ConfigOption {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.options {
		if s.options[i].ID == virtualModeConfigID ||
			s.options[i].Category == protocol.ConfigCategoryMode {
			s.options[i].CurrentValue = modeID
		}
	}
	return slices.Clone(s.options)
}

func (s *session) nextMessageIDLocked(prefix string) string {
	s.msgSeq++
	return prefix + strconv.Itoa(s.msgSeq)
}

func (c *Client) handleSessionUpdate(remoteID string, u acp.SessionUpdate) {
	s, err := c.lookupSession(remoteID)
	if err != nil {
		return
	}
	s.mu.Lock()
	updates, touched := s.applyACPUpdateLocked(u)
	replaying := s.replaying
	items := make([]seqUpdate, len(updates))
	for i, up := range updates {
		items[i] = seqUpdate{seq: s.appendHistoryLocked(up), update: up}
	}
	s.mu.Unlock()

	if len(items) == 0 {
		return
	}
	if !replaying {
		c.emitSeq(s, items...)
	}
	if touched {
		c.touchSession(s, true)
	}
}

const (
	pendingNone uint8 = iota
	pendingAgentText
	pendingThoughtText
	pendingUserText
)

// pendingEntryLocked 返回尚未固化的流式缓冲只读视图，供读路径直接合成快照而不打断流式合并。
func (s *session) pendingEntryLocked() (historyEntry, bool) {
	if s.pendingKind == pendingNone {
		return historyEntry{}, false
	}
	text := s.pendingText.String()
	var up protocol.Update
	switch s.pendingKind {
	case pendingAgentText:
		up = protocol.AgentMessageChunk{
			MessageID: s.pendingMsgID,
			Content:   protocol.Text(text),
			At:        s.pendingAt,
		}
	case pendingThoughtText:
		up = protocol.AgentThoughtChunk{
			MessageID: s.pendingMsgID,
			Content:   protocol.Text(text),
		}
	case pendingUserText:
		up = protocol.UserMessageChunk{
			MessageID: s.pendingMsgID,
			Content:   protocol.Text(text),
			At:        s.pendingAt,
		}
	}
	return historyEntry{seq: s.pendingSeq, update: up}, true
}

func (s *session) flushPendingHistoryLocked() {
	entry, ok := s.pendingEntryLocked()
	if !ok {
		return
	}
	s.pendingText.Reset()
	s.history = append(s.history, entry)
	s.pendingKind = pendingNone
	s.pendingMsgID = ""
	s.pendingSeq = 0
	s.pendingAt = time.Time{}
}

func (s *session) appendPendingTextLocked(kind uint8, msgID, text string, at time.Time) int64 {
	s.histSeq++
	if s.pendingKind == kind && s.pendingMsgID == msgID {
		s.pendingSeq = s.histSeq
		s.pendingText.WriteString(text)
		// 仅助手回复沿用最新时间，用户消息保留首块时间戳。
		if kind == pendingAgentText && !at.IsZero() {
			s.pendingAt = at
		}
		return s.histSeq
	}
	s.flushPendingHistoryLocked()
	s.pendingKind = kind
	s.pendingMsgID = msgID
	s.pendingSeq = s.histSeq
	s.pendingAt = at
	s.pendingText.WriteString(text)
	return s.histSeq
}

func (s *session) appendHistoryLocked(up protocol.Update) int64 {
	switch u := up.(type) {
	case protocol.AgentMessageChunk:
		if u.Content.Type == protocol.ContentText {
			return s.appendPendingTextLocked(pendingAgentText, u.MessageID, u.Content.Text, u.At)
		}
	case protocol.AgentThoughtChunk:
		if u.Content.Type == protocol.ContentText {
			return s.appendPendingTextLocked(
				pendingThoughtText, u.MessageID, u.Content.Text, time.Time{},
			)
		}
	case protocol.UserMessageChunk:
		if u.Skill == "" && u.Content.Type == protocol.ContentText {
			return s.appendPendingTextLocked(pendingUserText, u.MessageID, u.Content.Text, u.At)
		}
	case protocol.CompactionUpdate:
		s.flushPendingHistoryLocked()
		s.histSeq++
		// 移除旧条目并追加到尾部，维持 s.history 按 seq 严格升序以保证二分分页正确。
		for i := len(s.history) - 1; i >= 0; i-- {
			if prev, ok := s.history[i].update.(protocol.CompactionUpdate); ok &&
				prev.CompactionID == u.CompactionID {
				s.history = slices.Delete(s.history, i, i+1)
				break
			}
		}
		s.history = append(s.history, historyEntry{seq: s.histSeq, update: u})
		return s.histSeq
	case protocol.ToolCall, protocol.ToolCallUpdate, protocol.Notice:
	default:
		return 0
	}
	s.flushPendingHistoryLocked()
	s.histSeq++
	s.history = append(s.history, historyEntry{seq: s.histSeq, update: up})
	return s.histSeq
}

func (s *session) applyACPUpdateLocked(u acp.SessionUpdate) ([]protocol.Update, bool) {
	// 尚未发出首条用户消息的新会话只保留命令、配置与用量等准备态元信息，
	// 防止外部 Agent 在 session/new 后主动推送启动消息把空白页提前拉进会话。
	if !s.saved && !s.replaying {
		return s.applyReadyMetaUpdateLocked(u), false
	}
	if updates, ok := s.applyContentUpdateLocked(u); ok {
		return updates, false
	}
	if updates, ok := s.applyToolOrPlanUpdateLocked(u); ok {
		return updates, false
	}
	if updates := s.applyReadyMetaUpdateLocked(u); len(updates) > 0 {
		return updates, false
	}
	return s.applyMetaUpdateLocked(u)
}

func (s *session) applyContentUpdateLocked(u acp.SessionUpdate) ([]protocol.Update, bool) {
	switch {
	case u.UserMessageChunk != nil:
		if !s.replaying {
			return nil, true
		}
		s.activeAgentMsg = ""
		blk, ok := translateContentBlock(u.UserMessageChunk.Content)
		if !ok {
			return nil, true
		}
		msgID := s.userMessageIDLocked(u.UserMessageChunk.MessageId)
		return []protocol.Update{protocol.UserMessageChunk{
			MessageID: msgID, Content: blk, At: time.Now(),
		}}, true
	case u.AgentMessageChunk != nil:
		s.activeUserMsg = ""
		blk, ok := translateContentBlock(u.AgentMessageChunk.Content)
		if !ok {
			return nil, true
		}
		return []protocol.Update{protocol.AgentMessageChunk{
			MessageID: s.agentMessageIDLocked(u.AgentMessageChunk.MessageId),
			Content:   blk,
			At:        time.Now(),
		}}, true
	case u.AgentThoughtChunk != nil:
		s.activeUserMsg = ""
		blk, ok := translateContentBlock(u.AgentThoughtChunk.Content)
		if !ok {
			return nil, true
		}
		return []protocol.Update{protocol.AgentThoughtChunk{
			MessageID: s.agentMessageIDLocked(u.AgentThoughtChunk.MessageId),
			Content:   blk,
		}}, true
	}
	return nil, false
}

func (s *session) applyToolOrPlanUpdateLocked(u acp.SessionUpdate) ([]protocol.Update, bool) {
	switch {
	case u.ToolCall != nil:
		s.activeUserMsg = ""
		tc := u.ToolCall
		return []protocol.Update{protocol.ToolCall{
			ToolCallID: string(tc.ToolCallId),
			Name:       deref(tc.Name),
			Title:      tc.Title,
			Kind:       translateToolKind(tc.Kind),
			Status:     translateToolStatus(tc.Status),
			RawInput:   rawJSON(tc.RawInput),
			Locations:  translateToolLocations(tc.Locations),
			Content:    translateToolContents(tc.Content),
		}}, true
	case u.ToolCallUpdate != nil:
		s.activeUserMsg = ""
		return []protocol.Update{translateToolCallUpdate(u.ToolCallUpdate)}, true
	case u.Plan != nil:
		p := protocol.PlanState{Entries: translatePlanEntries(u.Plan.Entries)}
		s.upsertPlanLocked(p)
		return []protocol.Update{protocol.PlanUpdate{Plan: p}}, true
	case u.PlanUpdate != nil:
		p, ok := translatePlanUpdate(u.PlanUpdate)
		if !ok {
			return nil, true
		}
		s.upsertPlanLocked(p)
		return []protocol.Update{protocol.PlanUpdate{Plan: p}}, true
	case u.PlanRemoved != nil:
		id := string(u.PlanRemoved.PlanId)
		s.plans = slices.DeleteFunc(s.plans, func(p protocol.PlanState) bool {
			return p.ID == id
		})
		return []protocol.Update{protocol.PlanUpdate{
			Plan: protocol.PlanState{ID: id}, Removed: true,
		}}, true
	}
	return nil, false
}

func (s *session) applyReadyMetaUpdateLocked(u acp.SessionUpdate) []protocol.Update {
	switch {
	case u.AvailableCommandsUpdate != nil:
		cmds := translateCommands(u.AvailableCommandsUpdate.AvailableCommands)
		s.commands = cmds
		return []protocol.Update{protocol.AvailableCommandsUpdate{Commands: cmds}}
	case u.ConfigOptionUpdate != nil:
		s.options = translateConfigOptions(u.ConfigOptionUpdate.ConfigOptions, nil)
		return []protocol.Update{protocol.ConfigOptionUpdate{
			ConfigOptions: slices.Clone(s.options),
		}}
	case u.CurrentModeUpdate != nil:
		modeID := string(u.CurrentModeUpdate.CurrentModeId)
		changed := false
		for i := range s.options {
			if s.options[i].ID == virtualModeConfigID ||
				s.options[i].Category == protocol.ConfigCategoryMode {
				s.options[i].CurrentValue = modeID
				changed = true
			}
		}
		if !changed {
			return nil
		}
		return []protocol.Update{protocol.ConfigOptionUpdate{
			ConfigOptions: slices.Clone(s.options),
		}}
	case u.UsageUpdate != nil:
		s.usage = protocol.Usage{
			Used:          int64(u.UsageUpdate.Used),
			ContextWindow: int64(u.UsageUpdate.Size),
		}
		return []protocol.Update{protocol.UsageUpdate{Usage: s.usage}}
	}
	return nil
}

func (s *session) applyMetaUpdateLocked(u acp.SessionUpdate) ([]protocol.Update, bool) {
	switch {
	case u.SessionInfoUpdate != nil:
		if title, ok := u.SessionInfoUpdate.Title.Value(); ok && title != "" {
			s.title, s.saved = title, true
			return []protocol.Update{protocol.SessionInfoUpdate{Title: title}}, true
		}
	case u.Notice != nil:
		title := u.Notice.Title
		if desc := deref(u.Notice.Description); desc != "" {
			title += "：" + desc
		}
		return []protocol.Update{protocol.Notice{
			Severity: string(u.Notice.Severity), Title: title,
		}}, false
	case u.CompactionUpdate != nil:
		return s.applyCompactionUpdateLocked(u.CompactionUpdate), false
	case u.CompactionSummaryChunk != nil:
		return s.applyCompactionChunkLocked(u.CompactionSummaryChunk), false
	}
	return nil, false
}

func translateToolCallUpdate(tu *acp.SessionToolCallUpdate) protocol.ToolCallUpdate {
	up := protocol.ToolCallUpdate{ToolCallID: string(tu.ToolCallId)}
	if v, ok := tu.Title.Value(); ok {
		up.Title = v
	}
	if v, ok := tu.Kind.Value(); ok {
		up.Kind = translateToolKind(v)
	}
	if v, ok := tu.Status.Value(); ok {
		up.Status = translateToolStatus(v)
	}
	if v, ok := tu.RawInput.Value(); ok {
		up.RawInput = rawJSON(v)
	}
	if v, ok := tu.RawOutput.Value(); ok {
		up.RawOutput = rawJSON(v)
	}
	if v, ok := tu.Locations.Value(); ok {
		up.Locations = translateToolLocations(v)
	}
	if v, ok := tu.Content.Value(); ok {
		up.Content = translateToolContents(v)
	}
	return up
}

func translatePlanUpdate(u *acp.SessionPlanUpdate) (protocol.PlanState, bool) {
	switch {
	case u.Plan.Items != nil:
		return protocol.PlanState{
			ID:      string(u.Plan.Items.PlanId),
			Entries: translatePlanEntries(u.Plan.Items.Entries),
		}, true
	case u.Plan.Markdown != nil:
		return protocol.PlanState{
			ID:       string(u.Plan.Markdown.PlanId),
			Title:    deref(u.Plan.Markdown.Path),
			Markdown: u.Plan.Markdown.Content,
		}, true
	}
	return protocol.PlanState{}, false
}

func (s *session) userMessageIDLocked(id *acp.MessageId) string {
	if id != nil && *id != "" {
		s.activeUserMsg = string(*id)
		return s.activeUserMsg
	}
	if s.activeUserMsg == "" {
		s.activeUserMsg = s.nextMessageIDLocked("u")
	}
	return s.activeUserMsg
}

func (s *session) agentMessageIDLocked(id *acp.MessageId) string {
	if id != nil && *id != "" {
		s.activeAgentMsg = string(*id)
		return s.activeAgentMsg
	}
	if s.activeAgentMsg == "" {
		s.activeAgentMsg = s.nextMessageIDLocked("a")
	}
	return s.activeAgentMsg
}

func (s *session) upsertPlanLocked(p protocol.PlanState) {
	i := slices.IndexFunc(s.plans, func(x protocol.PlanState) bool { return x.ID == p.ID })
	if i >= 0 {
		s.plans[i] = p
		return
	}
	s.plans = append(s.plans, p)
}

func (s *session) applyCompactionUpdateLocked(u *acp.SessionCompactionUpdate) []protocol.Update {
	s.activeUserMsg, s.activeAgentMsg = "", ""
	id := string(u.CompactionId)
	st := s.compactions[id]
	if st == nil {
		st = &compactionState{}
		s.compactions[id] = st
	}
	st.status = protocol.CompactionStatus(u.Status)
	if u.Error.IsNull() {
		st.errText = ""
	} else if v, ok := u.Error.Value(); ok {
		st.errText = v
	}
	if u.Summary.IsNull() {
		st.summary.Reset()
	} else if blocks, ok := u.Summary.Value(); ok {
		st.summary.Reset()
		for _, b := range blocks {
			if pb, ok := translateContentBlock(b); ok && pb.Text != "" {
				st.summary.WriteString(pb.Text)
			}
		}
	}
	return []protocol.Update{protocol.CompactionUpdate{
		CompactionID: id,
		Status:       st.status,
		Summary:      st.summary.String(),
		Error:        st.errText,
	}}
}

func (s *session) applyCompactionChunkLocked(
	u *acp.SessionUpdateCompactionSummaryChunk,
) []protocol.Update {
	s.activeUserMsg, s.activeAgentMsg = "", ""
	id := string(u.CompactionId)
	st := s.compactions[id]
	if st == nil {
		st = &compactionState{status: protocol.CompactionInProgress}
		s.compactions[id] = st
	}
	if pb, ok := translateContentBlock(u.Content); ok && pb.Text != "" {
		st.summary.WriteString(pb.Text)
	}
	return []protocol.Update{protocol.CompactionUpdate{
		CompactionID: id,
		Status:       st.status,
		Summary:      st.summary.String(),
		Error:        st.errText,
	}}
}

func checkCwd(cwd string) error {
	if !filepath.IsAbs(cwd) {
		return fmt.Errorf("会话工作目录 %q 不是绝对路径", cwd)
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return fmt.Errorf("检查会话工作目录 %s 失败: %w", cwd, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("会话工作目录 %s 不是目录", cwd)
	}
	return nil
}
