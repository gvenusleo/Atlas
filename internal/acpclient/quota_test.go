package acpclient_test

import (
	"context"
	"errors"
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
				Groups:    []protocol.QuotaGroup{{Name: "shared"}},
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
			if err != nil || len(resp.Groups) != 1 || resp.Groups[0].Name != "shared" {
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
	resp, err := cli.GetQuota(t.Context(), true)
	if err != nil || len(resp.Groups) != 1 || resp.Groups[0].Name != "fresh" {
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
	if err != nil || len(cached.Groups) != 1 || cached.Groups[0].Name != "fresh" {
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
