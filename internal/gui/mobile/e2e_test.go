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
		_, hasTopMore := tt.Find("会话设置")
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

	// 验证自由文本选择弹窗可用。
	if err := tt.Click("选择文本"); err != nil {
		t.Fatalf("点击选择文本失败：%v", err)
	}
	waitForUI(t, tt, "选择文本面板显示", func() bool {
		return tt.HasText("复制全部")
	})
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("关闭选择文本面板失败：%v", err)
	}
	waitForUI(t, tt, "选择文本面板收起", func() bool {
		return !tt.HasText("复制全部")
	})

	// 打开左侧会话抽屉，确认新会话已出现在桌面端列表中，并支持回到空白主页。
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
	waitForUI(t, tt, "独立全屏设置页打开", func() bool {
		_, ok := tt.Find(mobilePairPlaceholder)
		_, hasBack := tt.Find("返回")
		return ok && hasBack && tt.HasText("远程连接") && tt.HasText("外观")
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

	pairFromLanding(t, tt, stack.newPairingURI(t))

	// 1. 点击底部模型配置胶囊打开选项面板并将模型从 m1 切换为 m2。
	if err := tt.Click("模型配置"); err != nil {
		t.Fatalf("打开模型配置失败：%v", err)
	}
	waitForUI(t, tt, "模型列表呈现", func() bool { return tt.HasText("Model Two") })
	if err := tt.Click("Model Two"); err != nil {
		t.Fatalf("切换模型失败：%v", err)
	}
	tt.FingerDown(ui.Point{X: 195, Y: 30})
	tt.FingerUp(ui.Point{X: 195, Y: 30})
	waitForUI(t, tt, "会话设置面板收起", func() bool {
		return !tt.HasText("目录：") && tt.HasText("Model Two")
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
		return ok && tt.HasText("运行中")
	})
	if err := tt.Click("停止"); err != nil {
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
	// 验证独立全屏设置页（Overlay）正确避让顶部安全区并可返回。
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开独立设置页失败：%v", err)
	}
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
	if err := os.WriteFile(filepath.Join(stack.atlasDir, "settings.json"), []byte(settings), 0o600); err != nil {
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
	tt.Advance(250 * time.Millisecond)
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
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦输入框失败：%v", err)
	}
	tt.Type("排队下一轮")
	waitForUI(t, tt, "运行中打字时同时保留下一轮发送与停止按钮", func() bool {
		_, hasQueueSend := tt.Find("下一轮发送")
		_, hasStop := tt.Find("停止")
		return hasQueueSend && hasStop
	})
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("点击停止失败：%v", err)
	}
	waitForUI(t, tt, "停止完成", func() bool {
		_, hasStop := tt.Find("停止")
		return !hasStop
	})

	// 6. 验证删除会话走二次确认：点取消保留会话，再点确认删除并回到空白主页。
	if err := tt.Click("会话设置"); err != nil {
		t.Fatalf("打开会话设置失败：%v", err)
	}
	waitForUI(t, tt, "会话设置展示删除会话入口", func() bool {
		return tt.HasText("删除会话")
	})
	if err := tt.Click("删除会话"); err != nil {
		t.Fatalf("点击删除会话失败：%v", err)
	}
	waitForUI(t, tt, "弹出删除二次确认 Sheet", func() bool {
		return tt.HasText("删除这个会话？") && tt.HasText("删除后无法恢复")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消删除失败：%v", err)
	}
	waitForUI(t, tt, "取消后保留原会话", func() bool {
		return !tt.HasText("删除这个会话？") && !tt.HasText("今天想做点什么？")
	})
	if err := tt.Click("会话设置"); err != nil {
		t.Fatalf("再次打开会话设置失败：%v", err)
	}
	waitForUI(t, tt, "会话设置就绪", func() bool { return tt.HasText("删除会话") })
	if err := tt.Click("删除会话"); err != nil {
		t.Fatalf("点击删除会话失败：%v", err)
	}
	waitForUI(t, tt, "确认弹窗再次出现", func() bool { return tt.HasText("删除这个会话？") })
	if err := tt.Click("删除会话"); err != nil {
		t.Fatalf("确认删除失败：%v", err)
	}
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
	waitForUI(t, tt, "进入外部只读会话", func() bool {
		return tt.HasText("外部提问")
	})
	if err := tt.Click("会话设置"); err != nil {
		t.Fatalf("打开会话设置失败：%v", err)
	}
	waitForUI(t, tt, "展示从列表移除入口", func() bool {
		return tt.HasText("从列表移除")
	})
	if err := tt.Click("从列表移除"); err != nil {
		t.Fatalf("点击从列表移除失败：%v", err)
	}
	waitForUI(t, tt, "弹出移除确认框", func() bool {
		return tt.HasText("从列表移除这个会话？")
	})
	if err := tt.Click("从列表移除"); err != nil {
		t.Fatalf("确认从列表移除失败：%v", err)
	}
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
	waitForUI(t, tt, "设置页展示清除配对", func() bool { return tt.HasText("清除配对") })
	if err := tt.Click("清除配对"); err != nil {
		t.Fatalf("点击清除配对失败：%v", err)
	}
	waitForUI(t, tt, "弹出清除配对二次确认", func() bool {
		return tt.HasText("清除配对信息？")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消清除配对失败：%v", err)
	}
	waitForUI(t, tt, "取消后保留配对状态", func() bool {
		return !tt.HasText("清除配对信息？") && tt.HasText("清除配对")
	})
	if err := tt.Click("清除配对"); err != nil {
		t.Fatalf("再次点击清除配对失败：%v", err)
	}
	waitForUI(t, tt, "二次确认再次出现", func() bool { return tt.HasText("清除配对信息？") })
	if err := tt.Click("确认清除"); err != nil {
		t.Fatalf("确认清除配对失败：%v", err)
	}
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
		_, hasStop := tt.Find("停止")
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
