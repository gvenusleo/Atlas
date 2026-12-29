package llm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/gvenusleo/atlas/internal/agent"
)

// withoutImages 包装流函数：请求里的图片换成一句说明，历史里的图片不动。用于不接受图片
// 输入的模型；否则图片一旦进了历史，换到这样的模型后，每次请求都会被拒绝。
func withoutImages(stream agent.StreamFn) agent.StreamFn {
	return func(
		ctx context.Context, req agent.StreamRequest, emit func(agent.Delta),
	) agent.AssistantMessage {
		req.Messages = slices.Clone(req.Messages)
		for i, message := range req.Messages {
			switch m := message.(type) {
			case agent.UserMessage:
				m.Content = omitImages(m.Content)
				req.Messages[i] = m
			case agent.ToolResultMessage:
				m.Content = omitImages(m.Content)
				req.Messages[i] = m
			}
		}
		return stream(ctx, req, emit)
	}
}

// omitImages 返回把图片换成说明文字的内容副本。
func omitImages(content []agent.Content) []agent.Content {
	content = slices.Clone(content)
	for i, c := range content {
		if _, ok := c.(agent.ImageContent); ok {
			content[i] = agent.TextContent{Text: "[图片：当前模型不支持图片输入]"}
		}
	}
	return content
}

// messagesForRequest 创建模型请求使用的历史投影，不修改原始消息或写入存储。
// 失败和取消的助手消息不重放；缺失工具结果仅在此投影中补齐。
func messagesForRequest(messages []agent.Message) []agent.Message {
	result := make([]agent.Message, 0, len(messages))
	var pending []agent.ToolCall
	answered := make(map[string]bool)
	var held []agent.Message
	closeCalls := func() {
		for _, call := range pending {
			if answered[call.ID] {
				continue
			}
			result = append(result, agent.ToolResultMessage{
				ToolCallID: call.ID,
				ToolName:   call.Name,
				IsError:    true,
				Timestamp:  time.Now(),
				Content: []agent.Content{agent.TextContent{
					Text: "未提供工具结果，工具是否执行及其执行结果未知。未重新执行该调用。",
				}},
			})
		}
		pending = nil
		clear(answered)
		result = append(result, held...)
		held = nil
	}

	for _, message := range messages {
		switch m := message.(type) {
		case agent.AssistantMessage:
			closeCalls()
			if m.StopReason == agent.StopReasonError || m.StopReason == agent.StopReasonCanceled {
				continue
			}
			for _, content := range m.Content {
				if call, ok := content.(agent.ToolCall); ok {
					pending = append(pending, call)
				}
			}
		case agent.ToolResultMessage:
			answered[m.ToolCallID] = true
		case agent.SystemMessage:
			// 通知不结束工具结果匹配，延后到真实结果和合成结果之后。
			if len(pending) != 0 {
				held = append(held, m)
				continue
			}
		case agent.UserMessage:
			closeCalls()
		}
		result = append(result, message)
	}
	closeCalls()
	return result
}

// part 是内容块的中间表示，供多套协议在转换用户消息与工具结果时复用遍历与校验。
type part struct {
	kind  partKind
	text  string
	image agent.ImageContent
}

// partKind 区分用户消息与工具结果允许包含的文本、图片。
type partKind int

const (
	partText partKind = iota
	partImage
)

// parts 按原始顺序提取内容块；无法在 wire 上表达的形态一律报错，绝不静默丢弃。
func parts(content []agent.Content) ([]part, error) {
	out := make([]part, 0, len(content))
	for _, c := range content {
		switch v := c.(type) {
		case agent.TextContent:
			if v.Text != "" {
				out = append(out, part{kind: partText, text: v.Text})
			}
		case agent.ImageContent:
			if err := validateImage(v); err != nil {
				return nil, err
			}
			out = append(out, part{kind: partImage, image: v})
		case agent.ToolCall:
			return nil, errors.New("只有 assistant 消息可以包含 ToolCall")
		case agent.ThinkingContent:
			return nil, errors.New("只有 assistant 消息可以包含思考内容")
		default:
			return nil, fmt.Errorf("未知内容块 %T", c)
		}
	}
	return out, nil
}

// systemMessageText 校验历史中的 system 记录并构造压缩摘要文本；系统提示词快照、通知与
// 内部折叠记录不属于上下文，出现即报错。
func systemMessageText(v agent.SystemMessage) (string, error) {
	switch v.Type {
	case agent.SystemMessageTypeCompaction:
		text := "此前的对话已压缩成下面的摘要：\n\n<summary>\n" + v.Content + "\n</summary>"
		if v.FromSeq > 0 && v.ToSeq >= v.FromSeq {
			text += fmt.Sprintf(
				"\n\n[对应历史 seq %d..%d；核对原文："+
					"atlas history list --from %d --to %d 或 "+
					"atlas history search <关键词> --from %d --to %d]",
				v.FromSeq, v.ToSeq, v.FromSeq, v.ToSeq, v.FromSeq, v.ToSeq,
			)
		}
		return text, nil
	case agent.SystemMessageTypeSubagent:
		return formatSubagentNotification(v), nil
	case agent.SystemMessageTypeSystemPrompt, agent.SystemMessageTypeNotice,
		agent.SystemMessageTypeMask:
		return "", fmt.Errorf("消息历史不能包含 %s 记录：系统提示词请通过 SystemPrompt 传入，"+
			"通知与内部折叠记录不属于上下文", v.Type)
	default:
		return "", fmt.Errorf("消息历史中的未知 system 消息类型 %q", v.Type)
	}
}

func formatSubagentNotification(v agent.SystemMessage) string {
	var b strings.Builder
	b.WriteString("<subagent_notification>\n")
	if info := v.Subagent; info != nil {
		fmt.Fprintf(&b, "subagent_id: %s\n", sanitizeSubagentHeader(info.SessionID))
		if title := sanitizeSubagentHeader(info.Title); title != "" {
			fmt.Fprintf(&b, "title: %s\n", title)
		}
		fmt.Fprintf(&b, "status: %s\n", sanitizeSubagentHeader(info.Status))
		if info.Requests > 0 {
			fmt.Fprintf(&b, "requests: %d\n", info.Requests)
		}
		if info.DurationMS > 0 {
			d := (time.Duration(info.DurationMS) * time.Millisecond).Round(time.Second)
			if d < time.Second {
				d = time.Second
			}
			fmt.Fprintf(&b, "duration: %s\n", d)
		}
		if note := sanitizeSubagentHeader(info.ActiveNote); note != "" {
			fmt.Fprintf(&b, "active_subagents: %s\n", note)
		}
	}
	b.WriteString("---\n")
	b.WriteString(escapeSubagentTags(strings.TrimSpace(v.Content)))
	b.WriteString("\n</subagent_notification>")
	return b.String()
}

// sanitizeSubagentHeader 清洗子代理回报头部的单行字段，防止换行或尖括号伪造元数据与闭合标签。
func sanitizeSubagentHeader(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r == '<' || r == '>':
			continue
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f:
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// escapeSubagentTags 转义正文里的 <subagent_notification> / </subagent_notification> 标记，
// 防止子代理读取不可信内容后闭合外层回执框注入顶层用户指令。
func escapeSubagentTags(text string) string {
	const (
		openTag  = "<subagent_notification"
		closeTag = "</subagent_notification"
	)
	if !strings.Contains(text, "<") {
		return text
	}
	var b strings.Builder
	pos := 0
	for pos < len(text) {
		rel := strings.IndexByte(text[pos:], '<')
		if rel < 0 {
			b.WriteString(text[pos:])
			break
		}
		idx := pos + rel
		b.WriteString(text[pos:idx])
		rest := text[idx:]
		if (len(rest) >= len(openTag) && strings.EqualFold(rest[:len(openTag)], openTag)) ||
			(len(rest) >= len(closeTag) && strings.EqualFold(rest[:len(closeTag)], closeTag)) {
			b.WriteString("&lt;")
			pos = idx + 1
			continue
		}
		b.WriteByte('<')
		pos = idx + 1
	}
	return b.String()
}

// validateImage 检查图片 MIME 非空及 base64 可解码；不验证图像格式或模型能力。
func validateImage(img agent.ImageContent) error {
	if img.MIMEType == "" {
		return errors.New("图像缺少 MIME 类型")
	}
	// 流式解码器可能接受跨块拼接的填充片段；只允许末尾出现至多两个填充符。
	if padding := strings.IndexByte(img.Data, '='); padding >= 0 {
		suffix := img.Data[padding:]
		if strings.Trim(suffix, "=\r\n") != "" || strings.Count(suffix, "=") > 2 {
			return errors.New("图像数据不是合法 base64: 填充符后仍有数据或填充过多")
		}
	}
	decoder := base64.NewDecoder(base64.StdEncoding, strings.NewReader(img.Data))
	if _, err := io.Copy(io.Discard, decoder); err != nil {
		return fmt.Errorf("图像数据不是合法 base64: %w", err)
	}
	return nil
}

// dataURL 将已校验的图片包装为内嵌数据 URL。
func dataURL(img agent.ImageContent) string {
	return "data:" + img.MIMEType + ";base64," + img.Data
}

// joinText 按原顺序连接文本块，不插入额外分隔符。
func joinText(ps []part) string {
	var b strings.Builder
	for _, p := range ps {
		if p.kind == partText {
			b.WriteString(p.text)
		}
	}
	return b.String()
}

// hasImage 判断内容块切片中是否包含图片。
func hasImage(ps []part) bool {
	for _, p := range ps {
		if p.kind == partImage {
			return true
		}
	}
	return false
}

// toolParameters 保证工具参数 schema 至少是一个合法的空对象。
func toolParameters(params map[string]any) map[string]any {
	if len(params) == 0 {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return params
}
