package ws_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
