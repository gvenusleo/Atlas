package hub_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/acpclient"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/core"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/store"
)

type stubAgent struct {
	mu           sync.Mutex
	conn         *acp.AgentSideConnection
	withListDel  bool
	nextID       string
	listSessions []acp.SessionInfo
	infinitePage bool
	deletedIDs   []string
	onPrompt     func(context.Context)
}

func (a *stubAgent) Initialize(
	_ context.Context, _ acp.InitializeRequest,
) (acp.InitializeResponse, error) {
	caps := acp.AgentCapabilities{LoadSession: true}
	if a.withListDel {
		caps.SessionCapabilities = acp.SessionCapabilities{
			List:   &acp.SessionListCapabilities{},
			Delete: &acp.SessionDeleteCapabilities{},
		}
	}
	return acp.InitializeResponse{
		ProtocolVersion:   acp.ProtocolVersionNumber,
		AgentInfo:         &acp.Implementation{Name: "StubACP", Version: "0.1.0"},
		AgentCapabilities: caps,
	}, nil
}

func (a *stubAgent) Authenticate(
	_ context.Context, _ acp.AuthenticateRequest,
) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}

func (a *stubAgent) Logout(
	_ context.Context, _ acp.LogoutRequest,
) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}

func (a *stubAgent) NewSession(
	_ context.Context, _ acp.NewSessionRequest,
) (acp.NewSessionResponse, error) {
	a.mu.Lock()
	id := a.nextID
	if id == "" {
		id = "r-1"
	}
	a.mu.Unlock()
	return acp.NewSessionResponse{SessionId: acp.SessionId(id)}, nil
}

func (a *stubAgent) LoadSession(
	_ context.Context, _ acp.LoadSessionRequest,
) (acp.LoadSessionResponse, error) {
	return acp.LoadSessionResponse{}, nil
}

func (a *stubAgent) ResumeSession(
	_ context.Context, _ acp.ResumeSessionRequest,
) (acp.ResumeSessionResponse, error) {
	return acp.ResumeSessionResponse{}, nil
}

func (a *stubAgent) ListSessions(
	_ context.Context, params acp.ListSessionsRequest,
) (acp.ListSessionsResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.infinitePage {
		page := 0
		if params.Cursor != nil {
			page, _ = strconv.Atoi(*params.Cursor)
		}
		next := strconv.Itoa(page + 1)
		return acp.ListSessionsResponse{
			Sessions: []acp.SessionInfo{{
				SessionId: acp.SessionId("p-" + strconv.Itoa(page)), Cwd: "/tmp",
			}},
			NextCursor: &next,
		}, nil
	}
	return acp.ListSessionsResponse{Sessions: a.listSessions}, nil
}

func (a *stubAgent) CloseSession(
	_ context.Context, _ acp.CloseSessionRequest,
) (acp.CloseSessionResponse, error) {
	return acp.CloseSessionResponse{}, nil
}

func (a *stubAgent) DeleteSession(
	_ context.Context, params acp.DeleteSessionRequest,
) (acp.DeleteSessionResponse, error) {
	a.mu.Lock()
	a.deletedIDs = append(a.deletedIDs, string(params.SessionId))
	a.mu.Unlock()
	return acp.DeleteSessionResponse{}, nil
}

func (a *stubAgent) SetSessionConfigOption(
	_ context.Context, _ acp.SetSessionConfigOptionRequest,
) (acp.SetSessionConfigOptionResponse, error) {
	return acp.SetSessionConfigOptionResponse{}, nil
}

func (a *stubAgent) SetSessionMode(
	_ context.Context, _ acp.SetSessionModeRequest,
) (acp.SetSessionModeResponse, error) {
	return acp.SetSessionModeResponse{}, nil
}

func (a *stubAgent) Cancel(_ context.Context, _ acp.CancelNotification) error { return nil }

func (a *stubAgent) Prompt(
	ctx context.Context, params acp.PromptRequest,
) (acp.PromptResponse, error) {
	a.mu.Lock()
	hook := a.onPrompt
	a.mu.Unlock()
	if hook != nil {
		hook(ctx)
	}
	_ = a.conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: params.SessionId,
		Update: acp.SessionUpdate{
			AgentMessageChunk: &acp.SessionUpdateAgentMessageChunk{
				SessionUpdate: "agent_message_chunk", Content: acp.TextBlock("ok"),
			},
		},
	})
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

type subFunc func(protocol.Notification)

func (f subFunc) Receive(n protocol.Notification) { f(n) }

func openRealCore(t *testing.T, dbPath string) *core.Core {
	t.Helper()
	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

func TestHubRoutingIndexPersistenceAndReload(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	dir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.AgentsConfig{
		DefaultAgent: "stub",
		Agents: []config.AgentConfig{{
			ID: "stub", Name: "Stub Agent", Command: "stub", Enabled: true,
		}},
	}
	snap, err := config.SaveAgents(dir, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 通过真实 SQLite 写入一条内置会话，验证 Hub 聚合真实内置 core 与外部 ACP 会话。
	dbPath := filepath.Join(dir, "atlas.db")
	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Create(t.Context(), store.Info{
		ID: "builtin-1", Cwd: "/tmp", Title: "内置会话", Model: "p/m",
	}, store.Entry{Kind: "user", Body: `{"content":[{"type":"text","text":"hi"}]}`}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	c := openRealCore(t, dbPath)

	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		ag := &stubAgent{}
		ag.conn = acp.NewAgentSideConnection(ag, a2cW, c2aR)
		return &acpclient.Transport{
			Stdin:  c2aW,
			Stdout: a2cR,
			Close: func() error {
				_ = c2aW.Close()
				_ = a2cW.Close()
				return nil
			},
		}, nil
	}

	done := make(chan string, 4)
	h := hub.New(c.Connect, hub.Options{ConfigDir: dir, Dial: dial})
	defer func() { _ = h.Close(context.Background()) }()

	svc := h.Connect(subFunc(func(n protocol.Notification) {
		if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
			done <- n.SessionID
		}
	}))

	ctx := t.Context()
	agentsResp, err := svc.ListAgents(ctx, protocol.ListAgentsRequest{})
	if err != nil || len(agentsResp.Agents) != 2 || !agentsResp.Agents[1].Default {
		t.Fatalf("ListAgents 异常：err=%v agents=%+v", err, agentsResp.Agents)
	}

	cwd := t.TempDir()
	created, err := svc.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd, AgentID: "stub"})
	if err != nil || created.SessionID != "acp:stub:r-1" {
		t.Fatalf("新建外部会话 ID 异常：err=%v id=%q", err, created.SessionID)
	}
	if _, err := svc.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("测试消息")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-done:
		if id != "acp:stub:r-1" {
			t.Fatalf("通知会话 ID 未加命名空间前缀：%q", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待运行结束超时")
	}

	for _, id := range []string{"builtin-1", created.SessionID} {
		if err := svc.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
			SessionID: id, Group: new("跨项目"), Pinned: new(true),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		Group: new("跨项目"), RenameGroupTo: new("新组名"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: created.SessionID, Group: new("保留组"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		Group: new("新组名"), RenameGroupTo: new("保留组"),
	}); err == nil {
		t.Fatal("重命名为已存在的自定义组不应静默合并")
	}
	if err := svc.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: created.SessionID, Group: new("新组名"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: created.SessionID, Archived: new(true),
	}); err != nil {
		t.Fatal(err)
	}

	// 新建第二个 Hub 验证本地索引无需启动子进程即可合并列出内置与外部会话。
	h2 := hub.New(c.Connect, hub.Options{
		ConfigDir: dir,
		Dial: func(context.Context, config.AgentConfig) (*acpclient.Transport, error) {
			t.Fatal("列出本地索引会话不应冷启动外部子进程")
			return nil, nil
		},
	})
	defer func() { _ = h2.Close(context.Background()) }()
	svc2 := h2.Connect(subFunc(func(protocol.Notification) {}))
	list, err := svc2.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	if err != nil || len(list.Sessions) != 2 {
		t.Fatalf("聚合会话列表不符合预期：err=%v list=%+v", err, list.Sessions)
	}
	ids := []string{list.Sessions[0].SessionID, list.Sessions[1].SessionID}
	if !slices.Contains(ids, "acp:stub:r-1") || !slices.Contains(ids, "builtin-1") {
		t.Fatalf("聚合会话缺少内置或外部条目：%v", ids)
	}

	for _, item := range list.Sessions {
		external := item.SessionID == created.SessionID
		if item.Group != "新组名" || item.Archived != external || item.Pinned == external ||
			item.Unread != external || (item.ActivityID != "") != external {
			t.Fatalf("重启后会话整理信息不符：%+v", item)
		}
	}
	if err := svc.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		Group: new("新组名"), RenameGroupTo: new(""),
	}); err != nil {
		t.Fatal(err)
	}
	ungrouped, err := svc.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	if err != nil || len(ungrouped.Sessions) != 2 || ungrouped.Sessions[0].Group != "" ||
		ungrouped.Sessions[1].Group != "" {
		t.Fatalf("解散组不应删除会话：%+v，%v", ungrouped, err)
	}

	// 不支持远端 Delete 时（stub 未声明 delete 能力），DeleteSession 应成功从本地索引移除。
	if err := svc.DeleteSession(
		ctx, protocol.DeleteSessionRequest{SessionID: "acp:stub:r-1"},
	); err != nil {
		t.Fatalf("本地移除外部会话失败：%v", err)
	}
	listSelf, err := svc.ListSessions(ctx, protocol.ListSessionsRequest{})
	if err != nil || len(listSelf.Sessions) != 1 || listSelf.Sessions[0].SessionID != "builtin-1" {
		t.Fatalf("删除后应只剩内置会话：err=%v list=%+v", err, listSelf.Sessions)
	}

	// 停用 Agent 并 ReloadAgents 后，外部 Agent 应从列表消失。
	cfg.Agents[0].Enabled = false
	if _, err := config.SaveAgents(dir, cfg, snap); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReloadAgents(ctx, protocol.ReloadAgentsRequest{}); err != nil {
		t.Fatal(err)
	}
	agentsAfter, _ := svc.ListAgents(ctx, protocol.ListAgentsRequest{})
	if len(agentsAfter.Agents) != 1 || !agentsAfter.Agents[0].Default {
		t.Fatalf("停用后应仅剩默认内置 Atlas：%+v", agentsAfter.Agents)
	}
}

func TestHubIsolationCloseAndScheduledReject(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	dir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "stub", Name: "Stub Agent", Command: "stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(dir, cfg, nil); err != nil {
		t.Fatal(err)
	}
	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		ag := &stubAgent{}
		ag.conn = acp.NewAgentSideConnection(ag, a2cW, c2aR)
		return &acpclient.Transport{
			Stdin: c2aW, Stdout: a2cR,
			Close: func() error { _ = c2aW.Close(); _ = a2cW.Close(); return nil },
		}, nil
	}
	c := openRealCore(t, filepath.Join(dir, "atlas.db"))
	h := hub.New(c.Connect, hub.Options{ConfigDir: dir, Dial: dial})
	doneA := make(chan struct{}, 2)
	leakedB := make(chan protocol.Notification, 8)
	svcA := h.Connect(subFunc(func(n protocol.Notification) {
		if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
			doneA <- struct{}{}
		}
	}))
	svcB := h.Connect(subFunc(func(n protocol.Notification) {
		if n.SessionID != "" {
			leakedB <- n
		}
	}))

	ctx := t.Context()
	cwd := t.TempDir()
	// 定时任务不允许使用外部 ACP Agent。
	if _, err := svcA.NewSession(ctx, protocol.NewSessionRequest{
		Cwd: cwd, AgentID: "stub", Type: protocol.SessionScheduled,
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("外部定时任务应返回 ErrUnsupported，实际：%v", err)
	}

	created, err := svcA.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd, AgentID: "stub"})
	if err != nil {
		t.Fatal(err)
	}
	// 未订阅该会话的连接 B 不能操作它。
	if _, err := svcB.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("越权")},
	}); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("未订阅连接操作会话应返回 ErrNotFound，实际：%v", err)
	}
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("合法")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneA:
	case <-time.After(3 * time.Second):
		t.Fatal("等待连接 A 轮次结束超时")
	}
	select {
	case leaked := <-leakedB:
		t.Fatalf("会话通知不应泄漏给未订阅连接 B：%+v", leaked)
	default:
	}

	// 关闭 Hub 后，ReloadAgents 与新建外部会话必须拒绝。
	if err := h.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svcA.ReloadAgents(ctx, protocol.ReloadAgentsRequest{}); !errors.Is(
		err, protocol.ErrClosed,
	) {
		t.Fatalf("关闭后 ReloadAgents 应返回 ErrClosed，实际：%v", err)
	}
}

func TestHubLocalOnlyDeleteHiddenTruncatedListAndSharedClose(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	dir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	cfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "stub", Name: "Stub Agent", Command: "stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(dir, cfg, nil); err != nil {
		t.Fatal(err)
	}
	ag := &stubAgent{
		withListDel: true,
		listSessions: []acp.SessionInfo{{
			SessionId: "r-1", Cwd: cwd, Title: new("远端会话"),
		}},
	}
	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		ag.conn = acp.NewAgentSideConnection(ag, a2cW, c2aR)
		return &acpclient.Transport{
			Stdin: c2aW, Stdout: a2cR,
			Close: func() error { _ = c2aW.Close(); _ = a2cW.Close(); return nil },
		}, nil
	}
	c := openRealCore(t, filepath.Join(dir, "atlas.db"))
	h := hub.New(c.Connect, hub.Options{ConfigDir: dir, Dial: dial})
	defer func() { _ = h.Close(context.Background()) }()

	doneB := make(chan struct{}, 2)
	svcA := h.Connect(subFunc(func(protocol.Notification) {}))
	svcB := h.Connect(subFunc(func(n protocol.Notification) {
		if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
			doneB <- struct{}{}
		}
	}))
	ctx := t.Context()

	// 两个连接打开同一会话，连接 A 关闭时不得卸载连接 B 正在使用的会话。
	created, err := svcA.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd, AgentID: "stub"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcB.OpenSession(
		ctx, protocol.OpenSessionRequest{SessionID: created.SessionID},
	); err != nil {
		t.Fatal(err)
	}
	if err := svcA.CloseSession(
		ctx, protocol.CloseSessionRequest{SessionID: created.SessionID},
	); err != nil {
		t.Fatal(err)
	}
	if _, err := svcB.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("继续")},
	}); err != nil {
		t.Fatalf("连接 A 关闭后连接 B 发送失败：%v", err)
	}
	select {
	case <-doneB:
	case <-time.After(3 * time.Second):
		t.Fatal("等待连接 B 轮次结束超时")
	}

	// LocalOnly 删除不得发起远端 session/delete，且刷新 ListSessions 后不得重新冒出。
	if err := svcB.DeleteSession(ctx, protocol.DeleteSessionRequest{
		SessionID: created.SessionID, LocalOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	ag.mu.Lock()
	delCount := len(ag.deletedIDs)
	ag.mu.Unlock()
	if delCount != 0 {
		t.Fatalf("LocalOnly 不得调用远端 DeleteSession，实际调用 %d 次", delCount)
	}
	for i := range 2 {
		listed, err := svcB.ListSessions(ctx, protocol.ListSessionsRequest{})
		if err != nil || len(listed.Sessions) != 0 {
			t.Fatalf("第 %d 次刷新后本地隐藏会话不应重新出现：err=%v list=%+v",
				i+1, err, listed.Sessions)
		}
	}

	// 远端分页被 20 页上限截断时，不得裁剪本地索引中超出前 20 页的已有记录。
	ag.mu.Lock()
	ag.nextID = "page-21"
	ag.mu.Unlock()
	extra, err := svcB.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd, AgentID: "stub"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcB.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: extra.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("落盘索引")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneB:
	case <-time.After(3 * time.Second):
		t.Fatal("等待 page-21 轮次结束超时")
	}
	ag.mu.Lock()
	ag.infinitePage = true
	ag.mu.Unlock()
	listed, err := svcB.ListSessions(ctx, protocol.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	found := slices.ContainsFunc(listed.Sessions, func(s protocol.SessionInfo) bool {
		return s.SessionID == extra.SessionID
	})
	if !found {
		t.Fatalf("分页截断不应清理第 21 页的已有本地索引：%q", extra.SessionID)
	}
}

// 验证外部 ACP 会话在运行期间，未订阅连接通过 ListSessions 可拿到 Running=true，
// 且能通过 SessionListUpdate 实时同步运行开始与结束。
func TestHubExternalSessionRunningSnapshotAndBroadcast(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	dir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "stub", Name: "Stub Agent", Command: "stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(dir, cfg, nil); err != nil {
		t.Fatal(err)
	}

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

	ag := &stubAgent{
		onPrompt: func(ctx context.Context) {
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
				case <-ctx.Done():
				}
			}
		},
	}
	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		ag.conn = acp.NewAgentSideConnection(ag, a2cW, c2aR)
		return &acpclient.Transport{
			Stdin: c2aW, Stdout: a2cR,
			Close: func() error { _ = c2aW.Close(); _ = a2cW.Close(); return nil },
		}, nil
	}

	c := openRealCore(t, filepath.Join(dir, "atlas.db"))
	h := hub.New(c.Connect, hub.Options{ConfigDir: dir, Dial: dial})
	t.Cleanup(func() { _ = h.Close(context.Background()) })

	doneA := make(chan struct{}, 4)
	listB := make(chan protocol.SessionListUpdate, 8)
	svcA := h.Connect(subFunc(func(n protocol.Notification) {
		if rs, ok := n.Update.(protocol.RunStateUpdate); ok && !rs.Running {
			doneA <- struct{}{}
		}
	}))
	svcB := h.Connect(subFunc(func(n protocol.Notification) {
		if u, ok := n.Update.(protocol.SessionListUpdate); ok {
			listB <- u
		}
	}))

	ctx, cwd := t.Context(), t.TempDir()
	created, err := svcA.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd, AgentID: "stub"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("首轮入索引")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneA:
	case <-time.After(3 * time.Second):
		t.Fatal("等待外部首轮结束超时")
	}
	// 等待首轮新建入索引与结束广播全部到达后再测第二轮。
	for {
		select {
		case u := <-listB:
			if u.Running != nil && !*u.Running {
				goto turn1Done
			}
		case <-time.After(3 * time.Second):
			t.Fatal("等待外部首轮结束列表广播超时")
		}
	}
turn1Done:
	if err := svcB.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: created.SessionID, Archived: new(true),
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-listB:
	case <-time.After(3 * time.Second):
		t.Fatal("等待归档通知超时")
	}

	enter2, release2 := setHold()
	if _, err := svcA.SendPrompt(ctx, protocol.SendPromptRequest{
		SessionID: created.SessionID, Prompt: []protocol.ContentBlock{protocol.Text("第二轮外部运行")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-enter2:
	case <-time.After(3 * time.Second):
		t.Fatal("等待外部第二轮进入 Prompt 超时")
	}

	select {
	case u := <-listB:
		if u.SessionID != created.SessionID || u.Running == nil || !*u.Running {
			t.Fatalf("未订阅连接 B 应收到外部会话 Running=true，实际：%+v", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待外部会话 Running=true 广播超时")
	}

	listed, err := svcB.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	if err != nil || len(listed.Sessions) != 1 || !listed.Sessions[0].Running ||
		listed.Sessions[0].Archived {
		t.Fatalf("运行中外部会话 ListSessions 应返回 Running=true：err=%v list=%+v",
			err, listed.Sessions)
	}

	if err := svcB.OrganizeSession(ctx, protocol.OrganizeSessionRequest{
		SessionID: created.SessionID, Archived: new(true),
	}); !errors.Is(err, protocol.ErrBusy) {
		t.Fatalf("运行中的外部会话应拒绝归档：%v", err)
	}
	release2()
	select {
	case <-doneA:
	case <-time.After(3 * time.Second):
		t.Fatal("等待外部第二轮结束超时")
	}
	select {
	case u := <-listB:
		if u.SessionID != created.SessionID || u.Running == nil || *u.Running {
			t.Fatalf("未订阅连接 B 应收到外部会话 Running=false，实际：%+v", u)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待外部会话 Running=false 广播超时")
	}
	after, err := svcB.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	if err != nil || len(after.Sessions) != 1 || after.Sessions[0].Running {
		t.Fatalf("结束后外部会话 ListSessions 应返回 Running=false：err=%v list=%+v",
			err, after.Sessions)
	}
}

// TestHubOpenUnloadedExternalDraftReturnsNotFound 验证未落库的外部草稿在连接关闭卸载后，
// 再次 OpenSession 应返回 protocol.ErrNotFound，而非拿空目录触发 checkCwd 报错。
func TestHubOpenUnloadedExternalDraftReturnsNotFound(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	dir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "stub", Name: "StubACP", Command: "stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(dir, cfg, nil); err != nil {
		t.Fatal(err)
	}
	ag := &stubAgent{}
	dial := func(_ context.Context, _ config.AgentConfig) (*acpclient.Transport, error) {
		c2aR, c2aW := io.Pipe()
		a2cR, a2cW := io.Pipe()
		ag.conn = acp.NewAgentSideConnection(ag, a2cW, c2aR)
		return &acpclient.Transport{
			Stdin: c2aW, Stdout: a2cR,
			Close: func() error { _ = c2aW.Close(); _ = a2cW.Close(); return nil },
		}, nil
	}

	c := openRealCore(t, filepath.Join(dir, "atlas.db"))
	h := hub.New(c.Connect, hub.Options{ConfigDir: dir, Dial: dial})
	t.Cleanup(func() { _ = h.Close(context.Background()) })

	ctx, cwd := t.Context(), t.TempDir()
	svcA := h.Connect(nil)
	created, err := svcA.NewSession(ctx, protocol.NewSessionRequest{Cwd: cwd, AgentID: "stub"})
	if err != nil {
		t.Fatalf("创建外部草稿失败：%v", err)
	}
	if err := svcA.CloseSession(ctx, protocol.CloseSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatalf("关闭未落库外部草稿失败：%v", err)
	}

	svcB := h.Connect(nil)
	_, err = svcB.OpenSession(ctx, protocol.OpenSessionRequest{SessionID: created.SessionID})
	if !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("打开已卸载未落库外部草稿应返回 ErrNotFound，实际：%v", err)
	}
}
