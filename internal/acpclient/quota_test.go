package acpclient

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
