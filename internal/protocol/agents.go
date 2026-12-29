package protocol

import "time"

// AgentKind 区分内置 Atlas 与外部 ACP Agent。
type AgentKind string

const (
	AgentBuiltin AgentKind = "builtin"
	AgentACP     AgentKind = "acp"
)

// AgentStatus 描述 Agent 连接的运行状态。
type AgentStatus string

const (
	AgentIdle         AgentStatus = "idle"
	AgentStarting     AgentStatus = "starting"
	AgentReady        AgentStatus = "ready"
	AgentDisconnected AgentStatus = "disconnected"
	AgentAuthRequired AgentStatus = "auth_required"
	AgentError        AgentStatus = "error"
)

// SessionCapabilities 描述一个 Agent 或会话支持的能力，客户端据此决定交互与回收策略。
type SessionCapabilities struct {
	HistoryPaging bool `json:"historyPaging,omitzero"`
	Rename        bool `json:"rename,omitzero"`
	Delete        bool `json:"delete,omitzero"`
	InTurnQueue   bool `json:"inTurnQueue,omitzero"`
	NextTurnQueue bool `json:"nextTurnQueue,omitzero"`
	CanReload     bool `json:"canReload,omitzero"`
	Images        bool `json:"images,omitzero"`
	Compact       bool `json:"compact,omitzero"`
	Quota         bool `json:"quota,omitzero"`
	SideChat      bool `json:"sideChat,omitzero"`
	Subagents     bool `json:"subagents,omitzero"`
}

// BuiltinCapabilities 返回内置 Atlas 会话支持的全部能力。
func BuiltinCapabilities() SessionCapabilities {
	return SessionCapabilities{
		HistoryPaging: true,
		Rename:        true,
		Delete:        true,
		InTurnQueue:   true,
		NextTurnQueue: true,
		CanReload:     true,
		Images:        true,
		Compact:       true,
		SideChat:      true,
		Subagents:     true,
	}
}

// AuthMethodKind 区分客户端直调 authenticate 与需要在终端中完成的鉴权方式。
type AuthMethodKind string

const (
	AuthMethodAgent    AuthMethodKind = "agent"
	AuthMethodTerminal AuthMethodKind = "terminal"
)

// AuthMethod 描述外部 Agent 提供的单种鉴权方式。
type AuthMethod struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Kind        AuthMethodKind    `json:"kind"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
}

// AuthChallenge 表示外部 Agent 当前需要用户完成鉴权。
type AuthChallenge struct {
	Message string       `json:"message,omitempty"`
	Methods []AuthMethod `json:"methods,omitempty"`
}

// AgentInfo 描述一个可用 Agent（内置或已启用的外部 ACP Agent）的元信息与连接态。
type AgentInfo struct {
	ID           string              `json:"id"` // 空字符串代表内置 Atlas
	Name         string              `json:"name"`
	Kind         AgentKind           `json:"kind"`
	Status       AgentStatus         `json:"status"`
	Default      bool                `json:"default,omitzero"`
	Error        string              `json:"error,omitempty"`
	Stderr       string              `json:"stderr,omitempty"`
	Version      string              `json:"version,omitempty"`
	Subscription string              `json:"subscription,omitempty"`
	Capabilities SessionCapabilities `json:"capabilities"`
	Auth         *AuthChallenge      `json:"auth,omitempty"`
}

type ListAgentsRequest struct{}

type ListAgentsResponse struct {
	Agents []AgentInfo `json:"agents"`
}

type ReconnectAgentRequest struct {
	AgentID string `json:"agentId"`
}

type AuthenticateAgentRequest struct {
	AgentID  string `json:"agentId"`
	MethodID string `json:"methodId"`
}

type ReloadAgentsRequest struct{}

type TestAgentRequest struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type TestAgentResponse struct {
	Name         string              `json:"name,omitempty"`
	Version      string              `json:"version,omitempty"`
	Capabilities SessionCapabilities `json:"capabilities"`
	Auth         *AuthChallenge      `json:"auth,omitempty"`
}

// QuotaBucket 表示单个周期窗口的订阅剩余额度。
type QuotaBucket struct {
	ID                string    `json:"id"`
	Label             string    `json:"label"`
	Window            string    `json:"window,omitempty"`
	RemainingFraction float64   `json:"remainingFraction"` // 0..1 剩余比例
	ResetAt           time.Time `json:"resetAt,omitzero"`  // 零值表示未开始计窗或未知
}

// QuotaGroup 表示按模型家族归类的订阅额度分组。
type QuotaGroup struct {
	Name    string        `json:"name"`
	Buckets []QuotaBucket `json:"buckets,omitempty"`
}

type GetAgentQuotaRequest struct {
	AgentID string `json:"agentId"`
	Refresh bool   `json:"refresh,omitzero"`
}

type GetAgentQuotaResponse struct {
	Groups    []QuotaGroup `json:"groups,omitempty"`
	FetchedAt time.Time    `json:"fetchedAt,omitzero"`
}
