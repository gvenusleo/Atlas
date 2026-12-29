package hub_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

type subagentRecorder struct {
	mu       sync.Mutex
	parentID string
	state    protocol.SubagentState
	updates  []protocol.Update
	ends     chan protocol.RunStateUpdate
	subCh    chan protocol.SubagentState
	runID    uint64
}

func newSubagentRecorder() *subagentRecorder {
	return &subagentRecorder{
		ends:  make(chan protocol.RunStateUpdate, 64),
		subCh: make(chan protocol.SubagentState, 128),
	}
}

func (r *subagentRecorder) setParent(id string) {
	r.mu.Lock()
	r.parentID = id
	r.mu.Unlock()
}

func (r *subagentRecorder) activeRunID() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runID
}

func (r *subagentRecorder) Receive(n protocol.Notification) {
	r.mu.Lock()
	target := r.parentID
	if target != "" && n.SessionID != "" && n.SessionID != target {
		r.mu.Unlock()
		return
	}
	r.updates = append(r.updates, n.Update)
	var snap *protocol.SubagentState
	switch u := n.Update.(type) {
	case protocol.RunStateUpdate:
		if u.Running {
			r.runID = u.RunID
		} else {
			r.ends <- u
		}
	case protocol.SubagentUpdate:
		if next, ok := r.state.Apply(u); ok {
			r.state = next
			cp := next
			cp.Items = slices.Clone(next.Items)
			snap = &cp
		}
	}
	r.mu.Unlock()
	if snap != nil {
		select {
		case r.subCh <- *snap:
		default:
		}
	}
}

func (r *subagentRecorder) currentState() protocol.SubagentState {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := r.state
	cp.Items = slices.Clone(r.state.Items)
	return cp
}

func (r *subagentRecorder) waitEnd(t *testing.T, label string) protocol.RunStateUpdate {
	t.Helper()
	select {
	case rs := <-r.ends:
		return rs
	case <-time.After(5 * time.Second):
		t.Fatalf("等待 %s 结束超时", label)
		return protocol.RunStateUpdate{}
	}
}

func (r *subagentRecorder) waitSubagent(
	t *testing.T, label string, match func(protocol.SubagentState) bool,
) protocol.SubagentState {
	t.Helper()
	if cur := r.currentState(); match(cur) {
		return cur
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case st := <-r.subCh:
			if match(st) {
				return st
			}
		case <-deadline:
			t.Fatalf("等待子代理状态 %s 超时，当前状态：%+v", label, r.currentState())
			return protocol.SubagentState{}
		}
	}
}

func setupSubagentEnv(
	t *testing.T, baseURL string, maxReqs *int,
) (string, string, *core.Core, *hub.Hub) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	atlasDir := filepath.Join(home, ".atlas")
	settings := config.Settings{
		DefaultModel:        "p/m",
		SubagentMaxRequests: maxReqs,
		Providers: map[string]config.Provider{
			"p": {
				WireAPI: config.WireAPIOpenAIResponses,
				BaseURL: baseURL,
				APIKey:  "test-key",
				Models: map[string]config.Model{
					"m":  {ContextWindow: 128000},
					"m2": {ContextWindow: 128000},
				},
			},
		},
	}
	if err := os.MkdirAll(atlasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := config.SaveSettings(atlasDir, &settings, nil); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(atlasDir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := core.New(db, core.Options{})
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir})
	t.Cleanup(func() {
		_ = h.Close(context.Background())
		_ = c.Close(context.Background())
	})
	return cwd, atlasDir, c, h
}

func TestE2ESubagentAsyncLifecycleResumeListAndActiveDelete(t *testing.T) {
	releaseChildren := make(chan struct{})
	releaseResume := make(chan struct{})
	childCEntered := make(chan struct{}, 1)
	childCCanceled := make(chan struct{}, 1)
	release := sync.OnceFunc(func() { close(releaseChildren) })
	releaseRes := sync.OnceFunc(func() { close(releaseResume) })

	var mu sync.Mutex
	var childTools []string
	var parentSystemPrompt string
	var childStartPrompt string
	var childResumePrompt string
	var childResumeSawPrior bool
	var wakeHadBoth bool
	var listToolSawRunning bool
	var resumedID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		tools := extractToolNames(raw)
		sysPrompt := extractSystemPrompt(raw)
		isChild := !slices.Contains(tools, "subagent")

		if !isChild {
			mu.Lock()
			if parentSystemPrompt == "" {
				parentSystemPrompt = sysPrompt
			}
			mu.Unlock()
		}

		if isChild {
			switch {
			case strings.Contains(body, "调研C"):
				select {
				case childCEntered <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				select {
				case childCCanceled <- struct{}{}:
				default:
				}
			case strings.Contains(body, "调研A"):
				mu.Lock()
				if len(childTools) == 0 {
					childTools = tools
				}
				if strings.Contains(body, "继续深挖A") {
					childResumePrompt = sysPrompt
					childResumeSawPrior = strings.Contains(body, "结论A初版")
					mu.Unlock()
					select {
					case <-releaseResume:
						writeSSEText(w, "结论A二版", 10, 5)
					case <-r.Context().Done():
					}
					return
				}
				if childStartPrompt == "" {
					childStartPrompt = sysPrompt
				}
				mu.Unlock()
				select {
				case <-releaseChildren:
					writeSSEText(w, "结论A初版", 10, 5)
				case <-r.Context().Done():
				}
			case strings.Contains(body, "调研B"):
				select {
				case <-releaseChildren:
					writeSSEText(w, "结论B完成", 10, 5)
				case <-r.Context().Done():
				}
			default:
				writeSSEText(w, "子代理兜底", 10, 5)
			}
			return
		}

		switch {
		case strings.Contains(body, "派发活跃子任务C"):
			if strings.Contains(body, "call_c") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发子任务C", 10, 5)
				return
			}
			cArgs, _ := json.Marshal(map[string]any{
				"action": "start", "description": "任务C", "prompt": "调研C",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_c", Name: "subagent", Args: string(cArgs)},
			}, 20)

		case strings.Contains(body, "结论A二版"):
			writeSSEText(w, "主会话最终总结", 10, 5)

		case strings.Contains(body, "<subagent_notification>\\nsubagent_id:") &&
			strings.Contains(body, "结论A初版"):
			mu.Lock()
			wakeHadBoth = strings.Contains(body, "结论B完成")
			id := resumedID
			mu.Unlock()
			if strings.Contains(body, "已基于原有上下文异步恢复子代理运行") {
				writeSSEText(w, "已派发续聊", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "send", "subagent_id": id, "prompt": "继续深挖A",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_send", Name: "subagent", Args: string(args)},
			}, 20)

		case strings.Contains(body, "启动两个异步子代理"):
			if strings.Contains(body, "call_list") && strings.Contains(body, "当前会话共有 2 个子代理") {
				mu.Lock()
				listToolSawRunning = strings.Contains(body, "status=running")
				mu.Unlock()
				writeSSEText(w, "已派发两个后台子代理", 10, 5)
				return
			}
			if strings.Contains(body, "已异步启动子代理") {
				listArgs, _ := json.Marshal(map[string]any{"action": "list"})
				writeSSEToolCalls(w, []sseToolCall{
					{ID: "call_list", Name: "subagent", Args: string(listArgs)},
				}, 20)
				return
			}
			aArgs, _ := json.Marshal(map[string]any{
				"action": "start", "description": "任务A", "prompt": "调研A",
			})
			bArgs, _ := json.Marshal(map[string]any{
				"action": "start", "description": "任务B", "prompt": "调研B",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_a", Name: "subagent", Args: string(aArgs)},
				{ID: "call_b", Name: "subagent", Args: string(bArgs)},
			}, 20)

		default:
			writeSSEText(w, "兜底回复", 10, 5)
		}
	}))
	t.Cleanup(func() {
		release()
		releaseRes()
		srv.Close()
	})

	cwd, _, _, h := setupSubagentEnv(t, srv.URL, nil)
	rec := newSubagentRecorder()
	svc := h.Connect(rec)

	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	rec.setParent(created.SessionID)
	if !created.State.Capabilities.Subagents {
		t.Fatal("内置会话应声明支持 Subagents")
	}

	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("启动两个异步子代理")},
	}); err != nil {
		t.Fatal(err)
	}

	end1 := rec.waitEnd(t, "父会话首轮")
	if end1.StopReason != protocol.StopEndTurn {
		t.Fatalf("首轮结束原因异常: %+v", end1)
	}
	stRunning := rec.waitSubagent(t, "两个子代理运行中", func(st protocol.SubagentState) bool {
		return len(st.Items) == 2 &&
			st.Items[0].Status == protocol.SubagentRunning &&
			st.Items[1].Status == protocol.SubagentRunning
	})

	var idA string
	for _, it := range stRunning.Items {
		if it.Title == "任务A" {
			idA = it.SessionID
		}
	}
	if idA == "" {
		t.Fatalf("未找到任务A的子会话 ID: %+v", stRunning.Items)
	}
	mu.Lock()
	resumedID = idA
	sawList := listToolSawRunning
	mu.Unlock()
	if !sawList {
		t.Fatal("subagent(action=list) 应返回运行中的子代理列表")
	}

	// 默认交互会话列表不应混入子代理，且运行中子代理让父会话显示 Running=true。
	listResp, err := svc.ListSessions(t.Context(), protocol.ListSessionsRequest{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(listResp.Sessions) != 1 || listResp.Sessions[0].SessionID != created.SessionID {
		t.Fatalf("ListSessions 不应暴露子会话: %+v", listResp.Sessions)
	}
	if !listResp.Sessions[0].Running {
		t.Fatal("父会话有运行中子代理时 ListSessions 应标记 Running=true")
	}

	// 放行两个子代理，验证防抖合并唤醒与 send 历史恢复续聊。
	release()
	_ = rec.waitEnd(t, "首次合并唤醒轮")
	releaseRes()
	endFinal := rec.waitEnd(t, "续聊完成唤醒轮")
	if endFinal.StopReason != protocol.StopEndTurn {
		t.Fatalf("最终唤醒轮异常: %+v", endFinal)
	}

	mu.Lock()
	gotChildTools := slices.Clone(childTools)
	gotParentPrompt := parentSystemPrompt
	gotChildStartPrompt := childStartPrompt
	gotChildResumePrompt := childResumePrompt
	gotWakeBoth := wakeHadBoth
	gotResumePrior := childResumeSawPrior
	mu.Unlock()

	if slices.Contains(gotChildTools, "subagent") {
		t.Fatalf("子代理工具集不应包含 subagent 防止递归: %v", gotChildTools)
	}
	if !strings.HasPrefix(gotParentPrompt, "你是名为 Atlas 的通用助手") ||
		!strings.Contains(gotParentPrompt, "子代理：") ||
		!strings.Contains(gotParentPrompt, "<subagent_notification>") ||
		strings.Contains(gotParentPrompt, "后台子代理") {
		t.Fatalf("主会话系统提示词未正确包含主会话子代理指引: %q", gotParentPrompt)
	}
	for label, p := range map[string]string{
		"首次派发": gotChildStartPrompt,
		"续跑恢复": gotChildResumePrompt,
	} {
		if !strings.HasPrefix(p, "你是 Atlas 派发的后台子代理") ||
			strings.Contains(p, "你是名为 Atlas 的通用助手") ||
			strings.Contains(p, "调用 start 时必须在 prompt 中") {
			t.Fatalf("子代理（%s）系统提示词角色隔离错误: %q", label, p)
		}
	}
	if !gotWakeBoth {
		t.Fatal("同时完成的两个子代理应在 300ms 窗口内合并进同一次唤醒")
	}
	if !gotResumePrior {
		t.Fatal("send 恢复已结束子代理时未保留先前的上下文历史")
	}

	// 验证清空交互会话标题回归（presetTitle 不应污染普通会话）。
	if err := svc.RenameSession(t.Context(), protocol.RenameSessionRequest{
		SessionID: created.SessionID, Title: "",
	}); err != nil {
		t.Fatalf("清空交互会话标题失败：%v", err)
	}
	reopenedParent, err := svc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reopenedParent.State.Title != "" {
		t.Fatalf("清空交互会话标题后重新打开仍返回旧标题：%q", reopenedParent.State.Title)
	}

	// 会话大纲 ListUserMessages 不应混入子代理完成回报。
	users, err := svc.ListUserMessages(t.Context(), protocol.ListUserMessagesRequest{
		SessionID: created.SessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(users.Messages) != 1 {
		t.Fatalf("大纲应只有 1 条用户消息，实际 %d 条", len(users.Messages))
	}

	// 客户端按需打开子会话只读观察，并校验直接写入/重命名/删除均被拒绝。
	childOpen, err := svc.OpenSession(t.Context(), protocol.OpenSessionRequest{SessionID: idA})
	if err != nil {
		t.Fatalf("打开子会话只读观察失败: %v", err)
	}
	childHist, err := svc.ListHistory(t.Context(), protocol.ListHistoryRequest{
		SessionID: idA, Before: childOpen.LastSeq + 1, Limit: 50,
	})
	if err != nil || len(childHist.Updates) == 0 {
		t.Fatalf("读取子会话历史失败: updates=%d err=%v", len(childHist.Updates), err)
	}
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: idA, Prompt: []protocol.ContentBlock{protocol.Text("禁止直写")},
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("向子会话直发消息应返回 ErrUnsupported，实际 %v", err)
	}
	if err := svc.RenameSession(t.Context(), protocol.RenameSessionRequest{
		SessionID: idA, Title: "新名",
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("重命名子会话应返回 ErrUnsupported，实际 %v", err)
	}
	if err := svc.DeleteSession(t.Context(), protocol.DeleteSessionRequest{
		SessionID: idA,
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("直接删除子会话应返回 ErrUnsupported，实际 %v", err)
	}
	if err := svc.CloseSession(
		t.Context(), protocol.CloseSessionRequest{SessionID: idA},
	); err != nil {
		t.Fatal(err)
	}

	// 在子代理 C 活跃运行期间删除父会话，验证自动中止等待并级联清理全部子会话。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("派发活跃子任务C")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "派发子任务C轮")
	<-childCEntered

	if err := svc.DeleteSession(t.Context(), protocol.DeleteSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatalf("存在运行中子代理时删除父会话失败: %v", err)
	}
	select {
	case <-childCCanceled:
	case <-time.After(3 * time.Second):
		t.Fatal("删除父会话未中止运行中的子代理 C")
	}
	if _, err := svc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: idA,
	}); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("删除父会话后子会话应级联删除，实际 %v", err)
	}
}

func TestE2ESubagentCancelPauseFlushStopLimitAndResumeStopReload(t *testing.T) {
	mainHold := make(chan struct{})
	mainEntered := make(chan struct{}, 1)
	childHold := make(chan struct{})
	childEntered := make(chan struct{}, 1)
	limitHold := make(chan struct{})
	stopHold := make(chan struct{})
	stopEntered := make(chan struct{}, 1)
	resumeStopHold := make(chan struct{})
	resumeStopEntered := make(chan struct{}, 1)

	releaseChild := sync.OnceFunc(func() { close(childHold) })
	releaseLimit := sync.OnceFunc(func() { close(limitHold) })
	closeRest := sync.OnceFunc(func() {
		close(mainHold)
		close(stopHold)
		close(resumeStopHold)
	})

	var mu sync.Mutex
	var stopChildID string
	var sawStoppedNotif bool
	var targetResumeID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		tools := extractToolNames(raw)
		isChild := !slices.Contains(tools, "subagent")

		if isChild {
			switch {
			case strings.Contains(body, "续跑后被停"):
				select {
				case resumeStopEntered <- struct{}{}:
				default:
				}
				select {
				case <-resumeStopHold:
					writeSSEText(w, "不应到达", 10, 5)
				case <-r.Context().Done():
				}
			case strings.Contains(body, "限步子任务"):
				select {
				case <-limitHold:
				case <-r.Context().Done():
					return
				}
				args, _ := json.Marshal(map[string]any{"path": "missing.txt"})
				writeSSEToolCalls(w, []sseToolCall{
					{ID: "call_loop", Name: "read", Args: string(args)},
				}, 10)
			case strings.Contains(body, "取消暂缓子任务"):
				select {
				case childEntered <- struct{}{}:
				default:
				}
				select {
				case <-childHold:
					writeSSEText(w, "暂缓回报正文", 10, 5)
				case <-r.Context().Done():
				}
			case strings.Contains(body, "可停止子任务"):
				select {
				case stopEntered <- struct{}{}:
				default:
				}
				select {
				case <-stopHold:
					writeSSEText(w, "不应到达", 10, 5)
				case <-r.Context().Done():
				}
			default:
				writeSSEText(w, "子代理默认回复", 10, 5)
			}
			return
		}

		switch {
		case strings.Contains(body, "续跑并准备停止"):
			mu.Lock()
			rid := targetResumeID
			mu.Unlock()
			if strings.Contains(body, "call_res_stop") &&
				strings.Contains(body, "已基于原有上下文异步恢复子代理运行") {
				writeSSEText(w, "已续跑目标子代理", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "send", "subagent_id": rid, "prompt": "续跑后被停",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_res_stop", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "核对无残留停止回报"):
			mu.Lock()
			if stopChildID != "" &&
				strings.Contains(body, "<subagent_notification>\\nsubagent_id: "+stopChildID) {
				sawStoppedNotif = true
			}
			mu.Unlock()
			writeSSEText(w, "核对完毕", 10, 5)

		case strings.Contains(body, "测试工具停止"):
			if strings.Contains(body, "call_tool_stop") && strings.Contains(body, "已请求停止子代理") {
				writeSSEText(w, "工具已停止子代理", 10, 5)
				return
			}
			mu.Lock()
			sid := stopChildID
			mu.Unlock()
			args, _ := json.Marshal(map[string]any{"action": "stop", "subagent_id": sid})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_tool_stop", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "测试单停"):
			if strings.Contains(body, "call_s") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发可停子代理", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "单停测试", "prompt": "可停止子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_s", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "触发限步"):
			if strings.Contains(body, "call_l") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发限步子代理", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "限步测试", "prompt": "限步子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_l", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "暂缓回报正文"):
			writeSSEText(w, "已手动交付并消费", 10, 5)

		case strings.Contains(body, "启动后挂起主轮"):
			if strings.Contains(body, "call_p") && strings.Contains(body, "已异步启动子代理") {
				select {
				case mainEntered <- struct{}{}:
				default:
				}
				select {
				case <-mainHold:
					writeSSEText(w, "主轮结束", 10, 5)
				case <-r.Context().Done():
				}
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "暂缓子任务", "prompt": "取消暂缓子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_p", Name: "subagent", Args: string(args)},
			}, 10)

		default:
			writeSSEText(w, "已收到", 10, 5)
		}
	}))
	t.Cleanup(func() {
		releaseChild()
		releaseLimit()
		closeRest()
		srv.Close()
	})

	limit := 2
	cwd, _, _, h := setupSubagentEnv(t, srv.URL, &limit)
	rec := newSubagentRecorder()
	svc := h.Connect(rec)
	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	rec.setParent(created.SessionID)

	// 1. 取消主轮：后台子代理不被误杀，但完成后暂缓自动唤醒，/compact 不得误解除暂缓。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("启动后挂起主轮")},
	}); err != nil {
		t.Fatal(err)
	}
	<-mainEntered
	<-childEntered
	if err := svc.CancelTurn(t.Context(), protocol.CancelTurnRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	if end := rec.waitEnd(t, "取消主轮"); end.StopReason != protocol.StopCancelled {
		t.Fatalf("主轮应以 cancelled 结束，实际 %+v", end)
	}
	releaseChild()
	paused := rec.waitSubagent(t, "暂缓唤醒且待处理数=1", func(st protocol.SubagentState) bool {
		return st.AutoWakePaused && st.PendingCount == 1
	})
	completedChildID := paused.Items[0].SessionID
	if paused.Items[0].Status != protocol.SubagentCompleted {
		t.Fatalf("子代理应在后台正常完成，实际 %+v", paused.Items[0])
	}
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("/compact")},
	}); !errors.Is(err, protocol.ErrNothingToCompact) {
		t.Fatalf("短会话 /compact 应返回 ErrNothingToCompact，实际 %v", err)
	}
	if err := svc.FlushSubagentResults(t.Context(), protocol.FlushSubagentResultsRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	if end := rec.waitEnd(t, "手动交付唤醒"); end.StopReason != protocol.StopEndTurn {
		t.Fatalf("手动交付唤醒失败: %+v", end)
	}

	// 2. 验证 subagent_max_requests=2（先等派发轮完成再放行子代理，消除时序竞态）。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("触发限步")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "限步派发轮")
	releaseLimit()
	rec.waitSubagent(t, "子代理达到步数上限", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.Title == "限步测试" && it.Status == protocol.SubagentMaxRequests {
				return true
			}
		}
		return false
	})
	_ = rec.waitEnd(t, "限步回报唤醒轮")

	// 3. 验证 subagent(action=stop) 停止子代理且不生成待投递回报（确定性校验，无固定 sleep）。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("测试单停")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "单停派发轮")
	<-stopEntered
	stStop := rec.waitSubagent(t, "可停子代理运行中", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.Title == "单停测试" && it.Status == protocol.SubagentRunning {
				return true
			}
		}
		return false
	})
	var sid string
	for _, it := range stStop.Items {
		if it.Title == "单停测试" {
			sid = it.SessionID
		}
	}
	mu.Lock()
	stopChildID = sid
	mu.Unlock()
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("测试工具停止")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "工具停止轮")
	stAfterStop := rec.waitSubagent(t, "子代理已停止", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.SessionID == sid && it.Status == protocol.SubagentStopped {
				return true
			}
		}
		return false
	})
	if stAfterStop.PendingCount != 0 {
		t.Fatalf("手动停止子代理不应入队待投递回报：%+v", stAfterStop)
	}
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("核对无残留停止回报")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "核对轮")
	mu.Lock()
	gotStoppedNotif := sawStoppedNotif
	mu.Unlock()
	if gotStoppedNotif {
		t.Fatal("已停止的子代理不应产生 <subagent_notification>")
	}

	// 4. 已完成子代理经 send 续跑后被 StopSubagent 停止，重载父会话后权威状态必须还原为 stopped。
	mu.Lock()
	targetResumeID = completedChildID
	mu.Unlock()
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("续跑并准备停止")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "续跑派发轮")
	<-resumeStopEntered
	if err := svc.StopSubagent(t.Context(), protocol.StopSubagentRequest{
		SessionID: created.SessionID, SubagentID: completedChildID,
	}); err != nil {
		t.Fatal(err)
	}
	rec.waitSubagent(t, "续跑子代理已停止", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.SessionID == completedChildID && it.Status == protocol.SubagentStopped {
				return true
			}
		}
		return false
	})
	if err := svc.CloseSession(t.Context(), protocol.CloseSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := svc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	var foundStopped bool
	for _, it := range reopened.State.Subagents.Items {
		if it.SessionID == completedChildID && it.Status == protocol.SubagentStopped {
			foundStopped = true
		}
	}
	if !foundStopped {
		t.Fatalf("续跑后被停的子代理重载状态错误：%+v", reopened.State.Subagents.Items)
	}
}

func TestE2ESubagentErrorFidelityReloadPollSystemAndInTurnSend(t *testing.T) {
	errChildRelease := make(chan struct{})
	releaseErrChild := sync.OnceFunc(func() { close(errChildRelease) })

	step2Hold := make(chan struct{})
	step2Entered := make(chan struct{}, 1)
	step3Hold := make(chan struct{})
	step3Entered := make(chan struct{}, 1)
	releaseStep2 := sync.OnceFunc(func() { close(step2Hold) })
	releaseStep3 := sync.OnceFunc(func() { close(step3Hold) })

	inTurnChildHold := make(chan struct{})
	inTurnChildEntered := make(chan struct{}, 1)
	releaseInTurnChild := sync.OnceFunc(func() { close(inTurnChildHold) })

	dropChildHold := make(chan struct{})
	dropChildEntered := make(chan struct{}, 1)
	releaseDropChild := sync.OnceFunc(func() { close(dropChildHold) })

	var mu sync.Mutex
	var childFailCalls int
	var sawInTurnPrompt bool
	var childSawInTurnSend bool
	var inTurnSubID string
	var dropSubID string
	var dropChildStep int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		tools := extractToolNames(raw)
		isChild := !slices.Contains(tools, "subagent")

		if isChild {
			switch {
			case strings.Contains(body, "先读后错子任务"):
				select {
				case <-errChildRelease:
				case <-r.Context().Done():
					return
				}
				mu.Lock()
				childFailCalls++
				callNum := childFailCalls
				mu.Unlock()
				if callNum == 1 {
					writeFirstStepWithTool(w, "第一步中间输出", "call_read_err")
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"upstream-boom"}}`))

			case strings.Contains(body, "快速回报子任务"):
				writeSSEText(w, "快速子任务结果", 10, 5)

			case strings.Contains(body, "运行中插队子任务"):
				if strings.Contains(body, "运行中补充要求") {
					mu.Lock()
					childSawInTurnSend = true
					mu.Unlock()
					writeSSEText(w, "已采纳运行中补充要求", 10, 5)
					return
				}
				select {
				case inTurnChildEntered <- struct{}{}:
				default:
				}
				select {
				case <-inTurnChildHold:
					writeSSEText(w, "首步完成", 10, 5)
				case <-r.Context().Done():
				}

			case strings.Contains(body, "异常作废插队子任务"):
				mu.Lock()
				dropChildStep++
				step := dropChildStep
				mu.Unlock()
				if step == 1 {
					select {
					case dropChildEntered <- struct{}{}:
					default:
					}
					select {
					case <-dropChildHold:
						w.WriteHeader(http.StatusBadRequest)
						_, _ = w.Write([]byte(`{"error":{"message":"child-crash"}}`))
					case <-r.Context().Done():
					}
					return
				}
				writeSSEText(w, "不应到达", 10, 5)

			default:
				writeSSEText(w, "子代理兜底", 10, 5)
			}
			return
		}

		switch {
		case strings.Contains(body, "向异常子代理插队发送"):
			if strings.Contains(body, "call_drop_send") &&
				strings.Contains(body, "已将补充消息排入运行中子代理") {
				writeSSEText(w, "已排队作废指令", 10, 5)
				return
			}
			mu.Lock()
			sid := dropSubID
			mu.Unlock()
			args, _ := json.Marshal(map[string]any{
				"action": "send", "subagent_id": sid, "prompt": "未执行的补充指令XYZ",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_drop_send", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "派发异常作废插队测试"):
			if strings.Contains(body, "call_drop_start") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发异常作废测试", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "异常作废测试", "prompt": "异常作废插队子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_drop_start", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "向运行中子代理插队发送"):
			if strings.Contains(body, "call_it_send") &&
				strings.Contains(body, "已将补充消息排入运行中子代理") {
				writeSSEText(w, "已插队注入运行中子代理", 10, 5)
				return
			}
			mu.Lock()
			sid := inTurnSubID
			mu.Unlock()
			args, _ := json.Marshal(map[string]any{
				"action": "send", "subagent_id": sid, "prompt": "运行中补充要求",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_it_send", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "派发运行中插队测试"):
			if strings.Contains(body, "call_it_start") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发运行中插队子任务", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "运行中插队测试", "prompt": "运行中插队子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_it_start", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "测试注入与插队"):
			if strings.Contains(body, "插队追问内容") {
				mu.Lock()
				sawInTurnPrompt = true
				mu.Unlock()
				writeSSEText(w, "已处理注入与插队", 10, 5)
				return
			}
			if strings.Contains(body, "快速子任务结果") {
				select {
				case step3Entered <- struct{}{}:
				default:
				}
				select {
				case <-step3Hold:
					writeSSEText(w, "已消化子任务回报", 10, 5)
				case <-r.Context().Done():
				}
				return
			}
			if strings.Contains(body, "call_fast_sub") && strings.Contains(body, "已异步启动子代理") {
				select {
				case step2Entered <- struct{}{}:
				default:
				}
				select {
				case <-step2Hold:
					writeSSEText(w, "本轮准备结束但会被注入续跑", 10, 5)
				case <-r.Context().Done():
				}
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "快速子任务", "prompt": "快速回报子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_fast_sub", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "测试错误保真"):
			if strings.Contains(body, "子代理运行失败") {
				writeSSEText(w, "主会话收到失败回报", 10, 5)
				return
			}
			if strings.Contains(body, "call_err_sub") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已派发错误子任务", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "错误保真测试", "prompt": "先读后错子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_err_sub", Name: "subagent", Args: string(args)},
			}, 10)

		default:
			writeSSEText(w, "主会话兜底", 10, 5)
		}
	}))
	t.Cleanup(func() {
		releaseErrChild()
		releaseStep2()
		releaseStep3()
		releaseInTurnChild()
		releaseDropChild()
		srv.Close()
	})

	cwd, _, _, h := setupSubagentEnv(t, srv.URL, nil)
	rec := newSubagentRecorder()
	svc := h.Connect(rec)
	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	rec.setParent(created.SessionID)

	// 1. 验证错误回报保真与重载还原（先等派发轮结束再放行子代理，避免被吸进首轮导致超时）。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("测试错误保真")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "错误子任务派发轮")
	releaseErrChild()
	_ = rec.waitEnd(t, "错误回报唤醒轮")

	rec.mu.Lock()
	var errChunk *protocol.SubagentResultChunk
	for _, u := range rec.updates {
		if c, ok := u.(protocol.SubagentResultChunk); ok && c.Title == "错误保真测试" {
			errChunk = new(c)
		}
	}
	rec.mu.Unlock()
	if errChunk == nil || errChunk.Status != protocol.SubagentError ||
		!strings.HasPrefix(errChunk.Content, "子代理运行失败：") ||
		!strings.Contains(errChunk.Content, "400 Bad Request") ||
		!strings.Contains(errChunk.Content, "第一步中间输出") {
		t.Fatalf("子代理失败回报未保真携带错误原因: %+v", errChunk)
	}

	if err := svc.CloseSession(t.Context(), protocol.CloseSessionRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := svc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.State.Subagents.Items) != 1 ||
		reopened.State.Subagents.Items[0].Status != protocol.SubagentError ||
		reopened.State.Subagents.Items[0].Requests < 1 ||
		reopened.State.Subagents.Items[0].Error == "" {
		t.Fatalf("重载父会话后未经 sessions.meta 还原错误状态、步数与错误文本: %+v",
			reopened.State.Subagents.Items)
	}

	// 2. 验证 PollSystem 注入续跑本轮后，仍允许用户发送 PromptInTurn 而不报 ErrTurnChanged。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("测试注入与插队")},
	}); err != nil {
		t.Fatal(err)
	}
	<-step2Entered
	rec.waitSubagent(t, "快速子任务完成待注入", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.Title == "快速子任务" && it.Status == protocol.SubagentCompleted {
				return true
			}
		}
		return false
	})
	releaseStep2()
	<-step3Entered
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("插队追问内容")},
		Delivery:  protocol.PromptInTurn,
		RunID:     rec.activeRunID(),
	}); err != nil {
		t.Fatalf("PollSystem 续跑轮内提交 PromptInTurn 不应被锁死，实际 %v", err)
	}
	releaseStep3()
	if end := rec.waitEnd(t, "注入与插队轮"); end.StopReason != protocol.StopEndTurn {
		t.Fatalf("注入与插队轮异常结束: %+v", end)
	}
	mu.Lock()
	gotInTurn := sawInTurnPrompt
	mu.Unlock()
	if !gotInTurn {
		t.Fatal("PollSystem 续跑后排入的 PromptInTurn 未在同一轮内送达模型")
	}

	// 3. 验证运行中 send（PromptInTurn）向活跃子代理注入补充指令并在同轮生效。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("派发运行中插队测试")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "运行中插队派发轮")
	<-inTurnChildEntered
	stIT := rec.waitSubagent(t, "运行中插队子代理运行中", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.Title == "运行中插队测试" && it.Status == protocol.SubagentRunning {
				return true
			}
		}
		return false
	})
	for _, it := range stIT.Items {
		if it.Title == "运行中插队测试" {
			mu.Lock()
			inTurnSubID = it.SessionID
			mu.Unlock()
		}
	}
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("向运行中子代理插队发送")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "运行中 send 轮")
	releaseInTurnChild()
	_ = rec.waitEnd(t, "运行中插队完成唤醒轮")
	mu.Lock()
	gotChildInTurn := childSawInTurnSend
	mu.Unlock()
	if !gotChildInTurn {
		t.Fatal("运行中 send 指令未被子代理在同一轮内收到")
	}

	// 4. 验证子代理异常结束时，未消费的运行中 send 指令会在回报中如实告知父会话。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("派发异常作废插队测试")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "异常作废派发轮")
	<-dropChildEntered
	stDrop := rec.waitSubagent(t, "异常作废子代理运行中", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.Title == "异常作废测试" && it.Status == protocol.SubagentRunning {
				return true
			}
		}
		return false
	})
	for _, it := range stDrop.Items {
		if it.Title == "异常作废测试" {
			mu.Lock()
			dropSubID = it.SessionID
			mu.Unlock()
		}
	}
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("向异常子代理插队发送")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "排队作废指令轮")
	releaseDropChild()
	_ = rec.waitEnd(t, "异常作废回报唤醒轮")
	rec.mu.Lock()
	var dropChunk *protocol.SubagentResultChunk
	for _, u := range rec.updates {
		if c, ok := u.(protocol.SubagentResultChunk); ok && c.Title == "异常作废测试" {
			dropChunk = new(c)
		}
	}
	rec.mu.Unlock()
	if dropChunk == nil || !strings.Contains(dropChunk.Content, "未执行的补充指令XYZ") {
		t.Fatalf("子代理异常结束时未在回报中声明作废的运行中 send 指令：%+v", dropChunk)
	}
}

func TestE2ESubagentLimitsModelSwitchSidechatAndACP(t *testing.T) {
	holdSix := make(chan struct{})
	releaseSix := sync.OnceFunc(func() { close(holdSix) })
	singleHold := make(chan struct{})
	releaseSingle := sync.OnceFunc(func() { close(singleHold) })

	var mu sync.Mutex
	var hitConcurrencyLimit bool
	var resumedModel string
	var sideRejectedSubagent bool
	var resumeTargetID string
	var wakeLoopCount int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		modelName, _ := raw["model"].(string)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		tools := extractToolNames(raw)
		isChild := !slices.Contains(tools, "subagent")

		if isChild {
			switch {
			case strings.Contains(body, "占位并发子任务"):
				select {
				case <-holdSix:
					writeSSEText(w, "并发子任务结束", 10, 5)
				case <-r.Context().Done():
				}
			case strings.Contains(body, "切模型续跑验证"):
				mu.Lock()
				resumedModel = modelName
				mu.Unlock()
				writeSSEText(w, "新模型续跑完成", 10, 5)
			case strings.Contains(body, "自主循环子任务"):
				writeSSEText(w, "循环子任务完成", 10, 5)
			default:
				select {
				case <-singleHold:
					writeSSEText(w, "初始子任务完成", 10, 5)
				case <-r.Context().Done():
				}
			}
			return
		}

		if strings.Contains(body, "【只读旁白说明】") {
			if strings.Contains(body, "当前是只读旁白，不能调度子代理") {
				mu.Lock()
				sideRejectedSubagent = true
				mu.Unlock()
				writeSSEText(w, "旁白已拒绝调度子代理", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "非法旁白子代理", "prompt": "不应运行",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_side_sub", Name: "subagent", Args: string(args)},
			}, 10)
			return
		}

		switch {
		case strings.Contains(body, "测试无限自主唤醒上限"):
			notifs := strings.Count(body, "<subagent_notification>\\nsubagent_id:")
			wantSpawn := notifs + 1
			callID := fmt.Sprintf("call_wake_%d", wantSpawn)
			if strings.Contains(body, callID) {
				writeSSEText(w, fmt.Sprintf("已派发第 %d 轮循环子代理", wantSpawn), 10, 5)
				return
			}
			mu.Lock()
			wakeLoopCount = wantSpawn
			mu.Unlock()
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": fmt.Sprintf("循环%d", wantSpawn),
				"prompt": "自主循环子任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: callID, Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "测试并发上限"):
			if strings.Contains(body, "同时运行的子代理已达上限") {
				mu.Lock()
				hitConcurrencyLimit = true
				mu.Unlock()
				writeSSEText(w, "已命中并发上限", 10, 5)
				return
			}
			var calls []sseToolCall
			for i := range 7 {
				args, _ := json.Marshal(map[string]any{
					"action": "start", "description": fmt.Sprintf("并发%d", i+1), "prompt": "占位并发子任务",
				})
				calls = append(calls, sseToolCall{
					ID: fmt.Sprintf("call_conc_%d", i), Name: "subagent", Args: string(args),
				})
			}
			writeSSEToolCalls(w, calls, 10)

		case strings.Contains(body, "切模型后恢复子代理"):
			if strings.Contains(body, "call_m2_send") &&
				strings.Contains(body, "已基于原有上下文异步恢复子代理运行") {
				writeSSEText(w, "已用新模型续跑", 10, 5)
				return
			}
			mu.Lock()
			rid := resumeTargetID
			mu.Unlock()
			args, _ := json.Marshal(map[string]any{
				"action": "send", "subagent_id": rid, "prompt": "切模型续跑验证",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_m2_send", Name: "subagent", Args: string(args)},
			}, 10)

		case strings.Contains(body, "新建单个子代理"):
			if strings.Contains(body, "call_one") && strings.Contains(body, "已异步启动子代理") {
				writeSSEText(w, "已启动单个子代理", 10, 5)
				return
			}
			args, _ := json.Marshal(map[string]any{
				"action": "start", "description": "单子代理", "prompt": "初始任务",
			})
			writeSSEToolCalls(w, []sseToolCall{
				{ID: "call_one", Name: "subagent", Args: string(args)},
			}, 10)

		default:
			writeSSEText(w, "ok", 10, 5)
		}
	}))
	t.Cleanup(func() {
		releaseSix()
		releaseSingle()
		srv.Close()
	})

	cwd, atlasDir, c, _ := setupSubagentEnv(t, srv.URL, nil)
	agentsCfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "stub", Name: "StubACP", Command: "stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(atlasDir, agentsCfg, nil); err != nil {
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
	h := hub.New(c.Connect, hub.Options{ConfigDir: atlasDir, Dial: dial})
	t.Cleanup(func() { _ = h.Close(context.Background()) })

	rec := newSubagentRecorder()
	svc := h.Connect(rec)

	// 1. 外部 ACP 会话对 StopSubagent / FlushSubagentResults 返回 ErrUnsupported。
	ext, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd, AgentID: "stub"})
	if err != nil {
		t.Fatal(err)
	}
	if ext.State.Capabilities.Subagents {
		t.Fatal("外部 ACP 会话不应声明支持 Subagents")
	}
	if err := svc.StopSubagent(t.Context(), protocol.StopSubagentRequest{
		SessionID: ext.SessionID,
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("外部 ACP StopSubagent 应返回 ErrUnsupported，实际 %v", err)
	}
	if err := svc.FlushSubagentResults(t.Context(), protocol.FlushSubagentResultsRequest{
		SessionID: ext.SessionID,
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("外部 ACP FlushSubagentResults 应返回 ErrUnsupported，实际 %v", err)
	}

	// 2. 旁白硬拦截 subagent 工具。
	s1, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	sideDone := make(chan struct{}, 1)
	sideSvc := h.Connect(subFuncWrap(func(n protocol.Notification) {
		if n.SessionID != s1.SessionID {
			return
		}
		if su, ok := n.Update.(protocol.SideChatUpdate); ok {
			if rs, ok := su.Update.(protocol.RunStateUpdate); ok && !rs.Running {
				select {
				case sideDone <- struct{}{}:
				default:
				}
			}
		}
	}))
	if _, err := sideSvc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: s1.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sideSvc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: s1.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("尝试在旁白里派发子代理")},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sideDone:
	case <-time.After(5 * time.Second):
		t.Fatal("等待旁白拦截 subagent 结束超时")
	}
	mu.Lock()
	gotSideReject := sideRejectedSubagent
	mu.Unlock()
	if !gotSideReject {
		t.Fatal("旁白执行层未拦截 subagent 工具调用")
	}

	// 3. 并发上限 6：一次调用 7 个 start，第 7 个返回上限错误；然后全部停止。
	rec.setParent(s1.SessionID)
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: s1.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("测试并发上限")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec.waitEnd(t, "并发上限轮")
	mu.Lock()
	gotConcLimit := hitConcurrencyLimit
	mu.Unlock()
	if !gotConcLimit {
		t.Fatal("同时启动 7 个子代理时未命中并发上限 6")
	}
	if err := svc.StopSubagent(t.Context(), protocol.StopSubagentRequest{
		SessionID: s1.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	rec.waitSubagent(t, "全部 6 个并发子代理已停止", func(st protocol.SubagentState) bool {
		for _, it := range st.Items {
			if it.Status == protocol.SubagentRunning {
				return false
			}
		}
		return len(st.Items) == 6
	})

	// 4. 父会话切换模型后，send 恢复已有子代理应同步跟随新模型 m2。
	s2, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	rec2 := newSubagentRecorder()
	rec2.setParent(s2.SessionID)
	svc2 := h.Connect(rec2)
	if _, err := svc2.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: s2.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: s2.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("新建单个子代理")},
	}); err != nil {
		t.Fatal(err)
	}
	_ = rec2.waitEnd(t, "单子代理轮 1")
	releaseSingle()
	stDone := rec2.waitSubagent(t, "单个子代理完成", func(st protocol.SubagentState) bool {
		return len(st.Items) == 1 && st.Items[0].Status == protocol.SubagentCompleted
	})
	_ = rec2.waitEnd(t, "单子代理唤醒轮")
	mu.Lock()
	resumeTargetID = stDone.Items[0].SessionID
	mu.Unlock()
	if _, err := svc2.SetConfigOption(t.Context(), protocol.SetConfigOptionRequest{
		SessionID: s2.SessionID, ConfigID: protocol.ConfigModel, Value: "p/m2",
	}); err != nil {
		t.Fatalf("切换父会话模型失败：%v", err)
	}
	if _, err := svc2.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: s2.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("切模型后恢复子代理")},
	}); err != nil {
		t.Fatal(err)
	}
	rec2.waitSubagent(t, "新模型续跑完成", func(st protocol.SubagentState) bool {
		return len(st.Items) == 1 && st.Items[0].Status == protocol.SubagentCompleted &&
			st.Items[0].Requests >= 2
	})
	mu.Lock()
	gotResumedModel := resumedModel
	mu.Unlock()
	if gotResumedModel != "m2" {
		t.Fatalf("父会话切换模型后 send 恢复子代理未跟随新模型：got=%q want=m2", gotResumedModel)
	}

	// 5. 连续自主唤醒达到预算上限（8 轮）后自动置 AutoWakePaused=true，停止无限循环。
	s3, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	rec3 := newSubagentRecorder()
	rec3.setParent(s3.SessionID)
	svc3 := h.Connect(rec3)
	if _, err := svc3.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: s3.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc3.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: s3.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("测试无限自主唤醒上限")},
	}); err != nil {
		t.Fatal(err)
	}
	pausedLoop := rec3.waitSubagent(t, "自主唤醒达限自动暂缓", func(st protocol.SubagentState) bool {
		return st.AutoWakePaused && st.PendingCount > 0
	})
	mu.Lock()
	gotWakeLoops := wakeLoopCount
	mu.Unlock()
	if !pausedLoop.AutoWakePaused || pausedLoop.PendingCount == 0 || gotWakeLoops < 8 {
		t.Fatalf("自主唤醒预算未生效：state=%+v loops=%d", pausedLoop, gotWakeLoops)
	}
}

func writeFirstStepWithTool(w http.ResponseWriter, text, callID string) {
	w.Header().Set("Content-Type", "text/event-stream")
	args, _ := json.Marshal(map[string]any{"path": "missing.txt"})
	txtDelta, _ := json.Marshal(map[string]any{
		"type": "response.output_text.delta", "delta": text,
	})
	completed, _ := json.Marshal(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"usage": map[string]any{
				"input_tokens": 10, "output_tokens": 5, "total_tokens": 15,
			},
			"output": []map[string]any{
				{
					"type": "message", "role": "assistant",
					"content": []map[string]any{{
						"type": "output_text", "text": text,
					}},
				},
				{
					"type": "function_call", "id": "fc_r",
					"call_id": callID, "name": "read",
					"arguments": string(args),
				},
			},
		},
	})
	_, _ = w.Write([]byte("data: " + string(txtDelta) +
		"\n\ndata: " + string(completed) + "\n\n"))
}

type subFuncWrap func(protocol.Notification)

func (f subFuncWrap) Receive(n protocol.Notification) { f(n) }

func extractSystemPrompt(raw map[string]any) string {
	items, _ := raw["input"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		if m["role"] == "system" {
			if s, ok := m["content"].(string); ok {
				return s
			}
		}
	}
	return ""
}
