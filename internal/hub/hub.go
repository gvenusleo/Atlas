// Package hub 汇聚内置 core 与外部 ACP 客户端，向 gui 暴露统一的 protocol.Service。
package hub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gvenusleo/atlas/internal/acpclient"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	acpPrefix       = "acp:"
	testTimeout     = 10 * time.Second
	listSyncTimeout = 3 * time.Second
)

// Options 配置 Hub 的内置后端、配置目录与外部客户端选项。
type Options struct {
	ConfigDir     string
	ClientName    string
	ClientVersion string
	Dial          acpclient.DialFunc
}

// Hub 持有内置后端连接工厂、各外部 ACP 客户端与本地外部会话索引。
type Hub struct {
	builtin      func(protocol.Subscriber) protocol.Service
	opts         Options
	index        *sessionIndex
	organization *sessionOrganization

	reloadMu sync.Mutex // 串行化 Reload 与 Close，防止关闭后复活子进程

	mu      sync.RWMutex
	closed  bool
	cfg     *config.AgentsConfig
	clients map[string]*acpclient.Client
	conns   []*conn
}

// New 创建多后端路由 Hub 并加载外部 Agent 配置（不立即拉起外部子进程）。
func New(builtin func(protocol.Subscriber) protocol.Service, opts Options) *Hub {
	if opts.ConfigDir == "" {
		if dir, err := config.Dir(); err == nil {
			opts.ConfigDir = dir
		}
	}
	h := &Hub{
		builtin:      builtin,
		opts:         opts,
		index:        loadSessionIndex(opts.ConfigDir),
		organization: loadSessionOrganization(opts.ConfigDir),
		cfg:          &config.AgentsConfig{},
		clients:      make(map[string]*acpclient.Client),
	}
	if err := h.Reload(); err != nil {
		log.Printf("加载外部 Agent 配置失败，将仅使用内置 Atlas: %v", err)
	}
	return h
}

// Connect 创建一个绑定 sub 的统一 protocol.Service 连接。
func (h *Hub) Connect(sub protocol.Subscriber) protocol.Service {
	c := &conn{
		hub:        h,
		builtin:    h.builtin(protocol.SessionSubscriber{Subscriber: sub, Organizer: h}),
		sub:        sub,
		subscribed: make(map[string]bool),
	}
	h.mu.Lock()
	h.conns = append(h.conns, c)
	h.mu.Unlock()
	return c
}

// Close 关闭全部外部 ACP 客户端子进程并在 ctx 期限内等待收尾。
func (h *Hub) Close(ctx context.Context) error {
	h.reloadMu.Lock()
	defer h.reloadMu.Unlock()

	h.mu.Lock()
	h.closed = true
	clients := slices.Collect(maps.Values(h.clients))
	clear(h.clients)
	h.mu.Unlock()

	var errs []error
	for _, cli := range clients {
		errs = append(errs, cli.Close(ctx))
	}
	return errors.Join(errs...)
}

// Reload 读取 agents.json 并增量更新外部 Agent 客户端池。
func (h *Hub) Reload() error {
	h.reloadMu.Lock()
	defer h.reloadMu.Unlock()

	h.mu.RLock()
	closed := h.closed
	h.mu.RUnlock()
	if closed {
		return protocol.ErrClosed
	}

	cfg, err := config.LoadAgentsFrom(h.opts.ConfigDir)
	if err != nil {
		return err
	}
	desired := make(map[string]config.AgentConfig, len(cfg.Agents))
	for _, a := range cfg.Agents {
		if a.Enabled {
			desired[a.ID] = a
		}
	}

	h.mu.Lock()
	var toClose []*acpclient.Client
	for id, cli := range h.clients {
		next, ok := desired[id]
		if !ok || !sameLaunchSpec(cli.Config(), next) {
			toClose = append(toClose, cli)
			delete(h.clients, id)
			continue
		}
		cli.UpdateConfig(next)
	}
	for id, a := range desired {
		if _, exists := h.clients[id]; !exists {
			h.clients[id] = h.newClient(a)
		}
	}
	h.cfg = cfg.Clone()
	h.mu.Unlock()

	if len(toClose) > 0 {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, cli := range toClose {
			_ = cli.Close(closeCtx)
		}
	}
	return nil
}

func sameLaunchSpec(a, b config.AgentConfig) bool {
	return a.Command == b.Command && slices.Equal(a.Args, b.Args) && maps.Equal(a.Env, b.Env)
}

func (h *Hub) newClient(a config.AgentConfig) *acpclient.Client {
	agentID := a.ID
	return acpclient.New(a, acpclient.Options{
		ClientName:    h.opts.ClientName,
		ClientVersion: h.opts.ClientVersion,
		Dial:          h.opts.Dial,
		OnNotify: func(n protocol.Notification) {
			if n.SessionID != "" {
				n.SessionID = encodeSessionID(agentID, n.SessionID)
				if run, ok := n.Update.(protocol.RunStateUpdate); ok {
					h.RecordSessionRun(n.SessionID, run)
				}
			}
			h.broadcast(n)
		},
		OnSessionTouched: func(info protocol.SessionInfo, titleExplicit bool) {
			fullID := encodeSessionID(agentID, info.SessionID)
			created := h.index.upsert(indexedSession{
				SessionID: info.SessionID,
				AgentID:   agentID,
				Cwd:       info.Cwd,
				Title:     info.Title,
				UpdatedAt: info.UpdatedAt,
				CanReload: info.Capabilities.CanReload,
			}, titleExplicit)
			var running *bool
			if !created && !titleExplicit {
				running = new(info.Running)
			}
			h.broadcastExternalSessionList(fullID, running)
		},
	})
}

// broadcastExternalSessionList 向未订阅该外部会话的其他连接同步列表与运行态变化。
func (h *Hub) broadcastExternalSessionList(sessionID string, running *bool) {
	n := protocol.Notification{
		Update: protocol.SessionListUpdate{
			SessionID: sessionID,
			Running:   running,
		},
	}
	h.mu.RLock()
	conns := slices.Clone(h.conns)
	h.mu.RUnlock()
	for _, c := range conns {
		if c.sub == nil || c.isSubscribed(sessionID) {
			continue
		}
		c.sub.Receive(n)
	}
}

func (h *Hub) broadcastSessionList(exclude *conn, sessionID string, deleted bool) {
	n := protocol.Notification{
		Update: protocol.SessionListUpdate{
			SessionID: sessionID,
			Deleted:   deleted,
		},
	}
	h.mu.RLock()
	conns := slices.Clone(h.conns)
	h.mu.RUnlock()
	for _, c := range conns {
		if c == exclude || c.sub == nil {
			continue
		}
		c.sub.Receive(n)
	}
}

func (h *Hub) broadcast(n protocol.Notification) {
	h.mu.RLock()
	conns := slices.Clone(h.conns)
	h.mu.RUnlock()
	for _, c := range conns {
		if c.sub == nil {
			continue
		}
		if n.SessionID == "" || c.isSubscribed(n.SessionID) {
			c.sub.Receive(n)
		}
	}
}

func (h *Hub) client(agentID string) (*acpclient.Client, error) {
	h.mu.RLock()
	cli := h.clients[agentID]
	h.mu.RUnlock()
	if cli == nil {
		return nil, fmt.Errorf("外部 Agent %q 未启用或不存在", agentID)
	}
	return cli, nil
}

func encodeSessionID(agentID, remoteID string) string {
	return acpPrefix + agentID + ":" + remoteID
}

func parseSessionID(id string) (agentID, remoteID string, isACP bool) {
	rest, ok := strings.CutPrefix(id, acpPrefix)
	if !ok {
		return "", id, false
	}
	agentID, remoteID, ok = strings.Cut(rest, ":")
	if !ok || agentID == "" || remoteID == "" {
		return "", id, false
	}
	return agentID, remoteID, true
}

type conn struct {
	hub     *Hub
	builtin protocol.Service
	sub     protocol.Subscriber

	subMu      sync.RWMutex
	subscribed map[string]bool
}

func (c *conn) markSubscribed(fullID string, ok bool) {
	c.subMu.Lock()
	if ok {
		c.subscribed[fullID] = true
	} else {
		delete(c.subscribed, fullID)
	}
	c.subMu.Unlock()
}

func (c *conn) isSubscribed(fullID string) bool {
	c.subMu.RLock()
	defer c.subMu.RUnlock()
	return c.subscribed[fullID]
}

// Close 从 Hub 摘除该连接并取消其尚未显式关闭的外部会话订阅，避免远端反复重连后泄漏连接表。
func (c *conn) Close() error {
	c.hub.mu.Lock()
	c.hub.conns = slices.DeleteFunc(c.hub.conns, func(item *conn) bool { return item == c })
	c.hub.mu.Unlock()

	c.subMu.Lock()
	ids := slices.Collect(maps.Keys(c.subscribed))
	clear(c.subscribed)
	c.subMu.Unlock()

	var errs []error
	ctx, cancel := context.WithTimeout(context.Background(), listSyncTimeout)
	defer cancel()
	for _, id := range ids {
		if err := c.CloseSession(ctx, protocol.CloseSessionRequest{SessionID: id}); err != nil {
			errs = append(errs, err)
		}
	}
	if closer, ok := c.builtin.(io.Closer); ok {
		errs = append(errs, closer.Close())
	}
	return errors.Join(errs...)
}

func (c *conn) requireExternal(fullID string) (*acpclient.Client, string, error) {
	agentID, remoteID, _ := parseSessionID(fullID)
	if !c.isSubscribed(fullID) {
		return nil, "", protocol.ErrNotFound
	}
	cli, err := c.hub.client(agentID)
	if err != nil {
		return nil, "", protocol.ErrNotFound
	}
	return cli, remoteID, nil
}

func (c *conn) NewSession(
	ctx context.Context, req protocol.NewSessionRequest,
) (protocol.NewSessionResponse, error) {
	if req.AgentID == "" {
		return c.builtin.NewSession(ctx, req)
	}
	if req.Type != "" && req.Type != protocol.SessionInteractive || req.OwnerID != "" {
		return protocol.NewSessionResponse{}, fmt.Errorf(
			"%w：仅内置 Atlas 支持非交互会话类型", protocol.ErrUnsupported,
		)
	}
	cli, err := c.hub.client(req.AgentID)
	if err != nil {
		return protocol.NewSessionResponse{}, err
	}
	resp, err := cli.NewSession(ctx, req)
	if err != nil {
		return protocol.NewSessionResponse{}, err
	}
	resp.SessionID = encodeSessionID(req.AgentID, resp.SessionID)
	c.markSubscribed(resp.SessionID, true)
	return resp, nil
}

func (c *conn) OpenSession(
	ctx context.Context, req protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	agentID, remoteID, isACP := parseSessionID(req.SessionID)
	if !isACP {
		return c.builtin.OpenSession(ctx, req)
	}
	cli, err := c.hub.client(agentID)
	if err != nil {
		return protocol.OpenSessionResponse{}, err
	}
	entry, _ := c.hub.index.find(agentID, remoteID)
	c.markSubscribed(req.SessionID, true)
	resp, err := cli.OpenSession(ctx, remoteID, entry.Cwd, entry.Title)
	if err != nil {
		c.markSubscribed(req.SessionID, false)
		return protocol.OpenSessionResponse{}, err
	}
	c.hub.index.unhide(agentID, remoteID)
	return resp, nil
}

func (c *conn) ListSessions(
	ctx context.Context, req protocol.ListSessionsRequest,
) (protocol.ListSessionsResponse, error) {
	if req.Type != "" && req.Type != protocol.SessionInteractive || req.OwnerID != "" {
		return c.builtin.ListSessions(ctx, req)
	}
	base, err := c.builtin.ListSessions(ctx, req)
	if err != nil {
		return protocol.ListSessionsResponse{}, err
	}
	if req.Cursor == "" {
		if ext := c.hub.listExternalSessions(ctx, req.Cwd); len(ext) != 0 {
			base.Sessions = append(base.Sessions, ext...)
			slices.SortFunc(base.Sessions, func(a, b protocol.SessionInfo) int {
				return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.SessionID, b.SessionID))
			})
		}
	}
	c.hub.organization.populate(base.Sessions)
	return base, nil
}

func (h *Hub) listExternalSessions(ctx context.Context, cwd string) []protocol.SessionInfo {
	h.mu.RLock()
	clients := maps.Clone(h.clients)
	h.mu.RUnlock()
	if len(clients) == 0 {
		return nil
	}
	byID := h.indexedSessionsMap(clients, cwd)
	h.mergeConnectedRemoteSessions(ctx, clients, cwd, byID)
	for agentID, cli := range clients {
		for remoteID := range cli.RunningSessions() {
			fullID := encodeSessionID(agentID, remoteID)
			if item, ok := byID[fullID]; ok {
				item.Running = true
				byID[fullID] = item
			}
		}
	}
	return slices.Collect(maps.Values(byID))
}

func (h *Hub) indexedSessionsMap(
	clients map[string]*acpclient.Client, cwd string,
) map[string]protocol.SessionInfo {
	byID := make(map[string]protocol.SessionInfo)
	for _, entry := range h.index.list() {
		cli, ok := clients[entry.AgentID]
		if !ok || (cwd != "" && entry.Cwd != cwd) {
			continue
		}
		info := cli.Info(false)
		caps := info.Capabilities
		if entry.CanReload {
			caps.CanReload = true
		}
		caps.NextTurnQueue = true
		fullID := encodeSessionID(entry.AgentID, entry.SessionID)
		byID[fullID] = protocol.SessionInfo{
			SessionID:    fullID,
			AgentID:      entry.AgentID,
			AgentName:    info.Name,
			Capabilities: caps,
			Cwd:          entry.Cwd,
			Title:        entry.Title,
			UpdatedAt:    entry.UpdatedAt,
			Type:         protocol.SessionInteractive,
		}
	}
	return byID
}

type remoteAgentSessions struct {
	agentID  string
	remote   []protocol.SessionInfo
	complete bool
}

func (h *Hub) mergeConnectedRemoteSessions(
	ctx context.Context, clients map[string]*acpclient.Client,
	cwd string, byID map[string]protocol.SessionInfo,
) {
	results := fetchConnectedRemoteSessions(ctx, clients, cwd)
	for _, res := range results {
		if cwd == "" && res.complete {
			prefix := acpPrefix + res.agentID + ":"
			maps.DeleteFunc(byID, func(k string, _ protocol.SessionInfo) bool {
				return strings.HasPrefix(k, prefix)
			})
		}
		entries := make([]indexedSession, 0, len(res.remote))
		hiddenSet := h.index.hiddenSet(res.agentID)
		for _, item := range res.remote {
			remoteID := item.SessionID
			entries = append(entries, indexedSession{
				SessionID: remoteID, AgentID: res.agentID, Cwd: item.Cwd,
				Title: item.Title, UpdatedAt: item.UpdatedAt,
				CanReload: item.Capabilities.CanReload,
			})
			if hiddenSet[remoteID] {
				continue
			}
			fullID := encodeSessionID(res.agentID, remoteID)
			item.SessionID = fullID
			byID[fullID] = item
		}
		h.index.syncAgent(res.agentID, cwd, res.complete, entries)
	}
}

func fetchConnectedRemoteSessions(
	ctx context.Context, clients map[string]*acpclient.Client, cwd string,
) []remoteAgentSessions {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []remoteAgentSessions
	)
	for agentID, cli := range clients {
		if !cli.Connected() {
			continue
		}
		wg.Go(func() {
			syncCtx, cancel := context.WithTimeout(ctx, listSyncTimeout)
			remote, supported, complete, err := cli.ListSessions(syncCtx, cwd)
			cancel()
			if err != nil || !supported {
				return
			}
			mu.Lock()
			results = append(results, remoteAgentSessions{
				agentID: agentID, remote: remote, complete: complete,
			})
			mu.Unlock()
		})
	}
	wg.Wait()
	return results
}

func (c *conn) DeleteSession(ctx context.Context, req protocol.DeleteSessionRequest) error {
	agentID, remoteID, isACP := parseSessionID(req.SessionID)
	var err error
	if isACP {
		err = c.deleteACPSession(ctx, req, agentID, remoteID)
	} else {
		err = c.builtin.DeleteSession(ctx, req)
	}
	if err != nil {
		return err
	}
	err = c.hub.forgetSession(req.SessionID)
	c.hub.broadcastSessionList(c, req.SessionID, true)
	return err
}

func (c *conn) deleteACPSession(
	ctx context.Context, req protocol.DeleteSessionRequest, agentID, remoteID string,
) error {
	cli, err := c.hub.client(agentID)
	if err != nil {
		c.markSubscribed(req.SessionID, false)
		c.hub.index.hide(agentID, remoteID)
		return nil
	}
	// LocalOnly，或未连接且未声明支持远端删除时仅在本地隐藏，避免因二进制不可用而无法移除侧栏项。
	if req.LocalOnly || (!cli.Connected() && !cli.Info(false).Capabilities.Delete) {
		return c.hideACPSession(ctx, cli, agentID, remoteID, req.SessionID)
	}
	if err := cli.DeleteSession(ctx, remoteID); err != nil {
		if !errors.Is(err, protocol.ErrUnsupported) {
			return err
		}
		return c.hideACPSession(ctx, cli, agentID, remoteID, req.SessionID)
	}
	c.markSubscribed(req.SessionID, false)
	c.hub.index.remove(agentID, remoteID)
	return nil
}

// hideACPSession 仅在远端会话空闲时执行本地隐藏与按需卸载，忙碌时保留订阅和索引。
func (c *conn) hideACPSession(
	ctx context.Context, cli *acpclient.Client, agentID, remoteID, fullID string,
) error {
	unload := !c.hub.hasOtherSubscriber(c, fullID)
	if err := cli.CloseIfIdle(ctx, remoteID, unload); err != nil {
		return err
	}
	c.markSubscribed(fullID, false)
	c.hub.index.hide(agentID, remoteID)
	return nil
}

func (c *conn) CloseSession(ctx context.Context, req protocol.CloseSessionRequest) error {
	agentID, remoteID, isACP := parseSessionID(req.SessionID)
	if !isACP {
		return c.builtin.CloseSession(ctx, req)
	}
	c.markSubscribed(req.SessionID, false)
	if c.hub.hasOtherSubscriber(c, req.SessionID) {
		return nil
	}
	cli, err := c.hub.client(agentID)
	if err != nil {
		return nil
	}
	return cli.CloseSession(ctx, remoteID)
}

func (h *Hub) hasOtherSubscriber(exclude *conn, sessionID string) bool {
	h.mu.RLock()
	conns := slices.Clone(h.conns)
	h.mu.RUnlock()
	for _, c := range conns {
		if c != exclude && c.isSubscribed(sessionID) {
			return true
		}
	}
	return false
}

func (c *conn) RenameSession(ctx context.Context, req protocol.RenameSessionRequest) error {
	agentID, remoteID, isACP := parseSessionID(req.SessionID)
	if !isACP {
		if err := c.builtin.RenameSession(ctx, req); err != nil {
			return err
		}
		c.hub.broadcastSessionList(c, req.SessionID, false)
		return nil
	}
	cli, err := c.hub.client(agentID)
	if err != nil {
		return err
	}
	if err := cli.RenameSession(ctx, remoteID, req.Title); err != nil {
		return err
	}
	c.hub.broadcastSessionList(c, req.SessionID, false)
	return nil
}

func (c *conn) SendPrompt(
	ctx context.Context, req protocol.SendPromptRequest,
) (protocol.SendPromptResponse, error) {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.SendPrompt(ctx, req)
	}
	cli, remoteID, err := c.requireExternal(req.SessionID)
	if err != nil {
		return protocol.SendPromptResponse{}, err
	}
	req.SessionID = remoteID
	return cli.SendPrompt(ctx, req)
}

func (c *conn) UpdateQueuedPrompt(
	ctx context.Context, req protocol.UpdateQueuedPromptRequest,
) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.UpdateQueuedPrompt(ctx, req)
	}
	cli, remoteID, err := c.requireExternal(req.SessionID)
	if err != nil {
		return err
	}
	req.SessionID = remoteID
	return cli.UpdateQueuedPrompt(req)
}

func (c *conn) DeleteQueuedPrompt(
	ctx context.Context, req protocol.DeleteQueuedPromptRequest,
) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.DeleteQueuedPrompt(ctx, req)
	}
	cli, remoteID, err := c.requireExternal(req.SessionID)
	if err != nil {
		return err
	}
	req.SessionID = remoteID
	return cli.DeleteQueuedPrompt(req)
}

func (c *conn) ResumePromptQueue(
	ctx context.Context, req protocol.ResumePromptQueueRequest,
) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.ResumePromptQueue(ctx, req)
	}
	cli, remoteID, err := c.requireExternal(req.SessionID)
	if err != nil {
		return err
	}
	req.SessionID = remoteID
	return cli.ResumePromptQueue(ctx, req)
}

func (c *conn) CancelTurn(ctx context.Context, req protocol.CancelTurnRequest) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.CancelTurn(ctx, req)
	}
	cli, remoteID, err := c.requireExternal(req.SessionID)
	if err != nil {
		return err
	}
	req.SessionID = remoteID
	return cli.CancelTurn(req)
}

func (c *conn) SendSidePrompt(
	ctx context.Context, req protocol.SendSidePromptRequest,
) (protocol.SendSidePromptResponse, error) {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.SendSidePrompt(ctx, req)
	}
	if _, _, err := c.requireExternal(req.SessionID); err != nil {
		return protocol.SendSidePromptResponse{}, err
	}
	return protocol.SendSidePromptResponse{}, protocol.ErrUnsupported
}

func (c *conn) CancelSideTurn(ctx context.Context, req protocol.CancelSideTurnRequest) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.CancelSideTurn(ctx, req)
	}
	if _, _, err := c.requireExternal(req.SessionID); err != nil {
		return err
	}
	return protocol.ErrUnsupported
}

func (c *conn) ClearSideChat(ctx context.Context, req protocol.ClearSideChatRequest) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.ClearSideChat(ctx, req)
	}
	if _, _, err := c.requireExternal(req.SessionID); err != nil {
		return err
	}
	return protocol.ErrUnsupported
}

func (c *conn) StopSubagent(ctx context.Context, req protocol.StopSubagentRequest) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.StopSubagent(ctx, req)
	}
	if _, _, err := c.requireExternal(req.SessionID); err != nil {
		return err
	}
	return protocol.ErrUnsupported
}

func (c *conn) FlushSubagentResults(
	ctx context.Context, req protocol.FlushSubagentResultsRequest,
) error {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.FlushSubagentResults(ctx, req)
	}
	if _, _, err := c.requireExternal(req.SessionID); err != nil {
		return err
	}
	return protocol.ErrUnsupported
}

func (c *conn) SetConfigOption(
	ctx context.Context, req protocol.SetConfigOptionRequest,
) (protocol.SetConfigOptionResponse, error) {
	if _, _, isACP := parseSessionID(req.SessionID); !isACP {
		return c.builtin.SetConfigOption(ctx, req)
	}
	cli, remoteID, err := c.requireExternal(req.SessionID)
	if err != nil {
		return protocol.SetConfigOptionResponse{}, err
	}
	req.SessionID = remoteID
	return cli.SetConfigOption(ctx, req)
}

func (c *conn) ListHistory(
	ctx context.Context, req protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	agentID, remoteID, isACP := parseSessionID(req.SessionID)
	if !isACP {
		return c.builtin.ListHistory(ctx, req)
	}
	cli, err := c.hub.client(agentID)
	if err != nil {
		return protocol.ListHistoryResponse{}, err
	}
	return cli.ListHistory(remoteID, req.Before, req.Limit)
}

func (c *conn) ListUserMessages(
	ctx context.Context, req protocol.ListUserMessagesRequest,
) (protocol.ListUserMessagesResponse, error) {
	agentID, remoteID, isACP := parseSessionID(req.SessionID)
	if !isACP {
		return c.builtin.ListUserMessages(ctx, req)
	}
	cli, err := c.hub.client(agentID)
	if err != nil {
		return protocol.ListUserMessagesResponse{}, err
	}
	return cli.ListUserMessages(remoteID, req.Before)
}

func (c *conn) ListAgents(
	_ context.Context, _ protocol.ListAgentsRequest,
) (protocol.ListAgentsResponse, error) {
	h := c.hub
	h.mu.RLock()
	cfg := h.cfg.Clone()
	clients := maps.Clone(h.clients)
	h.mu.RUnlock()

	defID := cfg.EffectiveDefaultAgent()
	agents := []protocol.AgentInfo{{
		Name:         "Atlas",
		Kind:         protocol.AgentBuiltin,
		Status:       protocol.AgentReady,
		Default:      defID == "",
		Capabilities: protocol.BuiltinCapabilities(),
	}}
	for _, a := range cfg.Agents {
		if !a.Enabled {
			continue
		}
		if cli, ok := clients[a.ID]; ok {
			agents = append(agents, cli.Info(defID == a.ID))
		}
	}
	return protocol.ListAgentsResponse{Agents: agents}, nil
}

func (c *conn) ReconnectAgent(ctx context.Context, req protocol.ReconnectAgentRequest) error {
	if req.AgentID == "" {
		return protocol.ErrUnsupported
	}
	cli, err := c.hub.client(req.AgentID)
	if err != nil {
		return err
	}
	return cli.Reconnect(ctx)
}

func (c *conn) AuthenticateAgent(
	ctx context.Context, req protocol.AuthenticateAgentRequest,
) error {
	if req.AgentID == "" {
		return protocol.ErrUnsupported
	}
	cli, err := c.hub.client(req.AgentID)
	if err != nil {
		return err
	}
	return cli.Authenticate(ctx, req.MethodID)
}

func (c *conn) ReloadAgents(_ context.Context, _ protocol.ReloadAgentsRequest) error {
	return c.hub.Reload()
}

func (c *conn) TestAgent(
	ctx context.Context, req protocol.TestAgentRequest,
) (protocol.TestAgentResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	return acpclient.Test(ctx, req, acpclient.Options{
		ClientName:    c.hub.opts.ClientName,
		ClientVersion: c.hub.opts.ClientVersion,
		Dial:          c.hub.opts.Dial,
	})
}

func (c *conn) GetAgentQuota(
	ctx context.Context, req protocol.GetAgentQuotaRequest,
) (protocol.GetAgentQuotaResponse, error) {
	if req.AgentID == "" {
		return protocol.GetAgentQuotaResponse{}, protocol.ErrUnsupported
	}
	cli, err := c.hub.client(req.AgentID)
	if err != nil {
		return protocol.GetAgentQuotaResponse{}, err
	}
	return cli.GetQuota(ctx, req.Refresh)
}
