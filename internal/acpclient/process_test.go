package acpclient_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/acpclient"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const acpHelperEnv = "ATLAS_ACP_HELPER_MODE"

func TestMain(m *testing.M) {
	if mode := os.Getenv(acpHelperEnv); mode != "" {
		runACPHelperProcess(mode)
		return
	}
	os.Exit(m.Run())
}

type helperProcessAgent struct {
	mode string
	conn *acp.AgentSideConnection
}

func (a *helperProcessAgent) Initialize(
	_ context.Context, _ acp.InitializeRequest,
) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion:   acp.ProtocolVersionNumber,
		AgentInfo:         &acp.Implementation{Name: "SubprocessACP", Version: "1.0.0"},
		AgentCapabilities: acp.AgentCapabilities{LoadSession: true},
	}, nil
}

func (a *helperProcessAgent) Authenticate(
	_ context.Context, _ acp.AuthenticateRequest,
) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}

func (a *helperProcessAgent) Logout(
	_ context.Context, _ acp.LogoutRequest,
) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}

func (a *helperProcessAgent) NewSession(
	_ context.Context, _ acp.NewSessionRequest,
) (acp.NewSessionResponse, error) {
	return acp.NewSessionResponse{SessionId: "proc-s1"}, nil
}

func (a *helperProcessAgent) LoadSession(
	_ context.Context, _ acp.LoadSessionRequest,
) (acp.LoadSessionResponse, error) {
	return acp.LoadSessionResponse{}, nil
}

func (a *helperProcessAgent) ResumeSession(
	_ context.Context, _ acp.ResumeSessionRequest,
) (acp.ResumeSessionResponse, error) {
	return acp.ResumeSessionResponse{}, nil
}

func (a *helperProcessAgent) ListSessions(
	_ context.Context, _ acp.ListSessionsRequest,
) (acp.ListSessionsResponse, error) {
	return acp.ListSessionsResponse{}, nil
}

func (a *helperProcessAgent) CloseSession(
	_ context.Context, _ acp.CloseSessionRequest,
) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, nil
}

func (a *helperProcessAgent) DeleteSession(
	_ context.Context, _ acp.DeleteSessionRequest,
) (acp.DeleteSessionResponse, error) {
	return acp.DeleteSessionResponse{}, nil
}

func (a *helperProcessAgent) SetSessionConfigOption(
	_ context.Context, _ acp.SetSessionConfigOptionRequest,
) (acp.SetSessionConfigOptionResponse, error) {
	return acp.SetSessionConfigOptionResponse{}, nil
}

func (a *helperProcessAgent) SetSessionMode(
	_ context.Context, _ acp.SetSessionModeRequest,
) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, nil
}

func (a *helperProcessAgent) Cancel(
	_ context.Context, _ acp.CancelNotification,
) error {
	return nil
}

func (a *helperProcessAgent) Prompt(
	ctx context.Context, params acp.PromptRequest,
) (acp.PromptResponse, error) {
	if a.mode == "crash" {
		fmt.Fprintln(os.Stderr, "DIAG_STDERR_LINE: subprocess fatal boom")
		os.Exit(2)
	}
	_ = a.conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk",
				Content:       acp.TextBlock("来自真实子进程的回复"),
			},
		},
	})
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func runACPHelperProcess(mode string) {
	ag := &helperProcessAgent{mode: mode}
	ag.conn = acp.NewAgentSideConnection(ag, os.Stdout, os.Stdin)
	<-ag.conn.Done()
	os.Exit(0)
}

func verifyRealSubprocessPrompt(t *testing.T, exe, cwd string) {
	t.Helper()
	ctx := t.Context()
	okCfg := config.AgentConfig{
		ID: "proc-ok", Name: "Subprocess OK", Command: exe,
		Env: map[string]string{acpHelperEnv: "ok"}, Enabled: true,
	}
	probe, err := acpclient.Test(ctx, protocol.TestAgentRequest{
		Command: okCfg.Command, Env: okCfg.Env,
	}, acpclient.Options{})
	if err != nil || probe.Name != "SubprocessACP" || probe.Version != "1.0.0" {
		t.Fatalf("真实子进程 Test 探测失败：probe=%+v err=%v", probe, err)
	}

	reply, done := make(chan string, 4), make(chan protocol.RunStateUpdate, 4)
	cli := acpclient.New(okCfg, acpclient.Options{
		OnNotify: func(n protocol.Notification) {
			switch u := n.Update.(type) {
			case protocol.AgentMessageChunk:
				reply <- u.Content.Text
			case protocol.RunStateUpdate:
				if !u.Running {
					done <- u
				}
			}
		},
	})
	created, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil || created.SessionID != "proc-s1" {
		t.Fatalf("真实子进程 NewSession 失败：resp=%+v err=%v", created, err)
	}
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("你好子进程")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case rs := <-done:
		if rs.StopReason != protocol.StopEndTurn || rs.Error != "" {
			t.Fatalf("真实子进程轮次失败：%+v", rs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待真实子进程轮次结束超时")
	}
	if got := <-reply; got != "来自真实子进程的回复" {
		t.Fatalf("回复文本 = %q，期望 %q", got, "来自真实子进程的回复")
	}
	if err := cli.Close(ctx); err != nil {
		t.Fatalf("关闭真实子进程客户端失败：%v", err)
	}
}

func verifyRealSubprocessCrashStderr(t *testing.T, exe, cwd string) {
	t.Helper()
	ctx := t.Context()
	crashCfg := config.AgentConfig{
		ID: "proc-crash", Name: "Subprocess Crash", Command: exe,
		Env: map[string]string{acpHelperEnv: "crash"}, Enabled: true,
	}
	crashDone := make(chan protocol.RunStateUpdate, 4)
	disconnected := make(chan protocol.AgentStateUpdate, 4)
	crashCli := acpclient.New(crashCfg, acpclient.Options{
		OnNotify: func(n protocol.Notification) {
			switch u := n.Update.(type) {
			case protocol.RunStateUpdate:
				if !u.Running {
					crashDone <- u
				}
			case protocol.AgentStateUpdate:
				if u.Status == protocol.AgentDisconnected {
					disconnected <- u
				}
			}
		},
	})
	t.Cleanup(func() { _ = crashCli.Close(context.Background()) })

	c2, err := crashCli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := crashCli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: c2.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("触发崩溃")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case rs := <-crashDone:
		if rs.Error == "" {
			t.Fatalf("子进程崩溃后轮次应报错误：%+v", rs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待崩溃子进程轮次结束超时")
	}
	var disc protocol.AgentStateUpdate
	select {
	case disc = <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("等待子进程断连通知超时")
	}
	if !strings.Contains(disc.Stderr, "DIAG_STDERR_LINE") &&
		!strings.Contains(crashCli.Info(false).Stderr, "DIAG_STDERR_LINE") {
		t.Fatalf("断连诊断缺少 stderr 尾部：event=%q info=%q",
			disc.Stderr, crashCli.Info(false).Stderr)
	}
}

// 真实子进程集成测试：不注入 Dial，走默认 os/exec stdio 启动外部进程、完成对话与连接探测，
// 并验证子进程异常退出时保留 stderr 诊断尾部且状态切为 disconnected。
func TestACPClientRealSubprocessStdioAndCrashStderr(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	verifyRealSubprocessPrompt(t, exe, cwd)
	verifyRealSubprocessCrashStderr(t, exe, cwd)
}
