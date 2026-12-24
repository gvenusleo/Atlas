package hub_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/acpclient"
	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/hub"
	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/store"
)

type sideRecorder struct {
	mainEnds    chan protocol.RunStateUpdate
	sideEnds    chan protocol.RunStateUpdate
	sideCleared chan struct{}
	compactions atomic.Int32
}

func newSideRecorder() *sideRecorder {
	return &sideRecorder{
		mainEnds:    make(chan protocol.RunStateUpdate, 16),
		sideEnds:    make(chan protocol.RunStateUpdate, 16),
		sideCleared: make(chan struct{}, 8),
	}
}

func (r *sideRecorder) Receive(n protocol.Notification) {
	switch u := n.Update.(type) {
	case protocol.RunStateUpdate:
		if !u.Running {
			r.mainEnds <- u
		}
	case protocol.SideChatUpdate:
		if u.Cleared {
			r.sideCleared <- struct{}{}
			return
		}
		if _, ok := u.Update.(protocol.CompactionUpdate); ok {
			r.compactions.Add(1)
		}
		if rs, ok := u.Update.(protocol.RunStateUpdate); ok && !rs.Running {
			r.sideEnds <- rs
		}
	}
}

func waitRunEnd(t *testing.T, ch <-chan protocol.RunStateUpdate, label string) protocol.RunStateUpdate {
	t.Helper()
	select {
	case rs := <-ch:
		return rs
	case <-time.After(5 * time.Second):
		t.Fatalf("等待 %s 结束超时", label)
		return protocol.RunStateUpdate{}
	}
}

func extractToolNames(raw map[string]any) []string {
	list, _ := raw["tools"].([]any)
	names := make([]string, 0, len(list))
	for _, entry := range list {
		m, _ := entry.(map[string]any)
		if name, _ := m["name"].(string); name != "" {
			names = append(names, name)
		}
	}
	return names
}

type sideProbe struct {
	mu             sync.Mutex
	mainTools      []string
	sideTools      []string
	sideHadContext bool
	sideHadNotice  bool
	writeBlocked   bool
	editBlocked    bool
	readSucceeded  bool
	shellSucceeded bool
	mainSecondBody string
	sideThirdBody  string
	sideAfterClear string
	sideStep       int
}

func startSideE2EServer(
	t *testing.T, mainBlocked, releaseMain chan struct{},
) (*httptest.Server, *sideProbe) {
	t.Helper()
	p := &sideProbe{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.UnmarshalRead(r.Body, &raw); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		tools := extractToolNames(raw)

		switch {
		case strings.Contains(body, "【只读旁白说明】"):
			handleSideRequest(w, encoded, body, tools, p)
		case strings.Contains(body, "主问题二"):
			p.mu.Lock()
			p.mainSecondBody = body
			p.mu.Unlock()
			close(mainBlocked)
			<-releaseMain
			writeSSEText(w, "主回答二", 40, 10)
		default:
			p.mu.Lock()
			p.mainTools = tools
			p.mu.Unlock()
			writeSSEText(w, "主回答一", 30, 10)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, p
}

func handleSideRequest(
	w http.ResponseWriter, encoded []byte, body string, tools []string, p *sideProbe,
) {
	p.mu.Lock()
	p.sideStep++
	step := p.sideStep
	if step == 1 {
		p.sideTools = tools
		p.sideHadContext = strings.Contains(body, "主问题一") && strings.Contains(body, "主回答一")
		p.sideHadNotice = strings.Contains(body, "严禁修改任何文件")
	}
	if step == 4 {
		p.sideThirdBody = body
	}
	if step == 5 {
		p.sideAfterClear = body
	}
	p.mu.Unlock()

	switch step {
	case 1:
		writeSSEToolCalls(w, []sseToolCall{
			{ID: "sw", Name: "write", Args: `{"path":"blocked.txt","content":"no"}`},
			{
				ID: "se", Name: "edit",
				Args: `{"path":"note.txt","edits":[{"oldText":"secret","newText":"hacked"}]}`,
			},
			{ID: "sr", Name: "read", Args: `{"path":"note.txt"}`},
			{ID: "sh", Name: "shell", Args: `{"command":"echo shell-ok"}`},
		}, 80)
	case 2:
		recordSideToolOutputs(encoded, p)
		writeSSEText(w, "旁白回答一：读到了 secret-value", 90, 15)
	case 3:
		writeSSEText(w, "旁白回答二：并行完成", 110, 12)
	case 4:
		writeSSEText(w, "旁白回答三：仍固定首轮快照", 120, 10)
	default:
		writeSSEText(w, "旁白清空后刷新回答", 60, 10)
	}
}

func recordSideToolOutputs(encoded []byte, p *sideProbe) {
	var req wireResponsesReq
	_ = json.Unmarshal(encoded, &req)
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, item := range req.Input {
		if item.Type != "function_call_output" {
			continue
		}
		outBytes, _ := json.Marshal(item.Output)
		text := string(outBytes)
		switch item.CallID {
		case "sw":
			p.writeBlocked = strings.Contains(text, "禁止修改文件")
		case "se":
			p.editBlocked = strings.Contains(text, "禁止修改文件")
		case "sr":
			p.readSucceeded = strings.Contains(text, "secret-value")
		case "sh":
			p.shellSucceeded = strings.Contains(text, "shell-ok")
		}
	}
}

func TestSideChatEndToEnd(t *testing.T) {
	workDir := t.TempDir()
	notePath := filepath.Join(workDir, "note.txt")
	if err := os.WriteFile(notePath, []byte("secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mainBlocked, releaseMain := make(chan struct{}), make(chan struct{})
	srv, probe := startSideE2EServer(t, mainBlocked, releaseMain)
	atlasDir, dbPath := setupE2EEnv(t, srv.URL, 64000, 1800)
	h, _ := openE2EHub(t, atlasDir, dbPath)
	rec := newSideRecorder()
	svc := h.Connect(rec)

	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatal(err)
	}
	if !created.State.Capabilities.SideChat ||
		!slices.ContainsFunc(created.State.Commands, func(c protocol.Command) bool {
			return c.Name == "btw"
		}) {
		t.Fatalf("内置会话应支持旁白并暴露 /btw 命令：%+v", created.State)
	}

	// 1. 主会话完成首轮，随后执行旁白首轮并校验工具拦截/放行、缓存声明与正常终态。
	sendMain := func(text string) {
		t.Helper()
		if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
			SessionID: created.SessionID,
			Prompt:    []protocol.ContentBlock{protocol.Text(text)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	sendSide := func(text string) protocol.RunStateUpdate {
		t.Helper()
		if _, err := svc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
			SessionID: created.SessionID,
			Prompt:    []protocol.ContentBlock{protocol.Text(text)},
		}); err != nil {
			t.Fatal(err)
		}
		return waitRunEnd(t, rec.sideEnds, text)
	}

	sendMain("主问题一")
	if end := waitRunEnd(t, rec.mainEnds, "主问题一"); end.Error != "" ||
		end.StopReason != protocol.StopEndTurn {
		t.Fatalf("主会话首轮终态异常：%+v", end)
	}
	if end := sendSide("旁白问题一"); end.Error != "" || end.StopReason != protocol.StopEndTurn {
		t.Fatalf("旁白首轮终态应为 StopEndTurn，实际：%+v", end)
	}
	verifySideToolsAndFiles(t, workDir, notePath, probe)

	// 2. 主会话阻塞期间并行运行旁白二轮；主会话结束后再问三轮验证仍固定在首轮快照。
	sendMain("主问题二")
	select {
	case <-mainBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("等待主会话二轮阻塞超时")
	}
	if end := sendSide("旁白问题二"); end.Error != "" || end.StopReason != protocol.StopEndTurn {
		t.Fatalf("并行旁白二轮终态异常：%+v", end)
	}
	close(releaseMain)
	if end := waitRunEnd(t, rec.mainEnds, "主问题二"); end.Error != "" {
		t.Fatalf("主会话二轮失败：%+v", end)
	}
	if end := sendSide("旁白问题三"); end.Error != "" || end.StopReason != protocol.StopEndTurn {
		t.Fatalf("旁白三轮终态异常：%+v", end)
	}

	probe.mu.Lock()
	if strings.Contains(probe.mainSecondBody, "旁白问题一") {
		t.Fatal("主会话上下文不应包含旁白消息")
	}
	if strings.Contains(probe.sideThirdBody, "主回答二") {
		t.Fatal("未清空旁白前追问应固定在首轮快照以复用缓存")
	}
	probe.mu.Unlock()

	// 3. 验证主历史零污染、第二连接 OpenSession 还原快照且不暴露内部模板、清空后抓取最新上下文。
	hist, err := svc.ListHistory(t.Context(), protocol.ListHistoryRequest{
		SessionID: created.SessionID, Limit: 50,
	})
	if err != nil || historyContainsReply(hist.Updates, "旁白回答一：读到了 secret-value") {
		t.Fatalf("主历史被旁白污染或读取失败：err=%v", err)
	}
	svc2 := h.Connect(newSideRecorder())
	opened, err := svc2.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: created.SessionID,
	})
	if err != nil || !historyContainsReply(opened.State.SideChat.Updates, "旁白回答三：仍固定首轮快照") {
		t.Fatalf("OpenSession 未还原旁白快照：err=%v updates=%#v", err, opened.State.SideChat.Updates)
	}
	for _, u := range opened.State.SideChat.Updates {
		if uc, ok := u.(protocol.UserMessageChunk); ok &&
			strings.Contains(uc.Content.Text, "【只读旁白说明】") {
			t.Fatalf("回放用户消息不应暴露内部提示词：%q", uc.Content.Text)
		}
	}

	if err := svc.ClearSideChat(t.Context(), protocol.ClearSideChatRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	<-rec.sideCleared
	if end := sendSide("清空后新旁白"); end.Error != "" || end.StopReason != protocol.StopEndTurn {
		t.Fatalf("清空后新旁白失败：%+v", end)
	}
	probe.mu.Lock()
	if !strings.Contains(probe.sideAfterClear, "主回答二") {
		t.Fatal("清空旁白后重新提问应抓取主会话最新上下文")
	}
	probe.mu.Unlock()
}

func verifySideToolsAndFiles(t *testing.T, workDir, notePath string, p *sideProbe) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(workDir, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatalf("write 工具应被硬拦截：%v", err)
	}
	data, err := os.ReadFile(notePath)
	if err != nil || string(data) != "secret-value\n" {
		t.Fatalf("edit 工具应被硬拦截，文件内容被改写：%q err=%v", string(data), err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Equal(p.mainTools, p.sideTools) {
		t.Fatalf("工具声明应完全一致以命中缓存：main=%v side=%v", p.mainTools, p.sideTools)
	}
	if !p.sideHadContext || !p.sideHadNotice ||
		!p.writeBlocked || !p.editBlocked || !p.readSucceeded || !p.shellSucceeded {
		t.Fatalf("旁白工具校验不符：%+v", p)
	}
}

func TestSideChatCancelClearAndNoCompaction(t *testing.T) {
	workDir := t.TempDir()
	inFlight := make(chan struct{}, 4)
	release := make(chan struct{})
	var reqCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		switch {
		case strings.Contains(body, "阻塞旁白"):
			inFlight <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		case strings.Contains(body, "触发超限"):
			reqCount.Add(1)
			writeOverflowError(w)
		default:
			writeSSEText(w, "常规回答", 5000, 100)
		}
	}))
	t.Cleanup(srv.Close)

	// 故意配小窗口（6000）制造高水位，并触发 overflow，验证旁白绝不触发压缩与工具折叠。
	atlasDir, dbPath := setupE2EEnv(t, srv.URL, 6000, 1)
	h, _ := openE2EHub(t, atlasDir, dbPath)
	rec := newSideRecorder()
	svc := h.Connect(rec)
	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 高水位 + 超限错误：只请求一次模型直接返回错误，不触发摘要压缩；同时校验拒绝图片块。
	if _, err := svc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt: []protocol.ContentBlock{
			protocol.Text("带图提问"),
			protocol.Image("iVBORw0KGgo=", "image/png"),
		},
	}); err == nil {
		t.Fatal("旁白应拒绝携带图片块的消息")
	}
	if _, err := svc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("触发超限")},
	}); err != nil {
		t.Fatal(err)
	}
	end := waitRunEnd(t, rec.sideEnds, "超限旁白")
	if end.Error == "" || rec.compactions.Load() != 0 || reqCount.Load() != 1 {
		t.Fatalf("旁白超限不应触发压缩：end=%+v compactions=%d reqs=%d",
			end, rec.compactions.Load(), reqCount.Load())
	}

	// 2. 旁白运行中：并发 SendSidePrompt 与 DeleteSession 均返回 ErrBusy；CancelSideTurn 生效。
	runResp, err := svc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("阻塞旁白一")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !runResp.Run.Running || runResp.Run.RunID == 0 {
		t.Fatalf("SendSidePrompt 应返回已激活运行态：%+v", runResp.Run)
	}
	<-inFlight
	if _, err := svc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("重复发")},
	}); !errors.Is(err, protocol.ErrBusy) {
		t.Fatalf("旁白忙碌时再发应返回 ErrBusy，实际：%v", err)
	}
	if err := svc.DeleteSession(t.Context(), protocol.DeleteSessionRequest{
		SessionID: created.SessionID,
	}); !errors.Is(err, protocol.ErrBusy) {
		t.Fatalf("旁白运行中删除会话应返回 ErrBusy，实际：%v", err)
	}
	if err := svc.CancelSideTurn(t.Context(), protocol.CancelSideTurnRequest{
		SessionID: created.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	if end := waitRunEnd(t, rec.sideEnds, "取消旁白"); end.StopReason != protocol.StopCancelled {
		t.Fatalf("取消旁白应返回 StopCancelled，实际：%+v", end)
	}

	// 3. 旁白运行中并发 ClearSideChat：实际取消上游请求、屏蔽旧代次终态、广播清空，
	// 且未落库内存会话仍支持第二连接 OpenSession 还原旁白快照与水位。
	canceled := make(chan struct{}, 2)
	cancelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		if strings.Contains(string(encoded), "清空后验证") {
			writeSSEText(w, "清空后新答复", 30, 10)
			return
		}
		inFlight <- struct{}{}
		<-r.Context().Done()
		canceled <- struct{}{}
	}))
	t.Cleanup(cancelSrv.Close)
	cancelDir, cancelDB := setupE2EEnv(t, cancelSrv.URL, 6000, 1)
	cancelHub, _ := openE2EHub(t, cancelDir, cancelDB)
	cancelRec := newSideRecorder()
	cancelSvc := cancelHub.Connect(cancelRec)
	cancelSess, err := cancelSvc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cancelSvc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: cancelSess.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("阻塞待清")},
	}); err != nil {
		t.Fatal(err)
	}
	<-inFlight
	if err := cancelSvc.ClearSideChat(t.Context(), protocol.ClearSideChatRequest{
		SessionID: cancelSess.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	<-cancelRec.sideCleared
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("ClearSideChat 应取消在途旁白上游请求")
	}
	// 等待旧协程完全退出后再发一轮，验证收到的首条终态属于新轮次（无旧代次终态泄漏）。
	var nextResp protocol.SendSidePromptResponse
	deadline := time.Now().Add(3 * time.Second)
	for {
		nextResp, err = cancelSvc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
			SessionID: cancelSess.SessionID,
			Prompt:    []protocol.ContentBlock{protocol.Text("清空后验证")},
		})
		if err == nil {
			break
		}
		if !errors.Is(err, protocol.ErrBusy) || time.Now().After(deadline) {
			t.Fatalf("清空后重新发起旁白失败：%v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	nextEnd := waitRunEnd(t, cancelRec.sideEnds, "清空后新旁白")
	if nextEnd.PreviousRunID != nextResp.Run.RunID || nextEnd.StopReason != protocol.StopEndTurn {
		t.Fatalf("ClearSideChat 后旧代次泄漏终态或新轮次异常：got=%+v wantRunID=%d",
			nextEnd, nextResp.Run.RunID)
	}
	// 未落库但仍在内存中的会话应允许 OpenSession 重新订阅并带回旁白快照与水位。
	reopenSvc := cancelHub.Connect(newSideRecorder())
	reopened, err := reopenSvc.OpenSession(t.Context(), protocol.OpenSessionRequest{
		SessionID: cancelSess.SessionID,
	})
	if err != nil {
		t.Fatalf("未落库内存会话 OpenSession 失败：%v", err)
	}
	if reopened.State.SideChat.Gen == 0 || reopened.State.SideChat.Seq == 0 ||
		!historyContainsReply(reopened.State.SideChat.Updates, "清空后新答复") {
		t.Fatalf("未落库会话旁白快照或水位异常：%+v", reopened.State.SideChat)
	}
	close(release)
}

func TestSideChatMainInvalidationBroadcastsEnd(t *testing.T) {
	workDir := t.TempDir()
	sideStarted := make(chan struct{}, 2)
	sideCanceled := make(chan struct{}, 2)
	mainStarted := make(chan struct{}, 2)
	releaseMain := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.UnmarshalRead(r.Body, &raw)
		encoded, _ := json.Marshal(raw)
		body := string(encoded)
		switch {
		case strings.Contains(body, "【只读旁白说明】"):
			sideStarted <- struct{}{}
			<-r.Context().Done()
			sideCanceled <- struct{}{}
		case strings.Contains(body, "触发冲突"):
			mainStarted <- struct{}{}
			<-releaseMain
			writeSSEText(w, "主会话二轮答复", 30, 10)
		default:
			writeSSEText(w, "主会话首轮答复", 30, 10)
		}
	}))
	t.Cleanup(srv.Close)

	atlasDir, dbPath := setupE2EEnv(t, srv.URL, 64000, 1800)
	h, _ := openE2EHub(t, atlasDir, dbPath)
	extDB, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = extDB.Close() })
	rec := newSideRecorder()
	svc := h.Connect(rec)
	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{Cwd: workDir})
	if err != nil {
		t.Fatal(err)
	}
	// 先落库一轮主对话。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("首轮落库")},
	}); err != nil {
		t.Fatal(err)
	}
	if end := waitRunEnd(t, rec.mainEnds, "首轮落库"); end.Error != "" {
		t.Fatalf("首轮落库失败：%+v", end)
	}

	// 启动主会话二轮与并行旁白，并在主会话写回前直接删除库记录制造 Invalidated。
	if _, err := svc.SendPrompt(t.Context(), protocol.SendPromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("触发冲突")},
	}); err != nil {
		t.Fatal(err)
	}
	<-mainStarted
	if _, err := svc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("失效时在途旁白")},
	}); err != nil {
		t.Fatal(err)
	}
	<-sideStarted
	if err := extDB.Delete(t.Context(), created.SessionID); err != nil {
		t.Fatal(err)
	}
	close(releaseMain)

	mainEnd := waitRunEnd(t, rec.mainEnds, "主会话失效")
	if !mainEnd.Invalidated {
		t.Fatalf("主会话应以 Invalidated 结束：%+v", mainEnd)
	}
	sideEnd := waitRunEnd(t, rec.sideEnds, "主会话失效联动旁白终态")
	if sideEnd.Running || sideEnd.StopReason != protocol.StopCancelled {
		t.Fatalf("主会话失效时旁白应广播 StopCancelled 终态：%+v", sideEnd)
	}
	select {
	case <-sideCanceled:
	case <-time.After(3 * time.Second):
		t.Fatal("主会话失效时应取消在途旁白上游请求")
	}
}

func TestSideChatExternalUnsupported(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	dir := filepath.Join(homeDir, ".atlas")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.AgentsConfig{
		Agents: []config.AgentConfig{{
			ID: "stub", Name: "Stub ACP", Command: "stub", Enabled: true,
		}},
	}
	if _, err := config.SaveAgents(dir, cfg, nil); err != nil {
		t.Fatal(err)
	}
	c := openRealCore(t, filepath.Join(dir, "atlas.db"))
	h := hub.New(c.Connect, hub.Options{
		ConfigDir: dir,
		Dial: func(context.Context, config.AgentConfig) (*acpclient.Transport, error) {
			cr, sw := io.Pipe()
			sr, cw := io.Pipe()
			ag := &stubAgent{}
			ag.conn = acp.NewAgentSideConnection(ag, sw, sr)
			return &acpclient.Transport{
				Stdin: cw, Stdout: cr,
				Wait:  func() error { <-ag.conn.Done(); return nil },
				Close: func() error { _ = cw.Close(); _ = sw.Close(); return nil },
			}, nil
		},
	})
	t.Cleanup(func() { _ = h.Close(context.Background()) })

	svc := h.Connect(subFunc(func(protocol.Notification) {}))
	created, err := svc.NewSession(t.Context(), protocol.NewSessionRequest{
		Cwd: t.TempDir(), AgentID: "stub",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.State.Capabilities.SideChat {
		t.Fatal("外部 ACP 会话当前不应声明 SideChat 能力")
	}
	if _, err := svc.SendSidePrompt(t.Context(), protocol.SendSidePromptRequest{
		SessionID: created.SessionID,
		Prompt:    []protocol.ContentBlock{protocol.Text("hi")},
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("外部会话 SendSidePrompt 应返回 ErrUnsupported，实际：%v", err)
	}
	if err := svc.CancelSideTurn(t.Context(), protocol.CancelSideTurnRequest{
		SessionID: created.SessionID,
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("外部会话 CancelSideTurn 应返回 ErrUnsupported，实际：%v", err)
	}
	if err := svc.ClearSideChat(t.Context(), protocol.ClearSideChatRequest{
		SessionID: created.SessionID,
	}); !errors.Is(err, protocol.ErrUnsupported) {
		t.Fatalf("外部会话 ClearSideChat 应返回 ErrUnsupported，实际：%v", err)
	}
}
