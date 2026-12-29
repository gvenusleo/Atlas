package mobile_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// 从另一连接整理外部会话时，手机应保留当前视图，且远端列表刷新不能复活归档项。
func TestMobileSidebarHistoryE2E(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSEText(w, "核对完成")
	}))
	t.Cleanup(server.Close)
	cwd := t.TempDir()
	history := func(id, title string, days int) acp.SessionInfo {
		return acp.SessionInfo{
			SessionId: acp.SessionId(id), Cwd: cwd, Title: new(title),
			UpdatedAt: new(time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339)),
		}
	}
	ag := newFakeMobileACPAgent([]acp.SessionInfo{
		history("weekly", "整理周报", 4), history("monthly", "整理月报", 15),
		history("older", "查阅旧记录", 45),
	}, "已核对")
	stack := setupRemoteStackWithACP(t, server.URL, ag, cwd, nil)
	seedSessionTurns(t, stack.hub, cwd, "本地会话", 1)
	peer := stack.hub.Connect(nil)
	if err := peer.ReconnectAgent(t.Context(), protocol.ReconnectAgentRequest{AgentID: "ext"}); err != nil {
		t.Fatal(err)
	}
	_, tt := mountMobileApp(t)
	pairFromLanding(t, tt, stack.newPairingURI(t))
	openDrawer(t, tt)
	waitForUI(t, tt, "内置与外部会话混排", func() bool {
		return tt.HasText("本地会话-1") && tt.HasText("查阅旧记录")
	})
	tapDrawer(t, tt, "会话视图", "按时间", "完成")
	for _, label := range []string{"过去 7 天", "过去 30 天", "更早"} {
		if !tt.HasExactText(label) {
			t.Fatalf("缺少日期分组 %q，当前列表 %q", label, tt.Texts())
		}
	}
	tapDrawer(t, tt, "会话视图", "按 Agent", "完成")
	if _, ok := tt.Find("切换分组 ExtCoder"); !ok {
		t.Fatalf("外部会话未按 Agent 聚合：%q", tt.Texts())
	}
	list, err := peer.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range list.Sessions {
		if info.Title == "整理周报" {
			err = peer.OrganizeSession(t.Context(), protocol.OrganizeSessionRequest{
				SessionID: info.SessionID, Archived: new(true),
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	waitForUI(t, tt, "按 Agent 浏览时收到归档通知", func() bool {
		return tt.HasText("整理月报") && !tt.HasText("整理周报")
	})
	tapDrawer(t, tt, "会话视图", "已归档", "完成")
	if !tt.HasText("整理周报") || tt.HasText("整理月报") || tt.HasText("本地会话-1") {
		t.Fatalf("归档列表混入其他会话：%q", tt.Texts())
	}
	assertReactiveHealth(t, tt)
}
