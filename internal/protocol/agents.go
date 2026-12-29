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

// QuotaPoolState 表示单个额度池的当前可用状态，对齐 ACP quota/status 语义。
type QuotaPoolState string

const (
	QuotaPoolAvailable   QuotaPoolState = "available"
	QuotaPoolExhausted   QuotaPoolState = "exhausted"
	QuotaPoolUnavailable QuotaPoolState = "unavailable"
)

// QuotaMeterStatus 表示单个额度指标的健康状态，对齐 ACP quota/status 语义。
type QuotaMeterStatus string

const (
	QuotaMeterOK       QuotaMeterStatus = "ok"
	QuotaMeterWarning  QuotaMeterStatus = "warning"
	QuotaMeterExceeded QuotaMeterStatus = "exceeded"
)

// QuotaMeter 表示额度池内的单个计量指标，对齐 ACP quota/status 的 QuotaMeter 语义：
// 可为百分比窗口（UsedPercent）、限额计量（Used/Remaining + Limit + Unit）或纯余额（Remaining + Unit）。
type QuotaMeter struct {
	ID          string           `json:"id"`
	Label       string           `json:"label,omitempty"`
	UsedPercent *float64         `json:"usedPercent,omitempty"` // 0..100 已用百分比
	Used        *float64         `json:"used,omitempty"`
	Limit       *float64         `json:"limit,omitempty"`
	Remaining   *float64         `json:"remaining,omitempty"`
	Unit        string           `json:"unit,omitempty"`
	Window      string           `json:"window,omitempty"` // ISO-8601 时长（如 PT5H、P7D、P1M）
	ResetsAt    time.Time        `json:"resetsAt,omitzero"`
	Status      QuotaMeterStatus `json:"status,omitempty"`
}

// QuotaPool 表示外部 Agent 的单个额度池分组，对齐 ACP quota/status 的 QuotaPool 语义。
type QuotaPool struct {
	ID     string         `json:"id"`
	Label  string         `json:"label,omitempty"`
	State  QuotaPoolState `json:"state,omitempty"`
	Meters []QuotaMeter   `json:"meters,omitempty"`
}

type GetAgentQuotaRequest struct {
	AgentID string `json:"agentId"`
	Refresh bool   `json:"refresh,omitzero"`
}

type GetAgentQuotaResponse struct {
	Pools     []QuotaPool `json:"pools,omitempty"`
	FetchedAt time.Time   `json:"fetchedAt,omitzero"`
}
