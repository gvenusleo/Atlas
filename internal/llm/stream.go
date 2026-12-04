package llm

import (
	"fmt"
	"net/http"

	"github.com/gvenusleo/atlas/internal/agent"
)

// OpenAIResponsesAPI 是 OpenAI Responses 协议在设置里的名字。
const OpenAIResponsesAPI = "openai-responses"

// Options 是构造模型流函数的传输参数，零值使用默认客户端与开发版标识。
type Options struct {
	HTTPClient *http.Client
	UserAgent  string
}

// Supports 报告协议是否已实现。核心只通过 Supports 与 NewStream 使用提供方，
// 不需要知道有哪些提供方。
func Supports(api string) bool {
	return api == OpenAIResponsesAPI
}

// NewStream 按提供方的协议创建流函数；协议尚未实现时返回错误。maxOutput 是单次回复的输出上限
// （token），0 表示不限制。
func NewStream(
	api, baseURL, apiKey, modelID string, images bool, maxOutput int64, opts Options,
) (agent.StreamFn, error) {
	if !Supports(api) {
		return nil, fmt.Errorf("协议 %q 尚未实现", api)
	}
	return OpenAIResponses(baseURL, apiKey, modelID, images, maxOutput, opts), nil
}
