package desktop_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func sidebarMenu(t *testing.T, tt *ui.Tester, label string, path ...string) {
	t.Helper()
	if label == "会话视图" {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	} else {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("未找到 %s：%v", label, tt.Texts())
		}
		tt.RightClickAt(r.Center())
	}
	if len(path) > 0 {
		if err := tt.ChooseMenuItem(path...); err != nil {
			t.Fatalf("选择 %v 失败：%v，菜单 %v", path, err, tt.Menu())
		}
	}
}

func TestDesktopSidebarOrganizationE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeGUISSEText(w, "已核对清单")
	}))
	t.Cleanup(server.Close)
	home, dir, db := setupGUIEnv(t, server.URL)
	_, tt, h := mountHeadlessGUI(t, dir, db)
	seedCompletedSessions(t, h, home)
	waitForUI(t, tt, "远端会话", func() bool { return tt.HasText("你好") })
	sidebarMenu(t, tt, "会话视图", "筛选", "未读")
	waitForUI(t, tt, "未读会话", func() bool { return tt.HasText("你好") && tt.HasText("未读") })
	sidebarMenu(t, tt, filepath.Base(home))
	if slices.Contains(tt.Menu(), "删除组内所有会话…") {
		t.Fatal("筛选时仍可删除整组会话")
	}
	tt.CloseMenu()
	sidebarMenu(t, tt, "你好", "标为已读")
	waitForUI(t, tt, "已读后退出筛选结果", func() bool { return !tt.HasText("你好") })
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatal(err)
	}
	sidebarMenu(t, tt, "你好", "置顶")
	waitForUI(t, tt, "会话移至置顶组", func() bool {
		return tt.HasText("已置顶") && !tt.HasText(filepath.Base(home))
	})
	sidebarMenu(t, tt, "你好", "归档")
	waitForUI(t, tt, "归档后移出列表", func() bool { return !tt.HasText("你好") })
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("你好")
	waitForUI(t, tt, "启动器区分归档", func() bool {
		return tt.HasText("已归档") && tt.HasText("你好")
	})
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	sidebarMenu(t, tt, "会话视图", "筛选", "已归档")
	sidebarMenu(t, tt, "你好", "恢复")
	waitForUI(t, tt, "恢复后退出归档", func() bool { return !tt.HasText("你好") })
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatal(err)
	}
	sidebarMenu(t, tt, "会话视图", "自定义组")
	sidebarMenu(t, tt, "你好", "移入组", "新建组并移入…")
	tt.Type("发版核对")
	tt.Key(0, ui.KeyEnter)
	waitForUI(t, tt, "创建自定义组", func() bool { return tt.HasText("发版核对") })
	sidebarMenu(t, tt, "发版核对")
	if slices.Contains(tt.Menu(), "删除组内所有会话…") || slices.Contains(tt.Menu(), "复制目录路径") {
		t.Fatalf("自定义组包含项目操作：%v", tt.Menu())
	}
	tt.CloseMenu()
	sidebarMenu(t, tt, "发版核对", "解散组…")
	if err := tt.Click("解散组"); err != nil {
		t.Fatal(err)
	}
	waitForUI(t, tt, "解散后保留会话", func() bool {
		return tt.HasText("你好") && !tt.HasText("发版核对")
	})
	assertUIReactiveHealth(t, tt)
}
