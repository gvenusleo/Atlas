package mobile_test

import (
	"context"
	"fmt"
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

func TestMobileInspectorDrawerChangesAndFiles(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "已收到")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	repo := stack.homeDir
	runMobileGit(t, repo, "init", "-b", "main")
	writeRepoFile(t, repo, "README.md", "# 项目说明\n\n第一段正文。\n")
	writeRepoFile(t, repo, "src/main.go", "package main\n\nfunc main() {\n\tprintln(\"v1\")\n}\n")
	runMobileGit(t, repo, "add", ".")
	runMobileGit(t, repo, "commit", "-m", "初始提交")

	// 制造已暂存修改（src/main.go）和未暂存修改（README.md）。
	writeRepoFile(t, repo, "src/main.go", "package main\n\nfunc main() {\n\tprintln(\"v2\")\n}\n")
	runMobileGit(t, repo, "add", "src/main.go")
	writeRepoFile(t, repo, "README.md", "# 项目说明\n\n第一段正文。\n新增一行描述。\n")

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "顶栏出现可用的更改与文件入口", func() bool {
		info, ok := tt.AccessNamed("更改")
		_, hasFiles := tt.Find("文件")
		return ok && !info.Disabled && hasFiles
	})

	// 1. 从会话右侧打开全宽更改抽屉并验证抽屉全宽。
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

	// 2. 切换审阅范围到「仅已暂存」，确认只剩 src/main.go。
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

	// 3. 点开 src/main.go 查看统一合并差异并引用到输入框。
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

	// 4. 从会话右侧打开只读文件抽屉，浏览目录树、服务端搜索、打开 Markdown 并切换源码与引用。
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

	// 验证服务端模糊搜索。
	if err := tt.Focus("搜索工作区文件"); err != nil {
		t.Fatalf("聚焦文件搜索框失败：%v", err)
	}
	tt.Type("main.go")
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "服务端模糊搜索返回 src/main.go", func() bool {
		_, ok := tt.Find("src/main.go")
		return ok
	})

	// 选中搜索结果验证源码只读详情态，再返回打开 README.md 验证 Markdown 预览与源码切换。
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
	// 清空搜索词：通过全选删除退回目录树。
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

	// 5. 磁盘修改 README.md 后重开文件详情，验证预览内容真实刷新（防 DynamicOn 旧键缓存）。
	writeRepoFile(t, repo, "README.md", "# 项目说明\n\n更新后的第二段正文。\n")
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("重开文件面板失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "重开文件面板后 README.md 预览刷新出最新内容", func() bool {
		return tt.HasText("更新后的第二段正文。")
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)

	// 6. 发送含引用的消息，验证完整对话闭环与响应式健康。
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送引用消息失败：%v", err)
	}
	waitForUI(t, tt, "引用消息成功发送并收到回复", func() bool {
		return tt.HasText("@src/main.go") && tt.HasText("@README.md") && tt.HasText("已收到")
	})

	// 7. 断连重启后再次打开更改抽屉，验证在途加载态已干净复位且能读取新增改动。
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	_ = stack.wsServer.Stop(stopCtx)
	cancelStop()
	waitForUI(t, tt, "服务端停服后进入断开状态", func() bool {
		return tt.HasText("重新连接")
	})
	writeRepoFile(t, repo, "after_reconnect.txt", "reconnected change\n")
	if _, err := stack.wsServer.Start(stack.addr); err != nil {
		t.Fatalf("重启 wsServer 失败：%v", err)
	}
	tt.Advance(1100 * time.Millisecond)
	waitForUI(t, tt, "服务端恢复后移动端自动重连成功", func() bool {
		_, hasChanges := tt.Find("更改")
		return hasChanges && !tt.HasText("重新连接")
	})
	if err := tt.Click("更改"); err != nil {
		t.Fatalf("重连后打开更改抽屉失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	// 若仍停留在上次打开的详情页，确认不再出现 context canceled 错误，再返回列表切换范围。
	if _, inDetail := tt.Find("返回更改列表"); inDetail {
		waitForUI(t, tt, "重连后详情页自动重新拉取且无 context canceled 残留", func() bool {
			return !tt.HasText("context canceled") && !tt.HasText("读取对比失败")
		})
		if err := tt.Click("返回更改列表"); err != nil {
			t.Fatalf("返回更改列表失败：%v", err)
		}
		tt.Advance(200 * time.Millisecond)
	}
	// 切回未提交范围以查看新增未跟踪文件。
	if err := tt.Click("审阅范围：已暂存"); err != nil {
		t.Fatalf("打开审阅范围失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("未提交的更改"); err != nil {
		t.Fatalf("切回未提交更改失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "重连后更改面板正常加载且包含新增改动", func() bool {
		return tt.HasText("after_reconnect.txt")
	})

	assertReactiveHealth(t, tt)
}

func TestMobileInspectorNonGitDisablesChangesButton(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, fmt.Sprintf("ok-%d", time.Now().UnixNano()))
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	writeRepoFile(t, stack.homeDir, "hello.txt", "plain workspace\n")

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "非 Git 目录下顶栏更改按钮置灰禁用且文件面板仍可用", func() bool {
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
