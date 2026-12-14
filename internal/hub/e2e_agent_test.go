package hub_test

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gvenusleo/atlas/internal/protocol"
)

func makeSamplePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type editToolsProbe struct {
	mu           sync.Mutex
	step         int
	firstSystem  string
	toolOutputs  map[string]string
	sawReadImage bool
}

func startEditToolsServer(t *testing.T) (*httptest.Server, *editToolsProbe) {
	t.Helper()
	p := &editToolsProbe{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)

		p.mu.Lock()
		p.step++
		cur := p.step
		if cur == 1 {
			p.firstSystem = body
		}
		p.mu.Unlock()

		switch cur {
		case 1:
			writeSSEToolCalls(w, []sseToolCall{{
				ID: "call-w", Name: "write",
				Args: `{"path":"doc.txt","content":"dup\nalpha\ndup\nomega\n"}`,
			}}, 100)
		case 2:
			writeSSEToolCalls(w, []sseToolCall{
				{
					ID: "call-edit-ok", Name: "edit",
					Args: `{"path":"doc.txt","edits":[{"oldText":"alpha","newText":"ALPHA"}]}`,
				},
				{
					ID: "call-edit-ambig", Name: "edit",
					Args: `{"path":"doc.txt","edits":[{"oldText":"dup","newText":"DUP"}]}`,
				},
				{
					ID: "call-edit-miss", Name: "edit",
					Args: `{"path":"doc.txt","edits":[{"oldText":"missing","newText":"X"}]}`,
				},
				{
					ID: "call-read-slice", Name: "read",
					Args: `{"path":"doc.txt","offset":2,"limit":2}`,
				},
				{ID: "call-read-png", Name: "read", Args: `{"path":"sample.png"}`},
			}, 200)
		default:
			var req wireResponsesReq
			_ = json.Unmarshal(encoded, &req)
			got := map[string]string{}
			for _, item := range req.Input {
				if item.Type == "function_call_output" {
					outBytes, _ := json.Marshal(item.Output)
					got[item.CallID] = string(outBytes)
				}
			}
			p.mu.Lock()
			p.toolOutputs = got
			p.sawReadImage = strings.Contains(body, "data:image/png;base64,")
			p.mu.Unlock()
			writeSSEText(w, "工具验证完成", 300, 20)
		}
	}))
	t.Cleanup(server.Close)
	return server, p
}

// 端到端验证：多级 AGENTS.md 系统提示词组装顺序，以及真实 write/edit/read（切片与 PNG 图片）全链路行为。
func TestE2EToolsEditReadImageAndSystemPrompt(t *testing.T) {
	parentDir := t.TempDir()
	cwd := filepath.Join(parentDir, "project")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{
		filepath.Join(parentDir, "AGENTS.md"): []byte("PARENT_RULE"),
		filepath.Join(cwd, "AGENTS.md"):       []byte("PROJECT_RULE"),
		filepath.Join(cwd, "sample.png"):      makeSamplePNG(t, 16, 12),
	} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	server, probe := startEditToolsServer(t)
	atlasDir, dbPath := setupE2EEnv(t, server.URL, 64000, 1800)
	if err := os.WriteFile(
		filepath.Join(atlasDir, "AGENTS.md"), []byte("GLOBAL_RULE"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	h, _ := openE2EHub(t, atlasDir, dbPath)
	rec := newE2ERecorder()
	svc := h.Connect(rec)
	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svc, rec, created.SessionID, "执行编辑与读取测试")

	probe.mu.Lock()
	sysBody, outs, gotImg := probe.firstSystem, probe.toolOutputs, probe.sawReadImage
	probe.mu.Unlock()

	gIdx := strings.Index(sysBody, "GLOBAL_RULE")
	pIdx := strings.Index(sysBody, "PARENT_RULE")
	cIdx := strings.Index(sysBody, "PROJECT_RULE")
	if gIdx < 0 || pIdx < 0 || cIdx < 0 || !(gIdx < pIdx && pIdx < cIdx) {
		t.Fatalf("多级 AGENTS.md 顺序异常：global=%d parent=%d project=%d", gIdx, pIdx, cIdx)
	}
	if data, err := os.ReadFile(filepath.Join(cwd, "doc.txt")); err != nil ||
		string(data) != "dup\nALPHA\ndup\nomega\n" {
		t.Fatalf("edit 后文件内容错误：%q（%v）", data, err)
	}
	if !strings.Contains(outs["call-edit-ambig"], "匹配") &&
		!strings.Contains(outs["call-edit-ambig"], "次") {
		t.Fatalf("多处命中应报错：%s", outs["call-edit-ambig"])
	}
	if !strings.Contains(outs["call-edit-miss"], "未找到") {
		t.Fatalf("未命中目标文本应报错：%s", outs["call-edit-miss"])
	}
	if !strings.Contains(outs["call-read-slice"], "ALPHA") ||
		!strings.Contains(outs["call-read-slice"], "dup") || !gotImg {
		t.Fatalf("read 切片或图片回传异常：slice=%s img=%v", outs["call-read-slice"], gotImg)
	}
}

type retryCancelProbe struct {
	attempts    atomic.Int32
	streaming   chan struct{}
	mu          sync.Mutex
	turn3Body   string
	summaryBody string
}

func startRetryCancelServer(t *testing.T) (*httptest.Server, *retryCancelProbe) {
	t.Helper()
	p := &retryCancelProbe{streaming: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)

		toolsList, _ := raw["tools"].([]any)
		if len(toolsList) == 0 {
			p.mu.Lock()
			p.summaryBody = body
			p.mu.Unlock()
			writeSSEText(w, "干净摘要", 80, 20)
			return
		}
		switch {
		case strings.Contains(body, "第三轮正常问"):
			p.mu.Lock()
			p.turn3Body = body
			p.mu.Unlock()
			writeSSEText(w, "第三轮正常答", 200, 20)
		case strings.Contains(body, "第二轮要取消"):
			w.Header().Set("Content-Type", "text/event-stream")
			delta, _ := json.Marshal(map[string]any{
				"type": "response.output_text.delta", "delta": "LEAKED_HALF_REPLY",
			})
			fmt.Fprintf(w, "data: %s\n\n", delta)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			select {
			case <-p.streaming:
			default:
				close(p.streaming)
			}
			<-r.Context().Done()
		default:
			if p.attempts.Add(1) == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"message":"temporary upstream failure"}}`))
				return
			}
			writeSSEText(w, "首轮重试成功", 100, 20)
		}
	}))
	t.Cleanup(server.Close)
	return server, p
}

// 端到端验证：可重试 HTTP 500 故障自动重试恢复；中途取消产生的半截回复在后续轮次与摘要中均被过滤。
func TestE2ERetryTransientErrorAndSkipCanceledHalfReply(t *testing.T) {
	cwd := t.TempDir()
	server, probe := startRetryCancelServer(t)
	atlasDir, dbPath := setupE2EEnv(t, server.URL, 64000, 1800)
	h, _ := openE2EHub(t, atlasDir, dbPath)
	rec := newE2ERecorder()
	svc := h.Connect(rec)
	ctx := t.Context()

	created, err := svc.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svc, rec, created.SessionID, "首轮会先500")
	if probe.attempts.Load() < 2 {
		t.Fatalf("首轮请求次数 = %d，期望至少重试 1 次", probe.attempts.Load())
	}

	if _, err := svc.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第二轮要取消")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-probe.streaming:
	case <-time.After(3 * time.Second):
		t.Fatal("等待流式半截回复超时")
	}
	if err := svc.CancelTurn(
		ctx, protocol.CancelTurnRequest{SessionID: created.SessionID},
	); err != nil {
		t.Fatal(err)
	}
	if end := rec.waitEnd(t); end.StopReason != protocol.StopCancelled {
		t.Fatalf("取消后停止原因 = %+v，期望 cancelled", end)
	}

	sendE2ETurn(t, svc, rec, created.SessionID, "第三轮正常问")
	sendE2ETurn(t, svc, rec, created.SessionID, "/compact")

	probe.mu.Lock()
	t3, sum := probe.turn3Body, probe.summaryBody
	probe.mu.Unlock()
	if strings.Contains(t3, "LEAKED_HALF_REPLY") || !strings.Contains(t3, "首轮重试成功") {
		t.Fatalf("第三轮请求上下文异常：包含取消半截回复=%v", strings.Contains(t3, "LEAKED_HALF_REPLY"))
	}
	if strings.Contains(sum, "LEAKED_HALF_REPLY") || !strings.Contains(sum, "首轮重试成功") {
		t.Fatal("压缩摘要输入包含已取消的半截回复或缺少有效历史")
	}
}

type compactionProbe struct {
	mu                     sync.Mutex
	firstTurnCalls         int
	maskCheckBody          string
	summaryCount           int
	summaryOverflowRetried bool
	finalTurnBody          string
}

func startCompactionServer(t *testing.T) (*httptest.Server, *compactionProbe) {
	t.Helper()
	p := &compactionProbe{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)

		toolsList, _ := raw["tools"].([]any)
		if len(toolsList) == 0 {
			p.mu.Lock()
			p.summaryCount++
			n := p.summaryCount
			if n == 6 && !p.summaryOverflowRetried {
				p.summaryOverflowRetried = true
				p.mu.Unlock()
				writeOverflowError(w)
				return
			}
			p.mu.Unlock()
			writeSSEText(w, fmt.Sprintf("SUMMARY_BLOCK_%d", n), 80, 20)
			return
		}

		p.mu.Lock()
		switch {
		case p.firstTurnCalls == 0:
			p.firstTurnCalls++
			p.mu.Unlock()
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call-img", Name: "read", Args: `{"path":"pic.png"}`},
				{ID: "call-big", Name: "read", Args: `{"path":"big.log"}`},
			}, 6000)
		case p.firstTurnCalls == 1:
			p.firstTurnCalls++
			p.mu.Unlock()
			writeSSEText(w, strings.Repeat("近", 5500), 15000, 40)
		case strings.Contains(body, "最终重开验证"):
			p.finalTurnBody = body
			p.mu.Unlock()
			writeSSEText(w, "最终确认", 300, 20)
		case strings.Contains(body, "检查折叠保护"):
			p.maskCheckBody = body
			p.mu.Unlock()
			writeSSEText(w, "折叠检查完成", 2000, 20)
		default:
			p.mu.Unlock()
			writeSSEText(w, strings.Repeat("答", 600), 1000, 20)
		}
	}))
	t.Cleanup(server.Close)
	return server, p
}

// 端到端验证：图片工具输出不被 mask 误折叠、多块增量压缩达限（6 块）自动归并、
// 摘要请求自身超限缩减重试，以及重开会话后上下文保持一致。
func TestE2EIncrementalCompactionConsolidationAndImageMaskProtection(t *testing.T) {
	cwd := t.TempDir()
	for path, content := range map[string][]byte{
		filepath.Join(cwd, "big.log"): []byte(strings.Repeat("L", 18000)),
		filepath.Join(cwd, "pic.png"): makeSamplePNG(t, 20, 20),
	} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	server, probe := startCompactionServer(t)
	atlasDir, dbPath := setupE2EEnv(t, server.URL, 20000, 600)
	h1, _ := openE2EHub(t, atlasDir, dbPath)
	rec1 := newE2ERecorder()
	svc1 := h1.Connect(rec1)
	ctx := t.Context()

	created, err := svc1.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svc1, rec1, created.SessionID, "读取图片与大日志")
	sendE2ETurn(t, svc1, rec1, created.SessionID, "检查折叠保护")
	probe.mu.Lock()
	maskedBody := probe.maskCheckBody
	probe.mu.Unlock()
	if !strings.Contains(maskedBody, "atlas history tool call-big") {
		t.Fatal("大文本工具输出未被折叠")
	}
	if strings.Contains(maskedBody, "atlas history tool call-img") ||
		!strings.Contains(maskedBody, "data:image/png;base64,") {
		t.Fatal("图片工具输出被错误折叠或丢失")
	}

	for i := 1; i <= 7; i++ {
		msg := fmt.Sprintf("第%d段任务：%s", i, strings.Repeat("问", 400))
		sendE2ETurn(t, svc1, rec1, created.SessionID, msg)
		sendE2ETurn(t, svc1, rec1, created.SessionID, "/compact")
	}

	h2, _ := openE2EHub(t, atlasDir, dbPath)
	rec2 := newE2ERecorder()
	svc2 := h2.Connect(rec2)
	if _, err := svc2.OpenSession(ctx, protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	sendE2ETurn(t, svc2, rec2, created.SessionID, "最终重开验证")

	probe.mu.Lock()
	retried := probe.summaryOverflowRetried
	lastBody, totalSum := probe.finalTurnBody, probe.summaryCount
	probe.mu.Unlock()
	if !retried {
		t.Fatal("未触发摘要请求超限缩减重试")
	}
	wantConsolidated := fmt.Sprintf("SUMMARY_BLOCK_%d", totalSum)
	if !strings.Contains(lastBody, wantConsolidated) ||
		strings.Contains(lastBody, "SUMMARY_BLOCK_1") {
		t.Fatalf("重开后未完成多块归并（应包含 %s 且不再保留旧块 SUMMARY_BLOCK_1）", wantConsolidated)
	}
}
