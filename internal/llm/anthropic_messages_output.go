package llm

import (
	"encoding/json/jsontext"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/gvenusleo/atlas/internal/agent"
)

// anthropicMessageOf 按终态块顺序构造完整助手消息，并按 Anthropic 净输入口径映射用量。
func anthropicMessageOf(m anthropic.Message, model string) agent.AssistantMessage {
	msg := agent.AssistantMessage{Model: model, Usage: anthropicUsageOf(m.Usage)}
	hasCalls := false
	for _, block := range m.Content {
		switch b := block.AsAny().(type) {
		case anthropic.ThinkingBlock:
			if b.Thinking != "" || b.RawJSON() != "" {
				msg.Content = append(msg.Content, agent.ThinkingContent{
					Thinking:  b.Thinking,
					Signature: b.RawJSON(),
				})
			}
		case anthropic.RedactedThinkingBlock:
			if b.RawJSON() != "" {
				msg.Content = append(msg.Content, agent.ThinkingContent{
					Signature: b.RawJSON(),
				})
			}
		case anthropic.TextBlock:
			if b.Text != "" {
				msg.Content = append(msg.Content, agent.TextContent{Text: b.Text})
			}
		case anthropic.ToolUseBlock:
			hasCalls = true
			args := jsontext.Value(b.Input)
			if len(args) == 0 {
				args = jsontext.Value("{}")
			}
			msg.Content = append(msg.Content, agent.ToolCall{
				ID:        b.ID,
				Name:      b.Name,
				Arguments: args,
			})
		}
	}
	msg.StopReason, msg.ErrorMessage, msg.ErrorKind = anthropicStopOf(m.StopReason, hasCalls)
	return msg
}

// anthropicStopOf 映射 Anthropic stop_reason；model_context_window_exceeded 标为上下文超限。
func anthropicStopOf(
	reason anthropic.StopReason, hasCalls bool,
) (agent.StopReason, string, agent.ErrorKind) {
	switch reason {
	case anthropic.StopReasonToolUse:
		return agent.StopReasonToolUse, "", ""
	case anthropic.StopReasonEndTurn, anthropic.StopReasonStopSequence,
		anthropic.StopReasonPauseTurn:
		if hasCalls {
			return agent.StopReasonToolUse, "", ""
		}
		return agent.StopReasonStop, "", ""
	case anthropic.StopReasonMaxTokens:
		return agent.StopReasonMaxOutputTokens, "", ""
	case anthropic.StopReasonModelContextWindowExceeded:
		return agent.StopReasonError, "请求超出模型上下文窗口", agent.ErrorKindContextOverflow
	case anthropic.StopReasonRefusal:
		return agent.StopReasonError, "响应被模型安全策略拒绝", ""
	default:
		return agent.StopReasonError, "未知的结束原因：" + string(reason), ""
	}
}

// anthropicUsageOf 归一化 token 用量：Anthropic 的 input_tokens 本身已是未命中缓存的净输入，
// 不得扣除 cache_read_input_tokens 与 cache_creation_input_tokens。
func anthropicUsageOf(u anthropic.Usage) agent.Usage {
	input := max(0, u.InputTokens)
	read := max(0, u.CacheReadInputTokens)
	write := max(0, u.CacheCreationInputTokens)
	output := max(0, u.OutputTokens)
	return agent.Usage{
		InputTokens:      input,
		CacheReadTokens:  read,
		CacheWriteTokens: write,
		OutputTokens:     output,
		TotalTokens:      input + read + write + output,
	}
}
