package mobile_test

import (
	"context"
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
