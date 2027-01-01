package desktop_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/gui/desktop"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/imaging"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/schedule"
	"github.com/gvenusleo/atlas/internal/store"
	"github.com/gvenusleo/atlas/internal/ws"
)

const composerPlaceholder = "/ 调用技能 · @ 引用文件 · 拖入图片或文件"

type guiSubFunc func(protocol.Notification)

func (f guiSubFunc) Receive(n protocol.Notification) { f(n) }

func setupGUIEnv(t *testing.T, serverURL string) (homeDir, atlasDir, dbPath string) {
	t.Helper()
	homeDir = t.TempDir()
	t.Setenv("HOME", homeDir)
	atlasDir = filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(atlasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf(`{
		"default_model": "p/m",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {"m": {"context_window": 64000}}
			}
		}
	}`, serverURL)
	for name, content := range map[string]string{
		"settings.json": settings,
		"auth.json":     `{"p":"test-key"}`,
	} {
		if err := os.WriteFile(filepath.Join(atlasDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return homeDir, atlasDir, filepath.Join(atlasDir, "atlas.db")
}

func mountHeadlessGUI(t *testing.T, atlasDir, dbPath string) (*desktop.App, *ui.Tester, *hub.Hub) {
	t.Helper()
	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	app := desktop.New(h.Connect)
	tt := ui.NewTester(app.View(), 1280, 820)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	app.Start()
	tt.Frame()
	return app, tt, h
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
			t.Fatalf("等待界面状态超时（%s），当前可见文本：%q", desc, tt.Texts())
		}
	}
}

func assertUIReactiveHealth(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if bad := tt.Untracked(); len(bad) > 0 {
		t.Fatalf("检测到未追踪信号读取：%v", bad)
	}
	if bad := tt.StaticEffects(); len(bad) > 0 {
		t.Fatalf("检测到静态 Effect/Watch：%v", bad)
	}
}

func sendComposerPrompt(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	if err := tt.Focus(composerPlaceholder); err != nil {
		t.Fatalf("聚焦输入框失败：%v", err)
	}
	tt.Type(text)
	// 新会话显示输入框时，后台可能仍在创建会话。
	waitForUI(t, tt, "可以发送", func() bool {
		btn, ok := tt.AccessNamed("发送")
		return ok && !btn.Disabled
	})
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("点击发送失败：%v", err)
	}
}

func writeGUISSEText(w http.ResponseWriter, text string) {
	writeGUISSEUsageText(w, text, 50)
}

func writeGUISSEUsageText(w http.ResponseWriter, text string, inputTokens int) {
	w.Header().Set("Content-Type", "text/event-stream")
	delta, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage": map[string]any{
				"input_tokens":  inputTokens,
				"output_tokens": 10,
				"total_tokens":  inputTokens + 10,
			},
			"output": []map[string]any{{
				"type": "message", "role": "assistant",
				"content": []map[string]any{{"type": "output_text", "text": text}},
			}},
		},
	})
	fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", delta, completed)
}

func writeGUISSEWriteTool(w http.ResponseWriter, callID, path, content string) {
	w.Header().Set("Content-Type", "text/event-stream")
	args, _ := json.Marshal(map[string]string{"path": path, "content": content})
	added, _ := json.Marshal(map[string]any{
		"type": "response.output_item.added",
		"item": map[string]any{
			"type": "function_call", "id": "fc_1", "call_id": callID, "name": "write",
		},
	})
	delta, _ := json.Marshal(map[string]any{
		"type": "response.function_call_arguments.delta", "item_id": "fc_1", "delta": string(args),
	})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 40, "output_tokens": 10, "total_tokens": 50},
			"output": []map[string]any{{
				"type": "function_call", "id": "fc_1", "call_id": callID,
				"name": "write", "arguments": string(args),
			}},
		},
	})
	fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: %s\n\n", added, delta, completed)
}

func runGUIGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{
		"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false",
		"-c", "user.name=Atlas Test", "-c", "user.email=test@example.invalid", "-C", dir,
	}
	out, err := exec.CommandContext(
		t.Context(), "git", append(base, args...)...,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initGUIGitRepo(t *testing.T, dir string) {
	t.Helper()
	runGUIGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(
		filepath.Join(dir, "tracked.go"), []byte("package demo\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	runGUIGit(t, dir, "add", "tracked.go")
	runGUIGit(t, dir, "commit", "-m", "初始提交")
	runGUIGit(t, dir, "branch", "dev")
	if err := os.WriteFile(
		filepath.Join(dir, "tracked.go"), []byte("package demo\n// changed\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir, "untracked_gui.txt"), []byte("new\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
}

// 桌面 GUI 黑盒端到端测试：流式对话、真实工具写入、重启新实例回放历史一致性。
func TestGUIHeadlessChatStreamReplayAndReopenE2E(t *testing.T) {
	var step atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if step.Add(1) == 1 {
			writeGUISSEWriteTool(w, "call-gui-w", "gui-e2e.txt", "from-gui-e2e\n")
			return
		}
		writeGUISSEText(w, "桌面端实时回复完成")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	app1, tt1, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt1, "输入框就绪", func() bool { _, ok := tt1.Find(composerPlaceholder); return ok })
	sendComposerPrompt(t, tt1, "请写入桌面测试文件")
	waitForUI(t, tt1, "实时流式回复呈现", func() bool {
		return tt1.HasText("桌面端实时回复完成") && tt1.HasText("请写入桌面测试文件")
	})
	if data, err := os.ReadFile(filepath.Join(homeDir, "gui-e2e.txt")); err != nil ||
		string(data) != "from-gui-e2e\n" {
		t.Fatalf("GUI 驱动的工具写入文件异常：%q（%v）", data, err)
	}
	assertUIReactiveHealth(t, tt1)
	app1.Close()

	_, tt2, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt2, "侧栏列出已保存会话", func() bool { return tt2.HasText("请写入桌面测试文件") })
	if err := tt2.Click("请写入桌面测试文件"); err != nil {
		t.Fatalf("点击侧栏会话失败：%v", err)
	}
	waitForUI(t, tt2, "历史回放呈现完整回复", func() bool {
		return tt2.HasText("桌面端实时回复完成") && tt2.HasText("已创建") && tt2.HasText("+1")
	})
	assertUIReactiveHealth(t, tt2)
}

// 定时任务端到端闭环测试：到点自动创建 scheduled 会话、回写 LastRun 与停用，重启不重复触发。
func TestGUIHeadlessScheduledTaskTriggerAndNoDuplicateFireE2E(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeGUISSEText(w, "巡检结果正常")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	dueAt := time.Now().Add(-time.Minute).Truncate(time.Second)
	task := schedule.Task{
		ID: "daily-check", Name: "每日巡检任务", Prompt: "执行每日巡检", Cwd: homeDir,
		Rule: schedule.Rule{Kind: schedule.Once, Time: dueAt}, Enabled: true,
		Created: dueAt.Add(-time.Hour),
	}
	if err := schedule.Save(atlasDir, []schedule.Task{task}); err != nil {
		t.Fatal(err)
	}

	_, tt1, h1 := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt1, "定时任务完成模型请求", func() bool { return hits.Load() == 1 })
	if err := tt1.Click("定时任务"); err != nil {
		t.Fatalf("点击侧栏定时任务入口失败：%v", err)
	}
	waitForUI(t, tt1, "任务列表展示定时任务", func() bool { return tt1.HasText("每日巡检任务") })

	svc := h1.Connect(guiSubFunc(func(protocol.Notification) {}))
	waitForUI(t, tt1, "scheduled 会话写入数据库", func() bool {
		list, err := svc.ListSessions(t.Context(), protocol.ListSessionsRequest{
			Type: protocol.SessionScheduled, OwnerID: "daily-check",
		})
		return err == nil && len(list.Sessions) == 1
	})
	saved, err := schedule.Load(atlasDir)
	if err != nil || len(saved) != 1 || saved[0].Enabled || saved[0].LastRun.IsZero() {
		t.Fatalf("触发后 schedule.json 未更新 LastRun 或停用一次性任务：%+v（%v）", saved, err)
	}
	assertUIReactiveHealth(t, tt1)

	_, tt2, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	tt2.Advance(200 * time.Millisecond)
	if got := hits.Load(); got != 1 {
		t.Fatalf("重启后定时任务被重复触发：请求次数 = %d，期望 1", got)
	}
}

// 桌面 GUI 黑盒端到端测试：多会话新建/切回隔离、Git 更改检查器（⇧⌘G）与全局启动器（⌘K）。
func TestGUIHeadlessSessionSwitchLauncherAndGitInspectorE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		if strings.Contains(string(encoded), "第二会话问题") {
			writeGUISSEText(w, "第二会话回答")
			return
		}
		writeGUISSEText(w, "第一会话回答")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	initGUIGitRepo(t, homeDir)

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "输入框与分支就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	sendComposerPrompt(t, tt, "第一会话问题")
	waitForUI(t, tt, "第一会话完成回复", func() bool { return tt.HasText("第一会话回答") })
	tt.Key(ui.Cmd, ui.KeyN)
	waitForUI(t, tt, "切换到空白新会话", func() bool { return !tt.HasText("第一会话回答") })
	sendComposerPrompt(t, tt, "第二会话问题")
	waitForUI(t, tt, "第二会话完成回复", func() bool { return tt.HasText("第二会话回答") })

	waitForUI(t, tt, "侧栏列出第一会话", func() bool { return tt.HasText("第一会话问题") })
	if err := tt.Click("第一会话问题"); err != nil {
		t.Fatalf("切回第一会话失败：%v", err)
	}
	waitForUI(t, tt, "切回第一会话显示原回复", func() bool {
		return tt.HasText("第一会话回答") && !tt.HasText("第二会话回答")
	})

	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "Git 更改检查器列出真实改动", func() bool {
		return tt.HasText("tracked.go") && tt.HasText("untracked_gui.txt")
	})
	tt.Key(ui.Cmd, ui.KeyK)
	waitForUI(t, tt, "启动器列出历史会话", func() bool { return tt.HasText("第二会话问题") })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒端到端测试：同工作树会话运行期间阻止切换分支、结束后允许真实切换，以及文件检查器打开真实文件。
func TestGUIHeadlessBranchSwitchMutexAndFilePanelE2E(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-entered:
		default:
			close(entered)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		writeGUISSEText(w, "运行已完成")
	}))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		server.Close()
	})

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	initGUIGitRepo(t, homeDir)
	if err := os.MkdirAll(filepath.Join(homeDir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(homeDir, "pkg", "sub.go"), []byte("package pkg\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(
			filepath.Join(homeDir, `foo\bar.go`), []byte("package demo\n"), 0o600,
		); err != nil {
			t.Fatal(err)
		}
	}
	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "分支选择器就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	// 1. 会话运行期间尝试切换分支必须被拦下，Git HEAD 维持 main。
	sendComposerPrompt(t, tt, "长时间任务")
	<-entered
	waitForUI(t, tt, "会话进入运行态", func() bool { return tt.HasText("停止当前轮") })
	if err := tt.Click("main"); err != nil {
		t.Fatalf("打开分支选择器失败：%v", err)
	}
	waitForUI(t, tt, "分支下拉列出 dev", func() bool { return tt.HasText("dev") })
	if err := tt.Click("dev"); err != nil {
		t.Fatalf("点击 dev 分支失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if head := runGUIGit(t, homeDir, "branch", "--show-current"); head != "main" {
		t.Fatalf("运行期间不应切换分支，当前分支 = %q", head)
	}

	// 2. 运行结束后再次切换分支应真实切到 dev，且文件面板可打开工作区文件。
	close(release)
	waitForUI(t, tt, "会话回复完成", func() bool { return tt.HasText("运行已完成") })
	if err := tt.Click("main"); err != nil {
		t.Fatalf("运行结束后打开分支选择器失败：%v", err)
	}
	waitForUI(t, tt, "分支下拉再次列出 dev", func() bool { return tt.HasText("dev") })
	if err := tt.Click("dev"); err != nil {
		t.Fatalf("点击切换到 dev 失败：%v", err)
	}
	waitForUI(t, tt, "界面分支切换为 dev", func() bool { return tt.HasText("dev") && !tt.HasText("main") })
	if head := runGUIGit(t, homeDir, "branch", "--show-current"); head != "dev" {
		t.Fatalf("结束后未切换到 dev，当前分支 = %q", head)
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "文件检查器列出工作区目录与文件", func() bool {
		return tt.HasText("pkg") && tt.HasText("tracked.go") && !tt.HasText("关闭文件")
	})
	dirRect, okDir := tt.Find("pkg")
	fileRect, okFile := tt.Find("tracked.go")
	if !okDir || !okFile || math.Abs(float64(dirRect.X-fileRect.X)) > 1 {
		t.Fatalf("桌面文件树同级目录与文件应与文件夹图标左对齐：dir=%+v(%v) file=%+v(%v)",
			dirRect, okDir, fileRect, okFile)
	}
	if err := tt.Click("pkg"); err != nil {
		t.Fatalf("展开 pkg 目录失败：%v", err)
	}
	waitForUI(t, tt, "展开 pkg 后显示 sub.go", func() bool {
		return tt.HasText("sub.go")
	})
	if err := tt.Hover("sub.go"); err != nil {
		t.Fatalf("悬停 sub.go 失败：%v", err)
	}
	tt.Advance(800 * time.Millisecond)
	if tip, ok := tt.AccessByRole(ui.RoleTooltip, "pkg/sub.go"); !ok || tip.Name != "pkg/sub.go" {
		t.Fatalf("桌面文件树悬停应展示完整相对路径 Tooltip，实际：%v %+v", ok, tip)
	}
	if err := tt.Click("tracked.go"); err != nil {
		t.Fatalf("点击文件树条目失败：%v", err)
	}
	waitForUI(t, tt, "文件标签页打开", func() bool { return tt.HasText("关闭文件") })

	// 3. 切到桌面更改面板，校验更改树同级目录与文件对齐及 POSIX 含反斜杠文件名不被误拆。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "桌面更改树列出目录与文件", func() bool {
		return tt.HasText("pkg") && tt.HasText("sub.go") && tt.HasText("tracked.go")
	})
	chgDirRect, okChgDir := tt.Find("pkg")
	chgFileRect, okChgFile := tt.Find("tracked.go")
	if !okChgDir || !okChgFile || math.Abs(float64(chgDirRect.X-chgFileRect.X)) > 1 {
		t.Fatalf("桌面更改树同级目录与文件应与文件夹图标左对齐：dir=%+v(%v) file=%+v(%v)",
			chgDirRect, okChgDir, chgFileRect, okChgFile)
	}
	if runtime.GOOS != "windows" {
		if !tt.HasExactText(`foo\bar.go`) {
			t.Fatalf("POSIX 含反斜杠文件名不应在更改树中被拆分为目录，可见文本：%q", tt.Texts())
		}
		if err := tt.Click(`foo\bar.go`); err != nil {
			t.Fatalf("点击含反斜杠文件名失败：%v", err)
		}
		waitForUI(t, tt, "含反斜杠文件名可正常载入差异视图", func() bool {
			return tt.HasText(`foo\bar.go`)
		})
	}
	assertUIReactiveHealth(t, tt)
}

func initGUIManyChangesRepo(t *testing.T, dir string, count int) []string {
	t.Helper()
	runGUIGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".atlas/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	names := make([]string, count)
	for i := range count {
		name := fmt.Sprintf("file_%02d.txt", i+1)
		names[i] = name
		if err := os.WriteFile(filepath.Join(dir, name), []byte("before\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runGUIGit(t, dir, "add", ".")
	runGUIGit(t, dir, "commit", "-m", "初始提交")
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("after\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return names
}

// 桌面 GUI 黑盒端到端测试：全部文件连续视图默认全展开（含超过 20 个文件）、吸顶头点击折叠与菜单全部折叠/展开。
func TestGUIHeadlessAllFilesDiffExpandCollapseE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "ok")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	names := initGUIManyChangesRepo(t, homeDir, 22)

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "输入框就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "更改面板列出全部更改", func() bool {
		return tt.HasText("file_01.txt") && tt.HasText("22")
	})

	if err := tt.Click("视图选项"); err != nil {
		t.Fatalf("打开视图选项菜单失败：%v", err)
	}
	waitForUI(t, tt, "视图选项菜单出现全部文件连续视图", func() bool {
		return tt.HasText("全部文件连续视图")
	})
	if err := tt.Click("全部文件连续视图"); err != nil {
		t.Fatalf("切换全部文件连续视图失败：%v", err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 1. 超过 20 个文件时仍应全部默认展开，且全部加载完成后不被淘汰折叠。
	allWithPrefix := func(prefix string) bool {
		for _, name := range names {
			if _, ok := tt.AccessNamed(prefix + name); !ok {
				return false
			}
		}
		return true
	}
	waitForUI(t, tt, "22 个文件全部默认展开且读取完成", func() bool {
		return allWithPrefix("折叠 ") && !tt.HasText("正在读取对比…")
	})

	// 2. 点击吸顶文件头中部标题区可折叠与再展开。
	firstBtn, ok := tt.AccessNamed("折叠 file_01.txt")
	if !ok {
		t.Fatal("未找到 file_01.txt 的展开态文件头按钮")
	}
	if firstBtn.Bounds.W < 100 {
		t.Fatalf("吸顶文件头可点击区过窄：%.1f（应覆盖标题区而非仅左侧箭头）", firstBtn.Bounds.W)
	}
	mid := ui.Point{
		X: firstBtn.Bounds.X + firstBtn.Bounds.W*0.5,
		Y: firstBtn.Bounds.Y + firstBtn.Bounds.H*0.5,
	}
	tt.ClickAt(mid)
	waitForUI(t, tt, "点击文件头标题区折叠 file_01.txt", func() bool {
		_, ok := tt.AccessNamed("展开 file_01.txt")
		return ok
	})
	tt.ClickAt(mid)
	waitForUI(t, tt, "再次点击文件头标题区展开 file_01.txt", func() bool {
		_, ok := tt.AccessNamed("折叠 file_01.txt")
		return ok
	})

	// 3. 部分折叠时菜单同时展示「全部展开」与「全部折叠」，点击「全部折叠」后全部收起。
	tt.ClickAt(mid)
	waitForUI(t, tt, "再次折叠 file_01.txt", func() bool {
		_, ok := tt.AccessNamed("展开 file_01.txt")
		return ok
	})
	if err := tt.Click("视图选项"); err != nil {
		t.Fatalf("打开视图选项菜单失败：%v", err)
	}
	waitForUI(t, tt, "部分折叠时同时显示全部展开与全部折叠", func() bool {
		return tt.HasText("全部展开") && tt.HasText("全部折叠")
	})
	if err := tt.Click("全部折叠"); err != nil {
		t.Fatalf("点击全部折叠失败：%v", err)
	}
	waitForUI(t, tt, "22 个文件全部折叠", func() bool {
		return allWithPrefix("展开 ")
	})

	// 4. 全折叠时菜单仅显示「全部展开」，点击后恢复全部展开。
	if err := tt.Click("视图选项"); err != nil {
		t.Fatalf("打开视图选项菜单失败：%v", err)
	}
	waitForUI(t, tt, "全折叠时仅显示全部展开", func() bool {
		return tt.HasText("全部展开") && !tt.HasText("全部折叠")
	})
	if err := tt.Click("全部展开"); err != nil {
		t.Fatalf("点击全部展开失败：%v", err)
	}
	waitForUI(t, tt, "22 个文件重新全部展开", func() bool {
		return allWithPrefix("折叠 ") && !tt.HasText("正在读取对比…")
	})

	// 5. 全展开时菜单仅显示「全部折叠」，且改变面板宽度时标题区增删行数徽标应立即跟随而不滞后弹跳。
	if err := tt.Click("视图选项"); err != nil {
		t.Fatalf("打开视图选项菜单失败：%v", err)
	}
	waitForUI(t, tt, "全展开时仅显示全部折叠", func() bool {
		return tt.HasText("全部折叠") && !tt.HasText("全部展开")
	})
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)

	if err := tt.Click("文件树"); err != nil {
		t.Fatalf("收起文件树改变 diff 宽度失败：%v", err)
	}
	tt.Frame()
	if tt.Animating() {
		t.Fatal("改变 diff 面板宽度后标题区增删行数徽标不应触发位移动画")
	}
	assertUIReactiveHealth(t, tt)
}

// writeSolidPNG 写一张纯色 PNG，供文件面板图片预览测试使用。
func writeSolidPNG(t *testing.T, path string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// imageRoleBounds 返回当前画面中指定标签的图片元素布局矩形列表。
func imageRoleBounds(tt *ui.Tester, name string) []ui.Rect {
	var out []ui.Rect
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleImage && a.Name == name {
			out = append(out, a.Bounds)
		}
	}
	return out
}

func assertRectNear(t *testing.T, label string, got ui.Rect, wantW, wantH float32) {
	t.Helper()
	if math.Abs(float64(got.W-wantW)) > 0.5 || math.Abs(float64(got.H-wantH)) > 0.5 {
		t.Fatalf("%s 尺寸为 %.2f×%.2f，期望 %.2f×%.2f", label, got.W, got.H, wantW, wantH)
	}
}

// 桌面 GUI 黑盒端到端测试：文件面板位图/SVG 预览、Markdown 内嵌图片等比缩放与更改面板图片对比应按自然尺寸准确展开，
// 不因边框宽度缩水，也不因极窄图、零宽 SVG 或宽图固定高度导致塌缩与上下留白。
func TestGUIHeadlessImagePreviewE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "完成")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	initGUIGitRepo(t, homeDir)
	magenta := color.RGBA{R: 255, G: 0, B: 255, A: 255}
	writeSolidPNG(t, filepath.Join(homeDir, "pic.png"), 60, 40, magenta)
	writeSolidPNG(t, filepath.Join(homeDir, "wide.png"), 1600, 800, magenta)
	writeSolidPNG(t, filepath.Join(homeDir, "strip.png"), 2, 40, magenta)
	if err := os.WriteFile(filepath.Join(homeDir, "gallery.md"), []byte(
		"导语段落\n\n![宽图](wide.png)\n\n![小图](pic.png)\n\n结尾段落\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "icon.svg"), []byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="48" height="32" viewBox="0 0 48 32">`+
			`<rect width="48" height="32" fill="#000"/></svg>`,
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "zero.svg"), []byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="0" height="40" viewBox="0 0 40 40">`+
			`<rect width="40" height="40" fill="#000"/></svg>`,
	), 0o600); err != nil {
		t.Fatal(err)
	}
	runGUIGit(t, homeDir, "add", "pic.png", "strip.png", "icon.svg", "zero.svg")
	runGUIGit(t, homeDir, "commit", "-m", "图片与 SVG")

	app, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "界面就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "文件检查器列出图片", func() bool { return tt.HasText("pic.png") })

	openPreview := func(name string) ui.Rect {
		if err := tt.Click(name); err != nil {
			t.Fatalf("点击 %s 失败：%v", name, err)
		}
		var got ui.Rect
		waitForUI(t, tt, name+" 预览渲染完成", func() bool {
			bs := imageRoleBounds(tt, name)
			if len(bs) == 0 {
				return false
			}
			got = bs[0]
			return true
		})
		return got
	}

	assertRectNear(t, "pic.png", openPreview("pic.png"), 60, 40)
	assertRectNear(t, "strip.png", openPreview("strip.png"), 2, 40)
	assertRectNear(t, "icon.svg", openPreview("icon.svg"), 48, 32)
	zeroRect := openPreview("zero.svg")
	if zeroRect.W < 10 || zeroRect.H < 39 {
		t.Fatalf("zero.svg 尺寸为 %.2f×%.2f，疑似被 MaxWidth(0) 压扁", zeroRect.W, zeroRect.H)
	}

	// 打开含超宽图与小图的 Markdown 预览，宽图应按容器宽度等比缩小，不保留原图高度产生上下大片空白。
	if err := tt.Click("gallery.md"); err != nil {
		t.Fatalf("点击 gallery.md 失败：%v", err)
	}
	var wideBtn, smallBtn ui.Rect
	waitForUI(t, tt, "gallery.md 图片加载完成", func() bool {
		wb, ok1 := tt.AccessByRole(ui.RoleButton, "宽图")
		sb, ok2 := tt.AccessByRole(ui.RoleButton, "小图")
		if !ok1 || !ok2 {
			return false
		}
		wideBtn, smallBtn = wb.Bounds, sb.Bounds
		return true
	})
	if wideBtn.W < 100 || wideBtn.W >= 1600 {
		t.Fatalf("Markdown 宽图宽度异常：%.2f×%.2f", wideBtn.W, wideBtn.H)
	}
	assertRectNear(t, "Markdown 宽图", wideBtn, wideBtn.W, wideBtn.W/2)
	assertRectNear(t, "Markdown 小图", smallBtn, 60, 40)

	// 后台更新了图片，Markdown 正文未变。恢复窗口时重读文档也要刷新同路径图片。
	app.SimulateHideWindow()
	writeSolidPNG(t, filepath.Join(homeDir, "pic.png"), 80, 50, color.RGBA{R: 0, G: 200, B: 255, A: 255})
	modified := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(homeDir, "gallery.md"), modified, modified); err != nil {
		t.Fatal(err)
	}
	app.SimulateRevealWindow()
	waitForUI(t, tt, "文档重载后刷新同路径图片", func() bool {
		btn, ok := tt.AccessByRole(ui.RoleButton, "小图")
		return ok && btn.Bounds.W == 80 && btn.Bounds.H == 50
	})

	// 更改面板的新旧两张对比图都应按自然尺寸展开。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "更改面板列出 pic.png", func() bool {
		return tt.HasText("审阅范围：未提交") && tt.HasText("pic.png")
	})
	if err := tt.Click("pic.png"); err != nil {
		t.Fatalf("在更改面板点击 pic.png 失败：%v", err)
	}
	var diffRects []ui.Rect
	waitForUI(t, tt, "更改面板图片对比渲染完成", func() bool {
		diffRects = imageRoleBounds(tt, "pic.png")
		return len(diffRects) == 2
	})
	assertRectNear(t, "更改前 pic.png", diffRects[0], 60, 40)
	assertRectNear(t, "更改后 pic.png", diffRects[1], 80, 50)
	assertUIReactiveHealth(t, tt)
}

func cropRectRGBA(img *image.RGBA, r ui.Rect) []byte {
	b := img.Bounds()
	w := max(0, int(math.Round(float64(r.W))))
	h := max(0, int(math.Round(float64(r.H))))
	x0 := max(b.Min.X, int(math.Round(float64(r.X))))
	y0 := max(b.Min.Y, int(math.Round(float64(r.Y))))
	x1 := min(b.Max.X, x0+w)
	y1 := min(b.Max.Y, y0+h)
	out := make([]byte, 0, max(0, (x1-x0)*(y1-y0)*4))
	for y := y0; y < y1; y++ {
		off := img.PixOffset(x0, y)
		out = append(out, img.Pix[off:off+(x1-x0)*4]...)
	}
	return out
}

func findButtonByPrefix(tt *ui.Tester, prefix string) (ui.AccessInfo, bool) {
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && strings.HasPrefix(a.Name, prefix) {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

func assertInactiveKeepsPixels(t *testing.T, tt *ui.Tester, name string, bounds ui.Rect) []byte {
	t.Helper()
	tt.SetWindowActive(true)
	active := cropRectRGBA(tt.Image(), bounds)
	tt.SetWindowActive(false)
	inactive := cropRectRGBA(tt.Image(), bounds)
	if len(active) == 0 || !bytes.Equal(inactive, active) {
		t.Fatalf("窗口失焦后 %s 未保持原强调色，渲染结果与激活态不一致", name)
	}
	return active
}

func findAccessBoundsContaining(tt *ui.Tester, substr string) (ui.Rect, bool) {
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Name, substr) && a.Bounds.W > 0 && a.Bounds.H > 0 {
			return a.Bounds, true
		}
	}
	return ui.Rect{}, false
}

// 桌面 GUI 黑盒回归测试：窗口失焦时保持原强调色，亮暗双模式下占用圆环与主按钮均不透明消失。
func TestGUIHeadlessContextRingInactiveWindowE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEUsageText(w, "已记录高占用回复", 32000)
	}))
	t.Cleanup(server.Close)
	_, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)

	var initRing, usedRing ui.AccessInfo
	waitForUI(t, tt, "输入框与占用圆环就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		var ringOK bool
		initRing, ringOK = findButtonByPrefix(tt, "上下文已用 ")
		return ok && ringOK
	})
	initPixels := cropRectRGBA(tt.Image(), initRing.Bounds)

	sendComposerPrompt(t, tt, "检查上下文占用")
	waitForUI(t, tt, "上下文占用更新为半满", func() bool {
		a, ok := findButtonByPrefix(tt, "上下文已用 ")
		if ok && a.Name != initRing.Name {
			usedRing = a
			return true
		}
		return false
	})
	lightActive := assertInactiveKeepsPixels(t, tt, "亮色圆环("+usedRing.Name+")", usedRing.Bounds)
	if len(lightActive) != len(initPixels) || bytes.Equal(lightActive, initPixels) {
		t.Fatalf("占用圆环（%s）未相对初始态（%s）绘制新增弧段", usedRing.Name, initRing.Name)
	}

	if err := tt.Focus(composerPlaceholder); err != nil {
		t.Fatalf("聚焦输入框失败：%v", err)
	}
	tt.Type("验证主按钮失焦态")
	tt.Frame()
	sendBtn, ok := tt.AccessByRole(ui.RoleButton, "发送")
	if !ok {
		t.Fatal("未找到发送按钮")
	}
	assertInactiveKeepsPixels(t, tt, "亮色发送按钮", sendBtn.Bounds)

	tt.SetDark(true)
	darkActive := assertInactiveKeepsPixels(t, tt, "暗色圆环("+usedRing.Name+")", usedRing.Bounds)
	if bytes.Equal(darkActive, lightActive) {
		t.Fatalf("切换暗色模式后占用圆环（%s）未随主题更新", usedRing.Name)
	}
	assertInactiveKeepsPixels(t, tt, "暗色发送按钮", sendBtn.Bounds)
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒端到端测试：切换配色热更新已挂载 Markdown 代码块高亮，切换亮暗同步刷新编辑器。
func TestGUIHeadlessThemeHotSwitchE2E(t *testing.T) {
	mdReply := "示例代码：\n```go\npackage demo\nfunc answer() string { return \"ok\" }\n```"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEUsageText(w, mdReply, 32000)
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	initGUIGitRepo(t, homeDir)
	app, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "界面就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	// apple 与 raycast 亮色的画布(#FFFFFF)和正文(#000000)完全一致，仅语法 token 色不同，
	// 确保断言真正校验 Markdown 代码块高亮色热更新而非背景色变化。
	app.SetPalette("apple")
	tt.Frame()
	sendComposerPrompt(t, tt, "展示代码块")
	var codeRect ui.Rect
	waitForUI(t, tt, "Markdown 代码块渲染完成", func() bool {
		var ok bool
		codeRect, ok = findAccessBoundsContaining(tt, `return "ok"`)
		return ok && tt.HasText("示例代码：")
	})
	appleCodePix := cropRectRGBA(tt.Image(), codeRect)

	app.SetPalette("raycast")
	tt.Frame()
	raycastCodePix := cropRectRGBA(tt.Image(), codeRect)
	if len(raycastCodePix) != len(appleCodePix) || bytes.Equal(raycastCodePix, appleCodePix) {
		t.Fatal("切换配色后已挂载 Markdown 代码块高亮色未随新配色更新")
	}

	// 打开文件编辑器，验证亮暗切换即时热更新且无响应式健康告警。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "文件检查器列出 tracked.go", func() bool { return tt.HasText("tracked.go") })
	if err := tt.Click("tracked.go"); err != nil {
		t.Fatalf("点击 tracked.go 失败：%v", err)
	}
	waitForUI(t, tt, "源码编辑器就绪", func() bool {
		return tt.HasText("tracked.go") && !tt.HasText("正在读取")
	})
	editorRect := ui.Rect{X: 820, Y: 120, W: 360, H: 400}
	lightEdPix := cropRectRGBA(tt.Image(), editorRect)
	tt.SetDark(true)
	darkEdPix := cropRectRGBA(tt.Image(), editorRect)
	if bytes.Equal(darkEdPix, lightEdPix) {
		t.Fatal("切换暗色模式后已打开的源码编辑器未随之更新")
	}
	assertUIReactiveHealth(t, tt)
}

type scrolledAnchor struct {
	firstItem string
	firstY    float32
	item      string
	itemY     float32
}

func scrollTreeDown(t *testing.T, tt *ui.Tester, firstItem string, total int) scrolledAnchor {
	t.Helper()
	firstRect, ok := tt.Find(firstItem)
	if !ok {
		t.Fatalf("未找到首项 %s", firstItem)
	}
	pt := ui.Point{X: firstRect.X + firstRect.W/2, Y: firstRect.Y + 40}
	tt.Scroll(pt, 0, 600)
	tt.Frame()
	if afterFirst, ok := tt.Find(firstItem); ok && afterFirst.Y > firstRect.Y-100 {
		t.Fatalf("向下滚动后首项 %s 仍在原位置附近（%.1f -> %.1f）", firstItem, firstRect.Y, afterFirst.Y)
	}
	for i := total - 1; i >= 0; i-- {
		name := fmt.Sprintf("file-%02d.txt", i)
		if r, ok := tt.Find(name); ok && r.H > 0 && r.Y >= firstRect.Y && r.Y <= firstRect.Y+400 {
			return scrolledAnchor{
				firstItem: firstItem,
				firstY:    firstRect.Y,
				item:      name,
				itemY:     r.Y,
			}
		}
	}
	t.Fatalf("滚动后未在可视区内找到任何 file-XX.txt 项，当前文本：%q", tt.Texts())
	return scrolledAnchor{}
}

func assertItemPreserved(t *testing.T, tt *ui.Tester, scene string, want scrolledAnchor) {
	t.Helper()
	if curFirst, ok := tt.Find(want.firstItem); ok && curFirst.Y > want.firstY-100 {
		t.Fatalf("%s：首项 %s 回到顶部（%.1f，原顶 %.1f），滚动位置未保留",
			scene, want.firstItem, curFirst.Y, want.firstY)
	}
	got, ok := tt.Find(want.item)
	if !ok {
		t.Fatalf("%s：原可视项 %s 未恢复显示，当前文本：%q", scene, want.item, tt.Texts())
	}
	if math.Abs(float64(got.Y-want.itemY)) > 2 {
		t.Fatalf("%s：%s 纵坐标为 %.1f，期望接近 %.1f", scene, want.item, got.Y, want.itemY)
	}
}

func seedChangedFiles(t *testing.T, dir string, count int) {
	t.Helper()
	initGUIGitRepo(t, dir)
	for i := range count {
		p := filepath.Join(dir, fmt.Sprintf("file-%02d.txt", i))
		if err := os.WriteFile(p, []byte("v1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runGUIGit(t, dir, "add", ".")
	runGUIGit(t, dir, "commit", "-m", "add files")
	for i := range count {
		p := filepath.Join(dir, fmt.Sprintf("file-%02d.txt", i))
		if err := os.WriteFile(p, []byte("v2\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func toggleFlatChanges(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("视图选项"); err != nil {
		t.Fatalf("打开视图选项失败：%v", err)
	}
	waitForUI(t, tt, "视图选项菜单展开", func() bool { return tt.HasText("平铺文件列表") })
	if err := tt.Click("平铺文件列表"); err != nil {
		t.Fatalf("切换平铺文件列表失败：%v", err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
}

// 桌面 GUI 黑盒回归测试：检查器页签切换、收起重开、树形/平铺切换与筛选往返均保留文件树滚动位置。
func TestGUIHeadlessInspectorTreeScrollPreservedE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEUsageText(w, "ok", 100)
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	const fileCount = 60
	seedChangedFiles(t, homeDir, fileCount)

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "界面与仓库就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	// 1. 文件树与更改树分别滚动，验证切页签往返各自保留位置。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "文件树加载完成", func() bool { return tt.HasText("file-00.txt") })
	filesAnchor := scrollTreeDown(t, tt, "file-00.txt", fileCount)

	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "更改树加载完成", func() bool {
		return tt.HasText("审阅范围：未提交") && tt.HasText("file-00.txt")
	})
	changesAnchor := scrollTreeDown(t, tt, "file-00.txt", fileCount)

	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "切回文件面板", func() bool { _, ok := tt.Find("筛选文件"); return ok })
	assertItemPreserved(t, tt, "切回文件面板", filesAnchor)

	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "切回更改面板", func() bool { return tt.HasText("审阅范围：未提交") })
	assertItemPreserved(t, tt, "切回更改面板", changesAnchor)

	// 2. 更改平铺列表滚动后切页签往返保留，切回树形仍保留树形位置。
	toggleFlatChanges(t, tt)
	waitForUI(t, tt, "更改平铺列表加载", func() bool { return tt.HasText("file-00.txt") })
	flatAnchor := scrollTreeDown(t, tt, "file-00.txt", fileCount)

	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "再次切到文件面板", func() bool { _, ok := tt.Find("筛选文件"); return ok })
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "切回更改平铺列表", func() bool { return tt.HasText("审阅范围：未提交") })
	assertItemPreserved(t, tt, "切回更改平铺列表", flatAnchor)

	toggleFlatChanges(t, tt)
	assertItemPreserved(t, tt, "平铺切回树形更改列表", changesAnchor)

	// 3. 收起检查器（等待退场动画卸载）再重开文件面板，滚动位置仍保留。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	for range 20 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}
	if tt.HasText("审阅范围：未提交") {
		t.Fatal("收起检查器后更改面板仍未卸载")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "重开文件面板", func() bool { _, ok := tt.Find("筛选文件"); return ok })
	assertItemPreserved(t, tt, "收起后重开文件面板", filesAnchor)

	// 4. 文件筛选结果跨页签保留位置，清空回到文件树保留树位置，再次筛选回到顶部。
	if err := tt.Focus("筛选文件"); err != nil {
		t.Fatalf("聚焦筛选文件输入框失败：%v", err)
	}
	tt.Type("file-")
	waitForUI(t, tt, "筛选列表加载完成", func() bool { return tt.HasText("file-00.txt") })
	filterAnchor := scrollTreeDown(t, tt, "file-00.txt", fileCount)

	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "筛选期间切到更改面板", func() bool { return tt.HasText("审阅范围：未提交") })
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "切回文件筛选列表", func() bool { _, ok := tt.Find("筛选文件"); return ok })
	assertItemPreserved(t, tt, "切回文件筛选列表", filterAnchor)

	if err := tt.Focus("筛选文件"); err != nil {
		t.Fatalf("再次聚焦筛选文件输入框失败：%v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	assertItemPreserved(t, tt, "清空筛选回到文件树", filesAnchor)

	tt.Type("file-")
	waitForUI(t, tt, "重新输入筛选词后结果就绪", func() bool { return tt.HasText("file-00.txt") })
	topRect, ok := tt.Find("file-00.txt")
	if !ok || math.Abs(float64(topRect.Y-filterAnchor.firstY)) > 2 {
		t.Fatalf("重新输入筛选词后未回到顶部：got %.1f (%v)，期望接近 %.1f",
			topRect.Y, ok, filterAnchor.firstY)
	}
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒端到端测试：原生 DiffState.IgnoreWhitespace 忽略空白差异切换、纯空白无差异卡片与一键回切。
func TestGUIHeadlessDiffIgnoreWhitespaceE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "ok")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	runGUIGit(t, homeDir, "init", "-b", "main")
	if err := os.WriteFile(
		filepath.Join(homeDir, ".gitignore"), []byte(".atlas/\n"), 0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "a_ws.txt"),
		[]byte("alpha = 1\nbeta = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "b_code.txt"),
		[]byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "c_ws_only.txt"),
		[]byte("foo = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGUIGit(t, homeDir, "add", ".")
	runGUIGit(t, homeDir, "commit", "-m", "初始提交")
	if err := os.WriteFile(filepath.Join(homeDir, "a_ws.txt"),
		[]byte("  alpha  =  1\n\tbeta = 2  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "b_code.txt"),
		[]byte("  line1\n  line2 changed\n  line3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "c_ws_only.txt"),
		[]byte("  foo  =  1  \n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "输入框就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "更改面板载入纯空白改动文件", func() bool {
		return tt.HasText("a_ws.txt") && tt.HasText("下一处改动 (⌥↓)")
	})
	if err := tt.Click("扩展面板"); err != nil {
		t.Fatalf("扩展更改面板失败：%v", err)
	}
	waitForUI(t, tt, "宽视图展示 a_ws.txt 的 2 行空白增删统计", func() bool {
		return tt.HasText("+2") && tt.HasText("−2") && !tt.HasText("忽略空白后无内容差异")
	})

	// 1. 开启「忽略空白差异」，纯空白文件立即显示无差异提示卡片。
	if err := tt.Click("视图选项"); err != nil {
		t.Fatalf("打开视图选项菜单失败：%v", err)
	}
	waitForUI(t, tt, "视图选项菜单出现忽略空白差异", func() bool {
		return tt.HasText("忽略空白差异")
	})
	if err := tt.Click("忽略空白差异"); err != nil {
		t.Fatalf("开启忽略空白差异失败：%v", err)
	}
	tt.Key(0, ui.KeyEscape)
	waitForUI(t, tt, "纯空白文件展示忽略空白后无内容差异卡片", func() bool {
		return tt.HasText("忽略空白后无内容差异") && tt.HasText("显示空白差异")
	})

	// 2. 切到既有缩进又有内容修改的 b_code.txt，忽略空白后仅保留 1 处内容改动。
	if err := tt.Click("b_code.txt"); err != nil {
		t.Fatalf("切换到 b_code.txt 失败：%v", err)
	}
	waitForUI(t, tt, "b_code.txt 仅显示 1 行内容增删", func() bool {
		return !tt.HasText("忽略空白后无内容差异") &&
			tt.HasText("+1") && tt.HasText("−1") && tt.HasText("下一处改动 (⌥↓)")
	})

	// 3. 首次在开启忽略空白时点开从未加载过的纯空白文件 c_ws_only.txt，不应卡在「正在比较…」。
	if err := tt.Click("c_ws_only.txt"); err != nil {
		t.Fatalf("切换到 c_ws_only.txt 失败：%v", err)
	}
	waitForUI(t, tt, "首次打开纯空白文件展示无差异卡片且不卡在正在比较", func() bool {
		return tt.HasText("忽略空白后无内容差异") && tt.HasText("显示空白差异") &&
			!tt.HasText("正在比较…")
	})

	// 4. 切回此前已挂载过的 a_ws.txt（无差异卡片态），按 ⌘F 不应激活隐藏查找条，按 ⌘L 不应误触发引用提示。
	if err := tt.Click("a_ws.txt"); err != nil {
		t.Fatalf("切回 a_ws.txt 失败：%v", err)
	}
	waitForUI(t, tt, "切回 a_ws.txt 展示无差异卡片", func() bool {
		return tt.HasText("忽略空白后无内容差异") && tt.HasText("显示空白差异")
	})
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if tt.HasText("请先点击或拖选代码行号") {
		t.Fatal("无差异卡片态按 ⌘L 不应触发差异引用")
	}
	if err := tt.Click("显示空白差异"); err != nil {
		t.Fatalf("点击显示空白差异失败：%v", err)
	}
	waitForUI(t, tt, "关闭忽略空白后恢复 a_ws.txt 差异统计", func() bool {
		return !tt.HasText("忽略空白后无内容差异") && tt.HasText("+2") && tt.HasText("−2")
	})
	if _, findOpen := tt.Find("查找"); findOpen {
		t.Fatal("无差异卡片态按 ⌘F 不应激活已卸载 DiffState 的查找条")
	}

	// 5. 切回 c_ws_only.txt 确认同样恢复差异统计且首个改动块正常定位。
	if err := tt.Click("c_ws_only.txt"); err != nil {
		t.Fatalf("切回 c_ws_only.txt 失败：%v", err)
	}
	waitForUI(t, tt, "c_ws_only.txt 恢复 1 行空白差异统计", func() bool {
		return !tt.HasText("忽略空白后无内容差异") && !tt.HasText("正在比较…") &&
			tt.HasText("+1") && tt.HasText("−1")
	})
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒端到端测试：Markdown 文件预览标题目录浮层（含无标题隐藏与源码切换）及合并冲突展示。
func TestGUIHeadlessMarkdownTOCAndConflictDiffE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "ok")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	runGUIGit(t, homeDir, "init", "-b", "main")
	if err := os.WriteFile(
		filepath.Join(homeDir, ".gitignore"), []byte(".atlas/\n"), 0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "conflict.txt"),
		[]byte("base line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGUIGit(t, homeDir, "add", ".")
	runGUIGit(t, homeDir, "commit", "-m", "初始提交")

	runGUIGit(t, homeDir, "switch", "-c", "other")
	if err := os.WriteFile(filepath.Join(homeDir, "conflict.txt"),
		[]byte("other branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGUIGit(t, homeDir, "add", "conflict.txt")
	runGUIGit(t, homeDir, "commit", "-m", "分支修改")

	runGUIGit(t, homeDir, "switch", "main")
	if err := os.WriteFile(filepath.Join(homeDir, "conflict.txt"),
		[]byte("main branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGUIGit(t, homeDir, "add", "conflict.txt")
	runGUIGit(t, homeDir, "commit", "-m", "主分支修改")
	// 制造真实 Git 合并冲突（git merge 返回非零退出码属预期）。
	mergeCmd := exec.CommandContext(t.Context(), "git", "-C", homeDir, "merge", "other")
	mergeCmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Atlas Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Atlas Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	_ = mergeCmd.Run()

	if err := os.WriteFile(filepath.Join(homeDir, "plain.md"),
		[]byte("只有正文段落，没有任何标题。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var guideBuf strings.Builder
	guideBuf.WriteString("<a id=\"lead\"></a>\n\n# 文档总览\n\n")
	guideBuf.WriteString("导语内容，见[直达架构](#arch)。\n\n## \n\n## 架构说明<a id=\"arch\"></a>\n\n")
	guideBuf.WriteString(strings.Repeat("正文行填充。\n\n", 18))
	for i := 1; i <= 26; i++ {
		fmt.Fprintf(&guideBuf, "##### 第 %02d 节超长标题用于验证横向截断与缩进上限不溢出窄面板\n\n小节正文。\n\n", i)
	}
	guideBuf.WriteString("### 实现细节\n\n细节说明。\n\n## 结语部分\n\n收尾内容。\n")
	if err := os.WriteFile(
		filepath.Join(homeDir, "guide.md"), []byte(guideBuf.String()), 0o644,
	); err != nil {
		t.Fatal(err)
	}

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "输入框就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("main")
	})

	// 1. 打开文件面板，先点无标题 Markdown，不应出现左缘目录轨道。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "文件树列出 Markdown 文件", func() bool {
		return tt.HasText("plain.md") && tt.HasText("guide.md")
	})
	if err := tt.Click("plain.md"); err != nil {
		t.Fatalf("打开 plain.md 失败：%v", err)
	}
	waitForUI(t, tt, "plain.md 渲染预览完成", func() bool {
		return tt.HasText("只有正文段落，没有任何标题。")
	})
	if _, ok := tt.AccessNamed("文档目录"); ok {
		t.Fatal("无标题 Markdown 预览不应显示文档目录轨道")
	}

	// 2. 切到有超长目录的 guide.md，验证左缘刻度轨道定位、悬停向右展开、当前章节随滚动更新及超长保护。
	if err := tt.Click("guide.md"); err != nil {
		t.Fatalf("打开 guide.md 失败：%v", err)
	}
	waitForUI(t, tt, "guide.md 显示文档目录刻度轨道", func() bool {
		_, ok := tt.AccessNamed("文档目录")
		return ok
	})
	for _, s := range tt.Texts() {
		if strings.Contains(s, `id="arch"`) || strings.Contains(s, `id="lead"`) {
			t.Fatalf("Markdown 预览不应显示原始 HTML 锚点标签：%q", s)
		}
	}
	rail, ok := tt.AccessNamed("文档目录")
	if !ok {
		t.Fatal("未找到文档目录轨道")
	}
	if rail.Bounds.H <= 0 || rail.Bounds.Y+rail.Bounds.H > 780 {
		t.Fatalf("超长目录刻度轨道高度异常：%+v", rail.Bounds)
	}
	if err := tt.Hover("文档目录"); err != nil {
		t.Fatalf("悬停文档目录轨道失败：%v", err)
	}
	waitForUI(t, tt, "悬停刻度轨道在右侧展开目录卡片且首节高亮", func() bool {
		curRail, ok0 := tt.AccessNamed("文档目录")
		topItem, ok1 := tt.AccessByRole(ui.RoleButton, "文档总览")
		_, ok2 := tt.AccessByRole(ui.RoleButton, "架构说明")
		return ok0 && ok1 && ok2 && topItem.Selected &&
			topItem.Bounds.X >= curRail.Bounds.X+curRail.Bounds.W
	})
	// 点击卡片内可见的「架构说明」跳转，当前高亮章节应随滚动从「文档总览」切换为「架构说明」且卡片保持展开。
	secItem, ok := tt.AccessByRole(ui.RoleButton, "架构说明")
	if !ok {
		t.Fatal("未找到目录卡片中的「架构说明」按钮")
	}
	tt.ClickAt(ui.Point{
		X: secItem.Bounds.X + secItem.Bounds.W/2,
		Y: secItem.Bounds.Y + secItem.Bounds.H/2,
	})
	waitForUI(t, tt, "跳转后当前高亮章节随滚动更新为架构说明", func() bool {
		curSec, ok1 := tt.AccessByRole(ui.RoleButton, "架构说明")
		curTop, ok2 := tt.AccessByRole(ui.RoleButton, "文档总览")
		return ok1 && ok2 && curSec.Selected && !curTop.Selected
	})
	// 将目录卡片滚到底部并点击文末倒数第二节「实现细节」，其选中态不应被文末「结语部分」抢占。
	tt.Scroll(
		ui.Point{X: secItem.Bounds.X + secItem.Bounds.W/2, Y: secItem.Bounds.Y + 40},
		0, 2000,
	)
	tt.Frame()
	detailItem, ok := tt.AccessByRole(ui.RoleButton, "实现细节")
	if !ok {
		t.Fatal("未找到目录卡片中的「实现细节」按钮")
	}
	tt.ClickAt(ui.Point{
		X: detailItem.Bounds.X + detailItem.Bounds.W/2,
		Y: detailItem.Bounds.Y + detailItem.Bounds.H/2,
	})
	waitForUI(t, tt, "点击文末倒数第二节后保持高亮实现细节而不被结语部分抢占", func() bool {
		curDetail, ok1 := tt.AccessByRole(ui.RoleButton, "实现细节")
		curEnd, ok2 := tt.AccessByRole(ui.RoleButton, "结语部分")
		return ok1 && ok2 && curDetail.Selected && !curEnd.Selected
	})
	// 再连续推进数帧确认不会被 AfterFrame 末节兜底覆盖。
	for range 4 {
		tt.Frame()
	}
	if curDetail, ok := tt.AccessByRole(ui.RoleButton, "实现细节"); !ok || !curDetail.Selected {
		t.Fatalf("点击文末倒数第二节后选中态被抢占：%+v", curDetail)
	}
	// 先移出收起目录卡片，再在正文区向上滚回顶部，应自动解除点击锁定并恢复高亮「文档总览」。
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	waitForUI(t, tt, "指针移出目录区域后卡片淡出收起", func() bool {
		_, open := tt.AccessByRole(ui.RoleButton, "架构说明")
		return !open
	})
	tt.Scroll(ui.Point{X: rail.Bounds.X + 80, Y: rail.Bounds.Y}, 0, -5000)
	if err := tt.Hover("文档目录"); err != nil {
		t.Fatalf("再次悬停文档目录轨道失败：%v", err)
	}
	waitForUI(t, tt, "滚回顶部后目录高亮自动恢复为文档总览", func() bool {
		curTop, ok := tt.AccessByRole(ui.RoleButton, "文档总览")
		return ok && curTop.Selected
	})
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	waitForUI(t, tt, "再次移出后目录卡片收起", func() bool {
		_, open := tt.AccessByRole(ui.RoleButton, "架构说明")
		return !open
	})
	// 点击导语中的 HTML 锚点链接 #arch，应滚动到「架构说明」并同步目录高亮。
	if err := tt.Click("直达架构"); err != nil {
		t.Fatalf("点击 HTML 锚点链接失败：%v", err)
	}
	if err := tt.Hover("文档目录"); err != nil {
		t.Fatalf("点击锚点后悬停文档目录轨道失败：%v", err)
	}
	waitForUI(t, tt, "点击 #arch 锚点链接后目录高亮切换为架构说明", func() bool {
		curSec, ok1 := tt.AccessByRole(ui.RoleButton, "架构说明")
		curTop, ok2 := tt.AccessByRole(ui.RoleButton, "文档总览")
		return ok1 && ok2 && curSec.Selected && !curTop.Selected
	})
	tt.MoveTo(ui.Point{X: 10, Y: 10})
	waitForUI(t, tt, "移出后目录卡片再次收起", func() bool {
		_, open := tt.AccessByRole(ui.RoleButton, "架构说明")
		return !open
	})

	// 3. 切到源码视图后目录轨道隐藏，切回预览后恢复。
	if err := tt.Click("查看源码"); err != nil {
		t.Fatalf("切换源码视图失败：%v", err)
	}
	waitForUI(t, tt, "源码视图隐藏文档目录轨道", func() bool {
		_, ok := tt.AccessNamed("文档目录")
		return !ok
	})
	if err := tt.Click("预览"); err != nil {
		t.Fatalf("切回预览视图失败：%v", err)
	}
	waitForUI(t, tt, "切回预览后恢复文档目录轨道", func() bool {
		_, ok := tt.AccessNamed("文档目录")
		return ok
	})

	// 4. 切到更改面板查看真实合并冲突文件，确认正常渲染无告警。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	waitForUI(t, tt, "更改面板载入冲突文件", func() bool {
		return tt.HasText("conflict.txt") && tt.HasText("!") && tt.HasText("下一处改动 (⌥↓)")
	})
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒端到端测试：空闲终端直接关闭，运行中终端先弹确认框（取消保留、确认关闭）。
func TestGUIHeadlessTerminalCloseConfirmE2E(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX printf/sleep 终端交互测试仅在 Unix 平台运行")
	}
	origCache, origCacheErr := os.UserCacheDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "ok")
	}))
	t.Cleanup(server.Close)

	_, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	// 复用宿主机已缓存的 libghostty 动态库，避免每次测试向临时 HOME 重复下载。
	if origCacheErr == nil && origCache != "" {
		src := filepath.Join(origCache, "mygo", "natives")
		if _, err := os.Stat(src); err == nil {
			if newCache, err := os.UserCacheDir(); err == nil && newCache != origCache {
				dstDir := filepath.Join(newCache, "mygo")
				if err := os.MkdirAll(dstDir, 0o755); err == nil {
					_ = os.Symlink(src, filepath.Join(dstDir, "natives"))
				}
			}
		}
	}

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "输入框就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok
	})

	// 1. 打开终端面板，空闲状态下点击「关闭终端」直接关闭，不弹确认框。
	tt.Key(ui.Ctrl, ui.KeyBackquote)
	waitForUI(t, tt, "空闲终端标签就绪", func() bool {
		return tt.HasText("关闭终端") && tt.HasText("Terminal")
	})
	if err := tt.Click("关闭终端"); err != nil {
		t.Fatalf("关闭空闲终端失败：%v", err)
	}
	waitForUI(t, tt, "空闲终端直接关闭并收起面板", func() bool {
		return !tt.HasText("关闭终端") && !tt.HasText("关闭正在运行的终端？")
	})

	// 2. 重开终端并执行前台阻塞命令（先发 OSC 133 C 再发 OSC 0 标题作为同步点）。
	tt.Key(ui.Ctrl, ui.KeyBackquote)
	waitForUI(t, tt, "新终端标签就绪", func() bool {
		return tt.HasText("关闭终端") && tt.HasText("Terminal")
	})
	tt.Type("printf '\\033]133;C\\007\\033]0;RUNNING_CMD\\007' && sleep 30")
	tt.Key(0, ui.KeyEnter)
	waitForUI(t, tt, "终端命令开始运行并更新标题", func() bool {
		return tt.HasText("RUNNING_CMD")
	})

	// 3. 点击关闭按钮，弹出确认框；点取消后终端保持运行。
	if err := tt.Click("关闭终端"); err != nil {
		t.Fatalf("点击运行中终端关闭按钮失败：%v", err)
	}
	waitForUI(t, tt, "弹出关闭运行中终端确认框", func() bool {
		return tt.HasText("关闭正在运行的终端？") &&
			tt.HasText("该终端仍有命令正在运行，关闭将中断当前进程")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消失败：%v", err)
	}
	waitForUI(t, tt, "取消后确认框收起且终端继续运行", func() bool {
		return !tt.HasText("关闭正在运行的终端？") && tt.HasText("RUNNING_CMD")
	})

	// 4. 再次点击关闭按钮并确认关闭，终端结束并收起面板。
	if err := tt.Click("关闭终端"); err != nil {
		t.Fatalf("再次点击运行中终端关闭按钮失败：%v", err)
	}
	waitForUI(t, tt, "再次弹出关闭运行中终端确认框", func() bool {
		return tt.HasText("关闭正在运行的终端？")
	})
	confirmBtn, ok := tt.AccessByRole(ui.RoleButton, "关闭终端")
	if !ok {
		t.Fatal("未找到确认对话框中的「关闭终端」按钮")
	}
	tt.ClickAt(ui.Point{
		X: confirmBtn.Bounds.X + confirmBtn.Bounds.W/2,
		Y: confirmBtn.Bounds.Y + confirmBtn.Bounds.H/2,
	})
	waitForUI(t, tt, "确认后关闭运行中终端并收起面板", func() bool {
		return !tt.HasText("关闭终端") && !tt.HasText("关闭正在运行的终端？")
	})
	assertUIReactiveHealth(t, tt)
}

// TestE2ERemoteAccessSettings 验证桌面设置页开启加密远程访问、展示 TLS 指纹与配对二维码、
// 接受真实配对与鉴权建连、点击撤销即时踢下线以及关闭服务的全流程。
func TestE2ERemoteAccessSettings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	_, atlasDir, dbPath := setupGUIEnv(t, srv.URL)

	// 预先分配一个空闲端口写入 gui.json，避免与本机可能运行的 Atlas 进程冲突。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	guiPrefs := fmt.Sprintf(`{"remote":{"port":%d}}`, port)
	if err := os.WriteFile(filepath.Join(atlasDir, "gui.json"), []byte(guiPrefs), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	remoteAuth, err := ws.OpenAuthStore(atlasDir)
	if err != nil {
		t.Fatal(err)
	}
	remote := ws.NewServer(h.Connect, ws.ServerOptions{
		CertDir: atlasDir,
		Auth:    remoteAuth,
	})
	app := desktop.New(h.Connect)
	app.AttachRemote(remote)

	tt := ui.NewTester(app.SettingsView(), 820, 760)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = remote.Close(ctx)
		_ = h.Close(ctx)
		_ = c.Close(ctx)
	})
	tt.Frame()

	waitForUI(t, tt, "设置侧栏展示独立远程连接分类", func() bool {
		return tt.HasText("远程连接") && !tt.HasText("开启远程连接")
	})
	if err := tt.Click("远程连接"); err != nil {
		t.Fatalf("切换至远程连接设置分类失败：%v", err)
	}
	waitForUI(t, tt, "远程连接设置页未开启时仅显示开关", func() bool {
		return tt.HasText("开启远程连接") && !tt.HasText("高级设置") &&
			!tt.HasText("监听范围") && !tt.HasText("TLS 证书指纹（SHA-256）")
	})

	// 1. 开启远程连接开关，服务端以 TLS 启动监听局域网并展示配对入口与折叠的高级设置。
	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "开启远程连接")
	if !ok {
		t.Fatal("未找到「开启远程连接」开关")
	}
	tt.ClickAt(ui.Point{
		X: toggle.Bounds.X + toggle.Bounds.W/2,
		Y: toggle.Bounds.Y + toggle.Bounds.H/2,
	})
	localURL := "wss://127.0.0.1:" + strconv.Itoa(port) + ws.Path
	waitForUI(t, tt, "远程服务端以 TLS 启动并展示配对按钮与高级设置", func() bool {
		st := remote.Status()
		return st.Running && st.TLS && st.Fingerprint != "" && len(st.URLs) > 0 &&
			tt.HasText("配对新设备") && tt.HasText("高级设置") &&
			tt.HasText("已开启，等待设备连接") &&
			!tt.HasText("TLS 证书指纹（SHA-256）")
	})
	primaryURL := remote.Status().URLs[0]

	// 展开高级设置，验证展示端口、连接地址与 TLS 证书指纹。
	if err := tt.Click("高级设置"); err != nil {
		t.Fatalf("展开远程连接高级设置失败：%v", err)
	}
	waitForUI(t, tt, "高级设置展开展示连接地址与证书指纹", func() bool {
		return tt.HasText("监听端口") && tt.HasText(primaryURL) &&
			tt.HasText("TLS 证书指纹（SHA-256）")
	})

	// 2. 点击「配对新设备」，验证二维码、配对地址下拉及添加/移除 frp 自定义地址流程。
	if err := tt.Click("配对新设备"); err != nil {
		t.Fatalf("点击配对新设备失败：%v", err)
	}
	waitForUI(t, tt, "展示配对二维码、配对地址下拉与复制按钮", func() bool {
		_, hasQR := tt.AccessByRole(ui.RoleImage, "远程配对二维码")
		_, hasPicker := tt.AccessByRole(ui.RoleButton, "配对地址")
		return hasQR && hasPicker && tt.HasText("复制配对码")
	})
	if err := tt.Click("配对地址"); err != nil {
		t.Fatalf("打开配对地址下拉失败：%v", err)
	}
	waitForUI(t, tt, "地址菜单展示添加自定义地址入口", func() bool {
		return tt.HasText("添加自定义地址…")
	})
	if err := tt.Click("添加自定义地址…"); err != nil {
		t.Fatalf("打开添加自定义地址弹窗失败：%v", err)
	}
	waitForUI(t, tt, "弹出添加自定义地址模态框", func() bool {
		return tt.HasText("添加自定义地址") && tt.HasText("添加")
	})
	tt.Type("ws://frp.example.com:19527")
	tt.Key(0, ui.KeyEnter)
	waitForUI(t, tt, "明文地址展示加密连接报错", func() bool {
		return tt.HasText("自定义地址必须使用 wss:// 加密连接")
	})
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("frp.example.com:19527")
	if err := tt.Click("添加"); err != nil {
		t.Fatalf("添加 frp 自定义地址失败：%v", err)
	}
	waitForUI(t, tt, "添加自定义地址后立即切换并同步高级设置地址", func() bool {
		return !tt.HasText("添加自定义地址") &&
			tt.HasText("frp.example.com:19527") &&
			tt.HasText("wss://frp.example.com:19527/ws")
	})
	savedPrefs, err := os.ReadFile(filepath.Join(atlasDir, "gui.json"))
	if err != nil || !strings.Contains(string(savedPrefs), "wss://frp.example.com:19527/ws") {
		t.Fatalf("自定义地址未持久化至 gui.json：%v / %s", err, string(savedPrefs))
	}
	if err := tt.Click("配对地址"); err != nil {
		t.Fatalf("再次打开配对地址下拉失败：%v", err)
	}
	waitForUI(t, tt, "地址下拉展示自定义地址移除按钮", func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "移除自定义地址 frp.example.com:19527")
		return ok
	})
	if err := tt.Click("移除自定义地址 frp.example.com:19527"); err != nil {
		t.Fatalf("点击移除自定义地址失败：%v", err)
	}
	waitForUI(t, tt, "移除自定义地址后回退为本机主地址", func() bool {
		return tt.HasText(primaryURL) && !tt.HasText("wss://frp.example.com:19527/ws")
	})
	tt.Key(0, ui.KeyEscape)

	// 用真实客户端携带完整设备信息完成配对与建连。
	pairing, active := remoteAuth.ActivePairing()
	if !active {
		t.Fatal("期望生成有效配对码")
	}
	fp := remote.Status().Fingerprint
	devInfo := ws.DeviceInfo{
		Name:       "iPhone 16 Pro",
		Platform:   "iOS",
		Model:      "iPhone 16 Pro",
		OSVersion:  "18.2",
		AppVersion: "2612.28.1",
	}
	pairResp, err := ws.PairDevice(t.Context(), localURL, fp, pairing.Code, devInfo)
	if err != nil {
		t.Fatalf("远端配对失败：%v", err)
	}
	waitForUI(t, tt, "已配对设备列表展示设备名与系统版本", func() bool {
		return tt.HasText("iPhone 16 Pro") && tt.HasText("iOS 18.2") && tt.HasText("撤销…")
	})

	cli, err := ws.Dial(t.Context(), localURL, nil, ws.ClientOptions{
		Fingerprint: fp,
		Token:       pairResp.Token,
		Device:      devInfo,
	})
	if err != nil {
		t.Fatalf("鉴权客户端连入失败: %v", err)
	}
	waitForUI(t, tt, "界面更新在线设备数与连接 IP 及断开入口", func() bool {
		return tt.HasText("已开启，当前在线 1 台设备") &&
			tt.HasText("127.0.0.1") && tt.HasText("Atlas 2612.28.1") && tt.HasText("断开")
	})

	// 3. 重命名设备：保存后显示自定义名称，副标题保留原始机型信息。
	if err := tt.Click("重命名设备…"); err != nil {
		t.Fatalf("打开重命名设备弹窗失败：%v", err)
	}
	waitForUI(t, tt, "弹出重命名设备模态框", func() bool {
		return tt.HasText("重命名设备") && tt.HasText("保存")
	})
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("我的主力手机")
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点击保存重命名失败：%v", err)
	}
	waitForUI(t, tt, "设备重命名生效且保留机型摘要", func() bool {
		return !tt.HasText("保存") &&
			tt.HasText("我的主力手机") && tt.HasText("iPhone 16 Pro")
	})

	// 4. 点击「断开」仅断开在线连接（4004）并保留设备授权，客户端可重新连入。
	if err := tt.Click("断开"); err != nil {
		t.Fatalf("点击断开设备失败：%v", err)
	}
	select {
	case <-cli.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("断开后在线客户端未被即时断开")
	}
	if !errors.Is(cli.Err(), ws.ErrDisconnectedByServer) {
		t.Fatalf("单独断开期望 ErrDisconnectedByServer，实际：%v", cli.Err())
	}
	waitForUI(t, tt, "断开后设备转为离线但仍保留在列表", func() bool {
		return tt.HasText("已开启，等待设备连接") &&
			tt.HasText("我的主力手机") && !tt.HasText("断开")
	})

	cli2, err := ws.Dial(t.Context(), localURL, nil, ws.ClientOptions{
		Fingerprint: fp,
		Token:       pairResp.Token,
		Device:      devInfo,
	})
	if err != nil {
		t.Fatalf("断开后再次鉴权连入失败: %v", err)
	}
	waitForUI(t, tt, "重连后恢复在线并保留自定义名称", func() bool {
		return tt.HasText("已开启，当前在线 1 台设备") && tt.HasText("我的主力手机")
	})

	// 5. 点击「撤销…」弹出二次确认框，先取消不撤销，再确认撤销并即时以 4003 踢下线。
	if err := tt.Click("撤销…"); err != nil {
		t.Fatalf("点击撤销设备失败：%v", err)
	}
	waitForUI(t, tt, "弹出点名撤销确认框", func() bool {
		return tt.HasText("撤销「我的主力手机」的授权？") && tt.HasText("撤销授权")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消撤销失败：%v", err)
	}
	waitForUI(t, tt, "取消后保留设备与在线状态", func() bool {
		return !tt.HasText("撤销「我的主力手机」的授权？") && tt.HasText("我的主力手机")
	})

	if err := tt.Click("撤销…"); err != nil {
		t.Fatalf("再次点击撤销设备失败：%v", err)
	}
	waitForUI(t, tt, "再次弹出点名撤销确认框", func() bool {
		return tt.HasText("撤销授权")
	})
	if err := tt.Click("撤销授权"); err != nil {
		t.Fatalf("点击确认撤销授权失败：%v", err)
	}
	select {
	case <-cli2.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("撤销后在线客户端未被即时断开")
	}
	if !errors.Is(cli2.Err(), ws.ErrUnauthorized) {
		t.Fatalf("撤销踢线期望 ErrUnauthorized，实际：%v", cli2.Err())
	}
	waitForUI(t, tt, "撤销后恢复等待连接并清空设备列表", func() bool {
		return tt.HasText("已开启，等待设备连接") && !tt.HasText("我的主力手机")
	})

	// 6. 关闭开关，服务端停止并隐藏高级设置、连接地址与指纹。
	tt.ClickAt(ui.Point{
		X: toggle.Bounds.X + toggle.Bounds.W/2,
		Y: toggle.Bounds.Y + toggle.Bounds.H/2,
	})
	waitForUI(t, tt, "关闭开关后停止监听并隐藏高级设置", func() bool {
		return !remote.Status().Running && !tt.HasText("高级设置") &&
			!tt.HasText(primaryURL) && !tt.HasText("TLS 证书指纹（SHA-256）")
	})
	assertUIReactiveHealth(t, tt)
}

type guiSubBox struct {
	fn func(protocol.Notification)
}

func (b *guiSubBox) Receive(n protocol.Notification) { b.fn(n) }

// 跨连接实时同步测试：同进程内另一连接（模拟移动端）新建会话、发送消息、重命名与删除时，
// 桌面端侧栏应通过 SessionListUpdate 自动刷新，无需手动触发。
func TestGUIHeadlessRemoteSessionListLiveSyncE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "远端消息已回复")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	_, tt, h := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "桌面端初始空白侧栏就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("没有会话")
	})

	doneCh := make(chan struct{}, 1)
	peer := h.Connect(&guiSubBox{fn: func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.RunStateUpdate); ok && !u.Running {
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}
	}})
	created, err := peer.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: homeDir})
	if err != nil {
		t.Fatalf("远端连接新建会话失败：%v", err)
	}
	if _, err := peer.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{{Type: protocol.ContentText, Text: "来自移动端的会话"}},
	}); err != nil {
		t.Fatalf("远端连接发送消息失败：%v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待远端会话完成一轮超时")
	}

	waitForUI(t, tt, "桌面端侧栏自动出现远端新建的会话", func() bool {
		return tt.HasText("来自移动端的会话")
	})

	if err := peer.RenameSession(t.Context(), protocol.RenameSessionRequest{
		SessionID: created.SessionID,
		Title:     "移动端改名后的会话",
	}); err != nil {
		t.Fatalf("远端连接重命名会话失败：%v", err)
	}
	waitForUI(t, tt, "桌面端侧栏自动同步重命名后的标题", func() bool {
		return tt.HasText("移动端改名后的会话")
	})

	if err := peer.DeleteSession(t.Context(), protocol.DeleteSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatalf("远端连接删除会话失败：%v", err)
	}
	waitForUI(t, tt, "桌面端侧栏自动移除远端删除的会话", func() bool {
		return !tt.HasText("移动端改名后的会话") && tt.HasText("没有会话")
	})
	assertUIReactiveHealth(t, tt)
}

// 跨连接运行态指示测试：远端连接（模拟移动端）启动桌面端未打开的会话时，
// 桌面端侧栏应实时展示「运行中」脉动指示并在结束后自动清除。
func TestGUIHeadlessRemoteRunningSessionIndicatorE2E(t *testing.T) {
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
		writeGUISSEText(w, "远端回复完成")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	_, tt, h := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "桌面端初始空白侧栏就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("没有会话")
	})

	doneCh := make(chan struct{}, 4)
	peer := h.Connect(&guiSubBox{fn: func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.RunStateUpdate); ok && !u.Running {
			doneCh <- struct{}{}
		}
	}})
	created, err := peer.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: homeDir})
	if err != nil {
		t.Fatalf("远端新建会话失败：%v", err)
	}

	// 第 1 轮（新建会话）：落库后桌面端侧栏应直接以运行中状态展示。
	enter1, release1 := setHold()
	if _, err := peer.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("移动端远程运行会话")},
	}); err != nil {
		t.Fatalf("远端发送首轮失败：%v", err)
	}
	select {
	case <-enter1:
	case <-time.After(5 * time.Second):
		t.Fatal("等待远端首轮进入模型请求超时")
	}
	waitForUI(t, tt, "桌面端侧栏直接展示远端新建运行中会话", func() bool {
		_, hasRunning := tt.Find("运行中")
		return tt.HasText("移动端远程运行会话") && hasRunning
	})

	release1()
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待远端首轮结束超时")
	}
	waitForUI(t, tt, "首轮结束后桌面端侧栏清除运行中指示", func() bool {
		_, hasRunning := tt.Find("运行中")
		return tt.HasText("移动端远程运行会话") && !hasRunning
	})

	// 第 2 轮（已有未打开会话）：桌面端侧栏应原地亮起运行中指示并在结束后清除。
	enter2, release2 := setHold()
	if _, err := peer.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("第二轮远程运行")},
	}); err != nil {
		t.Fatalf("远端发送第二轮失败：%v", err)
	}
	select {
	case <-enter2:
	case <-time.After(5 * time.Second):
		t.Fatal("等待远端第二轮进入模型请求超时")
	}
	waitForUI(t, tt, "已有未打开会话再次运行时侧栏亮起运行中指示", func() bool {
		_, hasRunning := tt.Find("运行中")
		return hasRunning
	})

	release2()
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待远端第二轮结束超时")
	}
	waitForUI(t, tt, "第二轮结束后侧栏再次清除运行中指示", func() bool {
		_, hasRunning := tt.Find("运行中")
		return !hasRunning
	})
	assertUIReactiveHealth(t, tt)
}

// TestGUIHeadlessMarkdownSelectionQuoteAndLinksE2E 验证 Markdown 选区右键「引用到对话」、
// 页内锚点交回 MyGo 原生滚动、本地文件链接在文件面板打开及不安全协议拦截提示。
func TestGUIHeadlessMarkdownSelectionQuoteAndLinksE2E(t *testing.T) {
	reply := strings.Join([]string{
		"## 目标章节",
		"",
		"重点引用内容",
		"",
		"[跳回章节](#目标章节)",
		"",
		"[查看说明](guide.txt)",
		"",
		"[危险链接](javascript:alert(1))",
	}, "\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, reply)
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	guidePath := filepath.Join(homeDir, "guide.txt")
	if err := os.WriteFile(guidePath, []byte("本地说明文件正文"), 0o600); err != nil {
		t.Fatalf("写入本地说明文件失败：%v", err)
	}
	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "输入框就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok
	})

	sendComposerPrompt(t, tt, "请输出测试 Markdown")
	waitForUI(t, tt, "助手 Markdown 回复渲染完成", func() bool {
		return tt.HasText("重点引用内容") && tt.HasText("查看说明") && tt.HasText("危险链接")
	})

	// 1. 拖选助手 Markdown 正文并右键选择「引用到对话」，应把引用块写入输入框并聚焦。
	paraRect, ok := tt.Find("重点引用内容")
	if !ok {
		t.Fatalf("未找到待拖选的 Markdown 段落，当前文本：%q", tt.Texts())
	}
	midY := paraRect.Y + paraRect.H/2
	tt.Drag(ui.Point{X: paraRect.X + 2, Y: midY}, ui.Point{X: paraRect.X + paraRect.W - 2, Y: midY})
	tt.RightClickAt(ui.Point{X: paraRect.X + paraRect.W/2, Y: midY})
	menu := tt.Menu()
	if !slices.Contains(menu, "引用到对话") {
		t.Fatalf("选中 Markdown 后右键菜单应包含「引用到对话」，实际：%v", menu)
	}
	if err := tt.ChooseMenuItem("引用到对话"); err != nil {
		t.Fatalf("点击「引用到对话」失败：%v", err)
	}
	waitForUI(t, tt, "输入框已填入 Markdown 引用块并获得焦点", func() bool {
		for _, info := range tt.AccessAll() {
			if info.Placeholder == composerPlaceholder {
				return strings.Contains(info.Value, "> 重点引用内容") && info.Focused
			}
		}
		return false
	})
	tt.Type("补充说明")
	waitForUI(t, tt, "引用后继续输入应追加在末尾", func() bool {
		for _, info := range tt.AccessAll() {
			if info.Placeholder == composerPlaceholder {
				return info.Value == "> 重点引用内容\n\n补充说明"
			}
		}
		return false
	})

	clickLink := func(text string) {
		t.Helper()
		r, found := tt.Find(text)
		if !found {
			t.Fatalf("未找到链接 %q，当前文本：%q", text, tt.Texts())
		}
		tt.ClickAt(ui.Point{X: r.X + 12, Y: r.Y + r.H/2})
	}

	// 2. 点击 #锚点 交回 MyGo 默认处理，不弹错误提示也不误打开文件面板。
	clickLink("跳回章节")
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("不支持打开这类链接") || tt.HasText("文件不存在") {
		t.Fatalf("页内锚点不应触发错误提示，当前文本：%q", tt.Texts())
	}

	// 3. 点击不安全协议链接仍由 OnLink 拦截并提示。
	clickLink("危险链接")
	waitForUI(t, tt, "不安全链接弹出拦截提示", func() bool {
		return tt.HasText("不支持打开这类链接：javascript:alert(1)")
	})

	// 4. 点击本地相对路径链接在文件面板打开。
	clickLink("查看说明")
	waitForUI(t, tt, "点击本地文件链接后打开对应文件", func() bool {
		return tt.HasText("guide.txt")
	})
	assertUIReactiveHealth(t, tt)
}

// TestGUIHeadlessPDFFilePanelE2E 验证文件面板打开 PDF 的分流、128 MiB 上限、无窗口降级与
// 只读文件删除提示，并确保预览标签替换、关闭与 MyGo 响应式绑定均无异常。
func TestGUIHeadlessPDFFilePanelE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "完成")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	docPath := filepath.Join(homeDir, "doc.pdf")
	// 含二进制字节，确保不会误走文本读取路径。
	if err := os.WriteFile(docPath, []byte("%PDF-1.7\n%\x80\x81\x00\n%%EOF\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	emptyPath := filepath.Join(homeDir, "empty.pdf")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hugePath := filepath.Join(homeDir, "huge.pdf")
	hugeFile, err := os.OpenFile(hugePath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := hugeFile.Truncate((128 << 20) + 1); err != nil {
		hugeFile.Close()
		t.Fatal(err)
	}
	if err := hugeFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "notes.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "界面就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok
	})

	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "文件树列出 PDF 与文本文件", func() bool {
		return tt.HasText("doc.pdf") && tt.HasText("empty.pdf") &&
			tt.HasText("huge.pdf") && tt.HasText("notes.txt")
	})

	// 1. 打开 0 字节 PDF：必须仍走 PDF 分支，不能误落入代码编辑器。
	if err := tt.Click("empty.pdf"); err != nil {
		t.Fatalf("点击 empty.pdf 失败：%v", err)
	}
	waitForUI(t, tt, "0 字节 PDF 走 PDF 分支而非代码编辑器", func() bool {
		return tt.HasText("当前环境不支持内置预览 PDF") && tt.HasText("在默认应用中打开")
	})

	// 2. 打开普通 PDF：走 PDF 分流而非文本读取，无窗口环境下优雅降级并提供默认应用打开入口。
	if err := tt.Click("doc.pdf"); err != nil {
		t.Fatalf("点击 doc.pdf 失败：%v", err)
	}
	waitForUI(t, tt, "doc.pdf 走 PDF 无窗口降级提示", func() bool {
		return tt.HasText("当前环境不支持内置预览 PDF") && tt.HasText("在默认应用中打开")
	})
	if tt.HasText("不是 UTF-8 文本") {
		t.Fatalf("PDF 不应落入文本读取错误分支，当前文本：%q", tt.Texts())
	}

	// 2. 删除磁盘上的只读 PDF 后切回文件面板触发同步，应提示已删除且不提示“保存会重新创建它”。
	if err := os.Remove(docPath); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "只读 PDF 删除横幅显示正确文案", func() bool {
		return tt.HasText("文件已被删除")
	})
	if tt.HasText("文件已被删除，保存会重新创建它") {
		t.Fatalf("只读 PDF 不应提示保存重建，当前文本：%q", tt.Texts())
	}

	// 3. 预览页签复用打开超过 128 MiB 的 PDF：精确触发大小上限提示。
	if err := tt.Click("huge.pdf"); err != nil {
		t.Fatalf("点击 huge.pdf 失败：%v", err)
	}
	waitForUI(t, tt, "超过 128 MiB 的 PDF 显示超限提示", func() bool {
		return tt.HasText("huge.pdf 文件大小超过 128 MiB 限制")
	})

	// 4. 切换到文本文件并关闭标签，校验响应式健康无泄漏。
	if err := tt.Click("notes.txt"); err != nil {
		t.Fatalf("点击 notes.txt 失败：%v", err)
	}
	waitForUI(t, tt, "切换到文本文件成功", func() bool {
		return !tt.HasText("无法内置预览") && tt.HasText("关闭文件")
	})
	if err := tt.Click("关闭文件"); err != nil {
		t.Fatalf("点击关闭文件失败：%v", err)
	}
	waitForUI(t, tt, "关闭文件标签回到空态", func() bool {
		return tt.HasText("打开的文件显示在这里")
	})
	assertUIReactiveHealth(t, tt)
}

// TestGUIHeadlessDragThresholdAndReorderE2E 验证侧栏目录分组与文件标签条的 8 DIP 起拖阈值及重排：
// 按下后轻微移动 6 DIP 仍按点击处理（折叠分组 / 切换标签），拖拽越过阈值并释放后正常完成重排。
func TestGUIHeadlessDragThresholdAndReorderE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "完成")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	dirA := filepath.Join(homeDir, "proj-alpha")
	dirB := filepath.Join(homeDir, "proj-beta")
	for _, dir := range []string{dirA, dirB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"alpha.txt", "beta.txt"} {
		if err := os.WriteFile(filepath.Join(homeDir, name), []byte(name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	_, tt, h := mountHeadlessGUI(t, atlasDir, dbPath)
	seedCompletedSessions(t, h, dirA, dirB)

	assertSidebarGroupDragThresholdAndReorder(t, tt)
	assertFileTabDragThresholdAndReorder(t, tt)
	assertUIReactiveHealth(t, tt)
}

func seedCompletedSessions(t *testing.T, h *hub.Hub, dirs ...string) {
	t.Helper()
	ctx := t.Context()
	doneCh := make(chan struct{}, len(dirs))
	peer := h.Connect(&guiSubBox{fn: func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.RunStateUpdate); ok && !u.Running {
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}
	}})
	for _, dir := range dirs {
		created, err := peer.NewSession(ctx, protocol.NewSessionRequest{Cwd: dir})
		if err != nil {
			t.Fatalf("创建会话 %s 失败：%v", dir, err)
		}
		if _, err := peer.SendPrompt(ctx, protocol.SendPromptRequest{
			SessionID: created.SessionID,
			Prompt:    []protocol.ContentBlock{{Type: protocol.ContentText, Text: "你好"}},
		}); err != nil {
			t.Fatalf("发送消息失败：%v", err)
		}
	}
	for range len(dirs) {
		select {
		case <-doneCh:
		case <-time.After(5 * time.Second):
			t.Fatal("等待测试会话完成超时")
		}
	}
}

func assertSidebarGroupDragThresholdAndReorder(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitForUI(t, tt, "侧栏显示两个目录分组", func() bool {
		_, okA := tt.Find("proj-alpha")
		_, okB := tt.Find("proj-beta")
		return okA && okB
	})

	// 移动 6 DIP（< 8 DIP）应视为点击折叠，而不是起拖。
	headA, ok := tt.Find("proj-alpha")
	if !ok {
		t.Fatal("未找到侧栏目录分组 proj-alpha")
	}
	startA := headA.Center()
	tt.Press(startA, 0)
	tt.MoveTo(ui.Point{X: startA.X + 6, Y: startA.Y})
	tt.Release(ui.Point{X: startA.X + 6, Y: startA.Y})
	waitForUI(t, tt, "轻微移动 6 DIP 仍触发分组折叠", func() bool {
		_, folded := tt.Find("proj-alpha · 1")
		return folded
	})

	// 拖过另一分组后释放，应完成重排。
	foldedA, ok := tt.Find("proj-alpha · 1")
	if !ok {
		t.Fatal("未找到已折叠分组 proj-alpha · 1")
	}
	headB, ok := tt.Find("proj-beta")
	if !ok {
		t.Fatal("未找到侧栏目录分组 proj-beta")
	}
	beforeAB := foldedA.Y < headB.Y
	tt.Drag(foldedA.Center(), headB.Center())
	waitForUI(t, tt, "拖拽分组完成顺序交换", func() bool {
		curA, okA := tt.Find("proj-alpha · 1")
		curB, okB := tt.Find("proj-beta")
		return okA && okB && (curA.Y < curB.Y) != beforeAB
	})
}

func assertFileTabDragThresholdAndReorder(t *testing.T, tt *ui.Tester) {
	t.Helper()
	// 主区仍处于初始默认目录会话，直接打开文件面板并固定两个标签。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "文件树列出测试文件", func() bool {
		return tt.HasText("alpha.txt") && tt.HasText("beta.txt")
	})
	if err := tt.Click("alpha.txt"); err != nil {
		t.Fatalf("点击 alpha.txt 失败：%v", err)
	}
	waitForUI(t, tt, "打开预览标签 alpha.txt", func() bool {
		_, ok := tt.AccessByRole(ui.RoleTab, "alpha.txt")
		return ok
	})
	tabA, ok := tt.AccessByRole(ui.RoleTab, "alpha.txt")
	if !ok {
		t.Fatal("未找到标签 alpha.txt")
	}
	tt.RightClickAt(ui.Point{X: tabA.Bounds.X + 12, Y: tabA.Bounds.Center().Y})
	if err := tt.ChooseMenuItem("固定页签"); err != nil {
		t.Fatalf("右键固定页签失败：%v（菜单=%v）", err, tt.Menu())
	}
	if err := tt.Click("beta.txt"); err != nil {
		t.Fatalf("点击 beta.txt 失败：%v", err)
	}
	waitForUI(t, tt, "同时保留 alpha.txt 并激活 beta.txt", func() bool {
		_, okA := tt.AccessByRole(ui.RoleTab, "alpha.txt")
		tabB, okB := tt.AccessByRole(ui.RoleTab, "beta.txt")
		return okA && okB && tabB.Selected
	})

	// 在非激活标签上移动 6 DIP 后松手：仍按点击激活该标签，不误拖。
	tabA, ok = tt.AccessByRole(ui.RoleTab, "alpha.txt")
	if !ok {
		t.Fatal("未找到标签 alpha.txt")
	}
	tabPt := ui.Point{X: tabA.Bounds.X + 12, Y: tabA.Bounds.Center().Y}
	tt.Press(tabPt, 0)
	tt.MoveTo(ui.Point{X: tabPt.X + 6, Y: tabPt.Y})
	tt.Release(ui.Point{X: tabPt.X + 6, Y: tabPt.Y})
	waitForUI(t, tt, "标签轻微移动 6 DIP 仍按点击切换激活", func() bool {
		curA, ok := tt.AccessByRole(ui.RoleTab, "alpha.txt")
		return ok && curA.Selected
	})

	// 拖动标签越过另一标签右缘：完成顺序重排。
	tabA, ok = tt.AccessByRole(ui.RoleTab, "alpha.txt")
	if !ok {
		t.Fatal("未找到标签 alpha.txt")
	}
	tabB, ok := tt.AccessByRole(ui.RoleTab, "beta.txt")
	if !ok {
		t.Fatal("未找到标签 beta.txt")
	}
	tt.Drag(
		ui.Point{X: tabA.Bounds.X + 12, Y: tabA.Bounds.Center().Y},
		ui.Point{X: tabB.Bounds.X + tabB.Bounds.W - 4, Y: tabB.Bounds.Center().Y},
	)
	waitForUI(t, tt, "拖拽标签完成顺序重排", func() bool {
		curA, okA := tt.AccessByRole(ui.RoleTab, "alpha.txt")
		curB, okB := tt.AccessByRole(ui.RoleTab, "beta.txt")
		return okA && okB && curA.Bounds.X > curB.Bounds.X
	})
}

func TestDesktopSideChatJourney(t *testing.T) {
	mainBlocked, releaseMain := make(chan struct{}), make(chan struct{})
	var blockOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseMain) }) }
	t.Cleanup(release)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		switch {
		case strings.Contains(body, "旁白追问二"):
			writeGUISSEText(w, "桌面旁白第二轮答复")
		case strings.Contains(body, "【只读旁白说明】"):
			writeGUISSEText(w, "桌面旁白首轮答复")
		case strings.Contains(body, "桌面旁白首轮答复"):
			writeGUISSEText(w, "主对话收到回填答复")
		case strings.Contains(body, "主长任务"):
			blockOnce.Do(func() { close(mainBlocked) })
			select {
			case <-r.Context().Done():
				return
			case <-releaseMain:
			}
			writeGUISSEText(w, "主长任务完成")
		default:
			writeGUISSEText(w, "桌面主对话答复")
		}
	}))
	t.Cleanup(server.Close)

	_, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "欢迎页与模型就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("今天想做点什么？") && tt.HasText("m")
	})

	// 1. 验证 /btw 补全菜单不误标 Skill，随后完成首轮主对话。
	if err := tt.Focus(composerPlaceholder); err != nil {
		t.Fatalf("聚焦输入框失败：%v", err)
	}
	tt.Type("/bt")
	waitForUI(t, tt, "/btw 命令补全不含 Skill 标签", func() bool {
		return tt.HasText("/btw") && !tt.HasText("Skill")
	})
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	sendComposerPrompt(t, tt, "桌面主问题")
	waitForUI(t, tt, "主对话答复出现", func() bool { return tt.HasText("桌面主对话答复") })

	// 2. 启动阻塞主任务期间，通过 /btw 并行发起旁白并收到回复。
	sendComposerPrompt(t, tt, "主长任务")
	select {
	case <-mainBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("等待主长任务阻塞超时")
	}
	const runningPlaceholder = "Enter 下一轮发送 · ⌘Enter 插入本轮"
	waitForUI(t, tt, "主输入框切入运行态", func() bool {
		_, ok := tt.Find(runningPlaceholder)
		return ok
	})
	if err := tt.Focus(runningPlaceholder); err != nil {
		t.Fatalf("聚焦运行中主输入框失败：%v", err)
	}
	tt.Type("/btw 旁白首问")
	tt.Key(0, ui.KeyEnter)
	waitForUI(t, tt, "旁白悬浮卡片在主任务运行中显示首轮答复", func() bool {
		return tt.HasText("只读并行 · 不写入主历史") && tt.HasText("桌面旁白首轮答复")
	})
	release()
	waitForUI(t, tt, "主长任务完成", func() bool { return tt.HasText("主长任务完成") })

	// 3. 按 Esc 收起旁白为折叠条，点击折叠条重新展开并在旁白内追问第二轮。
	tt.Key(0, ui.KeyEscape)
	waitForUI(t, tt, "Esc 收起后出现旁白折叠条", func() bool {
		return tt.HasText("旁白 · 1 轮") && !tt.HasText("只读并行 · 不写入主历史")
	})
	if err := tt.Click("旁白 · 1 轮"); err != nil {
		t.Fatalf("点击折叠条展开旁白失败：%v", err)
	}
	waitForUI(t, tt, "折叠条重新展开旁白卡片", func() bool {
		return tt.HasText("只读并行 · 不写入主历史")
	})
	const sidePlaceholder = "在旁白中提问…（Enter 发送 · Esc 收起）"
	if err := tt.Focus(sidePlaceholder); err != nil {
		t.Fatalf("聚焦旁白输入框失败：%v", err)
	}
	tt.Type("旁白追问二")
	tt.Key(0, ui.KeyEnter)
	waitForUI(t, tt, "旁白显示第二轮答复", func() bool { return tt.HasText("桌面旁白第二轮答复") })

	// 4. 悬停旁白回复正文触发操作栏并点击「填入主输入框」回填并收起。
	replyBox, ok := tt.Find("桌面旁白首轮答复")
	if !ok {
		t.Fatal("未找到旁白首轮答复元素")
	}
	tt.MoveTo(replyBox.Center())
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("填入主输入框"); err != nil {
		t.Fatalf("点击旁白填入主输入框失败：%v", err)
	}
	waitForUI(t, tt, "填入主输入框后收起旁白并保留折叠条", func() bool {
		return tt.HasText("旁白 · 2 轮") && !tt.HasText("只读并行 · 不写入主历史")
	})
	// 直接回车发送已回填且聚焦的主输入框，端到端验证回填文本确为旁白答复。
	tt.Key(0, ui.KeyEnter)
	waitForUI(t, tt, "主对话发出回填的旁白答复", func() bool {
		return tt.HasText("桌面旁白首轮答复") && tt.HasText("主对话收到回填答复")
	})

	// 5. 清空旁白后折叠条消失，主对话完好。
	if err := tt.Click("清空旁白"); err != nil {
		t.Fatalf("点击清空旁白失败：%v", err)
	}
	waitForUI(t, tt, "清空旁白后隐藏折叠条", func() bool {
		return !tt.HasText("旁白 · 2 轮") && tt.HasText("主长任务完成") &&
			tt.HasText("主对话收到回填答复")
	})
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒回归测试：点开已发送给 Agent 的消息图片查看大图时，应保持与发给 Agent 一致的完整清晰度，
// 不应直接复用 640px 缩略图。
func TestGUIHeadlessMessageImageLightboxClarityE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "已收到高清截图")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	// 开启模型的图片输入能力，以便按正常用户流程发送图片消息。
	settings := fmt.Sprintf(`{
		"default_model": "p/m",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m": {
						"context_window": 64000,
						"modalities": {"input": ["text", "image"]}
					}
				}
			}
		}
	}`, server.URL)
	if err := os.WriteFile(filepath.Join(atlasDir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	// 构造 1200×600 PNG（≤ 2048 且 ≤ 1 MiB，发给 Agent 时原样保留 1200×600）；
	// 画 1px 黑白交替竖纹：若误用 640px 缩略图，Catmull-Rom 低通滤波会将其混成中灰。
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

	_, tt, h := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "界面就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok
	})

	doneCh := make(chan struct{}, 1)
	peer := h.Connect(&guiSubBox{fn: func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.RunStateUpdate); ok && !u.Running {
			select {
			case doneCh <- struct{}{}:
			default:
			}
		}
	}})
	created, err := peer.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: homeDir})
	if err != nil {
		t.Fatalf("新建会话失败：%v", err)
	}
	if _, err := peer.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt: []protocol.ContentBlock{
			protocol.Text("请查看这张高清截图"),
			protocol.Image(prepared.Data, prepared.MIMEType),
		},
	}); err != nil {
		t.Fatalf("发送带图消息失败：%v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待模型回复超时")
	}

	waitForUI(t, tt, "侧栏出现带图会话", func() bool { return tt.HasText("请查看这张高清截图") })
	if err := tt.Click("请查看这张高清截图"); err != nil {
		t.Fatalf("打开带图会话失败：%v", err)
	}
	waitForUI(t, tt, "消息图片加载完成并可点击查看大图", func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "查看大图")
		return ok && tt.HasText("已收到高清截图")
	})

	if err := tt.Click("查看大图"); err != nil {
		t.Fatalf("点击查看大图失败：%v", err)
	}

	// 在 1280×820 窗口下，1200×600 原图应以完整 1200×600 尺寸展示，而非 640×320 缩略图。
	var bigRect ui.Rect
	waitForUI(t, tt, "大图弹窗展开为完整尺寸并完成进场动画", func() bool {
		tt.Advance(50 * time.Millisecond)
		if tt.Animating() {
			return false
		}
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleImage && a.Bounds.W > 1000 && a.Bounds.H > 500 {
				bigRect = a.Bounds
				return true
			}
		}
		return false
	})
	assertRectNear(t, "大图弹窗图片", bigRect, 1200, 600)

	// 验证真实渲染像素已由后台解码的高清位图替换，中心区域保留清晰的黑白高对比条纹。
	waitForUI(t, tt, "高清位图渲染出清晰黑白条纹", func() bool {
		center := ui.Rect{
			X: bigRect.X + bigRect.W/2 - 20,
			Y: bigRect.Y + bigRect.H/2 - 10,
			W: 40,
			H: 20,
		}
		pix := cropRectRGBA(tt.Image(), center)
		if len(pix) == 0 {
			return false
		}
		minR, maxR := uint8(255), uint8(0)
		for i := 0; i+3 < len(pix); i += 4 {
			minR = min(minR, pix[i])
			maxR = max(maxR, pix[i])
		}
		return maxR-minR > 200
	})

	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	assertUIReactiveHealth(t, tt)
}

// 回归测试：点击输入框「添加图片」按钮后、用户尚未在系统对话框中选中图片前，附件栏应保持空白态，
// 不应提前渲染加载占位块，且选图期间仍保护草稿不被发送或重复弹出对话框；选中图片后才显示缩略图。
func TestGUIHeadlessPickImagesBlankBeforeSelectE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "收到")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	settings := fmt.Sprintf(`{
		"default_model": "p/m",
		"providers": {
			"p": {
				"api": "openai-responses",
				"base_url": %q,
				"models": {
					"m": {
						"context_window": 64000,
						"modalities": {"input": ["text", "image"]}
					}
				}
			}
		}
	}`, server.URL)
	if err := os.WriteFile(filepath.Join(atlasDir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	imgPath := filepath.Join(homeDir, "sample.png")
	srcImg := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			srcImg.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, srcImg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	app, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "主输入框与添加图片按钮就绪", func() bool {
		_, okInput := tt.Find(composerPlaceholder)
		_, okAdd := tt.Find("添加图片")
		return okInput && okAdd
	})

	// 先等初始入场动画静止，再填入一段草稿文字用于检验选图期间发送保护，并记录空白态布局基线。
	waitForUI(t, tt, "界面初始动画静止", func() bool {
		tt.Advance(50 * time.Millisecond)
		return !tt.Animating() && !tt.FrameRequested()
	})
	if err := tt.Focus(composerPlaceholder); err != nil {
		t.Fatalf("聚焦输入框失败：%v", err)
	}
	tt.Type("草稿内容")
	tt.Frame()
	baseHeading, okHeading := tt.Find("今天想做点什么？")
	baseAddBtn, okAdd := tt.Find("添加图片")
	if !okHeading || !okAdd {
		t.Fatalf("无法获取空白态布局基线：heading=%v add=%v", okHeading, okAdd)
	}

	type pickResult struct {
		paths []string
		err   error
	}
	opened := make(chan struct{}, 2)
	release := make(chan pickResult, 2)
	var calls atomic.Int32
	app.SetOpenImageDialog(func() ([]string, error) {
		calls.Add(1)
		opened <- struct{}{}
		res := <-release
		return res.paths, res.err
	})

	// 第一次点击「添加图片」：对话框尚未返回时，附件栏应保持空白，输入框上方不得撑开加载占位块。
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("点击添加图片失败：%v", err)
	}
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("等待打开图片选择对话框超时")
	}
	tt.Frame()
	pickingHeading, _ := tt.Find("今天想做点什么？")
	pickingAddBtn, _ := tt.Find("添加图片")
	if math.Abs(float64(pickingHeading.Y-baseHeading.Y)) > 1 ||
		math.Abs(float64(pickingAddBtn.Y-baseAddBtn.Y)) > 1 {
		t.Fatalf("尚未选中图片，输入框却因加载占位块发生布局跳动：heading Y %.1f->%.1f, addBtn Y %.1f->%.1f",
			baseHeading.Y, pickingHeading.Y, baseAddBtn.Y, pickingAddBtn.Y)
	}
	if tt.FrameRequested() {
		t.Fatal("系统选图对话框尚未选中图片，界面却渲染了持续重绘的加载占位动画")
	}
	if sendInfo, ok := tt.AccessByRole(ui.RoleButton, "发送"); !ok || !sendInfo.Disabled {
		t.Fatalf("选图对话框打开期间发送按钮应保持禁用以保护草稿，实际：ok=%v disabled=%v", ok, sendInfo.Disabled)
	}

	// 对话框打开期间再次点击「添加图片」，不应重复弹出第二个对话框。
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("再次点击添加图片失败：%v", err)
	}
	tt.Frame()
	if got := calls.Load(); got != 1 {
		t.Fatalf("选图期间重复点击触发了 %d 次对话框，期望 1 次", got)
	}

	// 用户取消选择：仍为空白态，且发送按钮恢复可用。
	release <- pickResult{}
	waitForUI(t, tt, "取消选图后发送按钮恢复可用", func() bool {
		sendInfo, ok := tt.AccessByRole(ui.RoleButton, "发送")
		return ok && !sendInfo.Disabled
	})
	if tt.FrameRequested() {
		t.Fatal("取消选图后不应残留加载占位动画")
	}
	if _, ok := tt.Find("移除图片 sample.png"); ok {
		t.Fatal("取消选图后不应出现图片缩略图")
	}

	// 第二次点击「添加图片」并选中真实图片：选中前无占位跳动，选中后完成加载并显示缩略图。
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("第二次点击添加图片失败：%v", err)
	}
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("等待第二次打开图片选择对话框超时")
	}
	tt.Frame()
	pickingAddBtn2, _ := tt.Find("添加图片")
	if math.Abs(float64(pickingAddBtn2.Y-baseAddBtn.Y)) > 1 || tt.FrameRequested() {
		t.Fatalf("第二次选图尚未确认前出现了加载占位块：addBtn Y %.1f->%.1f frameReq=%v",
			baseAddBtn.Y, pickingAddBtn2.Y, tt.FrameRequested())
	}

	release <- pickResult{paths: []string{imgPath}}
	waitForUI(t, tt, "选中图片后展示缩略图", func() bool {
		_, ok := tt.Find("移除图片 sample.png")
		return ok && !tt.FrameRequested()
	})
	// 确认真正加入图片后，附件栏确实撑开了布局。
	attachedAddBtn, _ := tt.Find("添加图片")
	if attachedAddBtn.Y-baseAddBtn.Y < 20 {
		t.Fatalf("选中图片后附件栏未展开：addBtn Y %.1f->%.1f", baseAddBtn.Y, attachedAddBtn.Y)
	}
	assertUIReactiveHealth(t, tt)
}

type closeSpyService struct {
	protocol.Service
	mu     sync.Mutex
	opened []string
	closed map[string]int
}

func (s *closeSpyService) OpenSession(
	ctx context.Context, req protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	resp, err := s.Service.OpenSession(ctx, req)
	if err == nil {
		s.mu.Lock()
		s.opened = append(s.opened, req.SessionID)
		s.mu.Unlock()
	}
	return resp, err
}

func (s *closeSpyService) lastOpened() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.opened) == 0 {
		return ""
	}
	return s.opened[len(s.opened)-1]
}

func (s *closeSpyService) CloseSession(
	ctx context.Context, req protocol.CloseSessionRequest,
) error {
	s.mu.Lock()
	if s.closed == nil {
		s.closed = make(map[string]int)
	}
	s.closed[req.SessionID]++
	s.mu.Unlock()
	return s.Service.CloseSession(ctx, req)
}

func (s *closeSpyService) closedCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed[id]
}

func TestIdleSessionDecayWatchAndTraySlimE2E(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "收到回复")
	}))
	t.Cleanup(llmSrv.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, llmSrv.URL)
	initGUIGitRepo(t, homeDir)
	notePath := filepath.Join(homeDir, "note.md")
	if err := os.WriteFile(notePath, []byte("initial-file-body"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	spy := &closeSpyService{}
	app := desktop.New(func(sub protocol.Subscriber) protocol.Service {
		spy.Service = h.Connect(sub)
		return spy
	})
	var mu sync.Mutex
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	app.SetClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})
	advanceClock := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	tt := ui.NewTester(app.View(), 1280, 820)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	app.Start()
	tt.Frame()

	// 创建三个已落库会话：S1、S2（带打开文件面板与文件标签）、S3（带未发草稿）。
	createSession := func(prompt string) string {
		if err := tt.Click("新建会话"); err != nil {
			t.Fatalf("点击新建会话失败：%v", err)
		}
		waitForUI(t, tt, "新会话就绪", func() bool {
			_, ok := tt.Find(composerPlaceholder)
			return ok && tt.HasText("m")
		})
		sendComposerPrompt(t, tt, prompt)
		var createdID string
		waitForUI(t, tt, "等待会话落库、回复完成且侧栏刷新", func() bool {
			if _, stopping := tt.Find("停止"); stopping {
				return false
			}
			if !tt.HasText(prompt) || !tt.HasText("收到回复") {
				return false
			}
			resp, err := spy.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
			if err != nil {
				return false
			}
			for _, s := range resp.Sessions {
				if strings.Contains(s.Title, prompt) {
					createdID = s.SessionID
					break
				}
			}
			if createdID == "" {
				return false
			}
			// 确认侧栏已刷新出该会话行（标题栏 + 正文消息 + 侧栏行共至少出现 3 次）。
			hits := 0
			for _, txt := range tt.Texts() {
				if txt == prompt {
					hits++
				}
			}
			return hits >= 3
		})
		return createdID
	}

	s1 := createSession("会话一主线")
	s2 := createSession("会话二文件")
	// 在 S2 打开文件面板并打开 note.md，确认监视器已启动。
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("打开文件面板失败：%v", err)
	}
	waitForUI(t, tt, "文件树列出 note.md", func() bool { return tt.HasText("note.md") })
	if err := tt.Click("note.md"); err != nil {
		t.Fatalf("打开 note.md 失败：%v", err)
	}
	waitForUI(t, tt, "note.md 内容已加载", func() bool {
		return tt.HasText("initial-file-body")
	})
	if !app.HasActiveFileWatch(s2) {
		t.Fatal("当前活跃会话打开文件标签后应挂载目录监视器")
	}

	s3 := createSession("会话三草稿")
	if err := tt.Focus(composerPlaceholder); err != nil {
		t.Fatalf("聚焦 S3 输入框失败：%v", err)
	}
	tt.Type("保留这段未发草稿")
	tt.Frame()

	// 切回 S1：S2 的目录监视器应立即停止；期间磁盘变更应在切回 S2 时自动同步。
	if err := tt.Click("会话一主线"); err != nil {
		t.Fatalf("切回 S1 失败：%v", err)
	}
	waitForUI(t, tt, "切换到 S1", func() bool { return tt.HasText("会话一主线") })
	if app.HasActiveFileWatch(s2) {
		t.Fatal("切离会话后，后台会话的目录监视器应立即停止")
	}
	if err := os.WriteFile(notePath, []byte("disk-updated-while-away"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("会话二文件"); err != nil {
		t.Fatalf("切回 S2 失败：%v", err)
	}
	waitForUI(t, tt, "切回 S2 后磁盘改动已自动同步且恢复监视", func() bool {
		return tt.HasText("disk-updated-while-away") && app.HasActiveFileWatch(s2)
	})

	// 再次切回 S1：11 分钟后非当前挂载视图应被卸载，但 S2 尚未满 30 分钟不应退订。
	if err := tt.Click("会话一主线"); err != nil {
		t.Fatalf("再次切回 S1 失败：%v", err)
	}
	tt.Frame()
	if app.MountedChatCount() < 2 {
		t.Fatalf("预期切换后保留多棵挂载视图，实际 %d", app.MountedChatCount())
	}
	advanceClock(11 * time.Minute)
	tt.Advance(time.Minute)
	tt.Frame()
	if got := app.MountedChatCount(); got != 1 {
		t.Fatalf("后台视图空闲超过 10 分钟后应仅保留当前挂载视图，实际 %d", got)
	}
	if spy.closedCount(s2) != 0 {
		t.Fatalf("空闲 11 分钟尚未达 30 分钟阈值，不应提前回收 S2")
	}

	// 再推进 20 分钟（累计 31 分钟）：S2 应被自动回收并发出 CloseSession，而带草稿的 S3 仍受保护。
	advanceClock(20 * time.Minute)
	tt.Advance(time.Minute)
	waitForUI(t, tt, "S2 空闲超 30 分钟后发出 CloseSession", func() bool {
		return spy.closedCount(s2) >= 1
	})
	if spy.closedCount(s3) != 0 {
		t.Fatal("留有未发草稿的 S3 不应被空闲超时回收")
	}
	if err := tt.Click("会话三草稿"); err != nil {
		t.Fatalf("切回 S3 失败：%v", err)
	}
	waitForUI(t, tt, "S3 草稿在 31 分钟后依然完好保留", func() bool {
		return tt.HasText("保留这段未发草稿")
	})

	// 重新打开被回收的 Git 会话 S2：分支信息应正常加载（不卡死 branch.loading），文件标签与监视恢复。
	if err := tt.Click("会话二文件"); err != nil {
		t.Fatalf("重新打开 S2 失败：%v", err)
	}
	waitForUI(t, tt, "S2 冷重开后恢复分支、文件标签与监视", func() bool {
		return tt.HasText("main") && tt.HasText("disk-updated-while-away") &&
			app.HasActiveFileWatch(s2)
	})

	// 切入定时任务视图应停止当前会话目录监视器；切回会话后恢复。
	if err := tt.Click("定时任务"); err != nil {
		t.Fatalf("打开定时任务视图失败：%v", err)
	}
	tt.Frame()
	if app.HasActiveFileWatch(s2) {
		t.Fatal("切换到定时任务视图后应停止背后会话的目录监视器")
	}
	if err := tt.Click("会话二文件"); err != nil {
		t.Fatalf("从定时任务切回 S2 失败：%v", err)
	}
	waitForUI(t, tt, "从定时任务切回 S2 后恢复监视器", func() bool {
		return app.HasActiveFileWatch(s2)
	})

	prevCloses := spy.closedCount(s2)
	if err := tt.Click("会话一主线"); err != nil {
		t.Fatalf("切回 S1 失败：%v", err)
	}
	tt.Frame()
	app.SimulateHideWindow()
	tt.Frame()
	if app.HasActiveFileWatch(s1) || app.HasActiveFileWatch(s2) {
		t.Fatal("窗口隐藏到托盘时应停止全部目录监视器")
	}
	advanceClock(10 * time.Minute)
	tt.Advance(time.Minute)
	waitForUI(t, tt, "托盘隐藏满 10 分钟后立即回收后台空闲会话 S2", func() bool {
		return spy.closedCount(s2) > prevCloses
	})
	app.SimulateRevealWindow()
	tt.Frame()
	assertUIReactiveHealth(t, tt)
}

func TestMarkdownImageSharedAcrossSessionsE2E(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 30, G: 120, B: 220, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var totalHits atomic.Int32
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	t.Cleanup(imgSrv.Close)

	// 仅测试对端使用回环地址，生产环境沿用 MyGo 的默认访问策略。
	netimage.SetClient(imgSrv.Client())
	t.Cleanup(func() { netimage.SetClient(nil) })
	url := imgSrv.URL + "/shared.png"
	var replies atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, fmt.Sprintf("![配图%d](%s)", replies.Add(1), url))
	}))
	t.Cleanup(llmSrv.Close)

	_, atlasDir, dbPath := setupGUIEnv(t, llmSrv.URL)
	t.Cleanup(func() { netimage.Forget(url) })
	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	for i := 1; i <= 2; i++ {
		if i == 2 {
			tt.Key(ui.Cmd, ui.KeyN)
		}
		waitForUI(t, tt, "空白会话就绪", func() bool {
			return tt.HasText("今天想做点什么？") && tt.HasText("m")
		})
		sendComposerPrompt(t, tt, fmt.Sprintf("展示图片%d", i))
		waitForUI(t, tt, "当前会话的配图可以预览", func() bool {
			_, ok := tt.AccessByRole(ui.RoleButton, fmt.Sprintf("配图%d", i))
			return ok
		})
	}
	if got := totalHits.Load(); got != 1 {
		t.Fatalf("两个会话显示同一网络图片共请求 %d 次，期望 1 次", got)
	}
	assertUIReactiveHealth(t, tt)
}

func TestDesktopE2ESubagentInspector(t *testing.T) {
	releaseChild := make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseChild) })
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		isChild := !strings.Contains(body, `"name":"subagent"`)
		if isChild {
			select {
			case <-releaseChild:
				writeGUISSEText(w, "子代理详细排查结果")
			case <-r.Context().Done():
			}
			return
		}
		switch {
		case strings.Contains(body, "子代理详细排查结果"):
			writeGUISSEText(w, "主代理汇总完毕")
		case strings.Contains(body, "请派发子代理"):
			if strings.Contains(body, "已异步启动子代理") {
				writeGUISSEText(w, "已启动后台子代理")
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "排查子任务", "prompt": "子任务排查指令",
			})
			w.Header().Set("Content-Type", "text/event-stream")
			added, _ := json.Marshal(map[string]any{
				"type": "response.output_item.added",
				"item": map[string]any{
					"type": "function_call", "id": "fc_1",
					"call_id": "call_gui_sub", "name": "subagent", "arguments": string(args),
				},
			})
			completed, _ := json.Marshal(map[string]any{
				"type": "response.completed",
				"response": map[string]any{
					"status": "completed",
					"usage": map[string]any{
						"input_tokens": 10, "output_tokens": 5, "total_tokens": 15,
					},
					"output": []map[string]any{{
						"type": "function_call", "id": "fc_1",
						"call_id": "call_gui_sub", "name": "subagent", "arguments": string(args),
					}},
				},
			})
			fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", added, completed)
		default:
			writeGUISSEText(w, "ok")
		}
	}))
	t.Cleanup(func() {
		release()
		llmSrv.Close()
	})

	_, atlasDir, dbPath := setupGUIEnv(t, llmSrv.URL)
	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	spy := &closeSpyService{}
	app := desktop.New(func(sub protocol.Subscriber) protocol.Service {
		spy.Service = h.Connect(sub)
		return spy
	})
	tt := ui.NewTester(app.View(), 1280, 820)
	t.Cleanup(func() {
		app.Close()
		tt.Close()
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	app.Start()
	tt.Frame()

	waitForUI(t, tt, "空白会话就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok && tt.HasText("m")
	})
	sendComposerPrompt(t, tt, "请派发子代理")

	waitForUI(t, tt, "主会话完成首轮后继续展示底部运行态、停止子代理按钮与顶栏入口（无输入上方条）", func() bool {
		_, hasBtn := tt.Find("子代理")
		_, hasCard := tt.Find("子代理：排查子任务")
		_, hasRunning := tt.Find("运行中")
		_, hasStopSub := tt.Find("停止子代理")
		return tt.HasText("已启动后台子代理") && hasBtn && hasCard &&
			hasRunning && hasStopSub && !tt.HasText("个子代理运行中")
	})

	// 点击子代理卡片，展开右侧检查器并按需订阅子会话。
	if err := tt.Click("子代理：排查子任务"); err != nil {
		t.Fatalf("点击子代理卡片失败：%v", err)
	}
	waitForUI(t, tt, "右侧检查器展示子代理任务内容", func() bool {
		return tt.HasText("子任务排查指令")
	})
	subID := spy.lastOpened()
	if subID == "" {
		t.Fatal("点击子代理卡片后未调用 OpenSession 订阅子会话")
	}

	// 放行子代理，验证右侧栏收到子代理回复、主对话流连贯汇聚最终总结（无回执条且无「个文件」）。
	release()
	waitForUI(t, tt, "子代理完成并唤醒主代理汇总结束", func() bool {
		_, stillStopSub := tt.Find("停止子代理")
		return tt.HasText("子代理详细排查结果") &&
			tt.HasText("主代理汇总完毕") && !stillStopSub
	})
	if tt.HasText("子代理已完成") {
		t.Fatal("主对话流不应单独渲染「子代理已完成」回执提示条")
	}
	if tt.HasText(" 步") {
		t.Fatal("子代理卡片与检查器顶栏不应展示步数文本")
	}
	if tt.HasText("个文件") {
		t.Fatal("子代理工具摘要不应错误渲染为「个文件」")
	}

	// 收起右侧检查器，验证按需退订子会话。
	if err := tt.Click("收起检查器"); err != nil {
		t.Fatalf("收起检查器失败：%v", err)
	}
	waitForUI(t, tt, "收起检查器后触发子会话 CloseSession", func() bool {
		return spy.closedCount(subID) >= 1
	})
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒端到端测试：紧凑查找栏重复 ⌘F 重聚焦全选及新版 TimeInput 表单交互。
func TestGUIHeadlessFindBarRefocusAndTimeInputE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "ok")
	}))
	t.Cleanup(server.Close)

	homeDir, atlasDir, dbPath := setupGUIEnv(t, server.URL)
	if err := os.WriteFile(
		filepath.Join(homeDir, "notes.md"),
		[]byte("# 查找文档\n\n第一段包含 alpha_token 关键词。\n\n第二段包含 beta_token 关键词。\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	_, tt, _ := mountHeadlessGUI(t, atlasDir, dbPath)
	waitForUI(t, tt, "输入框就绪", func() bool {
		_, ok := tt.Find(composerPlaceholder)
		return ok
	})

	// 1. 打开文件面板 notes.md 预览，按 ⌘F 查找后切走焦点，再次按 ⌘F 验证查找框重聚焦并全选覆盖输入。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	waitForUI(t, tt, "文件树列出 notes.md", func() bool {
		return tt.HasText("notes.md")
	})
	if err := tt.Click("notes.md"); err != nil {
		t.Fatalf("打开 notes.md 失败：%v", err)
	}
	waitForUI(t, tt, "notes.md 预览渲染完成", func() bool {
		return tt.HasText("第一段包含 alpha_token 关键词。")
	})
	tt.Key(ui.Cmd, ui.KeyF)
	waitForUI(t, tt, "Markdown 查找栏打开", func() bool {
		_, ok := tt.AccessByRole(ui.RoleTextField, "查找")
		return ok
	})
	tt.Type("alpha_token")
	waitForUI(t, tt, "Markdown 查找命中 alpha_token", func() bool {
		return tt.HasText("1/1")
	})
	// 点击预览正文将焦点移出查找框，再按一次 ⌘F，随后直接输入应覆盖原关键词而非丢字或追加。
	if err := tt.Click("第一段包含 alpha_token 关键词。"); err != nil {
		t.Fatalf("点击预览正文移出焦点失败：%v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("beta_token")
	waitForUI(t, tt, "重复 ⌘F 重聚焦查找框并全选替换为 beta_token", func() bool {
		in, ok := tt.AccessByRole(ui.RoleTextField, "查找")
		return ok && in.Value == "beta_token" && tt.HasText("1/1")
	})

	// 2. 打开定时任务新建表单，验证新版 TimeInputElement 正常挂载与键盘步进交互。
	if err := tt.Click("定时任务"); err != nil {
		t.Fatalf("点击定时任务失败：%v", err)
	}
	waitForUI(t, tt, "进入定时任务视图", func() bool {
		_, ok := tt.Find("新建任务")
		return ok
	})
	if err := tt.Click("新建任务"); err != nil {
		t.Fatalf("点击新建任务失败：%v", err)
	}
	findHourSpin := func() (ui.AccessInfo, bool) {
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleStepper &&
				(strings.Contains(a.Name, "hours") || strings.Contains(a.Name, "小时")) {
				return a, true
			}
		}
		return ui.AccessInfo{}, false
	}
	var hourSpin ui.AccessInfo
	waitForUI(t, tt, "新建定时任务表单展示时刻输入框分段", func() bool {
		var ok bool
		hourSpin, ok = findHourSpin()
		return ok && hourSpin.Now == 9
	})
	tt.ClickAt(hourSpin.Bounds.Center())
	tt.Key(0, ui.KeyUp)
	waitForUI(t, tt, "时刻小时分段按上方向键递增为 10", func() bool {
		a, ok := findHourSpin()
		return ok && a.Now == 10
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	assertUIReactiveHealth(t, tt)
}

// 桌面 GUI 黑盒端到端测试：启动期自动更新回滚通知在可见启动立即消费展示，静默隐藏启动延后到首次显窗再消费且仅展示一次。
func TestGUIHeadlessUpdaterRolledBackNoticeE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGUISSEText(w, "ok")
	}))
	t.Cleanup(server.Close)

	mountWithRollback := func(ver string, hidden bool) (*desktop.App, *ui.Tester, *atomic.Int32) {
		_, atlasDir, dbPath := setupGUIEnv(t, server.URL)
		db, err := store.Open(t.Context(), dbPath)
		if err != nil {
			t.Fatal(err)
		}
		c := core.New(db, core.Options{})
		h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
		app := desktop.New(h.Connect)
		if hidden {
			app.SimulateHideWindow()
		}
		var calls atomic.Int32
		app.SetRolledBackFunc(func() string {
			if calls.Add(1) == 1 {
				return ver
			}
			return ""
		})
		tt := ui.NewTester(app.View(), 1280, 820)
		t.Cleanup(func() {
			app.Close()
			tt.Close()
			_ = h.Close(context.Background())
			_ = c.Close(context.Background())
		})
		app.Start()
		tt.Frame()
		return app, tt, &calls
	}

	// 1. 正常可见启动：首次挂载后立即读取一次并弹出回滚提示。
	_, ttVisible, visibleCalls := mountWithRollback("2612.29.0", false)
	wantVisible := "更新版本 2612.29.0 启动失败，已自动回退到当前版本"
	waitForUI(t, ttVisible, "可见启动弹出自动更新回滚提示", func() bool {
		return ttVisible.HasText(wantVisible)
	})
	if got := visibleCalls.Load(); got != 1 {
		t.Fatalf("可见启动应仅调用一次 RolledBack，实际 %d 次", got)
	}
	assertUIReactiveHealth(t, ttVisible)

	// 2. 登录静默隐藏启动：隐藏期间不提前调用 RolledBack（避免写盘消费 told），首次显窗时消费并弹出一次。
	appHidden, ttHidden, hiddenCalls := mountWithRollback("2612.29.1", true)
	wantHidden := "更新版本 2612.29.1 启动失败，已自动回退到当前版本"
	ttHidden.Advance(200 * time.Millisecond)
	if got := hiddenCalls.Load(); got != 0 {
		t.Fatalf("主窗口隐藏期间不应提前调用 RolledBack 消耗落盘标记，实际调用 %d 次", got)
	}
	if ttHidden.HasText(wantHidden) {
		t.Fatal("主窗口隐藏期间不应提前弹出自动更新回滚提示")
	}
	appHidden.SimulateRevealWindow()
	ttHidden.Frame()
	waitForUI(t, ttHidden, "首次显窗后弹出自动更新回滚提示", func() bool {
		return ttHidden.HasText(wantHidden)
	})
	if got := hiddenCalls.Load(); got != 1 {
		t.Fatalf("首次显窗后应仅调用一次 RolledBack，实际 %d 次", got)
	}
	ttHidden.Advance(9 * time.Second)
	waitForUI(t, ttHidden, "回滚提示超时自动收起", func() bool {
		return !ttHidden.HasText(wantHidden)
	})
	appHidden.SimulateHideWindow()
	appHidden.SimulateRevealWindow()
	ttHidden.Frame()
	if got := hiddenCalls.Load(); got != 1 || ttHidden.HasText(wantHidden) {
		t.Fatalf("后续显窗不应再次调用 RolledBack 或重复弹出提示（调用 %d 次）", got)
	}
	assertUIReactiveHealth(t, ttHidden)
}
