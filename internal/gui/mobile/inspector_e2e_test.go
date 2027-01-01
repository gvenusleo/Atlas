package mobile_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

	waitForUI(t, tt, "顶栏出现对称的会话列表与单一工作区入口", func() bool {
		leftRect, hasNav := tt.Find("会话列表")
		rightRect, hasWork := tt.Find("工作区")
		_, hasChanges := tt.Find("更改")
		_, hasFiles := tt.Find("文件")
		return hasNav && hasWork && !hasChanges && !hasFiles &&
			leftRect.X < 20 && rightRect.X+rightRect.W > 370
	})

	// 1. 打开全宽更改抽屉、切换范围、导航上下文件并引用到输入框。
	inspectorSegH := verifyMobileChangesFlow(t, tt)

	// 2. 长按「工作区」直达文件抽屉：目录树、搜索防抖关抽屉不卡死、Markdown 预览/源码与磁盘刷新。
	verifyMobileFilesFlow(t, tt, repo)

	// 3. 发送含引用的消息，验证完整闭环及居中可点击标题与左右按钮的对称布局。
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送引用消息失败：%v", err)
	}
	var titleRect ui.Rect
	waitForUI(t, tt, "引用消息成功发送并显示居中会话操作标题", func() bool {
		leftRect, hasNav := tt.Find("会话列表")
		var hasTitleMenu bool
		titleRect, hasTitleMenu = tt.Find("会话操作")
		rightRect, hasWork := tt.Find("工作区")
		return hasNav && hasTitleMenu && hasWork &&
			titleRect.X >= leftRect.X+leftRect.W &&
			titleRect.X+titleRect.W <= rightRect.X &&
			tt.HasText("@src/main.go") && tt.HasText("@README.md") && tt.HasText("已收到")
	})
	if titleRect.H != 40 || inspectorSegH != titleRect.H {
		t.Fatalf("会话顶栏标题按钮与右侧面板分段控件外框高度应统一为 40 DIP，实际：标题=%.1f 分段=%.1f",
			titleRect.H, inspectorSegH)
	}

	// 4. 在抽屉保持打开态时断连并重启服务端，验证自动重连后抽屉自动刷新出新增改动。
	verifyMobileInspectorOpenReconnect(t, tt, stack, repo)

	assertReactiveHealth(t, tt)
}

func verifyMobileChangesFlow(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("点击工作区入口失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	var segRect ui.Rect
	waitForUI(t, tt, "右侧全宽更改抽屉加载工作区变更列表", func() bool {
		closeBtn, hasClose := tt.Find("关闭工作区面板")
		refreshBtn, hasRefresh := tt.Find("刷新")
		var hasSeg bool
		segRect, hasSeg = tt.Find("工作区面板")
		return hasClose && hasRefresh && hasSeg &&
			closeBtn.X < 20 && refreshBtn.X+refreshBtn.W > 370 &&
			tt.HasText("README.md") && tt.HasText("main.go")
	})
	scopeRect, okScope := tt.Find("审阅范围：未提交")
	flatRect, okFlat := tt.Find("切换为平铺列表")
	changeFilterRect, okFilter := tt.Find("筛选更改路径")
	if !okScope || !okFlat || !okFilter ||
		scopeRect.H != 32 || flatRect.H != 32 || changeFilterRect.H != 40 {
		t.Fatalf("更改工具栏高度不符预期，实际：范围=%.1f 平铺=%.1f 筛选=%.1f",
			scopeRect.H, flatRect.H, changeFilterRect.H)
	}
	// 等待抽屉弹簧动画静止后再校验树状模式缩进与平铺还原差值（depth=1: Space4(16) + mTreeArrowSlot(22) = 38）。
	waitForUI(t, tt, "工作区抽屉弹簧动画静止", func() bool {
		tt.Advance(50 * time.Millisecond)
		return !tt.Animating()
	})
	treeMainRect, okTreeMain := tt.Find("main.go")
	if err := tt.Click("切换为平铺列表"); err != nil {
		t.Fatalf("切换为平铺列表失败：%v", err)
	}
	waitForUI(t, tt, "平铺列表展示目录副文本", func() bool {
		_, ok := tt.Find("切换为目录树")
		return ok && tt.HasText("main.go")
	})
	flatMainRect, okFlatMain := tt.Find("main.go")
	if !okTreeMain || !okFlatMain || math.Abs(float64((treeMainRect.X-flatMainRect.X)-38)) > 1 {
		t.Fatalf("移动端更改树子文件应精确包含层级缩进与目录箭头占位（期望差值 38）：tree=%+v(%v) flat=%+v(%v)",
			treeMainRect, okTreeMain, flatMainRect, okFlatMain)
	}
	if err := tt.Click("切换为目录树"); err != nil {
		t.Fatalf("切回目录树失败：%v", err)
	}
	waitForUI(t, tt, "切回更改目录树", func() bool {
		_, ok := tt.Find("切换为平铺列表")
		return ok && tt.HasText("src")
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
	return segRect.H
}

func verifyMobileFilesFlow(t *testing.T, tt *ui.Tester, repo string) {
	t.Helper()
	// 长按顶栏「工作区」弹出快捷直达菜单并直接进入「文件」页签。
	longPressLabel(t, tt, "工作区")
	waitForUI(t, tt, "长按工作区弹出直达菜单", func() bool {
		changes, hasChanges := tt.AccessNamed("更改")
		_, hasFiles := tt.Find("文件")
		return hasChanges && !changes.Disabled && hasFiles
	})
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("点击工作区快捷菜单中的文件失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "文件面板加载根目录条目", func() bool {
		_, hasSrc := tt.Find("src")
		_, hasReadme := tt.Find("README.md")
		return hasSrc && hasReadme
	})
	fileSearchRect, okFileSearch := tt.Find("搜索工作区文件")
	if !okFileSearch || fileSearchRect.H != 40 {
		t.Fatalf("文件面板搜索框高度应统一为 40 DIP，实际：ok=%v rect=%+v",
			okFileSearch, fileSearchRect)
	}
	if err := tt.Click("src"); err != nil {
		t.Fatalf("展开 src 目录失败：%v", err)
	}
	waitForUI(t, tt, "展开 src 目录懒加载 main.go", func() bool {
		_, hasMain := tt.Find("main.go")
		return hasMain
	})

	// 回归测试：搜索防抖期内立刻关闭抽屉再单击「工作区」重开，应记住文件页签且自动补搜不卡死。
	if err := tt.Focus("搜索工作区文件"); err != nil {
		t.Fatalf("聚焦文件搜索框失败：%v", err)
	}
	tt.Type("main.go")
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("防抖期内关闭抽屉失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("重开工作区抽屉失败：%v", err)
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
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("重开工作区面板失败：%v", err)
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
	// 保持更改列表抽屉处于打开态，经顶栏「工作区」重开并切回「更改」页签与未提交范围，再触发断连与自动重连。
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("打开工作区抽屉失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if _, inFileDetail := tt.Find("返回文件列表"); inFileDetail {
		if err := tt.Click("返回文件列表"); err != nil {
			t.Fatalf("返回文件列表失败：%v", err)
		}
		tt.Advance(200 * time.Millisecond)
	}
	if err := tt.Click("更改"); err != nil {
		t.Fatalf("切换到更改页签失败：%v", err)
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

	waitForUI(t, tt, "顶栏出现工作区入口", func() bool {
		_, ok := tt.Find("工作区")
		return ok
	})
	// 初始 Git 目录下，打开工作区默认进入可用的「更改」页签。
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("打开工作区抽屉失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "初始 Git 目录下更改分段项可用", func() bool {
		info, ok := tt.AccessNamed("更改")
		return ok && !info.Disabled
	})
	if err := tt.Click("关闭工作区面板"); err != nil {
		t.Fatalf("关闭工作区面板失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)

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
	tt.Advance(450 * time.Millisecond)

	// 切换至非 Git 目录后，长按「工作区」中的「更改」响应式置灰，单击「工作区」自动落到文件页签且抽屉内「更改」分段置灰禁用。
	longPressLabel(t, tt, "工作区")
	waitForUI(t, tt, "非 Git 目录下长按工作区菜单中更改项置灰而文件可用", func() bool {
		changes, hasChanges := tt.AccessNamed("更改")
		files, hasFiles := tt.AccessNamed("文件")
		return hasChanges && changes.Disabled && hasFiles && !files.Disabled
	})
	tt.Key(0, ui.KeyEscape)
	tt.Advance(450 * time.Millisecond)

	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("点击工作区入口失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "非 Git 目录单击工作区自动落到文件页签且更改分段置灰", func() bool {
		info, ok := tt.AccessNamed("更改")
		_, hasHello := tt.Find("hello.txt")
		return ok && info.Disabled && hasHello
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

	waitForUI(t, tt, "顶栏出现会话列表与工作区入口", func() bool {
		_, hasNav := tt.Find("会话列表")
		_, hasWork := tt.Find("工作区")
		return hasNav && hasWork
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
	if err := tt.Click("工作区"); err != nil {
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

func TestMobileDrawerSwipeOpenFromWorkspace(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))

	waitForUI(t, tt, "顶栏出现会话列表与工作区入口", func() bool {
		_, hasNav := tt.Find("会话列表")
		_, hasWork := tt.Find("工作区")
		return hasNav && hasWork
	})

	// 主页面中部向右滑动应打开左侧会话抽屉；窗口尺寸变化重建后已打开的抽屉保持可见，关闭后仍可继续右滑拉出。
	tt.FingerDown(ui.Point{X: 100, Y: 360})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 100 + float32(i)*25, Y: 360})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 300, Y: 360})
	tt.Advance(500 * time.Millisecond)
	if _, ok := tt.Find("新建会话"); !ok {
		t.Fatal("主页面右滑未打开左侧会话抽屉")
	}
	tt.Resize(340, 844)
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find("新建会话"); !ok {
		t.Fatal("窗口尺寸变化重建后，已打开的左侧会话抽屉消失")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond)
	tt.FingerDown(ui.Point{X: 80, Y: 360})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 80 + float32(i)*25, Y: 360})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 280, Y: 360})
	tt.Advance(500 * time.Millisecond)
	if _, ok := tt.Find("新建会话"); !ok {
		t.Fatal("窗口尺寸变化重建后，主页面右滑无法再次打开左侧会话抽屉")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond)
	tt.Resize(390, 844)
	tt.Advance(100 * time.Millisecond)

	// 主页面中部向左滑动应打开右侧工作区抽屉；窗口尺寸变化重建后保持可见且后续仍可左滑拉出。
	tt.FingerDown(ui.Point{X: 300, Y: 360})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 300 - float32(i)*25, Y: 360})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 100, Y: 360})
	tt.Advance(500 * time.Millisecond)
	if _, ok := tt.Find("关闭工作区面板"); !ok {
		t.Fatal("主页面左滑未打开右侧工作区抽屉")
	}
	tt.Resize(420, 844)
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find("关闭工作区面板"); !ok {
		t.Fatal("窗口尺寸变化重建后，已打开的右侧工作区抽屉消失")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond)
	tt.FingerDown(ui.Point{X: 320, Y: 360})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 320 - float32(i)*25, Y: 360})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 120, Y: 360})
	tt.Advance(500 * time.Millisecond)
	if _, ok := tt.Find("关闭工作区面板"); !ok {
		t.Fatal("窗口尺寸变化重建后，主页面左滑无法再次打开右侧工作区抽屉")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond)
	tt.Resize(390, 844)
	tt.Advance(100 * time.Millisecond)

	// 打开左侧抽屉进入设置子页后，左右滑均不再打开抽屉。
	if err := tt.Click("会话列表"); err != nil {
		t.Fatalf("打开左侧抽屉失败：%v", err)
	}
	tt.Advance(500 * time.Millisecond)
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("进入设置页失败：%v", err)
	}
	tt.Advance(500 * time.Millisecond)
	tt.FingerDown(ui.Point{X: 12, Y: 360})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 12 + float32(i)*25, Y: 360})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 212, Y: 360})
	tt.Advance(500 * time.Millisecond)
	if _, ok := tt.Find("新建会话"); ok {
		t.Fatal("设置子页右滑意外打开了左侧会话抽屉")
	}
	tt.FingerDown(ui.Point{X: 380, Y: 360})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 380 - float32(i)*25, Y: 360})
		tt.Advance(16 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: 180, Y: 360})
	tt.Advance(500 * time.Millisecond)
	if _, ok := tt.Find("关闭工作区面板"); ok {
		t.Fatal("设置子页左滑意外打开了右侧工作区抽屉")
	}

	// 返回主页后在拖拽拉出右侧抽屉途中发生断连，松手后右侧抽屉应自动收回而不卡在断连打开态。
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("返回主页失败：%v", err)
	}
	tt.Advance(500 * time.Millisecond)
	waitForUI(t, tt, "回到主页恢复工作区入口", func() bool {
		_, ok := tt.Find("工作区")
		return ok
	})
	tt.FingerDown(ui.Point{X: 300, Y: 360})
	for i := 1; i <= 8; i++ {
		tt.FingerMove(ui.Point{X: 300 - float32(i)*25, Y: 360})
		tt.Advance(16 * time.Millisecond)
	}
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	_ = stack.wsServer.Stop(stopCtx)
	cancelStop()
	waitForUI(t, tt, "拖拽中途服务断开后工作区入口隐藏", func() bool {
		_, hasWork := tt.Find("工作区")
		return !hasWork
	})
	tt.FingerUp(ui.Point{X: 100, Y: 360})
	tt.Advance(500 * time.Millisecond)
	if _, ok := tt.Find("关闭工作区面板"); ok {
		t.Fatal("拖拽中途断连后松手，右侧工作区抽屉不应保持打开态")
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
		"[查看新文档行号](docs/fresh.md:5)",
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
	writeRepoFile(t, repo, "docs/fresh.md", "# 新文档\n\n第一段\n\n第五行目标\n")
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
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("重开工作区面板失败：%v", err)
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

	// 6.5 抽屉关闭状态下首次点击带行号的未缓存 Markdown 链接，应保留行号定位并进入源码态，不被手势同步逻辑覆盖。
	clickText("查看新文档行号")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "带行号 Markdown 链接关闭抽屉后首次打开应进入源码态", func() bool {
		_, hasPreview := tt.Find("查看预览")
		_, hasCode := tt.Find("查看源码")
		return hasPreview && !hasCode && tt.HasText("fresh.md")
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

	var hits atomic.Int32
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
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
		"![待补图片](assets/later.png) ![同图引用](assets/later.png)",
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

	// 工作区经已配对的桌面端读取，消息中的回环地址不应触发本机下载。
	waitForUI(t, tt, "工作区图片就绪且缺失图片显示重试按钮", func() bool {
		_, okLocal := tt.AccessByRole(ui.RoleButton, "工作区位图")
		_, okSVG := tt.AccessByRole(ui.RoleButton, "矢量图标")
		_, okNet := tt.Find("网络图片")
		_, okRetry := tt.Find("重试加载图片：待补图片")
		_, okOther := tt.Find("重试加载图片：同图引用")
		return okLocal && okSVG && okNet && okRetry && okOther
	})

	// 点击 SVG 可打开全屏缩放预览并正常关闭。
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

	// 同一段落重复引用缺失图片，补齐文件后只需重试一次。
	writeRepoFile(t, repo, "assets/later.png", string(pngBytes))
	if err := tt.Click("重试加载图片：待补图片"); err != nil {
		t.Fatalf("点击失败重试按钮失败：%v", err)
	}
	waitForUI(t, tt, "重试一次后同一图片的两处引用均可预览", func() bool {
		_, okImg := tt.AccessByRole(ui.RoleButton, "待补图片")
		_, okOther := tt.AccessByRole(ui.RoleButton, "同图引用")
		return okImg && okOther
	})

	// 文件面板的 Markdown 预览也按文档目录解析相对路径图片。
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
		_, okGalleryImg := tt.AccessByRole(ui.RoleButton, "画廊本地图")
		return hasCode && okGalleryImg && !tt.HasText("正在加载：画廊本地图") &&
			!tt.HasText("加载失败（点击重试）：画廊本地图")
	})

	if got := hits.Load(); got != 0 {
		t.Fatalf("自动请求了回环地址图片 %d 次", got)
	}
	assertReactiveHealth(t, tt)
}

func TestMobileInspectorFileExportAndDownload(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	repo := stack.homeDir
	pdfPayload := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	binPayload := []byte{0x00, 0x01, 0x02, 0x89, 0x50, 0x4e, 0xff, 'Z'}
	mdPayload := "# 使用指南\n\n支持导出所有文件。\n"
	writeRepoFile(t, repo, "manual.pdf", string(pdfPayload))
	writeRepoFile(t, repo, "archive.bin", string(binPayload))
	writeRepoFile(t, repo, "README.md", mdPayload)

	app, tt := mountMobileApp(t)
	cacheDir := t.TempDir()
	app.SetDownloadCacheDir(func() (string, error) { return cacheDir, nil })

	type exportCall struct {
		path string
		name string
		data []byte
	}
	var mu sync.Mutex
	var openCalls, saveCalls []exportCall
	var saveStarted, saveRelease chan struct{}
	app.SetOpenLocalFile(func(p string) error {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mu.Lock()
		openCalls = append(openCalls, exportCall{path: p, data: data})
		mu.Unlock()
		return nil
	})
	app.SetSaveLocalFile(func(p, name string) (string, error) {
		mu.Lock()
		started, release := saveStarted, saveRelease
		mu.Unlock()
		if started != nil {
			select {
			case <-started:
			default:
				close(started)
			}
			<-release
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		mu.Lock()
		saveCalls = append(saveCalls, exportCall{path: p, name: name, data: data})
		mu.Unlock()
		return filepath.Join(cacheDir, "exported-"+name), nil
	})

	pairFromLanding(t, tt, stack.newPairingURI(t))
	waitForUI(t, tt, "顶栏工作区入口出现", func() bool {
		_, ok := tt.Find("工作区")
		return ok
	})
	longPressLabel(t, tt, "工作区")
	waitForUI(t, tt, "长按工作区弹出直达菜单", func() bool {
		_, ok := tt.Find("文件")
		return ok
	})
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("从工作区快捷菜单打开文件抽屉失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "根目录列出 PDF、二进制与 Markdown 文件", func() bool {
		_, hasPDF := tt.Find("manual.pdf")
		_, hasBin := tt.Find("archive.bin")
		_, hasMD := tt.Find("README.md")
		return hasPDF && hasBin && hasMD
	})

	// 1. 不可预览的 PDF：显示文件大小、在提示卡片直接提供打开与保存入口，并复用本地缓存。
	if err := tt.Click("manual.pdf"); err != nil {
		t.Fatalf("打开 manual.pdf 失败：%v", err)
	}
	waitForUI(t, tt, "PDF 详情展示提示文案、文件大小及打开/保存按钮", func() bool {
		_, hasOpen := tt.Find("用其他应用打开")
		_, hasSave := tt.Find("保存到本机")
		_, hasMore := tt.Find("文件操作")
		return tt.HasText("移动端暂不支持 PDF 预览") &&
			tt.HasText("文件大小") && hasOpen && hasSave && hasMore
	})
	if err := tt.Click("用其他应用打开"); err != nil {
		t.Fatalf("点击 PDF 用其他应用打开失败：%v", err)
	}
	waitForUI(t, tt, "PDF 下载完成并触发外部打开", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(openCalls) == 1
	})
	mu.Lock()
	pdfOpen := openCalls[0]
	mu.Unlock()
	if filepath.Base(pdfOpen.path) != "manual.pdf" || !bytes.Equal(pdfOpen.data, pdfPayload) {
		t.Fatalf("PDF 下载结果异常：path=%q len=%d", pdfOpen.path, len(pdfOpen.data))
	}

	// 同版本 PDF 点击保存到本机应命中相同缓存路径并弹出保存成功提示。
	if err := tt.Click("保存到本机"); err != nil {
		t.Fatalf("点击 PDF 保存到本机失败：%v", err)
	}
	waitForUI(t, tt, "PDF 保存完成并展示成功 Toast", func() bool {
		mu.Lock()
		n := len(saveCalls)
		mu.Unlock()
		return n == 1 && tt.HasText("已保存到本机")
	})
	mu.Lock()
	pdfSave := saveCalls[0]
	mu.Unlock()
	if pdfSave.path != pdfOpen.path || pdfSave.name != "manual.pdf" ||
		!bytes.Equal(pdfSave.data, pdfPayload) {
		t.Fatalf("PDF 保存应复用同缓存文件并保留建议文件名：got=%+v wantPath=%q",
			pdfSave, pdfOpen.path)
	}

	// 1.5 原生保存弹窗尚未关闭时，快速重复点击不得并发拉起第二个系统弹窗。
	mu.Lock()
	saveStarted = make(chan struct{})
	saveRelease = make(chan struct{})
	mu.Unlock()
	if err := tt.Click("保存到本机"); err != nil {
		t.Fatalf("再次点击保存到本机失败：%v", err)
	}
	waitForUI(t, tt, "原生保存弹窗进入挂起态", func() bool {
		select {
		case <-saveStarted:
			return true
		default:
			return false
		}
	})
	// 在保存对话框仍挂起期间再次点击「用其他应用打开」，应被防重入拦截。
	if err := tt.Click("用其他应用打开"); err != nil {
		t.Fatalf("重入点击用其他应用打开失败：%v", err)
	}
	tt.Advance(100 * time.Millisecond)
	close(saveRelease)
	mu.Lock()
	saveStarted, saveRelease = nil, nil
	mu.Unlock()
	waitForUI(t, tt, "挂起的保存完成且重入点击未触发第二次打开", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saveCalls) == 2 && len(openCalls) == 1
	})

	// 1.6 桌面端文件在磁盘被修改后，未刷新详情页直接导出应下载新版本并更新缓存版本，二次导出直接命中新缓存。
	pdfV2 := []byte("%PDF-1.4\nupdated-second-version-payload-longer\n%%EOF\n")
	writeRepoFile(t, repo, "manual.pdf", string(pdfV2))
	// 需修改不同文件大小且模拟缓存未命中：返回列表再打开 archive.bin 前先给 manual.pdf 跑一次更新导出。
	if err := tt.Click("返回文件列表"); err != nil {
		t.Fatalf("返回文件列表失败：%v", err)
	}
	waitForUI(t, tt, "回到列表准备重开 manual.pdf", func() bool {
		_, ok := tt.Find("manual.pdf")
		return ok
	})
	if err := tt.Click("manual.pdf"); err != nil {
		t.Fatalf("重开 manual.pdf 失败：%v", err)
	}
	wantV2Size := fmt.Sprintf("文件大小 %d B", len(pdfV2))
	waitForUI(t, tt, "manual.pdf 刷新为新版本大小", func() bool {
		return tt.HasText(wantV2Size)
	})
	// 重开后再原地改写磁盘内容（未刷新详情页），验证首次导出下载新内容且二次导出复用新缓存路径。
	pdfV3 := append([]byte("%PDF-1.4\nv3-"), bytes.Repeat([]byte("X"), 2048)...)
	writeRepoFile(t, repo, "manual.pdf", string(pdfV3))
	if err := tt.Click("用其他应用打开"); err != nil {
		t.Fatalf("点击打开 v3 manual.pdf 失败：%v", err)
	}
	waitForUI(t, tt, "下载 v3 manual.pdf 完成", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(openCalls) == 2
	})
	if err := tt.Click("保存到本机"); err != nil {
		t.Fatalf("二次保存 v3 manual.pdf 失败：%v", err)
	}
	waitForUI(t, tt, "二次保存 v3 manual.pdf 完成", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saveCalls) == 3
	})
	mu.Lock()
	v3Open, v3Save := openCalls[1], saveCalls[2]
	mu.Unlock()
	if !bytes.Equal(v3Open.data, pdfV3) || v3Save.path != v3Open.path {
		t.Fatalf("磁盘修改后应同步缓存新版本并复用：openLen=%d want=%d savePath=%q openPath=%q",
			len(v3Open.data), len(pdfV3), v3Save.path, v3Open.path)
	}

	// 2. 不可预览的二进制文件：应回填 Stat 显示大小并支持打开。
	if err := tt.Click("返回文件列表"); err != nil {
		t.Fatalf("返回文件列表失败：%v", err)
	}
	waitForUI(t, tt, "回到文件列表", func() bool {
		_, ok := tt.Find("archive.bin")
		return ok
	})
	if err := tt.Click("archive.bin"); err != nil {
		t.Fatalf("打开 archive.bin 失败：%v", err)
	}
	waitForUI(t, tt, "二进制文件显示大小与打开/保存按钮", func() bool {
		_, hasOpen := tt.Find("用其他应用打开")
		return tt.HasText("不是 UTF-8 文本") && tt.HasText("文件大小") && hasOpen
	})
	if err := tt.Click("用其他应用打开"); err != nil {
		t.Fatalf("点击二进制用其他应用打开失败：%v", err)
	}
	waitForUI(t, tt, "二进制文件完成流式下载并触发打开", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(openCalls) == 3
	})
	mu.Lock()
	binOpen := openCalls[2]
	mu.Unlock()
	if filepath.Base(binOpen.path) != "archive.bin" || !bytes.Equal(binOpen.data, binPayload) {
		t.Fatalf("二进制下载内容异常：path=%q data=%x", binOpen.path, binOpen.data)
	}

	// 3. 可预览的 Markdown 文件：通过顶栏「文件操作」底部 Sheet 同样支持保存到本机。
	if err := tt.Click("返回文件列表"); err != nil {
		t.Fatalf("返回文件列表失败：%v", err)
	}
	waitForUI(t, tt, "回到文件列表看到 README.md", func() bool {
		_, ok := tt.Find("README.md")
		return ok
	})
	if err := tt.Click("README.md"); err != nil {
		t.Fatalf("打开 README.md 失败：%v", err)
	}
	waitForUI(t, tt, "Markdown 详情顶栏显示文件操作按钮", func() bool {
		_, hasMore := tt.Find("文件操作")
		return tt.HasText("使用指南") && hasMore
	})
	if err := tt.Click("文件操作"); err != nil {
		t.Fatalf("点击顶栏文件操作失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	waitForUI(t, tt, "文件操作底部 Sheet 弹出并展示文件大小与导出项", func() bool {
		_, hasOpen := tt.Find("用其他应用打开")
		_, hasSave := tt.Find("保存到本机")
		return hasOpen && hasSave && tt.HasText("文件大小")
	})
	if err := tt.Click("保存到本机"); err != nil {
		t.Fatalf("在文件操作 Sheet 中点击保存到本机失败：%v", err)
	}
	waitForUI(t, tt, "Markdown 文件完成流式下载并保存", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saveCalls) == 4
	})
	mu.Lock()
	mdSave := saveCalls[3]
	mu.Unlock()
	if mdSave.name != "README.md" || string(mdSave.data) != mdPayload {
		t.Fatalf("Markdown 导出结果异常：name=%q data=%q", mdSave.name, string(mdSave.data))
	}

	assertReactiveHealth(t, tt)
}

func TestMobileInspectorListLongPressMenusAndExport(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	repo := stack.homeDir
	setupMobileGitRepo(t, repo)
	writeRepoFile(t, repo, "removed.txt", "to be deleted\n")
	runMobileGit(t, repo, "add", "removed.txt")
	runMobileGit(t, repo, "commit", "-m", "添加待删文件", "--", "removed.txt")
	if err := os.Remove(filepath.Join(repo, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	pdfPayload := []byte("%PDF-1.4\nlist-direct-export\n%%EOF\n")
	writeRepoFile(t, repo, "manual.pdf", string(pdfPayload))

	app, tt := mountMobileApp(t)
	cacheDir := t.TempDir()
	app.SetDownloadCacheDir(func() (string, error) { return cacheDir, nil })

	type exportCall struct {
		path string
		name string
		data []byte
	}
	var mu sync.Mutex
	var openCalls, saveCalls []exportCall
	var copied []string
	app.SetWriteClipboard(func(text string) {
		mu.Lock()
		copied = append(copied, text)
		mu.Unlock()
	})
	app.SetOpenLocalFile(func(p string) error {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mu.Lock()
		openCalls = append(openCalls, exportCall{path: p, data: data})
		mu.Unlock()
		return nil
	})
	app.SetSaveLocalFile(func(p, name string) (string, error) {
		data, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		mu.Lock()
		saveCalls = append(saveCalls, exportCall{path: p, name: name, data: data})
		mu.Unlock()
		return filepath.Join(cacheDir, "saved-"+name), nil
	})

	pairFromLanding(t, tt, stack.newPairingURI(t))
	waitForUI(t, tt, "顶栏工作区入口出现", func() bool {
		_, ok := tt.Find("工作区")
		return ok
	})

	// 1. 文件树目录行长按：展示引用与复制路径，不展示导出项；引用目录回填 @src。
	longPressLabel(t, tt, "工作区")
	waitForUI(t, tt, "长按工作区弹出直达菜单", func() bool {
		_, ok := tt.Find("文件")
		return ok
	})
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("进入文件页签失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "文件树加载 src 与 manual.pdf", func() bool {
		_, hasSrc := tt.Find("src")
		_, hasPDF := tt.Find("manual.pdf")
		return hasSrc && hasPDF
	})
	longPressLabel(t, tt, "src")
	waitForUI(t, tt, "长按目录行弹出只读操作菜单", func() bool {
		_, hasQuote := tt.Find("引用到输入框")
		_, hasDirName := tt.Find("复制目录名")
		_, hasRel := tt.Find("复制相对路径")
		_, hasAbs := tt.Find("复制绝对路径")
		_, hasOpen := tt.Find("用其他应用打开")
		return hasQuote && hasDirName && hasRel && hasAbs && !hasOpen
	})
	if err := tt.Click("引用到输入框"); err != nil {
		t.Fatalf("目录长按引用失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "目录引用关闭抽屉并回填 @src", func() bool {
		_, hasSearch := tt.Find("搜索工作区文件")
		return !hasSearch && strings.Contains(composerValue(tt), "@src")
	})

	// 2. 文件树文件行长按：不进入详情页直接复制路径与流式下载外部打开。
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("重开工作区失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "文件树显示 manual.pdf", func() bool {
		_, ok := tt.Find("manual.pdf")
		return ok
	})
	longPressLabel(t, tt, "manual.pdf")
	waitForUI(t, tt, "长按文件行弹出含导出与复制的操作菜单", func() bool {
		_, hasOpen := tt.Find("用其他应用打开")
		_, hasSave := tt.Find("保存到本机")
		_, hasRel := tt.Find("复制相对路径")
		_, hasName := tt.Find("复制文件名")
		return hasOpen && hasSave && hasRel && hasName
	})
	if err := tt.Click("复制相对路径"); err != nil {
		t.Fatalf("点击复制相对路径失败：%v", err)
	}
	waitForUI(t, tt, "复制相对路径提示已复制到剪贴板", func() bool {
		return tt.HasText("已复制到剪贴板")
	})
	tt.Advance(450 * time.Millisecond)

	longPressLabel(t, tt, "manual.pdf")
	waitForUI(t, tt, "长按 manual.pdf 弹出复制绝对路径", func() bool {
		_, hasAbs := tt.Find("复制绝对路径")
		return hasAbs
	})
	if err := tt.Click("复制绝对路径"); err != nil {
		t.Fatalf("点击复制绝对路径失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	mu.Lock()
	gotCopied := slices.Clone(copied)
	mu.Unlock()
	wantAbs := filepath.Join(repo, "manual.pdf")
	if len(gotCopied) != 2 || gotCopied[0] != "manual.pdf" || gotCopied[1] != wantAbs {
		t.Fatalf("复制路径结果异常：got=%q want=[manual.pdf %s]", gotCopied, wantAbs)
	}

	longPressLabel(t, tt, "manual.pdf")
	waitForUI(t, tt, "再次长按 manual.pdf 弹出操作菜单", func() bool {
		_, hasOpen := tt.Find("用其他应用打开")
		return hasOpen
	})
	if err := tt.Click("用其他应用打开"); err != nil {
		t.Fatalf("列表长按点击用其他应用打开失败：%v", err)
	}
	waitForUI(t, tt, "不进详情页直接完成 manual.pdf 下载并外部打开", func() bool {
		mu.Lock()
		n := len(openCalls)
		mu.Unlock()
		_, inDetail := tt.Find("返回文件列表")
		return n == 1 && !inDetail
	})
	mu.Lock()
	gotPDF := openCalls[0]
	mu.Unlock()
	if filepath.Base(gotPDF.path) != "manual.pdf" || !bytes.Equal(gotPDF.data, pdfPayload) {
		t.Fatalf("列表直接打开内容异常：path=%q len=%d", gotPDF.path, len(gotPDF.data))
	}

	// 3. 文件搜索结果行长按：不进详情页直接保存到本机。
	if err := tt.Focus("搜索工作区文件"); err != nil {
		t.Fatalf("聚焦文件搜索框失败：%v", err)
	}
	tt.Type("main.go")
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "搜索结果出现 src/main.go", func() bool {
		_, ok := tt.Find("src/main.go")
		return ok
	})
	longPressLabel(t, tt, "src/main.go")
	waitForUI(t, tt, "长按搜索结果弹出操作菜单", func() bool {
		_, hasSave := tt.Find("保存到本机")
		return hasSave
	})
	if err := tt.Click("保存到本机"); err != nil {
		t.Fatalf("搜索结果长按点击保存到本机失败：%v", err)
	}
	waitForUI(t, tt, "搜索结果直接保存 src/main.go 成功", func() bool {
		mu.Lock()
		n := len(saveCalls)
		mu.Unlock()
		_, inDetail := tt.Find("返回文件列表")
		return n == 1 && !inDetail && tt.HasText("已保存到本机")
	})
	mu.Lock()
	gotMain := saveCalls[0]
	mu.Unlock()
	if gotMain.name != "main.go" || !strings.Contains(string(gotMain.data), `println("v2")`) {
		t.Fatalf("搜索结果直接保存内容异常：name=%q data=%q", gotMain.name, string(gotMain.data))
	}
	tt.Advance(450 * time.Millisecond)

	// 4. 更改列表（树状与平铺）长按：目录行可复制目录名、已删除文件禁用「在文件面板打开」、存在文件可直达文件面板。
	if err := tt.Click("更改"); err != nil {
		t.Fatalf("切换到更改页签失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "更改列表加载 src 目录、removed.txt 与 src/main.go", func() bool {
		_, hasSrc := tt.Find("src")
		_, hasRemoved := tt.Find("removed.txt")
		_, hasMain := tt.Find("src/main.go")
		return hasSrc && hasRemoved && hasMain
	})
	longPressLabel(t, tt, "src")
	waitForUI(t, tt, "更改树目录行长按弹出操作菜单", func() bool {
		_, hasQuote := tt.Find("引用到输入框")
		_, hasDirName := tt.Find("复制目录名")
		_, hasOpen := tt.Find("在文件面板打开")
		return hasQuote && hasDirName && !hasOpen
	})
	if err := tt.Click("复制目录名"); err != nil {
		t.Fatalf("更改树目录行点击复制目录名失败：%v", err)
	}
	tt.Advance(450 * time.Millisecond)
	mu.Lock()
	lastCopied := copied[len(copied)-1]
	mu.Unlock()
	if lastCopied != "src" {
		t.Fatalf("更改树目录名复制异常：got=%q want=%q", lastCopied, "src")
	}

	longPressLabel(t, tt, "removed.txt")
	waitForUI(t, tt, "已删除更改项长按菜单中在文件面板打开置灰禁用", func() bool {
		openInfo, hasOpen := tt.AccessNamed("在文件面板打开")
		_, hasQuote := tt.Find("引用到输入框")
		return hasOpen && openInfo.Disabled && hasQuote
	})
	if err := tt.Click("引用到输入框"); err != nil {
		t.Fatalf("已删除更改项点击引用失败：%v", err)
	}
	tt.Advance(400 * time.Millisecond)
	waitForUI(t, tt, "更改项引用回填 @removed.txt", func() bool {
		return strings.Contains(composerValue(tt), "@removed.txt")
	})

	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("重开工作区抽屉失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "回到更改列表", func() bool {
		_, ok := tt.Find("切换为平铺列表")
		return ok
	})
	if err := tt.Click("切换为平铺列表"); err != nil {
		t.Fatalf("切换为平铺列表失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	longPressLabel(t, tt, "src/main.go")
	waitForUI(t, tt, "平铺更改项长按弹出菜单且在文件面板打开可用", func() bool {
		openInfo, hasOpen := tt.AccessNamed("在文件面板打开")
		return hasOpen && !openInfo.Disabled
	})
	if err := tt.Click("在文件面板打开"); err != nil {
		t.Fatalf("点击在文件面板打开失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "从更改列表长按直达文件面板展示 src/main.go 详情", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		return hasBack && tt.HasText("main.go") && tt.HasText("只读")
	})

	assertReactiveHealth(t, tt)
}

func TestMobileInspectorListExportEdgeCases(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSEText(w, "ok")
	}))
	t.Cleanup(llm.Close)

	stack := setupRemoteStack(t, llm.URL)
	repo := stack.homeDir
	setupMobileGitRepo(t, repo)
	writeRepoFile(t, repo, "recover.txt", string([]byte{0x00, 0x01, 0x02, 0xff}))
	writeRepoFile(t, repo, "vanish.bin", "temp-bytes")
	backslashName := `foo\bar.txt`
	if runtime.GOOS != "windows" {
		writeRepoFile(t, repo, backslashName, "backslash ok\n")
	}

	app, tt := mountMobileApp(t)
	cacheDir := t.TempDir()
	app.SetDownloadCacheDir(func() (string, error) { return cacheDir, nil })

	type savedItem struct {
		name string
		data []byte
	}
	var mu sync.Mutex
	var openCount int
	var saved []savedItem
	var copied []string
	app.SetWriteClipboard(func(text string) {
		mu.Lock()
		copied = append(copied, text)
		mu.Unlock()
	})
	app.SetOpenLocalFile(func(p string) error {
		mu.Lock()
		openCount++
		mu.Unlock()
		return nil
	})
	app.SetSaveLocalFile(func(p, name string) (string, error) {
		data, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		mu.Lock()
		saved = append(saved, savedItem{name: name, data: data})
		mu.Unlock()
		return filepath.Join(cacheDir, "saved-"+name), nil
	})

	pairFromLanding(t, tt, stack.newPairingURI(t))
	waitForUI(t, tt, "顶栏工作区入口出现", func() bool {
		_, ok := tt.Find("工作区")
		return ok
	})
	longPressLabel(t, tt, "工作区")
	waitForUI(t, tt, "工作区菜单出现文件", func() bool {
		_, ok := tt.Find("文件")
		return ok
	})
	if err := tt.Click("文件"); err != nil {
		t.Fatalf("打开文件页签失败：%v", err)
	}
	tt.Advance(350 * time.Millisecond)
	waitForUI(t, tt, "文件树加载 recover.txt、vanish.bin 与反斜杠文件名", func() bool {
		_, ok1 := tt.Find("recover.txt")
		_, ok2 := tt.Find("vanish.bin")
		if runtime.GOOS == "windows" {
			return ok1 && ok2
		}
		_, ok3 := tt.Find(backslashName)
		return ok1 && ok2 && ok3
	})

	// 1. 回归测试：非文本 FileNote 替换成合法文本后，经列表导出不得污染 fv.stat 导致重开详情永久卡在旧提示。
	if err := tt.Click("recover.txt"); err != nil {
		t.Fatalf("打开 recover.txt 失败：%v", err)
	}
	waitForUI(t, tt, "recover.txt 初始展示非 UTF-8 文本提示", func() bool {
		return tt.HasText("不是 UTF-8 文本")
	})
	if err := tt.Click("返回文件列表"); err != nil {
		t.Fatalf("返回文件列表失败：%v", err)
	}
	waitForUI(t, tt, "回到文件列表", func() bool {
		_, ok := tt.Find("recover.txt")
		return ok
	})
	writeRepoFile(t, repo, "recover.txt", "恢复后的合法文本\n")
	longPressLabel(t, tt, "recover.txt")
	waitForUI(t, tt, "长按 recover.txt 弹出保存到本机", func() bool {
		_, ok := tt.Find("保存到本机")
		return ok
	})
	if err := tt.Click("保存到本机"); err != nil {
		t.Fatalf("列表保存 recover.txt 失败：%v", err)
	}
	waitForUI(t, tt, "列表保存 recover.txt 完成", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saved) == 1
	})
	tt.Advance(450 * time.Millisecond)
	if err := tt.Click("recover.txt"); err != nil {
		t.Fatalf("重开 recover.txt 详情失败：%v", err)
	}
	waitForUI(t, tt, "重开 recover.txt 应加载最新源码而非停留在旧 FileNote", func() bool {
		_, hasBack := tt.Find("返回文件列表")
		return hasBack && !tt.HasText("不是 UTF-8 文本") && tt.HasText("只读")
	})
	if err := tt.Click("返回文件列表"); err != nil {
		t.Fatalf("返回文件列表失败：%v", err)
	}
	waitForUI(t, tt, "回到文件列表准备测试边界导出", func() bool {
		_, ok := tt.Find("vanish.bin")
		return ok
	})

	// 2. 回归测试：Unix 字面反斜杠文件名保留完整名称、路径与安全下载名。
	if runtime.GOOS != "windows" {
		longPressLabel(t, tt, backslashName)
		waitForUI(t, tt, "长按反斜杠文件名弹出菜单且标题保留完整文件名", func() bool {
			_, hasName := tt.Find("复制文件名")
			_, hasAbs := tt.Find("复制绝对路径")
			return hasName && hasAbs && tt.HasText(backslashName)
		})
		if err := tt.Click("复制文件名"); err != nil {
			t.Fatalf("点击复制文件名失败：%v", err)
		}
		tt.Advance(450 * time.Millisecond)
		longPressLabel(t, tt, backslashName)
		waitForUI(t, tt, "再次长按反斜杠文件名", func() bool {
			_, ok := tt.Find("复制绝对路径")
			return ok
		})
		if err := tt.Click("复制绝对路径"); err != nil {
			t.Fatalf("点击复制绝对路径失败：%v", err)
		}
		tt.Advance(450 * time.Millisecond)
		longPressLabel(t, tt, backslashName)
		waitForUI(t, tt, "第三次长按反斜杠文件名准备保存", func() bool {
			_, ok := tt.Find("保存到本机")
			return ok
		})
		if err := tt.Click("保存到本机"); err != nil {
			t.Fatalf("保存反斜杠文件失败：%v", err)
		}
		waitForUI(t, tt, "反斜杠文件保存完成", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(saved) == 2
		})
		tt.Advance(450 * time.Millisecond)
		mu.Lock()
		gotCopied := slices.Clone(copied)
		gotBackslashSave := saved[1]
		mu.Unlock()
		wantBackslashAbs := filepath.Join(repo, backslashName)
		if len(gotCopied) != 2 || gotCopied[0] != backslashName || gotCopied[1] != wantBackslashAbs {
			t.Fatalf("反斜杠文件复制结果异常：got=%q want=[%q %q]",
				gotCopied, backslashName, wantBackslashAbs)
		}
		if gotBackslashSave.name != "foo_bar.txt" || string(gotBackslashSave.data) != "backslash ok\n" {
			t.Fatalf("反斜杠文件保存结果异常：name=%q data=%q",
				gotBackslashSave.name, string(gotBackslashSave.data))
		}
	}

	// 3. 回归测试：下载不存在文件时错误 Toast 不重复拼接「下载文件失败：」。
	if err := os.Remove(filepath.Join(repo, "vanish.bin")); err != nil {
		t.Fatal(err)
	}
	longPressLabel(t, tt, "vanish.bin")
	waitForUI(t, tt, "长按 vanish.bin 弹出用其他应用打开", func() bool {
		_, ok := tt.Find("用其他应用打开")
		return ok
	})
	if err := tt.Click("用其他应用打开"); err != nil {
		t.Fatalf("点击 vanish.bin 用其他应用打开失败：%v", err)
	}
	waitForUI(t, tt, "vanish.bin 展示单前缀下载失败 Toast", func() bool {
		return tt.HasText("下载文件失败：") && !tt.HasText("下载文件失败：下载文件失败：")
	})
	tt.Advance(450 * time.Millisecond)

	// 4. 回归测试：菜单退场动画期间误点导出项不得触发下载或残留进度条。
	longPressLabel(t, tt, "recover.txt")
	waitForUI(t, tt, "长按 recover.txt 弹出操作菜单", func() bool {
		_, hasQuote := tt.Find("引用到输入框")
		_, hasOpen := tt.Find("用其他应用打开")
		return hasQuote && hasOpen
	})
	openRect, _ := tt.Find("用其他应用打开")
	if err := tt.Click("引用到输入框"); err != nil {
		t.Fatalf("点击引用到输入框失败：%v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.ClickAt(ui.Point{X: openRect.X + openRect.W/2, Y: openRect.Y + openRect.H/2})
	tt.Advance(500 * time.Millisecond)
	if err := tt.Click("工作区"); err != nil {
		t.Fatalf("重开工作区失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	mu.Lock()
	gotOpens := openCount
	mu.Unlock()
	if gotOpens != 0 || tt.HasText("正在下载") {
		t.Fatalf("退场动画期间误点不应触发下载或残留进度条：openCount=%d texts=%q",
			gotOpens, tt.Texts())
	}

	// 5. 回归测试：断连后更改列表长按菜单中「在文件面板打开」须响应式置灰禁用。
	if err := tt.Click("更改"); err != nil {
		t.Fatalf("切换到更改页签失败：%v", err)
	}
	tt.Advance(300 * time.Millisecond)
	waitForUI(t, tt, "更改列表加载 src/main.go", func() bool {
		_, ok := tt.Find("src/main.go")
		return ok
	})
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
	_ = stack.wsServer.Stop(stopCtx)
	cancelStop()
	tt.Advance(300 * time.Millisecond)
	longPressLabel(t, tt, "src/main.go")
	waitForUI(t, tt, "断连后长按更改项的在文件面板打开按钮置灰禁用", func() bool {
		info, ok := tt.AccessNamed("在文件面板打开")
		return ok && info.Disabled
	})

	assertReactiveHealth(t, tt)
}
