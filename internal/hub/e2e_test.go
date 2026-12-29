package hub_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/store"
)

type wireResponsesReq struct {
	Instructions string          `json:"instructions"`
	Input        []wireInputItem `json:"input"`
}

type wireInputItem struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	CallID  string `json:"call_id"`
	Output  any    `json:"output"`
	Content any    `json:"content"`
}

type e2eRecorder struct {
	mu      sync.Mutex
	updates []protocol.Update
	ends    chan protocol.RunStateUpdate
}

func newE2ERecorder() *e2eRecorder {
	return &e2eRecorder{ends: make(chan protocol.RunStateUpdate, 16)}
}

func (r *e2eRecorder) Receive(n protocol.Notification) {
	r.mu.Lock()
	r.updates = append(r.updates, n.Update)
	r.mu.Unlock()
	if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
		r.ends <- rs
	}
}

func (r *e2eRecorder) waitEnd(t *testing.T) protocol.RunStateUpdate {
	t.Helper()
	select {
	case rs := <-r.ends:
		return rs
	case <-time.After(5 * time.Second):
		t.Fatal("等待一轮结束超时")
		return protocol.RunStateUpdate{}
	}
}

func writeSSEText(w http.ResponseWriter, text string, inputTokens, outputTokens int) {
	w.Header().Set("Content-Type", "text/event-stream")
	delta, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage": map[string]any{
				"input_tokens":  inputTokens,
				"output_tokens": outputTokens,
				"total_tokens":  inputTokens + outputTokens,
			},
			"output": []map[string]any{{
				"type": "message", "role": "assistant",
				"content": []map[string]any{{"type": "output_text", "text": text}},
			}},
		},
	})
	fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", delta, completed)
}

type sseToolCall struct {
	ID   string
	Name string
	Args string
}

func writeSSEToolCalls(w http.ResponseWriter, calls []sseToolCall, totalTokens int) {
	w.Header().Set("Content-Type", "text/event-stream")
	outputs := make([]map[string]any, 0, len(calls))
	for i, call := range calls {
		itemID := fmt.Sprintf("fc_%d", i+1)
		added, _ := json.Marshal(map[string]any{
			"type": "response.output_item.added",
			"item": map[string]any{
				"type": "function_call", "id": itemID, "call_id": call.ID, "name": call.Name,
			},
		})
		delta, _ := json.Marshal(map[string]any{
			"type":    "response.function_call_arguments.delta",
			"item_id": itemID, "delta": call.Args,
		})
		fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", added, delta)
		outputs = append(outputs, map[string]any{
			"type": "function_call", "id": itemID, "call_id": call.ID,
			"name": call.Name, "arguments": call.Args,
		})
	}
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage": map[string]any{
				"input_tokens": totalTokens, "output_tokens": 20, "total_tokens": totalTokens + 20,
			},
			"output": outputs,
		},
	})
	fmt.Fprintf(w, "data: %s\n\n", completed)
}

func writeOverflowError(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	const body = `{"error":{"code":"context_length_exceeded",` +
		`"message":"maximum context length exceeded"}}`
	_, _ = w.Write([]byte(body))
}

func setupE2EEnv(t *testing.T, serverURL string, contextWindow, cacheTTL int) (string, string) {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	atlasDir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(atlasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf(`{
		"default_model": "p/m",
		"cache_ttl_seconds": %d,
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m": {
						"context_window": %d,
						"modalities": {"input": ["text", "image"]}
					}
				}
			}
		}
	}`, cacheTTL, serverURL, contextWindow)
	for name, content := range map[string]string{
		"settings.json": settings,
		"auth.json":     `{"p":"test-key"}`,
	} {
		if err := os.WriteFile(filepath.Join(atlasDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return atlasDir, filepath.Join(atlasDir, "atlas.db")
}

func openE2EHub(t *testing.T, atlasDir, dbPath string) (*hub.Hub, *core.Core) {
	t.Helper()
	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	t.Cleanup(func() {
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	return h, c
}

func sendE2ETurn(
	t *testing.T, svc protocol.Service, rec *e2eRecorder, sessionID, text string,
) {
	t.Helper()
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: sessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text(text)},
	}); err != nil {
		t.Fatal(err)
	}
	if end := rec.waitEnd(t); end.Error != "" {
		t.Fatalf("消息 %q 未正常结束：%+v", text, end)
	}
}

func historyContainsReply(updates []protocol.Update, want string) bool {
	for _, u := range updates {
		switch u := u.(type) {
		case protocol.AgentMessageChunk:
			if u.Content.Text == want {
				return true
			}
		case protocol.AssistantMessageSaved:
			for _, sub := range u.Updates {
				if msg, ok := sub.(protocol.AgentMessageChunk); ok && msg.Content.Text == want {
					return true
				}
			}
		}
	}
	return false
}

func startToolsE2EServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var step int
	var readOutputs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req wireResponsesReq
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		step++
		cur := step
		mu.Unlock()
		switch cur {
		case 1:
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call-write", Name: "write", Args: `{"path":"a.txt","content":"alpha\n"}`},
				{ID: "call-write-2", Name: "write", Args: `{"path":"b.txt","content":"beta\n"}`},
			}, 100)
		case 2:
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call-read-a", Name: "read", Args: `{"path":"a.txt"}`},
				{ID: "call-read-b", Name: "read", Args: `{"path":"b.txt"}`},
			}, 200)
		default:
			var got []string
			for _, item := range req.Input {
				if item.Type == "function_call_output" {
					if s, ok := item.Output.(string); ok {
						got = append(got, item.CallID+":"+strings.TrimSpace(s))
					}
				}
			}
			mu.Lock()
			readOutputs = got
			mu.Unlock()
			writeSSEText(w, "已读写完成", 300, 30)
		}
	}))
	t.Cleanup(server.Close)
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(readOutputs)
	}
}

// 端到端验证：经由 hub → core → agent → llm(httptest) → 真实工具(write/read) → store(SQLite)
// 完成多步工具调用与并发只读工具执行，并在重新打开的新实例中回放一致历史。
func TestE2EBuiltinSessionToolsAndReopen(t *testing.T) {
	cwd := t.TempDir()
	server, getOutputs := startToolsE2EServer(t)
	atlasDir, dbPath := setupE2EEnv(t, server.URL, 128000, 1800)
	h1, _ := openE2EHub(t, atlasDir, dbPath)
	rec := newE2ERecorder()
	svc := h1.Connect(rec)
	ctx := t.Context()

	created, err := svc.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svc, rec, created.SessionID, "创建并读取两个文件")

	for name, want := range map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n"} {
		if data, err := os.ReadFile(filepath.Join(cwd, name)); err != nil || string(data) != want {
			t.Fatalf("磁盘文件 %s = %q（%v），期望 %q", name, data, err, want)
		}
	}
	outputs := getOutputs()
	if len(outputs) < 4 || !strings.Contains(outputs[2], "call-read-a:") ||
		!strings.Contains(outputs[2], "alpha") || !strings.Contains(outputs[3], "call-read-b:") ||
		!strings.Contains(outputs[3], "beta") {
		t.Fatalf("并发只读工具结果交付异常：%v", outputs)
	}

	h2, _ := openE2EHub(t, atlasDir, dbPath)
	svc2 := h2.Connect(newE2ERecorder())
	if _, err := svc2.OpenSession(ctx, protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	hist, err := svc2.ListHistory(ctx, protocol.ListHistoryRequest{
		SessionID: created.SessionID, Limit: 50,
	})
	if err != nil || !historyContainsReply(hist.Updates, "已读写完成") {
		t.Fatalf("重开历史缺少最终回复：err=%v updates=%+v", err, hist.Updates)
	}
	outline, err := svc2.ListUserMessages(ctx, protocol.ListUserMessagesRequest{
		SessionID: created.SessionID,
	})
	if err != nil || len(outline.Messages) != 1 ||
		outline.Messages[0].Text != "创建并读取两个文件" || outline.Messages[0].Reply != "已读写完成" {
		t.Fatalf("重开大纲异常：err=%v msgs=%+v", err, outline.Messages)
	}
}

type maskOverflowProbe struct {
	mu                        sync.Mutex
	turn1Calls                int
	sawMaskPlaceholder        bool
	sawSummaryAfterReopen     bool
	overflowTriggered         bool
	sawOverflowUserAfterRetry bool
}

func startMaskOverflowServer(t *testing.T) (*httptest.Server, *maskOverflowProbe) {
	t.Helper()
	p := &maskOverflowProbe{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)

		p.mu.Lock()
		toolsList, _ := raw["tools"].([]any)
		if len(toolsList) == 0 {
			p.mu.Unlock()
			writeSSEText(w, "交接摘要：已完成日志读取", 100, 30)
			return
		}
		switch {
		case p.turn1Calls == 0:
			p.turn1Calls++
			p.mu.Unlock()
			writeSSEToolCalls(w, []sseToolCall{{
				ID: "call-big-read", Name: "read", Args: `{"path":"big.log"}`,
			}}, 6000)
		case p.turn1Calls == 1:
			p.turn1Calls++
			p.mu.Unlock()
			writeSSEText(w, strings.Repeat("近", 5500), 15000, 40)
		case strings.Contains(body, "触发超限的用户原话"):
			if !p.overflowTriggered {
				p.overflowTriggered = true
				p.mu.Unlock()
				writeOverflowError(w)
				return
			}
			p.sawOverflowUserAfterRetry = true
			p.mu.Unlock()
			writeSSEText(w, "超限恢复成功", 500, 20)
		case strings.Contains(body, "重开后继续"):
			p.sawSummaryAfterReopen = strings.Contains(body, "交接摘要：已完成日志读取")
			p.mu.Unlock()
			writeSSEText(w, "已接续摘要", 1000, 20)
		case strings.Contains(body, "第二轮追问"):
			p.sawMaskPlaceholder = strings.Contains(body, "atlas history tool call-big-read")
			p.mu.Unlock()
			writeSSEText(w, "第二轮回复", 2000, 20)
		default:
			p.mu.Unlock()
			writeSSEText(w, "兜底回复", 200, 20)
		}
	}))
	t.Cleanup(server.Close)
	return server, p
}

// 端到端验证：软水位下的工具结果折叠（mask）、手动压缩重开、以及上下文超限自动恢复保留用户原文。
func TestE2EContextMaskCompactionAndOverflow(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(cwd, "big.log"), []byte(strings.Repeat("x", 18000)), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	server, probe := startMaskOverflowServer(t)
	atlasDir, dbPath := setupE2EEnv(t, server.URL, 20000, 600)
	h1, _ := openE2EHub(t, atlasDir, dbPath)
	rec1 := newE2ERecorder()
	svc1 := h1.Connect(rec1)
	ctx := t.Context()

	created, err := svc1.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svc1, rec1, created.SessionID, "读取大日志")
	sendE2ETurn(t, svc1, rec1, created.SessionID, "第二轮追问")
	probe.mu.Lock()
	masked := probe.sawMaskPlaceholder
	probe.mu.Unlock()
	if !masked {
		t.Fatal("软水位下第二轮请求未将大体积工具结果折叠为 atlas history tool 占位")
	}

	sendE2ETurn(t, svc1, rec1, created.SessionID, "/compact")

	h2, _ := openE2EHub(t, atlasDir, dbPath)
	rec2 := newE2ERecorder()
	svc2 := h2.Connect(rec2)
	if _, err := svc2.OpenSession(ctx, protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svc2, rec2, created.SessionID, "重开后继续")
	probe.mu.Lock()
	resumedSummary := probe.sawSummaryAfterReopen
	probe.mu.Unlock()
	if !resumedSummary {
		t.Fatal("重开会话后的模型请求未携带持久化压缩摘要")
	}

	sendE2ETurn(t, svc2, rec2, created.SessionID, "触发超限的用户原话")
	probe.mu.Lock()
	recovered := probe.overflowTriggered && probe.sawOverflowUserAfterRetry
	probe.mu.Unlock()
	if !recovered {
		t.Fatalf("上下文超限未自动压缩恢复或丢失用户原话（triggered=%v retryHasUser=%v）",
			probe.overflowTriggered, probe.sawOverflowUserAfterRetry)
	}
}

// 端到端验证：两个独立 Hub + Core 实例共享同一 SQLite 时，后写入者收到 ErrConflict 并失效，重开后恢复。
func TestE2ECrossProcessWriteConflict(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "确认", 50, 10)
	}))
	t.Cleanup(server.Close)

	atlasDir, dbPath := setupE2EEnv(t, server.URL, 64000, 1800)
	hA, _ := openE2EHub(t, atlasDir, dbPath)
	hB, _ := openE2EHub(t, atlasDir, dbPath)
	recA, recB := newE2ERecorder(), newE2ERecorder()
	svcA, svcB := hA.Connect(recA), hB.Connect(recB)
	ctx, cwd := t.Context(), t.TempDir()

	created, err := svcA.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svcA, recA, created.SessionID, "第一轮")

	if _, err := svcB.OpenSession(ctx, protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svcB, recB, created.SessionID, "B 写入")

	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("A 冲突写入")},
	}); err != nil {
		t.Fatal(err)
	}
	if end := recA.waitEnd(t); !strings.Contains(end.Error, protocol.ErrConflict.Error()) {
		t.Fatalf("跨进程冲突写入应以 ErrConflict 结束，实际：%+v", end)
	}
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("失效后写入")},
	}); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("失效会话再次发送应返回 ErrNotFound，实际：%v", err)
	}
	if _, err := svcA.OpenSession(ctx, protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatalf("冲突后重开会话失败：%v", err)
	}
	sendE2ETurn(t, svcA, recA, created.SessionID, "重开后写入")
}

func TestE2ESessionOrganizationAndActivity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "模型拒绝请求", http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	dir, dbPath := setupE2EEnv(t, server.URL, 64000, 1800)
	h, _ := openE2EHub(t, dir, dbPath)
	rec := newE2ERecorder()
	a, b := h.Connect(rec), h.Connect(nil)
	ctx := t.Context()
	created, err := a.NewSession(ctx, protocol.NewSessionRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := created.SessionID
	failTurn := func() {
		t.Helper()
		if _, err := a.SendPrompt(ctx, protocol.SendPromptRequest{
			SessionID: id, Prompt: []protocol.ContentBlock{protocol.Text("出错")},
		}); err != nil {
			t.Fatal(err)
		}
		if end := rec.waitEnd(t); end.Error == "" {
			t.Fatal("预期模型请求失败")
		}
	}
	info := func(svc protocol.Service) protocol.SessionInfo {
		t.Helper()
		out, err := svc.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
		if err != nil || len(out.Sessions) != 1 {
			t.Fatalf("会话列表异常：%+v，%v", out, err)
		}
		return out.Sessions[0]
	}
	failTurn()
	first := info(b)
	if !first.Failed || !first.Unread || first.ActivityID == "" {
		t.Fatalf("缺少失败轮次标记：%+v", first)
	}
	if err := b.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: id, ReadActivityID: first.ActivityID, Group: new("工作"), Pinned: new(true),
	}); err != nil {
		t.Fatal(err)
	}
	if got := info(a); !got.Failed || got.Unread || !got.Pinned || got.Group != "工作" ||
		!got.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatalf("跨端确认已读应保留异常和更新时间：%+v", got)
	}
	if err := b.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: id, Archived: new(true),
	}); err != nil {
		t.Fatal(err)
	}
	if got := info(a); !got.Archived || got.Pinned || !got.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatalf("归档未保留原时间或未清除置顶：%+v", got)
	}
	failTurn()
	if err := b.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: id, ReadActivityID: first.ActivityID,
	}); err != nil {
		t.Fatal(err)
	}
	if got := info(a); got.Archived || !got.Unread || got.ActivityID == first.ActivityID {
		t.Fatalf("过期确认影响了新一轮：%+v", got)
	}
}

// 端到端验证：同进程多连接同时订阅同一内置会话时，轮次完成不会向已订阅连接回声
// SessionListUpdate，未订阅该会话的其他连接也只收到单次增量广播（不随订阅者数量翻倍）。
func TestE2ESessionListSyncNoEchoToSubscribers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "回复完成", 40, 10)
	}))
	t.Cleanup(server.Close)

	atlasDir, dbPath := setupE2EEnv(t, server.URL, 64000, 1800)
	h, _ := openE2EHub(t, atlasDir, dbPath)
	recA, recB, recC := newE2ERecorder(), newE2ERecorder(), newE2ERecorder()
	svcA, svcB, _ := h.Connect(recA), h.Connect(recB), h.Connect(recC)
	ctx, cwd := t.Context(), t.TempDir()

	created, err := svcA.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svcA, recA, created.SessionID, "第一轮入库")

	if _, err := svcB.OpenSession(ctx, protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	// 清空第一轮前的记录，仅统计双订阅者在第二轮结束时的列表广播次数。
	for _, r := range []*e2eRecorder{recA, recB, recC} {
		r.mu.Lock()
		r.updates = nil
		r.mu.Unlock()
	}

	sendE2ETurn(t, svcA, recA, created.SessionID, "第二轮双订阅")
	recB.waitEnd(t)

	listUpdates := func(r *e2eRecorder) []protocol.SessionListUpdate {
		r.mu.Lock()
		defer r.mu.Unlock()
		var out []protocol.SessionListUpdate
		for _, u := range r.updates {
			if lu, ok := u.(protocol.SessionListUpdate); ok {
				out = append(out, lu)
			}
		}
		return out
	}
	if got := listUpdates(recA); len(got) != 0 {
		t.Fatalf("已订阅连接 A 不应收到 SessionListUpdate 回声，实际收到 %d 次", len(got))
	}
	if got := listUpdates(recB); len(got) != 0 {
		t.Fatalf("已订阅连接 B 不应收到 SessionListUpdate 回声，实际收到 %d 次", len(got))
	}
	gotC := listUpdates(recC)
	if len(gotC) != 2 || gotC[0].Running == nil || !*gotC[0].Running ||
		gotC[1].Running == nil || *gotC[1].Running {
		t.Fatalf("未订阅连接 C 应依次收到运行开始与结束 2 次广播，实际：%+v", gotC)
	}
}

// 端到端验证：内置会话在运行中时，未订阅连接通过 ListSessions 即可拿到 Running=true；
// 且即便唯一订阅者中途退订导致无订阅者，轮次结束后未订阅连接仍能收到 Running=false。
func TestE2ESessionListRunningSnapshotAndSubscriberDisconnect(t *testing.T) {
	var (
		mu      sync.Mutex
		entered chan struct{}
		hold    chan struct{}
	)
	setHold := func() (enterCh chan struct{}, release func()) {
		enterCh = make(chan struct{})
		relCh := make(chan struct{})
		release = sync.OnceFunc(func() { close(relCh) })
		t.Cleanup(release)
		mu.Lock()
		entered, hold = enterCh, relCh
		mu.Unlock()
		return enterCh, release
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		enterCh, relCh := entered, hold
		entered, hold = nil, nil
		mu.Unlock()
		if enterCh != nil {
			close(enterCh)
		}
		if relCh != nil {
			select {
			case <-relCh:
			case <-r.Context().Done():
				return
			}
		}
		writeSSEText(w, "完成", 40, 10)
	}))
	t.Cleanup(server.Close)

	atlasDir, dbPath := setupE2EEnv(t, server.URL, 64000, 1800)
	h, _ := openE2EHub(t, atlasDir, dbPath)
	listCh := make(chan protocol.SessionListUpdate, 8)
	recA := newE2ERecorder()
	svcA := h.Connect(recA)
	svcC := h.Connect(subFunc(func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.SessionListUpdate); ok {
			listCh <- u
		}
	}))
	ctx, cwd := t.Context(), t.TempDir()

	created, err := svcA.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svcA, recA, created.SessionID, "首轮落库")
	// 等待首轮落库与结束广播到达后再检验第二轮运行态快照与 0 订阅者收尾广播。
	for {
		select {
		case u := <-listCh:
			if u.Running != nil && !*u.Running {
				goto turn1Done
			}
		case <-time.After(3 * time.Second):
			t.Fatal("等待首轮结束列表广播超时")
		}
	}
turn1Done:

	enter2, release2 := setHold()
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第二轮运行")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-enter2:
	case <-time.After(5 * time.Second):
		t.Fatal("等待第二轮进入模型请求超时")
	}

	select {
	case u := <-listCh:
		if u.SessionID != created.SessionID || u.Running == nil || !*u.Running {
			t.Fatalf("应收到 Running=true 广播，实际：%+v", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 Running=true 广播超时")
	}

	list, err := svcC.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	if err != nil || len(list.Sessions) != 1 || !list.Sessions[0].Running {
		t.Fatalf("运行中 ListSessions 应返回 Running=true：err=%v sessions=%+v", err, list.Sessions)
	}

	if err := svcC.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: created.SessionID, Archived: new(true),
	}); !errors.Is(err, protocol.ErrBusy) {
		t.Fatalf("归档运行中会话应返回 ErrBusy，实际：%v", err)
	}

	// 唯一订阅者中途退订后放行模型响应，未订阅连接仍应收到 Running=false。
	closeReq := protocol.CloseSessionRequest{SessionID: created.SessionID}
	if err := svcA.CloseSession(ctx, closeReq); err != nil {
		t.Fatal(err)
	}
	release2()

	select {
	case u := <-listCh:
		if u.SessionID != created.SessionID || u.Running == nil || *u.Running {
			t.Fatalf("无订阅者轮次结束后仍应收到 Running=false 广播，实际：%+v", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待 Running=false 广播超时")
	}

	after, err := svcC.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	if err != nil || len(after.Sessions) != 1 || after.Sessions[0].Running {
		t.Fatalf("结束后 ListSessions 应返回 Running=false：err=%v sessions=%+v", err, after.Sessions)
	}

	if !after.Sessions[0].Unread || after.Sessions[0].ActivityID == "" {
		t.Fatalf("退订后仍应记录未读结果：%+v", after.Sessions[0])
	}

	// 验证暂停队列恢复（ResumePromptQueue）同样广播 Running=true 与 Running=false。
	if _, err := svcA.OpenSession(ctx, protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	enter3, release3 := setHold()
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第三轮取消以暂停队列")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-enter3:
	case <-time.After(5 * time.Second):
		t.Fatal("等待第三轮进入模型请求超时")
	}
	<-listCh // Running=true
	var activeRunID uint64
	recA.mu.Lock()
	for i := len(recA.updates) - 1; i >= 0; i-- {
		if rs, ok := recA.updates[i].(protocol.RunStateUpdate); ok && rs.Running {
			activeRunID = rs.RunID
			break
		}
	}
	recA.mu.Unlock()
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("排队待恢复")},
		Delivery:  protocol.PromptNextTurn,
		RunID:     activeRunID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svcA.CancelTurn(ctx, protocol.CancelTurnRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	release3()
	select {
	case u := <-listCh:
		if u.Running == nil || *u.Running {
			t.Fatalf("取消第三轮后应收到 Running=false，实际：%+v", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待第三轮取消广播超时")
	}

	enter4, release4 := setHold()
	if err := svcA.ResumePromptQueue(ctx, protocol.ResumePromptQueueRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-enter4:
	case <-time.After(5 * time.Second):
		t.Fatal("等待恢复队列进入模型请求超时")
	}
	select {
	case u := <-listCh:
		if u.SessionID != created.SessionID || u.Running == nil || !*u.Running {
			t.Fatalf("恢复暂停队列应广播 Running=true，实际：%+v", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待恢复队列 Running=true 广播超时")
	}
	release4()
	select {
	case u := <-listCh:
		if u.SessionID != created.SessionID || u.Running == nil || *u.Running {
			t.Fatalf("恢复队列完成后应广播 Running=false，实际：%+v", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待恢复队列 Running=false 广播超时")
	}

	// 验证直接 Close 连接会清理其内置会话订阅，避免滞留 s.subscribers。
	if closer, ok := svcA.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			t.Fatalf("关闭连接 A 失败：%v", err)
		}
	}
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("关闭后不应仍订阅")},
	}); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("Close 连接后应取消内置会话订阅并返回 ErrNotFound，实际：%v", err)
	}
}
