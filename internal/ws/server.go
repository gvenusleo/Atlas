package ws

import (
	"cmp"
	"context"
	"crypto/tls"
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
	"github.com/gvenusleo/atlas/internal/workspace"
)

const (
	defaultQueueSize       = 512
	defaultPingInterval    = 20 * time.Second
	defaultReadLimit       = 32 << 20 // 32 MiB，容纳含图片附件的发送请求与历史页
	maxConcurrentRequests  = 32       // 单连接最大并发 RPC 数量，防止异常客户端无界拉起 goroutine
	maxWorkspaceOps        = 4        // 限制服务端并发执行重工作区操作（Diff/Changes/大图），避免打满桌面资源
	maxConcurrentDownloads = 4        // 限制服务端并发流式下载数，独立于工作区 RPC 避免互相阻塞
	compressionThreshold   = 1024     // 1 KiB 以上消息启用 Per-Message Deflate 压缩
	writeTimeout           = 10 * time.Second
	cleanupTimeout         = 3 * time.Second
)

// ServerOptions 配置 WebSocket 远程服务端的队列上限、心跳、TLS 与鉴权选项。
type ServerOptions struct {
	QueueSize    int
	PingInterval time.Duration
	ReadLimit    int64
	// CertDir 启用自签名 TLS（wss://）并将证书持久化到该目录；优先级低于 TLSConfig。
	CertDir string
	// TLSConfig 允许注入自定义 TLS 配置；与 CertDir 均为空时使用明文 ws://（仅用于测试）。
	TLSConfig *tls.Config
	// Auth 启用一次性配对端点（POST /pair）与单设备 Bearer 令牌鉴权。
	Auth *AuthStore
	// Authenticate 额外的升级前自定义鉴权钩子，可与 Auth 叠加使用。
	Authenticate func(*http.Request) error
	// ServerName 指定暴露给远端移动设备的桌面主机名，为空时默认取本机主机名。
	ServerName string
	// DefaultCwd 返回桌面端默认工作目录，用于 ListWorkspaces 的默认项。
	DefaultCwd func() string
}

// ConnectedClient 描述当前在线的一条 WebSocket 远程连接及其设备元信息。
type ConnectedClient struct {
	DeviceID    string
	DeviceName  string
	Platform    string
	Model       string
	OSVersion   string
	AppVersion  string
	RemoteIP    string
	ConnectedAt time.Time
}

// ServerStatus 描述远程服务端的运行状态、监听地址、可达连接串、TLS 指纹与在线连接明细。
type ServerStatus struct {
	Running       bool
	TLS           bool
	Fingerprint   string
	ServerName    string
	Addr          string
	URLs          []string
	Clients       int
	OnlineDevices map[string]int
	Connections   []ConnectedClient
}

// Server 托管桌面端内置的 WebSocket 远程服务，负责把连接映射到 protocol.Service。
type Server struct {
	connect      func(protocol.Subscriber) protocol.Service
	opts         ServerOptions
	serverName   string
	pathCache    *workspace.PathCache
	workspaceSem chan struct{}
	downloadSem  chan struct{}

	lifecycleMu sync.Mutex // 串行化 Start 与 Stop，防止并发启停交错泄漏监听

	mu          sync.Mutex
	httpSrv     *http.Server
	ln          net.Listener
	addr        string
	tlsOn       bool
	fingerprint string
	stopping    bool
	conns       map[*serverConn]struct{}
	downloads   map[*activeDownload]struct{}
	listeners   map[int]func()
	nextSub     int
	wg          sync.WaitGroup
}

// NewServer 创建一个未启动的远程服务端，可通过 Start/Stop 反复启停。
func NewServer(connect func(protocol.Subscriber) protocol.Service, opts ServerOptions) *Server {
	opts.QueueSize = cmp.Or(opts.QueueSize, defaultQueueSize)
	opts.PingInterval = cmp.Or(opts.PingInterval, defaultPingInterval)
	opts.ReadLimit = cmp.Or(opts.ReadLimit, defaultReadLimit)
	serverName := cmp.Or(sanitizeMetaField(opts.ServerName, maxMetaNameRunes), defaultServerName())
	return &Server{
		connect:      connect,
		opts:         opts,
		serverName:   serverName,
		pathCache:    workspace.NewPathCache(),
		workspaceSem: make(chan struct{}, maxWorkspaceOps),
		downloadSem:  make(chan struct{}, maxConcurrentDownloads),
		conns:        make(map[*serverConn]struct{}),
		downloads:    make(map[*activeDownload]struct{}),
		listeners:    make(map[int]func()),
	}
}

// Auth 返回关联的设备授权存储；未配置鉴权时返回 nil。
func (s *Server) Auth() *AuthStore { return s.opts.Auth }

// Handler 返回可直接挂载到 HTTP 服务的处理器（暴露 GET /ws、只读下载 GET /file 与配对 POST /pair）。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path, s.handleWS)
	mux.HandleFunc("GET "+FilePath, s.handleFileDownload)
	if s.opts.Auth != nil {
		mux.HandleFunc("POST "+PairPath, s.handlePair)
	}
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

	tlsCfg, fp, err := s.resolveTLS()
	if err != nil {
		return s.Status(), err
	}
	rawLn, err := net.Listen("tcp", addr)
	if err != nil {
		return s.Status(), err
	}
	ln := rawLn
	if tlsCfg != nil {
		ln = tls.NewListener(rawLn, tlsCfg)
	}
	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.mu.Lock()
	s.ln = ln
	s.httpSrv = httpSrv
	s.addr = rawLn.Addr().String()
	s.tlsOn = tlsCfg != nil
	s.fingerprint = fp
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

func (s *Server) resolveTLS() (*tls.Config, string, error) {
	if s.opts.TLSConfig != nil {
		fp := ""
		if len(s.opts.TLSConfig.Certificates) > 0 &&
			len(s.opts.TLSConfig.Certificates[0].Certificate) > 0 {
			fp = CertFingerprint(s.opts.TLSConfig.Certificates[0].Certificate[0])
		}
		return s.opts.TLSConfig, fp, nil
	}
	if s.opts.CertDir != "" {
		return LoadOrCreateTLS(s.opts.CertDir)
	}
	return nil, "", nil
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
	s.tlsOn = false
	s.fingerprint = ""
	s.stopping = true
	active := slices.Collect(maps.Keys(s.conns))
	activeDLs := slices.Collect(maps.Keys(s.downloads))
	s.mu.Unlock()

	for _, c := range active {
		c.close(websocket.StatusGoingAway, "server stopping")
	}
	for _, dl := range activeDLs {
		dl.cancel()
	}

	var err error
	if httpSrv != nil {
		if err = httpSrv.Shutdown(ctx); err != nil {
			// 优雅关闭超时时强制关闭底层连接，避免停滞的流式请求永久占住 handler 与 WaitGroup。
			_ = httpSrv.Close()
		}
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

// Close 等价于 Stop 并清理尚未过期的配对码定时器，供应用退出时的 shutdown 链路调用。
func (s *Server) Close(ctx context.Context) error {
	if s.opts.Auth != nil {
		s.opts.Auth.CancelPairing()
	}
	return s.Stop(ctx)
}

// RevokeDevice 撤销指定设备授权并立即以 4003 关闭码断开该设备的全部在线连接。
func (s *Server) RevokeDevice(deviceID string) error {
	if s.opts.Auth != nil {
		if err := s.opts.Auth.Revoke(deviceID); err != nil {
			return err
		}
	}
	s.disconnectDevice(deviceID, CloseUnauthorized, "device revoked")
	return nil
}

// DisconnectDevice 保留设备授权并以 4004 关闭码断开属于指定设备的全部在线连接，
// 同时取消该设备正在进行的 HTTP 文件下载；客户端不触发自动重连，可由用户手动重连。
func (s *Server) DisconnectDevice(deviceID string) {
	s.disconnectDevice(deviceID, CloseDisconnected, "disconnected by server")
}

func (s *Server) disconnectDevice(deviceID string, code websocket.StatusCode, reason string) {
	if deviceID == "" {
		return
	}
	s.mu.Lock()
	var closing []*serverConn
	if !s.stopping {
		for c := range s.conns {
			if c.deviceID == deviceID && c.closed.CompareAndSwap(false, true) {
				closing = append(closing, c)
			}
		}
		if len(closing) > 0 {
			s.wg.Add(len(closing))
		}
	}
	var dlTargets []*activeDownload
	for dl := range s.downloads {
		if dl.deviceID == deviceID {
			dlTargets = append(dlTargets, dl)
		}
	}
	s.mu.Unlock()
	// 优先立即取消全部在途文件下载，防止半开 WS 连接的关闭握手阻塞下载中止。
	for _, dl := range dlTargets {
		dl.cancel()
	}
	// 并行发送关闭帧，避免慢连接串行拖延其余踢线；WaitGroup 已在锁内登记，避免与 stopLocked 竞态。
	for _, c := range closing {
		go func() {
			defer s.wg.Done()
			_ = c.ws.Close(code, reason)
			c.cancel()
		}()
	}
	if len(closing) > 0 {
		s.emitChange()
	}
}

// Status 返回当前服务端状态快照。
func (s *Server) Status() ServerStatus {
	s.mu.Lock()
	running := s.httpSrv != nil
	addr := s.addr
	tlsOn := s.tlsOn
	fp := s.fingerprint
	clients := 0
	var online map[string]int
	var activeConns []*serverConn
	for c := range s.conns {
		if c.closed.Load() {
			continue
		}
		clients++
		activeConns = append(activeConns, c)
		if c.deviceID != "" {
			if online == nil {
				online = make(map[string]int)
			}
			online[c.deviceID]++
		}
	}
	s.mu.Unlock()
	if !running {
		return ServerStatus{}
	}
	return ServerStatus{
		Running:       true,
		TLS:           tlsOn,
		Fingerprint:   fp,
		ServerName:    s.serverName,
		Addr:          addr,
		URLs:          reachableURLs(addr, tlsOn),
		Clients:       clients,
		OnlineDevices: online,
		Connections:   s.snapshotConnections(activeConns),
	}
}

func (s *Server) snapshotConnections(active []*serverConn) []ConnectedClient {
	conns := make([]ConnectedClient, 0, len(active))
	for _, c := range active {
		cc := ConnectedClient{
			DeviceID:    c.deviceID,
			DeviceName:  c.deviceInfo.Name,
			Platform:    c.deviceInfo.Platform,
			Model:       c.deviceInfo.Model,
			OSVersion:   c.deviceInfo.OSVersion,
			AppVersion:  c.deviceInfo.AppVersion,
			RemoteIP:    c.remoteIP,
			ConnectedAt: c.connectedAt,
		}
		if s.opts.Auth != nil && c.deviceID != "" {
			if dev, ok := s.opts.Auth.Device(c.deviceID); ok {
				cc.DeviceName = cmp.Or(dev.Name, cc.DeviceName)
				cc.Platform = cmp.Or(dev.Platform, cc.Platform)
				cc.Model = cmp.Or(dev.Model, cc.Model)
				cc.OSVersion = cmp.Or(dev.OSVersion, cc.OSVersion)
				cc.AppVersion = cmp.Or(dev.AppVersion, cc.AppVersion)
			}
		}
		conns = append(conns, cc)
	}
	slices.SortFunc(conns, func(a, b ConnectedClient) int {
		return cmp.Or(
			b.ConnectedAt.Compare(a.ConnectedAt),
			cmp.Compare(a.DeviceID, b.DeviceID),
			cmp.Compare(a.RemoteIP, b.RemoteIP),
		)
	})
	return conns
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

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPairBodyBytes))
	if err != nil {
		http.Error(w, "读取配对请求失败", http.StatusBadRequest)
		return
	}
	var req pairRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "配对请求格式无效", http.StatusBadRequest)
		return
	}
	var info DeviceInfo
	if req.Device != nil {
		info = *req.Device
	}
	info = normalizeDeviceInfo(info, req.DeviceName)
	dev, token, err := s.opts.Auth.ExchangePairingInfo(req.Code, info, clientIP(r.RemoteAddr))
	if err != nil {
		if errors.Is(err, ErrUnauthorized) {
			http.Error(w, "配对码无效或已过期", http.StatusUnauthorized)
			return
		}
		http.Error(w, "配对处理失败", http.StatusInternalServerError)
		return
	}
	data, err := json.Marshal(PairResponse{
		DeviceID:   dev.ID,
		Token:      token,
		ServerName: s.serverName,
	})
	if err != nil {
		http.Error(w, "编码配对响应失败", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	deviceID, err := s.authenticateRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	var devInfo DeviceInfo
	if decodeHeaderJSON(r.Header.Get(headerClientDevice), &devInfo) {
		devInfo = normalizeDeviceInfo(devInfo, "")
	}
	remoteIP := clientIP(r.RemoteAddr)
	if enc := encodeHeaderString(s.serverName); enc != "" {
		w.Header().Set(headerServerName, enc)
	}
	raw, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify:   true, // 移动端与原生客户端不带浏览器 Origin，由 Authenticate 承担鉴权
		CompressionMode:      websocket.CompressionNoContextTakeover,
		CompressionThreshold: compressionThreshold,
	})
	if err != nil {
		return
	}
	raw.SetReadLimit(s.opts.ReadLimit)

	sc := s.newServerConn(raw, deviceID, devInfo, remoteIP)
	if !s.registerConn(sc) {
		sc.cancel()
		_ = raw.Close(websocket.StatusGoingAway, "server stopping")
		if closer, ok := sc.svc.(io.Closer); ok {
			_ = closer.Close()
		}
		return
	}
	defer s.unregisterConn(sc)

	// 在连接已注册进 s.conns 后二次确认授权未被并发撤销，彻底消除 Authenticate 与 Revoke 的 TOCTOU 窗口。
	if s.opts.Auth != nil && !s.opts.Auth.HasDevice(deviceID) {
		sc.close(CloseUnauthorized, "device revoked")
		sc.cleanup()
		return
	}
	if s.opts.Auth != nil && deviceID != "" {
		s.opts.Auth.RecordConnection(deviceID, devInfo, remoteIP)
	}
	s.emitChange()

	sc.serve()
}

func (s *Server) newServerConn(
	raw *websocket.Conn, deviceID string, info DeviceInfo, remoteIP string,
) *serverConn {
	ctx, cancel := context.WithCancel(context.Background())
	sc := &serverConn{
		srv:          s,
		ws:           raw,
		deviceID:     deviceID,
		deviceInfo:   info,
		remoteIP:     remoteIP,
		connectedAt:  time.Now().UTC(),
		ctx:          ctx,
		cancel:       cancel,
		notifyCh:     make(chan protocol.Notification, s.opts.QueueSize),
		respCh:       make(chan frame, 64),
		slowCh:       make(chan struct{}, 1),
		reqSem:       make(chan struct{}, maxConcurrentRequests),
		openSessions: make(map[string]bool),
		inflight:     make(map[uint64]context.CancelFunc),
	}
	sc.svc = s.connect(sc)
	return sc
}

func (s *Server) registerConn(sc *serverConn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return false
	}
	s.conns[sc] = struct{}{}
	s.wg.Add(1)
	return true
}

func (s *Server) unregisterConn(sc *serverConn) {
	s.mu.Lock()
	delete(s.conns, sc)
	s.mu.Unlock()
	if s.opts.Auth != nil && sc.deviceID != "" {
		s.opts.Auth.TouchLastSeen(sc.deviceID)
	}
	s.wg.Done()
	s.emitChange()
}

type serverConn struct {
	srv         *Server
	ws          *websocket.Conn
	svc         protocol.Service
	deviceID    string
	deviceInfo  DeviceInfo
	remoteIP    string
	connectedAt time.Time
	ctx         context.Context
	cancel      context.CancelFunc

	notifyCh chan protocol.Notification
	respCh   chan frame
	slowCh   chan struct{}
	reqSem   chan struct{}
	closed   atomic.Bool

	sessMu       sync.Mutex
	openSessions map[string]bool
	reqMu        sync.Mutex
	inflight     map[uint64]context.CancelFunc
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
	// 读循环退出（客户端断连或协议错误）后立即取消上下文，让在途 RPC 尽快返回并释放订阅。
	c.cancel()
	c.reqWG.Wait()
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
		if req.Cancel != 0 {
			c.cancelRequest(req.Cancel)
			continue
		}
		if req.ID == 0 || req.Method == "" {
			continue
		}
		select {
		case c.reqSem <- struct{}{}:
		case <-c.ctx.Done():
			return
		}
		c.reqWG.Go(func() {
			defer func() { <-c.reqSem }()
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

func (c *serverConn) cancelRequest(id uint64) {
	c.reqMu.Lock()
	cancel := c.inflight[id]
	c.reqMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *serverConn) handleRequest(req frame) {
	reqCtx, reqCancel := context.WithCancel(c.ctx)
	c.reqMu.Lock()
	c.inflight[req.ID] = reqCancel
	c.reqMu.Unlock()
	defer func() {
		c.reqMu.Lock()
		delete(c.inflight, req.ID)
		c.reqMu.Unlock()
		reqCancel()
	}()
	res, err := c.dispatch(reqCtx, req.Method, req.Params)
	c.sendResponse(req.ID, res, err)
}

func (c *serverConn) dispatch(
	ctx context.Context, method string, params jsontext.Value,
) (any, error) {
	switch method {
	case methodSessionNew, methodSessionOpen, methodSessionList, methodSessionOrganize,
		methodSessionDelete, methodSessionClose, methodSessionRename:
		return c.dispatchSession(ctx, method, params)
	case methodPromptSend, methodPromptQueueUpdate, methodPromptQueueDelete,
		methodPromptQueueResume, methodTurnCancel, methodSidePromptSend,
		methodSideTurnCancel, methodSideClear, methodSubagentStop,
		methodSubagentFlush, methodConfigSet:
		return c.dispatchTurn(ctx, method, params)
	case methodHistoryList:
		return c.handleListHistory(ctx, params)
	case methodHistoryUsers:
		return decodeAndCall(params, func(in protocol.ListUserMessagesRequest) (any, error) {
			return c.svc.ListUserMessages(ctx, in)
		})
	case methodAgentList, methodAgentReconnect, methodAgentAuthenticate, methodAgentQuota:
		return c.dispatchAgent(ctx, method, params)
	case methodWorkspaceList, methodWorkspaceTree, methodWorkspaceSearch,
		methodWorkspaceRead, methodWorkspaceChanges, methodWorkspaceDiff,
		methodWorkspaceBranches, methodWorkspaceHasRepos:
		return c.dispatchWorkspace(ctx, method, params)
	default:
		return nil, fmt.Errorf("%w: %s", protocol.ErrUnsupported, method)
	}
}

func (c *serverConn) dispatchSession(
	ctx context.Context, method string, params jsontext.Value,
) (any, error) {
	switch method {
	case methodSessionNew:
		return decodeAndCall(params, func(in protocol.NewSessionRequest) (any, error) {
			out, err := c.svc.NewSession(ctx, in)
			if err != nil {
				return nil, err
			}
			c.trackSession(out.SessionID, true)
			return out, nil
		})
	case methodSessionOpen:
		return decodeAndCall(params, func(in protocol.OpenSessionRequest) (any, error) {
			out, err := c.svc.OpenSession(ctx, in)
			if err != nil {
				return nil, err
			}
			c.trackSession(in.SessionID, true)
			encoded, err := encodeUpdates(out.State.SideChat.Updates)
			if err != nil {
				c.trackSession(in.SessionID, false)
				_ = c.svc.CloseSession(ctx, protocol.CloseSessionRequest{SessionID: in.SessionID})
				return nil, err
			}
			return wireOpenSessionResponse{OpenSessionResponse: out, SideChatUpdates: encoded}, nil
		})
	case methodSessionList:
		return decodeAndCall(params, func(in protocol.ListSessionsRequest) (any, error) {
			out, err := c.svc.ListSessions(ctx, in)
			if err == nil && in.All && in.OwnerID == "" &&
				(in.Type == "" || in.Type == protocol.SessionInteractive) {
				populateSessionProjects(ctx, out.Sessions)
			}
			return out, err
		})
	case methodSessionOrganize:
		return decodeAndCall(params, func(in protocol.OrganizeSessionRequest) (any, error) {
			return nil, c.svc.OrganizeSession(ctx, in)
		})
	case methodSessionDelete:
		return decodeAndCall(params, func(in protocol.DeleteSessionRequest) (any, error) {
			err := c.svc.DeleteSession(ctx, in)
			if err == nil {
				c.trackSession(in.SessionID, false)
			}
			return nil, err
		})
	case methodSessionClose:
		return decodeAndCall(params, func(in protocol.CloseSessionRequest) (any, error) {
			err := c.svc.CloseSession(ctx, in)
			if err == nil {
				c.trackSession(in.SessionID, false)
			}
			return nil, err
		})
	default:
		return decodeAndCall(params, func(in protocol.RenameSessionRequest) (any, error) {
			return nil, c.svc.RenameSession(ctx, in)
		})
	}
}

func (c *serverConn) dispatchTurn(
	ctx context.Context, method string, params jsontext.Value,
) (any, error) {
	switch method {
	case methodPromptSend:
		return decodeAndCall(params, func(in protocol.SendPromptRequest) (any, error) {
			return c.svc.SendPrompt(ctx, in)
		})
	case methodPromptQueueUpdate:
		return decodeAndCall(params, func(in protocol.UpdateQueuedPromptRequest) (any, error) {
			return nil, c.svc.UpdateQueuedPrompt(ctx, in)
		})
	case methodPromptQueueDelete:
		return decodeAndCall(params, func(in protocol.DeleteQueuedPromptRequest) (any, error) {
			return nil, c.svc.DeleteQueuedPrompt(ctx, in)
		})
	case methodPromptQueueResume:
		return decodeAndCall(params, func(in protocol.ResumePromptQueueRequest) (any, error) {
			return nil, c.svc.ResumePromptQueue(ctx, in)
		})
	case methodTurnCancel:
		return decodeAndCall(params, func(in protocol.CancelTurnRequest) (any, error) {
			return nil, c.svc.CancelTurn(ctx, in)
		})
	case methodSidePromptSend:
		return decodeAndCall(params, func(in protocol.SendSidePromptRequest) (any, error) {
			return c.svc.SendSidePrompt(ctx, in)
		})
	case methodSideTurnCancel:
		return decodeAndCall(params, func(in protocol.CancelSideTurnRequest) (any, error) {
			return nil, c.svc.CancelSideTurn(ctx, in)
		})
	case methodSideClear:
		return decodeAndCall(params, func(in protocol.ClearSideChatRequest) (any, error) {
			return nil, c.svc.ClearSideChat(ctx, in)
		})
	case methodSubagentStop:
		return decodeAndCall(params, func(in protocol.StopSubagentRequest) (any, error) {
			return nil, c.svc.StopSubagent(ctx, in)
		})
	case methodSubagentFlush:
		return decodeAndCall(params, func(in protocol.FlushSubagentResultsRequest) (any, error) {
			return nil, c.svc.FlushSubagentResults(ctx, in)
		})
	default:
		return decodeAndCall(params, func(in protocol.SetConfigOptionRequest) (any, error) {
			return c.svc.SetConfigOption(ctx, in)
		})
	}
}

func (c *serverConn) dispatchAgent(
	ctx context.Context, method string, params jsontext.Value,
) (any, error) {
	switch method {
	case methodAgentList:
		return c.svc.ListAgents(ctx, protocol.ListAgentsRequest{})
	case methodAgentReconnect:
		return decodeAndCall(params, func(in protocol.ReconnectAgentRequest) (any, error) {
			return nil, c.svc.ReconnectAgent(ctx, in)
		})
	case methodAgentAuthenticate:
		return decodeAndCall(params, func(in protocol.AuthenticateAgentRequest) (any, error) {
			return nil, c.svc.AuthenticateAgent(ctx, in)
		})
	default:
		return decodeAndCall(params, func(in protocol.GetAgentQuotaRequest) (any, error) {
			return c.svc.GetAgentQuota(ctx, in)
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

func (c *serverConn) handleListHistory(ctx context.Context, params jsontext.Value) (any, error) {
	var in protocol.ListHistoryRequest
	if err := unmarshalParams(params, &in); err != nil {
		return nil, err
	}
	resp, err := c.svc.ListHistory(ctx, in)
	if err != nil {
		return nil, err
	}
	encoded, err := encodeUpdates(resp.Updates)
	if err != nil {
		return nil, err
	}
	return wireListHistoryResponse{Updates: encoded, Oldest: resp.Oldest}, nil
}

func (c *serverConn) handleListWorkspaces(ctx context.Context) (ListWorkspacesResponse, error) {
	sessions, err := c.svc.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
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

func reachableURLs(boundAddr string, tlsOn bool) []string {
	scheme := "ws://"
	if tlsOn {
		scheme = "wss://"
	}
	host, port, err := net.SplitHostPort(boundAddr)
	if err != nil {
		return []string{scheme + boundAddr + Path}
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsUnspecified() {
		return []string{scheme + net.JoinHostPort(host, port) + Path}
	}
	candidates := lanIPv4Candidates()
	urls := make([]string, 0, max(1, len(candidates)))
	for _, v4 := range candidates {
		urls = append(urls, scheme+net.JoinHostPort(v4.String(), port)+Path)
	}
	if len(urls) == 0 {
		urls = append(urls, scheme+net.JoinHostPort("127.0.0.1", port)+Path)
	}
	return urls
}
