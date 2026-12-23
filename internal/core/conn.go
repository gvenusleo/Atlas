package core

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/store"
)

// listPage 是 ListSessions 一页的会话数。
const listPage = 100

// conn 是一个客户端连接：实现 protocol.Service，它订阅的会话的更新推给 sub。
// 运行、取消、换配置与关闭只对这个连接订阅着的会话有效：会话要先在这个连接上新建或打开。
// 会话本身由核心持有，卸载或失效之后，连接上的后续请求同样得到 ErrNotFound。
type conn struct {
	core *Core
	sub  protocol.Subscriber
}

// Close 将该连接从 Core 连接表摘除并清理其尚未显式关闭的会话订阅，
// 避免远端断连清理超时或直接 Close 连接时泄漏订阅者引用与滞留空闲会话。
func (c *conn) Close() error {
	c.core.mu.Lock()
	c.core.conns = slices.DeleteFunc(c.core.conns, func(item *conn) bool { return item == c })
	loaded := slices.Collect(maps.Values(c.core.sessions))
	c.core.mu.Unlock()

	var subIDs []string
	for _, s := range loaded {
		if s.subscribed(c) {
			subIDs = append(subIDs, s.id)
		}
	}
	for _, id := range subIDs {
		_ = c.core.release(context.Background(), id, c)
	}
	return nil
}

// session 返回这个连接订阅着的会话。
func (c *conn) session(id string) (*session, error) {
	s, err := c.core.lookup(id)
	if err != nil || !s.subscribed(c) {
		return nil, protocol.ErrNotFound
	}
	return s, nil
}

func (c *conn) NewSession(
	_ context.Context, req protocol.NewSessionRequest,
) (protocol.NewSessionResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.NewSessionResponse{}, err
	}
	defer end()
	s, err := c.core.create(req)
	if err != nil {
		return protocol.NewSessionResponse{}, err
	}
	options, err := s.options()
	if err != nil {
		return protocol.NewSessionResponse{}, err
	}
	state := c.core.adopt(s, c)
	return protocol.NewSessionResponse{SessionID: s.id, ConfigOptions: options, State: state}, nil
}

func (c *conn) OpenSession(
	ctx context.Context, req protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.OpenSessionResponse{}, err
	}
	defer end()
	return c.core.open(ctx, req.SessionID, c)
}

func (c *conn) ListSessions(
	ctx context.Context, req protocol.ListSessionsRequest,
) (protocol.ListSessionsResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.ListSessionsResponse{}, err
	}
	defer end()
	limit := listPage
	if req.All {
		if req.Cursor != "" {
			return protocol.ListSessionsResponse{}, errors.New("读取全部会话时不能指定游标")
		}
		limit = -1 // SQLite 的负数 LIMIT 读取同一快照中的所有匹配记录。
	}
	var before *store.Cursor
	if req.Cursor != "" {
		at, id, _ := strings.Cut(req.Cursor, "/")
		ms, err := strconv.ParseInt(at, 10, 64)
		if err != nil {
			return protocol.ListSessionsResponse{}, errors.New("游标格式不对")
		}
		before = &store.Cursor{UpdatedAt: time.UnixMilli(ms), ID: id}
	}
	filter := store.Filter{
		Cwd: req.Cwd, Type: string(cmp.Or(req.Type, protocol.SessionInteractive)),
		OwnerID: req.OwnerID,
	}
	infos, err := c.core.db.List(ctx, filter, before, limit)
	if err != nil {
		return protocol.ListSessionsResponse{}, err
	}
	running := c.core.runningSessions()
	var resp protocol.ListSessionsResponse
	for _, info := range infos {
		resp.Sessions = append(resp.Sessions, protocol.SessionInfo{
			SessionID: info.ID, AgentName: "Atlas", Capabilities: protocol.BuiltinCapabilities(),
			Cwd: info.Cwd, Title: info.Title, UpdatedAt: info.UpdatedAt,
			Running: running[info.ID],
			Type:    protocol.SessionType(info.Type), OwnerID: info.OwnerID,
		})
	}
	if !req.All && len(infos) == listPage {
		last := infos[len(infos)-1]
		resp.NextCursor = strconv.FormatInt(last.UpdatedAt.UnixMilli(), 10) + "/" + last.ID
	}
	return resp, nil
}

// DeleteSession 删除空闲的会话；会话不存在时什么也不做。
// 删除不要求这个连接打开过它。
func (c *conn) DeleteSession(ctx context.Context, req protocol.DeleteSessionRequest) error {
	end, err := c.core.begin()
	if err != nil {
		return err
	}
	defer end()
	unlock, err := c.core.lockSession(ctx, req.SessionID)
	if err != nil {
		return err
	}
	defer unlock()
	s, _ := c.core.lookup(req.SessionID)
	if s != nil {
		done, err := s.begin()
		if err != nil {
			return err
		}
		defer done()
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	err = c.core.db.Delete(ctx, req.SessionID)
	if err != nil && !errors.Is(err, store.ErrNotFound) { // 还没保存的新会话不在库里
		return err
	}
	if s != nil {
		s.mu.Lock()
		s.runState.Invalidated = true
		sideSubs, sideTerm := s.invalidateSideChatLocked()
		s.mu.Unlock()
		c.core.forget(s)
		if sideTerm != nil {
			s.deliverRaw(sideSubs, *sideTerm)
		}
	}
	return nil
}

// CloseSession 取消这个连接对会话的订阅，不影响正在进行的一轮。
func (c *conn) CloseSession(ctx context.Context, req protocol.CloseSessionRequest) error {
	end, err := c.core.begin()
	if err != nil {
		return err
	}
	defer end()
	return c.core.release(ctx, req.SessionID, c)
}

// RenameSession 修改标题；订阅该会话的连接都会收到新标题。不要求当前连接打开过它。
func (c *conn) RenameSession(ctx context.Context, req protocol.RenameSessionRequest) error {
	end, err := c.core.begin()
	if err != nil {
		return err
	}
	defer end()
	if err := c.core.db.Rename(ctx, req.SessionID, req.Title); err != nil {
		return mapStoreError(err)
	}
	if s, err := c.core.lookup(req.SessionID); err == nil {
		s.broadcast(protocol.SessionInfoUpdate{Title: req.Title})
	}
	return nil
}

func (c *conn) SendPrompt(
	_ context.Context, req protocol.SendPromptRequest,
) (protocol.SendPromptResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.SendPromptResponse{}, err
	}
	defer end()
	s, err := c.session(req.SessionID)
	if err != nil {
		return protocol.SendPromptResponse{}, err
	}
	return protocol.SendPromptResponse{}, s.sendPrompt(req)
}

func (c *conn) UpdateQueuedPrompt(_ context.Context, req protocol.UpdateQueuedPromptRequest) error {
	return c.withPromptQueue(req.SessionID, func(s *session) error {
		return s.changeQueuedPrompt(req.ID, req.Version, &req.Prompt)
	})
}

func (c *conn) DeleteQueuedPrompt(_ context.Context, req protocol.DeleteQueuedPromptRequest) error {
	return c.withPromptQueue(req.SessionID, func(s *session) error {
		return s.changeQueuedPrompt(req.ID, req.Version, nil)
	})
}

func (c *conn) ResumePromptQueue(_ context.Context, req protocol.ResumePromptQueueRequest) error {
	return c.withPromptQueue(req.SessionID, (*session).resumePromptQueue)
}

func (c *conn) withPromptQueue(id string, action func(*session) error) error {
	end, err := c.core.begin()
	if err != nil {
		return err
	}
	defer end()
	s, err := c.session(id)
	if err != nil {
		return err
	}
	defer c.core.unloadIfIdle(s)
	return action(s)
}

func (c *conn) CancelTurn(_ context.Context, req protocol.CancelTurnRequest) error {
	end, err := c.core.begin()
	if err != nil {
		return err
	}
	defer end()
	s, err := c.session(req.SessionID)
	if err != nil {
		return err
	}
	s.cancelTurn(req.RunID)
	return nil
}

func (c *conn) SendSidePrompt(
	_ context.Context, req protocol.SendSidePromptRequest,
) (protocol.SendSidePromptResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.SendSidePromptResponse{}, err
	}
	defer end()
	s, err := c.session(req.SessionID)
	if err != nil {
		return protocol.SendSidePromptResponse{}, err
	}
	run, err := s.sendSidePrompt(req.Prompt)
	if err != nil {
		return protocol.SendSidePromptResponse{}, err
	}
	return protocol.SendSidePromptResponse{Run: run}, nil
}

func (c *conn) CancelSideTurn(_ context.Context, req protocol.CancelSideTurnRequest) error {
	end, err := c.core.begin()
	if err != nil {
		return err
	}
	defer end()
	s, err := c.session(req.SessionID)
	if err != nil {
		return err
	}
	s.cancelSideTurn(req.RunID)
	return nil
}

func (c *conn) ClearSideChat(_ context.Context, req protocol.ClearSideChatRequest) error {
	end, err := c.core.begin()
	if err != nil {
		return err
	}
	defer end()
	s, err := c.session(req.SessionID)
	if err != nil {
		return err
	}
	s.clearSideChat()
	return nil
}

func (c *conn) SetConfigOption(
	ctx context.Context, req protocol.SetConfigOptionRequest,
) (protocol.SetConfigOptionResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.SetConfigOptionResponse{}, err
	}
	defer end()
	s, err := c.session(req.SessionID)
	if err != nil {
		return protocol.SetConfigOptionResponse{}, err
	}
	options, err := s.setConfig(ctx, c, req.ConfigID, req.Value, req.Thinking)
	c.core.unloadIfIdle(s) // 期间若所有订阅者都关闭了会话，现在可以卸载
	return protocol.SetConfigOptionResponse{ConfigOptions: options}, err
}

func (c *conn) ListHistory(
	ctx context.Context, req protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.ListHistoryResponse{}, err
	}
	defer end()
	records, err := c.core.db.Page(ctx, req.SessionID, req.Before, req.Limit)
	if err != nil || len(records) == 0 {
		return protocol.ListHistoryResponse{}, mapStoreError(err)
	}
	updates, err := c.core.historyUpdates(ctx, req.SessionID, records)
	if err != nil {
		return protocol.ListHistoryResponse{}, err
	}
	return protocol.ListHistoryResponse{Updates: updates, Oldest: records[0].Seq}, nil
}

func (c *conn) ListUserMessages(
	ctx context.Context, req protocol.ListUserMessagesRequest,
) (protocol.ListUserMessagesResponse, error) {
	end, err := c.core.begin()
	if err != nil {
		return protocol.ListUserMessagesResponse{}, err
	}
	defer end()
	users, err := c.core.db.ListKind(ctx, req.SessionID, kindUser, req.Before)
	if err != nil {
		return protocol.ListUserMessagesResponse{}, mapStoreError(err)
	}
	if len(users) == 0 {
		return protocol.ListUserMessagesResponse{}, nil
	}
	resp := protocol.ListUserMessagesResponse{
		Messages: make([]protocol.UserMessageSummary, 0, len(users)),
	}
	ranges := make([][2]int64, 0, len(users))
	for i, r := range users {
		m, err := decode(req.SessionID, r)
		if err != nil {
			return protocol.ListUserMessagesResponse{}, err
		}
		user, ok := m.(agent.UserMessage)
		if !ok {
			continue
		}
		var toSeq int64
		if i+1 < len(users) {
			toSeq = users[i+1].Seq - 1
		} else if req.Before > 0 {
			toSeq = req.Before - 1
		}
		resp.Messages = append(resp.Messages, userMessageSummary(r.Seq, user))
		ranges = append(ranges, [2]int64{r.Seq + 1, toSeq})
	}
	if err := c.fillLastAssistantReplies(ctx, req.SessionID, ranges, resp.Messages); err != nil {
		return protocol.ListUserMessagesResponse{}, err
	}
	return resp, nil
}

func (c *conn) ListAgents(
	_ context.Context, _ protocol.ListAgentsRequest,
) (protocol.ListAgentsResponse, error) {
	return protocol.ListAgentsResponse{
		Agents: []protocol.AgentInfo{{
			Name:         "Atlas",
			Kind:         protocol.AgentBuiltin,
			Status:       protocol.AgentReady,
			Default:      true,
			Capabilities: protocol.BuiltinCapabilities(),
		}},
	}, nil
}

func (c *conn) ReconnectAgent(_ context.Context, _ protocol.ReconnectAgentRequest) error {
	return protocol.ErrUnsupported
}

func (c *conn) AuthenticateAgent(_ context.Context, _ protocol.AuthenticateAgentRequest) error {
	return protocol.ErrUnsupported
}

func (c *conn) ReloadAgents(_ context.Context, _ protocol.ReloadAgentsRequest) error {
	return nil
}

func (c *conn) TestAgent(
	_ context.Context, _ protocol.TestAgentRequest,
) (protocol.TestAgentResponse, error) {
	return protocol.TestAgentResponse{}, protocol.ErrUnsupported
}

func (c *conn) GetAgentQuota(
	_ context.Context, _ protocol.GetAgentQuotaRequest,
) (protocol.GetAgentQuotaResponse, error) {
	return protocol.GetAgentQuotaResponse{}, protocol.ErrUnsupported
}

// fillLastAssistantReplies 复用单次只读查询逐轮倒序扫描助手记录，找到首条非空回复文本即停止，
// 避免读入中间工具调用大正文。
func (c *conn) fillLastAssistantReplies(
	ctx context.Context, sessionID string, ranges [][2]int64,
	messages []protocol.UserMessageSummary,
) error {
	err := c.core.db.ScanKindRangesReverse(
		ctx, sessionID, kindAssistant, ranges,
		func(i int, r store.Record) (bool, error) {
			m, err := decode(sessionID, r)
			if err != nil {
				return false, err
			}
			a, ok := m.(agent.AssistantMessage)
			if !ok {
				return true, nil
			}
			if text := agent.TextOf(a.Content); strings.TrimSpace(text) != "" {
				messages[i].Reply = text
				return false, nil
			}
			return true, nil
		},
	)
	return mapStoreError(err)
}
