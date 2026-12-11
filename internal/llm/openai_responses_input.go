package llm

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/gvenusleo/atlas/internal/agent"
)

// inputItem 是 Responses 的输入项。
type inputItem = responses.ResponseInputItemUnionParam

// requestOf 组装一次请求的参数；本地可判定的错误在这里全部拦下，不消耗网络调用。
func requestOf(req agent.StreamRequest, modelID string) (responses.ResponseNewParams, error) {
	input, err := inputOf(req.Model, req.SystemPrompt, req.Messages)
	if err != nil {
		return responses.ResponseNewParams{}, err
	}
	params := responses.ResponseNewParams{
		Model: shared.ResponsesModel(modelID),
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: input},
		Tools: toolsOf(req.Tools),
	}
	if req.MaxOutput > 0 {
		params.MaxOutputTokens = openai.Int(req.MaxOutput)
	}
	switch level := req.ThinkingLevel; {
	// Responses 只有 effort，没有单独的开关；on 同样不传，由服务端默认。
	case level == "", level == agent.ThinkingOn:
	case level == agent.ThinkingOff:
		params.Reasoning.Effort = shared.ReasoningEffortNone
	case level.Valid():
		params.Reasoning = shared.ReasoningParam{
			Effort:  shared.ReasoningEffort(level),
			Summary: shared.ReasoningSummaryAuto,
		}
		params.Include = []responses.ResponseIncludable{
			responses.ResponseIncludableReasoningEncryptedContent,
		}
	default:
		return responses.ResponseNewParams{}, fmt.Errorf("未知思考深度 %q", level)
	}
	return params, nil
}

// inputOf 先放入本次系统提示词，再转换请求历史；缺失工具结果临时补齐，失败或取消的响应跳过。
// 历史中的 system 只允许压缩记录，系统提示词快照、通知与未知类型报错。
// 图片允许出现在 user 消息与工具结果；assistant 图片报错而非丢弃。
func inputOf(
	modelRef, systemPrompt string, msgs []agent.Message,
) (responses.ResponseInputParam, error) {
	var items responses.ResponseInputParam
	if systemPrompt != "" {
		items = append(items, textItem(responses.EasyInputMessageRoleSystem, systemPrompt))
	}
	for _, m := range messagesForRequest(msgs) {
		converted, err := itemsOf(modelRef, m)
		if err != nil {
			return nil, err
		}
		items = append(items, converted...)
	}
	return items, nil
}

// itemsOf 把一条历史消息转换为零到多个输入项。
func itemsOf(modelRef string, m agent.Message) ([]inputItem, error) {
	switch v := m.(type) {
	case agent.SystemMessage:
		text, err := systemMessageText(v)
		if err != nil {
			return nil, err
		}
		// 摘要以用户消息的身份回放，模型把它当作此前对话的交代而不是指令。
		return []inputItem{textItem(responses.EasyInputMessageRoleUser, text)}, nil
	case agent.UserMessage:
		content, err := messageContent(v.Content)
		if err != nil {
			return nil, fmt.Errorf("user 消息: %w", err)
		}
		return []inputItem{easyContent(responses.EasyInputMessageRoleUser, content)}, nil
	case agent.AssistantMessage:
		return assistantItems(v, v.Model == modelRef)
	case agent.ToolResultMessage:
		output, err := toolOutput(v.Content)
		if err != nil {
			return nil, fmt.Errorf("工具 %s 的结果: %w", v.ToolName, err)
		}
		return []inputItem{{
			OfFunctionCallOutput: &responses.ResponseInputItemFunctionCallOutputParam{
				CallID: openai.String(v.ToolCallID),
				Output: output,
			},
		}}, nil
	default:
		return nil, fmt.Errorf("未知消息类型 %T", m)
	}
}

// assistantItems 把助手内容块按原顺序转换为推理项、文本消息与工具调用。
func assistantItems(m agent.AssistantMessage, sameModel bool) ([]inputItem, error) {
	var items []inputItem
	for _, c := range m.Content {
		switch p := c.(type) {
		case agent.ThinkingContent:
			// 原始推理项可能携带只有生成它的模型服务才能解密的数据；切换协议后签名不匹配也跳过。
			if !sameModel {
				continue
			}
			if item, ok := reasoningItem(p); ok {
				items = append(items, item)
			}
		case agent.TextContent:
			if p.Text != "" {
				items = append(items, textItem(responses.EasyInputMessageRoleAssistant, p.Text))
			}
		case agent.ToolCall:
			items = append(items, inputItem{
				OfFunctionCall: &responses.ResponseFunctionToolCallParam{
					CallID:    p.ID,
					Name:      p.Name,
					Arguments: string(p.Arguments),
				},
			})
		case agent.ImageContent:
			return nil, errors.New("assistant 消息里的图片无法在 Responses 输入侧表达")
		default:
			return nil, fmt.Errorf("assistant 消息里的未知内容块 %T", c)
		}
	}
	return items, nil
}

// reasoningItem 由保存的原始推理项恢复回传输入；若签名缺失或属于其他协议的推理项则返回 false 跳过。
func reasoningItem(p agent.ThinkingContent) (inputItem, bool) {
	if p.Signature == "" {
		return inputItem{}, false
	}
	var reasoning responses.ResponseReasoningItem
	if err := json.Unmarshal([]byte(p.Signature), &reasoning); err != nil {
		return inputItem{}, false
	}
	if reasoning.ID == "" || reasoning.Type != "reasoning" {
		return inputItem{}, false
	}
	return inputItem{OfReasoning: new(reasoning.ToParam())}, true
}

// 多个内容块分开发送，以保留用户原文与所附技能的边界。
func messageContent(content []agent.Content) (responses.EasyInputMessageContentUnionParam, error) {
	ps, err := parts(content)
	if err != nil {
		return responses.EasyInputMessageContentUnionParam{}, err
	}
	if len(ps) <= 1 && !hasImage(ps) {
		return responses.EasyInputMessageContentUnionParam{
			OfString: openai.String(joinText(ps)),
		}, nil
	}
	list := make(responses.ResponseInputMessageContentListParam, 0, len(ps))
	for _, p := range ps {
		if p.kind == partImage {
			list = append(list, responses.ResponseInputContentUnionParam{
				OfInputImage: &responses.ResponseInputImageParam{
					Detail:   responses.ResponseInputImageDetailAuto,
					ImageURL: openai.String(dataURL(p.image)),
				},
			})
		} else {
			list = append(list, responses.ResponseInputContentUnionParam{
				OfInputText: &responses.ResponseInputTextParam{Text: p.text},
			})
		}
	}
	return responses.EasyInputMessageContentUnionParam{OfInputItemContentList: list}, nil
}

// toolOutput 映射工具结果内容：纯文本走字符串快路径，含图片时用保序的内容数组。
func toolOutput(
	content []agent.Content,
) (responses.ResponseInputItemFunctionCallOutputOutputUnionParam, error) {
	type output = responses.ResponseInputItemFunctionCallOutputOutputUnionParam
	ps, err := parts(content)
	if err != nil {
		return output{}, err
	}
	if !hasImage(ps) {
		return output{OfString: openai.String(joinText(ps))}, nil
	}
	list := make(responses.ResponseFunctionCallOutputItemListParam, 0, len(ps))
	for _, p := range ps {
		if p.kind == partImage {
			list = append(list, responses.ResponseFunctionCallOutputItemUnionParam{
				OfInputImage: &responses.ResponseInputImageContentParam{
					Detail:   responses.ResponseInputImageContentDetailAuto,
					ImageURL: openai.String(dataURL(p.image)),
				},
			})
		} else {
			list = append(list, responses.ResponseFunctionCallOutputItemUnionParam{
				OfInputText: &responses.ResponseInputTextContentParam{Text: p.text},
			})
		}
	}
	return output{OfResponseFunctionCallOutputItemArray: list}, nil
}

// textItem 把纯文本包装为指定角色的 Responses 消息输入项。
func textItem(role responses.EasyInputMessageRole, text string) inputItem {
	return easyContent(role, responses.EasyInputMessageContentUnionParam{
		OfString: openai.String(text),
	})
}

// easyContent 将指定角色与内容包装为 Responses 的简单消息输入项。
func easyContent(
	role responses.EasyInputMessageRole, content responses.EasyInputMessageContentUnionParam,
) inputItem {
	return inputItem{OfMessage: &responses.EasyInputMessageParam{Role: role, Content: content}}
}

// toolsOf 映射工具声明；未声明参数时使用无参对象 schema。
func toolsOf(tools []agent.Tool) []responses.ToolUnionParam {
	out := make([]responses.ToolUnionParam, 0, len(tools))
	for _, t := range tools {
		out = append(out, responses.ToolUnionParam{OfFunction: &responses.FunctionToolParam{
			Name:        t.Name,
			Description: openai.String(t.Description),
			Parameters:  toolParameters(t.Parameters),
		}})
	}
	return out
}
