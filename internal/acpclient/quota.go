package acpclient

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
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
	quotaCacheTTL        = 60 * time.Second
	quotaCommandTimeout  = 10 * time.Second
	quotaStdoutLimit     = 256 * 1024
	quotaErrorMaxRunes   = 200
	subscriptionMaxRunes = 80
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

// supportsQuota 报告当前外部 Agent 配置是否支持订阅额度查询。
// agy usage 子命令当前不接受 --app-data-dir 等目录隔离参数，显式配置了独立数据目录时不启用，
// 避免错报默认账号的额度。
func supportsQuota(cfg config.AgentConfig) bool {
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

// GetQuota 查询当前外部 Agent 的订阅剩余额度；带短期缓存与同代并发合并。
func (c *Client) GetQuota(
	ctx context.Context, refresh bool,
) (protocol.GetAgentQuotaResponse, error) {
	cfg := c.Config()
	if !supportsQuota(cfg) {
		return protocol.GetAgentQuotaResponse{}, protocol.ErrUnsupported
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
		c.quotaWG.Add(1)
		go c.runQuotaFetch(cfg, call)
	}
	c.quota.mu.Unlock()

	select {
	case <-call.done:
		return cloneQuotaResponse(call.resp), call.err
	case <-ctx.Done():
		return protocol.GetAgentQuotaResponse{}, ctx.Err()
	}
}

func (c *Client) runQuotaFetch(cfg config.AgentConfig, call *quotaCall) {
	defer c.quotaWG.Done()
	fetchCtx, cancel := context.WithTimeout(c.lifeCtx, quotaCommandTimeout)
	defer cancel()
	resp, err := c.fetchQuota(fetchCtx, cfg)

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
	groups := make([]protocol.QuotaGroup, 0, len(out.Command.Data.Groups))
	for _, g := range out.Command.Data.Groups {
		if len(g.Buckets) == 0 {
			continue
		}
		buckets := make([]protocol.QuotaBucket, 0, len(g.Buckets))
		for _, b := range g.Buckets {
			buckets = append(buckets, protocol.QuotaBucket{
				ID:                b.ID,
				Label:             quotaWindowLabel(b.Window, b.Name, b.ID),
				Window:            b.Window,
				RemainingFraction: min(max(b.RemainingFraction, 0), 1),
				ResetAt:           parseQuotaResetTime(b.ResetTime),
			})
		}
		slices.SortStableFunc(buckets, func(a, b protocol.QuotaBucket) int {
			return cmp.Compare(quotaWindowOrder(a.Window), quotaWindowOrder(b.Window))
		})
		groups = append(groups, protocol.QuotaGroup{
			Name:    strings.TrimSpace(g.Name),
			Buckets: buckets,
		})
	}
	return protocol.GetAgentQuotaResponse{
		Groups:    groups,
		FetchedAt: now,
	}, nil
}

func quotaWindowLabel(window, name, id string) string {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "5h":
		return "5 小时"
	case "weekly":
		return "每周"
	}
	return cmp.Or(strings.TrimSpace(name), strings.TrimSpace(window), strings.TrimSpace(id))
}

func quotaWindowOrder(window string) int {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "5h":
		return 0
	case "weekly":
		return 1
	default:
		return 2
	}
}

func parseQuotaResetTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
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
	line := firstLine(raw)
	if utf8.RuneCountInString(line) <= quotaErrorMaxRunes {
		return line
	}
	runes := []rune(line)
	return string(runes[:quotaErrorMaxRunes]) + "…"
}

// applySessionMeta 在会话建立或加载成功后解除鉴权阻塞并记录响应中的订阅名称；
// 若期间连接已关闭、切换或发生鉴权代次变更，则忽略过期响应，避免回写旧订阅名称。
func (c *Client) applySessionMeta(
	conn *acp.ClientSideConnection, gen uint64, meta acp.Meta,
) {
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
	if sub != "" && fresh && c.subscription != sub {
		c.subscription = sub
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
	line := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, firstLine(raw))
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= subscriptionMaxRunes {
		return line
	}
	return string([]rune(line)[:subscriptionMaxRunes]) + "…"
}

func cloneQuotaResponse(resp protocol.GetAgentQuotaResponse) protocol.GetAgentQuotaResponse {
	if len(resp.Groups) == 0 {
		return resp
	}
	groups := make([]protocol.QuotaGroup, len(resp.Groups))
	for i, g := range resp.Groups {
		g.Buckets = slices.Clone(g.Buckets)
		groups[i] = g
	}
	resp.Groups = groups
	return resp
}
