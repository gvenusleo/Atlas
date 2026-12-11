package llm

import (
	"context"
	"errors"
	"fmt"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/ssestream"

	"github.com/gvenusleo/atlas/internal/agent"
)

// OpenAICompletions 返回基于 OpenAI Chat Completions API 的模型 StreamFn。
// images 为假时将请求中的图片替换为说明文字；maxOutput 大于 0 时写入 max_completion_tokens。
func OpenAICompletions(
	baseURL, apiKey, modelID string, images bool, maxOutput int64, opts Options,
) agent.StreamFn {
	client := openAIClient(baseURL, apiKey, opts)
	return wrapStream(completionsStream(client, modelID), images, maxOutput)
}

// completionsStream 按 StreamFn 契约执行 Chat Completions 流式请求。
func completionsStream(client openai.Client, modelID string) agent.StreamFn {
	return func(
		ctx context.Context, req agent.StreamRequest, emit func(agent.Delta),
	) agent.AssistantMessage {
		params, err := completionsRequestOf(req, modelID)
		if err != nil {
			return failure(modelID, agent.StopReasonError, err.Error(), "")
		}

		stream := client.Chat.Completions.NewStreaming(ctx, params)
		defer func() { _ = stream.Close() }()

		acc, aborted, reason := consumeCompletions(stream, emit)
		if aborted {
			return failure(modelID, agent.StopReasonError, reason, "")
		}
		if err := stream.Err(); err != nil {
			if errors.Is(err, context.Canceled) {
				return failure(modelID, agent.StopReasonCanceled, err.Error(), "")
			}
			return failure(modelID, agent.StopReasonError, err.Error(), errorKind(err))
		}
		if acc.finishReason == "" {
			return failure(modelID, agent.StopReasonError,
				"流结束但未收到终态事件", agent.ErrorKindRetryable)
		}
		return acc.message(modelID)
	}
}

// consumeCompletions 读取 Chat Completions 块流，边发出增量边累积终态消息。
func consumeCompletions(
	stream *ssestream.Stream[openai.ChatCompletionChunk], emit func(agent.Delta),
) (completionsAcc, bool, string) {
	var acc completionsAcc
	for stream.Next() {
		chunk := stream.Current()
		if chunk.JSON.Usage.Valid() {
			u := chunk.Usage
			acc.usage = &u
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if err := acc.applyDelta(choice.Delta, emit); err != nil {
			return acc, true, err.Error()
		}
		if choice.FinishReason != "" {
			acc.finishReason = choice.FinishReason
		}
	}
	return acc, false, ""
}

// applyDelta 处理单个 chunk 的思考、正文、拒答与工具调用增量。
func (a *completionsAcc) applyDelta(
	delta openai.ChatCompletionChunkChoiceDelta, emit func(agent.Delta),
) error {
	if field, reasoning := extractReasoningDelta(delta); reasoning != "" {
		if a.reasoningField == "" {
			a.reasoningField = field
		}
		a.thinking.WriteString(reasoning)
		emit(agent.Delta{Type: agent.DeltaTypeThinking, Text: reasoning})
	}
	if delta.Content != "" {
		a.text.WriteString(delta.Content)
		emit(agent.Delta{Type: agent.DeltaTypeText, Text: delta.Content})
	}
	if delta.Refusal != "" {
		a.text.WriteString(delta.Refusal)
		emit(agent.Delta{Type: agent.DeltaTypeText, Text: delta.Refusal})
	}
	for _, tc := range delta.ToolCalls {
		if err := a.applyToolDelta(tc, emit); err != nil {
			return err
		}
	}
	return nil
}

// applyToolDelta 按 tool_call.index 拼装工具调用元信息与参数片段；使用 map 避免异常大下标导致 OOM。
func (a *completionsAcc) applyToolDelta(
	tc openai.ChatCompletionChunkChoiceDeltaToolCall, emit func(agent.Delta),
) error {
	if tc.Index < 0 {
		return fmt.Errorf("工具调用下标 %d 无效", tc.Index)
	}
	if a.calls == nil {
		a.calls = map[int64]*completionsCall{}
	}
	call := a.calls[tc.Index]
	if call == nil {
		call = &completionsCall{}
		a.calls[tc.Index] = call
	}
	if tc.ID != "" {
		call.id = tc.ID
	}
	if tc.Function.Name != "" {
		call.name = tc.Function.Name
	}
	if tc.Function.Arguments != "" {
		if call.id == "" || call.name == "" {
			return fmt.Errorf("工具参数增量对应的调用 #%d 尚未声明", tc.Index)
		}
		call.args.WriteString(tc.Function.Arguments)
		emit(agent.Delta{
			Type:     agent.DeltaTypeToolCall,
			Text:     tc.Function.Arguments,
			ToolCall: agent.ToolCall{ID: call.id, Name: call.name},
		})
	}
	return nil
}
