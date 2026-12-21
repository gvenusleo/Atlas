package acpclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/acpclient"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/shellenv"
)

type fakeAgent struct {
	mu              sync.Mutex
	conn            *acp.AgentSideConnection
	requireAuth     bool
	authed          bool
	resumeOnly      bool
	legacyModesOnly bool
	permOutcome     acp.RequestPermissionOutcome
	promptCalls     []string
	promptGate      chan struct{}
	promptSignal    chan string
	promptHook      func(ctx context.Context, text string) (acp.PromptResponse, error, bool)
	newSessionHook  func(ctx context.Context) acp.Meta
	loadHook        func(
		ctx context.Context, conn *acp.AgentSideConnection, sessionID acp.SessionId,
	)
	cancelCh     chan struct{}
	renamedTitle string
	deletedID    string
	boolConfig   bool
	replayDone   bool
}

var (
	_ acp.Agent                        = (*fakeAgent)(nil)
	_ acp.AgentLoader                  = (*fakeAgent)(nil)
	_ acp.AgentUnstableSetSessionTitle = (*fakeAgent)(nil)
)

func (a *fakeAgent) Initialize(
	_ context.Context, _ acp.InitializeRequest,
) (acp.InitializeResponse, error) {
	a.mu.Lock()
	resumeOnly := a.resumeOnly
	a.mu.Unlock()
	caps := acp.AgentCapabilities{
		LoadSession:        true,
		PromptCapabilities: acp.PromptCapabilities{Image: true},
		SessionCapabilities: acp.SessionCapabilities{
			List:   &acp.SessionListCapabilities{},
			Delete: &acp.SessionDeleteCapabilities{},
			Close:  &acp.SessionCloseCapabilities{},
			Title:  &acp.SessionTitleCapabilities{},
		},
	}
	if resumeOnly {
		caps = acp.AgentCapabilities{
			LoadSession: false,
			SessionCapabilities: acp.SessionCapabilities{
				Resume: &acp.SessionResumeCapabilities{},
			},
		}
	}
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersionNumber,
		AgentInfo:       &acp.Implementation{Name: "FakeACP", Version: "1.2.3"},
		AuthMethods: []acp.AuthMethod{
			{Agent: &acp.AuthMethodAgent{Id: "token", Name: "登录令牌"}},
			{Terminal: &acp.AuthMethodTerminalInline{
				Id: "term-login", Name: "终端登录",
				Args: []string{"login"}, Env: map[string]string{"AUTH_MODE": "cli"},
			}},
		},
		AgentCapabilities: caps,
	}, nil
}

func (a *fakeAgent) Authenticate(
	_ context.Context, _ acp.AuthenticateRequest,
) (acp.AuthenticateResponse, error) {
	a.mu.Lock()
	a.authed = true
	a.requireAuth = false
	a.mu.Unlock()
	return acp.AuthenticateResponse{}, nil
}

func (a *fakeAgent) Logout(_ context.Context, _ acp.LogoutRequest) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}

func (a *fakeAgent) ResumeSession(
	_ context.Context, _ acp.ResumeSessionRequest,
) (acp.ResumeSessionResponse, error) {
	return acp.ResumeSessionResponse{}, nil
}

func (a *fakeAgent) NewSession(
	ctx context.Context, _ acp.NewSessionRequest,
) (acp.NewSessionResponse, error) {
	a.mu.Lock()
	needAuth := a.requireAuth && !a.authed
	bVal := a.boolConfig
	hook := a.newSessionHook
	legacyOnly := a.legacyModesOnly
	a.mu.Unlock()
	if needAuth {
		return acp.NewSessionResponse{}, acp.NewAuthRequired(nil)
	}
	var meta acp.Meta
	if hook != nil {
		meta = hook(ctx)
	}
	resp := acp.NewSessionResponse{
		Meta:      meta,
		SessionId: "s-1",
		Modes: &acp.SessionModeState{
			CurrentModeId: "code",
			AvailableModes: []acp.SessionMode{
				{Id: "code", Name: "Code"},
				{Id: "plan", Name: "Plan"},
			},
		},
	}
	if !legacyOnly {
		resp.ConfigOptions = []acp.SessionConfigOption{{
			Boolean: &acp.SessionConfigOptionBoolean{
				Id: "fast", Name: "快速模式", Type: "boolean", CurrentValue: bVal,
				Category: new(acp.SessionConfigOptionCategory("speed")),
			},
		}}
	}
	return resp, nil
}

func (a *fakeAgent) LoadSession(
	ctx context.Context, params acp.LoadSessionRequest,
) (acp.LoadSessionResponse, error) {
	a.mu.Lock()
	conn := a.conn
	hook := a.loadHook
	a.mu.Unlock()
	if hook != nil {
		hook(ctx, conn, params.SessionId)
		a.mu.Lock()
		a.replayDone = true
		a.mu.Unlock()
		return acp.LoadSessionResponse{}, nil
	}
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			UserMessageChunk: &acp.SessionUpdateUserMessageChunk{
				SessionUpdate: "user_message_chunk",
				Content:       acp.TextBlock("历史问题"),
			},
		},
	})
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk",
				Content:       acp.TextBlock("历史回答"),
			},
		},
	})
	a.mu.Lock()
	a.replayDone = true
	a.mu.Unlock()
	return acp.LoadSessionResponse{}, nil
}

func (a *fakeAgent) ListSessions(
	_ context.Context, _ acp.ListSessionsRequest,
) (acp.ListSessionsResponse, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	return acp.ListSessionsResponse{
		Sessions: []acp.SessionInfo{{
			SessionId: "s-1", Cwd: "/tmp", Title: new("远端会话"), UpdatedAt: new(now),
		}},
	}, nil
}

func (a *fakeAgent) DeleteSession(
	_ context.Context, params acp.DeleteSessionRequest,
) (acp.DeleteSessionResponse, error) {
	a.mu.Lock()
	a.deletedID = string(params.SessionId)
	a.mu.Unlock()
	return acp.DeleteSessionResponse{}, nil
}

func (a *fakeAgent) CloseSession(
	_ context.Context, _ acp.CloseSessionRequest,
) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, nil
}

func (a *fakeAgent) UnstableSetSessionTitle(
	_ context.Context, params acp.UnstableSetSessionTitleRequest,
) (acp.UnstableSetSessionTitleResponse, error) {
	a.mu.Lock()
	a.renamedTitle = params.Title
	a.mu.Unlock()
	return acp.UnstableSetSessionTitleResponse{}, nil
}

func (a *fakeAgent) SetSessionMode(
	_ context.Context, _ acp.SetSessionModeRequest,
) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, nil
}

func (a *fakeAgent) SetSessionConfigOption(
	_ context.Context, params acp.SetSessionConfigOptionRequest,
) (acp.SetSessionConfigOptionResponse, error) {
	a.mu.Lock()
	if params.Boolean != nil {
		a.boolConfig = params.Boolean.Value
	}
	val := a.boolConfig
	a.mu.Unlock()
	return acp.SetSessionConfigOptionResponse{
		ConfigOptions: []acp.SessionConfigOption{{
			Boolean: &acp.SessionConfigOptionBoolean{
				Id: "fast", Name: "快速模式", Type: "boolean", CurrentValue: val,
				Category: new(acp.SessionConfigOptionCategory("speed")),
			},
		}},
	}, nil
}

func (a *fakeAgent) Cancel(_ context.Context, _ acp.CancelNotification) error {
	a.mu.Lock()
	ch := a.cancelCh
	a.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}

func (a *fakeAgent) Prompt(
	ctx context.Context, params acp.PromptRequest,
) (acp.PromptResponse, error) {
	text := ""
	if len(params.Prompt) > 0 && params.Prompt[0].Text != nil {
		text = params.Prompt[0].Text.Text
	}
	a.mu.Lock()
	a.promptCalls = append(a.promptCalls, text)
	gate, sig, hook, conn := a.promptGate, a.promptSignal, a.promptHook, a.conn
	a.mu.Unlock()
	if sig != nil {
		sig <- text
	}
	if hook != nil {
		if resp, err, handled := hook(ctx, text); handled {
			return resp, err
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, ctx.Err()
		}
	}

	perm, err := conn.RequestPermission(ctx, acp.RequestPermissionRequest{
		SessionId: params.SessionId,
		ToolCall:  acp.ToolCallUpdate{ToolCallId: "tc-1"},
		Options: []acp.PermissionOption{
			{OptionId: "reject", Name: "拒绝", Kind: acp.PermissionOptionKindRejectOnce},
			{OptionId: "once", Name: "允许一次", Kind: acp.PermissionOptionKindAllowOnce},
			{OptionId: "always", Name: "始终允许", Kind: acp.PermissionOptionKindAllowAlways},
		},
	})
	if err != nil {
		return acp.PromptResponse{}, err
	}
	a.mu.Lock()
	a.permOutcome = perm.Outcome
	a.mu.Unlock()

	oldText := "old\n"
	line := uint32(3)
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			ToolCall: &acp.SessionUpdateToolCall{
				SessionUpdate: "tool_call",
				ToolCallId:    "tc-1",
				Name:          new("custom_edit"),
				Title:         "编辑 foo.go",
				Kind:          acp.ToolKindEdit,
				Status:        acp.ToolCallStatusInProgress,
				Locations:     []acp.ToolCallLocation{{Path: "/tmp/foo.go", Line: new(line)}},
				RawInput:      json.RawMessage(`{"path":"/tmp/foo.go"}`),
			},
		},
	})
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			ToolCallUpdate: &acp.SessionToolCallUpdate{
				SessionUpdate: "tool_call_update",
				ToolCallId:    "tc-1",
				Status:        acp.PatchSet(acp.ToolCallStatusCompleted),
				Content: acp.PatchSet([]acp.ToolCallContent{
					acp.ToolDiffContent("/tmp/foo.go", "new\n", oldText),
				}),
			},
		},
	})
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			PlanUpdate: &acp.SessionPlanUpdate{
				SessionUpdate: "plan_update",
				Plan:          acp.NewPlanUpdateContentMarkdown("p-1", "# 计划\n- 第一步"),
			},
		},
	})
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			Notice: &acp.SessionUpdateNotice{
				SessionUpdate: "notice",
				Severity:      acp.NoticeSeverityInfo,
				Title:         "已切换上下文",
			},
		},
	})
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			UsageUpdate: &acp.SessionUsageUpdate{
				SessionUpdate: "usage_update", Used: 1200, Size: 100000,
			},
		},
	})
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk",
				Content:       acp.TextBlock("回复:" + text),
			},
		},
	})
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func pipeDial(agent *fakeAgent) (acpclient.DialFunc, func()) {
	var closeMu sync.Mutex
	var closers []func()
	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		agentConn := acp.NewAgentSideConnection(agent, a2cW, c2aR)
		agent.mu.Lock()
		agent.conn = agentConn
		agent.mu.Unlock()
		kill := func() {
			_ = c2aW.Close()
			_ = a2cW.Close()
			_ = c2aR.Close()
			_ = a2cR.Close()
		}
		closeMu.Lock()
		closers = append(closers, kill)
		closeMu.Unlock()
		return &acpclient.Transport{
			Stdin:  c2aW,
			Stdout: a2cR,
			Close: func() error {
				kill()
				return nil
			},
		}, nil
	}
	killLatest := func() {
		closeMu.Lock()
		if n := len(closers); n > 0 {
			closers[n-1]()
		}
		closeMu.Unlock()
	}
	return dial, killLatest
}

func TestACPClientProtocolFlowAndAutoApprove(t *testing.T) {
	fa := &fakeAgent{}
	dial, _ := pipeDial(fa)

	var mu sync.Mutex
	var notes []protocol.Notification
	done := make(chan protocol.RunStateUpdate, 4)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake",
		Args: []string{"--profile", "work"}, Enabled: true,
	}, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			mu.Lock()
			notes = append(notes, n)
			mu.Unlock()
			if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
				done <- rs
			}
		},
	})
	defer func() { _ = cli.Close(context.Background()) }()

	ctx := t.Context()
	cwd := t.TempDir()
	created, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatalf("NewSession 失败：%v", err)
	}
	if !created.State.Capabilities.CanReload || !created.State.Capabilities.Delete ||
		!created.State.Capabilities.Rename || !created.State.Capabilities.Images ||
		created.State.Capabilities.InTurnQueue {
		t.Fatalf("能力映射不符合预期：%+v", created.State.Capabilities)
	}
	if len(created.ConfigOptions) != 1 || created.ConfigOptions[0].ID != "fast" {
		t.Fatalf("已返回 configOptions 时应忽略旧版 modes，仅保留布尔开关，实际：%+v",
			created.ConfigOptions)
	}

	// 切换布尔配置项。
	updated, err := cli.SetConfigOption(ctx, protocol.SetConfigOptionRequest{
		SessionID: created.SessionID, ConfigID: "fast", BoolValue: new(true),
	})
	if err != nil || len(updated.ConfigOptions) != 1 || !updated.ConfigOptions[0].BoolValue {
		t.Fatalf("布尔配置项切换失败：%v %+v", err, updated.ConfigOptions)
	}

	// 发送消息并验证自动批准优先选择 allow_always，且收到工具 diff、plan、notice、usage、回复。
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("你好")},
	}); err != nil {
		t.Fatalf("SendPrompt 失败：%v", err)
	}
	select {
	case rs := <-done:
		if rs.StopReason != protocol.StopEndTurn || rs.Error != "" {
			t.Fatalf("运行结束状态异常：%+v", rs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待运行结束超时")
	}

	fa.mu.Lock()
	selected := fa.permOutcome.Selected
	fa.mu.Unlock()
	if selected == nil || selected.OptionId != "always" {
		t.Fatalf("自动批准应优先选 allow_always，实际：%+v", fa.permOutcome)
	}

	mu.Lock()
	var hasDiff, hasPlan, hasNotice, hasUsage, hasReply bool
	for _, n := range notes {
		switch u := n.Update.(type) {
		case protocol.ToolCallUpdate:
			for _, tc := range u.Content {
				if tc.Type == protocol.ToolContentDiff && tc.Diff != nil &&
					tc.Diff.NewText == "new\n" {
					hasDiff = true
				}
			}
		case protocol.PlanUpdate:
			if u.Plan.ID == "p-1" && u.Plan.Markdown != "" {
				hasPlan = true
			}
		case protocol.Notice:
			if u.Title == "已切换上下文" {
				hasNotice = true
			}
		case protocol.UsageUpdate:
			if u.Used == 1200 && u.ContextWindow == 100000 {
				hasUsage = true
			}
		case protocol.AgentMessageChunk:
			if u.Content.Text == "回复:你好" {
				hasReply = true
			}
		}
	}
	mu.Unlock()
	if !hasDiff || !hasPlan || !hasNotice || !hasUsage || !hasReply {
		t.Fatalf("缺少翻译事件：diff=%v plan=%v notice=%v usage=%v reply=%v",
			hasDiff, hasPlan, hasNotice, hasUsage, hasReply)
	}

	// 关闭后通过 OpenSession 触发 session/load 重放，并用 LastSeq+1 取回历史。
	if err := cli.CloseSession(ctx, created.SessionID); err != nil {
		t.Fatal(err)
	}
	opened, err := cli.OpenSession(ctx, created.SessionID, cwd, "")
	if err != nil {
		t.Fatalf("OpenSession 重放失败：%v", err)
	}
	if opened.LastSeq != 2 {
		t.Fatalf("重放后 LastSeq 应为 2，实际 %d", opened.LastSeq)
	}
	hist, err := cli.ListHistory(created.SessionID, opened.LastSeq+1, 200)
	if err != nil || len(hist.Updates) != 2 || hist.Oldest != 0 {
		t.Fatalf("重放历史不符合预期：err=%v len=%d oldest=%d", err, len(hist.Updates), hist.Oldest)
	}
	// 更早的边界（before=1）不包含序号 >= 1 的记录。
	older, err := cli.ListHistory(created.SessionID, 1, 200)
	if err != nil || len(older.Updates) != 0 {
		t.Fatalf("边界前应无更早历史：err=%v len=%d", err, len(older.Updates))
	}
}

func TestACPClientNextTurnQueueAndAuthAndReconnect(t *testing.T) {
	fa := &fakeAgent{
		requireAuth:  true,
		promptGate:   make(chan struct{}),
		promptSignal: make(chan string, 4),
	}
	dial, killLatest := pipeDial(fa)

	disconnected := make(chan struct{}, 2)
	done := make(chan protocol.RunStateUpdate, 4)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake",
		Args: []string{"--profile", "work"}, Enabled: true,
	}, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			switch u := n.Update.(type) {
			case protocol.RunStateUpdate:
				if !u.Running {
					done <- u
				}
			case protocol.AgentStateUpdate:
				if u.Status == protocol.AgentDisconnected {
					select {
					case disconnected <- struct{}{}:
					default:
					}
				}
			}
		},
	})
	defer func() { _ = cli.Close(context.Background()) }()

	ctx := t.Context()
	cwd := t.TempDir()
	// 未鉴权时 NewSession 触发 -32000，记录鉴权方式。
	if _, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd}); err == nil {
		t.Fatal("未鉴权应当报错")
	}
	info := cli.Info(false)
	if info.Status != protocol.AgentAuthRequired || info.Auth == nil ||
		len(info.Auth.Methods) != 2 {
		t.Fatalf("鉴权状态未更新：%+v", info)
	}
	termMethod := info.Auth.Methods[1]
	wantArgs := []string{"--profile", "work", "login"}
	if termMethod.Kind != protocol.AuthMethodTerminal || termMethod.Command != "fake" ||
		len(termMethod.Args) != len(wantArgs) || termMethod.Args[0] != "--profile" ||
		termMethod.Args[2] != "login" || termMethod.Env["AUTH_MODE"] != "cli" {
		t.Fatalf("终端登录命令未继承配置参数或环境变量：%+v", termMethod)
	}
	if err := cli.Authenticate(ctx, "token"); err != nil {
		t.Fatalf("Authenticate 失败：%v", err)
	}

	created, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatalf("鉴权后 NewSession 失败：%v", err)
	}

	// 发送第一条并在运行中排入一条 next_turn；in_turn 必须返回 ErrUnsupported。
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("第一轮")},
	}); err != nil {
		t.Fatal(err)
	}
	<-fa.promptSignal
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("插队")},
		Delivery:  protocol.PromptInTurn,
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("in_turn 应返回 ErrUnsupported，实际：%v", err)
	}
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第二轮")},
		Delivery:  protocol.PromptNextTurn,
	}); err != nil {
		t.Fatalf("next_turn 排队失败：%v", err)
	}
	close(fa.promptGate)

	if got := <-fa.promptSignal; got != "第二轮" {
		t.Fatalf("队列应自动交接第二轮，实际收到 %q", got)
	}
	<-done

	// 模拟子进程意外断开，确认收到断开通知且 Reconnect 恢复就绪。
	killLatest()
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("等待断开通知超时")
	}
	if err := cli.Reconnect(ctx); err != nil {
		t.Fatalf("Reconnect 失败：%v", err)
	}
	if info := cli.Info(false); info.Status != protocol.AgentReady {
		t.Fatalf("重连后状态应为 ready，实际 %s", info.Status)
	}
	// 重连后旧会话必须已清空，OpenSession 需重新触发 LoadSession 而非命中陈旧内存。
	fa.mu.Lock()
	fa.replayDone = false
	fa.mu.Unlock()
	if _, err := cli.OpenSession(ctx, created.SessionID, cwd, ""); err != nil {
		t.Fatalf("重连后 OpenSession 失败：%v", err)
	}
	fa.mu.Lock()
	replayed := fa.replayDone
	fa.mu.Unlock()
	if !replayed {
		t.Fatal("重连后 OpenSession 应重新执行 session/load")
	}
}

func TestACPClientCloseWhileRunningAndDisconnectError(t *testing.T) {
	fa := &fakeAgent{
		promptGate:   make(chan struct{}),
		promptSignal: make(chan string, 4),
	}
	dial, killLatest := pipeDial(fa)
	done := make(chan protocol.RunStateUpdate, 4)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake", Enabled: true,
	}, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
				done <- rs
			}
		},
	})
	defer func() { _ = cli.Close(context.Background()) }()

	ctx := t.Context()
	cwd := t.TempDir()
	created, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}

	// 运行中调用 CloseSession 不得取消正在执行的轮次，等轮次自然完成后卸载。
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("一")},
	}); err != nil {
		t.Fatal(err)
	}
	<-fa.promptSignal
	if err := cli.CloseSession(ctx, created.SessionID); err != nil {
		t.Fatal(err)
	}
	close(fa.promptGate)
	select {
	case rs := <-done:
		if rs.StopReason != protocol.StopEndTurn || rs.Error != "" {
			t.Fatalf("CloseSession 不应打断运行中轮次：%+v", rs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待运行完成超时")
	}

	// 运行中子进程断开时，轮次应以 StopError（而非 StopCancelled）结束。
	fa.mu.Lock()
	fa.promptGate = make(chan struct{})
	fa.mu.Unlock()
	if _, err := cli.OpenSession(ctx, created.SessionID, cwd, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("二")},
	}); err != nil {
		t.Fatal(err)
	}
	<-fa.promptSignal
	killLatest()
	select {
	case rs := <-done:
		if rs.StopReason == protocol.StopCancelled || rs.Error == "" {
			t.Fatalf("子进程断开应报告错误而非用户取消，实际：%+v", rs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待断线结束超时")
	}
}

func TestACPClientQueuedTurnNotCancelledAndGracefulCancel(t *testing.T) {
	gate1 := make(chan struct{})
	gate2 := make(chan struct{})
	cancelRelease := make(chan struct{})
	fa := &fakeAgent{
		promptSignal: make(chan string, 6),
		cancelCh:     make(chan struct{}, 2),
		promptHook: func(ctx context.Context, text string) (acp.PromptResponse, error, bool) {
			switch text {
			case "一":
				<-gate1
				return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil, true
			case "二":
				select {
				case <-gate2:
					return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil, true
				case <-ctx.Done():
					return acp.PromptResponse{}, ctx.Err(), true
				}
			case "三":
				<-cancelRelease
				return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil, true
			}
			return acp.PromptResponse{}, nil, false
		},
	}
	dial, _ := pipeDial(fa)
	done := make(chan protocol.RunStateUpdate, 6)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake", Enabled: true,
	}, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
				done <- rs
			}
		},
	})
	defer func() { _ = cli.Close(context.Background()) }()

	ctx, cwd := t.Context(), t.TempDir()
	created, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	// 第一轮结束后自动接续第二轮，第二轮在途不得被第一轮的 defer 误取消。
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("一")},
	}); err != nil {
		t.Fatal(err)
	}
	<-fa.promptSignal
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("二")},
		Delivery:  protocol.PromptNextTurn,
	}); err != nil {
		t.Fatal(err)
	}
	close(gate1)
	if got := <-fa.promptSignal; got != "二" {
		t.Fatalf("应接续第二轮，实际收到 %q", got)
	}
	close(gate2)
	select {
	case rs := <-done:
		if rs.StopReason != protocol.StopEndTurn || rs.Error != "" {
			t.Fatalf("排队接续的第二轮被意外中断：%+v", rs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待第二轮结束超时")
	}

	// CancelTurn 先发送 session/cancel 并等待远端返回 cancelled，再释放运行槽位。
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("三")},
	}); err != nil {
		t.Fatal(err)
	}
	<-fa.promptSignal
	if err := cli.CancelTurn(protocol.CancelTurnRequest{SessionID: created.SessionID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fa.cancelCh:
	case <-time.After(2 * time.Second):
		t.Fatal("未收到 session/cancel 通知")
	}
	select {
	case rs := <-done:
		t.Fatalf("远端尚未收尾时不应提前释放运行槽位：%+v", rs)
	case <-time.After(40 * time.Millisecond):
	}
	close(cancelRelease)
	select {
	case rs := <-done:
		if rs.StopReason != protocol.StopCancelled {
			t.Fatalf("取消后应返回 StopCancelled，实际：%+v", rs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待取消收尾超时")
	}
}

func TestACPClientPathLookupResumeCapsAndImmediateDisconnect(t *testing.T) {
	// 1. 仅存在于配置 PATH 的可执行文件应能被 shellenv.LookPath 解析。
	binDir := t.TempDir()
	binName := "atlas-custom-acp-bin"
	if runtime.GOOS == "windows" {
		binName += ".cmd"
	}
	binPath := filepath.Join(binDir, binName)
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := shellenv.Merge(map[string]string{"PATH": binDir})
	got, err := shellenv.LookPath(binName, env)
	if err != nil || got != binPath {
		t.Fatalf("LookPath 未从配置 PATH 解析到命令：got=%q err=%v", got, err)
	}

	// 2. 仅声明 resume 而无 loadSession 的 Agent 不得标为 CanReload；仅返回旧版 modes 时回退映射为模式项。
	resumeAgent := &fakeAgent{resumeOnly: true, legacyModesOnly: true}
	resumeDial, _ := pipeDial(resumeAgent)
	resumeCli := acpclient.New(config.AgentConfig{
		ID: "resume-only", Name: "ResumeOnly", Command: "fake", Enabled: true,
	}, acpclient.Options{Dial: resumeDial})
	defer func() { _ = resumeCli.Close(context.Background()) }()
	if _, err := resumeCli.EnsureConnected(t.Context()); err != nil {
		t.Fatal(err)
	}
	if resumeCli.Info(false).Capabilities.CanReload {
		t.Fatal("仅支持 session/resume 不回放历史，CanReload 应为 false")
	}
	legacySession, err := resumeCli.NewSession(
		t.Context(), protocol.NewSessionRequest{Cwd: t.TempDir()},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(legacySession.ConfigOptions) != 1 ||
		legacySession.ConfigOptions[0].Category != protocol.ConfigCategoryMode ||
		legacySession.ConfigOptions[0].CurrentValue != "code" {
		t.Fatalf("未提供 configOptions 时应回退映射旧版 modes，实际：%+v", legacySession.ConfigOptions)
	}

	// 3. ACP 流关闭时，即使 Wait 仍在阻塞，也应立刻切为 disconnected。
	fa := &fakeAgent{}
	waitBlock := make(chan struct{})
	var closePipes func()
	disconnected := make(chan struct{}, 2)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake", Enabled: true,
	}, acpclient.Options{
		Dial: func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
			c2aR, c2aW := io.Pipe()
			a2cR, a2cW := io.Pipe()
			fa.mu.Lock()
			fa.conn = acp.NewAgentSideConnection(fa, a2cW, c2aR)
			fa.mu.Unlock()
			closePipes = func() {
				_ = c2aW.Close()
				_ = a2cW.Close()
			}
			return &acpclient.Transport{
				Stdin:  c2aW,
				Stdout: a2cR,
				Wait:   func() error { <-waitBlock; return nil },
				Close: func() error {
					closePipes()
					select {
					case <-waitBlock:
					default:
						close(waitBlock)
					}
					return nil
				},
			}, nil
		},
		OnNotify: func(n protocol.Notification) {
			if u, ok := n.Update.(protocol.AgentStateUpdate); ok &&
				u.Status == protocol.AgentDisconnected {
				select {
				case disconnected <- struct{}{}:
				default:
				}
			}
		},
	})
	defer func() { _ = cli.Close(context.Background()) }()
	if _, err := cli.EnsureConnected(t.Context()); err != nil {
		t.Fatal(err)
	}
	closePipes()
	select {
	case <-disconnected:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("流断开后状态未立即切为 disconnected（被 Wait 阻塞）")
	}
	if st := cli.Info(false).Status; st != protocol.AgentDisconnected {
		t.Fatalf("状态应立即为 disconnected，实际 %s", st)
	}
}

func TestACPClientHistoryCompactionAndPaging(t *testing.T) {
	fa := &fakeAgent{
		loadHook: func(ctx context.Context, conn *acp.AgentSideConnection, sid acp.SessionId) {
			send := func(u acp.SessionUpdate) {
				_ = conn.SessionUpdate(ctx, acp.SessionNotification{SessionId: sid, Update: u})
			}
			send(acp.SessionUpdate{UserMessageChunk: &acp.SessionUpdateUserMessageChunk{
				SessionUpdate: "user_message_chunk", Content: acp.TextBlock("第一"),
			}})
			send(acp.SessionUpdate{UserMessageChunk: &acp.SessionUpdateUserMessageChunk{
				SessionUpdate: "user_message_chunk", Content: acp.TextBlock("问"),
			}})
			send(acp.SessionUpdate{AgentThoughtChunk: &acp.SessionUpdateAgentThoughtChunk{
				SessionUpdate: "agent_thought_chunk", Content: acp.TextBlock("思"),
			}})
			send(acp.SessionUpdate{AgentThoughtChunk: &acp.SessionUpdateAgentThoughtChunk{
				SessionUpdate: "agent_thought_chunk", Content: acp.TextBlock("考"),
			}})
			send(acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk", Content: acp.TextBlock("第一"),
			}})
			send(acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk", Content: acp.TextBlock("答"),
			}})
			send(acp.SessionUpdate{UserMessageChunk: &acp.SessionUpdateUserMessageChunk{
				SessionUpdate: "user_message_chunk", Content: acp.TextBlock("第二问"),
			}})
			send(acp.SessionUpdate{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk", Content: acp.TextBlock("第二答"),
			}})
		},
	}
	dial, _ := pipeDial(fa)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake", Enabled: true,
	}, acpclient.Options{Dial: dial})
	defer func() { _ = cli.Close(context.Background()) }()

	if _, err := cli.OpenSession(t.Context(), "r-hist", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}

	// 最新一页限制 2 条：只返回第二轮的问答，并给出 Oldest 供继续向前翻页。
	page1, err := cli.ListHistory("r-hist", 0, 2)
	if err != nil || len(page1.Updates) != 2 || page1.Oldest <= 1 {
		t.Fatalf("第一页历史不符合预期：err=%v len=%d oldest=%d", err, len(page1.Updates), page1.Oldest)
	}
	u2, ok := page1.Updates[0].(protocol.UserMessageChunk)
	if !ok || u2.Content.Text != "第二问" || u2.Seq != page1.Oldest {
		t.Fatalf("第二轮用户消息异常：%+v", page1.Updates[0])
	}

	// 大纲接口在 Oldest 之前能查到第一轮合并后的提问与回复摘要。
	outline, err := cli.ListUserMessages("r-hist", page1.Oldest)
	if err != nil || len(outline.Messages) != 1 ||
		outline.Messages[0].Text != "第一问" || outline.Messages[0].Reply != "第一答" {
		t.Fatalf("大纲摘要不符合预期：err=%v msgs=%+v", err, outline.Messages)
	}

	// 向前翻页取第一轮，相邻文本/思考分片应已合并为 3 条，且已到历史开头（Oldest=0）。
	page2, err := cli.ListHistory("r-hist", page1.Oldest, 10)
	if err != nil || len(page2.Updates) != 3 || page2.Oldest != 0 {
		t.Fatalf("第二页历史不符合预期：err=%v len=%d oldest=%d", err, len(page2.Updates), page2.Oldest)
	}
	u1, ok1 := page2.Updates[0].(protocol.UserMessageChunk)
	th1, ok2 := page2.Updates[1].(protocol.AgentThoughtChunk)
	a1, ok3 := page2.Updates[2].(protocol.AgentMessageChunk)
	if !ok1 || u1.Content.Text != "第一问" || !ok2 || th1.Content.Text != "思考" ||
		!ok3 || a1.Content.Text != "第一答" {
		t.Fatalf("合并后的第一轮内容异常：%+v", page2.Updates)
	}
	if u1.Seq != outline.Messages[0].Seq {
		t.Fatalf("用户消息序号与大纲不一致：hist=%d outline=%d", u1.Seq, outline.Messages[0].Seq)
	}
}

func sendAgentText(
	ctx context.Context, conn *acp.AgentSideConnection, sid acp.SessionId, text string,
) {
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: sid,
		Update: acp.SessionUpdate{
			AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk", Content: acp.TextBlock(text),
			},
		},
	})
}

func sendUserText(
	ctx context.Context, conn *acp.AgentSideConnection, sid acp.SessionId, text string,
) {
	_ = conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: sid,
		Update: acp.SessionUpdate{
			UserMessageChunk: &acp.SessionUpdateUserMessageChunk{
				SessionUpdate: "user_message_chunk", Content: acp.TextBlock(text),
			},
		},
	})
}

func TestClientMidStreamOpenKeepsMergedHistoryAndOutline(t *testing.T) {
	t.Parallel()
	firstDelivered := make(chan struct{})
	releaseSecond := make(chan struct{})
	doneCh := make(chan struct{})
	var fa *fakeAgent
	fa = &fakeAgent{
		promptHook: func(ctx context.Context, _ string) (acp.PromptResponse, error, bool) {
			fa.mu.Lock()
			conn := fa.conn
			fa.mu.Unlock()
			sendAgentText(ctx, conn, "s-1", "前半段")
			select {
			case <-releaseSecond:
			case <-ctx.Done():
				return acp.PromptResponse{}, ctx.Err(), true
			}
			sendAgentText(ctx, conn, "s-1", "后半段")
			return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil, true
		},
	}
	dial, _ := pipeDial(fa)
	markFirst := sync.OnceFunc(func() { close(firstDelivered) })
	markDone := sync.OnceFunc(func() { close(doneCh) })
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake", Enabled: true,
	}, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			if u, ok := n.Update.(protocol.AgentMessageChunk); ok && u.Content.Text == "前半段" {
				markFirst()
			}
			if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
				markDone()
			}
		},
	})
	defer func() { _ = cli.Close(context.Background()) }()

	cwd := t.TempDir()
	created, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("你好")},
	}); err != nil {
		t.Fatal(err)
	}
	<-firstDelivered
	// 模拟流式回复中途切走再切回：OpenSession 会固化当前缓冲，但不应拆碎最终历史与大纲摘要。
	opened, err := cli.OpenSession(t.Context(), created.SessionID, cwd, "")
	if err != nil {
		t.Fatal(err)
	}
	mid, err := cli.ListHistory(created.SessionID, opened.LastSeq+1, 10)
	if err != nil || len(mid.Updates) != 2 {
		t.Fatalf("中途重开边界历史异常：err=%v updates=%+v", err, mid.Updates)
	}
	close(releaseSecond)
	<-doneCh

	outline, err := cli.ListUserMessages(created.SessionID, 0)
	if err != nil || len(outline.Messages) != 1 || outline.Messages[0].Reply != "前半段后半段" {
		t.Fatalf("流式重开后大纲回复被截断：err=%v msgs=%+v", err, outline.Messages)
	}
	page, err := cli.ListHistory(created.SessionID, 0, 2)
	if err != nil || len(page.Updates) != 2 || page.Oldest != 0 {
		t.Fatalf("流式重开后分页被拆碎：err=%v len=%d oldest=%d", err, len(page.Updates), page.Oldest)
	}
	if a, ok := page.Updates[1].(protocol.AgentMessageChunk); !ok || a.Content.Text != "前半段后半段" {
		t.Fatalf("流式重开后回复文本未合并：%+v", page.Updates[1])
	}
}

func TestClientCompactionSeparatesAgentMessages(t *testing.T) {
	t.Parallel()
	fa := &fakeAgent{
		loadHook: func(ctx context.Context, conn *acp.AgentSideConnection, sid acp.SessionId) {
			sendCompaction := func(status acp.CompactionStatus) {
				_ = conn.SessionUpdate(ctx, acp.SessionNotification{
					SessionId: sid,
					Update: acp.SessionUpdate{CompactionUpdate: &acp.SessionCompactionUpdate{
						SessionUpdate: "compaction_update", CompactionId: "cmp-1", Status: status,
					}},
				})
			}
			sendUserText(ctx, conn, sid, "前半问")
			sendUserText(ctx, conn, sid, "后半问")
			// 压缩进行中 → 插入回复 → 压缩完成：前后回复不应因压缩条目后移而跨压缩合并。
			sendAgentText(ctx, conn, sid, "压缩前")
			sendCompaction(acp.CompactionStatusInProgress)
			sendAgentText(ctx, conn, sid, "压缩后")
			sendCompaction(acp.CompactionStatusCompleted)
		},
	}
	dial, _ := pipeDial(fa)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake", Enabled: true,
	}, acpclient.Options{Dial: dial})
	defer func() { _ = cli.Close(context.Background()) }()

	if _, err := cli.OpenSession(t.Context(), "r-split", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	outline, err := cli.ListUserMessages("r-split", 0)
	if err != nil || len(outline.Messages) != 1 || outline.Messages[0].Text != "前半问后半问" {
		t.Fatalf("合并用户消息大纲异常：err=%v msgs=%+v", err, outline.Messages)
	}
	// 模拟 retryRun：用 Before: seq+1, Limit: 1 取回完整用户消息。
	uSeq := outline.Messages[0].Seq
	retryPage, err := cli.ListHistory("r-split", uSeq+1, 1)
	if err != nil || len(retryPage.Updates) != 1 {
		t.Fatalf("按 uSeq+1 读取重试消息失败：err=%v updates=%+v", err, retryPage.Updates)
	}
	if u, ok := retryPage.Updates[0].(protocol.UserMessageChunk); !ok ||
		u.Seq != uSeq || u.Content.Text != "前半问后半问" {
		t.Fatalf("按 uSeq+1 读取重试消息异常：%+v", retryPage.Updates[0])
	}
	// 验证压缩前后的助手回复保持为两条独立消息，未被跨压缩合并。
	full, err := cli.ListHistory("r-split", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var replies []string
	for _, up := range full.Updates {
		if a, ok := up.(protocol.AgentMessageChunk); ok {
			replies = append(replies, a.Content.Text)
		}
	}
	if !slices.Equal(replies, []string{"压缩前", "压缩后"}) {
		t.Fatalf("压缩前后的助手回复被错误合并：replies=%v updates=%+v", replies, full.Updates)
	}
}

func sendPrePromptPrelude(
	ctx context.Context, conn *acp.AgentSideConnection, sid acp.SessionId,
) {
	updates := []acp.SessionUpdate{
		{AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
			SessionUpdate: "agent_message_chunk", Content: acp.TextBlock("pi v1.0 startup"),
		}},
		{AgentThoughtChunk: &acp.SessionUpdateAgentThoughtChunk{
			SessionUpdate: "agent_thought_chunk", Content: acp.TextBlock("boot thought"),
		}},
		{ToolCall: &acp.SessionUpdateToolCall{
			SessionUpdate: "tool_call", ToolCallId: "boot-tc", Title: "boot",
		}},
		{Notice: &acp.SessionUpdateNotice{
			SessionUpdate: "notice", Severity: acp.NoticeSeverityInfo, Title: "启动公告",
		}},
		{SessionInfoUpdate: &acp.SessionSessionInfoUpdate{
			SessionUpdate: "session_info_update", Title: acp.PatchSet("New Session"),
		}},
		{CompactionUpdate: &acp.SessionCompactionUpdate{
			SessionUpdate: "compaction_update", CompactionId: "boot-cmp",
			Status: acp.CompactionStatusInProgress,
		}},
		{UsageUpdate: &acp.SessionUsageUpdate{
			SessionUpdate: "usage_update", Used: 0, Size: 200000,
		}},
		{AvailableCommandsUpdate: &acp.SessionAvailableCommandsUpdate{
			SessionUpdate: "available_commands_update",
			AvailableCommands: []acp.AvailableCommand{
				{Name: "compact", Description: "压缩上下文"},
			},
		}},
	}
	for _, u := range updates {
		_ = conn.SessionUpdate(ctx, acp.SessionNotification{SessionId: sid, Update: u})
	}
}

func TestACPClientIgnoresPrePromptContentUpdates(t *testing.T) {
	t.Parallel()
	fa := &fakeAgent{}
	dial, _ := pipeDial(fa)

	var mu sync.Mutex
	var notes []protocol.Notification
	touched := 0
	cmdsReady := make(chan struct{}, 1)
	turnDone := make(chan protocol.RunStateUpdate, 2)
	cli := acpclient.New(config.AgentConfig{
		ID: "fake", Name: "Fake", Command: "fake", Enabled: true,
	}, acpclient.Options{
		Dial: dial,
		OnNotify: func(n protocol.Notification) {
			mu.Lock()
			notes = append(notes, n)
			mu.Unlock()
			switch u := n.Update.(type) {
			case protocol.AvailableCommandsUpdate:
				select {
				case cmdsReady <- struct{}{}:
				default:
				}
			case protocol.RunStateUpdate:
				if !u.Running {
					turnDone <- u
				}
			}
		},
		OnSessionTouched: func(protocol.SessionInfo, bool) {
			mu.Lock()
			touched++
			mu.Unlock()
		},
	})
	defer func() { _ = cli.Close(context.Background()) }()

	ctx := t.Context()
	created, err := cli.NewSession(ctx, protocol.NewSessionRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("NewSession 失败：%v", err)
	}
	fa.mu.Lock()
	conn := fa.conn
	fa.mu.Unlock()
	sendPrePromptPrelude(ctx, conn, acp.SessionId(created.SessionID))
	select {
	case <-cmdsReady:
	case <-time.After(3 * time.Second):
		t.Fatal("等待空白会话准备态命令更新超时")
	}
	assertPrePromptDraftClean(t, cli, created.SessionID, &mu, &notes, &touched)
	assertFirstPromptDeliversReply(t, ctx, cli, created.SessionID, turnDone, &mu, &notes, &touched)
}

func assertFirstPromptDeliversReply(
	t *testing.T, ctx context.Context, cli *acpclient.Client, sid string,
	turnDone <-chan protocol.RunStateUpdate,
	mu *sync.Mutex, notes *[]protocol.Notification, touched *int,
) {
	t.Helper()
	if _, err := cli.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: sid, Prompt: []protocol.ContentBlock{protocol.Text("你好")},
	}); err != nil {
		t.Fatalf("SendPrompt 失败：%v", err)
	}
	select {
	case rs := <-turnDone:
		if rs.StopReason != protocol.StopEndTurn || rs.Error != "" {
			t.Fatalf("首轮运行结束状态异常：%+v", rs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待首轮结束超时")
	}
	mu.Lock()
	hasReply := slices.ContainsFunc(*notes, func(n protocol.Notification) bool {
		u, ok := n.Update.(protocol.AgentMessageChunk)
		return ok && u.Content.Text == "回复:你好"
	})
	gotTouched := *touched
	mu.Unlock()
	if !hasReply || gotTouched == 0 {
		t.Fatalf("首条消息后未正常接收回复或索引触达：hasReply=%v touched=%d",
			hasReply, gotTouched)
	}
}

func assertPrePromptDraftClean(
	t *testing.T, cli *acpclient.Client, sid string,
	mu *sync.Mutex, notes *[]protocol.Notification, touched *int,
) {
	t.Helper()
	mu.Lock()
	snapshot := slices.Clone(*notes)
	gotTouched := *touched
	mu.Unlock()
	var hasUsage, hasCmds bool
	for _, n := range snapshot {
		switch n.Update.(type) {
		case protocol.UsageUpdate:
			hasUsage = true
		case protocol.AvailableCommandsUpdate:
			hasCmds = true
		case protocol.AgentMessageChunk, protocol.AgentThoughtChunk, protocol.ToolCall,
			protocol.Notice, protocol.SessionInfoUpdate, protocol.CompactionUpdate:
			t.Fatalf("空白新会话未发消息前不应推送 %T：%#v", n.Update, n.Update)
		}
	}
	if !hasUsage || !hasCmds {
		t.Fatalf("空白新会话准备态元信息缺失：usage=%v cmds=%v", hasUsage, hasCmds)
	}
	if gotTouched != 0 {
		t.Fatalf("空白新会话未发消息前不应触达会话索引：touched=%d", gotTouched)
	}
	hist, err := cli.ListHistory(sid, 0, 10)
	if err != nil {
		t.Fatalf("ListHistory 失败：%v", err)
	}
	if len(hist.Updates) != 0 {
		t.Fatalf("空白新会话未发消息前历史应为空，实际：%+v", hist.Updates)
	}
}
