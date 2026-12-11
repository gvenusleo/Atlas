package llm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/ssestream"

	"github.com/gvenusleo/atlas/internal/agent"
)

// AnthropicMessages 返回基于 Anthropic Messages API 的模型 StreamFn。baseURL 允许带或不带
// 尾部 /v1；images 为假时将图片替换为说明文字；maxOutput 为 0 时使用协议默认值。
func AnthropicMessages(
	baseURL, apiKey, modelID string, images bool, maxOutput int64, opts Options,
) agent.StreamFn {
	client := anthropic.NewClient(
		option.WithoutEnvironmentDefaults(),
		option.WithAPIKey(apiKey),
		option.WithBaseURL(normalizeAnthropicBaseURL(baseURL)),
		option.WithHeader("User-Agent", cmp.Or(opts.UserAgent, "Atlas/dev")),
		option.WithHTTPClient(cmp.Or(opts.HTTPClient, http.DefaultClient)),
		option.WithMaxRetries(0),
	)
	return wrapStream(anthropicStream(client, modelID), images, maxOutput)
}

// normalizeAnthropicBaseURL 规范化 Anthropic 接入地址：SDK 固定拼接 v1/messages，
// 若用户填写了尾部 /v1 则先剥离，避免出现 /v1/v1/messages。
func normalizeAnthropicBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base, ok := strings.CutSuffix(trimmed, "/v1"); ok && base != "" {
		return base
	}
	return trimmed
}

// anthropicStream 按 StreamFn 契约执行 Anthropic Messages 流式请求。
func anthropicStream(client anthropic.Client, modelID string) agent.StreamFn {
	return func(
		ctx context.Context, req agent.StreamRequest, emit func(agent.Delta),
	) agent.AssistantMessage {
		params, err := anthropicRequestOf(req, modelID)
		if err != nil {
			return failure(modelID, agent.StopReasonError, err.Error(), "")
		}

		stream := client.Messages.NewStreaming(ctx, params)
		defer func() { _ = stream.Close() }()

		acc, aborted, reason := consumeAnthropic(stream, emit)
		if aborted {
			return failure(modelID, agent.StopReasonError, reason, "")
		}
		if err := stream.Err(); err != nil {
			if errors.Is(err, context.Canceled) {
				return failure(modelID, agent.StopReasonCanceled, err.Error(), "")
			}
			return failure(modelID, agent.StopReasonError, err.Error(), anthropicErrorKind(err))
		}
		if acc.StopReason == "" {
			return failure(modelID, agent.StopReasonError,
				"流结束但未收到终态事件", agent.ErrorKindRetryable)
		}
		return anthropicMessageOf(acc, modelID)
	}
}

// consumeAnthropic 读取 Anthropic 事件流，使用 SDK 累积终态消息并实时发出增量。
func consumeAnthropic(
	stream *ssestream.Stream[anthropic.MessageStreamEventUnion], emit func(agent.Delta),
) (acc anthropic.Message, aborted bool, reason string) {
	calls := map[int64]*pendingCall{}
	blockTypes := map[int64]string{}
	textBlock := int64(-1)
	text := false
	thought := false
	thoughtGap := false

	for stream.Next() {
		ev := stream.Current()
		if err := acc.Accumulate(ev); err != nil {
			return acc, true, fmt.Sprintf("事件流累积失败: %v", err)
		}
		switch ev.Type {
		case "content_block_start":
			blockTypes[ev.Index] = ev.ContentBlock.Type
			if ev.ContentBlock.Type == "tool_use" {
				calls[ev.Index] = &pendingCall{
					id:   ev.ContentBlock.ID,
					name: ev.ContentBlock.Name,
				}
			}
		case "content_block_delta":
			if err := emitAnthropicDelta(ev, calls, &textBlock, &text, &thought,
				&thoughtGap, emit); err != nil {
				return acc, true, err.Error()
			}
		case "content_block_stop":
			if blockTypes[ev.Index] == "thinking" && thought {
				thoughtGap = true
			}
		}
	}
	return acc, false, ""
}

// emitAnthropicDelta 将单个 content_block_delta 转换为 agent.Delta 推送给调用方。
func emitAnthropicDelta(
	ev anthropic.MessageStreamEventUnion, calls map[int64]*pendingCall,
	textBlock *int64, text, thought, thoughtGap *bool, emit func(agent.Delta),
) error {
	switch ev.Delta.Type {
	case "text_delta":
		if ev.Delta.Text == "" {
			return nil
		}
		if *text && ev.Index != *textBlock {
			emit(agent.Delta{Type: agent.DeltaTypeText, Text: "\n\n"})
		}
		*textBlock, *text = ev.Index, true
		emit(agent.Delta{Type: agent.DeltaTypeText, Text: ev.Delta.Text})
	case "thinking_delta":
		if ev.Delta.Thinking == "" {
			return nil
		}
		*text = false
		if *thoughtGap {
			emit(agent.Delta{Type: agent.DeltaTypeThinking, Text: "\n\n"})
			*thoughtGap = false
		}
		*thought = true
		emit(agent.Delta{Type: agent.DeltaTypeThinking, Text: ev.Delta.Thinking})
	case "input_json_delta":
		if ev.Delta.PartialJSON == "" {
			return nil
		}
		p := calls[ev.Index]
		if p == nil {
			return fmt.Errorf("工具参数增量对应的内容块 #%d 尚未声明", ev.Index)
		}
		*text = false
		emit(agent.Delta{
			Type:     agent.DeltaTypeToolCall,
			Text:     ev.Delta.PartialJSON,
			ToolCall: agent.ToolCall{ID: p.id, Name: p.name},
		})
	}
	return nil
}
