package llm

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"

	"github.com/gvenusleo/atlas/internal/agent"
)

// chatReasoningMeta 记录兼容厂商的流式推理字段名，供同模型同轮工具调用回传。
type chatReasoningMeta struct {
	Field string `json:"chat_reasoning_field"`
}

// completionsRequestOf 组装 Chat Completions 请求参数；本地可判定的错误在此拦下。
func completionsRequestOf(
	req agent.StreamRequest, modelID string,
) (openai.ChatCompletionNewParams, error) {
	messages, err := completionsMessagesOf(req.Model, req.SystemPrompt, req.Messages)
	if err != nil {
		return openai.ChatCompletionNewParams{}, err
	}
	params := openai.ChatCompletionNewParams{
		Model:         shared.ChatModel(modelID),
		Messages:      messages,
		StreamOptions: openai.ChatCompletionStreamOptionsParam{IncludeUsage: openai.Bool(true)},
	}
	if tools := completionsToolsOf(req.Tools); len(tools) > 0 {
		params.Tools = tools
	}
	if req.MaxOutput > 0 {
		params.MaxCompletionTokens = openai.Int(req.MaxOutput)
	}
	switch level := req.ThinkingLevel; {
	case level == "", level == agent.ThinkingOn:
	case level == agent.ThinkingOff:
		params.ReasoningEffort = shared.ReasoningEffortNone
	case level.Valid():
		params.ReasoningEffort = shared.ReasoningEffort(level)
	default:
		return openai.ChatCompletionNewParams{}, fmt.Errorf("未知思考深度 %q", level)
	}
	return params, nil
}

// completionsMessagesOf 将系统提示词与历史消息转换为 Chat Completions 消息列表。
// 工具结果中携带的图片因协议限制无法放入 role=tool，统一在该批工具结果后附一条用户消息回传。
func completionsMessagesOf(
	modelRef, systemPrompt string, msgs []agent.Message,
) ([]openai.ChatCompletionMessageParamUnion, error) {
	projected := messagesForRequest(msgs)
	lastTurnStart := lastUserBoundary(projected)

	var out []openai.ChatCompletionMessageParamUnion
	if systemPrompt != "" {
		out = append(out, openai.SystemMessage(systemPrompt))
	}
	var toolImages []openai.ChatCompletionContentPartUnionParam
	flushImages := func() {
		if msg, ok := toolImagesUserMessage(toolImages); ok {
			out = append(out, msg)
			toolImages = nil
		}
	}

	for i, m := range projected {
		switch v := m.(type) {
		case agent.SystemMessage:
			flushImages()
			text, err := systemMessageText(v)
			if err != nil {
				return nil, err
			}
			out = append(out, openai.UserMessage(text))
		case agent.UserMessage:
			flushImages()
			msg, err := completionsUserMessage(v.Content)
			if err != nil {
				return nil, fmt.Errorf("user 消息: %w", err)
			}
			out = append(out, msg)
		case agent.AssistantMessage:
			flushImages()
			msg, ok, err := completionsAssistantMessage(v, v.Model == modelRef, i > lastTurnStart)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, msg)
			}
		case agent.ToolResultMessage:
			msg, imgs, err := completionsToolMessage(v)
			if err != nil {
				return nil, fmt.Errorf("工具 %s 的结果: %w", v.ToolName, err)
			}
			out = append(out, msg)
			toolImages = append(toolImages, imgs...)
		default:
			return nil, fmt.Errorf("未知消息类型 %T", m)
		}
	}
	flushImages()
	return out, nil
}

// toolImagesUserMessage 将暂存的工具图片包装为紧随其后的用户消息。
func toolImagesUserMessage(
	imgs []openai.ChatCompletionContentPartUnionParam,
) (openai.ChatCompletionMessageParamUnion, bool) {
	if len(imgs) == 0 {
		return openai.ChatCompletionMessageParamUnion{}, false
	}
	list := make([]openai.ChatCompletionContentPartUnionParam, 0, len(imgs)+1)
	list = append(list, openai.TextContentPart("以上工具结果附带的图片如下："))
	list = append(list, imgs...)
	return openai.UserMessage(list), true
}

// lastUserBoundary 返回最后一条用户消息或压缩摘要的下标；其后的助手消息处于当前活跃工具轮次。
func lastUserBoundary(msgs []agent.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		switch msgs[i].(type) {
		case agent.UserMessage, agent.SystemMessage:
			return i
		}
	}
	return -1
}

// completionsUserMessage 映射用户消息；纯文本走字符串快路径，多块或含图片时用内容数组。
func completionsUserMessage(
	content []agent.Content,
) (openai.ChatCompletionMessageParamUnion, error) {
	ps, err := parts(content)
	if err != nil {
		return openai.ChatCompletionMessageParamUnion{}, err
	}
	if len(ps) <= 1 && !hasImage(ps) {
		return openai.UserMessage(joinText(ps)), nil
	}
	list := make([]openai.ChatCompletionContentPartUnionParam, 0, len(ps))
	for _, p := range ps {
		if p.kind == partImage {
			list = append(list, completionsImagePart(p.image))
		} else {
			list = append(list, openai.TextContentPart(p.text))
		}
	}
	return openai.UserMessage(list), nil
}

// completionsImagePart 构造 Chat Completions 的图片内容块。
func completionsImagePart(img agent.ImageContent) openai.ChatCompletionContentPartUnionParam {
	return openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{
		URL:    dataURL(img),
		Detail: "auto",
	})
}

// completionsAssistantMessage 映射助手消息；仅同模型且同轮工具调用链路内回传第三方推理字段。
func completionsAssistantMessage(
	m agent.AssistantMessage, sameModel, inActiveTurn bool,
) (openai.ChatCompletionMessageParamUnion, bool, error) {
	var texts []string
	var calls []openai.ChatCompletionMessageToolCallUnionParam
	var reasoningField string
	var reasoningTexts []string
	for _, c := range m.Content {
		switch p := c.(type) {
		case agent.ThinkingContent:
			if sameModel && inActiveTurn {
				if field := chatReasoningField(p.Signature); field != "" && p.Thinking != "" {
					reasoningField = field
					reasoningTexts = append(reasoningTexts, p.Thinking)
				}
			}
		case agent.TextContent:
			if p.Text != "" {
				texts = append(texts, p.Text)
			}
		case agent.ToolCall:
			args := string(p.Arguments)
			if args == "" {
				args = "{}"
			}
			calls = append(calls, openai.ChatCompletionMessageToolCallUnionParam{
				OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
					ID: p.ID,
					Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
						Name:      p.Name,
						Arguments: args,
					},
				},
			})
		case agent.ImageContent:
			return openai.ChatCompletionMessageParamUnion{}, false,
				errors.New("assistant 消息里的图片无法在 Chat Completions 输入侧表达")
		default:
			return openai.ChatCompletionMessageParamUnion{}, false,
				fmt.Errorf("assistant 消息里的未知内容块 %T", c)
		}
	}
	text := strings.Join(texts, "\n\n")
	if text == "" && len(calls) == 0 {
		return openai.ChatCompletionMessageParamUnion{}, false, nil
	}
	if reasoningField != "" && len(calls) > 0 {
		return assistantWithReasoning(text, calls, reasoningField,
			strings.Join(reasoningTexts, "\n\n")), true, nil
	}
	asst := openai.ChatCompletionAssistantMessageParam{ToolCalls: calls}
	if text != "" {
		asst.Content.OfString = openai.String(text)
	}
	return openai.ChatCompletionMessageParamUnion{OfAssistant: &asst}, true, nil
}

// assistantWithReasoning 使用扩展字段构造带推理内容的助手消息，满足 DeepSeek 等思考模型同轮校验。
func assistantWithReasoning(
	text string, calls []openai.ChatCompletionMessageToolCallUnionParam, field, reasoning string,
) openai.ChatCompletionMessageParamUnion {
	raw := map[string]any{
		"role":       "assistant",
		"tool_calls": calls,
		field:        reasoning,
	}
	if text != "" {
		raw["content"] = text
	}
	override := param.Override[openai.ChatCompletionAssistantMessageParam](raw)
	return openai.ChatCompletionMessageParamUnion{OfAssistant: &override}
}

// chatReasoningField 从 ThinkingContent.Signature 提取合法的 Chat Completions 推理字段名。
func chatReasoningField(sig string) string {
	if sig == "" {
		return ""
	}
	var meta chatReasoningMeta
	if err := json.Unmarshal([]byte(sig), &meta); err != nil {
		return ""
	}
	if meta.Field == "reasoning_content" || meta.Field == "reasoning" {
		return meta.Field
	}
	return ""
}

// completionsToolMessage 映射工具结果；若含图片则拆出图片块，在工具文本中留下位置提示。
func completionsToolMessage(
	m agent.ToolResultMessage,
) (openai.ChatCompletionMessageParamUnion, []openai.ChatCompletionContentPartUnionParam, error) {
	ps, err := parts(m.Content)
	if err != nil {
		return openai.ChatCompletionMessageParamUnion{}, nil, err
	}
	text := joinText(ps)
	if !hasImage(ps) {
		return openai.ToolMessage(text, m.ToolCallID), nil, nil
	}
	var imgs []openai.ChatCompletionContentPartUnionParam
	for _, p := range ps {
		if p.kind == partImage {
			imgs = append(imgs, completionsImagePart(p.image))
		}
	}
	note := "[工具结果包含图片，已附在随后的用户消息中]"
	if text != "" {
		text += "\n" + note
	} else {
		text = note
	}
	return openai.ToolMessage(text, m.ToolCallID), imgs, nil
}

// completionsToolsOf 将工具声明转换为 Chat Completions function tools。
func completionsToolsOf(tools []agent.Tool) []openai.ChatCompletionToolUnionParam {
	out := make([]openai.ChatCompletionToolUnionParam, 0, len(tools))
	for _, t := range tools {
		out = append(out, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        t.Name,
			Description: openai.String(t.Description),
			Parameters:  shared.FunctionParameters(toolParameters(t.Parameters)),
		}))
	}
	return out
}
