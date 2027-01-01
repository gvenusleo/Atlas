package mobile_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/egoist/mygo/ui"
	"rsc.io/qr"

	"github.com/gvenusleo/atlas/internal/acpclient"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/gui/mobile"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/imaging"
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
	tt.Advance(450 * time.Millisecond)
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
		_, hasInput := tt.Find(mobilePromptPlaceholder)
		return tt.HasText("已使用切换后的模型回复") && hasInput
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
		return tt.HasExactText("Model One") && tt.HasExactText("High")
	})

	// 2. 验证独立设置页原生分段控件与带色标配色卡片。
	openDrawer(t, tt)
	tapDrawer(t, tt, "会话视图", "按项目", "完成")
	waitForUI(t, tt, "同名目录自动补父目录消歧", func() bool {
		return tt.HasText("alpha/proj") && tt.HasText("beta/proj")
	})
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开独立设置页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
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
	tt.Advance(450 * time.Millisecond)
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
	tt.Advance(450 * time.Millisecond)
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
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "进入运行中会话并显示停止按钮", func() bool {
		_, hasStop := tt.Find("停止当前轮")
		return hasStop
	})
	openDrawer(t, tt)
	if err := tt.Click("新建会话"); err != nil {
		t.Fatalf("切回新建空白主页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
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
	tt.Advance(250 * time.Millisecond)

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
	tapDrawer(t, tt, "会话视图", "按项目", "完成")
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
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "左滑拖拽关闭抽屉", func() bool {
		return !tt.HasText("新建会话") && !tt.HasText("设置")
	})

	// 4. 验证独立全屏搜索页：自动聚焦、展示最近会话、多词过滤、打开会话并清空搜索词。
	openDrawer(t, tt)
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("进入独立搜索页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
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
	tt.Advance(450 * time.Millisecond)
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
	tt.Advance(450 * time.Millisecond)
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
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("关闭模型面板失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "底栏同步更新思考深度为 Low", func() bool {
		return tt.HasExactText("Model One") && tt.HasExactText("Low") && !tt.HasExactText("High")
	})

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

type fakeMobileACPAgent struct {
	mu           sync.Mutex
	conn         *acp.AgentSideConnection
	closePipe    func()
	waitCh       chan error
	stderrText   string
	nextSeq      int
	modeVal      string
	modelVal     string
	fastVal      bool
	listSessions []acp.SessionInfo
	cwdByID      map[acp.SessionId]string
	history      map[acp.SessionId][]acp.SessionUpdate
	replyText    string
	disableLoad  bool
	setReqs      []acp.SetSessionConfigOptionRequest
}

func newFakeMobileACPAgent(sessions []acp.SessionInfo, replyText string) *fakeMobileACPAgent {
	return &fakeMobileACPAgent{
		modeVal:      "code",
		modelVal:     "sonnet",
		listSessions: sessions,
		cwdByID:      make(map[acp.SessionId]string),
		history:      make(map[acp.SessionId][]acp.SessionUpdate),
		replyText:    replyText,
	}
}

func (a *fakeMobileACPAgent) configOptionsLocked() []acp.SessionConfigOption {
	modeCat := acp.SessionConfigOptionCategory("mode")
	modelCat := acp.SessionConfigOptionCategory("model")
	speedCat := acp.SessionConfigOptionCategory("speed")
	return []acp.SessionConfigOption{
		{
			Select: &acp.SessionConfigOptionSelect{
				Id: "mode", Name: "模式", Type: "select",
				Category:     &modeCat,
				CurrentValue: acp.SessionConfigValueId(a.modeVal),
				Options: acp.SessionConfigSelectOptions{
					Ungrouped: &acp.SessionConfigSelectOptionsUngrouped{
						{Value: "code", Name: "编程"},
						{Value: "plan", Name: "规划"},
					},
				},
			},
		},
		{
			Select: &acp.SessionConfigOptionSelect{
				Id: "ext-model", Name: "模型", Type: "select",
				Category:     &modelCat,
				CurrentValue: acp.SessionConfigValueId(a.modelVal),
				Options: acp.SessionConfigSelectOptions{
					Ungrouped: &acp.SessionConfigSelectOptionsUngrouped{
						{Value: "sonnet", Name: "Sonnet"},
						{Value: "opus", Name: "Opus"},
					},
				},
			},
		},
		{
			Boolean: &acp.SessionConfigOptionBoolean{
				Id: "fast", Name: "极速模式", Type: "boolean",
				Category:     &speedCat,
				CurrentValue: a.fastVal,
			},
		},
	}
}

func (a *fakeMobileACPAgent) Initialize(
	_ context.Context, _ acp.InitializeRequest,
) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersionNumber,
		AgentInfo:       &acp.Implementation{Name: "ExtCoder", Version: "1.0.0"},
		AgentCapabilities: acp.AgentCapabilities{
			LoadSession: !a.disableLoad,
			SessionCapabilities: acp.SessionCapabilities{
				List:   &acp.SessionListCapabilities{},
				Delete: &acp.SessionDeleteCapabilities{},
			},
		},
	}, nil
}

func (a *fakeMobileACPAgent) Authenticate(
	_ context.Context, _ acp.AuthenticateRequest,
) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}

func (a *fakeMobileACPAgent) Logout(
	_ context.Context, _ acp.LogoutRequest,
) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}

func (a *fakeMobileACPAgent) NewSession(
	_ context.Context, params acp.NewSessionRequest,
) (acp.NewSessionResponse, error) {
	a.mu.Lock()
	a.nextSeq++
	id := acp.SessionId(fmt.Sprintf("ext-draft-%d", a.nextSeq))
	a.cwdByID[id] = params.Cwd
	opts := a.configOptionsLocked()
	a.mu.Unlock()
	return acp.NewSessionResponse{
		SessionId:     id,
		ConfigOptions: opts,
	}, nil
}

func (a *fakeMobileACPAgent) LoadSession(
	ctx context.Context, params acp.LoadSessionRequest,
) (acp.LoadSessionResponse, error) {
	a.mu.Lock()
	opts := a.configOptionsLocked()
	updates := slices.Clone(a.history[params.SessionId])
	conn := a.conn
	a.mu.Unlock()
	if conn != nil {
		for _, u := range updates {
			_ = conn.SessionUpdate(ctx, acp.SessionNotification{
				SessionId: params.SessionId,
				Update:    u,
			})
		}
	}
	return acp.LoadSessionResponse{ConfigOptions: opts}, nil
}

func (a *fakeMobileACPAgent) ResumeSession(
	_ context.Context, _ acp.ResumeSessionRequest,
) (acp.ResumeSessionResponse, error) {
	a.mu.Lock()
	opts := a.configOptionsLocked()
	a.mu.Unlock()
	return acp.ResumeSessionResponse{ConfigOptions: opts}, nil
}

func (a *fakeMobileACPAgent) ListSessions(
	_ context.Context, _ acp.ListSessionsRequest,
) (acp.ListSessionsResponse, error) {
	a.mu.Lock()
	out := slices.Clone(a.listSessions)
	a.mu.Unlock()
	return acp.ListSessionsResponse{Sessions: out}, nil
}

func (a *fakeMobileACPAgent) CloseSession(
	_ context.Context, _ acp.CloseSessionRequest,
) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, nil
}

func (a *fakeMobileACPAgent) DeleteSession(
	_ context.Context, params acp.DeleteSessionRequest,
) (acp.DeleteSessionResponse, error) {
	a.mu.Lock()
	a.listSessions = slices.DeleteFunc(a.listSessions, func(s acp.SessionInfo) bool {
		return s.SessionId == params.SessionId
	})
	a.mu.Unlock()
	return acp.DeleteSessionResponse{}, nil
}

func (a *fakeMobileACPAgent) SetSessionConfigOption(
	_ context.Context, params acp.SetSessionConfigOptionRequest,
) (acp.SetSessionConfigOptionResponse, error) {
	a.mu.Lock()
	a.setReqs = append(a.setReqs, params)
	if params.ValueId != nil {
		switch string(params.ValueId.ConfigId) {
		case "mode":
			a.modeVal = string(params.ValueId.Value)
		case "ext-model":
			a.modelVal = string(params.ValueId.Value)
		}
	}
	if params.Boolean != nil && string(params.Boolean.ConfigId) == "fast" {
		a.fastVal = params.Boolean.Value
	}
	opts := a.configOptionsLocked()
	a.mu.Unlock()
	return acp.SetSessionConfigOptionResponse{ConfigOptions: opts}, nil
}

func (a *fakeMobileACPAgent) SetSessionMode(
	_ context.Context, _ acp.SetSessionModeRequest,
) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, nil
}

func (a *fakeMobileACPAgent) Cancel(_ context.Context, _ acp.CancelNotification) error {
	return nil
}

func (a *fakeMobileACPAgent) Prompt(
	ctx context.Context, params acp.PromptRequest,
) (acp.PromptResponse, error) {
	var userText string
	for _, b := range params.Prompt {
		if b.Text != nil && b.Text.Text != "" {
			userText = b.Text.Text
			break
		}
	}
	a.mu.Lock()
	reply := a.replyText
	conn := a.conn
	if userText != "" {
		a.history[params.SessionId] = append(a.history[params.SessionId], acp.SessionUpdate{
			UserMessageChunk: &acp.SessionUpdateUserMessageChunk{
				SessionUpdate: "user_message_chunk",
				Content:       acp.TextBlock(userText),
			},
		})
	}
	if reply != "" {
		a.history[params.SessionId] = append(a.history[params.SessionId], acp.SessionUpdate{
			AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk",
				Content:       acp.TextBlock(reply),
			},
		})
	}
	if !slices.ContainsFunc(a.listSessions, func(s acp.SessionInfo) bool {
		return s.SessionId == params.SessionId
	}) {
		title := userText
		a.listSessions = append(a.listSessions, acp.SessionInfo{
			SessionId: params.SessionId,
			Cwd:       a.cwdByID[params.SessionId],
			Title:     &title,
		})
	}
	a.mu.Unlock()
	if reply != "" && conn != nil {
		_ = conn.SessionUpdate(ctx, acp.SessionNotification{
			SessionId: params.SessionId,
			Update: acp.SessionUpdate{
				AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
					SessionUpdate: "agent_message_chunk",
					Content:       acp.TextBlock(reply),
				},
			},
		})
	}
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

func (a *fakeMobileACPAgent) crash(stderr string, exitErr error) {
	a.mu.Lock()
	a.stderrText = stderr
	closeFn := a.closePipe
	waitCh := a.waitCh
	a.mu.Unlock()
	if closeFn != nil {
		closeFn()
	}
	if waitCh != nil {
		select {
		case waitCh <- exitErr:
		default:
		}
	}
}

func (a *fakeMobileACPAgent) dial(
	_ context.Context, _ config.AgentConfig,
) (*acpclient.Transport, error) {
	c2aR, c2aW := io.Pipe()
	a2cR, a2cW := io.Pipe()
	waitCh := make(chan error, 1)
	closePipe := sync.OnceFunc(func() {
		_ = c2aW.Close()
		_ = a2cW.Close()
		select {
		case waitCh <- nil:
		default:
		}
	})
	a.mu.Lock()
	a.conn = acp.NewAgentSideConnection(a, a2cW, c2aR)
	a.closePipe = closePipe
	a.waitCh = waitCh
	a.mu.Unlock()
	return &acpclient.Transport{
		Stdin:  c2aW,
		Stdout: a2cR,
		Stderr: func() string {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.stderrText
		},
		Wait:  func() error { return <-waitCh },
		Close: func() error { closePipe(); return nil },
	}, nil
}

// faultInjectService 包装真实 hub 连接，仅在最外层连接边界按需注入单次 RPC 故障，
// 其余所有会话、历史、外部 ACP 协议与通知路径均走真实装配。
type faultInjectService struct {
	protocol.Service
	mu            sync.Mutex
	failNextThink bool
	failNextSend  bool
	failSendCh    chan struct{}
	sendBlockCh   chan struct{}
	histEnterCh   chan struct{}
	histBlockCh   chan struct{}
}

func (s *faultInjectService) Close() error {
	if c, ok := s.Service.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (s *faultInjectService) SetConfigOption(
	ctx context.Context, req protocol.SetConfigOptionRequest,
) (protocol.SetConfigOptionResponse, error) {
	if req.ConfigID == protocol.ConfigThinking {
		s.mu.Lock()
		fail := s.failNextThink
		s.failNextThink = false
		s.mu.Unlock()
		if fail {
			return protocol.SetConfigOptionResponse{}, errors.New("thinking temporarily failed")
		}
	}
	return s.Service.SetConfigOption(ctx, req)
}

func (s *faultInjectService) SendPrompt(
	ctx context.Context, req protocol.SendPromptRequest,
) (protocol.SendPromptResponse, error) {
	s.mu.Lock()
	fail := s.failNextSend
	s.failNextSend = false
	entered := s.failSendCh
	block := s.sendBlockCh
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
	return s.Service.SendPrompt(ctx, req)
}

func (s *faultInjectService) ListHistory(
	ctx context.Context, req protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	s.mu.Lock()
	entered := s.histEnterCh
	block := s.histBlockCh
	s.histEnterCh = nil
	s.histBlockCh = nil
	s.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return protocol.ListHistoryResponse{}, ctx.Err()
		}
	}
	return s.Service.ListHistory(ctx, req)
}

func setupRemoteStackWithACP(
	t *testing.T, llmURL string, ag *fakeMobileACPAgent, defaultCwd string,
	wrap func(protocol.Service) protocol.Service,
) *remoteStack {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	atlasDir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(atlasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf(`{
		"default_model": "p/m1",
		"default_thinking": "high",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m1": {"name": "Model One", "context_window": 64000, "reasoning_options": [{"type": "effort", "values": ["low", "high"]}]},
					"m2": {"name": "Model Two", "context_window": 128000},
					"m3": {"name": "Model Three", "context_window": 64000},
					"m4": {"name": "Model Four", "context_window": 64000},
					"m5": {"name": "Model Five", "context_window": 64000},
					"m6": {"name": "Model Six", "context_window": 64000},
					"m7": {"name": "Model Seven", "context_window": 64000},
					"m8": {"name": "Model Eight", "context_window": 64000}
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
	cfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "ext", Name: "ExtCoder", Command: "ext-stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(atlasDir, cfg, nil); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(atlasDir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir, Dial: ag.dial})
	auth, err := ws.OpenAuthStore(atlasDir)
	if err != nil {
		t.Fatal(err)
	}
	connect := h.Connect
	if wrap != nil {
		connect = func(sub protocol.Subscriber) protocol.Service {
			return wrap(h.Connect(sub))
		}
	}
	if defaultCwd == "" {
		defaultCwd = homeDir
	}
	srv := ws.NewServer(connect, ws.ServerOptions{
		CertDir:    atlasDir,
		Auth:       auth,
		DefaultCwd: func() string { return defaultCwd },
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

// 外部 Agent 独立选择器、横向可滚动多配置底栏，
// 以及模型搜索大小写不敏感、思考深度失败回滚可重试、分组长按建外部会话不卡加载、
// 远程删会话关闭长按菜单与后台重连不抢页回归测试（全链路真实装配 core/hub/acpclient/ws）。
func TestMobileExternalAgentAndConfigPickersE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	root := t.TempDir()
	ws1 := filepath.Join(root, "workspace")
	ws2 := filepath.Join(root, "very-long-mobile-workspace-dir")
	if err := os.MkdirAll(ws1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws2, 0o755); err != nil {
		t.Fatal(err)
	}
	title1, title2 := "已存外部会话", "待远程删除会话"
	ag := newFakeMobileACPAgent([]acp.SessionInfo{
		{SessionId: "ext-saved-1", Cwd: ws1, Title: &title1},
		{SessionId: "ext-saved-2", Cwd: ws2, Title: &title2},
	}, "ok")

	var thinkFaulted atomic.Bool
	stack := setupRemoteStackWithACP(t, llmSrv.URL, ag, ws1, func(svc protocol.Service) protocol.Service {
		return &faultInjectService{
			Service:       svc,
			failNextThink: thinkFaulted.CompareAndSwap(false, true),
		}
	})
	desktop := stack.hub.Connect(nil)
	if err := desktop.ReconnectAgent(t.Context(), protocol.ReconnectAgentRequest{AgentID: "ext"}); err != nil {
		t.Fatalf("预连接外部 Agent 失败：%v", err)
	}

	app, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	waitForUI(t, tt, "空白主页出现独立 Agent 胶囊与内置模型", func() bool {
		_, hasAgent := tt.Find("选择 Agent")
		return tt.HasText("今天想做点什么？") && hasAgent &&
			tt.HasExactText("Model One") && tt.HasExactText("High")
	})

	// 0. 回归验证：模型搜索大小写与空白规范化 + 思考深度切换失败回滚后可重试成功。
	if err := tt.Click("模型配置"); err != nil {
		t.Fatalf("打开模型与思考深度面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "思考深度分段条与模型筛选框就绪", func() bool {
		_, hasFilter := tt.Find("筛选模型")
		return hasFilter && tt.HasText("Low") && tt.HasText("High")
	})
	if err := tt.Focus("筛选模型"); err != nil {
		t.Fatalf("聚焦模型筛选框失败：%v", err)
	}
	tt.Type(" MODEL TWO ")
	tt.Frame()
	waitForUI(t, tt, "大写含空白关键词正常命中 Model Two", func() bool {
		return tt.HasExactText("Model Two") && !tt.HasExactText("Model Three")
	})
	if err := tt.Click("Low"); err != nil {
		t.Fatalf("首次点击 Low 失败：%v", err)
	}
	waitForUI(t, tt, "失败后提示错误且仍保留 High", func() bool {
		return tt.HasText("thinking temporarily failed")
	})
	if err := tt.Click("Low"); err != nil {
		t.Fatalf("失败回滚后再次点击 Low 重试失败：%v", err)
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("关闭模型面板失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "再次点击 Low 重试成功且底栏显示 Low", func() bool {
		return tt.HasExactText("Model One") && tt.HasExactText("Low") && !tt.HasExactText("High")
	})

	// 1. 回归验证：抽屉长按目录分组头用外部 Agent 新建会话不卡「连接中…」且直接加载外部配置。
	openDrawer(t, tt)
	tapDrawer(t, tt, "会话视图", "按项目", "完成")
	waitForUI(t, tt, "抽屉列出预置外部会话分组", func() bool {
		return tt.HasText("workspace") && tt.HasText("very-long-mobile-workspace-dir")
	})
	longPressLabel(t, tt, "切换分组 workspace")
	waitForUI(t, tt, "分组长按菜单列出外部 Agent 快捷新建", func() bool {
		return tt.HasText("使用 ExtCoder 新建会话")
	})
	if err := tt.Click("使用 ExtCoder 新建会话"); err != nil {
		t.Fatalf("点击使用 ExtCoder 新建会话失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "外部 Agent 空白页将全部配置直接渲染进横向滚动条且不出现更多配置按钮", func() bool {
		_, hasMore := tt.Find("更多配置")
		_, hasFast := tt.Find("极速模式")
		return tt.HasText("编程") && tt.HasText("Sonnet") && hasFast &&
			!hasMore && !tt.HasText("连接中…")
	})

	// 1b. 回归验证：外部 Agent 空白页切换工作目录后仍正常加载配置，不卡「连接中…」。
	if err := tt.Click("工作目录"); err != nil {
		t.Fatalf("打开工作目录面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(ws2); err != nil {
		t.Fatalf("切换外部会话工作目录失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "外部会话切换工作目录后配置就绪", func() bool {
		return tt.HasText("very-long-mobile-workspace-dir") && tt.HasText("编程") &&
			!tt.HasText("连接中…")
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

	// 3. 底栏横向滚动条完整展示全部配置且不截断；长目录使「极速模式」溢出右缘后，
	// 左滑滚动条将其移入可视区且不误触右侧抽屉，随后直接点按切换。
	fastRect, ok := tt.Find("极速模式")
	if !ok {
		t.Fatalf("底栏横向滚动条未找到极速模式按钮，当前文本：%q", tt.Texts())
	}
	if fastRect.X+fastRect.W <= 360 {
		t.Fatalf("长工作目录与多外部配置应横向溢出滚动条而非被压缩截断，实际 极速模式 区域=%+v",
			fastRect)
	}
	y := fastRect.Y + fastRect.H/2
	tt.FingerDown(ui.Point{X: 300, Y: y})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 300 - float32(i)*26, Y: y})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 92, Y: y})
	tt.Advance(250 * time.Millisecond)
	if _, opened := tt.Find("关闭工作区面板"); opened {
		t.Fatal("滑动底栏横向配置条不应误触发右侧工作区抽屉")
	}
	afterRect, ok := tt.Find("极速模式")
	if !ok || afterRect.X >= fastRect.X-30 {
		t.Fatalf("左滑底栏横向配置条未发生预期滚动：滚动前=%+v 滚动后=%+v", fastRect, afterRect)
	}
	if err := tt.Click("极速模式"); err != nil {
		t.Fatalf("点击底栏极速模式开关失败：%v", err)
	}
	waitForUI(t, tt, "外部 ACP 对端收到模式与极速模式配置变更", func() bool {
		ag.mu.Lock()
		defer ag.mu.Unlock()
		return len(ag.setReqs) >= 2 && ag.modeVal == "plan" && ag.fastVal
	})

	// 4. 回归验证：长按非当前会话弹出操作菜单期间桌面端删除该会话，操作菜单应自动关闭。
	openDrawer(t, tt)
	longPressLabel(t, tt, "待远程删除会话")
	waitForUI(t, tt, "非当前会话操作菜单打开", func() bool {
		return tt.HasText("复制目录路径")
	})
	listed, err := desktop.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil {
		t.Fatalf("桌面端查询会话列表失败：%v", err)
	}
	delIdx := slices.IndexFunc(listed.Sessions, func(s protocol.SessionInfo) bool {
		return s.Title == "待远程删除会话"
	})
	if delIdx < 0 {
		t.Fatalf("未在桌面端会话列表找到待删除会话：%+v", listed.Sessions)
	}
	if err := desktop.DeleteSession(t.Context(), protocol.DeleteSessionRequest{
		SessionID: listed.Sessions[delIdx].SessionID,
	}); err != nil {
		t.Fatalf("桌面端删除外部会话失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "远程删会话后操作菜单自动关闭", func() bool {
		return !tt.HasText("复制目录路径")
	})

	// 5. 回归验证：在设置页时发生断连并触发回前台后台重连，重连成功后停留在设置页不被踢回主页。
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开设置页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "位于设置页", func() bool {
		_, hasBack := tt.Find("返回")
		return hasBack && tt.HasText("外观")
	})
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	_ = stack.wsServer.Stop(stopCtx)
	cancelStop()
	waitForUI(t, tt, "设置页感知断连", func() bool {
		return tt.HasText("已断开")
	})
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 ws.Server 失败：%v", err)
	}
	app.SimulateForeground()
	waitForUI(t, tt, "后台重连成功且停留在设置页", func() bool {
		_, hasBack := tt.Find("返回")
		return tt.HasText("已连接") && hasBack && tt.HasText("外观")
	})
	assertReactiveHealth(t, tt)
}

// 移动端黑盒端到端测试（全链路真实装配 core/hub/acpclient/ws）：
// 1. 用户消息「填入输入框」与 Mermaid 触屏常显展开按钮 + 「预览 / 源码」分段切换；
// 2. 抽屉目录分组平滑折叠展开与长按「新建会话」按 Agent 新建菜单；
// 3. 外部 Agent 断连横幅展开真实 stderr 日志；
// 4. 发送失败时保留「未发送的草稿」并支持 Toast「撤销」与「追加到输入框」；
// 5. 设置页已配对卡片默认收起详情与重配、50/50 等宽按钮与智能粘贴按钮。
func TestMobileConsistencyAndResilienceE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	root := t.TempDir()
	wsDir := filepath.Join(root, "workspace")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mermaidReply := "```mermaid\nflowchart LR\n  A[Start] --> B[Done]\n```\n"
	ag := newFakeMobileACPAgent(nil, mermaidReply)

	failSendCh := make(chan struct{})
	sendBlockCh := make(chan struct{})
	var sendFaulted atomic.Bool
	stack := setupRemoteStackWithACP(t, llmSrv.URL, ag, wsDir, func(svc protocol.Service) protocol.Service {
		return &faultInjectService{
			Service:      svc,
			failNextSend: sendFaulted.CompareAndSwap(false, true),
			failSendCh:   failSendCh,
			sendBlockCh:  sendBlockCh,
		}
	})

	// 通过桌面端真实发起一轮外部 ACP 对话，使会话入索引并携带真实 Mermaid 回复历史。
	doneCh := make(chan struct{}, 2)
	desktop := stack.hub.Connect(subFunc(func(n protocol.Notification) {
		if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
			doneCh <- struct{}{}
		}
	}))
	created, err := desktop.NewSession(t.Context(), protocol.NewSessionRequest{
		Cwd:     wsDir,
		AgentID: "ext",
	})
	if err != nil {
		t.Fatalf("桌面端新建外部会话失败：%v", err)
	}
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("画出流程")},
	}); err != nil {
		t.Fatalf("桌面端发送外部消息失败：%v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待外部 Mermaid 首轮完成超时")
	}

	_, tt := mountMobileApp(t)
	// 验证内嵌等宽代码字体 JetBrains Mono 已成功注册且识别为等宽字体。
	if !slices.ContainsFunc(ui.FontFamilies(), func(f ui.FontFamily) bool {
		return f.Name == "JetBrains Mono" && f.Registered && f.Monospaced
	}) {
		t.Fatal("未检测到已注册的内嵌等宽字体 JetBrains Mono")
	}
	pairFromLanding(t, tt, stack.newPairingURI(t))

	// 1. 抽屉长按「新建会话」弹出按 Agent 新建菜单，且目录组支持平滑折叠与展开。
	openDrawer(t, tt)
	tapDrawer(t, tt, "会话视图", "按项目", "完成")
	waitForUI(t, tt, "抽屉列出外部会话", func() bool {
		return tt.HasText("画出流程") && tt.HasText("workspace")
	})
	if err := tt.Click("切换分组 workspace"); err != nil {
		t.Fatalf("折叠目录组失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "目录组折叠并显示计数", func() bool {
		return tt.HasText("workspace · 1") && !tt.HasText("画出流程")
	})
	if err := tt.Click("切换分组 workspace"); err != nil {
		t.Fatalf("展开目录组失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "目录组重新展开", func() bool {
		return tt.HasText("画出流程")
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
		return tt.HasText("画出流程") && tt.HasText("ExtCoder · workspace")
	})
	if err := tt.Click("画出流程"); err != nil {
		t.Fatalf("从搜索页打开会话失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)

	// 3. 验证真实历史回放后的「填入输入框」与 Mermaid 触屏展开 + 「预览 / 源码」切换。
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
	case <-failSendCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待进入模拟失败的 SendPrompt 超时")
	}
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("发送期间聚焦输入框失败：%v", err)
	}
	tt.Type("新输入内容")
	close(sendBlockCh)
	waitForUI(t, tt, "展示未发送的草稿与追加按钮", func() bool {
		return tt.HasText("未发送的草稿") && tt.HasText("追加到输入框")
	})
	appendRect, okAppend := tt.Find("追加到输入框")
	removeRect, okRemove := tt.Find("移除草稿")
	if !okAppend || !okRemove || appendRect.H != 36 || removeRect.H != appendRect.H {
		t.Fatalf("退回草稿行操作按钮应统一为 36 DIP，实际：追加=%.1f 移除=%.1f",
			appendRect.H, removeRect.H)
	}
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

	// 5. 模拟真实外部 Agent 进程异常退出，验证断连横幅支持展开与收起 stderr 日志。
	ag.crash("stderr-trace-line-42", errors.New("exit status 1"))
	waitForUI(t, tt, "断连横幅显示查看日志按钮", func() bool {
		return tt.HasText("查看日志")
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

	// 6. 验证设置页已配对卡片默认收起连接详情与重新配对表单、50/50 等宽按钮及智能粘贴按钮。
	openDrawer(t, tt)
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("进入设置页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "已配对设置页默认收起扫码配对与证书指纹", func() bool {
		return tt.HasText("断开") && tt.HasText("重新配对") && tt.HasText("连接详情") &&
			tt.HasText("清除配对…") && !tt.HasText("扫码配对") && !tt.HasText("TLS 证书指纹")
	})
	disRect, ok1 := tt.Find("断开")
	repRect, ok2 := tt.Find("重新配对")
	if !ok1 || !ok2 || math.Abs(float64(disRect.W-repRect.W)) > 1 {
		t.Fatalf("期望「断开」与「重新配对」等宽（50/50），实际：断开=%+v 重新配对=%+v", disRect, repRect)
	}
	if err := tt.Click("连接详情"); err != nil {
		t.Fatalf("展开连接详情失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "展开连接详情后展示连接地址与证书指纹", func() bool {
		return tt.HasText("连接地址") && tt.HasText("TLS 证书指纹")
	})
	copyURLRect, okCopyURL := tt.Find("复制连接地址")
	if !okCopyURL || copyURLRect.H != 36 {
		t.Fatalf("连接详情行内复制按钮应为 36 DIP 紧凑尺寸，实际：ok=%v rect=%+v",
			okCopyURL, copyURLRect)
	}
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
	scanRect, okScan := tt.Find("扫码配对")
	if !okScan || disRect.H != 44 || repRect.H != 44 || scanRect.H != 44 {
		t.Fatalf("远程连接卡片主按钮高度应统一为 44 DIP，实际：断开=%.1f 重新配对=%.1f 扫码=%.1f",
			disRect.H, repRect.H, scanRect.H)
	}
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

// 窄屏环境状态条防重叠回归测试（375×812）：
// 当工作目录名、外部 Agent 名、模型名与思考深度均很长时，各胶囊不得彼此重叠或越界，
// 左侧工作目录须保留可读宽度，且思考深度标签不得被长模型名截断。
func TestMobileStatusRowNoOverlapOnNarrowScreenE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	root := t.TempDir()
	longDir := filepath.Join(root, "super-long-mobile-workspace-directory-name")
	if err := os.MkdirAll(longDir, 0o755); err != nil {
		t.Fatal(err)
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	atlasDir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(atlasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf(`{
		"default_model": "p/long",
		"default_thinking": "high",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"long": {
						"name": "Model One Ultra Long Reasoning Enterprise Edition 2026",
						"context_window": 128000,
						"reasoning_options": [{"type": "effort", "values": ["low", "high"]}]
					}
				}
			}
		}
	}`, llmSrv.URL)
	for name, content := range map[string]string{
		"settings.json": settings,
		"auth.json":     `{"p":"test-key"}`,
	} {
		if err := os.WriteFile(filepath.Join(atlasDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	agCfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "ext", Name: "Super Long External Agent Name", Command: "ext-stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(atlasDir, agCfg, nil); err != nil {
		t.Fatal(err)
	}
	ag := newFakeMobileACPAgent(nil, "ok")
	db, err := store.Open(t.Context(), filepath.Join(atlasDir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir, Dial: ag.dial})
	auth, err := ws.OpenAuthStore(atlasDir)
	if err != nil {
		t.Fatal(err)
	}
	srv := ws.NewServer(h.Connect, ws.ServerOptions{
		CertDir:    atlasDir,
		Auth:       auth,
		DefaultCwd: func() string { return longDir },
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = srv.Close(context.Background())
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	p, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	app := mobile.New()
	tt := ui.NewTester(app.View(), 375, 812)
	tt.SetInsets(47, 0, 34, 0)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	tt.Frame()
	pairFromLanding(t, tt, ws.BuildPairingURI(st.URLs[0], st.Fingerprint, p.Code))

	waitForUI(t, tt, "窄屏下底栏目录、Agent、模型与思考深度均就绪", func() bool {
		_, hasFolder := tt.Find("工作目录")
		_, hasAgent := tt.Find("选择 Agent")
		_, hasModel := tt.Find("模型配置")
		return hasFolder && hasAgent && hasModel && tt.HasExactText("High")
	})

	folderRect, ok1 := tt.Find("工作目录")
	agentRect, ok2 := tt.Find("选择 Agent")
	modelRect, ok3 := tt.Find("模型配置")
	thinkRect, ok4 := tt.Find("High")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("未能定位底栏全部胶囊：folder=%v agent=%v model=%v think=%v", ok1, ok2, ok3, ok4)
	}
	if folderRect.W < 70 {
		t.Fatalf("窄屏超长配置不应把左侧目录挤扁，实际目录胶囊宽度 = %.1f（%+v）", folderRect.W, folderRect)
	}
	if folderRect.X+folderRect.W > agentRect.X+0.5 {
		t.Fatalf("目录胶囊与 Agent 胶囊重叠：folder=%+v agent=%+v", folderRect, agentRect)
	}
	if agentRect.X+agentRect.W > modelRect.X+0.5 {
		t.Fatalf("Agent 胶囊与模型胶囊重叠：agent=%+v model=%+v", agentRect, modelRect)
	}
	if modelRect.X+modelRect.W <= 375.5 {
		t.Fatalf("窄屏超长配置应完整展开并横向溢出供滚动而非被截断：model=%+v", modelRect)
	}
	if thinkRect.W <= 0 || thinkRect.X < modelRect.X-0.5 || thinkRect.X+thinkRect.W > modelRect.X+modelRect.W+0.5 {
		t.Fatalf("思考深度标签应完整位于模型胶囊内：think=%+v model=%+v", thinkRect, modelRect)
	}
	usageBtn, hasUsage := findButtonByPrefix(tt, "上下文已用 ")
	if !hasUsage {
		t.Fatalf("窄屏底栏应固定展示右侧上下文圆环，当前文本：%q", tt.Texts())
	}
	usageRect, okUsage := tt.Find(usageBtn.Name)
	if !okUsage || usageRect.X+usageRect.W > 375.5 {
		t.Fatalf("右侧上下文圆环应固定停留在屏幕内：ok=%v usage=%+v", okUsage, usageRect)
	}

	// 回归验证：在底栏胶囊上竖向拖拽不应被误劫持为横向滚动。
	y := folderRect.Y + folderRect.H/2
	tt.FingerDown(ui.Point{X: 120, Y: y})
	for i := 1; i <= 6; i++ {
		tt.FingerMove(ui.Point{X: 120, Y: y - float32(i)*18})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 120, Y: y - 108})
	tt.Advance(200 * time.Millisecond)
	afterVert, ok := tt.Find("模型配置")
	if !ok || afterVert.X < modelRect.X-1 || afterVert.X > modelRect.X+1 {
		t.Fatalf("竖向拖拽底栏不应触发横向滚动：拖拽前=%+v 拖拽后=%+v", modelRect, afterVert)
	}

	// 左滑底栏横向滚动条应将右侧模型胶囊滚入可视区，同时右侧上下文圆环保持原地固定。
	tt.FingerDown(ui.Point{X: 300, Y: y})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 300 - float32(i)*28, Y: y})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 76, Y: y})
	tt.Advance(250 * time.Millisecond)
	afterModel, ok := tt.Find("模型配置")
	if !ok || afterModel.X >= modelRect.X-50 || afterModel.X >= usageRect.X {
		t.Fatalf("左滑窄屏底栏未将模型胶囊滚入可视区：滚动前=%+v 滚动后=%+v usage=%+v",
			modelRect, afterModel, usageRect)
	}
	afterUsage, ok := tt.Find(usageBtn.Name)
	if !ok || afterUsage.X != usageRect.X {
		t.Fatalf("横向滚动后右侧上下文圆环应保持固定不动：滚动前=%+v 滚动后=%+v",
			usageRect, afterUsage)
	}
	assertReactiveHealth(t, tt)
}

// 冷启动宽限期防闪烁与短耗时 Loading 延迟显现黑盒 E2E 测试：
// 1. 已配对冷启动快连（< 250ms）全程不闪现「扫码配对」或「连接中…」引导页，直接进入工作区；
// 2. 未配对冷启动（无凭据）立即结束宽限期，不等 250ms 即展示「扫码配对」引导页；
// 3. 慢速冷启动超过 250ms 宽限期后平滑显示连接页，避免长时间空白；
// 4. 打开历史会话在 150ms 内不闪现「正在载入会话」，超时后才展示并在历史就绪后切换为消息列表。
func TestMobileBootGraceAndLoadingDelayE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "历史回复正文")
	}))
	t.Cleanup(llmSrv.Close)

	histEnterCh := make(chan struct{})
	histBlockCh := make(chan struct{})
	releaseHist := sync.OnceFunc(func() { close(histBlockCh) })
	t.Cleanup(releaseHist)
	var histHooked atomic.Bool
	ag := newFakeMobileACPAgent(nil, "ok")
	stack := setupRemoteStackWithACP(t, llmSrv.URL, ag, "", func(svc protocol.Service) protocol.Service {
		if histHooked.CompareAndSwap(false, true) {
			return &faultInjectService{
				Service:     svc,
				histEnterCh: histEnterCh,
				histBlockCh: histBlockCh,
			}
		}
		return svc
	})
	seedSessionTurns(t, stack.hub, stack.homeDir, "延迟加载回归会话", 1)

	// 通过真实 /pair 接口换取已配对设备令牌，用于模拟冷启动自动建连。
	p, err := stack.auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	pairResp, err := ws.Pair(t.Context(), stack.wsURL, stack.fp, p.Code, "iPhone Test")
	if err != nil {
		t.Fatalf("真实配对换取令牌失败：%v", err)
	}

	// 1. 已配对冷启动快连：宽限期内不闪现扫码页与连接卡片，直接切入工作区。
	bootApp := mobile.NewBooting()
	tt := ui.NewTester(bootApp.View(), 390, 844)
	tt.SetInsets(59, 0, 34, 0)
	t.Cleanup(func() {
		bootApp.Close()
		tt.Close()
	})
	tt.Frame()
	if tt.HasText("扫码配对") || tt.HasText("连接桌面端") || tt.HasText("连接中…") {
		t.Fatalf("冷启动宽限期首帧不应闪现引导页或连接卡片：%q", tt.Texts())
	}
	bootApp.SimulateBootCredentials(stack.wsURL, stack.fp, pairResp.Token)
	sawLandingFlash := false
	waitForUI(t, tt, "已配对快连直接进入工作区", func() bool {
		if tt.HasText("扫码配对") || tt.HasText("连接桌面端") {
			sawLandingFlash = true
		}
		return tt.HasText("今天想做点什么？") && tt.HasExactText("Model One")
	})
	if sawLandingFlash {
		t.Fatal("已配对冷启动快连期间闪现了未配对引导页")
	}

	// 4. 打开历史会话：150ms 内不闪「正在载入会话」，超过 150ms 仍在加载才显示。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉列出历史会话", func() bool {
		return tt.HasText("延迟加载回归会话-1")
	})
	if err := tt.Click("延迟加载回归会话-1"); err != nil {
		t.Fatalf("点击历史会话失败：%v", err)
	}
	select {
	case <-histEnterCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待进入 ListHistory 阻塞点超时")
	}
	tt.Advance(80 * time.Millisecond)
	if tt.HasText("正在载入会话") {
		t.Fatal("加载耗时不足 150ms 时不应闪现「正在载入会话」")
	}
	tt.Advance(120 * time.Millisecond)
	waitForUI(t, tt, "加载超过 150ms 后显现正在载入会话", func() bool {
		return tt.HasText("正在载入会话")
	})
	releaseHist()
	waitForUI(t, tt, "历史返回后展示正文并收起加载环", func() bool {
		return tt.HasText("历史回复正文") && !tt.HasText("正在载入会话")
	})
	assertReactiveHealth(t, tt)

	// 2. 未配对冷启动：无凭据立即结束宽限期，直接显示扫码引导页，不白等 250ms。
	unpairedApp := mobile.NewBooting()
	tt2 := ui.NewTester(unpairedApp.View(), 390, 844)
	t.Cleanup(func() {
		unpairedApp.Close()
		tt2.Close()
	})
	tt2.Frame()
	if tt2.HasText("扫码配对") {
		t.Fatal("读钥匙串完成前不应提前渲染扫码配对页")
	}
	unpairedApp.SimulateBootCredentials("", "", "")
	tt2.Advance(50 * time.Millisecond)
	if !tt2.HasText("扫码配对") {
		t.Fatalf("无凭据冷启动应立即结束宽限期展示扫码配对页，当前：%q", tt2.Texts())
	}
	assertReactiveHealth(t, tt2)

	// 3. 慢速冷启动超过 250ms 宽限期：自动退出宽限期并显示引导页，不永久白屏。
	slowApp := mobile.NewBooting()
	tt3 := ui.NewTester(slowApp.View(), 390, 844)
	t.Cleanup(func() {
		slowApp.Close()
		tt3.Close()
	})
	tt3.Frame()
	tt3.Advance(100 * time.Millisecond)
	if tt3.HasText("扫码配对") {
		t.Fatal("未满 250ms 宽限期前不应提前退出启动空白态")
	}
	tt3.Advance(200 * time.Millisecond)
	waitForUI(t, tt3, "超过 250ms 宽限期后平滑显示引导页", func() bool {
		return tt3.HasText("扫码配对")
	})
	assertReactiveHealth(t, tt3)
}

type proxyPair struct {
	a, b   net.Conn
	mu     sync.Mutex
	freeze chan struct{}
}

func (pp *proxyPair) waitUnfrozen() {
	pp.mu.Lock()
	ch := pp.freeze
	pp.mu.Unlock()
	if ch != nil {
		<-ch
	}
}

func (pp *proxyPair) close() {
	pp.mu.Lock()
	if pp.freeze != nil {
		close(pp.freeze)
		pp.freeze = nil
	}
	pp.mu.Unlock()
	_ = pp.a.Close()
	_ = pp.b.Close()
}

// faultyTCPProxy 在真实 wss:// 服务端前提供透明 TCP 代理，用于确定性复现
// faultyTCPProxy 在移动端与 ws.Server 之间转发 TCP，供 E2E 测试确定性模拟
// Android 后台掐断 TCP（ECONNABORTED）、半开僵尸连接与在途拨号门闩，不依赖 mock 内部组件。
type faultyTCPProxy struct {
	ln     net.Listener
	target string

	mu        sync.Mutex
	pairs     []*proxyPair
	closed    bool
	dialEnter chan struct{}
	dialHold  chan struct{}
	connCount atomic.Int32
}

func newFaultyTCPProxy(t *testing.T, target string) *faultyTCPProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动本地 TCP 代理失败：%v", err)
	}
	p := &faultyTCPProxy{ln: ln, target: target}
	t.Cleanup(func() { p.close() })
	go p.acceptLoop()
	return p
}

func (p *faultyTCPProxy) addr() string { return p.ln.Addr().String() }

// armDialHold 在下一次收到新 TCP 连接时发信号并阻塞转发，便于在拨号在途瞬间断言界面不闪烁。
func (p *faultyTCPProxy) armDialHold() (entered <-chan struct{}, release func()) {
	enterCh := make(chan struct{})
	holdCh := make(chan struct{})
	p.mu.Lock()
	p.dialEnter = enterCh
	p.dialHold = holdCh
	p.mu.Unlock()
	return enterCh, sync.OnceFunc(func() { close(holdCh) })
}

func (p *faultyTCPProxy) acceptLoop() {
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.connCount.Add(1)
		p.mu.Lock()
		enterCh, holdCh := p.dialEnter, p.dialHold
		p.dialEnter, p.dialHold = nil, nil
		p.mu.Unlock()
		if enterCh != nil {
			close(enterCh)
		}
		if holdCh != nil {
			<-holdCh
		}
		upstream, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = client.Close()
			continue
		}
		pair := &proxyPair{a: client, b: upstream}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			pair.close()
			return
		}
		p.pairs = append(p.pairs, pair)
		p.mu.Unlock()
		go p.pipe(pair, client, upstream)
		go p.pipe(pair, upstream, client)
	}
}

func (p *faultyTCPProxy) pipe(pair *proxyPair, dst, src net.Conn) {
	buf := make([]byte, 16*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			pair.waitUnfrozen()
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			_ = dst.Close()
			return
		}
	}
}

func (p *faultyTCPProxy) dropAll() {
	p.mu.Lock()
	pairs := p.pairs
	p.pairs = nil
	p.mu.Unlock()
	for _, pair := range pairs {
		pair.close()
	}
}

// blackholeCurrent 仅冻结当前已有连接模拟半开僵尸连接，新建重连连接不受影响。
func (p *faultyTCPProxy) blackholeCurrent() {
	p.mu.Lock()
	pairs := slices.Clone(p.pairs)
	p.mu.Unlock()
	for _, pair := range pairs {
		pair.mu.Lock()
		if pair.freeze == nil {
			pair.freeze = make(chan struct{})
		}
		pair.mu.Unlock()
	}
}

func (p *faultyTCPProxy) close() {
	p.mu.Lock()
	p.closed = true
	pairs := p.pairs
	p.pairs = nil
	p.mu.Unlock()
	_ = p.ln.Close()
	for _, pair := range pairs {
		pair.close()
	}
}

// 前台自动静默重连、回前台探活半开僵尸连接、后台不空耗电重连与友好中文断连文案黑盒 E2E 测试。
func TestMobileForegroundAutoReconnectProbeAndFriendlyErrorE2E(t *testing.T) {
	var turn atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := turn.Add(1)
		writeSSEText(w, fmt.Sprintf("第 %d 轮远程同步回复", n))
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	proxy := newFaultyTCPProxy(t, stack.addr)
	proxyURL := "wss://" + proxy.addr() + ws.Path

	p, err := stack.auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	uri := ws.BuildPairingURI(proxyURL, stack.fp, p.Code)

	app, tt := mountMobileApp(t)
	pairFromLanding(t, tt, uri)

	// 先发一轮建立已保存会话，便于验证自动重连后追平桌面端后台消息。
	sendMobilePrompt(t, tt, "建立同步会话")
	waitForUI(t, tt, "首轮回复送达", func() bool {
		return tt.HasText("第 1 轮远程同步回复")
	})

	// 1. 前台 TCP 突然被系统掐断（模拟 Android ECONNABORTED 晚于 onResume 到达）：
	//    无需手动点击「重新连接」或再次触发 onResume，移动端应静默自动重连并追平新消息。
	beforeConns := proxy.connCount.Load()
	doneCh := make(chan struct{}, 2)
	desktop := stack.hub.Connect(subFunc(func(n protocol.Notification) {
		if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
			doneCh <- struct{}{}
		}
	}))
	listed, err := desktop.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil || len(listed.Sessions) == 0 {
		t.Fatalf("桌面端查询会话失败：err=%v list=%+v", err, listed.Sessions)
	}
	sid := listed.Sessions[0].SessionID
	if _, err := desktop.OpenSession(t.Context(), protocol.OpenSessionRequest{SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	proxy.dropAll()
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: sid,
		Prompt:    []protocol.ContentBlock{protocol.Text("断连瞬间桌面追加消息")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第 2 轮完成超时")
	}
	sawRawErr := false
	waitForUI(t, tt, "前台 TCP 中止后静默自动重连并追平回复", func() bool {
		joined := strings.Join(tt.Texts(), "\n")
		if strings.Contains(joined, "read tcp") || strings.Contains(joined, "failed to get reader") {
			sawRawErr = true
		}
		return proxy.connCount.Load() > beforeConns &&
			tt.HasText("第 2 轮远程同步回复") && !tt.HasText("重新连接")
	})
	if sawRawErr {
		t.Fatal("前台断连期间不应暴露底层英文 read tcp 错误文案")
	}

	// 2. 退到后台后发生断连：后台期间不应发起无意义重连；回前台后立刻自动恢复。
	app.SimulateBackground()
	bgBefore := proxy.connCount.Load()
	proxy.dropAll()
	waitForUI(t, tt, "后台断连后进入断开态且展示友好中文文案", func() bool {
		return tt.HasText("与桌面端的连接已中断") && tt.HasText("重新连接")
	})
	tt.Advance(2 * time.Second)
	if got := proxy.connCount.Load(); got != bgBefore {
		t.Fatalf("应用在后台期间不应自动发起重连，期望连接数=%d 实际=%d", bgBefore, got)
	}
	app.SimulateForeground()
	waitForUI(t, tt, "回到前台后立即自动重连成功", func() bool {
		return proxy.connCount.Load() > bgBefore &&
			!tt.HasText("重新连接") && !tt.HasText("连接中…")
	})

	// 3. 半开僵尸连接：回前台通过 2s 短超时 Ping 探活识别假在线并自动静默重建连接。
	zombieBefore := proxy.connCount.Load()
	proxy.blackholeCurrent()
	app.SimulateForeground()
	waitForUI(t, tt, "回前台探活发现僵尸连接并重建新连接", func() bool {
		return proxy.connCount.Load() > zombieBefore &&
			stack.wsServer.Status().Clients >= 1 &&
			!tt.HasText("重新连接") && !tt.HasText("连接中…")
	})

	// 4. 桌面端真正关闭时展示友好中文错误，并在桌面端恢复后经前台退避定时器自动重连。
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	_ = stack.wsServer.Stop(stopCtx)
	cancelStop()
	proxy.dropAll()
	waitForUI(t, tt, "桌面端停服时展示友好中文提示且不暴露英文错误", func() bool {
		joined := strings.Join(tt.Texts(), "\n")
		if strings.Contains(joined, "connection refused") ||
			strings.Contains(joined, "read tcp") ||
			strings.Contains(joined, "EOF") {
			t.Fatalf("不应向用户暴露底层英文错误：%q", joined)
		}
		return tt.HasText("与桌面端的连接已中断") && tt.HasText("重新连接")
	})
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 wsServer 失败：%v", err)
	}
	tt.Advance(1100 * time.Millisecond)
	waitForUI(t, tt, "桌面端恢复后前台退避自动重连成功", func() bool {
		return !tt.HasText("重新连接") && tt.HasText("第 2 轮远程同步回复")
	})
	assertReactiveHealth(t, tt)
}

func writeTestQRPNG(t *testing.T, content string) string {
	t.Helper()
	code, err := qr.Encode(content, qr.M)
	if err != nil {
		t.Fatalf("生成二维码失败：%v", err)
	}
	const (
		scale  = 8
		margin = 4
	)
	side := (code.Size + 2*margin) * scale
	img := image.NewGray(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	for y := range code.Size {
		for x := range code.Size {
			if !code.Black(x, y) {
				continue
			}
			for dy := range scale {
				for dx := range scale {
					img.SetGray((x+margin)*scale+dx, (y+margin)*scale+dy, color.Gray{Y: 0})
				}
			}
		}
	}
	p := filepath.Join(t.TempDir(), "pair-qr.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("创建二维码图片文件失败：%v", err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("编码二维码 PNG 失败：%v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭二维码 PNG 失败：%v", err)
	}
	return p
}

func writeBlankPNG(t *testing.T) string {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	p := filepath.Join(t.TempDir(), "blank.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("创建空白图片失败：%v", err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("编码空白 PNG 失败：%v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭空白 PNG 失败：%v", err)
	}
	return p
}

// TestMobileAlbumQRPairingAndKeyboardDismissE2E 验证移动端相册选图离线识别配对二维码
// （camera.ReadCodes）以及对话列表手指拖动自动失焦收起软键盘（Element.KeyboardDismiss）。
func TestMobileAlbumQRPairingAndKeyboardDismissE2E(t *testing.T) {
	llmServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "这是一段用于测试滑动失焦的助手回复正文")
	}))
	t.Cleanup(llmServer.Close)
	stack := setupRemoteStack(t, llmServer.URL)

	app := mobile.New()
	var nextPath atomic.Value
	app.SetPickQRImage(func(context.Context) ([]string, error) {
		p, _ := nextPath.Load().(string)
		if p == "" {
			return nil, nil
		}
		return []string{p}, nil
	})
	tt := ui.NewTester(app.View(), 390, 844)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	waitForUI(t, tt, "未配对引导页展示扫码配对与相册识别", func() bool {
		return tt.HasText("扫码配对") && tt.HasText("相册识别")
	})

	pairURI := stack.newPairingURI(t)
	if runtime.GOOS == "darwin" {
		// 1. 损坏图片：提示无法读取。
		badPath := filepath.Join(t.TempDir(), "corrupt.png")
		if err := os.WriteFile(badPath, []byte("not-a-png"), 0o600); err != nil {
			t.Fatalf("写入损坏图片失败：%v", err)
		}
		nextPath.Store(badPath)
		if err := tt.Click("相册识别"); err != nil {
			t.Fatalf("点击相册识别失败：%v", err)
		}
		waitForUI(t, tt, "损坏图片提示无法读取", func() bool {
			return tt.HasText("无法读取所选图片，请换一张清晰的二维码图片")
		})

		// 2. 空白图片：提示未识别到 Atlas 配对二维码。
		nextPath.Store(writeBlankPNG(t))
		if err := tt.Click("相册识别"); err != nil {
			t.Fatalf("点击相册识别失败：%v", err)
		}
		waitForUI(t, tt, "空白图片提示未识别到配对二维码", func() bool {
			return tt.HasText("图片中未识别到 Atlas 配对二维码")
		})

		// 3. 合法配对二维码 PNG：通过 Vision 识别并完成真实握手连接进入工作区。
		nextPath.Store(writeTestQRPNG(t, pairURI))
		if err := tt.Click("相册识别"); err != nil {
			t.Fatalf("点击相册识别失败：%v", err)
		}
		waitForUI(t, tt, "相册识别配对二维码后自动进入主工作区", func() bool {
			_, ok := tt.Find(mobilePromptPlaceholder)
			return ok
		})
	} else {
		// 非 macOS/移动端宿主下 camera.ReadCodes 返回 ErrUnsupported，应提示改用粘贴配对码。
		nextPath.Store(writeBlankPNG(t))
		if err := tt.Click("相册识别"); err != nil {
			t.Fatalf("点击相册识别失败：%v", err)
		}
		waitForUI(t, tt, "不支持图片识别平台展示回退提示", func() bool {
			return tt.HasText("当前设备不支持从图片识别二维码，请粘贴配对码")
		})
		if err := tt.Focus(mobilePairPlaceholder); err != nil {
			t.Fatalf("聚焦配对码输入框失败：%v", err)
		}
		tt.Type(pairURI)
		tt.Frame()
		if err := tt.Click("配对"); err != nil {
			t.Fatalf("点击配对失败：%v", err)
		}
		waitForUI(t, tt, "粘贴配对码后进入主工作区", func() bool {
			_, ok := tt.Find(mobilePromptPlaceholder)
			return ok
		})
	}

	// 4. 发一轮消息使对话列表渲染，随后聚焦输入框并在列表区域手指拖动，验证 KeyboardDismiss 失焦。
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦消息输入框失败：%v", err)
	}
	tt.Type("验证滑动收起键盘")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("点击发送失败：%v", err)
	}
	waitForUI(t, tt, "助手回复渲染完成", func() bool {
		return tt.HasText("这是一段用于测试滑动失焦的助手回复正文")
	})
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("再次聚焦输入框失败：%v", err)
	}
	if !tt.Focused(mobilePromptPlaceholder) {
		t.Fatal("拖动列表前消息输入框应处于聚焦态")
	}
	replyRect, ok := tt.Find("这是一段用于测试滑动失焦的助手回复正文")
	if !ok {
		t.Fatalf("未找到对话列表中的助手回复，当前文本：%q", tt.Texts())
	}
	startX := replyRect.X + replyRect.W/2
	startY := replyRect.Y + replyRect.H + 40
	tt.FingerDown(ui.Point{X: startX, Y: startY})
	tt.FingerMove(ui.Point{X: startX, Y: startY - 24})
	tt.FingerMove(ui.Point{X: startX, Y: startY - 56})
	// KeyboardDismiss 应在手指开始拖动时立即清除焦点并收起软键盘，而不是等到抬手才失焦。
	if tt.Focused(mobilePromptPlaceholder) {
		t.Fatal("手指在对话列表开始拖动后输入框应立即失焦（KeyboardDismiss）")
	}
	tt.FingerUp(ui.Point{X: startX, Y: startY - 56})
	assertReactiveHealth(t, tt)
}

func mountMobileAppWithPrefs(
	t *testing.T, prefsPath string,
) (*mobile.App, *ui.Tester, func()) {
	t.Helper()
	app := mobile.NewWithPrefsFile(prefsPath)
	tt := ui.NewTester(app.View(), 390, 844)
	tt.SetInsets(59, 0, 34, 0)
	cleanup := sync.OnceFunc(func() {
		app.Close()
		tt.Close()
	})
	t.Cleanup(cleanup)
	tt.Frame()
	return app, tt, cleanup
}

// TestMobileDrawerGroupCollapsedPersistence 验证移动端抽屉目录分组的展开/收起状态
// 能经偏好文件跨重启持久化，并在目录会话清空或清除配对时自动清理。
func TestMobileDrawerGroupCollapsedPersistence(t *testing.T) {
	llmServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "已收到")
	}))
	t.Cleanup(llmServer.Close)
	stack := setupRemoteStack(t, llmServer.URL)

	dirAlpha := filepath.Join(stack.homeDir, "alpha-repo")
	dirBeta := filepath.Join(stack.homeDir, "beta-repo")
	for _, d := range []string{dirAlpha, dirBeta} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	alphaSessID := seedSessionTurns(t, stack.hub, dirAlpha, "架构梳理任务", 1)
	seedSessionTurns(t, stack.hub, dirBeta, "发布脚本排查", 1)
	prefsPath := filepath.Join(t.TempDir(), "mobile-prefs.json")
	// 旧版仅保存外观偏好的用户升级后仍按项目紧凑显示。
	legacy := `{"atlas.mobile.prefs":{"theme":"light"}}`
	if err := os.WriteFile(prefsPath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 点击收起 alpha-repo，长按菜单收起再展开 beta-repo，关闭后重启应恢复对应状态。
	_, tt1, close1 := mountMobileAppWithPrefs(t, prefsPath)
	pairFromLanding(t, tt1, stack.newPairingURI(t))
	openDrawer(t, tt1)
	waitForUI(t, tt1, "抽屉列出两个目录分组", func() bool {
		return tt1.HasText("架构梳理任务-1") && tt1.HasText("发布脚本排查-1")
	})
	if err := tt1.Click("切换分组 alpha-repo"); err != nil {
		t.Fatalf("点击折叠 alpha-repo 失败：%v", err)
	}
	tt1.Advance(300 * time.Millisecond)
	waitForUI(t, tt1, "alpha-repo 折叠并展示计数", func() bool {
		return tt1.HasText("alpha-repo · 1") && !tt1.HasText("架构梳理任务-1")
	})
	longPressLabel(t, tt1, "切换分组 beta-repo")
	waitForUI(t, tt1, "长按 beta-repo 弹出收起菜单", func() bool {
		return tt1.HasText("收起分组")
	})
	if err := tt1.Click("收起分组"); err != nil {
		t.Fatalf("长按菜单收起 beta-repo 失败：%v", err)
	}
	tt1.Advance(450 * time.Millisecond)
	waitForUI(t, tt1, "beta-repo 折叠并展示计数", func() bool {
		return tt1.HasText("beta-repo · 1") && !tt1.HasText("发布脚本排查-1")
	})
	longPressLabel(t, tt1, "切换分组 beta-repo")
	waitForUI(t, tt1, "长按已收起分组弹出展开菜单", func() bool {
		return tt1.HasText("展开分组")
	})
	if err := tt1.Click("展开分组"); err != nil {
		t.Fatalf("长按菜单展开 beta-repo 失败：%v", err)
	}
	tt1.Advance(450 * time.Millisecond)
	waitForUI(t, tt1, "beta-repo 重新展开", func() bool {
		return tt1.HasText("发布脚本排查-1")
	})
	assertReactiveHealth(t, tt1)
	close1()

	// 2. 重启新实例连接同一主机，应恢复 alpha-repo 折叠与 beta-repo 展开状态。
	_, tt2, close2 := mountMobileAppWithPrefs(t, prefsPath)
	pairFromLanding(t, tt2, stack.newPairingURI(t))
	openDrawer(t, tt2)
	waitForUI(t, tt2, "重启后恢复 alpha-repo 折叠与 beta-repo 展开", func() bool {
		return tt2.HasText("alpha-repo · 1") && !tt2.HasText("架构梳理任务-1") &&
			tt2.HasText("发布脚本排查-1")
	})

	// 3. 删除 alpha-repo 的全部会话，刷新后应自动裁剪过时折叠键；随后重建会话不应沿用旧折叠态。
	svc := stack.hub.Connect(nil)
	delReq := protocol.DeleteSessionRequest{SessionID: alphaSessID}
	if err := svc.DeleteSession(t.Context(), delReq); err != nil {
		t.Fatalf("删除 alpha-repo 会话失败：%v", err)
	}
	waitForUI(t, tt2, "抽屉移除已清空的 alpha-repo 分组", func() bool {
		return !tt2.HasText("alpha-repo · 1") && !tt2.HasText("alpha-repo")
	})
	seedSessionTurns(t, stack.hub, dirAlpha, "重建目录任务", 1)
	waitForUI(t, tt2, "重建后的 alpha-repo 默认展开", func() bool {
		return tt2.HasText("重建目录任务-1")
	})
	assertReactiveHealth(t, tt2)
	close2()

	// 4. 重启后确认已裁剪的 alpha-repo 落盘不残留旧折叠态，再收起 beta-repo 并清除配对。
	_, tt3, close3 := mountMobileAppWithPrefs(t, prefsPath)
	pairFromLanding(t, tt3, stack.newPairingURI(t))
	openDrawer(t, tt3)
	waitForUI(t, tt3, "裁剪落盘后重启 alpha-repo 仍默认展开", func() bool {
		return tt3.HasText("重建目录任务-1") && tt3.HasText("发布脚本排查-1")
	})
	if err := tt3.Click("切换分组 beta-repo"); err != nil {
		t.Fatalf("折叠 beta-repo 失败：%v", err)
	}
	tt3.Advance(300 * time.Millisecond)
	waitForUI(t, tt3, "清除配对前 beta-repo 已收起", func() bool {
		return tt3.HasText("beta-repo · 1") && !tt3.HasText("发布脚本排查-1")
	})
	if err := tt3.Click("设置"); err != nil {
		t.Fatalf("进入设置页失败：%v", err)
	}
	tt3.Advance(450 * time.Millisecond)
	waitForUI(t, tt3, "设置页展示清除配对", func() bool { return tt3.HasText("清除配对…") })
	if err := tt3.Click("清除配对…"); err != nil {
		t.Fatalf("点击清除配对失败：%v", err)
	}
	tt3.Advance(300 * time.Millisecond)
	waitForUI(t, tt3, "弹出清除配对确认", func() bool { return tt3.HasText("确认清除") })
	if err := tt3.Click("确认清除"); err != nil {
		t.Fatalf("确认清除配对失败：%v", err)
	}
	tt3.Advance(350 * time.Millisecond)
	waitForUI(t, tt3, "清除配对后回到未配对引导页", func() bool {
		return tt3.HasText("扫码配对")
	})
	assertReactiveHealth(t, tt3)
	close3()

	// 5. 清除配对后重启并重新连接，beta-repo 应回到默认展开状态。
	_, tt4, _ := mountMobileAppWithPrefs(t, prefsPath)
	pairFromLanding(t, tt4, stack.newPairingURI(t))
	openDrawer(t, tt4)
	waitForUI(t, tt4, "清除配对后重启恢复默认展开", func() bool {
		return tt4.HasText("重建目录任务-1") && tt4.HasText("发布脚本排查-1")
	})
	assertReactiveHealth(t, tt4)
}

func repairFromDrawer(t *testing.T, tt *ui.Tester, pairingURI string) {
	t.Helper()
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("进入设置页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "设置页展示重新配对", func() bool { return tt.HasText("重新配对") })
	if err := tt.Click("重新配对"); err != nil {
		t.Fatalf("展开重新配对表单失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "重新配对输入框可见", func() bool {
		_, ok := tt.Find(mobilePairPlaceholder)
		return ok
	})
	if err := tt.Focus(mobilePairPlaceholder); err != nil {
		t.Fatalf("聚焦重新配对输入框失败：%v", err)
	}
	tt.Type(pairingURI)
	tt.Frame()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("提交重新配对失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "重新配对后回到主工作区", func() bool {
		_, ok := tt.Find(mobilePromptPlaceholder)
		_, hasBack := tt.Find("返回")
		return ok && !hasBack
	})
	tt.Advance(350 * time.Millisecond)
}

// TestMobileDrawerGroupCollapsedSwitchServer 验证同指纹桌面端换地址重配时保留折叠态，
// 而切换到不同指纹主机时即使目录路径完全相同也会清空旧主机的折叠态。
func TestMobileDrawerGroupCollapsedSwitchServer(t *testing.T) {
	llmServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "已收到")
	}))
	t.Cleanup(llmServer.Close)

	stack1 := setupRemoteStack(t, llmServer.URL)
	stack2 := setupRemoteStack(t, llmServer.URL)
	// 在同一主机证书目录下再启动第二个监听地址，模拟同主机局域网 IP 变化（URL 不同、指纹相同）。
	altSrv := ws.NewServer(stack1.hub.Connect, ws.ServerOptions{
		CertDir:    stack1.atlasDir,
		Auth:       stack1.auth,
		DefaultCwd: func() string { return stack1.homeDir },
	})
	altSt, err := altSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动同指纹备用监听失败：%v", err)
	}
	t.Cleanup(func() { _ = altSrv.Close(context.Background()) })
	if altSt.Fingerprint != stack1.fp || altSt.URLs[0] == stack1.wsURL {
		t.Fatalf("备用监听应同指纹不同地址：alt=(%s,%s) orig=(%s,%s)",
			altSt.URLs[0], altSt.Fingerprint, stack1.wsURL, stack1.fp)
	}

	sharedDir := filepath.Join(t.TempDir(), "shared-repo")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seedSessionTurns(t, stack1.hub, sharedDir, "主机一任务", 1)
	seedSessionTurns(t, stack2.hub, sharedDir, "主机二任务", 1)
	prefsPath := filepath.Join(t.TempDir(), "mobile-switch-prefs.json")

	// 1. 连主机一并收起 shared-repo，再切换到同指纹新地址，折叠态应保留。
	_, tt1, close1 := mountMobileAppWithPrefs(t, prefsPath)
	pairFromLanding(t, tt1, stack1.newPairingURI(t))
	openDrawer(t, tt1)
	tapDrawer(t, tt1, "会话视图", "按项目", "完成")
	waitForUI(t, tt1, "主机一列出 shared-repo", func() bool {
		return tt1.HasText("主机一任务-1")
	})
	if err := tt1.Click("切换分组 shared-repo"); err != nil {
		t.Fatalf("收起 shared-repo 失败：%v", err)
	}
	tt1.Advance(300 * time.Millisecond)
	waitForUI(t, tt1, "主机一 shared-repo 已收起", func() bool {
		return tt1.HasText("shared-repo · 1") && !tt1.HasText("主机一任务-1")
	})
	p, err := stack1.auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatalf("生成同指纹备用地址配对码失败：%v", err)
	}
	repairFromDrawer(t, tt1, ws.BuildPairingURI(altSt.URLs[0], altSt.Fingerprint, p.Code))
	openDrawer(t, tt1)
	waitForUI(t, tt1, "同指纹换地址重配后保持 shared-repo 收起", func() bool {
		return tt1.HasText("shared-repo · 1") && !tt1.HasText("主机一任务-1")
	})

	// 2. 切换到不同指纹的主机二（同样包含 shared-repo），折叠态应清空并默认展开。
	repairFromDrawer(t, tt1, stack2.newPairingURI(t))
	openDrawer(t, tt1)
	waitForUI(t, tt1, "切换不同指纹主机后 shared-repo 恢复默认展开", func() bool {
		return tt1.HasText("主机二任务-1")
	})
	assertReactiveHealth(t, tt1)
	close1()

	// 3. 重启后再连主机二，确认跨主机清空已落盘，shared-repo 保持展开。
	_, tt2, _ := mountMobileAppWithPrefs(t, prefsPath)
	pairFromLanding(t, tt2, stack2.newPairingURI(t))
	openDrawer(t, tt2)
	waitForUI(t, tt2, "跨主机切换后重启保持展开", func() bool {
		return tt2.HasText("主机二任务-1")
	})
	assertReactiveHealth(t, tt2)
}

func TestMobileSideChatJourney(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		switch {
		case strings.Contains(body, "空白快捷旁白"):
			writeSSEText(w, "手机空白旁白答复")
		case strings.Contains(body, "【只读旁白说明】"):
			writeSSEText(w, "手机菜单旁白答复")
		default:
			writeSSEText(w, "手机主对话答复")
		}
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	// 1. 空白草稿会话即可直接 /btw 发起首条旁白。
	waitForUI(t, tt, "新建会话主页就绪", func() bool {
		_, ok := tt.Find(mobilePromptPlaceholder)
		return ok
	})
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦主输入框失败：%v", err)
	}
	tt.Type("/btw 空白快捷旁白")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送空白 /btw 失败：%v", err)
	}
	waitForUI(t, tt, "空白会话 /btw 打开 Sheet 并收到答复", func() bool {
		return tt.HasText("只读并行 · 不写入主历史") && tt.HasText("手机空白旁白答复")
	})
	tt.Advance(400 * time.Millisecond)
	clearRect, okClear := tt.Find("清空旁白")
	closeRect, okClose := tt.Find("收起")
	if !okClear || !okClose || clearRect.H != closeRect.H || clearRect.H != 36 {
		t.Fatalf("旁白 Sheet 顶栏清空与收起按钮高度应统一为 36 DIP，实际：清空=%.1f 收起=%.1f",
			clearRect.H, closeRect.H)
	}

	// 2. 收起 Sheet 后显示折叠条且顶栏菜单出现（草稿菜单不含重命名），再清空并发送主消息。
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("点击收起失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "收起后显示旁白折叠条与顶栏菜单", func() bool {
		_, menuOK := tt.Find("会话操作")
		return menuOK && tt.HasText("旁白 · 1 轮") && !tt.HasText("只读并行 · 不写入主历史")
	})
	if err := tt.Click("清空旁白"); err != nil {
		t.Fatalf("点击清空旁白失败：%v", err)
	}
	waitForUI(t, tt, "清空后折叠条消失", func() bool {
		return !tt.HasText("旁白 · 1 轮")
	})
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦主输入框失败：%v", err)
	}
	tt.Type("手机主问题")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("点击发送失败：%v", err)
	}
	waitForUI(t, tt, "收到主对话答复", func() bool { return tt.HasText("手机主对话答复") })

	// 3. 通过顶栏会话操作菜单打开旁白 Sheet、提问，并验证另一端清空时 Sheet 自动同步收起。
	if err := tt.Click("会话操作"); err != nil {
		t.Fatalf("点击会话操作失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "会话操作菜单显示旁白入口", func() bool { return tt.HasText("旁白") })
	if err := tt.Click("旁白"); err != nil {
		t.Fatalf("点击菜单旁白入口失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "旁白底部 Sheet 展开", func() bool {
		return tt.HasText("只读并行 · 不写入主历史")
	})
	if err := tt.Focus("在旁白中提问…"); err != nil {
		t.Fatalf("聚焦旁白输入框失败：%v", err)
	}
	tt.Type("手机菜单旁白问题")
	tt.Frame()
	if err := tt.Click("发送旁白"); err != nil {
		t.Fatalf("点击发送旁白失败：%v", err)
	}
	waitForUI(t, tt, "旁白 Sheet 显示答复", func() bool { return tt.HasText("手机菜单旁白答复") })

	// 模拟桌面端清空同一会话的旁白，验证移动端打开的 Sheet 自动同步关闭。
	deskSvc := stack.hub.Connect(nil)
	listResp, err := deskSvc.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil || len(listResp.Sessions) == 0 {
		t.Fatalf("查询远端会话失败：err=%v len=%d", err, len(listResp.Sessions))
	}
	sid := listResp.Sessions[0].SessionID
	if _, err := deskSvc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: sid,
	}); err != nil {
		t.Fatal(err)
	}
	if err := deskSvc.ClearSideChat(t.Context(), protocol.ClearSideChatRequest{
		SessionID: sid,
	}); err != nil {
		t.Fatal(err)
	}
	waitForUI(t, tt, "跨端清空后移动端 Sheet 自动收起", func() bool {
		return !tt.HasText("只读并行 · 不写入主历史") && !tt.HasText("旁白 · 1 轮")
	})
	assertReactiveHealth(t, tt)
}

// gatedOpenService 在真实 protocol.Service 外包一层显式同步点，用于确定性复现
// 已订阅会话重开 OpenSession 期间到达旁白 pending 通知的竞态窗口。
type gatedOpenService struct {
	protocol.Service
	mu         sync.Mutex
	gateTarget string
	entered    chan struct{}
	release    chan struct{}
}

func (g *gatedOpenService) armOpen(sessionID string) (entered <-chan struct{}, release func()) {
	g.mu.Lock()
	g.gateTarget = sessionID
	ent := make(chan struct{}, 1)
	rel := make(chan struct{})
	g.entered = ent
	g.release = rel
	g.mu.Unlock()
	var once sync.Once
	return ent, func() { once.Do(func() { close(rel) }) }
}

func (g *gatedOpenService) OpenSession(
	ctx context.Context, req protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	g.mu.Lock()
	var ent chan struct{}
	var rel chan struct{}
	if g.gateTarget != "" && req.SessionID == g.gateTarget {
		g.gateTarget = ""
		ent, rel = g.entered, g.release
	}
	g.mu.Unlock()
	if ent != nil {
		ent <- struct{}{}
		select {
		case <-rel:
		case <-ctx.Done():
			return protocol.OpenSessionResponse{}, ctx.Err()
		}
	}
	return g.Service.OpenSession(ctx, req)
}

func TestMobileSideChatReopenDedupAndStaleGen(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		switch {
		case strings.Contains(body, "第一代旁白问题"):
			writeSSEText(w, "第一代旁白答复")
		case strings.Contains(body, "清空前旧问题"):
			writeSSEText(w, "清空前旧答复")
		case strings.Contains(body, "会话二首问"):
			writeSSEText(w, "会话二答复")
		default:
			writeSSEText(w, "会话一答复")
		}
	}))
	t.Cleanup(llmSrv.Close)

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
				"models": {"m1": {"name": "Model One", "context_window": 64000}}
			}
		}
	}`, llmSrv.URL)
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
	var gatedMu sync.Mutex
	var mobileGate *gatedOpenService
	srv := ws.NewServer(func(sub protocol.Subscriber) protocol.Service {
		g := &gatedOpenService{Service: h.Connect(sub)}
		gatedMu.Lock()
		mobileGate = g
		gatedMu.Unlock()
		return g
	}, ws.ServerOptions{
		CertDir:    atlasDir,
		Auth:       auth,
		DefaultCwd: func() string { return homeDir },
	})
	st, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = srv.Close(context.Background())
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	p, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, ws.BuildPairingURI(st.URLs[0], st.Fingerprint, p.Code))

	// 1. 建立会话一并切到新建会话二，使会话一保持在移动端缓存与服务端订阅中。
	sendMobilePrompt(t, tt, "会话一首问")
	waitForUI(t, tt, "会话一收到答复", func() bool { return tt.HasText("会话一答复") })

	openDrawer(t, tt)
	if err := tt.Click("新建会话"); err != nil {
		t.Fatalf("新建会话二失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "会话二就绪", func() bool {
		_, ok := tt.Find(mobilePromptPlaceholder)
		return ok && tt.HasText("今天想做点什么？")
	})
	sendMobilePrompt(t, tt, "会话二首问")
	waitForUI(t, tt, "会话二收到答复", func() bool { return tt.HasText("会话二答复") })

	sideDone := make(chan protocol.RunStateUpdate, 8)
	deskSvc := h.Connect(mobileSubFunc(func(n protocol.Notification) {
		if su, ok := n.Update.(protocol.SideChatUpdate); ok {
			if rs, ok := su.Update.(protocol.RunStateUpdate); ok && !rs.Running {
				sideDone <- rs
			}
		}
	}))
	listResp, err := deskSvc.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil {
		t.Fatal(err)
	}
	var sid1 string
	for _, info := range listResp.Sessions {
		if strings.Contains(info.Title, "会话一首问") {
			sid1 = info.SessionID
			break
		}
	}
	if sid1 == "" {
		t.Fatalf("未找到会话一：%#v", listResp.Sessions)
	}
	if _, err := deskSvc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: sid1,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. 卡住移动端切回会话一时的 OpenSession；在 loading 窗口内由桌面端跑完第一代旁白，
	// 使同代通知同时进入 ch.pending 与 OpenSession 快照，验证重放不重复。
	gatedMu.Lock()
	gate := mobileGate
	gatedMu.Unlock()
	entered, release := gate.armOpen(sid1)
	t.Cleanup(release)

	openDrawer(t, tt)
	if err := tt.Click("会话一首问"); err != nil {
		t.Fatalf("切回会话一失败：%v", err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("等待移动端 OpenSession 进入同步点超时")
	}
	if _, err := deskSvc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: sid1,
		Prompt:    []protocol.ContentBlock{protocol.Text("第一代旁白问题")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case rs := <-sideDone:
		if rs.Error != "" {
			t.Fatalf("桌面端第一代旁白失败：%+v", rs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("等待桌面端第一代旁白结束超时")
	}
	// 稍微驱动帧循环让已到达的 WS 通知进入 ch.pending，再放行 OpenSession。
	tt.Frame()
	release()
	tt.Advance(450 * time.Millisecond)

	waitForUI(t, tt, "重开后旁白折叠条只计 1 轮", func() bool {
		return tt.HasText("旁白 · 1 轮")
	})
	if err := tt.Click("旁白 · 1 轮"); err != nil {
		t.Fatalf("展开旁白失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "旁白 Sheet 展示第一代答复", func() bool {
		return tt.HasText("第一代旁白答复")
	})
	if tt.HasText("第一代旁白问题\n第一代旁白问题") || tt.HasText("旁白 · 2 轮") {
		t.Fatalf("第一代旁白重开回放出现重复内容，可见文本：%q", tt.Texts())
	}
	if countText(tt.Texts(), "第一代旁白问题") != 1 {
		t.Fatalf("第一代旁白用户消息应仅出现 1 次，实际可见文本：%q", tt.Texts())
	}
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("收起旁白失败：%v", err)
	}
	waitForUI(t, tt, "旁白 Sheet 收起", func() bool {
		return !tt.HasText("只读并行 · 不写入主历史")
	})

	// 3. 再次切回会话一并在 loading 窗口内执行「旧代发送 + ClearSideChat」，
	// 验证空快照回放滞后旧代通知不会把已清空内容回灌回来。
	openDrawer(t, tt)
	if err := tt.Click("会话二首问"); err != nil {
		t.Fatalf("切回会话二失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "回到会话二", func() bool { return tt.HasText("会话二答复") })

	entered2, release2 := gate.armOpen(sid1)
	t.Cleanup(release2)
	openDrawer(t, tt)
	if err := tt.Click("会话一首问"); err != nil {
		t.Fatalf("二次切回会话一失败：%v", err)
	}
	select {
	case <-entered2:
	case <-time.After(5 * time.Second):
		t.Fatal("等待二次 OpenSession 进入同步点超时")
	}
	if _, err := deskSvc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: sid1,
		Prompt:    []protocol.ContentBlock{protocol.Text("清空前旧问题")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sideDone:
	case <-time.After(5 * time.Second):
		t.Fatal("等待清空前旁白结束超时")
	}
	if err := deskSvc.ClearSideChat(t.Context(), protocol.ClearSideChatRequest{
		SessionID: sid1,
	}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	release2()

	waitForUI(t, tt, "清空后重开会话一不应回灌旧旁白", func() bool {
		return tt.HasText("会话一答复") && !tt.HasText("旁白 · 1 轮") &&
			!tt.HasText("旁白 · 2 轮") && !tt.HasText("清空前旧问题")
	})
	assertReactiveHealth(t, tt)
}

type mobileSubFunc func(protocol.Notification)

func (f mobileSubFunc) Receive(n protocol.Notification) { f(n) }

func countText(list []string, target string) int {
	n := 0
	for _, s := range list {
		if s == target {
			n++
		}
	}
	return n
}

// 连接失败首页不自动循环重试与后台退避重连静默防闪烁黑盒 E2E 测试（对应 #140）：
// 1. 已配对冷启动目标不可达进入连接失败页后，不再后台自动退避重试，页面稳定不闪烁；
// 2. 在失败页手动点击「重新连接」期间保留错误横幅与稳定按钮（不闪「断开」），失败后亦不自动循环重试；
// 3. 进入工作区后断连，前台退避严格按 1s → 2s → 4s 最多 3 次，且后台退避在途期间顶部横幅不闪「连接中…」。
func TestMobileConnectFailureLandingNoAutoRetryFlickerE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	proxy := newFaultyTCPProxy(t, stack.addr)
	proxyURL := "wss://" + proxy.addr() + ws.Path

	p, err := stack.auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	pairResp, err := ws.Pair(t.Context(), proxyURL, stack.fp, p.Code, "iPhone Test")
	if err != nil {
		t.Fatalf("配对换取令牌失败：%v", err)
	}

	// 1. 先停掉桌面端 ws.Server，再模拟已配对冷启动，进入连接失败首页。
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	if err := stack.wsServer.Stop(stopCtx); err != nil {
		cancelStop()
		t.Fatalf("停止 wsServer 失败：%v", err)
	}
	cancelStop()

	app := mobile.NewBooting()
	tt := ui.NewTester(app.View(), 390, 844)
	tt.SetInsets(59, 0, 34, 0)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	tt.Frame()

	app.SimulateBootCredentials(proxyURL, stack.fp, pairResp.Token)
	waitForUI(t, tt, "冷启动失败后停在连接失败首页", func() bool {
		return tt.HasText("已断开") && tt.HasText("重新连接") && tt.HasText("与桌面端的连接已中断")
	})

	afterBootConns := proxy.connCount.Load()
	for _, step := range []time.Duration{
		1100 * time.Millisecond,
		1100 * time.Millisecond,
		2100 * time.Millisecond,
		4100 * time.Millisecond,
	} {
		tt.Advance(step)
		tt.Frame()
		if got := proxy.connCount.Load(); got != afterBootConns {
			t.Fatalf("连接失败首页不应自动退避重试，期望连接数=%d 实际=%d", afterBootConns, got)
		}
		if tt.HasExactText("断开") || tt.HasText("连接中…") || !tt.HasText("与桌面端的连接已中断") {
			t.Fatalf("连接失败首页应保持稳定错误态不闪烁，当前文本：%q", tt.Texts())
		}
	}

	// 2. 手动点击「重新连接」在途期间：错误横幅保持可见（卡片不塌缩）、按钮显示「连接中…」且不闪现「断开」。
	entered, release := proxy.armDialHold()
	t.Cleanup(release)
	if err := tt.Click("重新连接"); err != nil {
		t.Fatalf("点击重新连接失败：%v", err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("等待手动重连进入代理门闩超时")
	}
	tt.Frame()
	if !tt.HasText("与桌面端的连接已中断") {
		t.Fatalf("手动重连在途期间不应隐藏错误横幅导致卡片塌缩跳动，当前文本：%q", tt.Texts())
	}
	if tt.HasExactText("断开") {
		t.Fatalf("未连上前的手动重连在途期间不应把主按钮替换成「断开」，当前文本：%q", tt.Texts())
	}
	release()
	waitForUI(t, tt, "手动重连失败后恢复重新连接按钮", func() bool {
		return tt.HasText("已断开") && tt.HasText("重新连接")
	})
	afterManualConns := proxy.connCount.Load()
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	if got := proxy.connCount.Load(); got != afterManualConns {
		t.Fatalf("连接失败首页手动重连失败后不应触发自动循环重试，期望=%d 实际=%d",
			afterManualConns, got)
	}

	// 3. 重启桌面端后，回前台自动静默重连进入工作区。
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 wsServer 失败：%v", err)
	}
	app.SimulateForeground()
	waitForUI(t, tt, "桌面端恢复后回前台自动进入工作区", func() bool {
		return tt.HasText("今天想做点什么？")
	})

	// 4. 工作区断连后：首次静默重连失败弹出顶部横幅；后续退避严格为 1s → 2s → 4s 共 3 次且全程静默不闪烁。
	stopCtx2, cancelStop2 := context.WithTimeout(context.Background(), 2*time.Second)
	if err := stack.wsServer.Stop(stopCtx2); err != nil {
		cancelStop2()
		t.Fatalf("二次停止 wsServer 失败：%v", err)
	}
	cancelStop2()
	proxy.dropAll()
	waitForUI(t, tt, "工作区断连后展示重连横幅", func() bool {
		return tt.HasText("重新连接") && tt.HasText("与桌面端的连接已中断") && !app.Dialing()
	})
	baseConns := proxy.connCount.Load()

	// 第 1 次退避（1s）：在途期间顶部横幅不应闪为「正在连接桌面端… / 连接中…」。
	enter1, release1 := proxy.armDialHold()
	t.Cleanup(release1)
	tt.Advance(1050 * time.Millisecond)
	select {
	case <-enter1:
	case <-time.After(5 * time.Second):
		t.Fatal("等待第 1 次 1s 退避重连超时")
	}
	tt.Frame()
	if tt.HasText("正在连接桌面端…") || tt.HasText("连接中…") || !tt.HasText("重新连接") {
		t.Fatalf("工作区后台退避重连在途期间不应闪烁横幅文案或按钮，当前文本：%q", tt.Texts())
	}
	release1()
	waitForUI(t, tt, "等待第 1 次退避拨号结束", func() bool {
		return proxy.connCount.Load() == baseConns+1 && !app.Dialing()
	})

	// 推进 1.1s 仍未到达第 2 次 2s 退避，确认不会连打两次 1s（修复 off-by-one）。
	tt.Advance(1100 * time.Millisecond)
	tt.Frame()
	if got := proxy.connCount.Load(); got != baseConns+1 {
		t.Fatalf("第 2 次退避应等待 2s 而非 1s，期望连接数=%d 实际=%d", baseConns+1, got)
	}

	// 再推进 1.0s 触发第 2 次退避（2s）。
	enter2, release2 := proxy.armDialHold()
	t.Cleanup(release2)
	tt.Advance(1000 * time.Millisecond)
	select {
	case <-enter2:
	case <-time.After(5 * time.Second):
		t.Fatal("等待第 2 次 2s 退避重连超时")
	}
	release2()
	waitForUI(t, tt, "等待第 2 次退避拨号结束", func() bool {
		return proxy.connCount.Load() == baseConns+2 && !app.Dialing()
	})

	// 再推进 4.1s 触发第 3 次退避（4s）。
	enter3, release3 := proxy.armDialHold()
	t.Cleanup(release3)
	tt.Advance(4100 * time.Millisecond)
	select {
	case <-enter3:
	case <-time.After(5 * time.Second):
		t.Fatal("等待第 3 次 4s 退避重连超时")
	}
	release3()
	waitForUI(t, tt, "等待第 3 次退避拨号结束", func() bool {
		return proxy.connCount.Load() == baseConns+3 && !app.Dialing()
	})

	// 第 3 次退避失败后不再继续重试。
	tt.Advance(8 * time.Second)
	tt.Frame()
	if got := proxy.connCount.Load(); got != baseConns+3 {
		t.Fatalf("退避重连达到上限 3 次后应停止，期望连接数=%d 实际=%d", baseConns+3, got)
	}
	assertReactiveHealth(t, tt)
}

// 移动端黑盒回归测试：点开已发送的消息图片查看大图时，应按需以发给 Agent 的完整清晰度解码，
// 不应直接复用 640px 缩略图。
func TestMobileMessageImageLightboxClarityE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "移动端收到高清截图")
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	settings := fmt.Sprintf(`{
		"default_model": "p/m1",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m1": {
						"name": "Model One",
						"context_window": 64000,
						"modalities": {"input": ["text", "image"]}
					}
				}
			}
		}
	}`, llmSrv.URL)
	if err := os.WriteFile(filepath.Join(stack.atlasDir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	// 构造 1200×600 PNG（≤ 2048 且 ≤ 1 MiB，发给 Agent 时原样保留 1200×600），
	// 画 1px 黑白交替竖纹：若被压成 640px 缩略图，Catmull-Rom 低通滤波会将其混成中灰；
	// 以完整清晰度 1:1 渲染时则保留清晰黑白对比。
	srcImg := image.NewRGBA(image.Rect(0, 0, 1200, 600))
	for y := range 600 {
		for x := range 1200 {
			v := uint8(255)
			if x%2 == 0 {
				v = 0
			}
			srcImg.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, srcImg); err != nil {
		t.Fatal(err)
	}
	prepared, err := imaging.PrepareBytes(pngBuf.Bytes())
	if err != nil {
		t.Fatalf("整理测试图片失败：%v", err)
	}

	doneCh := make(chan struct{}, 2)
	desktop := stack.hub.Connect(subFunc(func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.RunStateUpdate); ok && !u.Running {
			doneCh <- struct{}{}
		}
	}))
	created, err := desktop.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: stack.homeDir})
	if err != nil {
		t.Fatalf("新建会话失败：%v", err)
	}
	if _, err := desktop.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt: []protocol.ContentBlock{
			protocol.Text("移动端高清图消息"),
			protocol.Image(prepared.Data, prepared.MIMEType),
		},
	}); err != nil {
		t.Fatalf("发送带图消息失败：%v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待回复超时")
	}

	// 使用 1224×900 视口挂载（扣除两侧留白 24 后 maxW=1200），使 1200×600 原图以 1:1 清晰度展示。
	app := mobile.New()
	tt := ui.NewTester(app.View(), 1224, 900)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	tt.Frame()

	pairFromLanding(t, tt, stack.newPairingURI(t))
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉出现带图会话", func() bool { return tt.HasText("移动端高清图消息") })
	if err := tt.Click("移动端高清图消息"); err != nil {
		t.Fatalf("点击会话失败：%v", err)
	}
	waitForUI(t, tt, "消息图片加载完成", func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "查看大图")
		return ok && tt.HasText("移动端收到高清截图")
	})

	if err := tt.Click("查看大图"); err != nil {
		t.Fatalf("点击查看大图失败：%v", err)
	}

	// 等淡入动画与后台高清位图解码完成，验证中心区域渲染出清晰黑白条纹（缩略图会被低通滤波混成灰）。
	waitForUI(t, tt, "移动端大图预览渲染出清晰原图条纹", func() bool {
		tt.Advance(50 * time.Millisecond)
		if _, ok := tt.AccessByRole(ui.RoleImage, "大图预览"); !ok {
			return false
		}
		img := tt.Image()
		minR, maxR := uint8(255), uint8(0)
		for y := 440; y < 460; y++ {
			for x := 592; x < 632; x++ {
				r := img.RGBAAt(x, y).R
				minR = min(minR, r)
				maxR = max(maxR, r)
			}
		}
		return maxR-minR > 200
	})

	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	assertReactiveHealth(t, tt)
}

// 移动端黑盒回归测试：点击输入框「添加图片」后、系统相册尚未选中图片前，附件栏应保持空白态，
// 不应提前渲染加载占位块，且重复点击不重入；取消选择后仍为空白，选中图片后才加载出缩略图。
func TestMobilePickImagesBlankBeforeSelectE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "移动端收到")
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	settings := fmt.Sprintf(`{
		"default_model": "p/m1",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m1": {
						"name": "Model One",
						"context_window": 64000,
						"modalities": {"input": ["text", "image"]}
					}
				}
			}
		}
	}`, llmSrv.URL)
	if err := os.WriteFile(filepath.Join(stack.atlasDir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	imgPath := filepath.Join(stack.homeDir, "mobile-sample.png")
	srcImg := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			srcImg.SetRGBA(x, y, color.RGBA{R: 80, G: 160, B: 90, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, srcImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	app := mobile.New()
	tt := ui.NewTester(app.View(), 390, 844)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	tt.Frame()

	pairFromLanding(t, tt, stack.newPairingURI(t))
	waitForUI(t, tt, "空白新建页与添加图片按钮就绪", func() bool {
		_, okAdd := tt.AccessByRole(ui.RoleButton, "添加图片")
		return okAdd && tt.HasText("Model One")
	})
	waitForUI(t, tt, "移动端界面初始动画静止", func() bool {
		tt.Advance(50 * time.Millisecond)
		return !tt.Animating() && !tt.FrameRequested()
	})
	baseHeading, okHeading := tt.Find("今天想做点什么？")
	if !okHeading {
		t.Fatal("无法获取移动端欢迎标题布局基线")
	}

	type pickResult struct {
		paths []string
		err   error
	}
	opened := make(chan struct{}, 2)
	release := make(chan pickResult, 2)
	var calls atomic.Int32
	app.SetPickChatImages(func(context.Context) ([]string, error) {
		calls.Add(1)
		opened <- struct{}{}
		res := <-release
		return res.paths, res.err
	})

	// 第一次点击「添加图片」：系统相册未返回前，附件栏应保持空白，不得撑开加载占位块。
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("点击添加图片失败：%v", err)
	}
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("等待打开系统相册超时")
	}
	tt.Frame()
	pickingHeading, _ := tt.Find("今天想做点什么？")
	if math.Abs(float64(pickingHeading.Y-baseHeading.Y)) > 1 {
		t.Fatalf("尚未选中图片，输入框却因加载占位块发生布局跳动：heading Y %.1f->%.1f",
			baseHeading.Y, pickingHeading.Y)
	}
	if tt.FrameRequested() {
		t.Fatal("系统相册尚未选中图片，界面却渲染了持续重绘的加载占位动画")
	}

	// 相册打开期间连点「添加图片」不应重入。
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("再次点击添加图片失败：%v", err)
	}
	tt.Frame()
	if got := calls.Load(); got != 1 {
		t.Fatalf("选图期间重复点击触发了 %d 次相册，期望 1 次", got)
	}

	// 取消选择后仍保持空白态，且回调回到主线程后可再次打开系统相册。
	release <- pickResult{}
	waitForUI(t, tt, "取消选择后可再次打开系统相册", func() bool {
		// 后台取消回调经 a.post 异步入队会短暂置 pending，不能与并发 FrameRequested 竞态；
		// 此处直接断言无进度加载动画（RoleProgress）与过渡动画，并在第二次相册就绪后再校验 FrameRequested。
		if _, ok := tt.AccessByRole(ui.RoleProgress, ""); ok || tt.Animating() {
			t.Fatal("取消相册选择后不应残留加载占位动画")
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, "移除图片"); ok {
			t.Fatal("取消相册选择后不应出现图片缩略图")
		}
		if calls.Load() < 2 {
			if err := tt.Click("添加图片"); err != nil {
				t.Fatalf("第二次点击添加图片失败：%v", err)
			}
		}
		select {
		case <-opened:
			return true
		default:
			return false
		}
	})
	tt.Frame()
	pickingHeading2, _ := tt.Find("今天想做点什么？")
	if math.Abs(float64(pickingHeading2.Y-baseHeading.Y)) > 1 || tt.FrameRequested() {
		t.Fatalf("第二次选图尚未确认前出现了加载占位块：heading Y %.1f->%.1f frameReq=%v",
			baseHeading.Y, pickingHeading2.Y, tt.FrameRequested())
	}

	release <- pickResult{paths: []string{imgPath}}
	waitForUI(t, tt, "选中图片后展示缩略图", func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "移除图片")
		return ok && !tt.FrameRequested()
	})
	attachedHeading, _ := tt.Find("今天想做点什么？")
	if baseHeading.Y-attachedHeading.Y < 20 {
		t.Fatalf("选中图片后附件栏未展开：heading Y %.1f->%.1f", baseHeading.Y, attachedHeading.Y)
	}
	assertReactiveHealth(t, tt)
}

// 移动端黑盒回归测试：断连后进入 connError 并触发静默重连期间打开系统相册选图，
// 连接代次递增不应导致 pickingImgs 永久卡死或丢弃选中的图片。
func TestMobilePickImagesDuringSilentReconnectE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "移动端收到")
	}))
	t.Cleanup(llmSrv.Close)

	stack := setupRemoteStack(t, llmSrv.URL)
	settings := fmt.Sprintf(`{
		"default_model": "p/m1",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m1": {
						"name": "Model One",
						"context_window": 64000,
						"modalities": {"input": ["text", "image"]}
					}
				}
			}
		}
	}`, llmSrv.URL)
	if err := os.WriteFile(filepath.Join(stack.atlasDir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	imgPath := filepath.Join(stack.homeDir, "reconnect-sample.png")
	srcImg := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			srcImg.SetRGBA(x, y, color.RGBA{R: 180, G: 90, B: 60, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, srcImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	app := mobile.New()
	tt := ui.NewTester(app.View(), 390, 844)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	tt.Frame()

	pairFromLanding(t, tt, stack.newPairingURI(t))
	waitForUI(t, tt, "空白新建页与添加图片按钮就绪", func() bool {
		_, okAdd := tt.AccessByRole(ui.RoleButton, "添加图片")
		return okAdd && tt.HasText("Model One")
	})

	// 关闭远端监听使客户端进入 connError，并暂停自动退避避免在点击前完成重连。
	if err := stack.wsServer.Close(context.Background()); err != nil {
		t.Fatalf("关闭 ws.Server 失败：%v", err)
	}
	waitForUI(t, tt, "客户端感知断连并展示断连横幅", func() bool {
		return tt.HasText("重新连接")
	})
	app.SimulateBackground()
	waitForUI(t, tt, "等待在途拨号结束", func() bool {
		return !app.Dialing()
	})

	type pickResult struct {
		paths []string
		err   error
	}
	opened := make(chan struct{}, 2)
	release := make(chan pickResult, 2)
	var calls atomic.Int32
	app.SetPickChatImages(func(context.Context) ([]string, error) {
		calls.Add(1)
		opened <- struct{}{}
		res := <-release
		return res.paths, res.err
	})

	// 在 connError 状态下点击「添加图片」进入系统相册。
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("点击添加图片失败：%v", err)
	}
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("等待打开系统相册超时")
	}

	// 相册打开期间触发前台静默重连（connState == connError 且 hadClient == false，会递增 connGen 且不调用 resetInFlight）。
	app.SimulateForeground()
	waitForUI(t, tt, "静默重连拨号完成", func() bool {
		return !app.Dialing()
	})

	// 第一次取消相册后，应能正常再次打开相册（pickingImgs 不得卡死）并成功选中图片。
	release <- pickResult{}
	waitForUI(t, tt, "静默重连后取消选图仍可再次打开相册", func() bool {
		if calls.Load() < 2 {
			if err := tt.Click("添加图片"); err != nil {
				t.Fatalf("静默重连后再次点击添加图片失败：%v", err)
			}
		}
		select {
		case <-opened:
			return true
		default:
			return false
		}
	})

	release <- pickResult{paths: []string{imgPath}}
	waitForUI(t, tt, "再次选中图片后正常显示缩略图", func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "移除图片")
		return ok && !tt.FrameRequested()
	})
	assertReactiveHealth(t, tt)
}

type mobileCloseSpyService struct {
	protocol.Service
	mu         sync.Mutex
	closed     map[string]int
	ops        map[string][]string
	blockID    string
	closeStart chan struct{}
	closeAllow chan struct{}
}

func (s *mobileCloseSpyService) OpenSession(
	ctx context.Context, req protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	resp, err := s.Service.OpenSession(ctx, req)
	s.mu.Lock()
	if s.ops == nil {
		s.ops = make(map[string][]string)
	}
	s.ops[req.SessionID] = append(s.ops[req.SessionID], "open")
	s.mu.Unlock()
	return resp, err
}

func (s *mobileCloseSpyService) CloseSession(
	ctx context.Context, req protocol.CloseSessionRequest,
) error {
	s.mu.Lock()
	block := s.blockID != "" && s.blockID == req.SessionID
	started, allow := s.closeStart, s.closeAllow
	if block {
		s.blockID = ""
	}
	s.mu.Unlock()
	if block {
		close(started)
		select {
		case <-allow:
		case <-ctx.Done():
		}
	}
	err := s.Service.CloseSession(ctx, req)
	s.mu.Lock()
	if s.closed == nil {
		s.closed = make(map[string]int)
	}
	if s.ops == nil {
		s.ops = make(map[string][]string)
	}
	s.closed[req.SessionID]++
	s.ops[req.SessionID] = append(s.ops[req.SessionID], "close")
	s.mu.Unlock()
	return err
}

func (s *mobileCloseSpyService) closedCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed[id]
}

func (s *mobileCloseSpyService) opsOf(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ops[id])
}

func TestMobileIdleEvictionProtectionAndBackgroundSlimE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	root := t.TempDir()
	wsDir := filepath.Join(root, "mobile-evict-ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	ag := newFakeMobileACPAgent(nil, "ext-ephemeral-reply")
	ag.disableLoad = true

	var spyMu sync.Mutex
	var spies []*mobileCloseSpyService
	closedTotal := func(id string) int {
		spyMu.Lock()
		defer spyMu.Unlock()
		n := 0
		for _, sp := range spies {
			n += sp.closedCount(id)
		}
		return n
	}

	wrap := func(svc protocol.Service) protocol.Service {
		sp := &mobileCloseSpyService{Service: svc}
		spyMu.Lock()
		spies = append(spies, sp)
		spyMu.Unlock()
		return sp
	}
	stack := setupRemoteStackWithACP(t, llmSrv.URL, ag, wsDir, wrap)

	// 预置 8 个已落库的内置会话（前台上限 5 + 当前 1 + 额外 2，排除受保护的会话 1 后后台有 6 个可回收会话）。
	var builtinIDs []string
	var builtinTitles []string
	for i := 1; i <= 8; i++ {
		prefix := fmt.Sprintf("移动回收会话-%d", i)
		id := seedSessionTurns(t, stack.hub, wsDir, prefix, 1)
		builtinIDs = append(builtinIDs, id)
		builtinTitles = append(builtinTitles, prefix+"-1")
	}

	app, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	waitForUI(t, tt, "空白主页就绪且支持选择 Agent", func() bool {
		_, hasAgent := tt.Find("选择 Agent")
		return tt.HasText("今天想做点什么？") && hasAgent
	})

	openBuiltin := func(title string) {
		openDrawer(t, tt)
		waitForUI(t, tt, "抽屉列出目标会话 "+title, func() bool {
			if tt.HasText(title) {
				return true
			}
			if _, ok := tt.Find("显示更多（1）"); ok {
				_ = tt.Click("显示更多（1）")
			}
			return tt.HasText(title)
		})
		if err := tt.Click(title); err != nil {
			t.Fatalf("点击会话 %q 失败：%v", title, err)
		}
		tt.Advance(450 * time.Millisecond)
		waitForUI(t, tt, "会话 "+title+" 加载完成", func() bool {
			return tt.HasText(title) && !tt.HasText("正在加载会话…")
		})
	}

	// 1. 打开会话 1 并输入未发草稿（不发送）。
	openBuiltin(builtinTitles[0])
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦会话 1 输入框失败：%v", err)
	}
	tt.Type("保留移动端草稿内容")
	tt.Frame()

	// 2. 新建一个不支持 CanReload 的外部 Agent 会话并完成一轮对话。
	openDrawer(t, tt)
	if err := tt.Click("新建会话"); err != nil {
		t.Fatalf("点击新建会话失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	if err := tt.Click("选择 Agent"); err != nil {
		t.Fatalf("打开 Agent 选择器失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "列出 ExtCoder", func() bool { return tt.HasText("ExtCoder") })
	if err := tt.Click("ExtCoder"); err != nil {
		t.Fatalf("选择 ExtCoder 失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	sendMobilePrompt(t, tt, "外部不可重载对话")
	waitForUI(t, tt, "外部会话回复完成", func() bool {
		return tt.HasText("ext-ephemeral-reply")
	})

	// 查找该外部会话的完整 ID。
	var extID string
	waitForUI(t, tt, "外部会话进入列表索引", func() bool {
		svc := stack.hub.Connect(nil)
		resp, err := svc.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
		if err != nil {
			return false
		}
		for _, s := range resp.Sessions {
			if strings.HasPrefix(s.SessionID, "acp:ext:") {
				extID = s.SessionID
				return true
			}
		}
		return false
	})

	// 3. 连续打开会话 2..7（6 个无草稿内置会话，加上已打开的会话 1 和外部会话，超出前台上限 5）。
	for _, title := range builtinTitles[1:] {
		openBuiltin(title)
	}

	// 会话 2 是最早的普通无草稿后台会话，应被正常回收退订；会话 1（有草稿）与外部不可重载会话不得被退订。
	waitForUI(t, tt, "最早的无草稿会话 2 已向服务端发 CloseSession", func() bool {
		return closedTotal(builtinIDs[1]) >= 1
	})
	if closedTotal(builtinIDs[0]) != 0 {
		t.Fatal("留有未发草稿的会话 1 不应被移动端 LRU 回收")
	}
	if closedTotal(extID) != 0 {
		t.Fatal("不支持 CanReload 的外部 Agent 会话不应被移动端 LRU 回收")
	}

	// 切回会话 1，确认未发草稿完好；切回外部会话，确认历史仍完好保留。
	openBuiltin(builtinTitles[0])
	waitForUI(t, tt, "会话 1 未发草稿完好保留", func() bool {
		return tt.HasText("保留移动端草稿内容")
	})
	openBuiltin("外部不可重载对话")
	waitForUI(t, tt, "不可重载外部会话切回后仍保留原回复", func() bool {
		return tt.HasText("ext-ephemeral-reply")
	})

	// 4. 退到后台：切回会话 1 与外部会话后会话 3 已被前台上限淘汰，当前停留在会话 8，后台无草稿会话为 4..7；
	// 故意阻塞最早待回收会话（会话 4）的 CloseSession，并在其未完成时立刻回前台重开会话 4，
	// 验证 queueSessionOp 保证服务端先完成 CloseSession 再受理 OpenSession，绝不静默丢订阅。
	openBuiltin(builtinTitles[7])
	raceID := builtinIDs[3]
	closeStarted := make(chan struct{})
	closeAllow := make(chan struct{})
	spyMu.Lock()
	for _, sp := range spies {
		sp.mu.Lock()
		sp.blockID = raceID
		sp.closeStart = closeStarted
		sp.closeAllow = closeAllow
		sp.mu.Unlock()
	}
	spyMu.Unlock()

	app.SimulateBackground()
	select {
	case <-closeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("等待退后台触发会话 4 的 CloseSession 超时")
	}

	// 在 CloseSession 仍在途时立刻回前台点击重开会话 4。
	app.SimulateForeground()
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉列出待重开会话 4", func() bool {
		return tt.HasText(builtinTitles[3])
	})
	if err := tt.Click(builtinTitles[3]); err != nil {
		t.Fatalf("重开会话 4 失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)

	// 放行延迟的 CloseSession，确认随后 OpenSession 完成且服务端最后一次操作为 open 而非 close。
	close(closeAllow)
	waitForUI(t, tt, "会话 4 重开历史加载完成且其他退后台空闲会话已收紧", func() bool {
		if !tt.HasText(builtinTitles[3]) || !tt.HasText("ok") || tt.HasText("正在加载会话…") {
			return false
		}
		closedCount := 0
		for _, id := range builtinIDs[3:7] {
			if closedTotal(id) > 0 {
				closedCount++
			}
		}
		return closedCount >= 3
	})
	var raceOps []string
	spyMu.Lock()
	for _, sp := range spies {
		if ops := sp.opsOf(raceID); len(ops) > 0 {
			raceOps = ops
		}
	}
	spyMu.Unlock()
	if len(raceOps) < 2 || raceOps[len(raceOps)-2] != "close" || raceOps[len(raceOps)-1] != "open" {
		t.Fatalf("移动端重开会话 4 时 CloseSession/OpenSession 发生乱序：%v", raceOps)
	}
	if closedTotal(builtinIDs[0]) != 0 {
		t.Fatal("退到后台瘦身时仍应保护带未发草稿的会话 1")
	}
	if closedTotal(extID) != 0 {
		t.Fatal("退到后台瘦身时仍应保护不可重载的外部 Agent 会话")
	}
	assertReactiveHealth(t, tt)
}

// 移动端黑盒端到端测试：验证后台子代理状态条、点击进入 /subagent 只读详情页、
// 快速返回再重进不被旧页面延迟清理误关订阅、页内选择器切换子代理后返回必能退订（无泄漏），
// 以及子代理完成后实时同步与回流主会话。
func TestMobileSubagentBarDetailAndBackReopenE2E(t *testing.T) {
	releaseChild := make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseChild) })

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		isChild := !strings.Contains(body, `"name":"subagent"`)
		if isChild {
			switch {
			case strings.Contains(body, "移动端排查指令B"):
				select {
				case <-releaseChild:
					writeSSEText(w, "移动端排查结论B")
				case <-r.Context().Done():
				}
			default:
				select {
				case <-releaseChild:
					writeSSEText(w, "移动端排查结论A")
				case <-r.Context().Done():
				}
			}
			return
		}
		switch {
		case strings.Contains(body, "<subagent_notification>\\nsubagent_id:"):
			writeSSEText(w, "主代理汇总完成")
		case strings.Contains(body, "派发移动端子代理"):
			if strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发移动端子代理")
				return
			}
			argsA, _ := json.Marshal(map[string]any{
				"action": "start", "description": "移动端排查A", "prompt": "移动端排查指令A",
			})
			argsB, _ := json.Marshal(map[string]any{
				"action": "start", "description": "移动端排查B", "prompt": "移动端排查指令B",
			})
			w.Header().Set("Content-Type", "text/event-stream")
			addedA, _ := json.Marshal(map[string]any{
				"type": "response.output_item.added",
				"item": map[string]any{
					"type": "function_call", "id": "fc_msub_a",
					"call_id": "call_m_sub_a", "name": "subagent", "arguments": string(argsA),
				},
			})
			addedB, _ := json.Marshal(map[string]any{
				"type": "response.output_item.added",
				"item": map[string]any{
					"type": "function_call", "id": "fc_msub_b",
					"call_id": "call_m_sub_b", "name": "subagent", "arguments": string(argsB),
				},
			})
			completed, _ := json.Marshal(map[string]any{
				"type": "response.completed",
				"response": map[string]any{
					"status": "completed",
					"usage": map[string]any{
						"input_tokens": 10, "output_tokens": 5, "total_tokens": 15,
					},
					"output": []map[string]any{
						{
							"type": "function_call", "id": "fc_msub_a",
							"call_id": "call_m_sub_a", "name": "subagent",
							"arguments": string(argsA),
						},
						{
							"type": "function_call", "id": "fc_msub_b",
							"call_id": "call_m_sub_b", "name": "subagent",
							"arguments": string(argsB),
						},
					},
				},
			})
			fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: %s\n\n", addedA, addedB, completed)
		default:
			writeSSEText(w, "ok")
		}
	}))
	t.Cleanup(func() {
		release()
		llmSrv.Close()
	})

	var spyMu sync.Mutex
	var spies []*mobileCloseSpyService
	totalSubCloses := func() int {
		spyMu.Lock()
		defer spyMu.Unlock()
		total := 0
		for _, sp := range spies {
			sp.mu.Lock()
			for _, cnt := range sp.closed {
				total += cnt
			}
			sp.mu.Unlock()
		}
		return total
	}
	wrap := func(svc protocol.Service) protocol.Service {
		sp := &mobileCloseSpyService{Service: svc}
		spyMu.Lock()
		spies = append(spies, sp)
		spyMu.Unlock()
		return sp
	}
	wsDir := t.TempDir()
	stack := setupRemoteStackWithACP(t, llmSrv.URL, nil, wsDir, wrap)
	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	sendMobilePrompt(t, tt, "派发移动端子代理")
	waitForUI(t, tt, "主会话完成派发后继续展示底部运行态与停止子代理按钮（无输入上方条）", func() bool {
		_, hasRunning := tt.Find("运行中")
		_, hasStopSub := tt.Find("停止子代理")
		return tt.HasText("已派发移动端子代理") && hasRunning && hasStopSub &&
			!tt.HasText("个子代理运行中")
	})

	// 展开合并步骤组（验证步骤摘要为「已启动 2 个子代理」而非「个文件」），点击卡片进入 /subagent。
	waitForUI(t, tt, "步骤组摘要显示已启动 2 个子代理", func() bool {
		_, ok := tt.Find("已启动 2 个子代理")
		return ok && !tt.HasText("个文件")
	})
	if err := tt.Click("已启动 2 个子代理"); err != nil {
		t.Fatalf("展开子代理步骤组失败：%v", err)
	}
	waitForUI(t, tt, "展开后显示子代理卡片", func() bool {
		_, ok := tt.Find("子代理：移动端排查A")
		return ok
	})
	drawer, ok := tt.Find("会话列表")
	if !ok {
		t.Fatal("未找到主会话顶栏按钮")
	}
	if err := tt.Click("子代理：移动端排查A"); err != nil {
		t.Fatalf("点击子代理卡片进入详情失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "进入子代理详情页并加载指令", func() bool {
		return tt.HasText("移动端排查指令A")
	})

	// 两页共用根节点的安全区，返回按钮应与主会话顶栏按钮等高对齐。
	if back, ok := tt.Find("返回"); !ok || math.Abs(float64(back.Y-drawer.Y)) > 1 {
		t.Fatalf("子代理返回按钮与主会话顶栏未对齐，返回 Y=%.1f，主会话 Y=%.1f", back.Y, drawer.Y)
	}

	// 立即返回并在动画清理前再次进入，验证 PageGen 保护不误杀新页面订阅。
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("点击返回失败：%v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("子代理：移动端排查A"); err != nil {
		t.Fatalf("快速重进子代理详情失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "重进后仍正常显示子代理内容", func() bool {
		return tt.HasText("移动端排查指令A")
	})

	// 在 /subagent 页内通过选择器切换到另一个子代理，确认退出页时新订阅也会被关闭（防泄漏）。
	targetName := "移动端排查B"
	targetPrompt := "移动端排查指令B"
	if err := tt.Click("切换子代理"); err != nil {
		t.Fatalf("打开移动端子代理选择器失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(targetName); err != nil {
		t.Fatalf("在选择器切换到 %s 失败：%v", targetName, err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "切换子代理后加载对应指令", func() bool {
		return tt.HasText(targetPrompt)
	})
	closesBeforeBack := totalSubCloses()

	// 放行子代理，确认详情页实时收到子代理输出。
	release()
	waitForUI(t, tt, "详情页实时收到子代理输出", func() bool {
		return tt.HasText("移动端排查结论A") || tt.HasText("移动端排查结论B")
	})

	// 返回主对话，确认切换后的子代理也被正常 CloseSession 退订，且主对话连贯汇总（无回执条）。
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("返回主对话失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "退出 /subagent 后退订切换后的子代理并回流主对话", func() bool {
		_, stillStopSub := tt.Find("停止子代理")
		return totalSubCloses() > closesBeforeBack &&
			tt.HasText("主代理汇总完成") && !stillStopSub
	})
	if tt.HasText("子代理已完成") {
		t.Fatal("移动端主对话流不应单独渲染「子代理已完成」回执提示条")
	}

	// 验证顶栏会话操作菜单提供「子代理」入口。
	if err := tt.Click("会话操作"); err != nil {
		t.Fatalf("打开顶栏会话操作菜单失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "会话操作菜单展示子代理入口", func() bool {
		_, ok := tt.Find("子代理")
		return ok
	})
	assertReactiveHealth(t, tt)
}

// TestMobileRemoteServerNameAndServerDisconnectE2E 验证移动端配对与握手双向同步设备元数据与
// 桌面端主机名、设置页展示主机名与本机设备信息，以及桌面端单独断开（4004）后移动端保留授权、
// 不自动抢连并支持用户手动点击「重新连接」恢复。
func TestMobileRemoteServerNameAndServerDisconnectE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	defer llmSrv.Close()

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
				"models": {"m1": {"name": "Model One", "context_window": 64000}}
			}
		}
	}`, llmSrv.URL)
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
		ServerName: "书房的 MacBook Pro",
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

	p, err := auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	pairURI := ws.BuildPairingURI(st.URLs[0], st.Fingerprint, p.Code)

	app := mobile.New()
	app.SetDeviceInfo(func() ws.DeviceInfo {
		return ws.DeviceInfo{
			Name:       "Pixel 9 Pro",
			Platform:   "Android",
			Model:      "Pixel 9 Pro",
			OSVersion:  "15",
			AppVersion: "2612.28.1",
		}
	})
	tt := ui.NewTester(app.View(), 390, 844)
	tt.SetInsets(59, 0, 34, 0)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
	})
	tt.Frame()

	// 1. 粘贴配对码并完成配对建连。
	if err := tt.Click(mobilePairPlaceholder); err != nil {
		t.Fatalf("聚焦配对码输入框失败：%v", err)
	}
	tt.Type(pairURI)
	tt.Frame()
	if err := tt.Click("配对"); err != nil {
		t.Fatalf("点击配对按钮失败：%v", err)
	}
	waitForUI(t, tt, "配对成功并进入工作区", func() bool {
		return tt.HasText("今天想做点什么？") && len(srv.Status().Connections) == 1
	})

	// 校验服务端已收到完整移动端设备元数据。
	devs := auth.ListDevices()
	if len(devs) != 1 {
		t.Fatalf("期望 1 台已配对设备，实际 %d", len(devs))
	}
	dev := devs[0]
	if dev.Name != "Pixel 9 Pro" || dev.Platform != "Android" ||
		dev.OSVersion != "15" || dev.AppVersion != "2612.28.1" || dev.LastIP != "127.0.0.1" {
		t.Fatalf("服务端保存的移动端设备信息不匹配：%#v", dev)
	}

	// 2. 打开移动端设置页，核对展示桌面主机名与折叠详情中的本机设备摘要。
	openDrawer(t, tt)
	waitForUI(t, tt, "抽屉展示设置入口", func() bool {
		_, ok := tt.Find("设置")
		return ok
	})
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("打开移动端设置页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "设置页展示桌面端主机名与已连接状态", func() bool {
		return tt.HasText("书房的 MacBook Pro") && tt.HasText("已连接")
	})
	if err := tt.Click("连接详情"); err != nil {
		t.Fatalf("展开连接详情失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "连接详情展示本机设备信息", func() bool {
		return tt.HasText("本机设备") && tt.HasText("Pixel 9 Pro · Android 15")
	})

	// 3. 桌面端单独断开该设备连接（4004）并叠加回前台探活：移动端不触发自动重连、保留配对且可手动重连。
	srv.DisconnectDevice(dev.ID)
	app.SimulateForeground()
	waitForUI(t, tt, "移动端收到桌面主动断开提示并展示重新连接按钮", func() bool {
		return tt.HasText("已被桌面端断开连接，可点击重新连接") &&
			tt.HasText("重新连接") && !tt.HasText("授权失效")
	})
	// 推进超过退避重连周期并再次回前台，确认不会自动抢连。
	app.SimulateForeground()
	tt.Advance(3 * time.Second)
	if len(srv.Status().Connections) != 0 {
		t.Fatalf("桌面端主动断开后移动端不应自动重连，实际连接数=%d", len(srv.Status().Connections))
	}
	if err := tt.Click("重新连接"); err != nil {
		t.Fatalf("点击重新连接失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "手动重连后恢复连接", func() bool {
		return len(srv.Status().Connections) == 1 && tt.HasText("今天想做点什么？")
	})
	assertReactiveHealth(t, tt)
}

// 空白新建会话页（外部 Agent 与内置 Atlas）停留在未发消息状态时切后台断连再回前台，
// 重连后应重建草稿会话而非把已卸载草稿当成已存会话 OpenSession 报错，且配置切换与发消息均可用。
func TestMobileBlankDraftReconnectRebuildsSessionE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llmSrv.Close)

	cwd := t.TempDir()
	ag := newFakeMobileACPAgent(nil, "外部草稿重连后回复")
	stack := setupRemoteStackWithACP(t, llmSrv.URL, ag, cwd, nil)
	desktop := stack.hub.Connect(nil)
	if err := desktop.ReconnectAgent(
		t.Context(), protocol.ReconnectAgentRequest{AgentID: "ext"},
	); err != nil {
		t.Fatalf("预连接外部 Agent 失败：%v", err)
	}

	proxy := newFaultyTCPProxy(t, stack.addr)
	p, err := stack.auth.CreatePairing(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	uri := ws.BuildPairingURI("wss://"+proxy.addr()+ws.Path, stack.fp, p.Code)

	app, tt := mountMobileApp(t)
	pairFromLanding(t, tt, uri)
	waitForUI(t, tt, "空白主页就绪且加载内置模型", func() bool {
		_, hasAgent := tt.Find("选择 Agent")
		return tt.HasText("今天想做点什么？") && hasAgent &&
			tt.HasExactText("Model One") && tt.HasExactText("High")
	})

	// 1. 切换至外部 Agent 空白新建页并停留，再模拟切后台断连回前台：
	//    不得出现「打开会话失败：会话工作目录 "" 不是绝对路径」，且配置切换与发送消息正常。
	if err := tt.Click("选择 Agent"); err != nil {
		t.Fatalf("打开 Agent 选择面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("ExtCoder"); err != nil {
		t.Fatalf("切换至外部 Agent 失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "外部 Agent 空白草稿就绪", func() bool {
		return tt.HasText("ExtCoder") && tt.HasText("编程") && tt.HasText("Sonnet")
	})

	app.SimulateBackground()
	extBefore := proxy.connCount.Load()
	proxy.dropAll()
	waitForUI(t, tt, "外部草稿断连后服务端释放旧订阅并卸载内存草稿", func() bool {
		return stack.wsServer.Status().Clients == 0 && tt.HasText("重新连接")
	})
	app.SimulateForeground()
	waitForUI(t, tt, "外部草稿回前台重连后重建就绪且可打开模式面板", func() bool {
		joined := strings.Join(tt.Texts(), "\n")
		if strings.Contains(joined, "打开会话失败") || strings.Contains(joined, "不是绝对路径") {
			t.Fatalf("外部草稿回前台重连出现错误横幅：%s", joined)
		}
		if proxy.connCount.Load() <= extBefore || stack.wsServer.Status().Clients < 1 ||
			tt.HasText("重新连接") || tt.HasText("连接中…") ||
			!tt.HasText("ExtCoder") || !tt.HasText("编程") {
			return false
		}
		if !tt.HasText("规划") {
			_ = tt.Click("模式")
		}
		return tt.HasText("规划")
	})
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("规划"); err != nil {
		t.Fatalf("重连后切换外部模式失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "外部草稿重连后模式切换生效", func() bool {
		return tt.HasText("规划") && !tt.HasText("编程")
	})

	sendMobilePrompt(t, tt, "验证外部草稿重连可发送")
	waitForUI(t, tt, "外部草稿重连后发送首条消息并收到回复", func() bool {
		return tt.HasText("外部草稿重连后回复")
	})

	// 2. 新建内置 Atlas 空白草稿页，同样切后台断连再回前台：应重建草稿并支持切换思考深度。
	openDrawer(t, tt)
	if err := tt.Click("新建会话"); err != nil {
		t.Fatalf("打开内置空白新建页失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "内置空白草稿就绪", func() bool {
		return tt.HasText("今天想做点什么？") && tt.HasExactText("Model One") && tt.HasExactText("High")
	})

	app.SimulateBackground()
	bgConns := proxy.connCount.Load()
	proxy.dropAll()
	waitForUI(t, tt, "内置草稿断连后服务端释放旧订阅", func() bool {
		return stack.wsServer.Status().Clients == 0 && tt.HasText("重新连接")
	})
	app.SimulateForeground()
	waitForUI(t, tt, "内置草稿回前台重连后重建就绪且可打开模型面板", func() bool {
		if tt.HasText("打开会话失败") {
			t.Fatalf("内置草稿回前台重连出现错误横幅：%v", tt.Texts())
		}
		if proxy.connCount.Load() <= bgConns || stack.wsServer.Status().Clients < 1 ||
			tt.HasText("重新连接") || !tt.HasExactText("High") {
			return false
		}
		if !tt.HasText("Low") {
			_ = tt.Click("模型配置")
		}
		return tt.HasText("Low")
	})
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("Low"); err != nil {
		t.Fatalf("重连后切换内置思考深度为 Low 失败：%v", err)
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("关闭模型面板失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	waitForUI(t, tt, "内置草稿重连后切换思考深度生效", func() bool {
		return tt.HasExactText("Low") && !tt.HasExactText("High")
	})
	assertReactiveHealth(t, tt)
}

func TestMobileQueuedPromptEditE2E(t *testing.T) {
	var (
		mu       sync.Mutex
		reqCount int
		bodies   []string
	)
	firstBlocked := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	var released atomic.Bool
	release := func() {
		if released.CompareAndSwap(false, true) {
			close(releaseFirst)
		}
	}
	t.Cleanup(release)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqCount++
		n := reqCount
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if n == 1 {
			select {
			case firstBlocked <- struct{}{}:
			default:
			}
			select {
			case <-releaseFirst:
			case <-r.Context().Done():
				return
			}
			writeSSEText(w, "第一轮完成")
			return
		}
		writeSSEText(w, "第二轮收到修改后的消息")
	}))
	t.Cleanup(server.Close)

	stack := setupRemoteStack(t, server.URL)
	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	// 1. 发起阻塞轮次，排队两条待发消息。
	sendMobilePrompt(t, tt, "阻塞首轮")
	select {
	case <-firstBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("等待首轮请求阻塞超时")
	}
	waitForUI(t, tt, "进入运行态", func() bool {
		_, ok := tt.Find("输入要排队发送的消息…")
		return ok
	})

	enqueue := func(text string) {
		if err := tt.Focus("输入要排队发送的消息…"); err != nil {
			t.Fatalf("聚焦输入框失败：%v", err)
		}
		tt.Type(text)
		tt.Frame()
		waitForUI(t, tt, "出现下一轮发送按钮", func() bool {
			_, ok := tt.Find("下一轮发送")
			return ok
		})
		if err := tt.Click("下一轮发送"); err != nil {
			t.Fatalf("点击下一轮发送失败：%v", err)
		}
		waitForUI(t, tt, "待发队列显示 "+text, func() bool { return tt.HasText(text) })
	}
	enqueue("原待发消息一")
	enqueue("原待发消息二")

	// 2. 在输入框留一份当前草稿，测试编辑取消能原样恢复。
	if err := tt.Focus("输入要排队发送的消息…"); err != nil {
		t.Fatalf("聚焦输入框写草稿失败：%v", err)
	}
	tt.Type("未发出的当前草稿")
	tt.Frame()

	if err := tt.Click("编辑待发消息"); err != nil {
		t.Fatalf("点击编辑待发消息失败：%v，当前文本 %q", err, tt.Texts())
	}
	waitForUI(t, tt, "进入待发编辑态", func() bool {
		_, hasCancel := tt.Find("取消编辑")
		_, hasSave := tt.Find("保存")
		_, hasSend := tt.Find("下一轮发送")
		_, hasStop := tt.Find("停止当前轮")
		return hasCancel && hasSave && !hasSend && hasStop && tt.HasText("编辑中")
	})
	if err := tt.Click("取消编辑"); err != nil {
		t.Fatalf("点击取消编辑失败：%v", err)
	}
	waitForUI(t, tt, "取消编辑后退出编辑态并恢复原草稿", func() bool {
		_, hasCancel := tt.Find("取消编辑")
		return !hasCancel && tt.HasText("未发出的当前草稿")
	})

	// 3. 再次编辑第一条待发消息并保存，确认服务端队列更新且恢复原草稿。
	if err := tt.Click("编辑待发消息"); err != nil {
		t.Fatalf("再次点击编辑待发消息失败：%v", err)
	}
	waitForUI(t, tt, "再次进入待发编辑态", func() bool {
		_, ok := tt.Find("保存")
		return ok
	})
	tt.Type("已修改")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点击保存待发消息失败：%v", err)
	}
	waitForUI(t, tt, "待发消息原地更新并恢复原草稿", func() bool {
		_, hasSave := tt.Find("保存")
		return !hasSave && tt.HasText("原待发消息一已修改") && tt.HasText("未发出的当前草稿")
	})

	// 4. 编辑期间原消息开始发送触发冲突，确认可保留为本地草稿且不丢编辑内容。
	if err := tt.Click("编辑待发消息"); err != nil {
		t.Fatalf("第三次点击编辑待发消息失败：%v", err)
	}
	waitForUI(t, tt, "进入冲突测试编辑态", func() bool {
		_, ok := tt.Find("保存")
		return ok
	})
	tt.Type("冲突草稿")
	tt.Frame()
	// 放行第一轮，让第一条待发消息开始发送并离开可编辑状态。
	release()
	waitForUI(t, tt, "原消息开始发送后编辑栏切为保留为草稿", func() bool {
		_, hasKeep := tt.Find("保留为草稿")
		return hasKeep
	})
	if err := tt.Click("保留为草稿"); err != nil {
		t.Fatalf("点击保留为草稿失败：%v", err)
	}
	waitForUI(t, tt, "冲突修改稿转入未发送的草稿并恢复原输入", func() bool {
		return tt.HasText("未发送的草稿") && tt.HasText("冲突草稿") && tt.HasText("未发出的当前草稿")
	})
	waitForUI(t, tt, "排队修改后的消息自动发出并收到回复", func() bool {
		return tt.HasText("第二轮收到修改后的消息")
	})

	mu.Lock()
	gotBodies := slices.Clone(bodies)
	mu.Unlock()
	if len(gotBodies) < 2 || !strings.Contains(gotBodies[1], "原待发消息一已修改") {
		t.Fatalf("第二轮请求未包含修改后的待发消息：%v", gotBodies)
	}
	assertReactiveHealth(t, tt)
}
