package ws

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// ClientOptions 配置 WebSocket 远程客户端的读上限、心跳、TLS 指纹钉扎与 Bearer 令牌。
type ClientOptions struct {
	ReadLimit    int64
	PingInterval time.Duration
	// Fingerprint 指定服务端叶证书的 SHA-256 指纹；非空时要求 wss:// 并在握手阶段强制钉扎校验。
	Fingerprint string
	// Token 指定单设备 Bearer 访问令牌，随升级请求 Authorization 头发送。
	Token string
	// Device 随升级请求头发送的客户端设备元数据，供服务端补全并实时展示设备信息。
	Device DeviceInfo
	// DialOptions 允许调用方进一步定制底层 WebSocket 建连选项。
	DialOptions *websocket.DialOptions
}

// Client 表示一条到桌面端 Atlas 的 WebSocket 远程连接，实现 protocol.Service。
// 连接断开后不再隐式重连，调用方通过 Done 与 Err 感知断连并重新 Dial 与 OpenSession 恢复订阅。
type Client struct {
	ws          *websocket.Conn
	sub         protocol.Subscriber
	opts        ClientOptions
	endpoint    string
	serverName  string
	httpClient  *http.Client
	httpCleanup func()
	ctx         context.Context
	cancel      context.CancelFunc

	nextID  atomic.Uint64
	writeCh chan frame

	mu       sync.Mutex
	pending  map[uint64]chan frame
	closeErr error
	done     chan struct{}
	closed   atomic.Bool
}

var _ protocol.Service = (*Client)(nil)

// NormalizeURL 规范化连接地址：支持 ws:// 与 wss://，缺省路径自动补齐 /ws。
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("连接地址不能为空")
	}
	if !strings.Contains(raw, "://") {
		raw = "ws://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("连接地址格式无效：%w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return "", fmt.Errorf("不支持的协议 %q，请使用 ws:// 或 wss://", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("连接地址缺少主机名")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = Path
	}
	return u.String(), nil
}

// Dial 建立到桌面端 WebSocket 服务端的连接并启动读写与心跳循环。
func Dial(
	ctx context.Context, rawURL string, sub protocol.Subscriber, opts ClientOptions,
) (*Client, error) {
	target, err := NormalizeURL(rawURL)
	if err != nil {
		return nil, err
	}
	dialOpts, httpCli, cleanup, err := buildDialOptions(target, opts)
	if err != nil {
		return nil, err
	}
	opts.ReadLimit = cmp.Or(opts.ReadLimit, defaultReadLimit)
	opts.PingInterval = cmp.Or(opts.PingInterval, defaultPingInterval)

	raw, resp, err := websocket.Dial(ctx, target, dialOpts)
	if err != nil {
		cleanup()
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return nil, ErrUnauthorized
		}
		return nil, err
	}
	raw.SetReadLimit(opts.ReadLimit)

	cctx, cancel := context.WithCancel(context.Background())
	serverName := ""
	if resp != nil {
		serverName = decodeHeaderString(resp.Header.Get(headerServerName))
	}
	c := &Client{
		ws:          raw,
		sub:         sub,
		opts:        opts,
		endpoint:    target,
		serverName:  serverName,
		httpClient:  httpCli,
		httpCleanup: cleanup,
		ctx:         cctx,
		cancel:      cancel,
		writeCh:     make(chan frame, 64),
		pending:     make(map[uint64]chan frame),
		done:        make(chan struct{}),
	}
	go c.run()
	return c, nil
}

func buildDialOptions(
	target string, opts ClientOptions,
) (*websocket.DialOptions, *http.Client, func(), error) {
	noop := func() {}
	fp, err := NormalizeFingerprint(opts.Fingerprint)
	if err != nil {
		return nil, nil, noop, err
	}
	if fp != "" && strings.HasPrefix(target, "ws://") {
		return nil, nil, noop, errors.New("配置了证书指纹时必须使用 wss:// 加密连接")
	}
	var out websocket.DialOptions
	if opts.DialOptions != nil {
		out = *opts.DialOptions
	} else {
		out.CompressionMode = websocket.CompressionNoContextTakeover
		out.CompressionThreshold = compressionThreshold
	}
	cleanup := noop
	if fp != "" && out.HTTPClient == nil {
		tlsCfg, err := PinnedTLSConfig(fp)
		if err != nil {
			return nil, nil, noop, err
		}
		var tr *http.Transport
		if base, ok := http.DefaultTransport.(*http.Transport); ok {
			tr = base.Clone()
		} else {
			tr = &http.Transport{}
		}
		tr.TLSClientConfig = tlsCfg
		out.HTTPClient = &http.Client{Transport: tr}
		cleanup = tr.CloseIdleConnections
	}
	httpCli := out.HTTPClient
	if httpCli == nil {
		httpCli = http.DefaultClient
	}
	if tok := strings.TrimSpace(opts.Token); tok != "" {
		hdr := out.HTTPHeader.Clone()
		if hdr == nil {
			hdr = make(http.Header)
		}
		hdr.Set("Authorization", "Bearer "+tok)
		out.HTTPHeader = hdr
	}
	normDev := normalizeDeviceInfo(opts.Device, "")
	if !normDev.empty() {
		if enc := encodeHeaderJSON(normDev); enc != "" {
			hdr := out.HTTPHeader.Clone()
			if hdr == nil {
				hdr = make(http.Header)
			}
			hdr.Set(headerClientDevice, enc)
			out.HTTPHeader = hdr
		}
	}
	return &out, httpCli, cleanup, nil
}

// ServerName 返回服务端在握手响应头中声明的桌面主机名；旧版服务端未提供时返回空串。
func (c *Client) ServerName() string { return c.serverName }

// Done 在连接关闭后关闭，供上层监听断连并触发重连。
func (c *Client) Done() <-chan struct{} { return c.done }

// Err 返回导致连接结束的错误；主动调用 Close 时返回 nil。
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeErr
}

// Close 主动关闭连接并唤醒所有在途请求。
func (c *Client) Close() error {
	c.finish(nil)
	<-c.done
	return nil
}

// Ping 主动向服务端发送一次 WebSocket Ping 并等待 Pong，用于移动端回前台时快速探活半开连接。
func (c *Client) Ping(ctx context.Context) error {
	if c.closed.Load() {
		return cmp.Or(c.Err(), errors.New("连接已关闭"))
	}
	if err := c.ws.Ping(ctx); err != nil {
		mapped := mapCloseError(err)
		if isServerCloseError(mapped) {
			return mapped
		}
		if c.closed.Load() {
			return cmp.Or(c.Err(), mapped)
		}
		return mapped
	}
	return nil
}

func mapCloseError(err error) error {
	if err == nil {
		return nil
	}
	switch websocket.CloseStatus(err) {
	case CloseUnauthorized:
		return ErrUnauthorized
	case CloseDisconnected:
		return ErrDisconnectedByServer
	default:
		return err
	}
}

func isServerCloseError(err error) bool {
	return errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrDisconnectedByServer)
}

func (c *Client) run() {
	var wg sync.WaitGroup
	wg.Go(c.writeLoop)
	c.readLoop()
	c.cancel()
	wg.Wait()
	close(c.done)
}

func (c *Client) finish(err error) {
	err = mapCloseError(err)
	c.mu.Lock()
	if c.closed.Load() {
		// writeLoop 抢先写入通用网络错误时，允许 readLoop 解析出的明确关闭码（4003/4004）覆盖。
		if isServerCloseError(err) && c.closeErr != nil && !isServerCloseError(c.closeErr) {
			c.closeErr = err
		}
		c.mu.Unlock()
		return
	}
	c.closed.Store(true)
	c.closeErr = err
	pending := c.pending
	c.pending = nil
	c.mu.Unlock()

	c.cancel()
	if err == nil {
		_ = c.ws.Close(websocket.StatusNormalClosure, "")
	} else {
		_ = c.ws.CloseNow()
	}
	if c.httpCleanup != nil {
		c.httpCleanup()
	}
	fail := cmp.Or(err, errors.New("连接已关闭"))
	for _, ch := range pending {
		ch <- frame{Error: encodeError(fail)}
	}
}

func (c *Client) readLoop() {
	for {
		_, data, err := c.ws.Read(c.ctx)
		if err != nil {
			c.finish(err)
			return
		}
		var f frame
		if err := json.Unmarshal(data, &f); err != nil {
			c.finish(err)
			return
		}
		if f.Event != nil {
			// 未知更新类型按前向兼容忽略，避免旧版移动端因新版桌面端新增事件而断连。
			if c.sub != nil {
				if n, err := decodeNotification(f.Event); err == nil {
					c.sub.Receive(n)
				}
			}
			continue
		}
		if f.ID != 0 {
			c.mu.Lock()
			ch := c.pending[f.ID]
			delete(c.pending, f.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- f
			}
		}
	}
}

func (c *Client) writeLoop() {
	ticker := time.NewTicker(c.opts.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			return
		case f := <-c.writeCh:
			data, err := json.Marshal(f)
			if err != nil {
				continue
			}
			wctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
			err = c.ws.Write(wctx, websocket.MessageText, data)
			cancel()
			if err != nil {
				c.finish(err)
				return
			}
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
			err := c.ws.Ping(pctx)
			cancel()
			if err != nil {
				c.finish(err)
				return
			}
		}
	}
}

func (c *Client) call(ctx context.Context, method string, params, out any) error {
	var rawParams []byte
	if params != nil {
		var err error
		rawParams, err = json.Marshal(params)
		if err != nil {
			return err
		}
	}
	id := c.nextID.Add(1)
	ch := make(chan frame, 1)

	c.mu.Lock()
	if c.pending == nil {
		err := cmp.Or(c.closeErr, errors.New("连接已关闭"))
		c.mu.Unlock()
		return err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	req := frame{ID: id, Method: method, Params: rawParams}
	select {
	case c.writeCh <- req:
	case <-ctx.Done():
		c.removePending(id)
		return ctx.Err()
	case <-c.done:
		return cmp.Or(c.Err(), errors.New("连接已关闭"))
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return decodeError(resp.Error)
		}
		if out != nil && len(resp.Result) > 0 {
			return json.Unmarshal(resp.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.removePending(id)
		c.sendCancel(id)
		return ctx.Err()
	case <-c.done:
		return cmp.Or(c.Err(), errors.New("连接已关闭"))
	}
}

func (c *Client) sendCancel(id uint64) {
	if id == 0 || c.closed.Load() {
		return
	}
	select {
	case c.writeCh <- frame{Cancel: id}:
	default:
	}
}

func (c *Client) removePending(id uint64) {
	c.mu.Lock()
	if c.pending != nil {
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

// ListWorkspaces 返回桌面端已知的工作目录与默认目录。
func (c *Client) ListWorkspaces(ctx context.Context) (ListWorkspacesResponse, error) {
	var out ListWorkspacesResponse
	err := c.call(ctx, methodWorkspaceList, ListWorkspacesRequest{}, &out)
	return out, err
}

func (c *Client) NewSession(
	ctx context.Context, req protocol.NewSessionRequest,
) (protocol.NewSessionResponse, error) {
	var out protocol.NewSessionResponse
	err := c.call(ctx, methodSessionNew, req, &out)
	return out, err
}

func (c *Client) OpenSession(
	ctx context.Context, req protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	var raw wireOpenSessionResponse
	if err := c.call(ctx, methodSessionOpen, req, &raw); err != nil {
		return protocol.OpenSessionResponse{}, err
	}
	raw.State.SideChat.Updates = decodeUpdatesBestEffort(raw.SideChatUpdates)
	return raw.OpenSessionResponse, nil
}

func (c *Client) ListSessions(
	ctx context.Context, req protocol.ListSessionsRequest,
) (protocol.ListSessionsResponse, error) {
	var out protocol.ListSessionsResponse
	err := c.call(ctx, methodSessionList, req, &out)
	return out, err
}

func (c *Client) OrganizeSession(ctx context.Context, req protocol.OrganizeSessionRequest) error {
	return c.call(ctx, methodSessionOrganize, req, nil)
}

func (c *Client) DeleteSession(ctx context.Context, req protocol.DeleteSessionRequest) error {
	return c.call(ctx, methodSessionDelete, req, nil)
}

func (c *Client) CloseSession(ctx context.Context, req protocol.CloseSessionRequest) error {
	return c.call(ctx, methodSessionClose, req, nil)
}

func (c *Client) RenameSession(ctx context.Context, req protocol.RenameSessionRequest) error {
	return c.call(ctx, methodSessionRename, req, nil)
}

func (c *Client) SendPrompt(
	ctx context.Context, req protocol.SendPromptRequest,
) (protocol.SendPromptResponse, error) {
	var out protocol.SendPromptResponse
	err := c.call(ctx, methodPromptSend, req, &out)
	return out, err
}

func (c *Client) UpdateQueuedPrompt(
	ctx context.Context, req protocol.UpdateQueuedPromptRequest,
) error {
	return c.call(ctx, methodPromptQueueUpdate, req, nil)
}

func (c *Client) DeleteQueuedPrompt(
	ctx context.Context, req protocol.DeleteQueuedPromptRequest,
) error {
	return c.call(ctx, methodPromptQueueDelete, req, nil)
}

func (c *Client) ResumePromptQueue(
	ctx context.Context, req protocol.ResumePromptQueueRequest,
) error {
	return c.call(ctx, methodPromptQueueResume, req, nil)
}

func (c *Client) CancelTurn(ctx context.Context, req protocol.CancelTurnRequest) error {
	return c.call(ctx, methodTurnCancel, req, nil)
}

func (c *Client) SendSidePrompt(
	ctx context.Context, req protocol.SendSidePromptRequest,
) (protocol.SendSidePromptResponse, error) {
	var out protocol.SendSidePromptResponse
	err := c.call(ctx, methodSidePromptSend, req, &out)
	return out, err
}

func (c *Client) CancelSideTurn(ctx context.Context, req protocol.CancelSideTurnRequest) error {
	return c.call(ctx, methodSideTurnCancel, req, nil)
}

func (c *Client) ClearSideChat(ctx context.Context, req protocol.ClearSideChatRequest) error {
	return c.call(ctx, methodSideClear, req, nil)
}

func (c *Client) StopSubagent(ctx context.Context, req protocol.StopSubagentRequest) error {
	return c.call(ctx, methodSubagentStop, req, nil)
}

func (c *Client) FlushSubagentResults(
	ctx context.Context, req protocol.FlushSubagentResultsRequest,
) error {
	return c.call(ctx, methodSubagentFlush, req, nil)
}

func (c *Client) SetConfigOption(
	ctx context.Context, req protocol.SetConfigOptionRequest,
) (protocol.SetConfigOptionResponse, error) {
	var out protocol.SetConfigOptionResponse
	err := c.call(ctx, methodConfigSet, req, &out)
	return out, err
}

func (c *Client) ListHistory(
	ctx context.Context, req protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	var raw wireListHistoryResponse
	if err := c.call(ctx, methodHistoryList, req, &raw); err != nil {
		return protocol.ListHistoryResponse{}, err
	}
	updates, err := decodeUpdates(raw.Updates)
	if err != nil {
		return protocol.ListHistoryResponse{}, err
	}
	return protocol.ListHistoryResponse{Updates: updates, Oldest: raw.Oldest}, nil
}

func (c *Client) ListUserMessages(
	ctx context.Context, req protocol.ListUserMessagesRequest,
) (protocol.ListUserMessagesResponse, error) {
	var out protocol.ListUserMessagesResponse
	err := c.call(ctx, methodHistoryUsers, req, &out)
	return out, err
}

func (c *Client) ListAgents(
	ctx context.Context, req protocol.ListAgentsRequest,
) (protocol.ListAgentsResponse, error) {
	var out protocol.ListAgentsResponse
	err := c.call(ctx, methodAgentList, req, &out)
	return out, err
}

func (c *Client) ReconnectAgent(ctx context.Context, req protocol.ReconnectAgentRequest) error {
	return c.call(ctx, methodAgentReconnect, req, nil)
}

func (c *Client) AuthenticateAgent(
	ctx context.Context, req protocol.AuthenticateAgentRequest,
) error {
	return c.call(ctx, methodAgentAuthenticate, req, nil)
}

func (c *Client) ReloadAgents(_ context.Context, _ protocol.ReloadAgentsRequest) error {
	return protocol.ErrUnsupported
}

func (c *Client) TestAgent(
	_ context.Context, _ protocol.TestAgentRequest,
) (protocol.TestAgentResponse, error) {
	return protocol.TestAgentResponse{}, protocol.ErrUnsupported
}

func (c *Client) GetAgentQuota(
	ctx context.Context, req protocol.GetAgentQuotaRequest,
) (protocol.GetAgentQuotaResponse, error) {
	var out protocol.GetAgentQuotaResponse
	err := c.call(ctx, methodAgentQuota, req, &out)
	return out, err
}
