package ws_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/store"
	"github.com/gvenusleo/atlas/internal/ws"
)

type recorder struct {
	mu      sync.Mutex
	notes   []protocol.Notification
	ends    chan protocol.RunStateUpdate
	started chan protocol.RunStateUpdate
	got     chan protocol.Notification
}

func newRecorder() *recorder {
	return &recorder{
		ends:    make(chan protocol.RunStateUpdate, 32),
		started: make(chan protocol.RunStateUpdate, 32),
		got:     make(chan protocol.Notification, 128),
	}
}

func (r *recorder) Receive(n protocol.Notification) {
	r.mu.Lock()
	r.notes = append(r.notes, n)
	r.mu.Unlock()
	select {
	case r.got <- n:
	default:
	}
	if rs, ok := n.Update.(protocol.RunStateUpdate); ok {
		if rs.Running {
			r.started <- rs
		} else {
			r.ends <- rs
		}
	}
}

func (r *recorder) waitEnd(t *testing.T) protocol.RunStateUpdate {
	t.Helper()
	select {
	case rs := <-r.ends:
		return rs
	case <-time.After(5 * time.Second):
		t.Fatal("等待一轮结束超时")
		return protocol.RunStateUpdate{}
	}
}

func (r *recorder) waitStart(t *testing.T) protocol.RunStateUpdate {
	t.Helper()
	select {
	case rs := <-r.started:
		return rs
	case <-time.After(5 * time.Second):
		t.Fatal("等待一轮开始超时")
		return protocol.RunStateUpdate{}
	}
}

func (r *recorder) assistantText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	for _, n := range r.notes {
		if u, ok := n.Update.(protocol.AgentMessageChunk); ok {
			b.WriteString(u.Content.Text)
		}
	}
	return b.String()
}

func writeSSEText(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	delta, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 12, "output_tokens": 6, "total_tokens": 18},
			"output": []map[string]any{{
				"type":    "message",
				"role":    "assistant",
				"content": []map[string]any{{"type": "output_text", "text": text}},
			}},
		},
	})
	fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", delta, completed)
}

func setupStack(
	t *testing.T, handler http.HandlerFunc, opts ws.ServerOptions,
) (srv *ws.Server, wsURL string, h *hub.Hub, workDir string) {
	t.Helper()
	llmSrv := httptest.NewServer(handler)
	t.Cleanup(llmSrv.Close)

	home := t.TempDir()
	t.Setenv("HOME", home)
	atlasDir := filepath.Join(home, ".atlas")
	if err := os.MkdirAll(atlasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf(`{
		"default_model": "p/m1",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m1": {"context_window": 64000},
					"m2": {"context_window": 128000}
				}
			}
		}
	}`, llmSrv.URL)
	for name, body := range map[string]string{
		"settings.json": settings,
		"auth.json":     `{"p":"test-key"}`,
	} {
		if err := os.WriteFile(filepath.Join(atlasDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(t.Context(), filepath.Join(atlasDir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h = hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	workDir = filepath.Join(home, "project")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if opts.DefaultCwd == nil {
		opts.DefaultCwd = func() string { return workDir }
	}
	srv = ws.NewServer(h.Connect, opts)
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
		_ = h.Close(ctx)
		_ = c.Close(ctx)
	})
	return srv, st.URLs[0], h, workDir
}

func waitUntil(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待条件超时: %s", desc)
}

func TestRoundTripConversationAndCoPilot(t *testing.T) {
	srv, wsURL, h, workDir := setupStack(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "远程回复内容")
	}, ws.ServerOptions{})

	remoteSub := newRecorder()
	cli, err := ws.Dial(t.Context(), wsURL, remoteSub, ws.ClientOptions{})
	if err != nil {
		t.Fatalf("连接服务端失败: %v", err)
	}
	defer cli.Close()

	waitUntil(t, "服务端记录在线客户端", func() bool { return srv.Status().Clients == 1 })

	created, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	if created.SessionID == "" || len(created.ConfigOptions) == 0 {
		t.Fatalf("新建会话返回缺少必要字段: %+v", created)
	}

	if _, err := cli.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("你好 Atlas")},
	}); err != nil {
		t.Fatalf("发送首条消息失败: %v", err)
	}
	if rs := remoteSub.waitEnd(t); rs.StopReason != protocol.StopEndTurn || rs.Error != "" {
		t.Fatalf("远端首轮结束状态异常: %+v", rs)
	}
	if got := remoteSub.assistantText(); got != "远程回复内容" {
		t.Fatalf("远端首轮回复文本不符: got %q", got)
	}

	// 会话落库后，同进程桌面订阅者打开同一会话，再由远端发起第二轮，验证双方实时同步收到推送。
	desktopSub := newRecorder()
	desktopSvc := h.Connect(desktopSub)
	if _, err := desktopSvc.OpenSession(
		t.Context(), protocol.OpenSessionRequest{SessionID: created.SessionID},
	); err != nil {
		t.Fatalf("桌面打开会话失败: %v", err)
	}
	if _, err := cli.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第二轮消息")},
	}); err != nil {
		t.Fatalf("发送第二轮消息失败: %v", err)
	}
	if rs := remoteSub.waitEnd(t); rs.StopReason != protocol.StopEndTurn || rs.Error != "" {
		t.Fatalf("远端第二轮结束状态异常: %+v", rs)
	}
	if rs := desktopSub.waitEnd(t); rs.StopReason != protocol.StopEndTurn {
		t.Fatalf("桌面同步结束状态异常: %+v", rs)
	}
	if got := desktopSub.assistantText(); got != "远程回复内容" {
		t.Fatalf("桌面同步回复文本不符: got %q", got)
	}

	// 验证其余协议方法：改名、列表、工作目录、配置切换、历史回放、大纲、Agent 列表与错误语义。
	if err := cli.RenameSession(t.Context(), protocol.RenameSessionRequest{
		SessionID: created.SessionID, Title: "移动端联调会话",
	}); err != nil {
		t.Fatalf("重命名会话失败: %v", err)
	}
	sessions, err := cli.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil || len(sessions.Sessions) != 1 || sessions.Sessions[0].Title != "移动端联调会话" {
		t.Fatalf("会话列表不符: err=%v sessions=%+v", err, sessions)
	}
	workspaces, err := cli.ListWorkspaces(t.Context())
	if err != nil || workspaces.Default != workDir || len(workspaces.Workspaces) == 0 {
		t.Fatalf("工作目录列表不符: err=%v workspaces=%+v", err, workspaces)
	}
	cfgResp, err := cli.SetConfigOption(t.Context(), protocol.SetConfigOptionRequest{
		SessionID: created.SessionID, ConfigID: protocol.ConfigModel, Value: "p/m2",
	})
	if err != nil || len(cfgResp.ConfigOptions) == 0 {
		t.Fatalf("切换配置失败: err=%v resp=%+v", err, cfgResp)
	}
	hist, err := cli.ListHistory(t.Context(), protocol.ListHistoryRequest{
		SessionID: created.SessionID, Limit: 50,
	})
	if err != nil || len(hist.Updates) == 0 || hist.Oldest == 0 {
		t.Fatalf("读取历史失败: err=%v hist=%+v", err, hist)
	}
	users, err := cli.ListUserMessages(t.Context(), protocol.ListUserMessagesRequest{
		SessionID: created.SessionID,
	})
	if err != nil || len(users.Messages) != 2 || users.Messages[0].Text != "你好 Atlas" {
		t.Fatalf("读取用户消息大纲失败: err=%v users=%+v", err, users)
	}
	agents, err := cli.ListAgents(t.Context(), protocol.ListAgentsRequest{})
	if err != nil || len(agents.Agents) == 0 {
		t.Fatalf("读取 Agent 列表失败: err=%v agents=%+v", err, agents)
	}

	// 未打开会话发送应映射回 protocol.ErrNotFound，桌面专属管理接口返回 ErrUnsupported。
	_, err = cli.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: "missing-session",
		Prompt:    []protocol.ContentBlock{protocol.Text("test")},
	})
	if !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("未订阅会话错误应为 ErrNotFound，实际: %v", err)
	}
	err = cli.ReloadAgents(t.Context(), protocol.ReloadAgentsRequest{})
	if !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("远端 ReloadAgents 应返回 ErrUnsupported，实际: %v", err)
	}
	if _, err = cli.TestAgent(t.Context(), protocol.TestAgentRequest{}); !errors.Is(
		err, protocol.ErrUnsupported,
	) {
		t.Fatalf("远端 TestAgent 应返回 ErrUnsupported，实际: %v", err)
	}

	closeReq := protocol.CloseSessionRequest{SessionID: created.SessionID}
	if err := cli.CloseSession(t.Context(), closeReq); err != nil {
		t.Fatalf("关闭会话失败: %v", err)
	}
	if err := desktopSvc.CloseSession(t.Context(), closeReq); err != nil {
		t.Fatalf("桌面关闭会话失败: %v", err)
	}
	delReq := protocol.DeleteSessionRequest{SessionID: created.SessionID}
	if err := cli.DeleteSession(t.Context(), delReq); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
}

func TestDisconnectCleansUpAndReconnectCatchup(t *testing.T) {
	inFlight := make(chan struct{})
	release := make(chan struct{})
	srv, wsURL, _, workDir := setupStack(t, func(w http.ResponseWriter, r *http.Request) {
		close(inFlight)
		<-release
		writeSSEText(w, "断连后完成的回复")
	}, ws.ServerOptions{})

	sub1 := newRecorder()
	cli1, err := ws.Dial(t.Context(), wsURL, sub1, ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	created, err := cli1.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli1.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("后台继续运行")},
	}); err != nil {
		t.Fatal(err)
	}
	sub1.waitStart(t)
	<-inFlight

	// 客户端中途断开，不应中止桌面端运行，且服务端应清理在线客户端计数。
	_ = cli1.Close()
	waitUntil(t, "断连后客户端计数归零", func() bool { return srv.Status().Clients == 0 })

	close(release)

	// 重新连入并打开会话，通过 OpenSession + ListHistory 补齐离期间产出的完整回复。
	sub2 := newRecorder()
	cli2, err := ws.Dial(t.Context(), wsURL, sub2, ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer cli2.Close()

	waitUntil(t, "远端重连后可见已落库回复", func() bool {
		openResp, err := cli2.OpenSession(
			t.Context(), protocol.OpenSessionRequest{SessionID: created.SessionID},
		)
		if err != nil || openResp.State.Run.Running {
			return false
		}
		hist, err := cli2.ListHistory(t.Context(), protocol.ListHistoryRequest{
			SessionID: created.SessionID, Limit: 50,
		})
		if err != nil {
			return false
		}
		for _, u := range hist.Updates {
			if saved, ok := u.(protocol.AssistantMessageSaved); ok {
				for _, inner := range saved.Updates {
					msg, ok := inner.(protocol.AgentMessageChunk)
					if ok && msg.Content.Text == "断连后完成的回复" {
						return true
					}
				}
			}
		}
		return false
	})
}

// stubService 仅用于验证 ws 层的全量 Update 编解码、鉴权与慢客户端 4001 断流边界。
type stubService struct {
	protocol.Service
	history []protocol.Update
	closed  chan struct{}
}

func (s *stubService) ListHistory(
	_ context.Context, _ protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	return protocol.ListHistoryResponse{Updates: s.history, Oldest: 1}, nil
}

func (s *stubService) Close() error {
	select {
	case <-s.closed:
	default:
		close(s.closed)
	}
	return nil
}

func TestSlowConsumerDisconnectedWith4001(t *testing.T) {
	t.Parallel()

	subCh := make(chan protocol.Subscriber, 1)
	closedCh := make(chan struct{})
	srv := ws.NewServer(func(sub protocol.Subscriber) protocol.Service {
		subCh <- sub
		return &stubService{closed: closedCh}
	}, ws.ServerOptions{QueueSize: 2, PingInterval: time.Minute})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + ws.Path
	raw, _, err := websocket.Dial(t.Context(), wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.CloseNow()

	sub := <-subCh
	// 推送超过队列容量的通知，触发服务端以 4001 主动断开且绝不阻塞 Receive。
	donePush := make(chan struct{})
	go func() {
		for i := range 64 {
			sub.Receive(protocol.Notification{
				SessionID: "s1",
				Update:    protocol.Notice{Severity: "info", Title: fmt.Sprintf("n-%d", i)},
			})
		}
		close(donePush)
	}()
	select {
	case <-donePush:
	case <-time.After(2 * time.Second):
		t.Fatal("慢客户端导致 Subscriber.Receive 阻塞")
	}

	var closeErr error
	for {
		_, _, err := raw.Read(t.Context())
		if err != nil {
			closeErr = err
			break
		}
	}
	if code := websocket.CloseStatus(closeErr); code != ws.CloseSlowConsumer {
		t.Fatalf("期望关闭码 %d，实际 %d (err=%v)", ws.CloseSlowConsumer, code, closeErr)
	}
	select {
	case <-closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("断连后未释放后端连接")
	}
}

func TestAllUpdateTypesAndAuthHook(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	allUpdates := []protocol.Update{
		protocol.UserMessageChunk{
			MessageID: "u1", Content: protocol.Text("hi"), Seq: 1, At: now, Skill: "s",
		},
		protocol.AgentMessageChunk{MessageID: "a1", Content: protocol.Text("ok"), At: now},
		protocol.AgentThoughtChunk{MessageID: "a1", Content: protocol.Text("hmm")},
		protocol.AssistantMessageSaved{
			MessageID: "a1",
			Updates: []protocol.Update{
				protocol.AgentThoughtChunk{MessageID: "a1", Content: protocol.Text("hmm")},
				protocol.AgentMessageChunk{MessageID: "a1", Content: protocol.Text("ok"), At: now},
			},
		},
		protocol.ToolCall{
			ToolCallID: "t1", Name: "edit", Title: "编辑", Kind: protocol.ToolEdit,
			Status: protocol.ToolInProgress, RawInput: jsontext.Value(`{"a":1}`),
			Locations: []protocol.ToolLocation{{Path: "a.go", Line: 3}},
			MessageID: "a1",
		},
		protocol.ToolCallUpdate{
			ToolCallID: "t1", Status: protocol.ToolCompleted, InputDelta: "}",
			Content: []protocol.ToolCallContent{{
				Type: protocol.ToolContentDiff,
				Diff: &protocol.ToolCallDiff{Path: "a.go", OldText: new("old"), NewText: "new"},
			}},
			RawOutput: jsontext.Value(`{"starts":[1]}`),
		},
		protocol.UsageUpdate{Usage: protocol.Usage{
			Used: 100, ContextWindow: 1000, Reserved: 50,
			Segments: []protocol.ContextSegment{{
				Kind: protocol.ContextSegmentMessages, Tokens: 100,
			}},
		}},
		protocol.CompactionUpdate{
			CompactionID: "c1", Status: protocol.CompactionCompleted, Summary: "摘要",
		},
		protocol.Notice{Severity: "warning", Title: "提示"},
		protocol.SessionInfoUpdate{Title: "新标题"},
		protocol.ConfigOptionUpdate{ConfigOptions: []protocol.ConfigOption{{
			ID: protocol.ConfigModel, Name: "模型", CurrentValue: "p/m",
		}}},
		protocol.RunStateUpdate{
			Version: 2, Running: false, RunID: 1, Kind: protocol.RunConversation,
			StopReason: protocol.StopEndTurn,
		},
		protocol.PromptQueueUpdate{PromptQueue: protocol.PromptQueue{
			Version: 1,
			Items: []protocol.QueuedPrompt{{
				ID: 1, Version: 1, Delivery: protocol.PromptNextTurn,
				Prompt: []protocol.ContentBlock{protocol.Text("next")},
			}},
		}},
		protocol.RequestRetryUpdate{
			MessageID: "a1", Attempt: 1, Max: 3, Delay: time.Second, Error: "503",
		},
		protocol.PlanUpdate{Plan: protocol.PlanState{
			ID: "p1", Title: "计划",
			Entries: []protocol.PlanEntry{{Content: "step", Status: protocol.PlanInProgress}},
		}},
		protocol.AvailableCommandsUpdate{Commands: []protocol.Command{{
			Name: "compact", Description: "压缩",
		}}},
		protocol.AgentStateUpdate{
			AgentID: "claude", Status: protocol.AgentReady, Subscription: "Pro",
			Capabilities: &protocol.SessionCapabilities{Quota: true, Images: true},
		},
		protocol.SessionListUpdate{
			SessionID: "s1", Deleted: true,
		},
		protocol.SideChatUpdate{Gen: 2, Seq: 1, Cleared: true},
		protocol.SideChatUpdate{Gen: 2, Seq: 2, Update: protocol.RequestRetryUpdate{
			MessageID: "s1", Attempt: 1, Max: 2, Delay: 500 * time.Millisecond, Error: "503",
		}},
		protocol.SideChatUpdate{Gen: 2, Seq: 3, Update: protocol.AssistantMessageSaved{
			MessageID: "s1",
			Updates: []protocol.Update{
				protocol.AgentMessageChunk{MessageID: "s1", Content: protocol.Text("side"), At: now},
			},
		}},
		protocol.SubagentUpdate{
			Version: 5,
			Items: []protocol.SubagentSummary{{
				SessionID: "sub-1", Title: "排查迁移", Status: protocol.SubagentRunning,
				CurrentAction: "读取 schema.go", Requests: 2, DurationMS: 1200,
				StartedAt: now, UpdatedAt: now,
			}},
			Removed:        []string{"sub-old"},
			PendingCount:   1,
			AutoWakePaused: true,
		},
		protocol.SubagentResultChunk{
			MessageID: "m9", SessionID: "sub-1", Title: "排查迁移",
			Status: protocol.SubagentCompleted, Requests: 2, DurationMS: 1500,
			Content: "排查完成", Seq: 9, At: now,
		},
	}

	subCh := make(chan protocol.Subscriber, 1)
	srv := ws.NewServer(func(sub protocol.Subscriber) protocol.Service {
		subCh <- sub
		return &stubService{history: allUpdates, closed: make(chan struct{})}
	}, ws.ServerOptions{
		Authenticate: func(r *http.Request) error {
			if r.Header.Get("Authorization") != "Bearer ok" {
				return errors.New("unauthorized")
			}
			return nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + ws.Path

	// 未携带凭据应被 Authenticate 钩子拒绝。
	if _, err := ws.Dial(t.Context(), wsURL, nil, ws.ClientOptions{}); err == nil {
		t.Fatal("未鉴权连接应当被拒绝")
	}

	rec := newRecorder()
	cli, err := ws.Dial(t.Context(), wsURL, rec, ws.ClientOptions{
		DialOptions: &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": {"Bearer ok"}},
		},
	})
	if err != nil {
		t.Fatalf("鉴权通过后连接失败: %v", err)
	}
	defer cli.Close()

	// 校验 ListHistory 完整往返全部 17 种 Update。
	hist, err := cli.ListHistory(
		t.Context(), protocol.ListHistoryRequest{SessionID: "s1", Limit: 50},
	)
	if err != nil {
		t.Fatalf("ListHistory 失败: %v", err)
	}
	if !reflect.DeepEqual(hist.Updates, allUpdates) {
		t.Fatalf("ListHistory 编解码往返不一致:\ngot:  %#v\nwant: %#v", hist.Updates, allUpdates)
	}

	// 校验实时推送完整往返全部 17 种 Update。
	sub := <-subCh
	for i, u := range allUpdates {
		sub.Receive(protocol.Notification{SessionID: "s1", Epoch: 1, Seq: int64(i + 1), Update: u})
	}
	got := make([]protocol.Update, 0, len(allUpdates))
	for range allUpdates {
		select {
		case n := <-rec.got:
			got = append(got, n.Update)
		case <-time.After(3 * time.Second):
			t.Fatalf("等待推送超时，已收 %d/%d", len(got), len(allUpdates))
		}
	}
	if !reflect.DeepEqual(got, allUpdates) {
		t.Fatalf("实时推送编解码往返不一致:\ngot:  %#v\nwant: %#v", got, allUpdates)
	}

	// 校验 URL 规范化。
	for _, tc := range []struct {
		in, want string
		bad      bool
	}{
		{"127.0.0.1:9527", "ws://127.0.0.1:9527/ws", false},
		{"wss://atlas.example.com", "wss://atlas.example.com/ws", false},
		{"http://127.0.0.1:9527", "", true},
		{"", "", true},
	} {
		u, err := ws.NormalizeURL(tc.in)
		if (err != nil) != tc.bad || u != tc.want {
			t.Errorf(
				"NormalizeURL(%q) = (%q, %v), want (%q, bad=%v)",
				tc.in, u, err, tc.want, tc.bad,
			)
		}
	}
}

func TestTLSPinningPairingAuthAndImmediateRevocation(t *testing.T) {
	t.Parallel()
	secDir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(secDir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: secDir})
	auth, err := ws.OpenAuthStore(secDir)
	if err != nil {
		t.Fatalf("打开授权存储失败：%v", err)
	}
	srv := ws.NewServer(h.Connect, ws.ServerOptions{
		CertDir: secDir,
		Auth:    auth,
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动 TLS ws.Server 失败：%v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close(context.Background())
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})

	if !st.TLS || len(st.URLs) == 0 || !strings.HasPrefix(st.URLs[0], "wss://") {
		t.Fatalf("期望启用 TLS 且返回 wss:// 地址，实际：%#v", st)
	}
	if len(st.Fingerprint) != 64 {
		t.Fatalf("期望 64 位 SHA-256 证书指纹，实际：%q", st.Fingerprint)
	}
	wsURL := st.URLs[0]

	// 1. 重启同目录服务应复用已持久化的自签名证书，指纹保持一致。
	st2, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("重启 TLS ws.Server 失败：%v", err)
	}
	if st2.Fingerprint != st.Fingerprint {
		t.Fatalf("重启后证书指纹变化：%q != %q", st2.Fingerprint, st.Fingerprint)
	}
	wsURL = st2.URLs[0]

	// 2. 缺少令牌应返回 ErrUnauthorized；错误证书指纹应返回 ErrFingerprintMismatch；
	// 明文 ws:// 携带指纹应拒绝降级。
	if _, err := ws.Dial(t.Context(), wsURL, nil, ws.ClientOptions{
		Fingerprint: st2.Fingerprint,
	}); !errors.Is(err, ws.ErrUnauthorized) {
		t.Fatalf("无令牌建连期望 ErrUnauthorized，实际：%v", err)
	}
	wrongFP := strings.Repeat("0", 64)
	if _, err := ws.Dial(t.Context(), wsURL, nil, ws.ClientOptions{
		Fingerprint: wrongFP,
		Token:       "any",
	}); !errors.Is(err, ws.ErrFingerprintMismatch) {
		t.Fatalf("错误指纹建连期望 ErrFingerprintMismatch，实际：%v", err)
	}
	plainURL := "ws://" + strings.TrimPrefix(wsURL, "wss://")
	if _, err := ws.Dial(t.Context(), plainURL, nil, ws.ClientOptions{
		Fingerprint: st2.Fingerprint,
	}); err == nil {
		t.Fatal("明文 ws:// 携带指纹时不应允许连接")
	}

	// 3. 过期配对码必须拒绝。
	expired, err := auth.CreatePairing(-time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Pair(t.Context(), wsURL, st2.Fingerprint, expired.Code, "旧手机"); !errors.Is(
		err, ws.ErrUnauthorized,
	) {
		t.Fatalf("过期配对码期望 ErrUnauthorized，实际：%v", err)
	}

	// 4. 正常生成一次性配对码、往返解析 URI 并经钉扎 TLS 交换令牌；重放同一配对码须失败。
	pairing, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.ParsePairingURI(ws.BuildPairingURI(plainURL, "", pairing.Code)); err == nil {
		t.Fatal("明文 ws:// 配对码应被 ParsePairingURI 拒绝")
	}
	if _, err := ws.ParsePairingURI(ws.BuildPairingURI(wsURL, "", pairing.Code)); err == nil {
		t.Fatal("缺少证书指纹的 wss:// 配对码应被 ParsePairingURI 拒绝")
	}
	uri := ws.BuildPairingURI(wsURL, st2.Fingerprint, pairing.Code)
	payload, err := ws.ParsePairingURI(uri)
	if err != nil {
		t.Fatalf("解析配对码失败：%v", err)
	}
	if _, err := ws.Pair(t.Context(), payload.URL, wrongFP, payload.Code, "手机"); !errors.Is(
		err, ws.ErrFingerprintMismatch,
	) {
		t.Fatalf("配对错误指纹期望 ErrFingerprintMismatch，实际：%v", err)
	}
	pairResp, err := ws.Pair(t.Context(), payload.URL, payload.Fingerprint, payload.Code, "我的 iPhone")
	if err != nil {
		t.Fatalf("配对换取令牌失败：%v", err)
	}
	if pairResp.DeviceID == "" || pairResp.Token == "" {
		t.Fatalf("配对响应缺少设备 ID 或令牌：%#v", pairResp)
	}
	if _, err := ws.Pair(t.Context(), payload.URL, payload.Fingerprint, payload.Code, "重放"); !errors.Is(
		err, ws.ErrUnauthorized,
	) {
		t.Fatalf("重复使用一次性配对码期望 ErrUnauthorized，实际：%v", err)
	}

	// 5. 核对桌面端落盘文件不含明文令牌，且重启加载后仍保留该设备。
	rawDevices, err := os.ReadFile(filepath.Join(secDir, "remote-devices.json"))
	if err != nil {
		t.Fatalf("读取 remote-devices.json 失败：%v", err)
	}
	if strings.Contains(string(rawDevices), pairResp.Token) {
		t.Fatal("桌面端持久化文件不得包含明文 Bearer 令牌")
	}
	reloaded, err := ws.OpenAuthStore(secDir)
	if err != nil || len(reloaded.ListDevices()) != 1 {
		t.Fatalf("重读设备列表异常：%v（%d）", err, len(reloaded.ListDevices()))
	}

	// 6. 使用钉扎指纹 + Bearer 令牌建连成功，并验证即时撤销会以 4003 踢下线且阻止重连。
	cli, err := ws.Dial(t.Context(), payload.URL, nil, ws.ClientOptions{
		Fingerprint: payload.Fingerprint,
		Token:       pairResp.Token,
	})
	if err != nil {
		t.Fatalf("鉴权建连失败：%v", err)
	}
	defer cli.Close()
	if _, err := cli.ListSessions(t.Context(), protocol.ListSessionsRequest{}); err != nil {
		t.Fatalf("已鉴权调用 ListSessions 失败：%v", err)
	}
	waitUntil(t, "在线设备计数更新", func() bool {
		return srv.Status().OnlineDevices[pairResp.DeviceID] == 1
	})

	if err := srv.RevokeDevice(pairResp.DeviceID); err != nil {
		t.Fatalf("撤销设备失败：%v", err)
	}
	select {
	case <-cli.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("撤销设备后在线连接未被即时断开")
	}
	if !errors.Is(cli.Err(), ws.ErrUnauthorized) {
		t.Fatalf("撤销断开期望 ErrUnauthorized，实际：%v", cli.Err())
	}
	if _, err := ws.Dial(t.Context(), payload.URL, nil, ws.ClientOptions{
		Fingerprint: payload.Fingerprint,
		Token:       pairResp.Token,
	}); !errors.Is(err, ws.ErrUnauthorized) {
		t.Fatalf("撤销后重连期望 ErrUnauthorized，实际：%v", err)
	}

	// 7. 连续输错配对码达到上限（10 次）应自动作废当前配对码，即使随后提交正确码也须拒绝。
	limited, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if _, _, err := auth.ExchangePairing("wrong-code", "恶意设备"); !errors.Is(
			err, ws.ErrUnauthorized,
		) {
			t.Fatalf("错误配对码期望 ErrUnauthorized，实际：%v", err)
		}
	}
	if _, active := auth.ActivePairing(); active {
		t.Fatal("连续 10 次失败后当前配对码应自动作废")
	}
	if _, _, err := auth.ExchangePairing(limited.Code, "正常设备"); !errors.Is(
		err, ws.ErrUnauthorized,
	) {
		t.Fatalf("已因连续失败作废的配对码不应再通过校验，实际：%v", err)
	}

	// 8. 配对码到期时应通过 OnChange 主动通知上层自动收起过期二维码。
	expiredCh := make(chan struct{}, 2)
	off := auth.OnChange(func() {
		if _, active := auth.ActivePairing(); !active {
			select {
			case expiredCh <- struct{}{}:
			default:
			}
		}
	})
	defer off()
	if _, err := auth.CreatePairing(30 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	select {
	case <-expiredCh:
	case <-time.After(2 * time.Second):
		t.Fatal("等待配对码到期自动通知超时")
	}

	// 9. remote-devices.json 损坏时 OpenAuthStore 应改名备份并以空列表继续，不阻断桌面启动。
	corruptDir := t.TempDir()
	corruptPath := filepath.Join(corruptDir, "remote-devices.json")
	if err := os.WriteFile(corruptPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, err := ws.OpenAuthStore(corruptDir)
	if err != nil {
		t.Fatalf("损坏的 remote-devices.json 不应阻断 OpenAuthStore：%v", err)
	}
	if len(recovered.ListDevices()) != 0 {
		t.Fatalf("损坏恢复后设备列表应为空，实际 %d", len(recovered.ListDevices()))
	}
	backups, err := filepath.Glob(filepath.Join(corruptDir, "remote-devices.json.corrupt-*"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("期望生成 1 份损坏备份文件，实际 %v（%v）", backups, err)
	}
}

func TestServerReachableURLsPreferPhysicalLAN(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	auth, err := ws.OpenAuthStore(dir)
	if err != nil {
		t.Fatalf("初始化授权存储失败：%v", err)
	}
	srv := ws.NewServer(func(protocol.Subscriber) protocol.Service { return nil }, ws.ServerOptions{
		CertDir: dir,
		Auth:    auth,
	})
	st, err := srv.Start("0.0.0.0:0")
	if err != nil {
		t.Fatalf("启动局域网 TLS 服务失败：%v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})
	if len(st.URLs) == 0 {
		t.Fatal("启动后应至少返回一个可达连接地址")
	}

	// 1. 可达地址列表中不得混入代理 Fake-IP（198.18.0.0/15）。
	for _, raw := range st.URLs {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("非法连接地址 %q：%v", raw, err)
		}
		ip := net.ParseIP(u.Hostname()).To4()
		if ip != nil && ip[0] == 198 && (ip[1]&0xfe) == 18 {
			t.Fatalf("可达地址列表混入了代理 Fake-IP：%v", st.URLs)
		}
	}

	// 2. 若本机存在非虚拟物理默认路由 IPv4，主地址 URLs[0] 必须优先选择该地址而非虚拟网桥。
	if wantIP := probePhysicalDefaultIPv4(); wantIP != "" {
		u0, err := url.Parse(st.URLs[0])
		if err != nil {
			t.Fatalf("解析主地址失败：%v", err)
		}
		if u0.Hostname() != wantIP {
			t.Fatalf("主地址期望优先选择物理默认路由 %s，实际为 %s（全部候选：%v）",
				wantIP, u0.Hostname(), st.URLs)
		}
	}

	// 3. 主地址 URLs[0] 应能通过钉扎 TLS 完成真实配对。
	pairing, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := ws.Pair(t.Context(), st.URLs[0], st.Fingerprint, pairing.Code, "局域网测试机")
	if err != nil {
		t.Fatalf("经主地址 %s 配对失败：%v", st.URLs[0], err)
	}
	if resp.Token == "" {
		t.Fatal("配对响应缺少令牌")
	}
}

type blockingListService struct {
	protocol.Service
	started  chan struct{}
	canceled chan struct{}
}

func (b *blockingListService) ListSessions(
	ctx context.Context, _ protocol.ListSessionsRequest,
) (protocol.ListSessionsResponse, error) {
	close(b.started)
	<-ctx.Done()
	close(b.canceled)
	return protocol.ListSessionsResponse{}, ctx.Err()
}

func TestDisconnectCancelsInFlightRPC(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	canceled := make(chan struct{})
	srv := ws.NewServer(func(protocol.Subscriber) protocol.Service {
		return &blockingListService{started: started, canceled: canceled}
	}, ws.ServerOptions{})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})

	cli, err := ws.Dial(t.Context(), st.URLs[0], nil, ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = cli.ListSessions(context.Background(), protocol.ListSessionsRequest{})
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("等待阻塞 RPC 进入服务端超时")
	}

	// 客户端断开连接后，服务端应立即取消在途 RPC 的 context，而非卡死在 reqWG.Wait()。
	_ = cli.Close()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("客户端断连后服务端未取消在途 RPC 的 context")
	}
}

func probePhysicalDefaultIPv4() string {
	conn, err := net.Dial("udp4", "1.1.1.1:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return ""
	}
	ip := addr.IP.To4()
	if ip == nil || !ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		(ip[0] == 198 && (ip[1]&0xfe) == 18) {
		return ""
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	virtualPrefixes := []string{
		"bridge", "br-", "docker", "podman", "cni", "flannel", "cali", "weave",
		"veth", "virbr", "vmnet", "vmenet", "vboxnet", "vethernet",
		"utun", "tun", "tap", "wg", "tailscale", "zt", "nordlynx",
		"awdl", "llw", "anpi", "ap", "gif", "stf",
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 ||
			iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		isVirtual := false
		for _, prefix := range virtualPrefixes {
			if strings.HasPrefix(name, prefix) {
				isVirtual = true
				break
			}
		}
		if isVirtual {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ip.Equal(ipNet.IP) {
				return ip.String()
			}
		}
	}
	return ""
}

func TestSideChatRoundTrip(t *testing.T) {
	cancelStarted := make(chan struct{}, 2)
	_, wsURL, _, workDir := setupStack(t, func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		switch {
		case strings.Contains(body, "远端取消旁白"):
			cancelStarted <- struct{}{}
			<-r.Context().Done()
		case strings.Contains(body, "【只读旁白说明】"):
			writeSSEText(w, "远端旁白答复")
		default:
			writeSSEText(w, "远端主答复")
		}
	}, ws.ServerOptions{})

	recA := newRecorder()
	cliA, err := ws.Dial(t.Context(), wsURL, recA, ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cliA.Close() })

	created, err := cliA.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatal(err)
	}
	if !created.State.Capabilities.SideChat {
		t.Fatal("经 ws 返回的内置会话应支持 SideChat")
	}

	// 先发一轮主消息让会话落库，随后发旁白，确保另一连接可通过 OpenSession 打开并同步旁白快照。
	if _, err := cliA.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("远端主问题")},
	}); err != nil {
		t.Fatal(err)
	}
	if end := recA.waitEnd(t); end.Error != "" {
		t.Fatalf("远端主对话失败：%s", end.Error)
	}

	sideResp, err := cliA.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("经 ws 旁白提问")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sideResp.Run.Running || sideResp.Run.RunID == 0 {
		t.Fatalf("经 ws SendSidePrompt 应返回运行态：%+v", sideResp.Run)
	}
	waitSideDone := func(r *recorder) protocol.RunStateUpdate {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case n := <-r.got:
				if su, ok := n.Update.(protocol.SideChatUpdate); ok {
					if rs, ok := su.Update.(protocol.RunStateUpdate); ok && !rs.Running {
						return rs
					}
				}
			case <-deadline:
				t.Fatal("等待远端旁白结束通知超时")
				return protocol.RunStateUpdate{}
			}
		}
	}
	if end := waitSideDone(recA); end.Error != "" || end.StopReason != protocol.StopEndTurn {
		t.Fatalf("远端旁白终态应为 StopEndTurn，实际：%+v", end)
	}

	// 第二个远程连接打开同一会话时，应通过 wireOpenSessionResponse 收到完整旁白快照与水位。
	recB := newRecorder()
	cliB, err := ws.Dial(t.Context(), wsURL, recB, ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cliB.Close() })
	opened, err := cliB.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if opened.State.SideChat.Seq == 0 {
		t.Fatalf("OpenSession 应携带非零旁白序号水位：%+v", opened.State.SideChat)
	}
	foundReply := false
	for _, u := range opened.State.SideChat.Updates {
		if saved, ok := u.(protocol.AssistantMessageSaved); ok {
			for _, sub := range saved.Updates {
				if msg, ok := sub.(protocol.AgentMessageChunk); ok && msg.Content.Text == "远端旁白答复" {
					foundReply = true
				}
			}
		}
	}
	if !foundReply {
		t.Fatalf("第二远程连接 OpenSession 未还原旁白快照：%#v", opened.State.SideChat.Updates)
	}

	// 验证经 ws CancelSideTurn 取消在途旁白。
	if _, err := cliA.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("远端取消旁白")},
	}); err != nil {
		t.Fatal(err)
	}
	<-cancelStarted
	if err := cliA.CancelSideTurn(t.Context(), protocol.CancelSideTurnRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	if end := waitSideDone(recA); end.StopReason != protocol.StopCancelled {
		t.Fatalf("经 ws CancelSideTurn 应收到 StopCancelled，实际：%+v", end)
	}

	// 清空旁白应广播带递增 Gen 水位的 SideChatUpdate{Cleared: true} 给远端订阅者。
	if err := cliA.ClearSideChat(t.Context(), protocol.ClearSideChatRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case n := <-recB.got:
			if su, ok := n.Update.(protocol.SideChatUpdate); ok && su.Cleared {
				if su.Gen == 0 || su.Seq == 0 {
					t.Fatalf("清空广播应携带非零 Gen/Seq 水位：%+v", su)
				}
				return
			}
		case <-deadline:
			t.Fatal("等待远端旁白清空广播超时")
		}
	}
}

func TestSideChatRejectsNestedUpdate(t *testing.T) {
	nested := []protocol.Update{
		protocol.SideChatUpdate{
			Gen: 1, Seq: 1,
			Update: protocol.SideChatUpdate{Gen: 1, Seq: 2, Cleared: true},
		},
	}
	srv := ws.NewServer(func(protocol.Subscriber) protocol.Service {
		return &stubService{history: nested, closed: make(chan struct{})}
	}, ws.ServerOptions{})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + ws.Path

	cli, err := ws.Dial(t.Context(), wsURL, newRecorder(), ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if _, err := cli.ListHistory(t.Context(), protocol.ListHistoryRequest{
		SessionID: "s1", Limit: 10,
	}); err == nil {
		t.Fatal("嵌套 side_chat_update 应被线协议编解码拒绝")
	}
}

func TestWSSubagentRoundTripAndOnDemandSubscribe(t *testing.T) {
	releaseChild := make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseChild) })
	stopChildEntered := make(chan struct{}, 1)
	releaseStopChild := make(chan struct{})
	releaseStop := sync.OnceFunc(func() { close(releaseStopChild) })
	t.Cleanup(func() {
		release()
		releaseStop()
	})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		isChild := !strings.Contains(body, `"name":"subagent"`)
		if isChild {
			if strings.Contains(body, "远端可停任务") {
				select {
				case stopChildEntered <- struct{}{}:
				default:
				}
				select {
				case <-releaseStopChild:
					writeSSEText(w, "不应到达")
				case <-r.Context().Done():
				}
				return
			}
			select {
			case <-releaseChild:
				writeSSEText(w, "远端排查结论")
			case <-r.Context().Done():
			}
			return
		}
		switch {
		case strings.Contains(body, "测试远端停止"):
			if strings.Contains(body, "call_ws_stop") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发可停子任务")
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "WS可停任务", "prompt": "远端可停任务",
			})
			writeWSSubagentCall(w, "call_ws_stop", string(args))
		case strings.Contains(body, "远端排查结论"):
			writeSSEText(w, "主会话收到远端回报")
		case strings.Contains(body, "发起远端测试"):
			if strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发")
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "WS子任务", "prompt": "远端排查任务",
			})
			writeWSSubagentCall(w, "call_ws_sub", string(args))
		default:
			writeSSEText(w, "ok")
		}
	})

	_, wsURL, _, workDir := setupStack(t, handler, ws.ServerOptions{})
	rec := newRecorder()
	cli, err := ws.Dial(t.Context(), wsURL, rec, ws.ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	created, err := cli.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatal(err)
	}
	parentID := created.SessionID
	if _, err := cli.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: parentID,
		Prompt:    []protocol.ContentBlock{protocol.Text("发起远端测试")},
	}); err != nil {
		t.Fatal(err)
	}
	waitSessionEnd := func(targetID, label string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case n := <-rec.got:
				if rs, ok := n.Update.(protocol.RunStateUpdate); ok &&
					n.SessionID == targetID && !rs.Running {
					return
				}
			case <-deadline:
				t.Fatalf("等待 %s 结束超时", label)
			}
		}
	}
	waitSessionEnd(parentID, "父会话首轮")

	var state protocol.SubagentState
	waitSubState := func(label string, match func(protocol.SubagentState) bool) protocol.SubagentState {
		t.Helper()
		deadline := time.After(5 * time.Second)
		rec.mu.Lock()
		for _, n := range rec.notes {
			if su, ok := n.Update.(protocol.SubagentUpdate); ok && n.SessionID == parentID {
				if next, applied := state.Apply(su); applied {
					state = next
				}
			}
		}
		rec.mu.Unlock()
		if match(state) {
			return state
		}
		for {
			select {
			case n := <-rec.got:
				if su, ok := n.Update.(protocol.SubagentUpdate); ok && n.SessionID == parentID {
					if next, applied := state.Apply(su); applied {
						state = next
					}
					if match(state) {
						return state
					}
				}
			case <-deadline:
				t.Fatalf("等待经 ws 收到 %s 超时，当前状态：%+v", label, state)
			}
		}
	}

	st := waitSubState("子代理运行中", func(s protocol.SubagentState) bool {
		return len(s.Items) == 1 && s.Items[0].Status == protocol.SubagentRunning
	})
	subID := st.Items[0].SessionID

	// 按需经 ws 只读打开子会话并真正调用 ListHistory 验证历史往返。
	opened, err := cli.OpenSession(t.Context(), protocol.OpenSessionRequest{SessionID: subID})
	if err != nil {
		t.Fatalf("经 ws 打开子会话失败: %v", err)
	}
	hist, err := cli.ListHistory(t.Context(), protocol.ListHistoryRequest{
		SessionID: subID, Before: opened.LastSeq + 1, Limit: 50,
	})
	if err != nil || len(hist.Updates) == 0 {
		t.Fatalf("经 ws 读取子会话历史失败: updates=%d err=%v", len(hist.Updates), err)
	}

	// 放行子代理并真正等待父会话唤醒轮完成与 SubagentResultChunk 到达。
	release()
	waitSessionEnd(parentID, "父会话唤醒轮")
	rec.mu.Lock()
	gotResult := false
	for _, n := range rec.notes {
		if rc, ok := n.Update.(protocol.SubagentResultChunk); ok && rc.SessionID == subID {
			gotResult = true
			break
		}
	}
	rec.mu.Unlock()
	if !gotResult {
		t.Fatal("父会话唤醒完成后未收到对应的 SubagentResultChunk")
	}
	if err := cli.CloseSession(t.Context(), protocol.CloseSessionRequest{SessionID: subID}); err != nil {
		t.Fatal(err)
	}
	if err := cli.FlushSubagentResults(t.Context(), protocol.FlushSubagentResultsRequest{
		SessionID: parentID,
	}); err != nil {
		t.Fatalf("经 ws 调用 FlushSubagentResults 失败: %v", err)
	}

	// 验证经 ws 调用 StopSubagent 停止运行中子代理。
	if _, err := cli.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: parentID,
		Prompt:    []protocol.ContentBlock{protocol.Text("测试远端停止")},
	}); err != nil {
		t.Fatal(err)
	}
	waitSessionEnd(parentID, "派发可停子任务轮")
	<-stopChildEntered
	st2 := waitSubState("第二个子代理运行中", func(s protocol.SubagentState) bool {
		for _, it := range s.Items {
			if it.Title == "WS可停任务" && it.Status == protocol.SubagentRunning {
				return true
			}
		}
		return false
	})
	var stopID string
	for _, it := range st2.Items {
		if it.Title == "WS可停任务" {
			stopID = it.SessionID
		}
	}
	if err := cli.StopSubagent(t.Context(), protocol.StopSubagentRequest{
		SessionID: parentID, SubagentID: stopID,
	}); err != nil {
		t.Fatalf("经 ws 调用 StopSubagent 失败: %v", err)
	}
	waitSubState("第二个子代理已停止", func(s protocol.SubagentState) bool {
		for _, it := range s.Items {
			if it.SessionID == stopID && it.Status == protocol.SubagentStopped {
				return true
			}
		}
		return false
	})
}

func writeWSSubagentCall(w http.ResponseWriter, callID, args string) {
	w.Header().Set("Content-Type", "text/event-stream")
	added, _ := json.Marshal(map[string]any{
		"type": "response.output_item.added",
		"item": map[string]any{
			"type": "function_call", "id": "fc_" + callID,
			"call_id": callID, "name": "subagent", "arguments": args,
		},
	})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15},
			"output": []map[string]any{{
				"type": "function_call", "id": "fc_" + callID,
				"call_id": callID, "name": "subagent", "arguments": args,
			}},
		},
	})
	fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", added, completed)
}

func TestDeviceMetadataSyncRenameAndDisconnect(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	auth, err := ws.OpenAuthStore(dir)
	if err != nil {
		t.Fatalf("初始化授权存储失败：%v", err)
	}
	srv := ws.NewServer(func(protocol.Subscriber) protocol.Service { return nil }, ws.ServerOptions{
		CertDir:    dir,
		Auth:       auth,
		ServerName: "书房的 MacBook Pro",
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动 TLS 服务失败：%v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})
	if st.ServerName != "书房的 MacBook Pro" {
		t.Fatalf("期望 ServerName=书房的 MacBook Pro，实际 %q", st.ServerName)
	}

	// 1. 模拟旧版移动端仅以占位名配对，随后新版在 WS 握手时携带完整设备信息连入。
	pairing, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	pairResp, err := ws.Pair(t.Context(), st.URLs[0], st.Fingerprint, pairing.Code, "Android 设备")
	if err != nil {
		t.Fatalf("配对失败：%v", err)
	}
	if pairResp.ServerName != "书房的 MacBook Pro" {
		t.Fatalf("配对响应期望 ServerName=书房的 MacBook Pro，实际 %q", pairResp.ServerName)
	}

	cli, err := ws.Dial(t.Context(), st.URLs[0], nil, ws.ClientOptions{
		Fingerprint: st.Fingerprint,
		Token:       pairResp.Token,
		Device: ws.DeviceInfo{
			Name:       "Xiaomi 14 Pro",
			Platform:   "Android",
			Model:      "Xiaomi 14 Pro",
			OSVersion:  "15",
			AppVersion: "2612.28.1",
		},
	})
	if err != nil {
		t.Fatalf("鉴权建连失败：%v", err)
	}
	defer cli.Close()
	if cli.ServerName() != "书房的 MacBook Pro" {
		t.Fatalf("WS 握手期望 ServerName=书房的 MacBook Pro，实际 %q", cli.ServerName())
	}

	waitUntil(t, "服务端自动补全设备元数据并暴露连接明细", func() bool {
		cur := srv.Status()
		if len(cur.Connections) != 1 {
			return false
		}
		c := cur.Connections[0]
		return c.DeviceID == pairResp.DeviceID &&
			c.DeviceName == "Xiaomi 14 Pro" &&
			c.Platform == "Android" &&
			c.Model == "Xiaomi 14 Pro" &&
			c.OSVersion == "15" &&
			c.AppVersion == "2612.28.1" &&
			c.RemoteIP == "127.0.0.1" &&
			!c.ConnectedAt.IsZero()
	})

	// 2. 手动重命名设备：拒绝空白与零宽字符名称，剥离 BiDi 控制符；改名后后续重连不得覆盖自定义名称。
	if err := auth.Rename(pairResp.DeviceID, "   "); err == nil {
		t.Fatal("空白设备名称应被拒绝")
	}
	if err := auth.Rename(pairResp.DeviceID, "\u200b\u202e\ufeff"); err == nil {
		t.Fatal("仅含零宽/BiDi 控制符的设备名称应被拒绝")
	}
	if err := auth.Rename(pairResp.DeviceID, "我的\u202e主力手机\u2028"); err != nil {
		t.Fatalf("重命名设备失败：%v", err)
	}
	if dev, ok := auth.Device(pairResp.DeviceID); !ok || dev.Name != "我的主力手机" {
		t.Fatalf("重命名后期望剥离控制字符为 我的主力手机，实际：%#v", dev)
	}

	// 3. 单独断开设备连接（4004）应保留授权、返回 ErrDisconnectedByServer，且允许原令牌重连。
	srv.DisconnectDevice(pairResp.DeviceID)
	select {
	case <-cli.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("断开设备后客户端未及时关闭")
	}
	if !errors.Is(cli.Err(), ws.ErrDisconnectedByServer) {
		t.Fatalf("单独断开期望 ErrDisconnectedByServer，实际：%v", cli.Err())
	}
	if !auth.HasDevice(pairResp.DeviceID) {
		t.Fatal("单独断开不应撤销设备授权")
	}

	cli2, err := ws.Dial(t.Context(), st.URLs[0], nil, ws.ClientOptions{
		Fingerprint: st.Fingerprint,
		Token:       pairResp.Token,
		Device: ws.DeviceInfo{
			Name:       "Xiaomi 14 Pro",
			Platform:   "Android",
			Model:      "Xiaomi 14 Pro",
			OSVersion:  "15",
			AppVersion: "2612.28.1",
		},
	})
	if err != nil {
		t.Fatalf("单独断开后手动重连失败：%v", err)
	}
	defer cli2.Close()

	waitUntil(t, "重连保留自定义名并恢复在线状态", func() bool {
		cur := srv.Status()
		dev, ok := auth.Device(pairResp.DeviceID)
		return ok && dev.Name == "我的主力手机" && dev.CustomName &&
			len(cur.Connections) == 1 && cur.Connections[0].DeviceName == "我的主力手机"
	})

	// 4. 持久化重读验证自定义名、机型、系统、版本与上次 IP 均已落盘。
	reloaded, err := ws.OpenAuthStore(dir)
	if err != nil {
		t.Fatalf("重读 remote-devices.json 失败：%v", err)
	}
	dev, ok := reloaded.Device(pairResp.DeviceID)
	if !ok {
		t.Fatal("重读后未找到已配对设备")
	}
	if dev.Name != "我的主力手机" || !dev.CustomName || dev.Model != "Xiaomi 14 Pro" ||
		dev.Platform != "Android" || dev.OSVersion != "15" ||
		dev.AppVersion != "2612.28.1" || dev.LastIP != "127.0.0.1" {
		t.Fatalf("持久化字段不完整：%#v", dev)
	}
}
