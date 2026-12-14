package gui

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/schedule"
)

// 一轮对话的实时更新，与它保存后回放的历史：核心流式发出的是一段段增量与工具调用的状态，
// 回放的是定稿的整块。
var (
	call = []byte(`{"path":"a.go"}`)
	live = []protocol.Update{
		protocol.RunStateUpdate{Running: true},
		protocol.UserMessageChunk{MessageID: "m1", Content: protocol.Text("看看 a.go"), Seq: 2},
		protocol.AgentMessageChunk{MessageID: "m2", Content: protocol.Text("好")},
		protocol.AgentMessageChunk{MessageID: "m2", Content: protocol.Text("的。")},
		protocol.ToolCall{ToolCallID: "c1", Name: "read", RawInput: []byte(`{"pa`),
			Status: protocol.ToolPending, MessageID: "m2"},
		protocol.ToolCallUpdate{ToolCallID: "c1", RawInput: call},
		protocol.ToolCallUpdate{ToolCallID: "c1", Status: protocol.ToolInProgress},
		protocol.ToolCallUpdate{ToolCallID: "c1", Status: protocol.ToolCompleted,
			Content: []protocol.ToolCallContent{{Content: protocol.Text("package a")}}},
		protocol.RunStateUpdate{StopReason: protocol.StopEndTurn},
	}
	replayed = []protocol.Update{
		protocol.UserMessageChunk{MessageID: "h2", Content: protocol.Text("看看 a.go"), Seq: 2},
		protocol.AgentMessageChunk{MessageID: "h3", Content: protocol.Text("好的。")},
		protocol.ToolCall{ToolCallID: "c1", Name: "read", RawInput: call,
			Status: protocol.ToolPending, MessageID: "h3"},
		protocol.ToolCallUpdate{ToolCallID: "c1", Status: protocol.ToolCompleted,
			Content: []protocol.ToolCallContent{{Content: protocol.Text("package a")}}},
	}
)

// shape 是显示项里与渲染有关的部分。
func shape(ch *chat) []string {
	var out []string
	for _, it := range ch.items {
		out = append(out, strings.Join([]string{
			strings.Repeat("*", int(it.kind)), it.text, it.tool, it.args, it.result,
		}, "|"))
		if !it.done {
			out = append(out, "未完成")
		}
	}
	return out
}

// 实时更新与回放的历史走同一条路，画出同样的对话：用户、助手、带结果的工具卡片，都已定稿。
func TestLiveAndReplayAgree(t *testing.T) {
	ch := &chat{}
	for _, u := range live {
		ch.apply(u)
	}
	history := &chat{}
	history.load(replayed, 1)

	if got := shape(ch); len(ch.items) != 3 || !slices.Equal(got, shape(history)) {
		t.Errorf("实时 = %q\n回放 = %q，期望一样的三项", got, shape(history))
	}
	// 多分片批量回放（如外部 ACP 重放）也必须与定稿结果一致。
	split := &chat{}
	split.load([]protocol.Update{
		protocol.UserMessageChunk{MessageID: "h2", Content: protocol.Text("看看 a.go"), Seq: 2},
		protocol.AgentMessageChunk{MessageID: "h3", Content: protocol.Text("好")},
		protocol.AgentMessageChunk{MessageID: "h3", Content: protocol.Text("的。")},
		protocol.ToolCall{ToolCallID: "c1", Name: "read", RawInput: call,
			Status: protocol.ToolPending, MessageID: "h3"},
		protocol.ToolCallUpdate{ToolCallID: "c1", Status: protocol.ToolCompleted,
			Content: []protocol.ToolCallContent{{Content: protocol.Text("package a")}}},
	}, 1)
	if got := shape(split); !slices.Equal(got, shape(history)) {
		t.Errorf("多分片回放 = %q\n期望 = %q", got, shape(history))
	}
	if ch.run.Running {
		t.Error("一轮结束后仍在运行")
	}
}

// 中途接入时，工具参数增量可能早于本客户端看到的工具声明。
func TestAssistantFinalizationKeepsHistoryOrder(t *testing.T) {
	final := protocol.AssistantMessageSaved{MessageID: "m2", Updates: []protocol.Update{
		protocol.AgentMessageChunk{MessageID: "m2", Content: protocol.Text("正文")},
		protocol.ToolCall{ToolCallID: "c2", MessageID: "m2", Name: "read", RawInput: call},
	}}
	history := &chat{}
	history.load([]protocol.Update{final}, 1)
	ch := &chat{}
	ch.apply(protocol.ToolCallUpdate{ToolCallID: "c2", InputDelta: `"a.go"}`})
	id := ch.items[0].id
	ch.apply(final)
	if got := shape(ch); len(ch.items) != 2 || !slices.Equal(got, shape(history)) {
		t.Fatalf("中途接入的定稿 = %q，历史 = %q", got, shape(history))
	}
	if ch.items[1].id != id {
		t.Fatal("已显示的工具卡片丢失了原标识")
	}
}

type evictService struct {
	protocol.Service
	mu     sync.Mutex
	closed chan string
}

func (s *evictService) CloseSession(_ context.Context, req protocol.CloseSessionRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed <- req.SessionID
	return nil
}

// 后台空闲会话超过上限时按最近使用顺序回收（普通与已结束定时任务会话共用配额），
// 有活跃状态或本地资源的会话不回收；回收后保留状态点。
func TestEvictIdleChats(t *testing.T) {
	svc := &evictService{closed: make(chan string, 16)}
	a := &App{
		service: svc, chats: map[string]*chat{}, badges: map[string]sessionBadge{},
		tasks: tasksPage{launched: map[string]*chat{}, errs: map[string]string{}},
	}
	watchStopped := false
	add := func(id string, used uint64) *chat {
		ch := &chat{id: id, saved: true, used: used}
		a.chats[id] = ch
		return ch
	}
	a.current = add("current", 100)
	add("draft", 0).input = "未发送"
	add("term", 0).terms = []*shell{{id: 1}}
	add("running", 0).run.Running = true
	noReload := add("acp-no-reload", 0)
	noReload.agentID = "ext"
	taskChat := add("task-run", 1)
	taskChat.unread = true
	taskChat.err = "模型调用失败"
	taskChat.job = &taskRun{task: schedule.Task{ID: "job-1"}, titled: true}
	a.tasks.launched["job-1"] = taskChat
	seenErr := add("task-seen-err", 2)
	seenErr.err = "上次出错"
	seenErr.job = &taskRun{task: schedule.Task{ID: "job-2"}, titled: true}

	// 未超上限时，已结束的任务会话暂不回收。
	a.evictIdleChats()
	if a.chats["task-run"] == nil || a.chats["task-seen-err"] == nil {
		t.Fatal("未超上限时不应回收空闲任务会话")
	}

	add("idle-0", 3).unwatchHead = func() { watchStopped = true }
	for i := 1; i <= maxIdleChats; i++ {
		add("idle-"+strconv.Itoa(i), uint64(i+3))
	}

	a.evictIdleChats()

	if a.chats["idle-0"] != nil || !watchStopped {
		t.Fatal("最久未使用的空闲会话未被回收或未停止监视")
	}
	if a.chats["task-run"] != nil || a.chats["task-seen-err"] != nil ||
		a.tasks.launched["job-1"] != nil {
		t.Fatal("超出配额后最久未使用的任务会话未被回收")
	}
	if !a.tasksNeedLook() || a.badges["task-run"].err != "模型调用失败" ||
		!a.badges["task-run"].unread || a.badges["task-seen-err"].unread {
		t.Fatalf("定时任务会话回收后的状态点不正确：%+v", a.badges)
	}
	keepIDs := []string{"current", "idle-1", "draft", "term", "running", "acp-no-reload"}
	for _, keep := range keepIDs {
		if a.chats[keep] == nil {
			t.Fatalf("不应回收会话 %s", keep)
		}
	}
	assertClosedSessions(t, svc.closed, "idle-0", "task-run", "task-seen-err")
	if b := a.takeBadge("task-run"); b.err != "模型调用失败" {
		t.Fatalf("取出状态点时丢失错误原因：%+v", b)
	}
	if a.tasksNeedLook() {
		t.Fatal("已查看过的出错任务会话不应触发未读提示")
	}
}

func assertClosedSessions(t *testing.T, ch <-chan string, want ...string) {
	t.Helper()
	got := make([]string, 0, len(want))
	for range len(want) {
		select {
		case id := <-ch:
			got = append(got, id)
		case <-time.After(time.Second):
			t.Fatalf("等待 CloseSession 超时，已收到 %v", got)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("关闭的会话 = %v，期望 %v", got, want)
	}
}

type orderedSessionService struct {
	protocol.Service
	mu           sync.Mutex
	events       []string
	closeEntered chan struct{}
	releaseClose chan struct{}
	openEntered  chan struct{}
}

func (s *orderedSessionService) CloseSession(
	_ context.Context, _ protocol.CloseSessionRequest,
) error {
	close(s.closeEntered)
	<-s.releaseClose
	s.mu.Lock()
	s.events = append(s.events, "close")
	s.mu.Unlock()
	return nil
}

func (s *orderedSessionService) OpenSession(
	_ context.Context, _ protocol.OpenSessionRequest,
) (protocol.OpenSessionResponse, error) {
	s.mu.Lock()
	s.events = append(s.events, "open")
	s.mu.Unlock()
	select {
	case s.openEntered <- struct{}{}:
	default:
	}
	return protocol.OpenSessionResponse{}, nil
}

func (s *orderedSessionService) ListHistory(
	_ context.Context, _ protocol.ListHistoryRequest,
) (protocol.ListHistoryResponse, error) {
	return protocol.ListHistoryResponse{}, nil
}

// 回收会话的 CloseSession 未完成前，同一会话的 OpenSession 不得抢先执行。
func TestEvictReopenWaitsForClose(t *testing.T) {
	svc := &orderedSessionService{
		closeEntered: make(chan struct{}),
		releaseClose: make(chan struct{}),
		openEntered:  make(chan struct{}, 1),
	}
	t.Cleanup(func() {
		select {
		case <-svc.releaseClose:
		default:
			close(svc.releaseClose)
		}
	})
	cwd := t.TempDir()
	ch := &chat{id: "s1", cwd: cwd, saved: true}
	a := &App{
		win:     &mygo.Window{},
		service: svc,
		chats:   map[string]*chat{"s1": ch},
		current: &chat{id: "other", cwd: cwd, saved: true},
	}
	a.evictChat(ch)
	select {
	case <-svc.closeEntered:
	case <-time.After(time.Second):
		t.Fatal("回收未发起 CloseSession")
	}
	a.openSession(protocol.SessionInfo{SessionID: "s1", Cwd: cwd})
	select {
	case <-svc.openEntered:
		t.Fatal("OpenSession 在旧的 CloseSession 完成前抢先执行")
	case <-time.After(50 * time.Millisecond):
	}
	close(svc.releaseClose)
	select {
	case <-svc.openEntered:
	case <-time.After(time.Second):
		t.Fatal("CloseSession 完成后未执行 OpenSession")
	}
	svc.mu.Lock()
	got := slices.Clone(svc.events)
	svc.mu.Unlock()
	if !slices.Equal(got, []string{"close", "open"}) {
		t.Fatalf("请求顺序 = %v，期望 [close open]", got)
	}
}

// 刷新已保存会话配置期间不得被回收；已回收会话收到迟到文件事件时不得重启更改或分支刷新。
func TestEvictedChatGuardsRefreshAndWatch(t *testing.T) {
	cwd := testRepo(t)
	openEntered := make(chan struct{}, 1)
	releaseOpen := make(chan struct{})
	t.Cleanup(func() { close(releaseOpen) })
	svc := &blockedSessionOpen{entered: openEntered, release: releaseOpen}
	ch := &chat{id: "s1", cwd: cwd, saved: true, ready: true}
	a := &App{
		win:     &mygo.Window{},
		service: svc,
		chats:   map[string]*chat{"s1": ch},
		current: &chat{id: "other", cwd: cwd, saved: true},
	}
	a.refreshOptions()
	if a.canEvictChat(ch) {
		t.Fatal("已保存会话正在刷新配置，不应允许回收")
	}
	evicted := &chat{id: "gone", cwd: cwd, saved: true, changes: &changePanel{cwd: cwd}}
	evicted.inspectorOpen, evicted.inspectorTab = true, changesPanel
	a.filesChanged(evicted, cwd, []mygo.FileEvent{{Path: "."}})
	if evicted.changes.loading || evicted.branch.loading {
		t.Fatal("已回收会话收到迟到文件事件后重启了更改或分支刷新")
	}
}

func TestExternalChatCrossEpochAttachAndRetry(t *testing.T) {
	ch := &chat{
		id:      "acp:claude:s1",
		agentID: "claude",
		epoch:   1,
		run:     protocol.RunStateUpdate{Version: 5},
		queue: protocol.PromptQueue{
			Version: 3,
			Items: []protocol.QueuedPrompt{{
				ID: 1, Prompt: []protocol.ContentBlock{protocol.Text("旧排队消息")},
			}},
		},
	}
	// 跨代 attach 应退回旧队列并重置版本基线，使新代从 1 起算的状态更新不被丢弃。
	ch.attach(nil, protocol.SessionState{
		Epoch:   2,
		AgentID: "claude",
		Cwd:     t.TempDir(),
	})
	if len(ch.queue.Items) != 0 || len(ch.failedDrafts) != 1 {
		t.Fatalf("跨代 attach 未将旧队列退回草稿：queue=%d drafts=%d",
			len(ch.queue.Items), len(ch.failedDrafts))
	}
	ch.apply(protocol.RunStateUpdate{Version: 1, Running: true, RunID: 1})
	if !ch.run.Running || ch.run.Version != 1 {
		t.Fatalf("跨代后新 RunStateUpdate 被旧版本号拦掉：%+v", ch.run)
	}
	ch.apply(protocol.UserMessageChunk{
		MessageID: "u1", Content: protocol.Text("失败待重试的消息"),
	})
	ch.apply(protocol.RunStateUpdate{Version: 2, Running: false, RunID: 1, Error: "远端报错"})
	if !ch.canRetryRun() || len(ch.lastPrompt) != 1 || ch.lastPrompt[0].Text != "失败待重试的消息" {
		t.Fatalf("外部轮次失败后应保留重试入口与提示词：can=%v last=%+v",
			ch.canRetryRun(), ch.lastPrompt)
	}
}

type newSessionSpy struct {
	protocol.Service
	started chan protocol.NewSessionRequest
	release chan struct{}
}

func (s *newSessionSpy) NewSession(
	_ context.Context, req protocol.NewSessionRequest,
) (protocol.NewSessionResponse, error) {
	select {
	case s.started <- req:
	default:
	}
	<-s.release
	return protocol.NewSessionResponse{}, protocol.ErrClosed
}

// 被动落到未连接的外部默认 Agent 时保持懒启动；主动选择外部 Agent 时立即发起 NewSession，
// 且在会话建好前离开或工作树受阻重启必须递增 starts 使在途结果失效。
func TestExternalNewChatConnectAndLeaveInFlight(t *testing.T) {
	cwd := t.TempDir()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	svc := &newSessionSpy{started: make(chan protocol.NewSessionRequest, 4), release: release}
	a := &App{
		win: &mygo.Window{}, service: svc, chats: map[string]*chat{},
		agents: []protocol.AgentInfo{{
			ID: "claude", Name: "Claude Code", Kind: protocol.AgentACP,
			Status: protocol.AgentIdle, Default: true,
		}},
	}
	ch := &chat{key: "chat-1", cwd: cwd}
	a.current = ch

	a.applyAgent(ch, "claude", false)
	if ch.starting || !ch.isLazyExternal() {
		t.Fatalf("被动默认外部 Agent 不应立即启动：starting=%v lazy=%v",
			ch.starting, ch.isLazyExternal())
	}
	select {
	case req := <-svc.started:
		t.Fatalf("被动默认外部 Agent 意外发起了 NewSession：%+v", req)
	case <-time.After(30 * time.Millisecond):
	}
	if !a.newChatWithAgent(cwd, "claude") || !a.current.starting {
		t.Fatal("主动新建外部 Agent 会话应立即进入连接中状态")
	}
	active := a.current
	select {
	case req := <-svc.started:
		if req.AgentID != "claude" || req.Cwd != cwd {
			t.Fatalf("NewSession 请求参数异常：%+v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("主动新建外部 Agent 会话未发起 NewSession")
	}
	gen, watchStopped := active.starts, false
	active.unwatchHead = func() { watchStopped = true }
	if !a.leave() || active.starts == gen || !watchStopped {
		t.Fatalf("离开在途新会话未使其失效：starts=%d(原 %d) watchStopped=%v",
			active.starts, gen, watchStopped)
	}
	// 工作树受阻时重启在途新会话也必须递增 starts。
	a.wt.mutating = resolveWorktreePath(cwd)
	prev := active.starts
	a.restartNow(active)
	if active.starts == prev {
		t.Fatalf("受阻重启在途新会话未递增 starts：%d", active.starts)
	}
}

type discardSpy struct {
	protocol.Service
	closed  chan string
	deleted chan string
}

func (s *discardSpy) CloseSession(_ context.Context, req protocol.CloseSessionRequest) error {
	s.closed <- req.SessionID
	return nil
}

func (s *discardSpy) DeleteSession(_ context.Context, req protocol.DeleteSessionRequest) error {
	s.deleted <- req.SessionID
	return nil
}

// 仅当未发送消息的外部 ACP 会话已就绪且支持远端删除时才调用 DeleteSession；
// 内置草稿切到外部 Agent、断连或不支持删除的外部草稿必须走 CloseSession。
func TestDiscardUnusedSessionRouting(t *testing.T) {
	cwd := t.TempDir()
	svc := &discardSpy{
		closed:  make(chan string, 4),
		deleted: make(chan string, 4),
	}
	a := &App{
		service: svc, chats: map[string]*chat{},
		agents: []protocol.AgentInfo{{
			ID: "claude", Name: "Claude Code", Kind: protocol.AgentACP,
			Status: protocol.AgentReady,
		}},
	}
	// 1. 内置空白会话切到外部 Agent：按旧归属走 CloseSession，不得误调 DeleteSession。
	builtin := &chat{key: "c1", id: "builtin-1", cwd: cwd}
	a.chats[builtin.id] = builtin
	a.applyAgent(builtin, "claude", true)
	assertClosedSessions(t, svc.closed, "builtin-1")
	if len(svc.deleted) != 0 {
		t.Fatalf("内置草稿切外部 Agent 不应调用 DeleteSession：%q", <-svc.deleted)
	}

	// 2. 就绪且支持删除的空白 ACP 会话切回内置 Agent：走 DeleteSession。
	readyACP := &chat{
		key: "c2", id: "acp:claude:r1", cwd: cwd, agentID: "claude",
		agentStatus: protocol.AgentReady,
		caps:        protocol.SessionCapabilities{Delete: true},
	}
	a.chats[readyACP.id] = readyACP
	a.applyAgent(readyACP, "", true)
	assertClosedSessions(t, svc.deleted, "acp:claude:r1")

	// 3. 断连或不支持删除的空白 ACP 会话丢弃：走 CloseSession，不拉起进程也不写隐藏索引。
	discACP := &chat{
		key: "c3", id: "acp:claude:r2", cwd: cwd, agentID: "claude",
		agentStatus: protocol.AgentDisconnected,
		caps:        protocol.SessionCapabilities{Delete: true},
	}
	a.chats[discACP.id] = discACP
	a.discard(discACP)
	noDelACP := &chat{
		key: "c4", id: "acp:claude:r3", cwd: cwd, agentID: "claude",
		agentStatus: protocol.AgentReady,
	}
	a.chats[noDelACP.id] = noDelACP
	a.discard(noDelACP)
	assertClosedSessions(t, svc.closed, "acp:claude:r2", "acp:claude:r3")
	if len(svc.deleted) != 0 {
		t.Fatalf("断连或不支持删除的空白 ACP 会话不应调用 DeleteSession：%q", <-svc.deleted)
	}
}

// 跨页边界的外部工具调用合并必须保留后页补全的参数、diff、外部标记与真实完成态。
func TestPrependExternalToolAcrossPages(t *testing.T) {
	ch := &chat{agentID: "claude"}
	ch.load([]protocol.Update{
		protocol.ToolCallUpdate{
			ToolCallID: "t1",
			RawInput:   []byte(`{"path":"a.go"}`),
			Status:     protocol.ToolInProgress,
			Content: []protocol.ToolCallContent{{
				Type: protocol.ToolContentDiff,
				Diff: &protocol.ToolCallDiff{Path: "a.go", NewText: "package a\n"},
			}},
		},
	}, 10)
	ch.prepend([]protocol.Update{
		protocol.ToolCall{
			ToolCallID: "t1", Name: "edit", Title: "编辑 a.go", Status: protocol.ToolPending,
		},
	}, 1)
	if len(ch.items) != 1 {
		t.Fatalf("合并后应只有 1 条工具项，实际 %d", len(ch.items))
	}
	it := ch.items[0]
	if !it.external || it.args != `{"path":"a.go"}` || len(it.toolDiffs) != 1 || it.done {
		t.Fatalf("跨页外部工具合并结果异常：ext=%v args=%q diffs=%d done=%v",
			it.external, it.args, len(it.toolDiffs), it.done)
	}
}
