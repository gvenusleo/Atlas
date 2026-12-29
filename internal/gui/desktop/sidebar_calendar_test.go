package desktop_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// 没有会话增量时，跨过当地午夜也应重新分组，不能等下一次收发消息。
func TestDesktopSidebarCalendarE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeGUISSEText(w, "已完成")
	}))
	t.Cleanup(server.Close)
	home, dir, db := setupGUIEnv(t, server.URL)
	app, tt, h := mountHeadlessGUI(t, dir, db)
	seedCompletedSessions(t, h, home)
	peer := h.Connect(nil)
	list, err := peer.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil || len(list.Sessions) != 1 {
		t.Fatalf("读取会话时间失败：%v，%v", list, err)
	}
	var days atomic.Int32
	at := list.Sessions[0].UpdatedAt.Local()
	app.SetClock(func() time.Time { return at.AddDate(0, 0, int(days.Load())) })
	waitForUI(t, tt, "会话载入", func() bool { return tt.HasExactText("你好") })
	sidebarMenu(t, tt, "会话视图", "按时间")
	for _, step := range []struct {
		days  int32
		label string
	}{{0, "今天"}, {1, "昨天"}, {6, "过去 7 天"}, {7, "过去 30 天"}, {30, "更早"}} {
		days.Store(step.days)
		tt.Advance(time.Minute)
		if !tt.HasExactText(step.label) || !tt.HasExactText("你好") {
			t.Fatalf("第 %d 天应显示在 %s，当前列表 %q", step.days, step.label, tt.Texts())
		}
	}
	sidebarMenu(t, tt, "会话视图", "按状态")
	waitForUI(t, tt, "切换分组保留未读会话", func() bool {
		return tt.HasExactText("未读") && tt.HasExactText("你好") && !tt.HasExactText("更早")
	})
	assertUIReactiveHealth(t, tt)
}
