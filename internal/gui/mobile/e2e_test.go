package mobile_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/gui/mobile"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/store"
	"github.com/gvenusleo/atlas/internal/ws"
)

const (
	mobilePairPlaceholder   = "粘贴配对码"
	mobilePromptPlaceholder = "输入消息…"
)

type remoteStack struct {
	homeDir  string
	atlasDir string
	hub      *hub.Hub
	wsServer *ws.Server
	auth     *ws.AuthStore
	addr     string
	wsURL    string
	fp       string
}

func (s *remoteStack) newPairingURI(t *testing.T) string {
	t.Helper()
	p, err := s.auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatalf("生成配对码失败：%v", err)
	}
	return ws.BuildPairingURI(s.wsURL, s.fp, p.Code)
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
	auth, err := ws.OpenAuthStore(atlasDir)
	if err != nil {
		t.Fatal(err)
	}
	srv := ws.NewServer(h.Connect, ws.ServerOptions{
		CertDir:    atlasDir,
		Auth:       auth,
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
		hub:      h,
		wsServer: srv,
		auth:     auth,
		addr:     st.Addr,
		wsURL:    st.URLs[0],
		fp:       st.Fingerprint,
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

func pairFromLanding(t *testing.T, tt *ui.Tester, pairingURI string) {
	t.Helper()
	waitForUI(t, tt, "配对引导页仅保留扫码与配对码入口", func() bool {
		_, ok := tt.Find(mobilePairPlaceholder)
		return ok && tt.HasText("扫码配对") && !tt.HasText("手动填写连接参数")
	})
	if err := tt.Focus(mobilePairPlaceholder); err != nil {
		t.Fatalf("聚焦配对码输入框失败：%v", err)
	}
	tt.Type(pairingURI)
	tt.Frame()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("点击配对失败：%v", err)
	}
	waitForUI(t, tt, "TLS 配对建连成功并直达底部输入栏的空白主页", func() bool {
		inputRect, hasInput := tt.Find(mobilePromptPlaceholder)
		_, hasTopMore := tt.Find("会话操作")
		return tt.HasText("今天想做点什么？") && hasInput && inputRect.Y > 600 &&
			tt.HasText("Model One") && !hasTopMore && !tt.HasText("上下文 0%")
	})
}

func openDrawer(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("会话列表"); err != nil {
		t.Fatalf("打开左侧会话抽屉失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "左侧会话抽屉展开", func() bool {
		return tt.HasText("设置") && tt.HasText("新建会话") && tt.HasText("搜索")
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

	pairFromLanding(t, tt, stack.newPairingURI(t))
	sendMobilePrompt(t, tt, "请在桌面工作目录创建文件")

	waitForUI(t, tt, "流式回复与桌面同源工具步骤完成", func() bool {
		return tt.HasText("请在桌面工作目录创建文件") &&
			tt.HasText("移动端远程回复完成") &&
			tt.HasText("已创建") && tt.HasText("+1")
	})

	data, err := os.ReadFile(filepath.Join(stack.homeDir, "mobile-remote.txt"))
	if err != nil || string(data) != "written-from-mobile\n" {
		t.Fatalf("桌面端工作目录写入结果异常：%q（%v）", data, err)
	}

	// 验证精简会话区：无「选择文本」按钮、复制按钮仅纯图标（方形热区且无文本子节点）、顶栏无新建会话入口。
	if _, hasSelect := tt.Find("选择文本"); hasSelect {
		t.Fatal("会话区不应保留「选择文本」按钮")
	}
	copyRect, hasCopyBtn := tt.Find("复制")
	if !hasCopyBtn {
		t.Fatal("消息操作栏应保留纯图标复制按钮")
	}
	if copyRect.W != copyRect.H || copyRect.W > 36 {
		t.Fatalf("复制按钮应为紧凑方形纯图标按钮，实际尺寸 %.1fx%.1f", copyRect.W, copyRect.H)
	}
	if _, hasTopNew := tt.Find("新建会话"); hasTopNew {
		t.Fatal("会话顶栏不应保留新建会话按钮")
	}

	// 打开左侧会话抽屉，确认新会话已出现在桌面端列表中，并支持进入设置页。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉列出新建会话", func() bool {
		return tt.HasText("请在桌面工作目录创建文件")
	})

	// 在已连接桌面端 A 时进入独立全屏设置页并提交无效配对码，应仅提示配对码无效且不破坏桌面端 A；
	// 随后改用桌面端 B 的有效配对码，验证旧主机会话缓存被清空且回到新主机空白主页。
	stack2 := setupRemoteStack(t, llmSrv.URL)
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开独立设置页失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "独立全屏设置页打开", func() bool {
		_, hasBack := tt.Find("返回")
		return hasBack && tt.HasText("远程连接") && tt.HasText("重新配对") && tt.HasText("外观")
	})
	if err := tt.Click("重新配对"); err != nil {
		t.Fatalf("展开重新配对表单失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "重新配对表单展开", func() bool {
		_, ok := tt.Find(mobilePairPlaceholder)
		return ok && tt.HasText("扫码配对")
	})
	badURI := ws.BuildPairingURI(stack2.wsURL, stack2.fp, "00000000000000000000000000000000")
	if err := tt.Focus(mobilePairPlaceholder); err != nil {
		t.Fatalf("聚焦配对码输入框失败：%v", err)
	}
	tt.Type(badURI)
	tt.Frame()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("点击配对失败：%v", err)
	}
	waitForUI(t, tt, "无效配对码提示且原连接保持已连接", func() bool {
		return tt.HasText("配对码无效或已过期，请在桌面端重新生成") &&
			tt.HasText("已连接") && !tt.HasText("授权失效")
	})

	if err := tt.Focus(mobilePairPlaceholder); err != nil {
		t.Fatalf("重新聚焦配对码输入框失败：%v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type(stack2.newPairingURI(t))
	tt.Frame()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("点击配对失败：%v", err)
	}
	waitForUI(t, tt, "切换桌面端后回到新主机空白主页", func() bool {
		return tt.HasText("今天想做点什么？") && !tt.HasText("请在桌面工作目录创建文件")
	})
	tt.Advance(time.Second)
	openDrawer(t, tt)
	waitForUI(t, tt, "新主机抽屉中无旧会话", func() bool {
		return tt.HasText("没有会话") && !tt.HasText("请在桌面工作目录创建文件")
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

	pairFromLanding(t, tt, stack.newPairingURI(t))

	// 1. 点击底部模型配置胶囊打开「模型与思考深度」面板，选中无思考选项的 Model Two 后自动收起。
	if err := tt.Click("模型配置"); err != nil {
		t.Fatalf("打开模型配置失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "模型列表呈现", func() bool {
		return tt.HasText("模型与思考深度") && tt.HasText("Model Two")
	})
	if err := tt.Click("Model Two"); err != nil {
		t.Fatalf("切换模型失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "无思考选项模型选中后自动收起面板", func() bool {
		return !tt.HasText("模型与思考深度") && tt.HasText("Model Two")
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
		_, ok := tt.Find("停止当前轮")
		return ok && tt.HasText("运行中")
	})
	if err := tt.Click("停止当前轮"); err != nil {
		t.Fatalf("点击停止失败：%v", err)
	}
	waitForUI(t, tt, "运行已停止", func() bool { return !tt.HasText("运行中") })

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
		_, ok := tt.Find("重新连接")
		return ok
	})

	// 放行桌面端后台轮次并重新在原端口启动 ws.Server。
	close(releaseCatchup)
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 ws.Server 失败：%v", err)
	}
	app.SimulateForeground()

	waitForUI(t, tt, "重连后自动追平后台完成回复", func() bool {
		_, hasRetry := tt.Find("重新连接")
		return tt.HasText("断连期间桌面端后台完成的回复") && !hasRetry
	})
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "断连期间桌面端后台完成的回复") {
		t.Fatal("重连追平后未找到离线回复")
	}

	// 4. 在桌面端撤销当前移动设备授权，验证移动端被即时踢下线并提示重新配对，回前台不静默重连。
	devices := stack.auth.ListDevices()
	if len(devices) != 1 {
		t.Fatalf("期望 1 台已配对设备，实际 %d", len(devices))
	}
	if err := stack.wsServer.RevokeDevice(devices[0].ID); err != nil {
		t.Fatalf("桌面端撤销设备失败：%v", err)
	}
	waitForUI(t, tt, "移动端感知设备授权被撤销", func() bool {
		return tt.HasText("设备授权已被桌面端撤销，请重新配对") && tt.HasText("重新配对")
	})
	app.SimulateForeground()
	tt.Frame()
	if stack.wsServer.Status().Clients != 0 {
		t.Fatalf("设备被撤销后回前台不应自动重连，当前在线数 = %d", stack.wsServer.Status().Clients)
	}
	assertReactiveHealth(t, tt)
}

// 移动端安全区与软键盘布局回归测试：MyGo 根节点已自动应用窗口 SafeArea，
// 页面与输入栏不得重复叠加顶部/底部安全区，弹出软键盘后发送栏应紧贴键盘上方。
func TestMobileSafeAreaNoDoubleInsetE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	_, tt := mountMobileApp(t)

	// 未连接引导页顶栏按钮应紧贴状态栏安全区（59），不得重复叠加到 118+。
	settingsBtn, ok := tt.Find("设置")
	if !ok {
		t.Fatal("未找到引导页顶部设置按钮")
	}
	if settingsBtn.Y >= 95 {
		t.Fatalf("引导页 TopBar 顶部位置 = %.1f，存在 SafeArea.Top 重复留白", settingsBtn.Y)
	}
	// 验证独立全屏设置页（Router 推入）正确避让顶部安全区并可平滑返回。
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开独立设置页失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "独立设置页就绪", func() bool {
		_, hasBack := tt.Find("返回")
		return hasBack && tt.HasText("外观")
	})
	backBtn, _ := tt.Find("返回")
	if backBtn.Y < 59 || backBtn.Y >= 95 {
		t.Fatalf("独立设置页返回按钮顶部位置 = %.1f，期望位于安全区 [59, 95)", backBtn.Y)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("从独立设置页返回失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "返回引导页", func() bool {
		_, hasBack := tt.Find("返回")
		return !hasBack
	})

	pairFromLanding(t, tt, stack.newPairingURI(t))
	sendMobilePrompt(t, tt, "验证安全区布局")
	waitForUI(t, tt, "进入对话流并收到回复", func() bool {
		return tt.HasText("ok")
	})

	// 模拟系统弹出 320 DIP 高的软键盘：窗口高 844，键盘顶边位于 Y = 524。
	tt.SetInsets(59, 0, 320, 0)
	tt.Frame()

	drawerBtn, ok := tt.Find("会话列表")
	if !ok {
		t.Fatal("未找到对话页顶部会话列表按钮")
	}
	if drawerBtn.Y >= 95 {
		t.Fatalf("对话页 TopBar 顶部位置 = %.1f，存在 SafeArea.Top 重复留白", drawerBtn.Y)
	}

	sendBtn, ok := tt.Find("发送")
	if !ok {
		t.Fatal("未找到对话页发送按钮")
	}
	const keyboardTop = 844 - 320
	gap := keyboardTop - (sendBtn.Y + sendBtn.H)
	if gap < 0 || gap > 64 {
		t.Fatalf("软键盘弹出后发送按钮底边 = %.1f，距键盘顶边(%d) 间隙 %.1f 超出预期，疑似重复叠加 SafeArea.Bottom",
			sendBtn.Y+sendBtn.H, keyboardTop, gap)
	}
	assertReactiveHealth(t, tt)
}

type turnDoneSubscriber struct {
	done chan struct{}
}

func (s *turnDoneSubscriber) Receive(n protocol.Notification) {
	if u, ok := n.Update.(protocol.RunStateUpdate); ok && !u.Running {
		select {
		case s.done <- struct{}{}:
		default:
		}
	}
}

func findButtonByPrefix(tt *ui.Tester, prefix string) (ui.AccessInfo, bool) {
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && strings.HasPrefix(a.Name, prefix) {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

func seedSessionTurns(
	t *testing.T, h *hub.Hub, cwd, prefix string, turns int,
) string {
	t.Helper()
	sub := &turnDoneSubscriber{done: make(chan struct{}, 1)}
	svc := h.Connect(sub)

	resp, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatalf("预置会话失败：%v", err)
	}
	defer func() {
		_ = svc.CloseSession(context.Background(), protocol.CloseSessionRequest{SessionID: resp.SessionID})
	}()
	for i := 1; i <= turns; i++ {
		_, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
			SessionID: resp.SessionID,
			Prompt:    []protocol.ContentBlock{protocol.Text(fmt.Sprintf("%s-%d", prefix, i))},
		})
		if err != nil {
			t.Fatalf("预置第 %d 轮消息失败：%v", i, err)
		}
		select {
		case <-sub.done:
		case <-time.After(5 * time.Second):
			t.Fatalf("等待第 %d 轮预置消息完成超时", i)
		}
	}
	return resp.SessionID
}

// 移动端与桌面端对齐黑盒端到端测试：
// 1. 同名目录分组自动补上一级目录消歧；
// 2. 去掉常驻「加载更早消息」按钮，滚动近顶自动无感加载更早历史；
// 3. 底栏展示合并后的「模型 + 思考深度」与上下文圆环，点击圆环打开含分段图例的用量 Sheet；
// 4. 运行中输入时同时保留「下一轮发送」与「停止」按钮；
// 5. 删除会话需经二次确认，取消保留会话、确认删除；
// 6. 独立设置页原生分段控件与带同心色标的配色卡片可切换。
func TestMobileDesktopParityAndAutoHistoryE2E(t *testing.T) {
	var (
		blockNext atomic.Bool
		blocked   = make(chan struct{})
		done      = make(chan struct{})
	)
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blockNext.Load() {
			select {
			case <-blocked:
			default:
				close(blocked)
			}
			select {
			case <-r.Context().Done():
			case <-done:
			}
			return
		}
		writeSSEText(w, "ok")
	}))
	t.Cleanup(func() {
		close(done)
		llmSrv.Close()
	})

	stack := setupRemoteStack(t, llmSrv.URL)
	// 为默认模型开启思考深度配置，验证底栏合并显示「Model One High」。
	settings := fmt.Sprintf(`{
		"default_model": "p/m1",
		"default_thinking": "high",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m1": {
						"name": "Model One",
						"context_window": 64000,
						"reasoning_options": [{"type": "effort", "values": ["low", "high"]}]
					},
					"m2": {"name": "Model Two", "context_window": 128000}
				}
			}
		}
	}`, llmSrv.URL)
	settingsPath := filepath.Join(stack.atlasDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	dirA := filepath.Join(stack.homeDir, "alpha", "proj")
	dirB := filepath.Join(stack.homeDir, "beta", "proj")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 预置 105 轮历史（>200 条记录，确保首屏加载后 Oldest > 1）以及第二个同名末段目录的会话。
	seedSessionTurns(t, stack.hub, dirA, "历史消息", 105)
	seedSessionTurns(t, stack.hub, dirB, "短会话", 1)

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	// 1. 验证空白主页底栏合并展示模型与思考深度。
	waitForUI(t, tt, "底栏合并显示模型与思考深度", func() bool {
		return tt.HasText("Model One High")
	})

	// 2. 验证独立设置页原生分段控件与带色标配色卡片。
	openDrawer(t, tt)
	waitForUI(t, tt, "同名目录自动补父目录消歧", func() bool {
		return tt.HasText("alpha/proj") && tt.HasText("beta/proj")
	})
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开独立设置页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "设置页展示外观分段与配色卡片", func() bool {
		return tt.HasText("深色") && tt.HasText("Flexoki")
	})
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("切换深色外观失败：%v", err)
	}
	if err := tt.Click("Flexoki"); err != nil {
		t.Fatalf("切换配色方案失败：%v", err)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("返回主页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "设置页关闭回到主页", func() bool {
		_, hasBack := tt.Find("返回")
		return !hasBack
	})

	// 3. 打开 105 轮长会话，验证无常驻「加载更早消息」按钮，上滑至顶自动加载第 1 轮。
	openDrawer(t, tt)
	if err := tt.Click("历史消息-1"); err != nil {
		t.Fatalf("打开长会话失败：%v", err)
	}
	waitForUI(t, tt, "长会话加载最近一页且无常驻加载更早按钮", func() bool {
		return tt.HasText("历史消息-105") && !tt.HasText("加载更早消息")
	})
	// 向上滚动至顶部触发自动分页加载更早记录。
	for range 30 {
		tt.Scroll(ui.Point{X: 195, Y: 400}, 0, -2400)
		tt.Frame()
		if tt.HasText("历史消息-1") {
			break
		}
	}
	waitForUI(t, tt, "滚近顶部自动加载最早消息", func() bool {
		return tt.HasText("历史消息-1") && !tt.HasText("加载更早消息")
	})

	// 4. 验证上下文圆环按钮可点击打开含分类明细的用量 Sheet。
	var usageBtn ui.AccessInfo
	waitForUI(t, tt, "上下文圆环按钮出现", func() bool {
		var ok bool
		usageBtn, ok = findButtonByPrefix(tt, "上下文已用 ")
		return ok
	})
	if err := tt.Click(usageBtn.Name); err != nil {
		t.Fatalf("点击上下文圆环失败：%v", err)
	}
	waitForUI(t, tt, "上下文与用量 Sheet 展示明细", func() bool {
		return tt.HasText("上下文与用量") && tt.HasText("系统") && tt.HasText("消息")
	})
	// 点击 Sheet 顶部空白遮罩关闭用量 Sheet。
	tt.FingerDown(ui.Point{X: 195, Y: 30})
	tt.FingerUp(ui.Point{X: 195, Y: 30})
	waitForUI(t, tt, "用量 Sheet 收起", func() bool {
		return !tt.HasText("上下文与用量")
	})

	// 5. 运行中输入文字时，验证「下一轮发送」与「停止」按钮同时存在。
	blockNext.Store(true)
	sendMobilePrompt(t, tt, "阻塞轮次")
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("等待阻塞请求超时")
	}
	waitForUI(t, tt, "进入运行态并切换排队占位提示", func() bool {
		_, hasInput := tt.Find("输入要排队发送的消息…")
		return hasInput
	})
	if err := tt.Focus("输入要排队发送的消息…"); err != nil {
		t.Fatalf("聚焦输入框失败：%v", err)
	}
	tt.Type("排队下一轮")
	waitForUI(t, tt, "运行中打字时同时保留下一轮发送与停止按钮", func() bool {
		_, hasQueueSend := tt.Find("下一轮发送")
		_, hasStop := tt.Find("停止当前轮")
		return hasQueueSend && hasStop
	})
	if err := tt.Click("停止当前轮"); err != nil {
		t.Fatalf("点击停止失败：%v", err)
	}
	waitForUI(t, tt, "停止完成", func() bool {
		_, hasStop := tt.Find("停止当前轮")
		return !hasStop
	})

	// 6. 验证删除会话走二次确认：经顶栏「会话操作」菜单点删除，取消保留会话、再确认删除回空白主页。
	if err := tt.Click("会话操作"); err != nil {
		t.Fatalf("打开会话操作菜单失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "会话操作菜单展示删除会话入口", func() bool {
		return tt.HasText("删除此会话…")
	})
	if err := tt.Click("删除此会话…"); err != nil {
		t.Fatalf("点击删除会话失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "弹出删除二次确认 Sheet", func() bool {
		return tt.HasText("删除这个会话？") && tt.HasText("删除后无法恢复")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消删除失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "取消后保留原会话", func() bool {
		return !tt.HasText("删除这个会话？") && !tt.HasText("今天想做点什么？")
	})
	if err := tt.Click("会话操作"); err != nil {
		t.Fatalf("再次打开会话操作菜单失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "会话操作菜单就绪", func() bool { return tt.HasText("删除此会话…") })
	if err := tt.Click("删除此会话…"); err != nil {
		t.Fatalf("点击删除会话失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "确认弹窗再次出现", func() bool { return tt.HasText("删除这个会话？") })
	if err := tt.Click("删除会话"); err != nil {
		t.Fatalf("确认删除失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "确认删除后回到空白主页", func() bool {
		return tt.HasText("今天想做点什么？")
	})

	assertReactiveHealth(t, tt)
}

type localOnlySpyService struct {
	protocol.Service
	mu         sync.Mutex
	deleteReqs []protocol.DeleteSessionRequest
}

func (s *localOnlySpyService) ListSessions(
	_ context.Context, _ protocol.ListSessionsRequest,
) (protocol.ListSessionsResponse, error) {
	return protocol.ListSessionsResponse{
		Sessions: []protocol.SessionInfo{{
			SessionID:    "acp:ext:remote-1",
			AgentID:      "ext",
			AgentName:    "ExtAgent",
			Cwd:          "/tmp/ext",
			Title:        "外部只读会话",
			Capabilities: protocol.SessionCapabilities{Delete: false, Rename: false},
		}},
	}, nil
}

func (s *localOnlySpyService) NewSession(
	_ context.Context, req protocol.NewSessionRequest,
) (protocol.NewSessionResponse, error) {
	return protocol.NewSessionResponse{
		SessionID: "draft-1",
		State: protocol.SessionState{
			Cwd: req.Cwd,
		},
	}, nil
}

func (s *localOnlySpyService) CloseSession(
	_ context.Context, _ protocol.CloseSessionRequest,
) error {
	return nil
}

func (s *localOnlySpyService) OpenSession(
	_ context.Context, _ protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	return protocol.OpenSessionResponse{
		State: protocol.SessionState{
			AgentID:      "ext",
			AgentName:    "ExtAgent",
			Cwd:          "/tmp/ext",
			Title:        "外部只读会话",
			Capabilities: protocol.SessionCapabilities{Delete: false, Rename: false},
		},
	}, nil
}

func (s *localOnlySpyService) ListHistory(
	_ context.Context, _ protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	return protocol.ListHistoryResponse{
		Updates: []protocol.Update{
			protocol.UserMessageChunk{
				MessageID: "u1", Seq: 1, Content: protocol.Text("外部提问"),
			},
		},
		Oldest: 1,
	}, nil
}

func (s *localOnlySpyService) ListAgents(
	_ context.Context, _ protocol.ListAgentsRequest,
) (protocol.ListAgentsResponse, error) {
	return protocol.ListAgentsResponse{
		Agents: []protocol.AgentInfo{{
			ID: "ext", Name: "ExtAgent", Kind: protocol.AgentACP, Status: protocol.AgentReady,
		}},
	}, nil
}

func (s *localOnlySpyService) DeleteSession(
	_ context.Context, req protocol.DeleteSessionRequest,
) error {
	s.mu.Lock()
	s.deleteReqs = append(s.deleteReqs, req)
	s.mu.Unlock()
	return nil
}

func TestMobileConnRevPreservesFocusClearPairingConfirmAndLocalOnlyE2E(t *testing.T) {
	// 1. 构造带只读外部会话的 ws.Server，同时覆盖断连保活、清除配对确认与 LocalOnly 透传。
	dir := t.TempDir()
	auth, err := ws.OpenAuthStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	spy := &localOnlySpyService{}
	srv := ws.NewServer(func(protocol.Subscriber) protocol.Service { return spy }, ws.ServerOptions{
		CertDir:    dir,
		Auth:       auth,
		DefaultCwd: func() string { return "/tmp/ext" },
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})

	p, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	uri := ws.BuildPairingURI(st.URLs[0], st.Fingerprint, p.Code)

	_, tt := mountMobileApp(t)
	waitForUI(t, tt, "配对引导页就绪", func() bool {
		_, ok := tt.Find(mobilePairPlaceholder)
		return ok
	})
	if err := tt.Focus(mobilePairPlaceholder); err != nil {
		t.Fatalf("聚焦配对码输入框失败：%v", err)
	}
	tt.Type(uri)
	tt.Frame()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("点击配对失败：%v", err)
	}
	waitForUI(t, tt, "进入空白主页", func() bool {
		return tt.HasText("今天想做点什么？")
	})

	// 打开外部会话并点击从列表移除，验证透传 LocalOnly: true。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉展示外部只读会话", func() bool {
		return tt.HasText("外部只读会话")
	})
	if err := tt.Click("外部只读会话"); err != nil {
		t.Fatalf("点击外部只读会话失败：%v", err)
	}
	waitForUI(t, tt, "进入外部只读会话且顶栏不显示 Agent 徽章", func() bool {
		return tt.HasText("外部提问") && !tt.HasText("ExtAgent")
	})
	if err := tt.Click("会话操作"); err != nil {
		t.Fatalf("打开会话操作菜单失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "展示从列表移除入口", func() bool {
		return tt.HasText("从列表移除…")
	})
	if err := tt.Click("从列表移除…"); err != nil {
		t.Fatalf("点击从列表移除失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "弹出移除确认框", func() bool {
		return tt.HasText("从列表移除这个会话？")
	})
	if err := tt.Click("从列表移除"); err != nil {
		t.Fatalf("确认从列表移除失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "移除后返回空白主页", func() bool {
		return tt.HasText("今天想做点什么？")
	})
	tt.Advance(300 * time.Millisecond)
	spy.mu.Lock()
	reqs := append([]protocol.DeleteSessionRequest(nil), spy.deleteReqs...)
	spy.mu.Unlock()
	if len(reqs) != 1 || !reqs[0].LocalOnly {
		t.Fatalf("外部只读会话移除必须携带 LocalOnly=true，实际请求：%+v", reqs)
	}

	// 2. 聚焦输入框并输入草稿，随后关闭服务端触发 connRev 变化，验证工作区未重建（输入框仍保持焦点）。
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦输入框失败：%v", err)
	}
	tt.Type("断连不丢焦点")
	tt.Frame()
	if !tt.Focused(mobilePromptPlaceholder) {
		t.Fatal("断连前输入框应处于聚焦状态")
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = srv.Stop(stopCtx)
	cancel()
	waitForUI(t, tt, "顶部出现重连横幅", func() bool {
		return tt.HasText("重新连接")
	})
	if !tt.Focused(mobilePromptPlaceholder) {
		t.Fatal("连接状态变化不应重建 workspaceView 导致输入框丢失焦点")
	}

	// 3. 进入设置页点击「清除配对」应先弹出二次确认 Sheet，取消不清除，确认后才清空。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉设置入口可见", func() bool { return tt.HasText("设置") })
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开设置页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "设置页展示清除配对", func() bool { return tt.HasText("清除配对…") })
	if err := tt.Click("清除配对…"); err != nil {
		t.Fatalf("点击清除配对失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "弹出清除配对二次确认", func() bool {
		return tt.HasText("清除配对信息？")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消清除配对失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "取消后保留配对状态", func() bool {
		return !tt.HasText("清除配对信息？") && tt.HasText("清除配对…")
	})
	if err := tt.Click("清除配对…"); err != nil {
		t.Fatalf("再次点击清除配对失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "二次确认再次出现", func() bool { return tt.HasText("清除配对信息？") })
	if err := tt.Click("确认清除"); err != nil {
		t.Fatalf("确认清除配对失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "清除后回到连接桌面端引导页", func() bool {
		return tt.HasText("连接桌面端")
	})

	assertReactiveHealth(t, tt)
}

type subFunc func(protocol.Notification)

func (f subFunc) Receive(n protocol.Notification) { f(n) }

// 移动端黑盒端到端测试：桌面端已有会话正在运行一轮时，移动端刚配对建连、仅打开左侧抽屉
// （不点进该会话）即可看到「运行中」指示；轮次结束与后续桌面端再次发起运行时，抽屉无需重进即可实时同步。
func TestMobileDrawerShowsDesktopRunningSessionE2E(t *testing.T) {
	var (
		mu      sync.Mutex
		turnNum int
		hold    chan struct{}
		entered chan struct{}
	)
	setHold := func() (enterCh chan struct{}, release func()) {
		enterCh = make(chan struct{})
		relCh := make(chan struct{})
		release = sync.OnceFunc(func() { close(relCh) })
		t.Cleanup(release)
		mu.Lock()
		entered = enterCh
		hold = relCh
		mu.Unlock()
		return enterCh, release
	}

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		turnNum++
		cur := turnNum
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
		writeSSEText(w, fmt.Sprintf("桌面第 %d 轮回复", cur))
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	doneCh := make(chan struct{}, 4)
	desktop := stack.hub.Connect(subFunc(func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.RunStateUpdate); ok && !u.Running {
			doneCh <- struct{}{}
		}
	}))
	created, err := desktop.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: stack.homeDir})
	if err != nil {
		t.Fatalf("桌面端新建会话失败：%v", err)
	}
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("桌面运行中的会话")},
	}); err != nil {
		t.Fatalf("桌面端发送首轮失败：%v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端首轮完成超时")
	}

	// 启动桌面端第 2 轮并阻塞在模型请求中，再让移动端首次连接并只打开抽屉。
	enter2, release2 := setHold()
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第二轮执行中")},
	}); err != nil {
		t.Fatalf("桌面端发送第二轮失败：%v", err)
	}
	select {
	case <-enter2:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第二轮进入模型请求超时")
	}

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	openDrawer(t, tt)
	waitForUI(t, tt, "未点开会话时抽屉直接显示运行中指示", func() bool {
		_, hasRunning := tt.Find("运行中")
		return tt.HasText("桌面运行中的会话") && hasRunning
	})

	// 放行第 2 轮，抽屉应自动清除运行中指示。
	release2()
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第二轮结束超时")
	}
	waitForUI(t, tt, "桌面端轮次结束后抽屉清除运行中指示", func() bool {
		_, hasRunning := tt.Find("运行中")
		return tt.HasText("桌面运行中的会话") && !hasRunning
	})

	// 移动端保持未点开该会话状态，桌面端发起第 3 轮，抽屉应经 SessionListUpdate 实时亮起运行中。
	enter3, release3 := setHold()
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第三轮实时同步")},
	}); err != nil {
		t.Fatalf("桌面端发送第三轮失败：%v", err)
	}
	select {
	case <-enter3:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第三轮进入模型请求超时")
	}
	waitForUI(t, tt, "桌面端再次启动后抽屉实时亮起运行中指示", func() bool {
		_, hasRunning := tt.Find("运行中")
		return hasRunning
	})

	release3()
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第三轮结束超时")
	}
	waitForUI(t, tt, "第三轮结束后抽屉再次清除运行中指示", func() bool {
		_, hasRunning := tt.Find("运行中")
		return !hasRunning
	})

	// 回归测试：移动端缓存过后台运行中会话后发生断连，桌面端在断连期间跑完该轮，
	// 移动端重连后抽屉不得卡在旧运行态，且桌面端再次启动时仍能实时亮起运行中。
	enter4, release4 := setHold()
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第四轮断连回归")},
	}); err != nil {
		t.Fatalf("桌面端发送第四轮失败：%v", err)
	}
	select {
	case <-enter4:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第四轮进入模型请求超时")
	}
	if err := tt.Click("桌面运行中的会话"); err != nil {
		t.Fatalf("打开运行中会话失败：%v", err)
	}
	waitForUI(t, tt, "进入运行中会话并显示停止按钮", func() bool {
		_, hasStop := tt.Find("停止当前轮")
		return hasStop
	})
	openDrawer(t, tt)
	if err := tt.Click("新建会话"); err != nil {
		t.Fatalf("切回新建空白主页失败：%v", err)
	}
	waitForUI(t, tt, "回到空白主页，原会话留在后台缓存", func() bool {
		return tt.HasText("今天想做点什么？")
	})

	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	if err := stack.wsServer.Stop(stopCtx); err != nil {
		cancelStop()
		t.Fatalf("停止 wsServer 失败：%v", err)
	}
	cancelStop()
	waitForUI(t, tt, "断连后展示重新连接横幅", func() bool {
		return tt.HasText("重新连接")
	})

	// 断连期间放行第 4 轮，随后重启服务端并重连。
	release4()
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第四轮结束超时")
	}
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 wsServer 失败：%v", err)
	}
	if err := tt.Click("重新连接"); err != nil {
		t.Fatalf("点击重新连接失败：%v", err)
	}
	waitForUI(t, tt, "重连恢复成功", func() bool {
		return !tt.HasText("重新连接") && tt.HasText("今天想做点什么？")
	})

	openDrawer(t, tt)
	waitForUI(t, tt, "重连后后台已完成会话不得卡在运行中", func() bool {
		_, hasRunning := tt.Find("运行中")
		return tt.HasText("桌面运行中的会话") && !hasRunning
	})

	// 同一后台未重开缓存会话再次由桌面端启动，抽屉应实时亮起运行中并在结束后清除。
	enter5, release5 := setHold()
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第五轮重连后再启动")},
	}); err != nil {
		t.Fatalf("桌面端发送第五轮失败：%v", err)
	}
	select {
	case <-enter5:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第五轮进入模型请求超时")
	}
	waitForUI(t, tt, "重连后后台缓存会话再次运行时抽屉亮起运行中", func() bool {
		_, hasRunning := tt.Find("运行中")
		return hasRunning
	})

	release5()
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第五轮结束超时")
	}
	waitForUI(t, tt, "第五轮结束后抽屉清除运行中", func() bool {
		_, hasRunning := tt.Find("运行中")
		return !hasRunning
	})

	assertReactiveHealth(t, tt)
}

func longPressLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("长按目标 %q 未找到，当前可见文本：%q", label, tt.Texts())
	}
	pt := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.FingerDown(pt)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(pt)
	tt.Advance(300 * time.Millisecond)
}

// 移动端交互升级黑盒端到端测试：
// 1. 左侧抽屉会话行长按弹出紧凑操作菜单并完成重命名，目录分组头长按支持在该目录新建会话；
// 2. 抽屉支持手指左滑跟手拖关；
// 3. 独立全屏搜索页自动聚焦、展示最近会话、支持多词过滤、选后回主页并复位查询词；
// 4. 独立工作目录选择器与内置「模型与思考深度」分段条联动。
func TestMobileUXLongPressSearchAndPickersE2E(t *testing.T) {
	var (
		mu          sync.Mutex
		seenEffort  string
		seenModelID string
	)
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Model     string `json:"model"`
			Reasoning struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		_ = json.Unmarshal(body, &payload)
		mu.Lock()
		seenModelID = payload.Model
		seenEffort = payload.Reasoning.Effort
		mu.Unlock()
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	settings := fmt.Sprintf(`{
		"default_model": "p/m1",
		"default_thinking": "high",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m1": {
						"name": "Model One",
						"context_window": 64000,
						"reasoning_options": [{"type": "effort", "values": ["low", "medium", "high"]}]
					},
					"m2": {"name": "Model Two", "context_window": 128000}
				}
			}
		}
	}`, llmSrv.URL)
	settingsPath := filepath.Join(stack.atlasDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	dirAlpha := filepath.Join(stack.homeDir, "alpha-repo")
	dirBeta := filepath.Join(stack.homeDir, "beta-repo")
	for _, d := range []string{dirAlpha, dirBeta} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	seedSessionTurns(t, stack.hub, dirAlpha, "架构梳理任务", 1)
	seedSessionTurns(t, stack.hub, dirBeta, "发布脚本排查", 1)

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	// 1. 抽屉长按会话行弹出紧凑菜单并重命名。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉列出预置会话", func() bool {
		return tt.HasText("架构梳理任务-1") && tt.HasText("发布脚本排查-1")
	})
	longPressLabel(t, tt, "架构梳理任务-1")
	waitForUI(t, tt, "长按会话行弹出操作菜单", func() bool {
		return tt.HasText("重命名…") && tt.HasText("复制目录路径") && tt.HasText("删除此会话…")
	})
	if err := tt.Click("重命名…"); err != nil {
		t.Fatalf("点击重命名失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "重命名 Sheet 展开", func() bool {
		return tt.HasText("重命名会话")
	})
	if err := tt.Focus("输入新标题"); err != nil {
		t.Fatalf("聚焦重命名输入框失败：%v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type("移动端架构设计")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("提交重命名失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "抽屉刷新为重命名后的标题", func() bool {
		return tt.HasText("移动端架构设计") && !tt.HasText("重命名会话")
	})

	// 2. 长按目录分组头弹出分组菜单，点击「在此目录新建会话」直接切换到 beta-repo 目录空白页。
	longPressLabel(t, tt, "切换分组 beta-repo")
	waitForUI(t, tt, "长按目录分组头弹出分组菜单", func() bool {
		return tt.HasText("在此目录新建会话") && tt.HasText("收起分组")
	})
	if err := tt.Click("在此目录新建会话"); err != nil {
		t.Fatalf("点击在此目录新建会话失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "在指定目录进入空白新建页", func() bool {
		return tt.HasText("今天想做点什么？") && tt.HasText("beta-repo")
	})

	// 3. 验证抽屉手指左滑跟手拖关。
	openDrawer(t, tt)
	tt.FingerDown(ui.Point{X: 240, Y: 400})
	tt.FingerMove(ui.Point{X: 40, Y: 400})
	tt.FingerUp(ui.Point{X: 40, Y: 400})
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "左滑拖拽关闭抽屉", func() bool {
		_, hasClose := tt.Find("关闭会话列表")
		return !hasClose
	})

	// 4. 验证独立全屏搜索页：自动聚焦、展示最近会话、多词过滤、打开会话并清空搜索词。
	openDrawer(t, tt)
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("进入独立搜索页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "独立全屏搜索页展示最近会话", func() bool {
		_, hasField := tt.Find("搜索会话")
		return hasField && tt.HasText("最近会话") && tt.HasText("移动端架构设计")
	})
	tt.Type("alpha 架构")
	tt.Frame()
	waitForUI(t, tt, "多词搜索仅命中匹配会话", func() bool {
		return tt.HasText("匹配会话（1）") && tt.HasText("移动端架构设计") && !tt.HasText("发布脚本排查-1")
	})
	if err := tt.Click("移动端架构设计"); err != nil {
		t.Fatalf("点击搜索结果失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "从搜索页直达会话并收起搜索页", func() bool {
		_, hasCancel := tt.Find("取消")
		return !hasCancel && tt.HasText("架构梳理任务-1")
	})
	openDrawer(t, tt)
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("再次进入搜索页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "再次进入搜索页已自动清空上次查询词", func() bool {
		return tt.HasText("最近会话") && tt.HasText("发布脚本排查-1")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消搜索返回失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)

	// 5. 切回空白主页，验证独立工作目录 Sheet 与内置「模型与思考深度」分段条联动。
	openDrawer(t, tt)
	if err := tt.Click("新建会话"); err != nil {
		t.Fatalf("新建空白会话失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("工作目录"); err != nil {
		t.Fatalf("打开工作目录选择面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "独立工作目录面板展开且不含 Agent 选择", func() bool {
		return tt.HasText("alpha-repo") && tt.HasText("输入其他路径") && !tt.HasText("选择 Agent")
	})
	if err := tt.Click(dirAlpha); err != nil {
		t.Fatalf("切换工作目录失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "工作目录切换生效", func() bool {
		return tt.HasText("alpha-repo") && !tt.HasText("输入其他路径")
	})

	if err := tt.Click("模型配置"); err != nil {
		t.Fatalf("打开模型与思考深度面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "思考深度分段条与模型列表均可见", func() bool {
		return tt.HasText("思考深度") && tt.HasText("Low") &&
			tt.HasText("High") && tt.HasText("Model One")
	})
	if err := tt.Click("Low"); err != nil {
		t.Fatalf("切换思考深度为 Low 失败：%v", err)
	}
	waitForUI(t, tt, "底栏与面板同步更新思考深度为 Low", func() bool {
		return tt.HasText("Model One Low")
	})
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("关闭模型面板失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)

	sendMobilePrompt(t, tt, "验证低思考深度发送")
	waitForUI(t, tt, "低思考深度回复完成", func() bool {
		return tt.HasText("ok")
	})
	mu.Lock()
	gotModel, gotEffort := seenModelID, seenEffort
	mu.Unlock()
	if gotModel != "m1" || gotEffort != "low" {
		t.Fatalf("期望使用 m1 + low，实际收到 model=%q effort=%q", gotModel, gotEffort)
	}
	assertReactiveHealth(t, tt)
}

type externalConfigSpyService struct {
	protocol.Service
	mu              sync.Mutex
	sub             protocol.Subscriber
	sessions        []protocol.SessionInfo
	options         []protocol.ConfigOption
	builtinOptions  []protocol.ConfigOption
	failNextThink   bool
	setReqs         []protocol.SetConfigOptionRequest
	newSessionCount int
}

func newExternalConfigSpyService() *externalConfigSpyService {
	return &externalConfigSpyService{
		sessions: []protocol.SessionInfo{
			{
				SessionID: "ext-saved-1",
				AgentID:   "ext",
				AgentName: "ExtCoder",
				Cwd:       "/tmp/workspace",
				Title:     "已存外部会话",
			},
			{
				SessionID: "ext-saved-2",
				AgentID:   "ext",
				AgentName: "ExtCoder",
				Cwd:       "/tmp/other-ws",
				Title:     "待远程删除会话",
			},
		},
		builtinOptions: []protocol.ConfigOption{
			{
				ID:           protocol.ConfigModel,
				Name:         "模型",
				Category:     protocol.ConfigCategoryModel,
				Type:         protocol.ConfigTypeSelect,
				CurrentValue: "p/m1",
				Options: []protocol.ConfigValue{{
					Value: "p/m1",
					Name:  "Model One",
					Thinking: []protocol.ConfigValue{
						{Value: "low", Name: "Low"},
						{Value: "high", Name: "High"},
					},
				}},
			},
			{
				ID:           protocol.ConfigThinking,
				Name:         "思考深度",
				Category:     protocol.ConfigCategoryThoughtLevel,
				Type:         protocol.ConfigTypeSelect,
				CurrentValue: "high",
				Options: []protocol.ConfigValue{
					{Value: "low", Name: "Low"},
					{Value: "high", Name: "High"},
				},
			},
		},
		failNextThink: true,
		options: []protocol.ConfigOption{
			{
				ID:           "mode",
				Name:         "模式",
				Category:     protocol.ConfigCategoryMode,
				Type:         protocol.ConfigTypeSelect,
				CurrentValue: "code",
				Options: []protocol.ConfigValue{
					{Value: "code", Name: "编程"},
					{Value: "plan", Name: "规划"},
				},
			},
			{
				ID:           "ext-model",
				Name:         "模型",
				Category:     protocol.ConfigCategoryModel,
				Type:         protocol.ConfigTypeSelect,
				CurrentValue: "sonnet",
				Options: []protocol.ConfigValue{
					{Value: "sonnet", Name: "Sonnet"},
					{Value: "opus", Name: "Opus"},
				},
			},
			{
				ID:        "fast",
				Name:      "极速模式",
				Category:  protocol.ConfigCategorySpeed,
				Type:      protocol.ConfigTypeBoolean,
				BoolValue: false,
			},
		},
	}
}

func (s *externalConfigSpyService) ListSessions(
	_ context.Context, _ protocol.ListSessionsRequest,
) (protocol.ListSessionsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return protocol.ListSessionsResponse{
		Sessions: append([]protocol.SessionInfo(nil), s.sessions...),
	}, nil
}

func (s *externalConfigSpyService) ListAgents(
	_ context.Context, _ protocol.ListAgentsRequest,
) (protocol.ListAgentsResponse, error) {
	return protocol.ListAgentsResponse{
		Agents: []protocol.AgentInfo{
			{ID: "", Name: "Atlas", Kind: protocol.AgentBuiltin, Status: protocol.AgentReady},
			{ID: "ext", Name: "ExtCoder", Kind: protocol.AgentACP, Status: protocol.AgentReady},
		},
	}, nil
}

func (s *externalConfigSpyService) NewSession(
	_ context.Context, req protocol.NewSessionRequest,
) (protocol.NewSessionResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newSessionCount++
	if req.AgentID == "ext" {
		return protocol.NewSessionResponse{
			SessionID:     fmt.Sprintf("ext-draft-%d", s.newSessionCount),
			ConfigOptions: append([]protocol.ConfigOption(nil), s.options...),
			State: protocol.SessionState{
				AgentID:     "ext",
				AgentName:   "ExtCoder",
				AgentStatus: protocol.AgentReady,
				Cwd:         req.Cwd,
			},
		}, nil
	}
	return protocol.NewSessionResponse{
		SessionID:     fmt.Sprintf("builtin-draft-%d", s.newSessionCount),
		ConfigOptions: append([]protocol.ConfigOption(nil), s.builtinOptions...),
		State:         protocol.SessionState{Cwd: req.Cwd},
	}, nil
}

func (s *externalConfigSpyService) CloseSession(
	_ context.Context, _ protocol.CloseSessionRequest,
) error {
	return nil
}

func (s *externalConfigSpyService) OpenSession(
	_ context.Context, _ protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return protocol.OpenSessionResponse{
		ConfigOptions: append([]protocol.ConfigOption(nil), s.options...),
		State: protocol.SessionState{
			AgentID:     "ext",
			AgentName:   "ExtCoder",
			AgentStatus: protocol.AgentReady,
			Cwd:         "/tmp/other-ws",
		},
	}, nil
}

func (s *externalConfigSpyService) ListHistory(
	_ context.Context, _ protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	return protocol.ListHistoryResponse{Oldest: 1}, nil
}

func (s *externalConfigSpyService) SetConfigOption(
	_ context.Context, req protocol.SetConfigOptionRequest,
) (protocol.SetConfigOptionResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setReqs = append(s.setReqs, req)
	if req.ConfigID == protocol.ConfigThinking {
		if s.failNextThink {
			s.failNextThink = false
			return protocol.SetConfigOptionResponse{}, fmt.Errorf("thinking temporarily failed")
		}
		for i := range s.builtinOptions {
			if s.builtinOptions[i].ID == protocol.ConfigThinking {
				s.builtinOptions[i].CurrentValue = req.Value
			}
		}
		return protocol.SetConfigOptionResponse{
			ConfigOptions: append([]protocol.ConfigOption(nil), s.builtinOptions...),
		}, nil
	}
	for i := range s.options {
		if s.options[i].ID == req.ConfigID {
			if req.BoolValue != nil {
				s.options[i].BoolValue = *req.BoolValue
			} else {
				s.options[i].CurrentValue = req.Value
			}
		}
	}
	return protocol.SetConfigOptionResponse{
		ConfigOptions: append([]protocol.ConfigOption(nil), s.options...),
	}, nil
}

// 外部 Agent 独立选择器、多配置项底栏（2 个内联胶囊 + 溢出「更多配置」），
// 以及思考深度失败回滚可重试、分组长按建外部会话不卡加载、远程删会话关闭长按菜单与后台重连不抢页回归测试。
func TestMobileExternalAgentAndConfigPickersE2E(t *testing.T) {
	dir := t.TempDir()
	auth, err := ws.OpenAuthStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	spy := newExternalConfigSpyService()
	srv := ws.NewServer(func(sub protocol.Subscriber) protocol.Service {
		spy.mu.Lock()
		spy.sub = sub
		spy.mu.Unlock()
		return spy
	}, ws.ServerOptions{
		CertDir:    dir,
		Auth:       auth,
		DefaultCwd: func() string { return "/tmp/workspace" },
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})

	p, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	uri := ws.BuildPairingURI(st.URLs[0], st.Fingerprint, p.Code)

	app, tt := mountMobileApp(t)
	waitForUI(t, tt, "配对引导页就绪", func() bool {
		_, ok := tt.Find(mobilePairPlaceholder)
		return ok
	})
	if err := tt.Focus(mobilePairPlaceholder); err != nil {
		t.Fatalf("聚焦配对码输入框失败：%v", err)
	}
	tt.Type(uri)
	tt.Frame()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("点击配对失败：%v", err)
	}
	waitForUI(t, tt, "空白主页出现独立 Agent 胶囊与内置模型", func() bool {
		_, hasAgent := tt.Find("选择 Agent")
		return tt.HasText("今天想做点什么？") && hasAgent && tt.HasText("Model One High")
	})

	// 0. 回归验证：思考深度切换 RPC 失败时分段条自动回滚，再次点击同一档位可重试成功。
	if err := tt.Click("模型配置"); err != nil {
		t.Fatalf("打开模型与思考深度面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "思考深度分段条就绪", func() bool {
		return tt.HasText("Low") && tt.HasText("High")
	})
	if err := tt.Click("Low"); err != nil {
		t.Fatalf("首次点击 Low 失败：%v", err)
	}
	waitForUI(t, tt, "失败后提示错误且仍保留 High", func() bool {
		return tt.HasText("thinking temporarily failed") && tt.HasText("Model One High")
	})
	if err := tt.Click("Low"); err != nil {
		t.Fatalf("失败回滚后再次点击 Low 重试失败：%v", err)
	}
	waitForUI(t, tt, "再次点击 Low 重试成功", func() bool {
		return tt.HasText("Model One Low")
	})
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("关闭模型面板失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)

	// 1. 回归验证：抽屉长按目录分组头用外部 Agent 新建会话不卡「连接中…」且直接加载外部配置。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉列出预置外部会话分组", func() bool {
		return tt.HasText("workspace") && tt.HasText("other-ws")
	})
	longPressLabel(t, tt, "切换分组 workspace")
	waitForUI(t, tt, "分组长按菜单列出外部 Agent 快捷新建", func() bool {
		return tt.HasText("使用 ExtCoder 新建会话")
	})
	if err := tt.Click("使用 ExtCoder 新建会话"); err != nil {
		t.Fatalf("点击使用 ExtCoder 新建会话失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "外部 Agent 空白页加载配置且不卡在连接中", func() bool {
		_, hasMore := tt.Find("更多配置")
		return tt.HasText("编程") && tt.HasText("Sonnet") && hasMore && !tt.HasText("连接中…")
	})

	// 1b. 回归验证：外部 Agent 空白页切换工作目录后仍正常加载配置，不卡「连接中…」。
	if err := tt.Click("工作目录"); err != nil {
		t.Fatalf("打开工作目录面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("/tmp/other-ws"); err != nil {
		t.Fatalf("切换外部会话工作目录失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "外部会话切换工作目录后配置就绪", func() bool {
		return tt.HasText("other-ws") && tt.HasText("编程") && !tt.HasText("连接中…")
	})

	// 2. 点击「模式」胶囊只打开模式单项列表，选中「规划」后自动关闭。
	if err := tt.Click("模式"); err != nil {
		t.Fatalf("打开模式配置失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "模式单项列表仅展示模式选项", func() bool {
		return tt.HasText("规划") && !tt.HasText("Opus")
	})
	if err := tt.Click("规划"); err != nil {
		t.Fatalf("切换模式为规划失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "模式切换生效并自动收起面板", func() bool {
		return tt.HasText("规划") && !tt.HasText("编程")
	})

	// 3. 点击「更多配置」打开溢出面板并切换布尔项「极速模式」。
	if err := tt.Click("更多配置"); err != nil {
		t.Fatalf("打开更多配置失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "更多配置面板展示溢出布尔项", func() bool {
		return tt.HasText("极速模式")
	})
	if err := tt.Click("极速模式"); err != nil {
		t.Fatalf("切换极速模式开关失败：%v", err)
	}
	waitForUI(t, tt, "服务端收到模式与极速模式配置变更", func() bool {
		spy.mu.Lock()
		defer spy.mu.Unlock()
		return len(spy.setReqs) >= 4
	})
	spy.mu.Lock()
	reqs := append([]protocol.SetConfigOptionRequest(nil), spy.setReqs...)
	spy.mu.Unlock()
	if reqs[2].ConfigID != "mode" || reqs[2].Value != "plan" {
		t.Fatalf("外部模式配置请求异常：%+v", reqs[2])
	}
	if reqs[3].ConfigID != "fast" || reqs[3].BoolValue == nil || !*reqs[3].BoolValue {
		t.Fatalf("外部布尔配置请求异常：%+v", reqs[3])
	}
	tt.FingerDown(ui.Point{X: 195, Y: 30})
	tt.FingerUp(ui.Point{X: 195, Y: 30})
	tt.Advance(450 * time.Millisecond)

	// 4. 回归验证：长按非当前会话弹出操作菜单期间桌面端删除该会话，操作菜单应自动关闭。
	openDrawer(t, tt)
	longPressLabel(t, tt, "待远程删除会话")
	waitForUI(t, tt, "非当前会话操作菜单打开", func() bool {
		return tt.HasText("复制目录路径")
	})
	spy.mu.Lock()
	spy.sessions = spy.sessions[:1]
	sub := spy.sub
	spy.mu.Unlock()
	sub.Receive(protocol.Notification{
		Update: protocol.SessionListUpdate{SessionID: "ext-saved-2", Deleted: true},
	})
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "远程删会话后操作菜单自动关闭", func() bool {
		return !tt.HasText("复制目录路径")
	})

	// 5. 回归验证：在设置页时发生断连并触发回前台后台重连，重连成功后停留在设置页不被踢回主页。
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开设置页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "位于设置页", func() bool {
		_, hasBack := tt.Find("返回")
		return hasBack && tt.HasText("外观")
	})
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	_ = srv.Stop(stopCtx)
	cancelStop()
	waitForUI(t, tt, "设置页感知断连", func() bool {
		return tt.HasText("已断开")
	})
	if _, err := srv.Start(st.Addr); err != nil {
		t.Fatalf("重启 ws.Server 失败：%v", err)
	}
	app.SimulateForeground()
	waitForUI(t, tt, "后台重连成功且停留在设置页", func() bool {
		_, hasBack := tt.Find("返回")
		return tt.HasText("已连接") && hasBack && tt.HasText("外观")
	})
	assertReactiveHealth(t, tt)
}

type resilienceSpyService struct {
	*externalConfigSpyService
	failSendCh   chan struct{}
	sendBlockCh  chan struct{}
	failNextSend bool
}

func (s *resilienceSpyService) SendPrompt(
	_ context.Context, _ protocol.SendPromptRequest,
) (protocol.SendPromptResponse, error) {
	s.mu.Lock()
	fail := s.failNextSend
	s.failNextSend = false
	block := s.sendBlockCh
	entered := s.failSendCh
	s.mu.Unlock()
	if fail {
		if entered != nil {
			close(entered)
		}
		if block != nil {
			<-block
		}
		return protocol.SendPromptResponse{}, errors.New("模拟发送失败")
	}
	return protocol.SendPromptResponse{}, nil
}

// 移动端黑盒端到端测试：验证移动端与桌面端一致性优化项：
// 1. 用户消息「填入输入框」与 Mermaid 触屏常显展开按钮 + 「预览 / 源码」分段切换；
// 2. 抽屉目录分组平滑折叠展开与长按「新建会话」按 Agent 新建菜单；
// 3. 外部 Agent 断连横幅展开 stderr 日志；
// 4. 发送失败时保留「未发送的草稿」并支持 Toast「撤销」与「追加到输入框」。
func TestMobileConsistencyAndResilienceE2E(t *testing.T) {
	base := newExternalConfigSpyService()
	base.sessions = []protocol.SessionInfo{
		{
			SessionID: "ext-saved-1",
			AgentID:   "ext",
			Cwd:       "/tmp/workspace",
			Title:     "图表演示会话",
		},
	}
	spy := &resilienceSpyService{
		externalConfigSpyService: base,
		failSendCh:               make(chan struct{}),
		sendBlockCh:              make(chan struct{}),
		failNextSend:             true,
	}
	dir := t.TempDir()
	auth, err := ws.OpenAuthStore(dir)
	if err != nil {
		t.Fatalf("创建远程认证存储失败：%v", err)
	}
	srv := ws.NewServer(func(sub protocol.Subscriber) protocol.Service {
		spy.mu.Lock()
		spy.sub = sub
		spy.mu.Unlock()
		return spy
	}, ws.ServerOptions{
		CertDir:    dir,
		Auth:       auth,
		DefaultCwd: func() string { return "/tmp/workspace" },
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动 ws.Server 失败：%v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})
	pairing, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatalf("生成配对码失败：%v", err)
	}

	_, tt := mountMobileApp(t)
	// 验证内嵌等宽代码字体 JetBrains Mono 已成功注册且识别为等宽字体。
	if !slices.ContainsFunc(ui.FontFamilies(), func(f ui.FontFamily) bool {
		return f.Name == "JetBrains Mono" && f.Registered && f.Monospaced
	}) {
		t.Fatal("未检测到已注册的内嵌等宽字体 JetBrains Mono")
	}
	pairFromLanding(t, tt, ws.BuildPairingURI(st.URLs[0], st.Fingerprint, pairing.Code))

	// 1. 抽屉长按「新建会话」弹出按 Agent 新建菜单，且目录组支持平滑折叠与展开。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉列出外部会话", func() bool {
		return tt.HasText("图表演示会话") && tt.HasText("workspace")
	})
	if err := tt.Click("切换分组 workspace"); err != nil {
		t.Fatalf("折叠目录组失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "目录组折叠并显示计数", func() bool {
		return tt.HasText("workspace · 1") && !tt.HasText("图表演示会话")
	})
	if err := tt.Click("切换分组 workspace"); err != nil {
		t.Fatalf("展开目录组失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "目录组重新展开", func() bool {
		return tt.HasText("图表演示会话")
	})
	longPressLabel(t, tt, "新建会话")
	waitForUI(t, tt, "长按新建会话弹出按 Agent 新建菜单", func() bool {
		return tt.HasText("使用 Atlas（内置）新建会话") && tt.HasText("使用 ExtCoder 新建会话")
	})
	tt.FingerDown(ui.Point{X: 195, Y: 30})
	tt.FingerUp(ui.Point{X: 195, Y: 30})
	tt.Advance(450 * time.Millisecond)

	// 2. 搜索页按解析后的 Agent 名称匹配，并按「Agent · 目录」格式展示副文本。
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("打开搜索页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	tt.Type("ExtCoder")
	tt.Frame()
	waitForUI(t, tt, "按解析后的外部 Agent 名称命中会话并展示副文本", func() bool {
		return tt.HasText("图表演示会话") && tt.HasText("ExtCoder · workspace")
	})
	if err := tt.Click("图表演示会话"); err != nil {
		t.Fatalf("从搜索页打开会话失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)

	// 3. 推送含 Mermaid 图表的助手回复，验证「填入输入框」及触屏 Mermaid 展开与「预览 / 源码」切换。
	spy.mu.Lock()
	sub := spy.sub
	spy.mu.Unlock()
	sub.Receive(protocol.Notification{
		SessionID: "ext-saved-1",
		Seq:       1,
		Update: protocol.UserMessageChunk{
			Content: protocol.Text("画出流程"),
			At:      time.Now(),
		},
	})
	sub.Receive(protocol.Notification{
		SessionID: "ext-saved-1",
		Seq:       2,
		Update: protocol.AgentMessageChunk{
			Content: protocol.Text("```mermaid\nflowchart LR\n  A[Start] --> B[Done]\n```\n"),
		},
	})
	sub.Receive(protocol.Notification{
		SessionID: "ext-saved-1",
		Seq:       3,
		Update: protocol.RunStateUpdate{
			RunID:   1,
			Version: 1,
			Running: false,
		},
	})
	waitForUI(t, tt, "显示填入输入框与 Mermaid 触屏展开按钮", func() bool {
		_, hasRefill := tt.Find("填入输入框")
		_, hasExpand := tt.Find("展开图表")
		return hasRefill && hasExpand
	})
	if err := tt.Click("填入输入框"); err != nil {
		t.Fatalf("点击填入输入框失败：%v", err)
	}
	waitForUI(t, tt, "用户消息已回填至输入框", func() bool {
		return tt.HasText("画出流程")
	})
	if err := tt.Click("展开图表"); err != nil {
		t.Fatalf("点击展开图表失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "Mermaid Sheet 展示预览与源码切换", func() bool {
		return tt.HasText("预览") && tt.HasText("源码")
	})
	if err := tt.Click("源码"); err != nil {
		t.Fatalf("切换到 Mermaid 源码视图失败：%v", err)
	}
	waitForUI(t, tt, "Mermaid 源码模式生效", func() bool {
		_, hasCopy := tt.Find("复制")
		return hasCopy && tt.HasText("源码")
	})
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("关闭 Mermaid Sheet 失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)

	// 4. 验证发送失败且输入框已有新草稿时保留「未发送的草稿」，支持 Toast「撤销」与「追加到输入框」。
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送失败测试消息时点击发送失败：%v", err)
	}
	select {
	case <-spy.failSendCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待进入模拟失败的 SendPrompt 超时")
	}
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("发送期间聚焦输入框失败：%v", err)
	}
	tt.Type("新输入内容")
	close(spy.sendBlockCh)
	waitForUI(t, tt, "展示未发送的草稿与追加按钮", func() bool {
		return tt.HasText("未发送的草稿") && tt.HasText("追加到输入框")
	})
	if err := tt.Click("移除草稿"); err != nil {
		t.Fatalf("移除草稿失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	waitForUI(t, tt, "移除草稿后弹出可撤销 Toast", func() bool {
		return !tt.HasExactText("未发送的草稿") && tt.HasText("已移除未发送的草稿") && tt.HasText("撤销")
	})
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("点击撤销恢复草稿失败：%v", err)
	}
	waitForUI(t, tt, "撤销后未发送的草稿恢复", func() bool {
		return tt.HasText("未发送的草稿") && tt.HasText("追加到输入框")
	})
	if err := tt.Click("追加到输入框"); err != nil {
		t.Fatalf("点击追加到输入框失败：%v", err)
	}
	waitForUI(t, tt, "草稿已追加回输入框并清出队列面板", func() bool {
		return !tt.HasText("未发送的草稿")
	})

	// 5. 验证外部 Agent 断连横幅支持展开与收起 stderr 日志。
	sub.Receive(protocol.Notification{
		Update: protocol.AgentStateUpdate{
			AgentID: "ext",
			Status:  protocol.AgentDisconnected,
			Error:   "外部进程已退出",
			Stderr:  "stderr-trace-line-42",
		},
	})
	waitForUI(t, tt, "断连横幅显示查看日志按钮", func() bool {
		return tt.HasText("外部进程已退出") && tt.HasText("查看日志")
	})
	if err := tt.Click("查看日志"); err != nil {
		t.Fatalf("展开 stderr 日志失败：%v", err)
	}
	waitForUI(t, tt, "展开后展示 stderr 内容", func() bool {
		return tt.HasText("stderr-trace-line-42") && tt.HasText("收起日志")
	})
	if err := tt.Click("收起日志"); err != nil {
		t.Fatalf("收起 stderr 日志失败：%v", err)
	}
	waitForUI(t, tt, "收起后隐藏 stderr 内容", func() bool {
		return !tt.HasText("stderr-trace-line-42") && tt.HasText("查看日志")
	})

	// 6. 验证设置页已配对卡片默认收起连接详情与重新配对表单，并支持原位平滑展开与收起。
	openDrawer(t, tt)
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("进入设置页失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "已配对设置页默认收起扫码配对与证书指纹", func() bool {
		return tt.HasText("断开") && tt.HasText("重新配对") && tt.HasText("连接详情") &&
			tt.HasText("清除配对…") && !tt.HasText("扫码配对") && !tt.HasText("TLS 证书指纹")
	})
	if err := tt.Click("连接详情"); err != nil {
		t.Fatalf("展开连接详情失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "展开连接详情后展示连接地址与证书指纹", func() bool {
		return tt.HasText("连接地址") && tt.HasText("TLS 证书指纹")
	})
	if err := tt.Click("连接详情"); err != nil {
		t.Fatalf("收起连接详情失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "收起连接详情后隐藏证书指纹", func() bool {
		return !tt.HasText("TLS 证书指纹")
	})
	if err := tt.Click("重新配对"); err != nil {
		t.Fatalf("展开重新配对表单失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "展开重新配对后展示扫码与智能粘贴按钮", func() bool {
		return tt.HasText("收起配对") && tt.HasText("扫码配对") && tt.HasExactText("粘贴")
	})
	if err := tt.Focus(mobilePairPlaceholder); err != nil {
		t.Fatalf("聚焦配对码输入框失败：%v", err)
	}
	tt.Type("atlas-pair://v1/test")
	tt.Frame()
	waitForUI(t, tt, "输入配对码后粘贴按钮自动切换为配对", func() bool {
		return tt.HasExactText("配对") && !tt.HasExactText("粘贴")
	})
	if err := tt.Click("收起配对"); err != nil {
		t.Fatalf("收起重新配对表单失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "收起重新配对后恢复紧凑卡片", func() bool {
		return tt.HasText("重新配对") && !tt.HasText("扫码配对")
	})
	assertReactiveHealth(t, tt)
}
