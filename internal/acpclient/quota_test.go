package acpclient

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

// 验证额度查询的并发合并、在途标脏防覆盖以及 Close 等待在途抓取退出。
func TestClientQuotaConcurrencyAndClose(t *testing.T) {
	started1 := make(chan struct{})
	release1 := make(chan struct{})
	var calls atomic.Int32
	cli := New(config.AgentConfig{ID: "antigravity", Name: "Antigravity", Command: "agy"}, Options{
		FetchQuota: func(_ context.Context, _ config.AgentConfig) (protocol.GetAgentQuotaResponse, error) {
			if calls.Add(1) == 1 {
				close(started1)
				<-release1
				return protocol.GetAgentQuotaResponse{
					Groups:    []protocol.QuotaGroup{{Name: "old"}},
					FetchedAt: time.Now(),
				}, nil
			}
			return protocol.GetAgentQuotaResponse{
				Groups:    []protocol.QuotaGroup{{Name: "fresh"}},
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
	// 同代并发请求合并到同一次抓取。
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := cli.GetQuota(t.Context(), false); err != nil {
			t.Errorf("并发 GetQuota 失败：%v", err)
		}
	})
	// 稍等让第二个请求加入 inFlight 后再释放前强刷，避免调度抖动。
	time.Sleep(10 * time.Millisecond)
	cli.invalidateQuota()
	resp, err := cli.GetQuota(t.Context(), true)
	if err != nil || len(resp.Groups) != 1 || resp.Groups[0].Name != "fresh" {
		t.Fatalf("refresh=true 应绕过旧在途抓取，实际 resp=%+v err=%v", resp, err)
	}
	close(release1)
	if err := <-errCh; err != nil {
		t.Fatalf("首次抓取失败：%v", err)
	}
	wg.Wait()
	if got := calls.Load(); got != 2 {
		t.Fatalf("抓取次数 = %d，期望 2（同代合并 1 次 + 强刷 1 次）", got)
	}
	cached, err := cli.GetQuota(t.Context(), false)
	if err != nil || len(cached.Groups) != 1 || cached.Groups[0].Name != "fresh" {
		t.Fatalf("晚到旧抓取覆盖了新缓存：resp=%+v err=%v", cached, err)
	}

	fetchStarted := make(chan struct{})
	fetchExited := make(chan struct{})
	closing := New(config.AgentConfig{ID: "antigravity", Name: "Antigravity", Command: "agy"}, Options{
		FetchQuota: func(ctx context.Context, _ config.AgentConfig) (protocol.GetAgentQuotaResponse, error) {
			close(fetchStarted)
			<-ctx.Done()
			time.Sleep(20 * time.Millisecond)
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
	cli := New(config.AgentConfig{ID: "antigravity", Name: "Antigravity", Command: "agy"}, Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			if u, ok := n.Update.(protocol.AgentStateUpdate); ok {
				mu.Lock()
				states = append(states, u)
				mu.Unlock()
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

	// 3. 收到未鉴权通知清空订阅名称，随后会话恢复鉴权时保留新响应里的订阅名称。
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
	h := &acpHandler{client: cli}
	_ = h.UnstableAuthStatusUpdate(t.Context(), acp.UnstableAuthStatusUpdateNotification{
		State: acp.UnstableAuthStateUnauthenticated,
	})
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
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		info := cli.Info(false)
		if info.Status == protocol.AgentDisconnected && info.Subscription == "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if info := cli.Info(false); info.Status != protocol.AgentDisconnected || info.Subscription != "" {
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
