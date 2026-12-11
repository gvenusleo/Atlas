package llm

import (
	"cmp"
	"context"
	"fmt"
	"net/http"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"

	"github.com/gvenusleo/atlas/internal/agent"
)

const (
	// OpenAIResponsesAPI 是 OpenAI Responses 协议在设置里的名字。
	OpenAIResponsesAPI = "openai-responses"
	// OpenAICompletionsAPI 是 OpenAI Chat Completions 协议在设置里的名字。
	OpenAICompletionsAPI = "openai-completions"
	// AnthropicMessagesAPI 是 Anthropic Messages 协议在设置里的名字。
	AnthropicMessagesAPI = "anthropic-messages"
)

// Options 是构造模型流函数的传输参数，零值使用默认客户端与开发版标识。
type Options struct {
	HTTPClient *http.Client
	UserAgent  string
}

// Supports 报告协议是否已实现。核心只通过 Supports 与 NewStream 使用提供方，
// 不需要知道有哪些提供方。
func Supports(api string) bool {
	switch api {
	case OpenAIResponsesAPI, OpenAICompletionsAPI, AnthropicMessagesAPI:
		return true
	default:
		return false
	}
}

// NewStream 按提供方的协议创建流函数；协议尚未实现时返回错误。maxOutput 是单次回复的输出上限
// （token），0 表示不限制。
func NewStream(
	api, baseURL, apiKey, modelID string, images bool, maxOutput int64, opts Options,
) (agent.StreamFn, error) {
	switch api {
	case OpenAIResponsesAPI:
		return OpenAIResponses(baseURL, apiKey, modelID, images, maxOutput, opts), nil
	case OpenAICompletionsAPI:
		return OpenAICompletions(baseURL, apiKey, modelID, images, maxOutput, opts), nil
	case AnthropicMessagesAPI:
		return AnthropicMessages(baseURL, apiKey, modelID, images, maxOutput, opts), nil
	default:
		return nil, fmt.Errorf("协议 %q 尚未实现", api)
	}
}

// openAIClient 构造 OpenAI 系列协议共用的 SDK 客户端，禁用 SDK 内置重试以交给 agent 循环统一控制。
func openAIClient(baseURL, apiKey string, opts Options) openai.Client {
	return openai.NewClient(
		option.WithAPIKey(apiKey),
		option.WithBaseURL(baseURL),
		option.WithHeader("User-Agent", cmp.Or(opts.UserAgent, "Atlas/dev")),
		option.WithHTTPClient(cmp.Or(opts.HTTPClient, http.DefaultClient)),
		option.WithMaxRetries(0),
	)
}

// wrapStream 为流函数统一套上图片过滤与 MaxOutput 注入。
func wrapStream(stream agent.StreamFn, images bool, maxOutput int64) agent.StreamFn {
	if !images {
		stream = withoutImages(stream)
	}
	return func(
		ctx context.Context, req agent.StreamRequest, emit func(agent.Delta),
	) agent.AssistantMessage {
		req.MaxOutput = maxOutput
		return stream(ctx, req, emit)
	}
}
