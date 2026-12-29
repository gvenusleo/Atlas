package main_test

import (
	"bytes"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	_ "modernc.org/sqlite"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/store"
)

var cliBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "atlas-cli-e2e-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "创建临时目录失败：%v\n", err)
		os.Exit(1)
	}
	bin := filepath.Join(dir, "atlas")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "编译 atlas-cli 失败：%v\n%s\n", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	cliBinary = bin
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func seedCLIHistoryDB(t *testing.T) (dbPath, sessionID string) {
	t.Helper()
	ctx := t.Context()
	dbPath = filepath.Join(t.TempDir(), "atlas.db")
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	sessionID = uuid.NewV7().String()
	ts := time.Date(2026, 12, 8, 14, 1, 5, 0, time.UTC)
	marshal := func(m agent.Message) string {
		b, err := agent.MarshalMessage(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	entries := []store.Entry{
		{Kind: "system_prompt", Body: marshal(agent.SystemMessage{
			Type: agent.SystemMessageTypeSystemPrompt, Content: "系统指令", Timestamp: ts,
		})},
		{Kind: "user", Body: marshal(agent.UserMessage{
			Content: []agent.Content{
				agent.TextContent{Text: "请帮我排查 -race 与 --json 问题"},
				agent.ImageContent{Blob: "h1", MIMEType: "image/png"},
			},
			Timestamp: ts,
		})},
		{Kind: "assistant", Body: marshal(agent.AssistantMessage{
			Model: "p/m", StopReason: agent.StopReasonToolUse,
			Content: []agent.Content{
				agent.ThinkingContent{Thinking: "秘密推理", Signature: "{}"},
				agent.TextContent{Text: "查看日志"},
				agent.ToolCall{
					ID: "call-big", Name: "shell", Arguments: []byte(`{"command":"cat log"}`),
				},
			},
			Timestamp: ts.Add(time.Second),
		})},
		{Kind: "tool_result", Body: marshal(agent.ToolResultMessage{
			ToolCallID: "call-big",
			ToolName:   "shell",
			Content: []agent.Content{
				agent.TextContent{Text: strings.Repeat("日志行包含关键字 FIND_ME\n", 600)},
			},
			Timestamp: ts.Add(2 * time.Second),
		})},
		{Kind: "tool_result", Body: marshal(agent.ToolResultMessage{
			ToolCallID: "call-blank",
			ToolName:   "shell",
			Content:    []agent.Content{agent.TextContent{Text: "\n\n第三行"}},
			Timestamp:  ts.Add(3 * time.Second),
		})},
		{Kind: "tool_result", Body: marshal(agent.ToolResultMessage{
			ToolCallID: "call-longline",
			ToolName:   "shell",
			Content: []agent.Content{
				agent.TextContent{Text: strings.Repeat("Z", 11000) + "TAIL_MARK"},
			},
			Timestamp: ts.Add(4 * time.Second),
		})},
		{Kind: "tool_result", Body: marshal(agent.ToolResultMessage{
			ToolCallID: "call-dup",
			ToolName:   "shell",
			Content: []agent.Content{
				agent.TextContent{
					Text: strings.Repeat("p", 400) + "NEEDLE_LATE" + strings.Repeat("q", 200),
				},
			},
			Timestamp: ts.Add(5 * time.Second),
		})},
		{Kind: "tool_result", Body: marshal(agent.ToolResultMessage{
			ToolCallID: "call-dup",
			ToolName:   "shell",
			Content:    []agent.Content{agent.TextContent{Text: "第二条同名 call_id"}},
			Timestamp:  ts.Add(6 * time.Second),
		})},
		{Kind: "subagent_notification", Body: marshal(agent.SystemMessage{
			Type:    agent.SystemMessageTypeSubagent,
			Content: "子代理已完成根因定位",
			Subagent: &agent.SubagentResult{
				SessionID:  "sub-trace-01",
				Title:      "根因排查子任务",
				Status:     "completed",
				Requests:   4,
				DurationMS: 3200,
			},
			Timestamp: ts.Add(7 * time.Second),
		})},
	}
	info := store.Info{ID: sessionID, Cwd: "/", Model: "p/m"}
	if _, err := db.Create(ctx, info, entries...); err != nil {
		t.Fatal(err)
	}
	return dbPath, sessionID
}

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), cliBinary, args...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err == nil {
		return 0, out.String(), errBuf.String()
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode(), out.String(), errBuf.String()
	}
	t.Fatalf("执行 atlas %v 失败：%v", args, err)
	return -1, "", ""
}

func TestHistorySubcommandsE2E(t *testing.T) {
	dbPath, sessionID := seedCLIHistoryDB(t)

	// 1. list 默认跳过 system_prompt，输出紧凑目录与 JSON。
	code, out, errOut := runCLI(t, "history", "list", "--db", dbPath, "--session", sessionID)
	if code != 0 || errOut != "" || strings.Contains(out, "system_prompt") ||
		!strings.Contains(out, "call_id=call-big") || !strings.Contains(out, "图片×1") {
		t.Fatalf("list 失败 code=%d err=%q out=%s", code, errOut, out)
	}

	code, out, errOut = runCLI(t,
		"history", "list", "--db", dbPath, "--session", sessionID, "--json",
	)
	if code != 0 || errOut != "" {
		t.Fatalf("list --json 失败：%s", errOut)
	}
	var listRes struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(out), &listRes); err != nil || listRes.Total != 8 {
		t.Fatalf("list --json 解析异常：%v out=%s", err, out)
	}
	// list 续页提示必须保留 --from/--to/--all/--db/--session 参数。
	code, out, errOut = runCLI(t,
		"history", "list", "--db", dbPath, "--session", sessionID,
		"--from", "2", "--to", "5", "--limit", "1",
	)
	if code != 0 || errOut != "" ||
		!strings.Contains(out, "--from 2 --to 5") ||
		!strings.Contains(out, "--session "+sessionID) {
		t.Fatalf("list 续页提示丢失查询条件：code=%d err=%q out=%s", code, errOut, out)
	}

	// 2. search 跳过思考内容，命中工具输出，且支持 "-- -race" 与 "-- --json" 检索。
	code, out, errOut = runCLI(t,
		"history", "search", "FIND_ME", "--db", dbPath, "--session", sessionID,
	)
	if code != 0 || !strings.Contains(out, "#4 tool_result") || !strings.Contains(out, "FIND_ME") {
		t.Fatalf("search 失败 code=%d err=%q out=%s", code, errOut, out)
	}
	code, out, _ = runCLI(t,
		"history", "search", "秘密推理", "--db", dbPath, "--session", sessionID,
	)
	if code != 0 || !strings.Contains(out, "未找到") {
		t.Fatalf("search 不应命中思考文本：%s", out)
	}
	for _, kw := range []string{"-race", "--json"} {
		code, out, errOut = runCLI(t,
			"history", "search", "--db", dbPath, "--session", sessionID, "--", kw,
		)
		if code != 0 || errOut != "" || !strings.Contains(out, kw) {
			t.Fatalf("search -- %q 失败 code=%d err=%q out=%s", kw, code, errOut, out)
		}
	}

	// 3. show 跳过图片 base64，按区间输出。
	code, out, errOut = runCLI(t, "history", "show", "2..3", "--db", dbPath, "--session", sessionID)
	if code != 0 || !strings.Contains(out, "[图片 image/png]") || strings.Contains(out, "秘密推理") {
		t.Fatalf("show 失败 code=%d err=%q out=%s", code, errOut, out)
	}

	// 4. tool 按 call_id 返回切片并在超限时给出续读提示。
	code, out, errOut = runCLI(t,
		"history", "tool", "call-big", "--db", dbPath, "--session", sessionID, "--limit", "50",
	)
	if code != 0 || errOut != "" || !strings.Contains(out, "--offset 51") {
		t.Fatalf("tool 失败 code=%d err=%q out=%s", code, errOut, out)
	}
	// 大于 10 KiB 时即使 --limit 很大（含 math.MaxInt）也会受字节上限保护且不溢出。
	maxLimit := strconv.Itoa(math.MaxInt)
	code, out, _ = runCLI(t,
		"history", "tool", "call-big", "--db", dbPath, "--session", sessionID, "--limit", maxLimit,
	)
	if code != 0 || len(out) > 12<<10 || !strings.Contains(out, "输出已截断") {
		t.Fatalf("tool 字节上限保护失效：len=%d out=%s", len(out), out)
	}

	// 5. 保留前导空行、单行超 10 KiB --byte-offset 完整续读、长行搜索开窗与重复 call_id 提示。
	code, out, errOut = runCLI(t,
		"history", "tool", "call-blank", "--db", dbPath, "--session", sessionID, "--json",
	)
	var paged struct {
		Content        string `json:"content"`
		TotalLines     int    `json:"total_lines"`
		NextByteOffset int    `json:"next_byte_offset"`
	}
	if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &paged) != nil ||
		paged.Content != "\n\n第三行" || paged.TotalLines != 3 {
		t.Fatalf("前导空行未保留：code=%d err=%q out=%s", code, errOut, out)
	}
	code, out, _ = runCLI(t,
		"history", "tool", "call-longline", "--db", dbPath, "--session", sessionID,
	)
	if code != 0 || !strings.Contains(out, "--byte-offset 10240") {
		t.Fatalf("超长单行缺少 --byte-offset 续读提示：%s", out)
	}
	code, out1, _ := runCLI(t,
		"history", "tool", "call-longline", "--db", dbPath, "--session", sessionID, "--json",
	)
	var p1, p2 struct {
		Content        string `json:"content"`
		NextByteOffset int    `json:"next_byte_offset"`
	}
	if code != 0 || json.Unmarshal([]byte(out1), &p1) != nil || p1.NextByteOffset == 0 {
		t.Fatalf("超长单行首页 JSON 异常：%s", out1)
	}
	code, out2, _ := runCLI(t,
		"history", "tool", "call-longline", "--db", dbPath, "--session", sessionID,
		"--offset", "1", "--byte-offset", strconv.Itoa(p1.NextByteOffset), "--json",
	)
	if code != 0 || json.Unmarshal([]byte(out2), &p2) != nil || p2.NextByteOffset != 0 {
		t.Fatalf("超长单行续页 JSON 异常：%s", out2)
	}
	wantFull := strings.Repeat("Z", 11000) + "TAIL_MARK"
	if p1.Content+p2.Content != wantFull {
		t.Fatalf("超长单行拼接后不一致：got len=%d want len=%d",
			len(p1.Content+p2.Content), len(wantFull))
	}
	code, out, _ = runCLI(t,
		"history", "search", "NEEDLE_LATE", "--db", dbPath, "--session", sessionID,
	)
	if code != 0 || !strings.Contains(out, "NEEDLE_LATE") {
		t.Fatalf("长行靠后关键词未在搜索摘要中显示：%s", out)
	}
	code, out, _ = runCLI(t,
		"history", "tool", "call-dup", "--db", dbPath, "--session", sessionID,
	)
	if code != 0 || !strings.Contains(out, "另有同 call_id 记录") {
		t.Fatalf("重复 call_id 未提示其他序号：%s", out)
	}
	code, out, _ = runCLI(t,
		"history", "list", "--db", dbPath, "--session", sessionID,
		"--offset", "99", "--limit", maxLimit,
	)
	if code != 0 || !strings.Contains(out, "超出范围") {
		t.Fatalf("越界 offset 提示异常：%s", out)
	}
	code, _, errOut = runCLI(
		t, "history", "tool", "call-big", "--db", dbPath, "--session", "missing",
	)
	if code == 0 || !strings.Contains(errOut, "会话不存在") {
		t.Fatalf("不存在的会话应返回会话不存在：code=%d err=%q", code, errOut)
	}
	code, out, errOut = runCLI(t, "history", "list", "--help")
	if code != 0 || errOut != "" || !strings.Contains(out, "用法：") {
		t.Fatalf("list --help 应返回 0 并打印用法：code=%d err=%q out=%s", code, errOut, out)
	}

	// 6. v1 旧表结构库上 history tool 同样可用。
	v1DB := filepath.Join(t.TempDir(), "v1.db")
	raw, err := sql.Open("sqlite", v1DB)
	if err != nil {
		t.Fatal(err)
	}
	body, err := agent.MarshalMessage(agent.ToolResultMessage{
		ToolCallID: "v1-call", ToolName: "shell",
		Content: []agent.Content{agent.TextContent{Text: "v1-ok"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.ExecContext(t.Context(), `
		CREATE TABLE sessions (
			id TEXT PRIMARY KEY, title TEXT NOT NULL, cwd TEXT NOT NULL,
			model TEXT NOT NULL, thinking TEXT NOT NULL,
			last_seq INTEGER NOT NULL, context_from INTEGER NOT NULL,
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
		);
		CREATE TABLE messages (
			session_id TEXT NOT NULL, seq INTEGER NOT NULL,
			kind TEXT NOT NULL, body TEXT NOT NULL,
			PRIMARY KEY (session_id, seq)
		);
		PRAGMA user_version = 1;
		INSERT INTO sessions VALUES ('s-v1', 't', '/', 'p/m', '', 1, 1, 1, 1);
		INSERT INTO messages VALUES ('s-v1', 1, 'tool_result', ?);
	`, string(body))
	_ = raw.Close()
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "history", "tool", "v1-call", "--db", v1DB, "--session", "s-v1")
	if code != 0 || errOut != "" || !strings.Contains(out, "v1-ok") {
		t.Fatalf("v1 数据库 history tool 失败：code=%d err=%q out=%s", code, errOut, out)
	}

	// 7. 缺失数据库时报错且不建空库。
	missing := filepath.Join(t.TempDir(), "missing.db")
	code, _, errOut = runCLI(t, "history", "list", "--db", missing, "--session", sessionID)
	if code == 0 || errOut == "" {
		t.Fatalf("缺失数据库应当失败：code=%d err=%q", code, errOut)
	}
	// 8. subagent_notification 在 list/search/show 中完整保留子代理元信息且支持按标题或 ID 检索。
	code, out, errOut = runCLI(t, "history", "list", "--db", dbPath, "--session", sessionID)
	if code != 0 || errOut != "" || !strings.Contains(out, "sub-trace-01") ||
		!strings.Contains(out, "根因排查子任务") {
		t.Fatalf("history list 未保留子代理元信息：code=%d err=%q out=%s", code, errOut, out)
	}
	code, out, errOut = runCLI(
		t, "history", "search", "sub-trace-01", "--db", dbPath, "--session", sessionID,
	)
	if code != 0 || errOut != "" || !strings.Contains(out, "根因排查子任务") {
		t.Fatalf("history search 按子代理 ID 检索失败：code=%d err=%q out=%s", code, errOut, out)
	}
	code, out, errOut = runCLI(
		t, "history", "show", "9", "--db", dbPath, "--session", sessionID,
	)
	if code != 0 || errOut != "" ||
		!strings.Contains(out, "id=sub-trace-01") ||
		!strings.Contains(out, "title=根因排查子任务") ||
		!strings.Contains(out, "status=completed") ||
		!strings.Contains(out, "requests=4") ||
		!strings.Contains(out, "子代理已完成根因定位") {
		t.Fatalf("history show 未完整展示子代理回报头信息与正文：code=%d err=%q out=%s",
			code, errOut, out)
	}
}
