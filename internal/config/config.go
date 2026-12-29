// Package config 读取 ~/.atlas/ 下的 settings.json 与 auth.json。
// settings.json 管接入配置，auth.json 管 API key；服务条目也可带可选的内联 api_key 作回退。
package config

import (
	"slices"
	"time"
)

// DefaultCacheTTL 是未配置 cache_ttl_seconds 时的默认前缀缓存失效时间。
const DefaultCacheTTL = 30 * time.Minute

// DefaultSubagentMaxRequests 是未配置 subagent_max_requests 时的子代理默认单轮请求上限。
const DefaultSubagentMaxRequests = 200

// maxCacheTTLSeconds 限制 cache_ttl_seconds 上限（365 天），避免换算为 time.Duration 时溢出。
const maxCacheTTLSeconds = 365 * 24 * 3600

// WireAPI 是请求/响应的 wire 协议方言，声明协议不代表已提供对应适配器。
type WireAPI string

const (
	WireAPIOpenAIResponses   WireAPI = "openai-responses"
	WireAPIOpenAICompletions WireAPI = "openai-completions"
	WireAPIAnthropicMessages WireAPI = "anthropic-messages"
)

// Settings 是 settings.json 的结构。
type Settings struct {
	// DefaultModel 为新会话默认选用的模型引用，格式为 "provider/model-id"。
	DefaultModel    string `json:"default_model,omitempty"`
	DefaultThinking string `json:"default_thinking,omitempty"` // 默认思考深度
	// CacheTTLSeconds 是全局默认前缀缓存失效时间（秒）；未配置采用默认，0 表示停用。
	CacheTTLSeconds *int `json:"cache_ttl_seconds,omitzero"`
	// SubagentMaxRequests 是子代理单轮最多请求模型的次数；未配置采用默认 200，0 表示不限制。
	SubagentMaxRequests *int                `json:"subagent_max_requests,omitzero"`
	Providers           map[string]Provider `json:"providers,omitempty"`
}

// EffectiveCacheTTL 返回实际生效的全局前缀缓存失效时间；0 表示不按空闲超时触发遮蔽。
func (s *Settings) EffectiveCacheTTL() time.Duration {
	if s == nil || s.CacheTTLSeconds == nil {
		return DefaultCacheTTL
	}
	if *s.CacheTTLSeconds <= 0 {
		return 0
	}
	return time.Duration(*s.CacheTTLSeconds) * time.Second
}

// EffectiveSubagentMaxRequests 返回实际生效的子代理单轮请求上限；0 表示不限制。
func (s *Settings) EffectiveSubagentMaxRequests() int {
	if s == nil || s.SubagentMaxRequests == nil {
		return DefaultSubagentMaxRequests
	}
	if *s.SubagentMaxRequests <= 0 {
		return 0
	}
	return *s.SubagentMaxRequests
}

// Provider 是一家厂商的接入参数与其模型清单。
type Provider struct {
	WireAPI WireAPI          `json:"api,omitempty"`      // wire 协议方言
	BaseURL string           `json:"base_url,omitempty"` // 接入端点
	APIKey  string           `json:"api_key,omitempty"`  // 可选内联凭据，auth.json 缺失时回退使用
	Models  map[string]Model `json:"models,omitempty"`   // 该 provider 的模型清单
}

// Model 是单个模型的元数据。
type Model struct {
	Name          string     `json:"name,omitempty"`          // 展示名，缺省用模型 id
	ContextWindow int64      `json:"context_window,omitzero"` // 上下文窗口（token）
	MaxOutput     int64      `json:"max_output,omitzero"`     // 输出上限（token）
	Modalities    Modalities `json:"modalities,omitzero"`     // 输入/输出模态（能力门控）
	// ReasoningOptions 是思考深度的控制方式；存在 effort 或 toggle 时模型支持思考。
	ReasoningOptions []ReasoningOption `json:"reasoning_options,omitempty"`
}

// ReasoningOption 是一种思考深度控制机制（对齐 models.dev 的 reasoning_options）。
type ReasoningOption struct {
	Type   ReasoningType `json:"type"`
	Values []string      `json:"values,omitempty"` // effort 档位（如 ["low","high"]）
	Min    int64         `json:"min,omitzero"`     // budget_tokens 下限
	Max    int64         `json:"max,omitzero"`     // budget_tokens 上限
}

// ReasoningType 是思考深度控制机制的类型取值。
type ReasoningType string

const (
	ReasoningTypeEffort       ReasoningType = "effort"        // 档位控制（values 给出支持档）
	ReasoningTypeToggle       ReasoningType = "toggle"        // 仅开关
	ReasoningTypeBudgetTokens ReasoningType = "budget_tokens" // token 预算（min/max）
)

// Modalities 是模型支持的输入/输出模态（对齐 models.dev 的 modalities）。
type Modalities struct {
	Input  []Modality `json:"input,omitempty"`
	Output []Modality `json:"output,omitempty"`
}

// AcceptsImages 报告模型是否声明了图片输入；没有声明就当作不支持。
func (m Modalities) AcceptsImages() bool {
	return slices.Contains(m.Input, ModalityImage)
}

// Modality 是输入/输出模态的取值。
type Modality string

const (
	ModalityText  Modality = "text"
	ModalityImage Modality = "image"
	ModalityPDF   Modality = "pdf"
	ModalityAudio Modality = "audio"
	ModalityVideo Modality = "video"
)
