package ws

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	defaultQueueSize    = 512
	defaultPingInterval = 20 * time.Second
	defaultReadLimit    = 32 << 20 // 32 MiB，容纳含图片附件的发送请求与历史页
	writeTimeout        = 10 * time.Second
	cleanupTimeout      = 3 * time.Second
)

// ServerOptions 配置 WebSocket 远程服务端的队列上限、心跳与预留安全钩子。
type ServerOptions struct {
	QueueSize    int
	PingInterval time.Duration
	ReadLimit    int64
	// Authenticate 预留升级前鉴权钩子；阶段 1 调试期留空，阶段 4 接入单设备 Token 校验。
	Authenticate func(*http.Request) error
	// DefaultCwd 返回桌面端默认工作目录，用于 ListWorkspaces 的默认项。
	DefaultCwd func() string
}

// ServerStatus 描述远程服务端的运行状态、监听地址、可达连接串与在线客户端数。
type ServerStatus struct {
	Running bool
	Addr    string
	URLs    []string
	Clients int
}

// Server 托管桌面端内置的 WebSocket 远程服务，负责把连接映射到 protocol.Service。
type Server struct {
	connect func(protocol.Subscriber) protocol.Service
	opts    ServerOptions

	lifecycleMu sync.Mutex // 串行化 Start 与 Stop，防止并发启停交错泄漏监听

	mu        sync.Mutex
	httpSrv   *http.Server
	ln        net.Listener
	addr      string
	stopping  bool
	conns     map[*serverConn]struct{}
	listeners map[int]func()
	nextSub   int
	wg        sync.WaitGroup
}

// NewServer 创建一个未启动的远程服务端，可通过 Start/Stop 反复启停。
func NewServer(connect func(protocol.Subscriber) protocol.Service, opts ServerOptions) *Server {
	opts.QueueSize = cmp.Or(opts.QueueSize, defaultQueueSize)
	opts.PingInterval = cmp.Or(opts.PingInterval, defaultPingInterval)
	opts.ReadLimit = cmp.Or(opts.ReadLimit, defaultReadLimit)
	return &Server{
		connect:   connect,
		opts:      opts,
		conns:     make(map[*serverConn]struct{}),
		listeners: make(map[int]func()),
	}
}

// Handler 返回可直接挂载到 HTTP 服务的处理器（暴露 GET /ws）。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path, s.handleWS)
	return mux
}

// Start 在 addr 启动监听；若已在运行则先关闭旧监听再按新地址启动。
func (s *Server) Start(addr string) (ServerStatus, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if addr == "" {
		addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(DefaultPort))
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	_ = s.stopLocked(stopCtx)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return s.Status(), err
	}
	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.mu.Lock()
	s.ln = ln
	s.httpSrv = httpSrv
	s.addr = ln.Addr().String()
	s.stopping = false
	s.mu.Unlock()

	s.wg.Go(func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("ws 服务端异常停止: %v", err)
		}
	})
	s.emitChange()
	return s.Status(), nil
}

// Stop 关闭监听并断开所有在线客户端，等待连接清理 goroutine 退出。
func (s *Server) Stop(ctx context.Context) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.stopLocked(ctx)
}

func (s *Server) stopLocked(ctx context.Context) error {
	s.mu.Lock()
	httpSrv := s.httpSrv
	s.httpSrv = nil
	s.ln = nil
	s.addr = ""
	s.stopping = true
	active := slices.Collect(maps.Keys(s.conns))
	s.mu.Unlock()

	for _, c := range active {
		c.close(websocket.StatusGoingAway, "server stopping")
	}

	var err error
	if httpSrv != nil {
		err = httpSrv.Shutdown(ctx)
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		err = errors.Join(err, ctx.Err())
	}
	s.emitChange()
	return err
}

// Close 等价于 Stop，供应用退出时的 shutdown 链路调用。
func (s *Server) Close(ctx context.Context) error { return s.Stop(ctx) }

// Status 返回当前服务端状态快照。
func (s *Server) Status() ServerStatus {
	s.mu.Lock()
	running := s.httpSrv != nil
	addr := s.addr
	clients := len(s.conns)
	s.mu.Unlock()
	if !running {
		return ServerStatus{}
	}
	return ServerStatus{
		Running: true,
		Addr:    addr,
		URLs:    reachableURLs(addr),
		Clients: clients,
	}
}

// OnChange 订阅服务端启停或在线客户端数量变化，返回取消订阅函数。
func (s *Server) OnChange(fn func()) func() {
	s.mu.Lock()
	s.nextSub++
	id := s.nextSub
	s.listeners[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

func (s *Server) emitChange() {
	s.mu.Lock()
	fns := slices.Collect(maps.Values(s.listeners))
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if s.opts.Authenticate != nil {
		if err := s.opts.Authenticate(r); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
	}
	raw, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // 移动端与原生客户端不带浏览器 Origin，由 Authenticate 承担鉴权
	})
	if err != nil {
		return
	}
	raw.SetReadLimit(s.opts.ReadLimit)

	ctx, cancel := context.WithCancel(context.Background())
	sc := &serverConn{
		srv:          s,
		ws:           raw,
		ctx:          ctx,
		cancel:       cancel,
		notifyCh:     make(chan protocol.Notification, s.opts.QueueSize),
		respCh:       make(chan frame, 64),
		slowCh:       make(chan struct{}, 1),
		openSessions: make(map[string]bool),
	}
	sc.svc = s.connect(sc)

	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		_ = raw.Close(websocket.StatusGoingAway, "server stopping")
		if closer, ok := sc.svc.(io.Closer); ok {
			_ = closer.Close()
		}
		return
	}
	s.conns[sc] = struct{}{}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	s.emitChange()

	sc.serve()

	s.mu.Lock()
	delete(s.conns, sc)
	s.mu.Unlock()
	s.emitChange()
}

type serverConn struct {
	srv    *Server
	ws     *websocket.Conn
	svc    protocol.Service
	ctx    context.Context
	cancel context.CancelFunc

	notifyCh chan protocol.Notification
	respCh   chan frame
	slowCh   chan struct{}
	closed   atomic.Bool

	sessMu       sync.Mutex
	openSessions map[string]bool
	reqWG        sync.WaitGroup
}

// Receive 实现 protocol.Subscriber，必须快速返回；队列满时通知写循环发送 4001 关闭帧断开慢客户端。
func (c *serverConn) Receive(n protocol.Notification) {
	if c.closed.Load() {
		return
	}
	select {
	case c.notifyCh <- n:
	default:
		select {
		case c.slowCh <- struct{}{}:
		default:
		}
	}
}

func (c *serverConn) close(code websocket.StatusCode, reason string) {
	if c.closed.CompareAndSwap(false, true) {
		_ = c.ws.Close(code, reason)
		c.cancel()
	}
}

func (c *serverConn) serve() {
	var writerWG sync.WaitGroup
	writerWG.Go(c.writeLoop)
	c.readLoop()
	c.reqWG.Wait()
	c.cancel()
	writerWG.Wait()
	c.cleanup()
}

func (c *serverConn) cleanup() {
	c.close(websocket.StatusNormalClosure, "")

	c.sessMu.Lock()
	ids := slices.Collect(maps.Keys(c.openSessions))
	clear(c.openSessions)
	c.sessMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	for _, id := range ids {
		_ = c.svc.CloseSession(ctx, protocol.CloseSessionRequest{SessionID: id})
	}
	if closer, ok := c.svc.(io.Closer); ok {
		_ = closer.Close()
	}
}

func (c *serverConn) readLoop() {
	for {
		_, data, err := c.ws.Read(c.ctx)
		if err != nil {
			return
		}
		var req frame
		if err := json.Unmarshal(data, &req); err != nil {
			c.close(websocket.StatusInvalidFramePayloadData, "invalid json")
			return
		}
		if req.ID == 0 || req.Method == "" {
			continue
		}
		c.reqWG.Go(func() {
			c.handleRequest(req)
		})
	}
}

func (c *serverConn) writeLoop() {
	ticker := time.NewTicker(c.srv.opts.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.slowCh:
			c.close(CloseSlowConsumer, "slow consumer")
			return
		case <-c.ctx.Done():
			return
		case resp := <-c.respCh:
			if !c.writeFrame(resp) {
				return
			}
		case n := <-c.notifyCh:
			ev, err := encodeNotification(n)
			if err != nil {
				log.Printf("ws 编码通知失败: %v", err)
				continue
			}
			if !c.writeFrame(frame{Event: ev}) {
				return
			}
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(c.ctx, writeTimeout)
			err := c.ws.Ping(pingCtx)
			cancel()
			if err != nil {
				c.close(websocket.StatusGoingAway, "ping failed")
				return
			}
		}
	}
}

func (c *serverConn) writeFrame(f frame) bool {
	data, err := json.Marshal(f)
	if err != nil {
		log.Printf("ws 序列化消息失败: %v", err)
		return true
	}
	ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
	err = c.ws.Write(ctx, websocket.MessageText, data)
	cancel()
	if err != nil {
		c.close(websocket.StatusGoingAway, "write failed")
		return false
	}
	return true
}

func (c *serverConn) sendResponse(id uint64, res any, err error) {
	f := frame{ID: id}
	if err != nil {
		f.Error = encodeError(err)
	} else if res != nil {
		raw, mErr := json.Marshal(res)
		if mErr != nil {
			f.Error = encodeError(mErr)
		} else {
			f.Result = raw
		}
	}
	select {
	case c.respCh <- f:
	case <-c.ctx.Done():
	}
}

func (c *serverConn) trackSession(id string, open bool) {
	if id == "" {
		return
	}
	c.sessMu.Lock()
	if open {
		c.openSessions[id] = true
	} else {
		delete(c.openSessions, id)
	}
	c.sessMu.Unlock()
}

func (c *serverConn) handleRequest(req frame) {
	res, err := c.dispatch(req.Method, req.Params)
	c.sendResponse(req.ID, res, err)
}

func (c *serverConn) dispatch(method string, params jsontext.Value) (any, error) {
	switch method {
	case methodSessionNew:
		return decodeAndCall(params, func(in protocol.NewSessionRequest) (any, error) {
			out, err := c.svc.NewSession(c.ctx, in)
			if err == nil {
				c.trackSession(out.SessionID, true)
			}
			return out, err
		})
	case methodSessionOpen:
		return decodeAndCall(params, func(in protocol.OpenSessionRequest) (any, error) {
			out, err := c.svc.OpenSession(c.ctx, in)
			if err == nil {
				c.trackSession(in.SessionID, true)
			}
			return out, err
		})
	case methodSessionList:
		return decodeAndCall(params, func(in protocol.ListSessionsRequest) (any, error) {
			return c.svc.ListSessions(c.ctx, in)
		})
	case methodSessionDelete:
		return decodeAndCall(params, func(in protocol.DeleteSessionRequest) (any, error) {
			err := c.svc.DeleteSession(c.ctx, in)
			if err == nil {
				c.trackSession(in.SessionID, false)
			}
			return nil, err
		})
	case methodSessionClose:
		return decodeAndCall(params, func(in protocol.CloseSessionRequest) (any, error) {
			err := c.svc.CloseSession(c.ctx, in)
			if err == nil {
				c.trackSession(in.SessionID, false)
			}
			return nil, err
		})
	case methodSessionRename:
		return decodeAndCall(params, func(in protocol.RenameSessionRequest) (any, error) {
			return nil, c.svc.RenameSession(c.ctx, in)
		})
	case methodPromptSend, methodPromptQueueUpdate, methodPromptQueueDelete,
		methodPromptQueueResume, methodTurnCancel, methodConfigSet:
		return c.dispatchTurn(method, params)
	case methodHistoryList:
		return c.handleListHistory(params)
	case methodHistoryUsers:
		return decodeAndCall(params, func(in protocol.ListUserMessagesRequest) (any, error) {
			return c.svc.ListUserMessages(c.ctx, in)
		})
	case methodAgentList, methodAgentReconnect, methodAgentAuthenticate, methodAgentQuota:
		return c.dispatchAgent(method, params)
	case methodWorkspaceList:
		return c.handleListWorkspaces()
	default:
		return nil, fmt.Errorf("%w: %s", protocol.ErrUnsupported, method)
	}
}

func (c *serverConn) dispatchTurn(method string, params jsontext.Value) (any, error) {
	switch method {
	case methodPromptSend:
		return decodeAndCall(params, func(in protocol.SendPromptRequest) (any, error) {
			return c.svc.SendPrompt(c.ctx, in)
		})
	case methodPromptQueueUpdate:
		return decodeAndCall(params, func(in protocol.UpdateQueuedPromptRequest) (any, error) {
			return nil, c.svc.UpdateQueuedPrompt(c.ctx, in)
		})
	case methodPromptQueueDelete:
		return decodeAndCall(params, func(in protocol.DeleteQueuedPromptRequest) (any, error) {
			return nil, c.svc.DeleteQueuedPrompt(c.ctx, in)
		})
	case methodPromptQueueResume:
		return decodeAndCall(params, func(in protocol.ResumePromptQueueRequest) (any, error) {
			return nil, c.svc.ResumePromptQueue(c.ctx, in)
		})
	case methodTurnCancel:
		return decodeAndCall(params, func(in protocol.CancelTurnRequest) (any, error) {
			return nil, c.svc.CancelTurn(c.ctx, in)
		})
	default:
		return decodeAndCall(params, func(in protocol.SetConfigOptionRequest) (any, error) {
			return c.svc.SetConfigOption(c.ctx, in)
		})
	}
}

func (c *serverConn) dispatchAgent(method string, params jsontext.Value) (any, error) {
	switch method {
	case methodAgentList:
		return c.svc.ListAgents(c.ctx, protocol.ListAgentsRequest{})
	case methodAgentReconnect:
		return decodeAndCall(params, func(in protocol.ReconnectAgentRequest) (any, error) {
			return nil, c.svc.ReconnectAgent(c.ctx, in)
		})
	case methodAgentAuthenticate:
		return decodeAndCall(params, func(in protocol.AuthenticateAgentRequest) (any, error) {
			return nil, c.svc.AuthenticateAgent(c.ctx, in)
		})
	default:
		return decodeAndCall(params, func(in protocol.GetAgentQuotaRequest) (any, error) {
			return c.svc.GetAgentQuota(c.ctx, in)
		})
	}
}

func decodeAndCall[In any](params jsontext.Value, fn func(In) (any, error)) (any, error) {
	var in In
	if err := unmarshalParams(params, &in); err != nil {
		return nil, err
	}
	return fn(in)
}

func (c *serverConn) handleListHistory(params jsontext.Value) (any, error) {
	var in protocol.ListHistoryRequest
	if err := unmarshalParams(params, &in); err != nil {
		return nil, err
	}
	resp, err := c.svc.ListHistory(c.ctx, in)
	if err != nil {
		return nil, err
	}
	encoded, err := encodeUpdates(resp.Updates)
	if err != nil {
		return nil, err
	}
	return wireListHistoryResponse{Updates: encoded, Oldest: resp.Oldest}, nil
}

func (c *serverConn) handleListWorkspaces() (ListWorkspacesResponse, error) {
	sessions, err := c.svc.ListSessions(c.ctx, protocol.ListSessionsRequest{All: true})
	if err != nil {
		return ListWorkspacesResponse{}, err
	}
	seen := make(map[string]bool, len(sessions.Sessions))
	var workspaces []string
	for _, info := range sessions.Sessions {
		if info.Cwd != "" && !seen[info.Cwd] {
			seen[info.Cwd] = true
			workspaces = append(workspaces, info.Cwd)
		}
	}
	def := ""
	if c.srv.opts.DefaultCwd != nil {
		def = c.srv.opts.DefaultCwd()
	}
	if def != "" && !seen[def] {
		workspaces = append(workspaces, def)
	}
	if def == "" && len(workspaces) > 0 {
		def = workspaces[0]
	}
	return ListWorkspacesResponse{Workspaces: workspaces, Default: def}, nil
}

func unmarshalParams(params jsontext.Value, dst any) error {
	if len(params) == 0 {
		return nil
	}
	return json.Unmarshal(params, dst)
}

func reachableURLs(boundAddr string) []string {
	host, port, err := net.SplitHostPort(boundAddr)
	if err != nil {
		return []string{"ws://" + boundAddr + Path}
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsUnspecified() {
		return []string{"ws://" + net.JoinHostPort(host, port) + Path}
	}
	var urls []string
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil {
				continue
			}
			u := "ws://" + net.JoinHostPort(v4.String(), port) + Path
			if !slices.Contains(urls, u) {
				urls = append(urls, u)
			}
		}
	}
	slices.Sort(urls)
	if len(urls) == 0 {
		urls = append(urls, "ws://"+net.JoinHostPort("127.0.0.1", port)+Path)
	}
	return urls
}
