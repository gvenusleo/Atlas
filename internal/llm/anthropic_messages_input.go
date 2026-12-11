package llm

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/gvenusleo/atlas/internal/agent"
)

const (
	// anthropicDefaultMaxTokens 是未配置 max_output 时给 Anthropic 必填字段 max_tokens 的默认值。
	anthropicDefaultMaxTokens int64 = 8192
	// anthropicMinThinkingBudget 是 Anthropic 手动扩展思考允许的最小 budget_tokens。
	anthropicMinThinkingBudget int64 = 1024
)

// anthropicRequestOf 组装 Anthropic Messages 请求参数；本地可判定的错误在此拦下。
func anthropicRequestOf(
	req agent.StreamRequest, modelID string,
) (anthropic.MessageNewParams, error) {
	messages, err := anthropicMessagesOf(req.Model, req.Messages)
	if err != nil {
		return anthropic.MessageNewParams{}, err
	}
	maxTokens, thinking, err := anthropicThinkingOf(req.MaxOutput, req.ThinkingLevel)
	if err != nil {
		return anthropic.MessageNewParams{}, err
	}
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(modelID),
		MaxTokens: maxTokens,
		Messages:  messages,
		Thinking:  thinking,
	}
	if req.SystemPrompt != "" {
		params.System = []anthropic.TextBlockParam{{
			Text:         req.SystemPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}}
	}
	if tools := anthropicToolsOf(req.Tools); len(tools) > 0 {
		params.Tools = tools
	}
	return params, nil
}

// anthropicThinkingOf 计算必填 max_tokens 与扩展思考配置（采用 budget_tokens 模式以兼顾兼容端点）。
func anthropicThinkingOf(
	maxOutput int64, level agent.ThinkingLevel,
) (int64, anthropic.ThinkingConfigParamUnion, error) {
	maxTokens := maxOutput
	if maxTokens <= 0 {
		maxTokens = anthropicDefaultMaxTokens
	}
	var budget int64
	switch level {
	case "":
		return maxTokens, anthropic.ThinkingConfigParamUnion{}, nil
	case agent.ThinkingOff:
		return maxTokens, anthropic.ThinkingConfigParamUnion{
			OfDisabled: new(anthropic.NewThinkingConfigDisabledParam()),
		}, nil
	case agent.ThinkingMinimal:
		budget = 1024
	case agent.ThinkingLow:
		budget = 2048
	case agent.ThinkingOn, agent.ThinkingMedium:
		budget = 8192
	case agent.ThinkingHigh:
		budget = 16384
	case agent.ThinkingXHigh:
		budget = 24576
	case agent.ThinkingMax:
		budget = 32768
	default:
		return 0, anthropic.ThinkingConfigParamUnion{}, fmt.Errorf("未知思考深度 %q", level)
	}
	// 未显式限制输出时自动抬高默认 max_tokens，避免预算被默认 8192 截断。
	if maxOutput <= 0 && budget >= maxTokens {
		maxTokens = budget + 4096
	}
	if maxTokens <= anthropicMinThinkingBudget {
		return 0, anthropic.ThinkingConfigParamUnion{},
			errors.New("开启思考时 max_output 必须大于 1024")
	}
	if budget >= maxTokens {
		budget = maxTokens - anthropicMinThinkingBudget
	}
	return maxTokens, anthropic.ThinkingConfigParamOfEnabled(budget), nil
}

// anthropicMessagesOf 将历史消息归组为严格交替的 user / assistant 消息，并为末条用户消息加缓存断点。
func anthropicMessagesOf(
	modelRef string, msgs []agent.Message,
) ([]anthropic.MessageParam, error) {
	var out []anthropic.MessageParam
	appendRole := func(role anthropic.MessageParamRole, blocks []anthropic.ContentBlockParamUnion) {
		if len(blocks) == 0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, blocks...)
			return
		}
		out = append(out, anthropic.MessageParam{Role: role, Content: blocks})
	}

	for _, m := range messagesForRequest(msgs) {
		switch v := m.(type) {
		case agent.SystemMessage:
			text, err := systemMessageText(v)
			if err != nil {
				return nil, err
			}
			appendRole(anthropic.MessageParamRoleUser,
				[]anthropic.ContentBlockParamUnion{anthropic.NewTextBlock(text)})
		case agent.UserMessage:
			blocks, err := anthropicUserBlocks(v.Content)
			if err != nil {
				return nil, fmt.Errorf("user 消息: %w", err)
			}
			appendRole(anthropic.MessageParamRoleUser, blocks)
		case agent.ToolResultMessage:
			block, err := anthropicToolResultBlock(v)
			if err != nil {
				return nil, fmt.Errorf("工具 %s 的结果: %w", v.ToolName, err)
			}
			appendRole(anthropic.MessageParamRoleUser, []anthropic.ContentBlockParamUnion{block})
		case agent.AssistantMessage:
			blocks, err := anthropicAssistantBlocks(v, v.Model == modelRef)
			if err != nil {
				return nil, err
			}
			appendRole(anthropic.MessageParamRoleAssistant, blocks)
		default:
			return nil, fmt.Errorf("未知消息类型 %T", m)
		}
	}
	markLastUserCache(out)
	return out, nil
}

// markLastUserCache 给最后一条 user 消息的最后一个可缓存块打上 ephemeral 断点，提升多轮缓存命中率。
func markLastUserCache(msgs []anthropic.MessageParam) {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != anthropic.MessageParamRoleUser {
			continue
		}
		for j := len(msgs[i].Content) - 1; j >= 0; j-- {
			b := &msgs[i].Content[j]
			switch {
			case b.OfText != nil:
				b.OfText.CacheControl = anthropic.NewCacheControlEphemeralParam()
				return
			case b.OfImage != nil:
				b.OfImage.CacheControl = anthropic.NewCacheControlEphemeralParam()
				return
			case b.OfToolResult != nil:
				b.OfToolResult.CacheControl = anthropic.NewCacheControlEphemeralParam()
				return
			}
		}
		return
	}
}

// anthropicUserBlocks 将用户消息内容转换为 Anthropic 文本与图片块。
func anthropicUserBlocks(content []agent.Content) ([]anthropic.ContentBlockParamUnion, error) {
	ps, err := parts(content)
	if err != nil {
		return nil, err
	}
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(ps))
	for _, p := range ps {
		if p.kind == partImage {
			img, err := anthropicImageBlock(p.image)
			if err != nil {
				return nil, err
			}
			blocks = append(blocks, anthropic.ContentBlockParamUnion{OfImage: &img})
		} else {
			blocks = append(blocks, anthropic.NewTextBlock(p.text))
		}
	}
	return blocks, nil
}

// anthropicToolResultBlock 将工具结果转换为 Anthropic tool_result 内容块（原生支持图片）。
func anthropicToolResultBlock(m agent.ToolResultMessage) (anthropic.ContentBlockParamUnion, error) {
	ps, err := parts(m.Content)
	if err != nil {
		return anthropic.ContentBlockParamUnion{}, err
	}
	items := make([]anthropic.ToolResultBlockParamContentUnion, 0, len(ps))
	for _, p := range ps {
		if p.kind == partImage {
			img, err := anthropicImageBlock(p.image)
			if err != nil {
				return anthropic.ContentBlockParamUnion{}, err
			}
			items = append(items, anthropic.ToolResultBlockParamContentUnion{OfImage: &img})
		} else {
			items = append(items, anthropic.ToolResultBlockParamContentUnion{
				OfText: &anthropic.TextBlockParam{Text: p.text},
			})
		}
	}
	block := anthropic.ToolResultBlockParam{
		ToolUseID: m.ToolCallID,
		Content:   items,
	}
	if m.IsError {
		block.IsError = anthropic.Bool(true)
	}
	return anthropic.ContentBlockParamUnion{OfToolResult: &block}, nil
}

// anthropicImageBlock 校验图片 MIME 类型并构造 base64 图片块。
func anthropicImageBlock(img agent.ImageContent) (anthropic.ImageBlockParam, error) {
	var mediaType anthropic.Base64ImageSourceMediaType
	switch img.MIMEType {
	case "image/jpeg":
		mediaType = anthropic.Base64ImageSourceMediaTypeImageJPEG
	case "image/png":
		mediaType = anthropic.Base64ImageSourceMediaTypeImagePNG
	case "image/gif":
		mediaType = anthropic.Base64ImageSourceMediaTypeImageGIF
	case "image/webp":
		mediaType = anthropic.Base64ImageSourceMediaTypeImageWebP
	default:
		return anthropic.ImageBlockParam{},
			fmt.Errorf("Anthropic Messages 不支持图片类型 %q", img.MIMEType)
	}
	return anthropic.ImageBlockParam{
		Source: anthropic.ImageBlockParamSourceUnion{
			OfBase64: &anthropic.Base64ImageSourceParam{
				MediaType: mediaType,
				Data:      img.Data,
			},
		},
	}, nil
}

// anthropicAssistantBlocks 按原顺序将助手内容块转换为 thinking、text 与 tool_use 块。
func anthropicAssistantBlocks(
	m agent.AssistantMessage, sameModel bool,
) ([]anthropic.ContentBlockParamUnion, error) {
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(m.Content))
	for _, c := range m.Content {
		switch p := c.(type) {
		case agent.ThinkingContent:
			if !sameModel {
				continue
			}
			// 同一模型引用在切换协议或经兼容端点返回后可能携带非 Anthropic 思考签名，跳过而非阻断。
			if block, ok := anthropicThinkingBlock(p); ok {
				blocks = append(blocks, block)
			}
		case agent.TextContent:
			if p.Text != "" {
				blocks = append(blocks, anthropic.NewTextBlock(p.Text))
			}
		case agent.ToolCall:
			input := toolCallObject(p.Arguments)
			blocks = append(blocks, anthropic.NewToolUseBlock(p.ID, input, p.Name))
		case agent.ImageContent:
			return nil, errors.New("assistant 消息里的图片无法在 Anthropic Messages 输入侧表达")
		default:
			return nil, fmt.Errorf("assistant 消息里的未知内容块 %T", c)
		}
	}
	return blocks, nil
}

// anthropicThinkingBlock 由保存的原始推理块 JSON 还原 thinking 或 redacted_thinking 块；
// 若签名缺失或属于其他协议的推理项则返回 false 跳过。
func anthropicThinkingBlock(p agent.ThinkingContent) (anthropic.ContentBlockParamUnion, bool) {
	if p.Signature == "" {
		return anthropic.ContentBlockParamUnion{}, false
	}
	var raw struct {
		Type      string `json:"type"`
		Thinking  string `json:"thinking"`
		Signature string `json:"signature"`
		Data      string `json:"data"`
	}
	if err := json.Unmarshal([]byte(p.Signature), &raw); err != nil {
		return anthropic.ContentBlockParamUnion{}, false
	}
	switch raw.Type {
	case "thinking":
		if raw.Signature == "" {
			return anthropic.ContentBlockParamUnion{}, false
		}
		thinking := raw.Thinking
		if thinking == "" {
			thinking = p.Thinking
		}
		return anthropic.NewThinkingBlock(raw.Signature, thinking), true
	case "redacted_thinking":
		if raw.Data == "" {
			return anthropic.ContentBlockParamUnion{}, false
		}
		return anthropic.NewRedactedThinkingBlock(raw.Data), true
	default:
		return anthropic.ContentBlockParamUnion{}, false
	}
}

// toolCallObject 将工具调用参数解析为 JSON 对象；空参数或因 max_output_tokens 截断产生的
// 非法 JSON 回退为空对象，避免已记录的截断调用阻断后续轮次。
func toolCallObject(raw jsontext.Value) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return map[string]any{}
	}
	return obj
}

// anthropicToolsOf 将工具声明转换为 Anthropic custom tools，并为末尾工具打上缓存断点。
func anthropicToolsOf(tools []agent.Tool) []anthropic.ToolUnionParam {
	out := make([]anthropic.ToolUnionParam, 0, len(tools))
	for i, t := range tools {
		tool := anthropic.ToolParam{
			Name:        t.Name,
			InputSchema: anthropicSchemaOf(toolParameters(t.Parameters)),
		}
		if t.Description != "" {
			tool.Description = anthropic.String(t.Description)
		}
		if i == len(tools)-1 {
			tool.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		out = append(out, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return out
}

// anthropicSchemaOf 提取 properties 与 required，并将 schema 中的其余约束保留在 ExtraFields。
func anthropicSchemaOf(params map[string]any) anthropic.ToolInputSchemaParam {
	schema := anthropic.ToolInputSchemaParam{Properties: map[string]any{}}
	extra := maps.Clone(params)
	delete(extra, "type")
	if props, ok := extra["properties"]; ok {
		schema.Properties = props
		delete(extra, "properties")
	}
	if req, ok := extra["required"]; ok {
		if list := stringSlice(req); len(list) > 0 {
			schema.Required = list
		}
		delete(extra, "required")
	}
	if len(extra) > 0 {
		schema.ExtraFields = extra
	}
	return schema
}

// stringSlice 兼容 []string 与 []any 两种 required 字段表示。
func stringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	default:
		return nil
	}
}
