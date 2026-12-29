package acpclient_test

import (
	"context"
	stdjson "encoding/json"
	"errors"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/acpclient"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// 验证额度查询的并发合并、在途强刷防覆盖以及 Close 等待在途抓取退出。
func TestClientQuotaConcurrencyAndClose(t *testing.T) {
	// 1. 同代并发 GetQuota(false) 合并为单次抓取并命中缓存。
	mergeStarted := make(chan struct{})
	mergeRelease := make(chan struct{})
	var mergeCalls atomic.Int32
	agyCfg := config.AgentConfig{ID: "antigravity", Name: "Antigravity", Command: "agy"}
	merged := acpclient.New(agyCfg, acpclient.Options{
		FetchQuota: func(
			_ context.Context, _ config.AgentConfig,
		) (protocol.GetAgentQuotaResponse, error) {
			if mergeCalls.Add(1) == 1 {
				close(mergeStarted)
				<-mergeRelease
			}
			return protocol.GetAgentQuotaResponse{
				Pools:     []protocol.QuotaPool{{ID: "shared", Label: "shared"}},
				FetchedAt: time.Now(),
			}, nil
		},
	})
	t.Cleanup(func() { _ = merged.Close(context.Background()) })

	var mergeWG sync.WaitGroup
	mergeWG.Go(func() {
		if _, err := merged.GetQuota(t.Context(), false); err != nil {
			t.Errorf("首次 GetQuota 失败：%v", err)
		}
	})
	<-mergeStarted
	for range 3 {
		mergeWG.Go(func() {
			resp, err := merged.GetQuota(t.Context(), false)
			if err != nil || len(resp.Pools) != 1 || resp.Pools[0].Label != "shared" {
				t.Errorf("并发合并 GetQuota 异常：resp=%+v err=%v", resp, err)
			}
		})
	}
	close(mergeRelease)
	mergeWG.Wait()
	if got := mergeCalls.Load(); got != 1 {
		t.Fatalf("同代并发抓取次数 = %d，期望 1", got)
	}

	// 2. refresh=true 绕过旧在途抓取并推进代次，晚到的旧结果不得覆盖新缓存。
	started1 := make(chan struct{})
	release1 := make(chan struct{})
	var calls atomic.Int32
	cli := acpclient.New(agyCfg, acpclient.Options{
		FetchQuota: func(
			_ context.Context, _ config.AgentConfig,
		) (protocol.GetAgentQuotaResponse, error) {
			if calls.Add(1) == 1 {
				close(started1)
				<-release1
				return protocol.GetAgentQuotaResponse{
					Pools:     []protocol.QuotaPool{{ID: "old", Label: "old"}},
					FetchedAt: time.Now(),
				}, nil
			}
			return protocol.GetAgentQuotaResponse{
				Pools:     []protocol.QuotaPool{{ID: "fresh", Label: "fresh"}},
				FetchedAt: time.Now(),
			}, nil
		},
	})
	t.Cleanup(func() { _ = cli.Close(context.Background()) })

	errCh := make(chan error, 1)
	go func() {
		_, err := cli.GetQuota(t.Context(), false)
		errCh <- err
	}()
	<-started1
	resp, err := cli.GetQuota(t.Context(), true)
	if err != nil || len(resp.Pools) != 1 || resp.Pools[0].Label != "fresh" {
		t.Fatalf("refresh=true 应绕过旧在途抓取，实际 resp=%+v err=%v", resp, err)
	}
	close(release1)
	if err := <-errCh; err != nil {
		t.Fatalf("首次抓取失败：%v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("抓取次数 = %d，期望 2（首次 + 强刷）", got)
	}
	cached, err := cli.GetQuota(t.Context(), false)
	if err != nil || len(cached.Pools) != 1 || cached.Pools[0].Label != "fresh" {
		t.Fatalf("晚到旧抓取覆盖了新缓存：resp=%+v err=%v", cached, err)
	}

	// 3. Close 取消并等待在途额度抓取完全退出，之后调用返回 ErrClosed。
	fetchStarted := make(chan struct{})
	fetchExited := make(chan struct{})
	closing := acpclient.New(agyCfg, acpclient.Options{
		FetchQuota: func(
			ctx context.Context, _ config.AgentConfig,
		) (protocol.GetAgentQuotaResponse, error) {
			close(fetchStarted)
			<-ctx.Done()
			close(fetchExited)
			return protocol.GetAgentQuotaResponse{}, ctx.Err()
		},
	})
	go func() { _, _ = closing.GetQuota(context.Background(), false) }()
	<-fetchStarted
	if err := closing.Close(t.Context()); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	select {
	case <-fetchExited:
	default:
		t.Fatal("Close 返回时在途额度抓取尚未退出")
	}
	if _, err := closing.GetQuota(t.Context(), false); !errors.Is(err, protocol.ErrClosed) {
		t.Fatalf("关闭后 GetQuota 错误 = %v，期望 ErrClosed", err)
	}
}

// 验证订阅名称在并发 Authenticate、鉴权状态切换、异常断连与关闭下的代次隔离与清理。
func TestClientSubscriptionConcurrencyAndLifecycle(t *testing.T) {
	mustTierMeta := func(name string) acp.Meta {
		t.Helper()
		meta, err := acp.NewMeta(map[string]any{
			"antigravity": map[string]any{
				"tier": map[string]any{"name": name},
			},
		})
		if err != nil {
			t.Fatalf("构造 _meta 失败：%v", err)
		}
		return meta
	}

	cwd := t.TempDir()
	fa := &fakeAgent{}
	dial, killLatest := pipeDial(fa)
	var mu sync.Mutex
	var states []protocol.AgentStateUpdate
	unauthed := make(chan struct{}, 2)
	disconnected := make(chan struct{}, 2)
	agyCfg := config.AgentConfig{ID: "antigravity", Name: "Antigravity", Command: "agy"}
	cli := acpclient.New(agyCfg, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			u, ok := n.Update.(protocol.AgentStateUpdate)
			if !ok {
				return
			}
			mu.Lock()
			states = append(states, u)
			mu.Unlock()
			if u.Status == protocol.AgentAuthRequired {
				select {
				case unauthed <- struct{}{}:
				default:
				}
			}
			if u.Status == protocol.AgentDisconnected {
				select {
				case disconnected <- struct{}{}:
				default:
				}
			}
		},
	})
	t.Cleanup(func() { _ = cli.Close(context.Background()) })

	// 1. 正常建会话提取订阅名称并规范化控制字符与多行内容。
	fa.mu.Lock()
	fa.newSessionHook = func(context.Context) acp.Meta {
		return mustTierMeta("Google AI\x00 Ultra\nignored line")
	}
	fa.mu.Unlock()
	if _, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd}); err != nil {
		t.Fatalf("首次 NewSession 失败：%v", err)
	}
	if got := cli.Info(false).Subscription; got != "Google AI Ultra" {
		t.Fatalf("首次订阅名称 = %q，期望 %q", got, "Google AI Ultra")
	}

	// 2. 在途 NewSession 与 Authenticate 并发竞争时，旧会话响应不得回写已被清空的订阅名称。
	started := make(chan struct{})
	release := make(chan struct{})
	fa.mu.Lock()
	fa.newSessionHook = func(context.Context) acp.Meta {
		close(started)
		<-release
		return mustTierMeta("Google AI Ultra")
	}
	fa.mu.Unlock()
	staleDone := make(chan error, 1)
	go func() {
		_, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
		staleDone <- err
	}()
	<-started
	if err := cli.Authenticate(t.Context(), "token"); err != nil {
		t.Fatalf("Authenticate 失败：%v", err)
	}
	if got := cli.Info(false).Subscription; got != "" {
		t.Fatalf("Authenticate 后订阅名称未清空：%q", got)
	}
	close(release)
	if err := <-staleDone; err != nil {
		t.Fatalf("在途 NewSession 返回错误：%v", err)
	}
	if got := cli.Info(false).Subscription; got != "" {
		t.Fatalf("过期在途响应回写了旧订阅名称：%q", got)
	}

	// 3. 远端推送未鉴权通知清空订阅名称，随后会话恢复鉴权时保留新响应里的订阅名称。
	fa.mu.Lock()
	fa.newSessionHook = func(context.Context) acp.Meta {
		return mustTierMeta("Google AI Pro")
	}
	fa.mu.Unlock()
	if _, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd}); err != nil {
		t.Fatalf("切号后 NewSession 失败：%v", err)
	}
	if got := cli.Info(false).Subscription; got != "Google AI Pro" {
		t.Fatalf("切号后订阅名称 = %q，期望 %q", got, "Google AI Pro")
	}
	fa.mu.Lock()
	conn := fa.conn
	fa.mu.Unlock()
	if err := conn.UnstableAuthStatusUpdate(
		t.Context(),
		acp.UnstableAuthStatusUpdateNotification{
			State: acp.UnstableAuthStateUnauthenticated,
		},
	); err != nil {
		t.Fatalf("发送未鉴权通知失败：%v", err)
	}
	select {
	case <-unauthed:
	case <-time.After(2 * time.Second):
		t.Fatal("等待未鉴权状态更新超时")
	}
	if got := cli.Info(false).Subscription; got != "" {
		t.Fatalf("未鉴权通知后订阅名称未清空：%q", got)
	}
	if _, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd}); err != nil {
		t.Fatalf("鉴权恢复后 NewSession 失败：%v", err)
	}
	if got := cli.Info(false).Subscription; got != "Google AI Pro" {
		t.Fatalf("鉴权恢复后新订阅名称丢失：%q", got)
	}

	// 4. 异常断连清空订阅名称。
	killLatest()
	select {
	case <-disconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("等待异常断连状态更新超时")
	}
	info := cli.Info(false)
	if info.Status != protocol.AgentDisconnected || info.Subscription != "" {
		t.Fatalf("异常断连后状态异常：status=%q subscription=%q", info.Status, info.Subscription)
	}

	mu.Lock()
	sawUltra := false
	for _, u := range states {
		if u.Subscription == "Google AI Ultra" {
			sawUltra = true
			break
		}
	}
	mu.Unlock()
	if !sawUltra {
		t.Fatal("未收到携带订阅名称的 AgentStateUpdate 通知")
	}
}

// 验证 ACP 标准 quota/status、quota/status_update、动态能力同步与 auth/status 活跃账号订阅名。
func TestClientACPQuotaAndActiveAccountSubscription(t *testing.T) {
	var (
		mu         sync.Mutex
		quotaCalls atomic.Int32
		quotaResp  = map[string]any{
			"pools": []map[string]any{
				{
					"poolId": "codex",
					"state":  "available",
					"meters": []map[string]any{
						{
							"meterId":     "secondary",
							"label":       "Weekly limit",
							"usedPercent": 18,
							"window":      "P7D",
							"resetsAt":    "2027-01-05T07:58:07.000Z",
						},
						{
							"meterId":     "primary",
							"label":       "5h limit",
							"usedPercent": 12,
							"window":      "PT5H",
							"resetsAt":    "2026-12-29T17:59:01.000Z",
						},
					},
				},
				{
					"poolId": "credits",
					"label":  "Credits",
					"state":  "exhausted",
					"meters": []map[string]any{
						{
							"meterId":   "balance",
							"remaining": 0,
							"unit":      "credits",
							"status":    "exceeded",
						},
					},
				},
			},
		}
		quotaErr   *acp.RequestError
		peerConn   *acp.Connection
		closePipes func()
	)

	stateCh := make(chan protocol.AgentStateUpdate, 16)
	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		handler := func(
			_ context.Context, method string, _ stdjson.RawMessage,
		) (any, *acp.RequestError) {
			switch method {
			case acp.AgentMethodInitialize:
				return map[string]any{
					"protocolVersion": acp.ProtocolVersionNumber,
					"agentInfo":       map[string]any{"name": "codex-acp", "version": "2.18.0"},
					"agentCapabilities": map[string]any{
						"auth":  map[string]any{"status": map[string]any{}},
						"quota": map[string]any{},
					},
				}, nil
			case acp.AgentMethodAuthStatus:
				return map[string]any{
					"state": "authenticated",
					"accounts": []map[string]any{
						{"label": "OpenAI API key", "active": false},
						{"label": "ChatGPT Pro\nignored", "active": true},
					},
				}, nil
			case "quota/status":
				quotaCalls.Add(1)
				mu.Lock()
				resp, reqErr := quotaResp, quotaErr
				mu.Unlock()
				if reqErr != nil {
					return nil, reqErr
				}
				return resp, nil
			default:
				return nil, acp.NewMethodNotFound(method)
			}
		}
		mu.Lock()
		peerConn = acp.NewConnection(handler, a2cW, c2aR)
		closePipes = func() {
			_ = c2aW.Close()
			_ = a2cW.Close()
		}
		mu.Unlock()
		return &acpclient.Transport{
			Stdin:  c2aW,
			Stdout: a2cR,
			Wait:   func() error { return nil },
			Close: func() error {
				closePipes()
				return nil
			},
		}, nil
	}

	codexCfg := config.AgentConfig{
		ID: "codex", Name: "Codex", Command: "npx",
		Args: []string{"-y", "@agentclientprotocol/codex-acp"}, Enabled: true,
	}
	cli := acpclient.New(codexCfg, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			if u, ok := n.Update.(protocol.AgentStateUpdate); ok {
				stateCh <- u
			}
		},
	})
	t.Cleanup(func() { _ = cli.Close(context.Background()) })

	// 1. 连接前非 Antigravity 不具备静态额度能力；连接后由 initialize 动态启用并随通知下发。
	if cli.Info(false).Capabilities.Quota {
		t.Fatal("连接前非 Antigravity Agent 不应静态声明 Quota 能力")
	}
	if _, err := cli.GetQuota(t.Context(), false); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("连接前 GetQuota 错误 = %v，期望 ErrUnsupported", err)
	}
	if err := cli.EnsureConnected(t.Context()); err != nil {
		t.Fatalf("EnsureConnected 失败：%v", err)
	}
	info := cli.Info(false)
	if !info.Capabilities.Quota {
		t.Fatal("initialize 声明 quota 能力后 Capabilities.Quota 应为 true")
	}
	if info.Subscription != "ChatGPT Pro" {
		t.Fatalf("活跃账号订阅名 = %q，期望 %q", info.Subscription, "ChatGPT Pro")
	}
	readyUpdate := waitAgentState(t, stateCh, func(u protocol.AgentStateUpdate) bool {
		return u.Status == protocol.AgentReady
	})
	if readyUpdate.Capabilities == nil || !readyUpdate.Capabilities.Quota {
		t.Fatalf("AgentStateUpdate 未携带动态 Quota 能力：%+v", readyUpdate.Capabilities)
	}

	// 2. 协议层无损保留全部池与指标（codex 窗口按 PT5H/P7D 排序 + credits 纯余额）。
	got, err := cli.GetQuota(t.Context(), false)
	if err != nil {
		t.Fatalf("GetQuota 失败：%v", err)
	}
	if len(got.Pools) != 2 || got.Pools[0].ID != "codex" || got.Pools[0].Label != "" ||
		got.Pools[1].ID != "credits" || got.Pools[1].State != protocol.QuotaPoolExhausted {
		t.Fatalf("额度池保留异常：%+v", got.Pools)
	}
	meters := got.Pools[0].Meters
	if len(meters) != 2 ||
		meters[0].Window != "PT5H" || meters[0].UsedPercent == nil ||
		math.Abs(*meters[0].UsedPercent-12) > 1e-9 || meters[0].ResetsAt.IsZero() ||
		meters[1].Window != "P7D" || meters[1].UsedPercent == nil ||
		math.Abs(*meters[1].UsedPercent-18) > 1e-9 {
		t.Fatalf("codex 窗口指标映射异常：%+v", meters)
	}
	creditMeters := got.Pools[1].Meters
	if len(creditMeters) != 1 || creditMeters[0].ID != "balance" ||
		creditMeters[0].Remaining == nil || *creditMeters[0].Remaining != 0 ||
		creditMeters[0].Unit != "credits" ||
		creditMeters[0].Status != protocol.QuotaMeterExceeded {
		t.Fatalf("credits 纯余额指标映射异常：%+v", creditMeters)
	}

	// 3. 切号通知更新订阅名并标脏缓存；随后远端推送 quota/status_update 直接更新缓存且不发新 RPC。
	mu.Lock()
	pc := peerConn
	mu.Unlock()
	if err := pc.SendNotification(t.Context(), acp.ClientMethodAuthStatusUpdate, map[string]any{
		"state": "authenticated",
		"accounts": []map[string]any{
			{"label": "ChatGPT Plus", "active": true},
		},
	}); err != nil {
		t.Fatalf("发送 auth/status_update 失败：%v", err)
	}
	waitAgentState(t, stateCh, func(u protocol.AgentStateUpdate) bool {
		return u.Subscription == "ChatGPT Plus"
	})

	pushed := map[string]any{
		"pools": []map[string]any{
			{
				"poolId": "codex",
				"meters": []map[string]any{
					{"meterId": "primary", "usedPercent": 40, "window": "PT5H"},
				},
			},
			{
				"poolId": "credits",
				"label":  "Credits",
				"meters": []map[string]any{
					{"meterId": "spend_cap", "used": 25, "limit": 100, "window": "P1M"},
				},
			},
		},
	}
	if err := pc.SendNotification(t.Context(), "quota/status_update", pushed); err != nil {
		t.Fatalf("发送 quota/status_update 失败：%v", err)
	}
	// 推送 null 参数应被拒绝，不得清空刚才写入的缓存。
	if err := pc.SendNotification(t.Context(), "quota/status_update", nil); err != nil {
		t.Fatalf("发送 null quota/status_update 失败：%v", err)
	}
	// 省略 accounts 的重复 authenticated 通知不应擦除已有订阅名；顺便用同连接顺序完成同步。
	if err := pc.SendNotification(t.Context(), acp.ClientMethodAuthStatusUpdate, map[string]any{
		"state": "authenticated",
	}); err != nil {
		t.Fatalf("发送空 accounts 鉴权通知失败：%v", err)
	}
	// 发送一条不同订阅名再切回的顺序通知作确定性 FIFO 屏障。
	if err := pc.SendNotification(t.Context(), acp.ClientMethodAuthStatusUpdate, map[string]any{
		"state":    "unknown",
		"accounts": []map[string]any{{"label": "ChatGPT Team", "active": true}},
	}); err != nil {
		t.Fatalf("发送同步屏障通知失败：%v", err)
	}
	waitAgentState(t, stateCh, func(u protocol.AgentStateUpdate) bool {
		return u.Subscription == "ChatGPT Team"
	})
	beforeCalls := quotaCalls.Load()
	fromPush, err := cli.GetQuota(t.Context(), false)
	if err != nil {
		t.Fatalf("推送后 GetQuota 失败：%v", err)
	}
	if quotaCalls.Load() != beforeCalls {
		t.Fatalf(
			"推送更新后 GetQuota(false) 仍发起了额外 RPC：%d -> %d",
			beforeCalls, quotaCalls.Load(),
		)
	}
	if len(fromPush.Pools) != 2 ||
		fromPush.Pools[0].ID != "codex" ||
		fromPush.Pools[0].Meters[0].UsedPercent == nil ||
		math.Abs(*fromPush.Pools[0].Meters[0].UsedPercent-40) > 1e-9 ||
		fromPush.Pools[1].Label != "Credits" ||
		fromPush.Pools[1].Meters[0].Window != "P1M" ||
		fromPush.Pools[1].Meters[0].Used == nil || *fromPush.Pools[1].Meters[0].Used != 25 ||
		fromPush.Pools[1].Meters[0].Limit == nil || *fromPush.Pools[1].Meters[0].Limit != 100 {
		t.Fatalf("多池推送映射异常：%+v", fromPush.Pools)
	}

	// 4. quota/status 返回 -32000 触发鉴权态并清空旧缓存，断连后查询返回错误。
	mu.Lock()
	quotaErr = acp.NewAuthRequired(nil)
	mu.Unlock()
	if _, err := cli.GetQuota(t.Context(), true); err == nil {
		t.Fatal("未鉴权时 GetQuota 应返回错误")
	}
	waitAgentState(t, stateCh, func(u protocol.AgentStateUpdate) bool {
		return u.Status == protocol.AgentAuthRequired
	})
	// 鉴权失效后 GetQuota(false) 必须重新请求而不得命中旧账号缓存。
	if _, err := cli.GetQuota(t.Context(), false); err == nil {
		t.Fatal("鉴权失效后 GetQuota(false) 不应命中旧账号缓存")
	}
	mu.Lock()
	closePipes()
	mu.Unlock()
	waitAgentState(t, stateCh, func(u protocol.AgentStateUpdate) bool {
		return u.Status == protocol.AgentDisconnected
	})
	if _, err := cli.GetQuota(t.Context(), true); err == nil {
		t.Fatal("断连后 GetQuota 应返回错误")
	}
}

// 验证握手期异步到达的 auth/status_update 与 quota/status_update 不会丢包，
// 以及非法 quota 能力值（false）和畸形数值指标的安全防御。
func TestClientACPQuotaHandshakeRaceAndGuards(t *testing.T) {
	// 1. 握手期 probeAuthStatus 返回前即推送 auth/status_update 与 quota/status_update，不应丢弃。
	var peerMu sync.Mutex
	var peer *acp.Connection
	var closePipes func()
	var quotaRPCs atomic.Int32
	var stateEvents atomic.Int32
	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		handler := func(
			ctx context.Context, method string, _ stdjson.RawMessage,
		) (any, *acp.RequestError) {
			switch method {
			case acp.AgentMethodInitialize:
				return map[string]any{
					"protocolVersion": acp.ProtocolVersionNumber,
					"agentCapabilities": map[string]any{
						"auth":  map[string]any{"status": map[string]any{}},
						"quota": map[string]any{},
					},
				}, nil
			case acp.AgentMethodAuthStatus:
				peerMu.Lock()
				pc := peer
				peerMu.Unlock()
				// 握手期间连续推送 unauthenticated -> 无 accounts 的 authenticated，
				// 验证不会提前泄露连接或重复广播，且保留 auth/status 返回的活跃账号订阅名。
				_ = pc.SendNotification(ctx, acp.ClientMethodAuthStatusUpdate, map[string]any{
					"state": "unauthenticated",
				})
				_ = pc.SendNotification(ctx, acp.ClientMethodAuthStatusUpdate, map[string]any{
					"state": "authenticated",
				})
				_ = pc.SendNotification(ctx, "quota/status_update", map[string]any{
					"pools": []map[string]any{
						{
							"poolId": "codex",
							"state":  "bogus",
							"meters": []map[string]any{
								{"meterId": "primary", "window": "PT5H", "usedPercent": 20},
								{"meterId": "limit-only", "limit": 100},
								{"meterId": "overflow", "remaining": 1e307, "unit": "USD"},
							},
						},
					},
				})
				return map[string]any{
					"state":    "authenticated",
					"accounts": []map[string]any{{"label": "ChatGPT Plus", "active": true}},
				}, nil
			case "quota/status":
				quotaRPCs.Add(1)
				return map[string]any{"pools": []map[string]any{}}, nil
			default:
				return nil, acp.NewMethodNotFound(method)
			}
		}
		peerMu.Lock()
		peer = acp.NewConnection(handler, a2cW, c2aR)
		closePipes = func() {
			_ = c2aW.Close()
			_ = a2cW.Close()
		}
		peerMu.Unlock()
		return &acpclient.Transport{
			Stdin:  c2aW,
			Stdout: a2cR,
			Wait:   func() error { return nil },
			Close:  func() error { closePipes(); return nil },
		}, nil
	}

	cli := acpclient.New(config.AgentConfig{
		ID: "codex", Name: "Codex", Command: "npx", Enabled: true,
	}, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			if _, ok := n.Update.(protocol.AgentStateUpdate); ok {
				stateEvents.Add(1)
			}
		},
	})
	t.Cleanup(func() { _ = cli.Close(context.Background()) })

	if err := cli.EnsureConnected(t.Context()); err != nil {
		t.Fatalf("EnsureConnected 失败：%v", err)
	}
	if got := stateEvents.Load(); got != 1 {
		t.Fatalf("握手期不应提前或重复广播状态：got=%d 期望=1", got)
	}
	if got := cli.Info(false).Subscription; got != "ChatGPT Plus" {
		t.Fatalf("握手期合并后的订阅名丢失：got=%q", got)
	}
	quota, err := cli.GetQuota(t.Context(), false)
	if err != nil {
		t.Fatalf("GetQuota 失败：%v", err)
	}
	if quotaRPCs.Load() != 0 {
		t.Fatalf("握手期推送的 quota/status_update 丢失，额外发起了 %d 次 RPC", quotaRPCs.Load())
	}
	if len(quota.Pools) != 1 || quota.Pools[0].State != "" || len(quota.Pools[0].Meters) != 1 ||
		quota.Pools[0].Meters[0].ID != "primary" {
		t.Fatalf("畸形 state/limit-only/超大数未正确过滤：%+v", quota.Pools)
	}

	// 2. initialize 返回 "quota": false 不得误判为支持额度。
	falseDial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		handler := func(
			_ context.Context, method string, _ stdjson.RawMessage,
		) (any, *acp.RequestError) {
			if method == acp.AgentMethodInitialize {
				return map[string]any{
					"protocolVersion":   acp.ProtocolVersionNumber,
					"agentCapabilities": map[string]any{"quota": false},
				}, nil
			}
			return nil, acp.NewMethodNotFound(method)
		}
		_ = acp.NewConnection(handler, a2cW, c2aR)
		return &acpclient.Transport{
			Stdin:  c2aW,
			Stdout: a2cR,
			Wait:   func() error { return nil },
			Close:  func() error { _ = c2aW.Close(); _ = a2cW.Close(); return nil },
		}, nil
	}
	falseCli := acpclient.New(config.AgentConfig{
		ID: "other", Name: "Other", Command: "other", Enabled: true,
	}, acpclient.Options{Dial: falseDial})
	t.Cleanup(func() { _ = falseCli.Close(context.Background()) })
	if err := falseCli.EnsureConnected(t.Context()); err != nil {
		t.Fatalf("EnsureConnected 失败：%v", err)
	}
	if falseCli.Info(false).Capabilities.Quota {
		t.Fatal("agentCapabilities.quota=false 不应启用 Quota 能力")
	}
}

func waitAgentState(
	t *testing.T, ch <-chan protocol.AgentStateUpdate,
	match func(protocol.AgentStateUpdate) bool,
) protocol.AgentStateUpdate {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case u := <-ch:
			if match(u) {
				return u
			}
		case <-deadline:
			t.Fatal("等待预期 AgentStateUpdate 超时")
		}
	}
}
