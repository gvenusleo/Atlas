package mobile_test

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/gui/mobile"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/store"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	mobileURLPlaceholder    = "ws://192.168.1.10:3791/ws"
	mobilePromptPlaceholder = "输入消息…"
)

type remoteStack struct {
	homeDir  string
	atlasDir string
	wsServer *ws.Server
	addr     string
	wsURL    string
}

func setupRemoteStack(t *testing.T, llmURL string) *remoteStack {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	atlasDir := filepath.Join(homeDir, ".atlas")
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
					"m1": {"name": "Model One", "context_window": 64000},
					"m2": {"name": "Model Two", "context_window": 128000}
				}
			}
		}
	}`, llmURL)
	for name, content := range map[string]string{
		"settings.json": settings,
		"auth.json":     `{"p":"test-key"}`,
	} {
		if err := os.WriteFile(filepath.Join(atlasDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(t.Context(), filepath.Join(atlasDir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	srv := ws.NewServer(h.Connect, ws.ServerOptions{
		DefaultCwd: func() string { return homeDir },
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动 ws.Server 失败：%v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close(context.Background())
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	return &remoteStack{
		homeDir:  homeDir,
		atlasDir: atlasDir,
		wsServer: srv,
		addr:     st.Addr,
		wsURL:    "ws://" + st.Addr + ws.Path,
	}
}

func mountMobileApp(t *testing.T) (*mobile.App, *ui.Tester) {
	t.Helper()
	app := mobile.New()
	tt := ui.NewTester(app.View(), 390, 844)
	tt.SetInsets(59, 0, 34, 0)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	tt.Frame()
	return app, tt
}

func waitForUI(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.After(5 * time.Second)
	for {
		tt.Frame()
		if cond() {
			return
		}
		select {
		case <-ticker.C:
		case <-timeout:
			t.Fatalf("等待移动端界面超时（%s），当前可见文本：%q", desc, tt.Texts())
		}
	}
}

func assertReactiveHealth(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if bad := tt.Untracked(); len(bad) > 0 {
		t.Fatalf("检测到未追踪信号读取：%v", bad)
	}
	if bad := tt.StaticEffects(); len(bad) > 0 {
		t.Fatalf("检测到静态 Effect/Watch：%v", bad)
	}
}

func connectFromLanding(t *testing.T, tt *ui.Tester, wsURL string) {
	t.Helper()
	waitForUI(t, tt, "未连接引导页就绪", func() bool {
		_, ok := tt.Find(mobileURLPlaceholder)
		return ok
	})
	if err := tt.Focus(mobileURLPlaceholder); err != nil {
		t.Fatalf("聚焦连接地址输入框失败：%v", err)
	}
	tt.Type(wsURL)
	tt.Frame()
	if err := tt.Click("连接桌面端"); err != nil {
		t.Fatalf("点击连接桌面端失败：%v", err)
	}
	waitForUI(t, tt, "连接成功并完成初始同步", func() bool {
		return tt.HasText("已连接") && tt.HasText("暂无会话")
	})
}

func createFirstSession(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitForUI(t, tt, "新建会话按钮就绪", func() bool {
		_, ok := tt.Find("新建会话")
		return ok
	})
	if err := tt.Click("新建会话"); err != nil {
		t.Fatalf("点击新建会话失败：%v", err)
	}
	waitForUI(t, tt, "新建会话面板打开", func() bool {
		_, ok := tt.Find("创建会话")
		return ok
	})
	if err := tt.Click("创建会话"); err != nil {
		t.Fatalf("点击创建会话失败：%v", err)
	}
	waitForUI(t, tt, "进入对话页且新建面板收起", func() bool {
		_, ok := tt.Find(mobilePromptPlaceholder)
		return ok && !tt.HasText("创建会话")
	})
}

func sendMobilePrompt(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦消息输入框失败：%v", err)
	}
	tt.Type(text)
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("点击发送失败：%v", err)
	}
}

func writeSSEText(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	delta, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 50, "output_tokens": 12, "total_tokens": 62},
			"output": []map[string]any{{
				"type": "message", "role": "assistant",
				"content": []map[string]any{{"type": "output_text", "text": text}},
			}},
		},
	})
	fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", delta, completed)
}

func writeSSEWriteTool(w http.ResponseWriter, callID, path, content string) {
	w.Header().Set("Content-Type", "text/event-stream")
	args, _ := json.Marshal(map[string]string{"path": path, "content": content})
	added, _ := json.Marshal(map[string]any{
		"type": "response.output_item.added",
		"item": map[string]any{
			"type": "function_call", "id": "fc_m1", "call_id": callID, "name": "write",
		},
	})
	delta, _ := json.Marshal(map[string]any{
		"type": "response.function_call_arguments.delta", "item_id": "fc_m1", "delta": string(args),
	})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 40, "output_tokens": 10, "total_tokens": 50},
			"output": []map[string]any{{
				"type": "function_call", "id": "fc_m1", "call_id": callID,
				"name": "write", "arguments": string(args),
			}},
		},
	})
	fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: %s\n\n", added, delta, completed)
}

// 移动端黑盒端到端测试：明文 ws:// 建连、新建会话、远程触发桌面端工具写入、流式回复、
// 自由文本选择弹窗、触控滚动以及返回列表校验。
func TestMobileRemoteConnectCreateStreamAndToolE2E(t *testing.T) {
	var step atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if step.Add(1) == 1 {
			writeSSEWriteTool(w, "call-mobile-w", "mobile-remote.txt", "written-from-mobile\n")
			return
		}
		writeSSEText(w, "移动端远程回复完成")
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	_, tt := mountMobileApp(t)

	connectFromLanding(t, tt, stack.wsURL)
	createFirstSession(t, tt)
	sendMobilePrompt(t, tt, "请在桌面工作目录创建文件")

	waitForUI(t, tt, "流式回复完成", func() bool {
		return tt.HasText("请在桌面工作目录创建文件") && tt.HasText("移动端远程回复完成")
	})

	data, err := os.ReadFile(filepath.Join(stack.homeDir, "mobile-remote.txt"))
	if err != nil || string(data) != "written-from-mobile\n" {
		t.Fatalf("桌面端工作目录写入结果异常：%q（%v）", data, err)
	}

	// 验证自由文本选择弹窗可用。
	if err := tt.Click("选择文本"); err != nil {
		t.Fatalf("点击选择文本失败：%v", err)
	}
	waitForUI(t, tt, "自由选择文本面板显示", func() bool {
		return tt.HasText("自由选择文本") && tt.HasText("复制全部")
	})
	// 点击遮罩关闭面板并等待收起动画结束。
	tt.FingerDown(ui.Point{X: 195, Y: 40})
	tt.FingerUp(ui.Point{X: 195, Y: 40})
	waitForUI(t, tt, "自由选择文本面板收起", func() bool {
		return !tt.HasText("自由选择文本")
	})

	// 返回会话列表并模拟一次触控下滑手势，确认新会话已出现在桌面端列表中。
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("返回会话列表失败：%v", err)
	}
	waitForUI(t, tt, "返回后列出新建会话", func() bool {
		return tt.HasText("请在桌面工作目录创建文件")
	})
	tt.FingerDown(ui.Point{X: 195, Y: 260})
	tt.FingerMove(ui.Point{X: 195, Y: 380})
	tt.FingerUp(ui.Point{X: 195, Y: 380})
	tt.Frame()

	// 切换到另一台干净的桌面端实例，验证旧主机的会话缓存会被清空且不会串会话。
	stack2 := setupRemoteStack(t, llmSrv.URL)
	if err := tt.Click("远程连接"); err != nil {
		t.Fatalf("打开远程连接面板失败：%v", err)
	}
	waitForUI(t, tt, "远程连接面板打开", func() bool { return tt.HasText("重新连接") })
	if err := tt.Focus(mobileURLPlaceholder); err != nil {
		t.Fatalf("聚焦连接地址输入框失败：%v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type(stack2.wsURL)
	tt.Frame()
	if err := tt.Click("重新连接"); err != nil {
		t.Fatalf("点击重新连接失败：%v", err)
	}
	waitForUI(t, tt, "切换桌面端后旧会话已清空", func() bool {
		return tt.HasText("暂无会话") && !tt.HasText("请在桌面工作目录创建文件")
	})

	assertReactiveHealth(t, tt)
}

// 移动端黑盒端到端测试：通过会话设置面板远程切换模型、取消运行中的轮次，
// 以及在桌面端重连后经 OpenSession + ListHistory 自动追平离线期间完成的回复。
func TestMobileRemoteConfigCancelAndReconnectCatchupE2E(t *testing.T) {
	var (
		mu             sync.Mutex
		seenModels     []string
		reqNum         atomic.Int32
		cancelStarted  = make(chan struct{})
		catchupStarted = make(chan struct{})
		releaseCatchup = make(chan struct{})
	)
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &payload)
		mu.Lock()
		seenModels = append(seenModels, payload.Model)
		mu.Unlock()

		switch reqNum.Add(1) {
		case 1:
			writeSSEText(w, "已使用切换后的模型回复")
		case 2:
			close(cancelStarted)
			<-r.Context().Done()
		default:
			close(catchupStarted)
			select {
			case <-releaseCatchup:
				writeSSEText(w, "断连期间桌面端后台完成的回复")
			case <-r.Context().Done():
			}
		}
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	app, tt := mountMobileApp(t)

	connectFromLanding(t, tt, stack.wsURL)
	createFirstSession(t, tt)

	// 1. 打开会话设置面板并将模型从 m1 切换为 m2。
	if err := tt.Click("会话设置"); err != nil {
		t.Fatalf("打开会话设置失败：%v", err)
	}
	waitForUI(t, tt, "模型列表呈现", func() bool { return tt.HasText("Model Two") })
	if err := tt.Click("Model Two"); err != nil {
		t.Fatalf("切换模型失败：%v", err)
	}
	tt.FingerDown(ui.Point{X: 195, Y: 30})
	tt.FingerUp(ui.Point{X: 195, Y: 30})
	waitForUI(t, tt, "会话设置面板收起", func() bool {
		return !tt.HasText("Model Two")
	})

	sendMobilePrompt(t, tt, "验证远程模型切换")
	waitForUI(t, tt, "切换后模型回复送达", func() bool {
		return tt.HasText("已使用切换后的模型回复")
	})
	mu.Lock()
	gotModel := ""
	if len(seenModels) > 0 {
		gotModel = seenModels[0]
	}
	mu.Unlock()
	if gotModel != "m2" {
		t.Fatalf("期望使用切换后的模型 m2，实际收到 %q", gotModel)
	}

	// 2. 发送阻塞请求后在移动端点击停止，验证远端轮次取消。
	sendMobilePrompt(t, tt, "测试取消运行")
	select {
	case <-cancelStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("等待阻塞请求进入 LLM 超时")
	}
	waitForUI(t, tt, "显示运行中与停止按钮", func() bool {
		_, ok := tt.Find("停止")
		return ok && tt.HasText("正在运行…")
	})
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("点击停止失败：%v", err)
	}
	waitForUI(t, tt, "运行已停止", func() bool { return !tt.HasText("正在运行…") })

	// 3. 发送第三条消息，在运行中断开桌面端 WS 服务并让桌面端核心在后台完成该轮，
	// 再重启同端口 WS 服务并触发移动端回前台自动重连，验证自动追平离线回复。
	sendMobilePrompt(t, tt, "测试断连重连追平")
	select {
	case <-catchupStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("等待第三轮请求进入 LLM 超时")
	}
	if err := stack.wsServer.Stop(context.Background()); err != nil {
		t.Fatalf("停止 ws.Server 失败：%v", err)
	}
	waitForUI(t, tt, "移动端感知断连横幅", func() bool {
		return tt.HasText("重新连接")
	})

	// 放行桌面端后台轮次并重新在原端口启动 ws.Server。
	close(releaseCatchup)
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 ws.Server 失败：%v", err)
	}
	app.SimulateForeground()

	waitForUI(t, tt, "重连后自动追平后台完成回复", func() bool {
		return tt.HasText("断连期间桌面端后台完成的回复") && !tt.HasText("重新连接")
	})
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "断连期间桌面端后台完成的回复") {
		t.Fatal("重连追平后未找到离线回复")
	}
	assertReactiveHealth(t, tt)
}
