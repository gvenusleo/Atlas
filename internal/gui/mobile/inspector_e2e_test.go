package mobile_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func runMobileGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Atlas Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Atlas Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeRepoFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func composerValue(tt *ui.Tester) string {
	for _, info := range tt.AccessAll() {
		if info.Placeholder == mobilePromptPlaceholder {
			return info.Value
		}
	}
	return ""
}

func setupMobileGitRepo(t *testing.T, repo string) {
	t.Helper()
	runMobileGit(t, repo, "init", "-b", "main")
	writeRepoFile(t, repo, "README.md", "# 项目说明\n\n第一段正文。\n")
	writeRepoFile(t, repo, "src/main.go", "package main\n\nfunc main() {\n\tprintln(\"v1\")\n}\n")
	runMobileGit(t, repo, "add", ".")
	runMobileGit(t, repo, "commit", "-m", "初始提交")

	// 制造已暂存修改（src/main.go）和未暂存修改（README.md）。
	writeRepoFile(t, repo, "src/main.go", "package main\n\nfunc main() {\n\tprintln(\"v2\")\n}\n")
	runMobileGit(t, repo, "add", "src/main.go")
	writeRepoFile(t, repo, "README.md", "# 项目说明\n\n第一段正文。\n新增一行描述。\n")
}

func TestMobileInspectorDrawerChangesAndFiles(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "已收到")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	repo := stack.homeDir
	setupMobileGitRepo(t, repo)

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "顶栏出现可用的更改与文件入口", func() bool {
		info, ok := tt.AccessNamed("更改")
		_, hasFiles := tt.Find("文件")
		return ok && !info.Disabled && hasFiles
	})

	// 1. 打开全宽更改抽屉、切换范围、导航上下文件并引用到输入框。
	verifyMobileChangesFlow(t, tt)

	// 2. 打开只读文件抽屉：目录树、搜索防抖关抽屉不卡死、Markdown 预览/源码与磁盘刷新。
	verifyMobileFilesFlow(t, tt, repo)

	// 3. 发送含引用的消息，验证完整闭环。
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送引用消息失败：%v", err)
	}
	waitForUI(t, tt, "引用消息成功发送并收到回复", func() bool {
		return tt.HasText("@src/main.go") && tt.HasText("@README.md") && tt.HasText("已收到")
	})

	// 4. 在抽屉保持打开态时断连并重启服务端，验证自动重连后抽屉自动刷新出新增改动。
	verifyMobileInspectorOpenReconnect(t, tt, stack, repo)

	assertReactiveHealth(t, tt)
}

func verifyMobileChangesFlow(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("更改"); err != nil {
		t.Fatalf("点击更改入口失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "右侧全宽更改抽屉加载工作区变更列表", func() bool {
		closeBtn, hasClose := tt.Find("关闭工作区面板")
		refreshBtn, hasRefresh := tt.Find("刷新")
		return hasClose && hasRefresh && closeBtn.X < 20 && refreshBtn.X+refreshBtn.W > 370 &&
			tt.HasText("README.md") && tt.HasText("main.go")
	})

	// 点开 README.md（位于列表末尾）并用底栏「上一个文件」切到 src/main.go，再点返回确认热区不挡住返回按钮。
	if err := tt.Click("README.md"); err != nil {
		t.Fatalf("打开 README.md 更改详情失败：%v", err)
	}
	waitForUI(t, tt, "更改详情展示上一个文件按钮", func() bool {
		info, ok := tt.AccessNamed("上一个文件")
		return ok && !info.Disabled && tt.HasText("引用")
	})
	if err := tt.Click("上一个文件"); err != nil {
		t.Fatalf("点击上一个文件失败：%v", err)
	}
	waitForUI(t, tt, "切换到 src/main.go 详情", func() bool {
		return tt.HasText("main.go")
	})
	if err := tt.Click("返回更改列表"); err != nil {
		t.Fatalf("点击返回更改列表失败：%v", err)
	}

	// 切换审阅范围到「仅已暂存」，确认只剩 src/main.go。
	if err := tt.Click("审阅范围：未提交"); err != nil {
		t.Fatalf("打开审阅范围失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "审阅范围底部 Sheet 弹出", func() bool {
		return tt.HasText("仅已暂存")
	})
	if err := tt.Click("仅已暂存"); err != nil {
		t.Fatalf("选择仅已暂存失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "切换至仅已暂存后仅展示 main.go", func() bool {
		return tt.HasText("main.go") && !tt.HasText("README.md")
	})

	if err := tt.Click("src/main.go"); err != nil {
		t.Fatalf("打开更改详情失败：%v", err)
	}
	waitForUI(t, tt, "进入更改详情并展示引用按钮", func() bool {
		_, hasBack := tt.Find("返回更改列表")
		return hasBack && tt.HasText("引用")
	})
	if err := tt.Click("引用"); err != nil {
		t.Fatalf("点击差异引用失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "引用后关闭抽屉并回填 @src/main.go 到输入框", func() bool {
		_, hasBack := tt.Find("返回更改列表")
		return !hasBack && strings.Contains(composerValue(tt), "@src/main.go")
	})
}

func verifyMobileFilesFlow(t *testing.T, tt *ui.Tester, repo string) {
	t.Helper()
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("点击文件入口失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "文件面板加载根目录条目", func() bool {
		_, hasSrc := tt.Find("src")
		_, hasReadme := tt.Find("README.md")
		return hasSrc && hasReadme
	})
	if err := tt.Click("src"); err != nil {
		t.Fatalf("展开 src 目录失败：%v", err)
	}
	waitForUI(t, tt, "展开 src 目录懒加载 main.go", func() bool {
		_, hasMain := tt.Find("main.go")
		return hasMain
	})

	// 回归测试：搜索防抖期内立刻关闭抽屉再重开，不应永久卡在「正在搜索文件…」，而应自动补搜。
	if err := tt.Focus("搜索工作区文件"); err != nil {
		t.Fatalf("聚焦文件搜索框失败：%v", err)
	}
	tt.Type("main.go")
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("防抖期内关闭抽屉失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("重开文件抽屉失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "重开文件面板后自动完成搜索返回 src/main.go", func() bool {
		_, ok := tt.Find("src/main.go")
		return ok && !tt.HasText("正在搜索文件…")
	})

	if err := tt.Click("src/main.go"); err != nil {
		t.Fatalf("从搜索结果打开 src/main.go 失败：%v", err)
	}
	waitForUI(t, tt, "源码文件进入只读详情态", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		return hasBack && tt.HasText("只读")
	})
	if err := tt.Click("返回文件列表"); err != nil {
		t.Fatalf("返回文件列表失败：%v", err)
	}
	if err := tt.Focus("搜索工作区文件"); err != nil {
		t.Fatalf("聚焦搜索框失败：%v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "清空搜索回到目录树", func() bool {
		_, hasReadme := tt.Find("README.md")
		return hasReadme
	})

	if err := tt.Click("README.md"); err != nil {
		t.Fatalf("打开 README.md 失败：%v", err)
	}
	waitForUI(t, tt, "Markdown 文件进入只读预览态", func() bool {
		_, hasCode := tt.Find("查看源码")
		return hasCode && tt.HasText("项目说明")
	})
	if err := tt.Click("查看源码"); err != nil {
		t.Fatalf("切换到源码态失败：%v", err)
	}
	waitForUI(t, tt, "切换到源码态后显示查看预览入口", func() bool {
		_, hasPreview := tt.Find("查看预览")
		return hasPreview
	})
	// 磁盘更新后重开应保留用户的源码模式（切回预览验证新正文生效）。
	if err := tt.Click("引用"); err != nil {
		t.Fatalf("点击文件引用失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "文件面板引用回填 @README.md 并收起抽屉", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		val := composerValue(tt)
		return !hasBack && strings.Contains(val, "@src/main.go") &&
			strings.Contains(val, "@README.md")
	})

	writeRepoFile(t, repo, "README.md", "# 项目说明\n\n更新后的第二段正文。\n")
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("重开文件面板失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "重开文件面板保持源码模式并可切预览查看最新内容", func() bool {
		_, hasPreview := tt.Find("查看预览")
		return hasPreview
	})
	if err := tt.Click("查看预览"); err != nil {
		t.Fatalf("切回预览失败：%v", err)
	}
	waitForUI(t, tt, "README.md 预览刷新出最新正文", func() bool {
		return tt.HasText("更新后的第二段正文。")
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
}

func verifyMobileInspectorOpenReconnect(
	t *testing.T, tt *ui.Tester, stack *remoteStack, repo string,
) {
	t.Helper()
	// 保持更改列表抽屉处于打开态，切回未提交范围后再触发断连与自动重连。
	if err := tt.Click("更改"); err != nil {
		t.Fatalf("打开更改抽屉失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if _, inDetail := tt.Find("返回更改列表"); inDetail {
		if err := tt.Click("返回更改列表"); err != nil {
			t.Fatalf("返回更改列表失败：%v", err)
		}
		tt.Advance(200 * time.Millisecond)
	}
	if err := tt.Click("审阅范围：已暂存"); err != nil {
		t.Fatalf("打开审阅范围失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("未提交的更改"); err != nil {
		t.Fatalf("切回未提交更改失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)

	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	_ = stack.wsServer.Stop(stopCtx)
	cancelStop()
	tt.Advance(200 * time.Millisecond)

	writeRepoFile(t, repo, "after_reconnect.txt", "reconnected change\n")
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 wsServer 失败：%v", err)
	}
	tt.Advance(1200 * time.Millisecond)
	waitForUI(t, tt, "开着抽屉断连重连后自动刷新出 after_reconnect.txt", func() bool {
		return tt.HasText("after_reconnect.txt")
	})
}

func TestMobileInspectorNonGitAndWorkspaceSwitch(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	// 初始 homeDir 为 Git 仓库，随后通过工作目录选择器切到非 Git 临时目录，验证更改按钮即时禁用。
	setupMobileGitRepo(t, stack.homeDir)
	plainDir := t.TempDir()
	writeRepoFile(t, plainDir, "hello.txt", "plain workspace\n")

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "初始 Git 目录下更改按钮可用", func() bool {
		info, ok := tt.AccessNamed("更改")
		return ok && !info.Disabled
	})

	// 切换到非 Git 目录。
	if err := tt.Click("工作目录"); err != nil {
		t.Fatalf("打开工作目录面板失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("输入其他路径"); err != nil {
		t.Fatalf("展开自定义路径失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type(plainDir)
	if err := tt.Click("应用"); err != nil {
		t.Fatalf("应用非 Git 目录失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)

	waitForUI(t, tt, "切换至非 Git 目录后更改按钮置灰禁用且文件面板仍可用", func() bool {
		info, ok := tt.AccessNamed("更改")
		_, hasFiles := tt.Find("文件")
		return ok && info.Disabled && hasFiles
	})

	if err := tt.Click("文件"); err != nil {
		t.Fatalf("点击文件入口失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "非 Git 目录可正常浏览只读文件面板", func() bool {
		_, ok := tt.Find("hello.txt")
		return ok
	})
	if err := tt.Click("hello.txt"); err != nil {
		t.Fatalf("打开 hello.txt 失败：%v", err)
	}
	waitForUI(t, tt, "打开普通文本文件进入只读详情态", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		return hasBack && tt.HasText("引用")
	})
	assertReactiveHealth(t, tt)
}

func TestMobileDrawersSlideInOnOpen(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "顶栏出现会话列表与文件入口", func() bool {
		_, hasNav := tt.Find("会话列表")
		_, hasFiles := tt.Find("文件")
		return hasNav && hasFiles
	})

	// 1. 左侧会话抽屉应从屏外左侧平滑滑入，而非打开瞬间直达展开位置。
	if err := tt.Click("会话列表"); err != nil {
		t.Fatalf("打开左侧会话抽屉失败：%v", err)
	}
	var leftXs []float32
	for range 30 {
		if r, ok := tt.Find("新建会话"); ok {
			leftXs = append(leftXs, r.X)
		}
		tt.Advance(16 * time.Millisecond)
	}
	if len(leftXs) < 2 {
		t.Fatalf("未采集到左侧抽屉帧轨迹：%v", leftXs)
	}
	leftFirst, leftLast := leftXs[0], leftXs[len(leftXs)-1]
	leftMid := false
	for _, x := range leftXs {
		if x > leftFirst+20 && x < leftLast-20 {
			leftMid = true
			break
		}
	}
	if leftFirst >= -100 || leftLast < 0 || !leftMid {
		t.Fatalf("左侧会话抽屉未从屏外平滑滑入：首帧=%.1f 末帧=%.1f 轨迹=%v",
			leftFirst, leftLast, leftXs)
	}

	// 关闭左侧抽屉并等待退场完成，再验证右侧工作区抽屉。
	tt.Key(0, ui.KeyEscape)
	tt.Advance(450 * time.Millisecond)

	// 2. 右侧工作区抽屉应从屏外右侧平滑滑入，而非打开瞬间直达展开位置。
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("打开右侧工作区抽屉失败：%v", err)
	}
	var rightXs []float32
	for range 30 {
		if r, ok := tt.Find("关闭工作区面板"); ok {
			rightXs = append(rightXs, r.X)
		}
		tt.Advance(16 * time.Millisecond)
	}
	if len(rightXs) < 2 {
		t.Fatalf("未采集到右侧抽屉帧轨迹：%v", rightXs)
	}
	rightFirst, rightLast := rightXs[0], rightXs[len(rightXs)-1]
	rightMid := false
	for _, x := range rightXs {
		if x < rightFirst-20 && x > rightLast+20 {
			rightMid = true
			break
		}
	}
	if rightFirst <= 200 || rightLast > 40 || !rightMid {
		t.Fatalf("右侧工作区抽屉未从屏外平滑滑入：首帧=%.1f 末帧=%.1f 轨迹=%v",
			rightFirst, rightLast, rightXs)
	}
	assertReactiveHealth(t, tt)
}

func TestMobileMarkdownFileLinksAndSideChatJump(t *testing.T) {
	mainReply := strings.Join([]string{
		"## 目标章节",
		"",
		"[跳回章节](#目标章节)",
		"",
		"[危险链接](javascript:alert(1))",
		"",
		"行内引用 `src/app.go:3`",
		"",
		"[查看文档](docs/guide.md#安装步骤)",
		"",
		"[源码目录](src)",
		"",
		"[缺失目录](missing/sub/)",
	}, "\n")
	sideReply := "旁白查到了 [旁白文档](docs/note.md)"

	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		if strings.Contains(string(encoded), "旁白查文件") {
			writeSSEText(w, sideReply)
			return
		}
		writeSSEText(w, mainReply)
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	repo := stack.homeDir
	writeRepoFile(t, repo, "src/app.go",
		"package main\n\nfunc hello() {\n\tprintln(\"mobile link target\")\n}\n")
	writeRepoFile(t, repo, "docs/guide.md", strings.Join([]string{
		"# 使用指南",
		"",
		"指南首段",
		"",
		"## 安装步骤",
		"",
		"安装正文与 [跳转源码](../src/app.go:3:2)",
	}, "\n"))
	writeRepoFile(t, repo, "docs/note.md", "# 旁白笔记\n\n旁白链接目标正文。\n")

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "主输入框就绪", func() bool {
		_, ok := tt.Find(mobilePromptPlaceholder)
		return ok
	})
	sendMobilePrompt(t, tt, "展示文件链接")
	waitForUI(t, tt, "助手回复中的全部链接渲染完成", func() bool {
		return tt.HasText("跳回章节") && tt.HasText("危险链接") &&
			tt.HasText("src/app.go:3") && tt.HasText("查看文档") &&
			tt.HasText("源码目录") && tt.HasText("缺失目录")
	})

	clickText := func(text string) {
		t.Helper()
		r, ok := tt.Find(text)
		if !ok {
			t.Fatalf("未找到可点击文本 %q，当前文本：%q", text, tt.Texts())
		}
		tt.ClickAt(ui.Point{X: r.X + min(r.W/2, 16), Y: r.Y + r.H/2})
	}

	// 1. 页内 #锚点 交回 MyGo 默认滚动，不弹错误提示也不打开抽屉。
	clickText("跳回章节")
	tt.Advance(150 * time.Millisecond)
	if tt.HasText("不支持打开这类链接") {
		t.Fatalf("页内锚点不应触发不安全链接提示，当前文本：%q", tt.Texts())
	}
	if _, open := tt.Find("关闭工作区面板"); open {
		t.Fatal("页内锚点不应打开工作区抽屉")
	}

	// 2. 不安全协议链接应被拦截并弹 Toast，且不打开抽屉。
	clickText("危险链接")
	waitForUI(t, tt, "不安全链接弹出拦截提示", func() bool {
		return tt.HasText("不支持打开这类链接：javascript:alert(1)")
	})
	if _, open := tt.Find("关闭工作区面板"); open {
		t.Fatal("不安全协议链接不应打开工作区抽屉")
	}

	// 3. 在从未打开过文件树前直接点击无斜杠目录链接 `src`，应经服务端 FileDir 自动展开目录树。
	clickText("源码目录")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "无斜杠目录链接首次点击即自动展开 src 目录", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		_, hasApp := tt.Find("app.go")
		return !hasBack && hasApp
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)

	// 4. 点击不存在的目录链接 `missing/sub/`：仅在详情页提示失败，不污染目录树刷新。
	clickText("缺失目录")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "不存在目录链接进入详情提示而非写入无效目录树", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		return hasBack && !tt.HasText("正在读取文件…")
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("重开文件面板失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if tt.HasText("读取目录失败") {
		t.Fatalf("不存在目录链接不应污染 openDirs 导致后续刷新报错，当前文本：%q", tt.Texts())
	}
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)

	// 5. 点击行内代码引用 `src/app.go:3`，滑出右侧文件抽屉并打开源码态。
	clickText("src/app.go:3")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "行内代码引用打开 src/app.go 源码详情", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		return hasBack && tt.HasText("app.go") && tt.HasText("只读")
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)

	// 6. 点击带标题锚点的 Markdown 文件链接，打开 docs/guide.md 预览态；
	// 切到源码态并关抽屉后再次点击该锚点链接，应重新切回预览态；最后点击文内相对链接跳源码。
	clickText("查看文档")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "Markdown 链接打开 docs/guide.md 预览态", func() bool {
		_, hasCode := tt.Find("查看源码")
		return hasCode && tt.HasText("使用指南") && tt.HasText("跳转源码")
	})
	if err := tt.Click("查看源码"); err != nil {
		t.Fatalf("切换 docs/guide.md 到源码态失败：%v", err)
	}
	waitForUI(t, tt, "docs/guide.md 进入源码态", func() bool {
		_, hasPreview := tt.Find("查看预览")
		return hasPreview
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	clickText("查看文档")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "再次点击带标题锚点链接应从源码态切回预览态", func() bool {
		_, hasCode := tt.Find("查看源码")
		return hasCode && tt.HasText("跳转源码")
	})
	clickText("跳转源码")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "Markdown 预览内相对链接切换到 src/app.go 源码态", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		_, hasCode := tt.Find("查看源码")
		return hasBack && !hasCode && tt.HasText("app.go") && tt.HasText("只读")
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)

	// 7. 旁白中点击文件链接，自动收起旁白 Sheet 并滑出右侧文件抽屉显示目标文档。
	if err := tt.Focus(mobilePromptPlaceholder); err != nil {
		t.Fatalf("聚焦主输入框失败：%v", err)
	}
	tt.Type("/btw 旁白查文件")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送 /btw 失败：%v", err)
	}
	waitForUI(t, tt, "旁白 Sheet 展开并收到含文件链接的回复", func() bool {
		return tt.HasText("只读并行 · 不写入主历史") && tt.HasText("旁白文档")
	})
	tt.Advance(300 * time.Millisecond)
	clickText("旁白文档")
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "点击旁白链接后收起旁白并打开 docs/note.md", func() bool {
		_, hasCode := tt.Find("查看源码")
		return hasCode && tt.HasText("旁白链接目标正文。") &&
			!tt.HasText("只读并行 · 不写入主历史")
	})

	assertReactiveHealth(t, tt)
}

func encodeSolidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编码测试 PNG 失败：%v", err)
	}
	return buf.Bytes()
}

func TestMobileMarkdownEmbeddedImagesE2E(t *testing.T) {
	pngBytes := encodeSolidPNG(t, 48, 32, color.RGBA{R: 42, G: 130, B: 218, A: 255})
	svgBytes := []byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">` +
			`<rect width="48" height="48" rx="8" fill="#3a86ff"/></svg>`,
	)

	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	t.Cleanup(imgSrv.Close)

	reply := strings.Join([]string{
		"![工作区位图](assets/local.png)",
		"",
		"![矢量图标](assets/logo.svg)",
		"",
		"![网络图片](" + imgSrv.URL + "/net.png)",
		"",
		"![待补图片](assets/later.png)",
		"",
		"[查看画廊](docs/gallery.md)",
	}, "\n")
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, reply)
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	repo := stack.homeDir
	writeRepoFile(t, repo, "assets/local.png", string(pngBytes))
	writeRepoFile(t, repo, "assets/logo.svg", string(svgBytes))
	writeRepoFile(t, repo, "docs/gallery.md", "# 画廊\n\n![画廊本地图](../assets/local.png)\n")

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "主输入框就绪", func() bool {
		_, ok := tt.Find(mobilePromptPlaceholder)
		return ok
	})
	sendMobilePrompt(t, tt, "展示内嵌图片")

	// 1. 工作区位图、工作区 SVG 与网络图片应完成加载；缺失图片进入可重试错误态。
	waitForUI(t, tt, "三类内嵌图片加载成功且缺失图片显示重试按钮", func() bool {
		_, okLocal := tt.Find("工作区位图")
		_, okSVG := tt.Find("矢量图标")
		_, okNet := tt.Find("网络图片")
		_, okRetry := tt.Find("重试加载图片：待补图片")
		return okLocal && okSVG && okNet && okRetry &&
			!tt.HasText("正在加载：工作区位图") &&
			!tt.HasText("正在加载：矢量图标") &&
			!tt.HasText("正在加载：网络图片")
	})

	// 2. 点击 SVG 可打开全屏缩放预览并正常关闭。
	if err := tt.Click("矢量图标"); err != nil {
		t.Fatalf("点击 SVG 图片失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "SVG 打开大图预览浮层", func() bool {
		_, ok := tt.Find("大图预览")
		return ok
	})
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("关闭 SVG 大图预览失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "大图预览浮层已关闭", func() bool {
		_, ok := tt.Find("大图预览")
		return !ok
	})

	// 3. 补齐磁盘文件后点击失败重试按钮，图片恢复加载成功。
	writeRepoFile(t, repo, "assets/later.png", string(pngBytes))
	if err := tt.Click("重试加载图片：待补图片"); err != nil {
		t.Fatalf("点击失败重试按钮失败：%v", err)
	}
	waitForUI(t, tt, "重试后待补图片加载成功", func() bool {
		_, okImg := tt.Find("待补图片")
		_, hasRetry := tt.Find("重试加载图片：待补图片")
		return okImg && !hasRetry && !tt.HasText("正在加载：待补图片")
	})

	// 4. 点开 docs/gallery.md，验证文件面板 Markdown 预览同样按文档目录解析并渲染相对路径图片。
	galleryRect, ok := tt.Find("查看画廊")
	if !ok {
		t.Fatalf("未找到查看画廊链接，当前文本：%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{
		X: galleryRect.X + min(galleryRect.W/2, 16),
		Y: galleryRect.Y + galleryRect.H/2,
	})
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "文件面板 Markdown 预览成功渲染相对路径图片", func() bool {
		_, hasCode := tt.Find("查看源码")
		_, okGalleryImg := tt.Find("画廊本地图")
		return hasCode && okGalleryImg && !tt.HasText("正在加载：画廊本地图") &&
			!tt.HasText("加载失败（点击重试）：画廊本地图")
	})

	assertReactiveHealth(t, tt)
}
