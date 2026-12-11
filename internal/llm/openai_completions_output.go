package llm

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/openai/openai-go/v3"

	"github.com/gvenusleo/atlas/internal/agent"
)

// completionsCall 累积单个流式工具调用的参数片段。
type completionsCall struct {
	id, name string
	args     strings.Builder
}

// completionsAcc 在流式读取过程中累积完整的助手响应。
type completionsAcc struct {
	text           strings.Builder
	thinking       strings.Builder
	reasoningField string
	calls          map[int64]*completionsCall
	finishReason   string
	usage          *openai.CompletionUsage
}

// message 将累积结果定稿为不可变的 agent.AssistantMessage。
func (a *completionsAcc) message(model string) agent.AssistantMessage {
	msg := agent.AssistantMessage{Model: model}
	if a.usage != nil {
		msg.Usage = completionsUsageOf(*a.usage)
	}
	if thinking := a.thinking.String(); thinking != "" {
		sig := ""
		if a.reasoningField != "" {
			if raw, err := json.Marshal(chatReasoningMeta{Field: a.reasoningField}); err == nil {
				sig = string(raw)
			}
		}
		msg.Content = append(msg.Content, agent.ThinkingContent{
			Thinking:  thinking,
			Signature: sig,
		})
	}
	if text := a.text.String(); text != "" {
		msg.Content = append(msg.Content, agent.TextContent{Text: text})
	}
	hasCalls := false
	for _, idx := range slices.Sorted(maps.Keys(a.calls)) {
		c := a.calls[idx]
		if c == nil || (c.id == "" && c.name == "") {
			continue
		}
		hasCalls = true
		args := c.args.String()
		if args == "" {
			args = "{}"
		}
		msg.Content = append(msg.Content, agent.ToolCall{
			ID:        c.id,
			Name:      c.name,
			Arguments: jsontext.Value(args),
		})
	}
	msg.StopReason, msg.ErrorMessage = completionsStopOf(a.finishReason, hasCalls)
	return msg
}

// completionsStopOf 映射 Chat Completions 的 finish_reason；部分兼容代理在含工具调用时仍返回 stop。
func completionsStopOf(reason string, hasCalls bool) (agent.StopReason, string) {
	switch reason {
	case "tool_calls", "function_call":
		return agent.StopReasonToolUse, ""
	case "stop":
		if hasCalls {
			return agent.StopReasonToolUse, ""
		}
		return agent.StopReasonStop, ""
	case "length":
		return agent.StopReasonMaxOutputTokens, ""
	case "content_filter":
		return agent.StopReasonError, "响应被内容安全策略拦截"
	default:
		return agent.StopReasonError, "未知的结束原因：" + reason
	}
}

// extractReasoningDelta 从兼容厂商的 delta 扩展字段中读取思考增量。
// SDK 对未声明的扩展字段仅保留 Raw JSON 而将 Valid 置为假，因此直接解析 Raw。
func extractReasoningDelta(delta openai.ChatCompletionChunkChoiceDelta) (string, string) {
	for _, field := range [...]string{"reasoning_content", "reasoning"} {
		f, ok := delta.JSON.ExtraFields[field]
		if !ok {
			continue
		}
		raw := f.Raw()
		if raw == "" || raw == "null" {
			continue
		}
		var text string
		if err := json.Unmarshal([]byte(raw), &text); err == nil && text != "" {
			return field, text
		}
	}
	return "", ""
}

// completionsUsageOf 归一化 Chat Completions token 用量；PromptTokens 含缓存读写项，需扣减。
func completionsUsageOf(u openai.CompletionUsage) agent.Usage {
	read := u.PromptTokensDetails.CachedTokens
	if read == 0 {
		read = extraInt64(u.JSON.ExtraFields, "prompt_cache_hit_tokens")
	}
	write := u.PromptTokensDetails.CacheWriteTokens
	if write == 0 {
		write = extraInt64(u.JSON.ExtraFields, "cache_creation_input_tokens")
	}
	input := max(0, u.PromptTokens-read-write)
	total := input + read + write + u.CompletionTokens
	return agent.Usage{
		InputTokens:      input,
		CacheReadTokens:  read,
		CacheWriteTokens: write,
		OutputTokens:     u.CompletionTokens,
		TotalTokens:      total,
	}
}

// extraInt64 读取 JSON 扩展字段中的非负整数，兼容各家缓存统计别名。
func extraInt64[F interface{ Raw() string }](fields map[string]F, key string) int64 {
	f, ok := fields[key]
	if !ok {
		return 0
	}
	raw := f.Raw()
	if raw == "" || raw == "null" {
		return 0
	}
	var n int64
	if err := json.Unmarshal([]byte(raw), &n); err != nil || n < 0 {
		return 0
	}
	return n
}
