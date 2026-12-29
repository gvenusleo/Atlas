package acpclient

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/shellenv"
)

const (
	quotaCacheTTL         = 60 * time.Second
	quotaCommandTimeout   = 10 * time.Second
	quotaStdoutLimit      = 256 * 1024
	quotaErrorMaxRunes    = 200
	subscriptionMaxRunes  = 80
	quotaLabelMaxRunes    = 80
	quotaUnitMaxRunes     = 24
	maxQuotaPools         = 32
	maxQuotaMetersPerPool = 32
	maxQuotaNumber        = 1e15
)

// QuotaFunc 按给定外部 Agent 配置拉取订阅剩余额度，测试可替换。
type QuotaFunc func(
	ctx context.Context, cfg config.AgentConfig,
) (protocol.GetAgentQuotaResponse, error)

type quotaState struct {
	mu        sync.Mutex
	closed    bool
	gen       uint64
	cachedGen uint64
	cached    protocol.GetAgentQuotaResponse
	hasData   bool
	inFlight  *quotaCall
}

type quotaCall struct {
	startGen uint64
	done     chan struct{}
	resp     protocol.GetAgentQuotaResponse
	err      error
}

// supportsAntigravityQuota 报告当前外部 Agent 配置是否支持经 Antigravity CLI 查询订阅额度。
// agy usage 子命令当前不接受 --app-data-dir 等目录隔离参数，显式配置了独立数据目录时不启用，
// 避免错报默认账号的额度。
func supportsAntigravityQuota(cfg config.AgentConfig) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(cfg.Command)))
	base = strings.TrimSuffix(base, ".exe")
	if base != "agy" && base != "antigravity" {
		return false
	}
	return !hasIsolatedDataDirArg(cfg.Args)
}

func hasIsolatedDataDirArg(args []string) bool {
	for _, raw := range args {
		if raw == "--" {
			return false
		}
		if !strings.HasPrefix(raw, "-") {
			continue
		}
		name := strings.TrimLeft(raw, "-")
		if flag, _, ok := strings.Cut(name, "="); ok {
			name = flag
		}
		switch strings.ToLower(name) {
		case "app-data-dir", "app_data_dir", "cli_dir_name", "gemini-dir", "gemini_dir":
			return true
		}
	}
	return false
}

// invalidateQuota 推进失效代次，确保此后读取或并发完成的历史拉取不再命中旧缓存。
func (c *Client) invalidateQuota() {
	c.quota.mu.Lock()
	c.quota.gen++
	c.quota.mu.Unlock()
}

// resetQuota 在配置变更后清空已缓存额度并推进失效代次。
func (c *Client) resetQuota() {
	c.quota.mu.Lock()
	c.quota.gen++
	c.quota.hasData = false
	c.quota.cached = protocol.GetAgentQuotaResponse{}
	c.quota.inFlight = nil
	c.quota.mu.Unlock()
}

// closeQuota 标记客户端已关闭，阻止后续启动新的额度拉取。
func (c *Client) closeQuota() {
	c.quota.mu.Lock()
	c.quota.closed = true
	c.quota.gen++
	c.quota.mu.Unlock()
}

// GetQuota 查询当前外部 Agent 的订阅剩余额度；优先走 ACP 标准的 quota/status 协议，
// 未声明该能力时对 Antigravity 回退 CLI 查询，并统一做短期缓存与同代并发合并。
func (c *Client) GetQuota(
	ctx context.Context, refresh bool,
) (protocol.GetAgentQuotaResponse, error) {
	c.mu.Lock()
	cfg := cloneConfig(c.cfg)
	conn := c.conn
	hasACPQuota := c.acpQuota
	c.mu.Unlock()

	agyFallback := supportsAntigravityQuota(cfg)
	if !hasACPQuota && !agyFallback {
		return protocol.GetAgentQuotaResponse{}, protocol.ErrUnsupported
	}
	useACP := hasACPQuota && conn != nil
	if !useACP && !agyFallback {
		return protocol.GetAgentQuotaResponse{}, errors.New("外部 Agent 未连接")
	}

	c.quota.mu.Lock()
	if c.quota.closed {
		c.quota.mu.Unlock()
		return protocol.GetAgentQuotaResponse{}, protocol.ErrClosed
	}
	if !refresh && c.quota.hasData && c.quota.cachedGen == c.quota.gen &&
		time.Since(c.quota.cached.FetchedAt) < quotaCacheTTL {
		resp := cloneQuotaResponse(c.quota.cached)
		c.quota.mu.Unlock()
		return resp, nil
	}
	var call *quotaCall
	if !refresh && c.quota.inFlight != nil && c.quota.inFlight.startGen == c.quota.gen {
		call = c.quota.inFlight
	} else {
		if refresh {
			c.quota.gen++
		}
		call = &quotaCall{startGen: c.quota.gen, done: make(chan struct{})}
		c.quota.inFlight = call
		c.quotaWG.Go(func() { c.runQuotaFetch(cfg, conn, useACP, call) })
	}
	c.quota.mu.Unlock()

	select {
	case <-call.done:
		return cloneQuotaResponse(call.resp), call.err
	case <-ctx.Done():
		return protocol.GetAgentQuotaResponse{}, ctx.Err()
	}
}

func (c *Client) runQuotaFetch(
	cfg config.AgentConfig, conn *acpConn, useACP bool, call *quotaCall,
) {
	fetchCtx, cancel := context.WithTimeout(c.lifeCtx, quotaCommandTimeout)
	defer cancel()
	var (
		resp protocol.GetAgentQuotaResponse
		err  error
	)
	if useACP {
		resp, err = c.fetchACPQuota(fetchCtx, conn)
	} else {
		resp, err = c.fetchQuota(fetchCtx, cfg)
	}

	c.quota.mu.Lock()
	if c.quota.closed && err != nil {
		err = protocol.ErrClosed
	}
	if err == nil && !c.quota.closed && (!c.quota.hasData || call.startGen >= c.quota.cachedGen) {
		c.quota.cached = cloneQuotaResponse(resp)
		c.quota.hasData = true
		c.quota.cachedGen = call.startGen
	}
	if c.quota.inFlight == call {
		c.quota.inFlight = nil
	}
	call.resp, call.err = resp, err
	close(call.done)
	c.quota.mu.Unlock()
}

func (c *Client) fetchACPQuota(
	ctx context.Context, conn *acpConn,
) (protocol.GetAgentQuotaResponse, error) {
	status, err := conn.QuotaStatus(ctx)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return protocol.GetAgentQuotaResponse{}, errors.New("获取订阅用量超时")
		case errors.Is(ctx.Err(), context.Canceled):
			return protocol.GetAgentQuotaResponse{}, context.Canceled
		}
		err = c.handleRPCError(conn, err)
		if reqErr, ok := errors.AsType[*acp.RequestError](err); ok {
			if msg := clipQuotaError(reqErr.Message); msg != "" {
				return protocol.GetAgentQuotaResponse{}, errors.New(msg)
			}
		}
		return protocol.GetAgentQuotaResponse{}, fmt.Errorf("获取订阅用量失败：%w", err)
	}
	return translateACPQuota(status, time.Now()), nil
}

// handleQuotaStatusUpdate 接收远端推送的 quota/status_update，直接写入最新缓存并推进代次，
// 防止早先发出的在途 quota/status 请求晚到后回写旧快照。
func (c *Client) handleQuotaStatusUpdate(conn *acpConn, status acpQuotaStatus) {
	c.mu.Lock()
	active := !c.closed && (c.conn == conn || c.connectingConn == conn) && c.acpQuota
	c.mu.Unlock()
	if !active {
		return
	}
	resp := translateACPQuota(status, time.Now())
	c.quota.mu.Lock()
	if !c.quota.closed {
		c.quota.gen++
		c.quota.cached = resp
		c.quota.hasData = true
		c.quota.cachedGen = c.quota.gen
	}
	c.quota.mu.Unlock()
}

func translateACPQuota(status acpQuotaStatus, now time.Time) protocol.GetAgentQuotaResponse {
	poolCount := min(len(status.Pools), maxQuotaPools)
	pools := make([]protocol.QuotaPool, 0, poolCount)
	for _, p := range status.Pools[:poolCount] {
		meterCount := min(len(p.Meters), maxQuotaMetersPerPool)
		meters := make([]protocol.QuotaMeter, 0, meterCount)
		for _, m := range p.Meters[:meterCount] {
			pm, ok := translateACPMeter(m)
			if !ok {
				continue
			}
			meters = append(meters, pm)
		}
		state := normalizeQuotaPoolState(p.State)
		if len(meters) == 0 && state == "" {
			continue
		}
		slices.SortStableFunc(meters, func(a, b protocol.QuotaMeter) int {
			return cmp.Compare(quotaWindowOrder(a.Window), quotaWindowOrder(b.Window))
		})
		pools = append(pools, protocol.QuotaPool{
			ID:     sanitizeQuotaText(p.PoolID, quotaLabelMaxRunes),
			Label:  sanitizeQuotaText(p.Label, quotaLabelMaxRunes),
			State:  state,
			Meters: meters,
		})
	}
	return protocol.GetAgentQuotaResponse{
		Pools:     pools,
		FetchedAt: now,
	}
}

func translateACPMeter(m acpQuotaMeter) (protocol.QuotaMeter, bool) {
	usedPct := sanitizeQuotaPercent(m.UsedPercent)
	used := sanitizeQuotaNonNegative(m.Used)
	limit := sanitizeQuotaPositive(m.Limit)
	remaining := sanitizeQuotaNumber(m.Remaining)
	// 仅有 limit 而没有任何观测值时无法展示比例或数值，过滤掉以免渲染空洞行。
	if usedPct == nil && remaining == nil && used == nil {
		return protocol.QuotaMeter{}, false
	}
	return protocol.QuotaMeter{
		ID:          sanitizeQuotaText(m.MeterID, quotaLabelMaxRunes),
		Label:       sanitizeQuotaText(m.Label, quotaLabelMaxRunes),
		UsedPercent: usedPct,
		Used:        used,
		Limit:       limit,
		Remaining:   remaining,
		Unit:        sanitizeQuotaText(m.Unit, quotaUnitMaxRunes),
		Window:      normalizeQuotaWindow(sanitizeQuotaText(m.Window, quotaUnitMaxRunes)),
		ResetsAt:    parseQuotaResetTime(m.ResetsAt),
		Status:      normalizeQuotaMeterStatus(m.Status),
	}, true
}

func sanitizeQuotaPercent(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	return new(min(max(*v, 0), 100))
}

func sanitizeQuotaNumber(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || math.Abs(*v) > maxQuotaNumber {
		return nil
	}
	return new(*v)
}

func sanitizeQuotaNonNegative(v *float64) *float64 {
	n := sanitizeQuotaNumber(v)
	if n == nil || *n < 0 {
		return nil
	}
	return n
}

func sanitizeQuotaPositive(v *float64) *float64 {
	n := sanitizeQuotaNumber(v)
	if n == nil || *n <= 0 {
		return nil
	}
	return n
}

func normalizeQuotaPoolState(raw string) protocol.QuotaPoolState {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(protocol.QuotaPoolAvailable):
		return protocol.QuotaPoolAvailable
	case string(protocol.QuotaPoolExhausted):
		return protocol.QuotaPoolExhausted
	case string(protocol.QuotaPoolUnavailable):
		return protocol.QuotaPoolUnavailable
	default:
		return ""
	}
}

func normalizeQuotaMeterStatus(raw string) protocol.QuotaMeterStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(protocol.QuotaMeterOK):
		return protocol.QuotaMeterOK
	case string(protocol.QuotaMeterWarning):
		return protocol.QuotaMeterWarning
	case string(protocol.QuotaMeterExceeded):
		return protocol.QuotaMeterExceeded
	default:
		return ""
	}
}

func normalizeQuotaWindow(window string) string {
	w := strings.TrimSpace(window)
	switch strings.ToLower(w) {
	case "5h", "pt5h":
		return "PT5H"
	case "daily", "p1d", "pt24h":
		return "P1D"
	case "weekly", "p7d", "p1w":
		return "P7D"
	case "monthly", "p1m":
		return "P1M"
	default:
		return w
	}
}

func fetchAntigravityQuota(
	ctx context.Context, cfg config.AgentConfig,
) (protocol.GetAgentQuotaResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.GetAgentQuotaResponse{}, err
	}
	env := shellenv.Merge(cfg.Env)
	bin, err := shellenv.LookPath(cfg.Command, env)
	if err != nil {
		return protocol.GetAgentQuotaResponse{}, fmt.Errorf("未找到命令 %q：%w", cfg.Command, err)
	}
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
	configureProcess(cmd)
	cmd.Cancel = func() error {
		killProcessTree(cmd)
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	}
	cmd.Env = env
	stdout := &cappedBuffer{limit: quotaStdoutLimit}
	stderr := &cappedBuffer{limit: stderrLimit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	runErr := cmd.Run()
	if runErr != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return protocol.GetAgentQuotaResponse{}, errors.New("获取订阅用量超时")
		case errors.Is(ctx.Err(), context.Canceled):
			return protocol.GetAgentQuotaResponse{}, context.Canceled
		}
		if msg := extractQuotaError(stdout.Bytes(), stderr.String()); msg != "" {
			return protocol.GetAgentQuotaResponse{}, errors.New(msg)
		}
		return protocol.GetAgentQuotaResponse{}, fmt.Errorf("获取订阅用量失败：%w", runErr)
	}
	if stdout.overflow {
		return protocol.GetAgentQuotaResponse{}, errors.New("订阅用量输出过大")
	}
	return parseAntigravityQuota(stdout.Bytes(), time.Now())
}

type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	orig := len(p)
	remain := b.limit - b.buf.Len()
	if remain <= 0 {
		b.overflow = true
		return orig, nil
	}
	if len(p) > remain {
		b.overflow = true
		p = p[:remain]
	}
	b.buf.Write(p)
	return orig, nil
}

func (b *cappedBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *cappedBuffer) String() string { return b.buf.String() }

type agyUsageOutput struct {
	Status   string `json:"status"`
	Error    string `json:"error"`
	Response string `json:"response"`
	Command  struct {
		Name string `json:"name"`
		Data struct {
			Groups []agyQuotaGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

type agyQuotaGroup struct {
	Name    string           `json:"name"`
	Buckets []agyQuotaBucket `json:"buckets"`
}

type agyQuotaBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

func parseAntigravityQuota(data []byte, now time.Time) (protocol.GetAgentQuotaResponse, error) {
	var out agyUsageOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return protocol.GetAgentQuotaResponse{}, fmt.Errorf("解析订阅用量输出失败：%w", err)
	}
	if msg := clipQuotaError(out.Error); msg != "" {
		return protocol.GetAgentQuotaResponse{}, errors.New(msg)
	}
	if out.Status != "" && !strings.EqualFold(out.Status, "SUCCESS") {
		msg := cmp.Or(clipQuotaError(out.Response), clipQuotaError(out.Status))
		return protocol.GetAgentQuotaResponse{}, errors.New(msg)
	}
	poolCount := min(len(out.Command.Data.Groups), maxQuotaPools)
	pools := make([]protocol.QuotaPool, 0, poolCount)
	for _, g := range out.Command.Data.Groups[:poolCount] {
		if len(g.Buckets) == 0 {
			continue
		}
		meterCount := min(len(g.Buckets), maxQuotaMetersPerPool)
		meters := make([]protocol.QuotaMeter, 0, meterCount)
		for _, b := range g.Buckets[:meterCount] {
			rem := min(max(b.RemainingFraction, 0), 1)
			usedPct := (1 - rem) * 100
			meters = append(meters, protocol.QuotaMeter{
				ID:          sanitizeQuotaText(b.ID, quotaLabelMaxRunes),
				Label:       sanitizeQuotaText(b.Name, quotaLabelMaxRunes),
				UsedPercent: new(usedPct),
				Window:      normalizeQuotaWindow(sanitizeQuotaText(b.Window, quotaUnitMaxRunes)),
				ResetsAt:    parseQuotaResetTime(b.ResetTime),
			})
		}
		slices.SortStableFunc(meters, func(a, b protocol.QuotaMeter) int {
			return cmp.Compare(quotaWindowOrder(a.Window), quotaWindowOrder(b.Window))
		})
		name := sanitizeQuotaText(g.Name, quotaLabelMaxRunes)
		pools = append(pools, protocol.QuotaPool{
			ID:     name,
			Label:  name,
			Meters: meters,
		})
	}
	return protocol.GetAgentQuotaResponse{
		Pools:     pools,
		FetchedAt: now,
	}, nil
}

func quotaWindowOrder(window string) int {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "5h", "pt5h":
		return 0
	case "daily", "p1d", "pt24h":
		return 1
	case "weekly", "p7d", "p1w":
		return 2
	case "monthly", "p1m":
		return 3
	default:
		return 4
	}
}

func parseQuotaResetTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1970 {
		return time.Time{}
	}
	return t
}

func extractQuotaError(stdout []byte, stderr string) string {
	if len(bytes.TrimSpace(stdout)) > 0 {
		var out agyUsageOutput
		if json.Unmarshal(stdout, &out) == nil {
			if msg := cmp.Or(clipQuotaError(out.Error), clipQuotaError(out.Response)); msg != "" {
				return msg
			}
		}
	}
	return clipQuotaError(stderr)
}

func clipQuotaError(raw string) string {
	return sanitizeQuotaText(raw, quotaErrorMaxRunes)
}

// applySessionMeta 在会话建立或加载成功后解除鉴权阻塞并记录响应中的订阅名称；
// 若期间连接已关闭、切换或发生鉴权代次变更，则忽略过期响应，避免回写旧订阅名称。
func (c *Client) applySessionMeta(conn *acpConn, gen uint64, meta acp.Meta) {
	sub := extractAntigravitySubscription(meta)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	fresh := c.conn == conn && c.subscriptionGen == gen
	authChanged := c.clearAuthRequiredLocked()
	subChanged := false
	if authChanged && c.clearSubscriptionLocked() {
		subChanged = true
	}
	if sub != "" && fresh && (c.subscription != sub || !c.subFromMeta) {
		c.subscription = sub
		c.subFromMeta = true
		subChanged = true
	}
	c.mu.Unlock()
	if authChanged {
		c.invalidateQuota()
	}
	if authChanged || subChanged {
		c.broadcastAgentState()
	}
}

func (c *Client) handleAuthStatusUpdate(
	conn *acpConn, params acp.UnstableAuthStatusUpdateNotification,
) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if c.connectingConn == conn && c.conn != conn {
		resetQuota := c.recordConnectingAuthLocked(params)
		c.mu.Unlock()
		if resetQuota {
			c.resetQuota()
		}
		return
	}
	if c.conn != conn {
		c.mu.Unlock()
		return
	}
	var (
		resetQuota      bool
		invalidateQuota bool
		changed         bool
	)
	switch params.State {
	case acp.UnstableAuthStateUnauthenticated:
		c.clearSubscriptionLocked()
		c.status = protocol.AgentAuthRequired
		c.auth = &protocol.AuthChallenge{
			Message: "需要登录后才能使用该 Agent",
			Methods: translateAuthMethods(c.authMethods, c.cfg),
		}
		resetQuota = true
		changed = true
	case acp.UnstableAuthStateAuthenticated:
		wasAuthReq := c.status == protocol.AgentAuthRequired || c.auth != nil
		c.auth = nil
		if c.status == protocol.AgentAuthRequired {
			c.status = protocol.AgentReady
			changed = true
		}
		label := extractActiveAccountLabel(params.Accounts)
		switch {
		case label != "":
			if c.subscription != label || c.subFromMeta {
				c.clearSubscriptionLocked()
				c.subscription = label
				changed = true
				invalidateQuota = true
			}
		case wasAuthReq:
			if c.clearSubscriptionLocked() {
				changed = true
			}
			invalidateQuota = true
		}
		if wasAuthReq {
			changed = true
			invalidateQuota = true
		}
	default:
		if !c.subFromMeta {
			if label := extractActiveAccountLabel(params.Accounts); label != "" &&
				label != c.subscription {
				c.clearSubscriptionLocked()
				c.subscription = label
				changed = true
			}
		}
	}
	c.mu.Unlock()
	if resetQuota {
		c.resetQuota()
	} else if invalidateQuota {
		c.invalidateQuota()
	}
	if changed {
		c.broadcastAgentState()
	}
}

func (c *Client) recordConnectingAuthLocked(
	params acp.UnstableAuthStatusUpdateNotification,
) (resetQuota bool) {
	if c.connectingAuth == nil {
		c.connectingAuth = &connectingAuthState{}
	}
	switch params.State {
	case acp.UnstableAuthStateUnauthenticated:
		c.connectingAuth.state = acp.UnstableAuthStateUnauthenticated
		c.connectingAuth.subscription = ""
		return true
	case acp.UnstableAuthStateAuthenticated:
		c.connectingAuth.state = acp.UnstableAuthStateAuthenticated
		if label := extractActiveAccountLabel(params.Accounts); label != "" {
			c.connectingAuth.subscription = label
		}
	default:
		if label := extractActiveAccountLabel(params.Accounts); label != "" {
			c.connectingAuth.subscription = label
		}
	}
	return false
}

// extractActiveAccountLabel 从 ACP auth/status 的账号列表中选取当前活跃账号的展示名称。
// 优先取显式标记 active=true 的条目，其次在未声明 active 时取首个非空条目，不选 active=false。
func extractActiveAccountLabel(accounts []acp.UnstableAuthAccount) string {
	fallback := ""
	for _, acc := range accounts {
		label := sanitizeSubscription(acc.Label)
		if label == "" {
			continue
		}
		if acc.Active != nil {
			if *acc.Active {
				return label
			}
			continue
		}
		if fallback == "" {
			fallback = label
		}
	}
	return fallback
}

func extractAntigravitySubscription(meta acp.Meta) string {
	raw, ok := meta["antigravity"]
	if !ok || len(raw) == 0 {
		return ""
	}
	var agy struct {
		Tier struct {
			Name string `json:"name"`
		} `json:"tier"`
	}
	if err := json.Unmarshal(raw, &agy); err != nil {
		return ""
	}
	return sanitizeSubscription(agy.Tier.Name)
}

func sanitizeSubscription(raw string) string {
	return sanitizeQuotaText(raw, subscriptionMaxRunes)
}

func sanitizeQuotaText(raw string, maxRunes int) string {
	line := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, firstLine(raw))
	line = strings.TrimSpace(line)
	if maxRunes <= 0 || utf8.RuneCountInString(line) <= maxRunes {
		return line
	}
	return string([]rune(line)[:maxRunes]) + "…"
}

func cloneQuotaResponse(resp protocol.GetAgentQuotaResponse) protocol.GetAgentQuotaResponse {
	if len(resp.Pools) == 0 {
		return resp
	}
	pools := make([]protocol.QuotaPool, len(resp.Pools))
	for i, p := range resp.Pools {
		if len(p.Meters) > 0 {
			meters := make([]protocol.QuotaMeter, len(p.Meters))
			for j, m := range p.Meters {
				m.UsedPercent = cloneFloat64Ptr(m.UsedPercent)
				m.Used = cloneFloat64Ptr(m.Used)
				m.Limit = cloneFloat64Ptr(m.Limit)
				m.Remaining = cloneFloat64Ptr(m.Remaining)
				meters[j] = m
			}
			p.Meters = meters
		}
		pools[i] = p
	}
	resp.Pools = pools
	return resp
}

func cloneFloat64Ptr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	return new(*v)
}
