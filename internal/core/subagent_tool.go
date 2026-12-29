package core

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/protocol"
)

type subagentArgs struct {
	Action      string `json:"action"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	SubagentID  string `json:"subagent_id"`
}

// subagentTool 构造归属于父会话 s 的单一异步子代理工具；子会话本身不装配此工具以禁止递归。
func (s *session) subagentTool() agent.Tool {
	return agent.Tool{
		Name: "subagent",
		Description: "在独立上下文的异步后台子会话中执行子任务。" +
			"start 启动新子代理并立即返回 subagent_id（不要轮询等待，可继续其他互不依赖的工作或直接结束本轮，" +
			"子代理完成后系统会自动通知并唤醒主会话）；send 用于纠正运行中子代理的明显偏差，" +
			"或在子代理结束后保留历史追问续做；stop 停止指定运行中子代理；list 查看当前会话名下全部子代理状态。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"start", "send", "stop", "list"},
					"description": "操作类型：start 启动新子代理，send 纠偏或结束后追问，stop 停止，list 查看列表",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "action=start 必填：简短任务标题（30 字内），用于界面展示",
				},
				"prompt": map[string]any{
					"type":        "string",
					"description": "action=start 或 send 必填：交给子代理的自包含任务说明、纠偏或追问指令",
				},
				"subagent_id": map[string]any{
					"type":        "string",
					"description": "action=send 或 stop 必填：目标子代理的会话 ID",
				},
			},
			"required": []string{"action"},
		},
		Execute: s.executeSubagentTool,
	}
}

func (s *session) executeSubagentTool(
	ctx context.Context, _ string, raw jsontext.Value,
) (agent.ToolResult, error) {
	var args subagentArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return agent.ToolResult{}, fmt.Errorf("解析 subagent 参数失败: %w", err)
	}
	switch args.Action {
	case "start":
		return s.toolStartSubagent(ctx, args)
	case "send":
		return s.toolSendSubagent(ctx, args)
	case "stop":
		return s.toolStopSubagent(args)
	case "list":
		return s.toolListSubagents()
	default:
		return agent.ToolResult{}, fmt.Errorf("不支持的 subagent action %q", args.Action)
	}
}

func (s *session) toolStartSubagent(
	ctx context.Context, args subagentArgs,
) (agent.ToolResult, error) {
	title := compactTitle(args.Description, subagentTitleRunes)
	prompt := strings.TrimSpace(args.Prompt)
	if title == "" {
		return agent.ToolResult{}, errors.New("start 需要非空的 description")
	}
	if prompt == "" {
		return agent.ToolResult{}, errors.New("start 需要非空的 prompt")
	}
	child, rec, t, err := s.spawnSubagent(ctx, title)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if err := s.launchSubagentTurn(child, rec, t, prompt); err != nil {
		s.abortSubagentLaunch(rec, err)
		return agent.ToolResult{}, err
	}
	text := fmt.Sprintf(
		"已异步启动子代理。\nsubagent_id: %s\ntitle: %s\nstatus: running\n"+
			"无需轮询等待：你可以继续当前工作，或直接结束本轮，子代理完成后系统会自动投递结果并唤醒你。",
		child.id, title,
	)
	return subagentToolResult(text, protocol.SubagentDetails{
		Action: "start", SessionID: child.id, Title: title,
	}), nil
}

func (s *session) toolSendSubagent(
	ctx context.Context, args subagentArgs,
) (agent.ToolResult, error) {
	id := strings.TrimSpace(args.SubagentID)
	prompt := strings.TrimSpace(args.Prompt)
	if id == "" || prompt == "" {
		return agent.ToolResult{}, errors.New("send 需要非空的 subagent_id 与 prompt")
	}
	rec, err := s.lookupOwnedSubagent(ctx, id)
	if err != nil {
		return agent.ToolResult{}, err
	}
	s.mu.Lock()
	runningChild, runningTurn := rec.child, rec.turnID
	doneCh, title, stopGen, stopped := rec.done, rec.summary.Title, rec.stopGen, rec.stopped
	s.mu.Unlock()

	if runningChild != nil && stopped {
		return agent.ToolResult{}, errors.New("子代理已被手动停止，未自动恢复")
	}
	if runningChild != nil && runningTurn != 0 {
		err := runningChild.enqueueSubagentInTurn(runningTurn, prompt)
		if err == nil {
			text := fmt.Sprintf(
				"已将补充消息排入运行中子代理的下一次模型请求前。\nsubagent_id: %s\ntitle: %s\nstatus: running",
				id, title,
			)
			return subagentToolResult(text, protocol.SubagentDetails{
				Action: "send", SessionID: id, Title: title,
			}), nil
		}
		if !errors.Is(err, protocol.ErrTurnChanged) {
			return agent.ToolResult{}, err
		}
		// 子代理正在收尾，等待 onSubagentFinish 释放后再恢复，避免误报 ErrBusy。
		if doneCh != nil {
			select {
			case <-doneCh:
			case <-ctx.Done():
				return agent.ToolResult{}, ctx.Err()
			}
		}
	}

	child, t, err := s.prepareSubagentResume(ctx, id, rec, stopGen)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if err := s.launchSubagentTurn(child, rec, t, prompt); err != nil {
		s.abortSubagentLaunch(rec, err)
		return agent.ToolResult{}, err
	}
	text := fmt.Sprintf(
		"已基于原有上下文异步恢复子代理运行。\nsubagent_id: %s\ntitle: %s\nstatus: running\n"+
			"无需轮询等待：完成后系统会自动投递结果。",
		id, title,
	)
	return subagentToolResult(text, protocol.SubagentDetails{
		Action: "send", SessionID: id, Title: title,
	}), nil
}

func (s *session) toolStopSubagent(args subagentArgs) (agent.ToolResult, error) {
	id := strings.TrimSpace(args.SubagentID)
	if id == "" {
		return agent.ToolResult{}, errors.New("stop 需要非空的 subagent_id")
	}
	title, status, err := s.stopSubagent(id)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if status != protocol.SubagentRunning {
		text := fmt.Sprintf(
			"子代理当前未在运行，无需停止。\nsubagent_id: %s\ntitle: %s\nstatus: %s",
			id, title, status,
		)
		return subagentToolResult(text, protocol.SubagentDetails{
			Action: "stop", SessionID: id, Title: title,
		}), nil
	}
	text := fmt.Sprintf("已请求停止子代理。\nsubagent_id: %s\ntitle: %s\nstatus: stopped", id, title)
	return subagentToolResult(text, protocol.SubagentDetails{
		Action: "stop", SessionID: id, Title: title,
	}), nil
}

func (s *session) toolListSubagents() (agent.ToolResult, error) {
	state := s.subagentStateSnapshot()
	if len(state.Items) == 0 {
		return subagentToolResult("当前会话还没有子代理。", protocol.SubagentDetails{Action: "list"}), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "当前会话共有 %d 个子代理：\n", len(state.Items))
	for _, item := range state.Items {
		fmt.Fprintf(&b, "- %s | %s | status=%s | requests=%d",
			item.SessionID, item.Title, item.Status, item.Requests)
		if item.CurrentAction != "" {
			fmt.Fprintf(&b, " | %s", item.CurrentAction)
		}
		durMS := item.DurationMS
		if item.Status == protocol.SubagentRunning && !item.StartedAt.IsZero() {
			durMS = max(time.Since(item.StartedAt).Milliseconds(), 0)
		}
		if durMS > 0 {
			fmt.Fprintf(&b, " | %s", formatSubagentDuration(durMS))
		}
		b.WriteByte('\n')
	}
	return subagentToolResult(strings.TrimSpace(b.String()),
		protocol.SubagentDetails{Action: "list"}), nil
}

func subagentToolResult(text string, details protocol.SubagentDetails) agent.ToolResult {
	raw, _ := json.Marshal(details)
	return agent.ToolResult{
		Content: []agent.Content{agent.TextContent{Text: text}},
		Details: raw,
	}
}

func extractSubagentReply(
	msgs []agent.Message, state protocol.RunStateUpdate, dropped []string,
) string {
	var lastText string
	for i := len(msgs) - 1; i >= 0; i-- {
		am, ok := msgs[i].(agent.AssistantMessage)
		if !ok || am.StopReason == agent.StopReasonError ||
			am.StopReason == agent.StopReasonCanceled {
			continue
		}
		if text := strings.TrimSpace(agent.TextOf(am.Content)); text != "" {
			if cut, truncated := truncateUTF8Lines(text, maxSubagentReplyBytes); truncated {
				kib := max((len(text)+1023)/1024, 1)
				lastText = fmt.Sprintf(
					"%s\n\n（输出过长，原长约 %d KiB，已按 %d KiB 截断；"+
						"如需补充遗漏部分可用 send 追问该子代理。）",
					cut, kib, maxSubagentReplyBytes>>10,
				)
			} else {
				lastText = cut
			}
			break
		}
	}
	var out string
	switch {
	case state.Error != "":
		errMsg := truncateRunes(strings.TrimSpace(state.Error), maxSubagentErrorRunes, "…")
		if lastText != "" {
			out = "子代理运行失败：" + errMsg + "\n\n失败前最后输出：\n" + lastText
		} else {
			out = "子代理运行失败：" + errMsg
		}
	case state.StopReason == protocol.StopMaxTurnRequests:
		const notice = "子代理已达到单轮请求上限并停止；如需继续，可用 send 恢复该子代理。"
		if lastText != "" {
			out = notice + "\n\n停止前最后输出：\n" + lastText
		} else {
			out = notice
		}
	case state.StopReason == protocol.StopMaxTokens:
		const notice = "（注意：子代理单次输出已达上限被截断，如需补充可用 send 继续。）"
		if lastText != "" {
			out = lastText + "\n\n" + notice
		} else {
			out = notice
		}
	case lastText != "":
		out = lastText
	default:
		out = "子代理已完成，未输出文本回复。"
	}
	if len(dropped) > 0 {
		var b strings.Builder
		b.WriteString(out)
		b.WriteString("\n\n注意：以下运行中追加的 send 指令尚未被子代理处理，已随本轮结束作废：")
		for _, item := range dropped {
			b.WriteString("\n- ")
			b.WriteString(truncateRunes(item, 200, "…"))
		}
		return b.String()
	}
	return out
}

// truncateUTF8Lines 在 maxBytes 内按有效 UTF-8 字符边界截断，并尽量对齐到完整行尾。
func truncateUTF8Lines(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if nl := strings.LastIndexByte(s[:cut], '\n'); nl >= cut/2 {
		cut = nl
	}
	return strings.TrimRight(s[:cut], "\r\n"), true
}

func truncateRunes(s string, maxRunes int, suffix string) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + suffix
}

func formatSubagentAction(call agent.ToolCall) string {
	var args struct {
		Path    string `json:"path"`
		Command string `json:"command"`
	}
	_ = json.Unmarshal(call.Arguments, &args)
	switch call.Name {
	case "read":
		if args.Path != "" {
			return "正在读取 " + filepath.Base(args.Path)
		}
		return "正在读取文件"
	case "write":
		if args.Path != "" {
			return "正在写入 " + filepath.Base(args.Path)
		}
		return "正在写入文件"
	case "edit":
		if args.Path != "" {
			return "正在编辑 " + filepath.Base(args.Path)
		}
		return "正在编辑文件"
	case "shell":
		if cmd := strings.TrimSpace(args.Command); cmd != "" {
			return "正在执行 " + compactTitle(cmd, 24)
		}
		return "正在执行命令"
	default:
		return "正在运行 " + call.Name
	}
}

func formatSubagentDuration(ms int64) string {
	d := (time.Duration(ms) * time.Millisecond).Round(time.Second)
	if d < time.Second {
		d = time.Second
	}
	return d.String()
}

func compactTitle(s string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(s), " ")
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return string(runes[:maxRunes])
}
