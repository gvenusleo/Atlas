// Package acpclient 基于 coder/acp-go-sdk 托管单个外部 ACP Agent 子进程，
// 负责懒启动、自动批准权限、本地 next_turn 队列以及 ACP 与 protocol 之间的翻译。
package acpclient

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/shellenv"
)

const (
	initTimeout = 20 * time.Second
	stderrLimit = 8 * 1024
)

// Transport 表示连接到 ACP Agent 的读写流与生命周期钩子；测试可替换为内存管道。
type Transport struct {
	Stdin  io.WriteCloser
	Stdout io.ReadCloser
	Stderr func() string
	// Wait 在 Stdout 读完（conn.Done 关闭）后等待底层进程退出。
	Wait func() error
	// Close 终止底层进程与输入流，须在任何时候都可快速返回而不死锁。
	Close func() error
}

// DialFunc 建立到指定外部 Agent 的传输层。
type DialFunc func(ctx context.Context, cfg config.AgentConfig) (*Transport, error)

// Options 是创建 Client 时的可选依赖与回调。
type Options struct {
	ClientName    string
	ClientVersion string
	Dial          DialFunc
	FetchQuota    QuotaFunc
	OnNotify      func(protocol.Notification)
	// OnSessionTouched 在外部会话发生创建、发消息或标题更新时通知路由层刷新本地索引。
	OnSessionTouched func(info protocol.SessionInfo, titleExplicit bool)
}

type sessionGate struct {
	mu   sync.Mutex
	refs int
}

// Client 托管一个已配置外部 ACP Agent 的共享连接与全部活跃会话。
type Client struct {
	opts       Options
	dial       DialFunc
	fetchQuota QuotaFunc
	quota      quotaState
	lifeCtx    context.Context
	lifeCancel context.CancelFunc
	turnWG     sync.WaitGroup
	quotaWG    sync.WaitGroup

	connectMu sync.Mutex // 串行化启动、重连与关闭

	lockMu       sync.Mutex
	sessionLocks map[string]*sessionGate

	mu              sync.Mutex
	cfg             config.AgentConfig
	conn            *acpConn
	connectingConn  *acpConn
	connectingAuth  *connectingAuthState
	transport       *Transport
	connGen         uint64
	epochSeq        uint64
	status          protocol.AgentStatus
	errText         string
	stderr          string
	agentName       string
	version         string
	subscription    string
	subFromMeta     bool
	subscriptionGen uint64
	acpQuota        bool
	agentCaps       acp.AgentCapabilities
	protoCaps       protocol.SessionCapabilities
	authMethods     []acp.AuthMethod
	auth            *protocol.AuthChallenge
	sessions        map[string]*session
	closed          bool
}

// New 创建外部 ACP Agent 客户端；此时不启动子进程，首次实际使用时再懒启动。
func New(cfg config.AgentConfig, opts Options) *Client {
	dial := opts.Dial
	if dial == nil {
		dial = dialProcess
	}
	fetchQuota := opts.FetchQuota
	if fetchQuota == nil {
		fetchQuota = fetchAntigravityQuota
	}
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	return &Client{
		opts:         opts,
		dial:         dial,
		fetchQuota:   fetchQuota,
		lifeCtx:      lifeCtx,
		lifeCancel:   lifeCancel,
		sessionLocks: make(map[string]*sessionGate),
		cfg:          cloneConfig(cfg),
		status:       protocol.AgentIdle,
		protoCaps:    protocol.SessionCapabilities{Quota: supportsAntigravityQuota(cfg)},
		sessions:     make(map[string]*session),
	}
}

func cloneConfig(cfg config.AgentConfig) config.AgentConfig {
	cfg.Args = slices.Clone(cfg.Args)
	cfg.Env = maps.Clone(cfg.Env)
	return cfg
}

// Config 返回当前 Agent 配置快照。
func (c *Client) Config() config.AgentConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneConfig(c.cfg)
}

// UpdateConfig 更新配置；若启动命令、参数或环境变量变化，同步刷新额度能力并重置额度缓存。
func (c *Client) UpdateConfig(cfg config.AgentConfig) {
	c.mu.Lock()
	launchChanged := c.cfg.Command != cfg.Command ||
		!slices.Equal(c.cfg.Args, cfg.Args) ||
		!maps.Equal(c.cfg.Env, cfg.Env)
	c.cfg = cloneConfig(cfg)
	if launchChanged {
		c.clearSubscriptionLocked()
		c.acpQuota = false
		c.protoCaps.Quota = supportsAntigravityQuota(cfg)
	}
	c.mu.Unlock()
	if launchChanged {
		c.resetQuota()
	}
}

// Info 返回当前 Agent 的元信息与运行状态快照。
func (c *Client) Info(isDefault bool) protocol.AgentInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return protocol.AgentInfo{
		ID:           c.cfg.ID,
		Name:         c.cfg.Name,
		Kind:         protocol.AgentACP,
		Status:       c.status,
		Default:      isDefault,
		Error:        c.errText,
		Stderr:       c.stderr,
		Version:      c.version,
		Subscription: c.subscription,
		Capabilities: c.protoCaps,
		Auth:         cloneAuth(c.auth),
	}
}

// Connected 报告子进程与连接当前是否就绪。
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil && c.status == protocol.AgentReady
}

// EnsureConnected 在未连接时启动子进程并完成 initialize 握手。
func (c *Client) EnsureConnected(ctx context.Context) error {
	_, err := c.ensureConn(ctx)
	return err
}

func (c *Client) ensureConn(ctx context.Context) (*acpConn, error) {
	if conn, err := c.activeConn(); conn != nil || err != nil {
		return conn, err
	}
	c.connectMu.Lock()
	defer c.connectMu.Unlock()
	if conn, err := c.activeConn(); conn != nil || err != nil {
		return conn, err
	}
	return c.connectLocked(ctx)
}

func (c *Client) activeConn() (*acpConn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, protocol.ErrClosed
	}
	if c.conn != nil && (c.status == protocol.AgentReady ||
		c.status == protocol.AgentAuthRequired) {
		return c.conn, nil
	}
	return nil, nil
}

func (c *Client) connectLocked(ctx context.Context) (*acpConn, error) {
	c.mu.Lock()
	cfg := cloneConfig(c.cfg)
	c.status = protocol.AgentStarting
	c.errText, c.stderr = "", ""
	c.mu.Unlock()

	initCtx, cancel := context.WithTimeout(c.lifeCtx, initTimeout)
	defer cancel()
	stopCaller := context.AfterFunc(ctx, cancel)
	defer stopCaller()

	tr, err := c.dial(initCtx, cfg)
	if err != nil {
		c.setConnectError(err, "")
		return nil, err
	}
	conn := newACPConn(c, tr.Stdin, tr.Stdout)
	resp, err := conn.Initialize(initCtx, c.initializeRequest())
	if err != nil {
		_ = tr.Close()
		<-conn.Done()
		if tr.Wait != nil {
			_ = tr.Wait()
		}
		stderr := readStderr(tr)
		c.setConnectError(err, stderr)
		return nil, wrapInitError(cfg.Name, err, stderr)
	}
	return c.finishConnect(initCtx, cfg, conn, tr, resp)
}

type connectingAuthState struct {
	state        acp.UnstableAuthState
	subscription string
}

func (c *Client) finishConnect(
	ctx context.Context, cfg config.AgentConfig, conn *acpConn,
	tr *Transport, resp acpInitResponse,
) (*acpConn, error) {
	protoCaps := translateCapabilities(resp.AgentCapabilities)
	protoCaps.Quota = resp.QuotaCap || supportsAntigravityQuota(cfg)
	agentName, version := "", ""
	if resp.AgentInfo != nil {
		agentName, version = resp.AgentInfo.Name, resp.AgentInfo.Version
	}

	c.resetQuota()

	// 握手期间仅通过 connectingConn 接收异步 auth/quota 通知，不提前写入 c.conn，
	// 防止并发调用绕过 connectMu 拿走尚未启动 watchDisconnect 的连接。
	c.mu.Lock()
	if c.closed || c.lifeCtx.Err() != nil {
		c.mu.Unlock()
		closeTransportAndWait(conn, tr)
		return nil, protocol.ErrClosed
	}
	c.connectingConn = conn
	c.connectingAuth = nil
	c.acpQuota = resp.QuotaCap
	c.mu.Unlock()

	auth, accountSub := c.probeAuthStatus(
		ctx, conn, resp.AgentCapabilities, resp.AuthMethods, cfg,
	)

	c.mu.Lock()
	pending := c.connectingAuth
	c.connectingConn = nil
	c.connectingAuth = nil
	if c.closed || c.lifeCtx.Err() != nil {
		c.mu.Unlock()
		closeTransportAndWait(conn, tr)
		return nil, protocol.ErrClosed
	}
	status, finalAuth, finalSub := mergeConnectAuth(
		pending, auth, accountSub, resp.AuthMethods, cfg,
	)
	c.connGen++
	gen := c.connGen
	c.conn, c.transport = conn, tr
	c.status, c.errText, c.stderr = status, "", ""
	c.agentName, c.version = agentName, version
	c.clearSubscriptionLocked()
	if finalSub != "" {
		c.subscription = finalSub
	}
	c.acpQuota = resp.QuotaCap
	c.agentCaps, c.protoCaps = resp.AgentCapabilities, protoCaps
	c.authMethods, c.auth = resp.AuthMethods, finalAuth
	c.mu.Unlock()

	c.broadcastAgentState()
	go c.watchDisconnect(gen, conn, tr)
	return conn, nil
}

func mergeConnectAuth(
	pending *connectingAuthState,
	probedAuth *protocol.AuthChallenge,
	probedSub string,
	methods []acp.AuthMethod,
	cfg config.AgentConfig,
) (protocol.AgentStatus, *protocol.AuthChallenge, string) {
	if pending != nil {
		switch pending.state {
		case acp.UnstableAuthStateUnauthenticated:
			return protocol.AgentAuthRequired, &protocol.AuthChallenge{
				Message: "需要登录后才能使用该 Agent",
				Methods: translateAuthMethods(methods, cfg),
			}, ""
		case acp.UnstableAuthStateAuthenticated:
			return protocol.AgentReady, nil, cmp.Or(pending.subscription, probedSub)
		}
		if pending.subscription != "" {
			probedSub = pending.subscription
		}
	}
	if probedAuth != nil {
		return protocol.AgentAuthRequired, probedAuth, ""
	}
	return protocol.AgentReady, nil, probedSub
}

func closeTransportAndWait(conn *acpConn, tr *Transport) {
	if tr != nil && tr.Close != nil {
		_ = tr.Close()
	}
	if conn != nil {
		<-conn.Done()
	}
	if tr != nil && tr.Wait != nil {
		_ = tr.Wait()
	}
}

func (c *Client) initializeRequest() acp.InitializeRequest {
	return acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersionNumber,
		ClientInfo: &acp.Implementation{
			Name:    cmp.Or(c.opts.ClientName, "atlas"),
			Version: cmp.Or(c.opts.ClientVersion, "dev"),
		},
		ClientCapabilities: acp.ClientCapabilities{
			Auth: acp.AuthCapabilities{Terminal: true},
			Plan: &acp.PlanCapabilities{},
			Session: &acp.ClientSessionCapabilities{
				Compaction: &acp.CompactionCapabilities{},
				Notices:    &acp.NoticeCapabilities{},
				ConfigOptions: &acp.SessionConfigOptionsCapabilities{
					Boolean: &acp.BooleanConfigOptionCapabilities{},
				},
			},
		},
	}
}

func (c *Client) probeAuthStatus(
	ctx context.Context, conn *acpConn,
	caps acp.AgentCapabilities, methods []acp.AuthMethod, cfg config.AgentConfig,
) (*protocol.AuthChallenge, string) {
	if caps.Auth.Status == nil {
		return nil, ""
	}
	st, err := conn.UnstableAuthStatus(ctx, acp.UnstableAuthStatusRequest{})
	if err != nil {
		return nil, ""
	}
	if st.State == acp.UnstableAuthStateUnauthenticated {
		return &protocol.AuthChallenge{
			Message: "需要登录后才能使用该 Agent",
			Methods: translateAuthMethods(methods, cfg),
		}, ""
	}
	return nil, extractActiveAccountLabel(st.Accounts)
}

func (c *Client) watchDisconnect(gen uint64, conn *acpConn, tr *Transport) {
	<-conn.Done()
	stderr := readStderr(tr)

	// 流已关闭时立即切换为断连态并释放旧会话，避免子进程或其孙进程占着 stderr 拖住状态更新。
	c.mu.Lock()
	if c.connGen != gen || c.closed {
		c.mu.Unlock()
		return
	}
	c.conn, c.transport = nil, nil
	c.clearSubscriptionLocked()
	c.status, c.stderr = protocol.AgentDisconnected, stderr
	c.errText = "Agent 进程已断开连接"
	errMsg := c.errText
	sessions := slices.Collect(maps.Values(c.sessions))
	clear(c.sessions)
	c.mu.Unlock()

	for _, s := range sessions {
		s.abortDisconnected(errMsg)
	}
	c.invalidateQuota()
	c.broadcastAgentState()

	c.reapTransport(gen, tr)
}

func (c *Client) reapTransport(gen uint64, tr *Transport) {
	if tr == nil || tr.Wait == nil {
		return
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- tr.Wait() }()

	var waitErr error
	select {
	case waitErr = <-waitCh:
	case <-time.After(processWaitDelay):
		// 流断开后进程仍未退出，终止进程组避免僵尸进程与泄漏的 stderr 管道。
		if tr.Close != nil {
			_ = tr.Close()
		}
		select {
		case waitErr = <-waitCh:
		case <-time.After(processWaitDelay):
		}
	}
	stderr := readStderr(tr)
	c.mu.Lock()
	if c.connGen != gen || c.closed || c.status != protocol.AgentDisconnected {
		c.mu.Unlock()
		return
	}
	changed := false
	if waitErr != nil {
		nextErr := fmt.Sprintf("Agent 进程已退出：%v", waitErr)
		if nextErr != c.errText {
			c.errText, changed = nextErr, true
		}
	}
	if stderr != "" && stderr != c.stderr {
		c.stderr, changed = stderr, true
	}
	c.mu.Unlock()
	if changed {
		c.invalidateQuota()
		c.broadcastAgentState()
	}
}

// Reconnect 断开旧连接并重新启动子进程完成初始化。
func (c *Client) Reconnect(ctx context.Context) error {
	c.invalidateQuota()
	c.disconnectCurrent("正在重新连接 Agent")
	return c.EnsureConnected(ctx)
}

// Authenticate 执行外部 Agent 声明的 authenticate 鉴权方法，成功后清除鉴权告警。
func (c *Client) Authenticate(ctx context.Context, methodID string) error {
	conn, err := c.ensureConn(ctx)
	if err != nil {
		return err
	}
	if _, err := conn.Authenticate(ctx, acp.AuthenticateRequest{
		MethodId: acp.AuthMethodId(methodID),
	}); err != nil {
		return fmt.Errorf("鉴权失败：%w", err)
	}
	c.mu.Lock()
	authChanged := c.clearAuthRequiredLocked()
	subCleared := c.clearSubscriptionLocked()
	c.mu.Unlock()
	c.invalidateQuota()
	if authChanged || subCleared {
		c.broadcastAgentState()
	}
	return nil
}

// Close 永久关闭客户端、终止子进程并在 ctx 期限内等待在途轮次与额度拉取结束。
func (c *Client) Close(ctx context.Context) error {
	c.lifeCancel()
	c.closeQuota()
	c.connectMu.Lock()
	c.mu.Lock()
	c.closed = true
	tr, conn := c.transport, c.conn
	c.conn, c.transport = nil, nil
	c.clearSubscriptionLocked()
	c.status = protocol.AgentDisconnected
	sessions := slices.Collect(maps.Values(c.sessions))
	clear(c.sessions)
	c.mu.Unlock()
	c.connectMu.Unlock()

	for _, s := range sessions {
		s.abortDisconnected(protocol.ErrClosed.Error())
	}
	var closeErr error
	if tr != nil && tr.Close != nil {
		closeErr = tr.Close()
	}
	if conn != nil {
		select {
		case <-conn.Done():
			if tr != nil && tr.Wait != nil {
				_ = tr.Wait()
			}
		case <-ctx.Done():
		}
	}
	done := make(chan struct{})
	go func() {
		c.turnWG.Wait()
		c.quotaWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	c.broadcastAgentState()
	return closeErr
}

func (c *Client) disconnectCurrent(reason string) {
	c.connectMu.Lock()
	c.mu.Lock()
	tr, conn := c.transport, c.conn
	c.connGen++
	c.conn, c.transport = nil, nil
	c.clearSubscriptionLocked()
	if !c.closed {
		c.status = protocol.AgentDisconnected
	}
	sessions := slices.Collect(maps.Values(c.sessions))
	clear(c.sessions)
	c.mu.Unlock()
	c.connectMu.Unlock()

	for _, s := range sessions {
		s.abortDisconnected(reason)
	}
	if tr != nil && tr.Close != nil {
		_ = tr.Close()
	}
	if conn != nil {
		<-conn.Done()
		if tr != nil && tr.Wait != nil {
			_ = tr.Wait()
		}
	}
}

func (c *Client) lockSession(remoteID string) func() {
	c.lockMu.Lock()
	g := c.sessionLocks[remoteID]
	if g == nil {
		g = &sessionGate{}
		c.sessionLocks[remoteID] = g
	}
	g.refs++
	c.lockMu.Unlock()

	g.mu.Lock()
	return func() {
		g.mu.Unlock()
		c.lockMu.Lock()
		g.refs--
		if g.refs == 0 && c.sessionLocks[remoteID] == g {
			delete(c.sessionLocks, remoteID)
		}
		c.lockMu.Unlock()
	}
}

func (c *Client) nextEpochLocked() uint64 {
	c.epochSeq++
	return c.epochSeq
}

func (c *Client) setConnectError(err error, stderr string) {
	c.mu.Lock()
	c.status = protocol.AgentError
	c.errText = err.Error()
	c.stderr = stderr
	c.mu.Unlock()
	c.broadcastAgentState()
}

func wrapInitError(name string, err error, stderr string) error {
	if stderr != "" {
		return fmt.Errorf("连接 %s 失败：%w（%s）", name, err, firstLine(stderr))
	}
	return fmt.Errorf("连接 %s 失败：%w", name, err)
}

func (c *Client) handleRPCError(conn *acpConn, err error) error {
	if reqErr, ok := errors.AsType[*acp.RequestError](err); ok && reqErr.Code == -32000 {
		c.mu.Lock()
		if c.closed || (conn != nil && c.conn != conn) {
			c.mu.Unlock()
			return err
		}
		c.clearSubscriptionLocked()
		c.status = protocol.AgentAuthRequired
		c.auth = &protocol.AuthChallenge{
			Message: cmp.Or(clipQuotaError(reqErr.Message), "需要登录后才能继续"),
			Methods: translateAuthMethods(c.authMethods, c.cfg),
		}
		c.mu.Unlock()
		c.resetQuota()
		c.broadcastAgentState()
	}
	return err
}

func (c *Client) clearSubscriptionLocked() bool {
	c.subscriptionGen++
	c.subFromMeta = false
	if c.subscription == "" {
		return false
	}
	c.subscription = ""
	return true
}

func (c *Client) currentSubscriptionGen() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.subscriptionGen
}

func (c *Client) clearAuthRequiredLocked() bool {
	changed := c.auth != nil || c.status == protocol.AgentAuthRequired
	c.auth = nil
	if c.status == protocol.AgentAuthRequired {
		c.status = protocol.AgentReady
		c.errText = ""
	}
	return changed
}

func (c *Client) clearAuthRequired() {
	c.mu.Lock()
	changed := c.clearAuthRequiredLocked()
	if changed {
		c.clearSubscriptionLocked()
	}
	c.mu.Unlock()
	if changed {
		c.invalidateQuota()
		c.broadcastAgentState()
	}
}

func (c *Client) broadcastAgentState() {
	if c.opts.OnNotify == nil {
		return
	}
	c.mu.Lock()
	update := protocol.AgentStateUpdate{
		AgentID:      c.cfg.ID,
		Status:       c.status,
		Error:        c.errText,
		Stderr:       c.stderr,
		Subscription: c.subscription,
		Capabilities: new(c.protoCaps),
		Auth:         cloneAuth(c.auth),
	}
	c.mu.Unlock()
	c.opts.OnNotify(protocol.Notification{Update: update})
}

// Test 临时拉起命令执行一次 ACP initialize 探测，供设置表单验证配置，完成后立即关闭子进程。
func Test(
	ctx context.Context, req protocol.TestAgentRequest, opts Options,
) (protocol.TestAgentResponse, error) {
	cfg := config.AgentConfig{
		ID:      "test",
		Name:    strings.TrimSpace(req.Command),
		Command: strings.TrimSpace(req.Command),
		Args:    req.Args,
		Env:     req.Env,
		Enabled: true,
	}
	if err := (&config.AgentsConfig{Agents: []config.AgentConfig{cfg}}).Validate(); err != nil {
		return protocol.TestAgentResponse{}, err
	}
	cli := New(cfg, opts)
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), processWaitDelay)
		defer cancel()
		_ = cli.Close(closeCtx)
	}()
	if err := cli.EnsureConnected(ctx); err != nil {
		return protocol.TestAgentResponse{}, err
	}
	cli.mu.Lock()
	defer cli.mu.Unlock()
	return protocol.TestAgentResponse{
		Name:         cmp.Or(cli.agentName, cfg.Command),
		Version:      cli.version,
		Capabilities: cli.protoCaps,
		Auth:         cloneAuth(cli.auth),
	}, nil
}

func dialProcess(_ context.Context, cfg config.AgentConfig) (*Transport, error) {
	env := shellenv.Merge(cfg.Env)
	bin, err := shellenv.LookPath(cfg.Command, env)
	if err != nil {
		return nil, fmt.Errorf("启动命令 %q 失败：%w", cfg.Command, err)
	}
	cmd := exec.Command(bin, cfg.Args...)
	configureProcess(cmd)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	}
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stdin 管道失败：%w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stdout 管道失败：%w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stderr 管道失败：%w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动命令 %q 失败：%w", cfg.Command, err)
	}
	stderr := &tailBuffer{limit: stderrLimit}
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		_, _ = io.Copy(stderr, stderrPipe)
	}()
	wait := sync.OnceValue(func() error {
		<-stderrDone
		return cmd.Wait()
	})
	return &Transport{
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: stderr.String,
		Wait:   wait,
		Close: func() error {
			_ = stdin.Close()
			killProcessTree(cmd)
			return nil
		},
	}, nil
}

func readStderr(tr *Transport) string {
	if tr == nil || tr.Stderr == nil {
		return ""
	}
	return strings.TrimSpace(tr.Stderr())
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

type tailBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	orig := len(p)
	if len(p) >= b.limit {
		b.buf.Reset()
		p = p[len(p)-b.limit:]
	}
	b.buf.Write(p)
	if excess := b.buf.Len() - b.limit; excess > 0 {
		b.buf.Next(excess)
	}
	// 丢弃截断后开头的 UTF-8 续字节，避免产生非法 UTF-8 文本。
	for b.buf.Len() > 0 {
		if data := b.buf.Bytes(); utf8.RuneStart(data[0]) {
			break
		}
		b.buf.Next(1)
	}
	return orig, nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func cloneAuth(a *protocol.AuthChallenge) *protocol.AuthChallenge {
	if a == nil {
		return nil
	}
	out := *a
	if len(a.Methods) > 0 {
		out.Methods = make([]protocol.AuthMethod, len(a.Methods))
		for i, m := range a.Methods {
			m.Args = slices.Clone(m.Args)
			m.Env = maps.Clone(m.Env)
			out.Methods[i] = m
		}
	}
	return &out
}
