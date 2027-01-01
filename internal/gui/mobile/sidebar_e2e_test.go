package mobile_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gvenusleo/atlas/internal/protocol"
)

func tapDrawer(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := tt.Click(label); err != nil {
			t.Fatalf("点击 %q 失败：%v，当前文本 %q", label, err, tt.Texts())
		}
		tt.Advance(450 * time.Millisecond)
	}
}

func TestMobileSidebarViewE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSEText(w, "已完成")
	}))
	t.Cleanup(server.Close)
	stack := setupRemoteStack(t, server.URL)
	for _, name := range []string{"alpha", "beta"} {
		cwd := filepath.Join(stack.homeDir, name)
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		seedSessionTurns(t, stack.hub, cwd, "检查"+name, 1)
	}
	path := filepath.Join(t.TempDir(), "prefs.json")
	_, tt, closeApp := mountMobileAppWithPrefs(t, path)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	openDrawer(t, tt)
	waitForUI(t, tt, "显示最近会话", func() bool { return tt.HasText("检查alpha-1") })
	if _, grouped := tt.Find("切换分组 alpha"); grouped || !tt.HasExactText("最近更新") {
		t.Fatalf("新用户应默认按最近更新平铺：%q", tt.Texts())
	}
	tapDrawer(t, tt, "会话视图", "按项目", "手动排序", "紧凑", "完成")
	longPressLabel(t, tt, "切换分组 alpha")
	tapDrawer(t, tt, "上移项目")
	tapDrawer(t, tt, "会话视图", "全部折叠", "完成")
	if tt.HasText("检查alpha-1") || tt.HasText("检查beta-1") {
		t.Fatal("全部折叠后仍显示会话")
	}
	assertReactiveHealth(t, tt)
	closeApp()

	_, tt, _ = mountMobileAppWithPrefs(t, path)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	openDrawer(t, tt)
	waitForUI(t, tt, "重启恢复手动顺序和折叠状态", func() bool {
		a, okA := tt.Find("切换分组 alpha")
		b, okB := tt.Find("切换分组 beta")
		return okA && okB && a.Y < b.Y && !tt.HasText("检查alpha-1")
	})
	tapDrawer(t, tt, "会话视图", "全部展开", "异常", "完成")
	if tt.HasText("检查beta-1") || !tt.HasExactText("异常") {
		t.Fatalf("筛选未生效：%q", tt.Texts())
	}
	tapDrawer(t, tt, "清除筛选")
	waitForUI(t, tt, "清除筛选后显示会话", func() bool { return tt.HasText("检查beta-1") })
	assertReactiveHealth(t, tt)
}

func TestMobileSidebarOrganizeE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSEText(w, "已完成")
	}))
	t.Cleanup(server.Close)
	stack := setupRemoteStack(t, server.URL)
	seedSessionTurns(t, stack.hub, stack.homeDir, "整理目标", 1)

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	openDrawer(t, tt)
	waitForUI(t, tt, "载入会话", func() bool { return tt.HasText("整理目标-1") })

	// 1. 置顶、标为已读、新建自定义分组并在自定义组视图中重命名与解散。
	longPressLabel(t, tt, "整理目标-1")
	tapDrawer(t, tt, "置顶")
	waitForUI(t, tt, "出现已置顶分组", func() bool { return tt.HasExactText("已置顶") })

	longPressLabel(t, tt, "整理目标-1")
	tapDrawer(t, tt, "标为已读")
	tapDrawer(t, tt, "会话视图", "未读", "完成")
	if tt.HasText("整理目标-1") {
		t.Fatal("标为已读后仍留在未读筛选结果中")
	}
	tapDrawer(t, tt, "清除筛选")

	longPressLabel(t, tt, "整理目标-1")
	tapDrawer(t, tt, "取消置顶")
	waitForUI(t, tt, "取消置顶后移出已置顶", func() bool { return !tt.HasExactText("已置顶") })

	longPressLabel(t, tt, "整理目标-1")
	tapDrawer(t, tt, "移入组…", "新建组并移入…")
	tt.Type("发布清单")
	tt.Frame()
	tapDrawer(t, tt, "保存")
	tapDrawer(t, tt, "会话视图", "自定义组", "完成")
	waitForUI(t, tt, "进入新建自定义分组", func() bool {
		_, ok := tt.Find("切换分组 发布清单")
		return ok
	})

	longPressLabel(t, tt, "切换分组 发布清单")
	tapDrawer(t, tt, "解散组…", "解散组")
	waitForUI(t, tt, "解散分组后保留会话", func() bool {
		_, hasCustom := tt.Find("切换分组 发布清单")
		return !hasCustom && tt.HasText("整理目标-1")
	})

	// 2. 全部归档后显示引导空态，空搜索不显示、关键词搜索显示「已归档」，并可一键查看归档与恢复。
	longPressLabel(t, tt, "整理目标-1")
	tapDrawer(t, tt, "归档")
	waitForUI(t, tt, "全部归档后显示引导空态", func() bool {
		return !tt.HasText("整理目标-1") && tt.HasText("所有会话均已归档") && tt.HasText("查看已归档")
	})

	tapDrawer(t, tt, "搜索")
	if tt.HasText("整理目标-1") {
		t.Fatal("空关键词搜索不应列出已归档会话")
	}
	tt.Type("整理目标")
	tt.Frame()
	waitForUI(t, tt, "关键词搜索命中已归档会话", func() bool {
		return tt.HasText("整理目标-1") && tt.HasExactText("已归档")
	})
	tapDrawer(t, tt, "取消")
	openDrawer(t, tt)

	tapDrawer(t, tt, "查看已归档")
	waitForUI(t, tt, "归档视图显示会话", func() bool { return tt.HasText("整理目标-1") })
	longPressLabel(t, tt, "整理目标-1")
	tapDrawer(t, tt, "恢复")
	waitForUI(t, tt, "恢复后归档视图显示空态", func() bool {
		return !tt.HasText("整理目标-1") && tt.HasText("没有已归档的会话")
	})
	assertReactiveHealth(t, tt)
}

func TestMobileSidebarStatusIndicatorAlignmentE2E(t *testing.T) {
	var block atomic.Bool
	blocked := make(chan struct{}, 1)
	release := make(chan struct{})
	closeRelease := func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if block.Load() {
			select {
			case blocked <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		writeSSEText(w, "已完成")
	}))
	t.Cleanup(server.Close)
	t.Cleanup(closeRelease)

	stack := setupRemoteStack(t, server.URL)
	seedSessionTurns(t, stack.hub, stack.homeDir, "未读会话", 1)

	block.Store(true)
	svc := stack.hub.Connect(&turnDoneSubscriber{done: make(chan struct{}, 1)})
	resp, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: stack.homeDir})
	if err != nil {
		t.Fatalf("新建运行中会话失败：%v", err)
	}
	t.Cleanup(func() {
		req := protocol.CloseSessionRequest{SessionID: resp.SessionID}
		_ = svc.CloseSession(context.Background(), req)
	})
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: resp.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("运行中会话")},
	}); err != nil {
		t.Fatalf("启动运行中会话失败：%v", err)
	}
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("等待运行中会话进入阻塞超时")
	}

	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	openDrawer(t, tt)
	var runRect, unreadRect ui.Rect
	waitForUI(t, tt, "抽屉同时展示运行中脉动与未读圆点", func() bool {
		r1, ok1 := tt.Find("运行中")
		r2, ok2 := tt.Find("未读")
		if ok1 && ok2 && r1.W > 0 && r2.W > 0 {
			runRect, unreadRect = r1, r2
			return true
		}
		return false
	})

	runCenterX := runRect.X + runRect.W/2
	unreadCenterX := unreadRect.X + unreadRect.W/2
	if math.Abs(float64(runCenterX-unreadCenterX)) > 0.5 {
		t.Fatalf("抽屉行尾运行中脉动中心 X=%.2f (rect=%+v) 与未读状态点中心 X=%.2f (rect=%+v) 未对齐",
			runCenterX, runRect, unreadCenterX, unreadRect)
	}
	closeRelease()
	assertReactiveHealth(t, tt)
}
