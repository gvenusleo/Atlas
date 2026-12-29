package protocol

import (
	"encoding/json/jsontext"
	"time"
)

// Notification 是一条推给订阅者的更新。
type Notification struct {
	SessionID string `json:"sessionId"`
	Epoch     uint64 `json:"epoch,omitzero"` // 会话重新加载后更换，丢弃上一个实例的在途更新
	Seq       int64  `json:"seq,omitzero"`   // 产生更新的已保存记录序号
	Update    Update `json:"update"`
}

// Update 是会话的一个更新，具体类型见本文件；方法 Type 返回它的种类名。
type Update interface {
	Type() string
}

// UserMessageChunk 是用户消息的一块。消息保存之后才发出，发消息的客户端也只在收到它时显示。
type UserMessageChunk struct {
	MessageID string       `json:"messageId"`
	Content   ContentBlock `json:"content"`
	Seq       int64        `json:"seq,omitzero"`    // 消息在历史里的序号
	At        time.Time    `json:"at,omitzero"`     // 消息的时间
	Skill     string       `json:"skill,omitempty"` // 这块是显式调用的技能全文，值是技能名
}

// AgentMessageChunk 是助手回复的一段文字。
type AgentMessageChunk struct {
	MessageID string       `json:"messageId"`
	Content   ContentBlock `json:"content"`
	At        time.Time    `json:"at,omitzero"` // 这条回复开始的时间
}

// AgentThoughtChunk 是助手的一段思考。
type AgentThoughtChunk struct {
	MessageID string       `json:"messageId"`
	Content   ContentBlock `json:"content"`
}

// AssistantMessageSaved 提供入库后的完整显示内容，供中途订阅的连接补齐回复。
type AssistantMessageSaved struct {
	MessageID string   `json:"messageId"`
	Updates   []Update `json:"updates"`
}

func (AssistantMessageSaved) Type() string { return "assistant_message_saved" }

// ToolKind 是工具调用的种类。
type ToolKind string

const (
	ToolRead    ToolKind = "read"
	ToolEdit    ToolKind = "edit"
	ToolDelete  ToolKind = "delete"
	ToolMove    ToolKind = "move"
	ToolSearch  ToolKind = "search"
	ToolExecute ToolKind = "execute"
	ToolThink   ToolKind = "think"
	ToolFetch   ToolKind = "fetch"
	ToolOther   ToolKind = "other"
)

// ToolLocation 是工具调用关联的文件位置（Line 为 1-based，0 表示未指定）。
type ToolLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitzero"`
}

// ToolStatus 是工具调用的状态。
type ToolStatus string

const (
	ToolPending    ToolStatus = "pending"
	ToolInProgress ToolStatus = "in_progress"
	ToolCompleted  ToolStatus = "completed"
	ToolFailed     ToolStatus = "failed"
)

// ToolCall 是模型发出的一个工具调用。RawInput 是参数原文，流式期间可能不完整。
type ToolCall struct {
	ToolCallID string            `json:"toolCallId"`
	Name       string            `json:"name"`
	Title      string            `json:"title"`
	Kind       ToolKind          `json:"kind"`
	Status     ToolStatus        `json:"status"`
	RawInput   jsontext.Value    `json:"rawInput,omitempty"`
	Locations  []ToolLocation    `json:"locations,omitempty"`
	Content    []ToolCallContent `json:"content,omitempty"`
	// MessageID 是发出这个调用的助手消息；重试时调用随这条消息一起作废。
	MessageID string `json:"messageId,omitempty"`
}

// ToolCallUpdate 更新一个工具调用，零值字段表示不变。
type ToolCallUpdate struct {
	ToolCallID string            `json:"toolCallId"`
	Title      string            `json:"title,omitempty"`
	Kind       ToolKind          `json:"kind,omitempty"`
	Status     ToolStatus        `json:"status,omitempty"`
	RawInput   jsontext.Value    `json:"rawInput,omitempty"`
	InputDelta string            `json:"inputDelta,omitempty"` // 流式参数片段
	Locations  []ToolLocation    `json:"locations,omitempty"`
	Content    []ToolCallContent `json:"content,omitempty"`
	// RawOutput 是工具附带的结构化数据，形状见 ReadDetails 等。
	RawOutput jsontext.Value `json:"rawOutput,omitempty"`
}

// ToolCallContent 的种类。
const (
	ToolContentBlock    = "content"
	ToolContentDiff     = "diff"
	ToolContentTerminal = "terminal"
)

// ToolCallDiff 描述一次工具修改产生的文件文本对比。
type ToolCallDiff struct {
	Path    string  `json:"path"`
	OldText *string `json:"oldText,omitempty"`
	NewText string  `json:"newText"`
}

// ToolCallContent 是工具结果的一块内容：常规内容块、文件对比或终端输出引用。
type ToolCallContent struct {
	Type       string        `json:"type"` // content、diff 或 terminal
	Content    ContentBlock  `json:"content,omitzero"`
	Diff       *ToolCallDiff `json:"diff,omitempty"`
	TerminalID string        `json:"terminalId,omitempty"`
}

// ContextSegmentKind 是上下文占用的分类标识。
type ContextSegmentKind string

const (
	ContextSegmentSystem   ContextSegmentKind = "system"   // 系统提示词（含指令与工具定义）
	ContextSegmentSkills   ContextSegmentKind = "skills"   // 技能目录与已展开的技能全文
	ContextSegmentTools    ContextSegmentKind = "tools"    // 上下文中的工具调用与工具结果
	ContextSegmentMessages ContextSegmentKind = "messages" // 用户消息与助手回复
)

// ContextSegment 记录单类内容在当前上下文中的 token 数。
type ContextSegment struct {
	Kind   ContextSegmentKind `json:"kind"`
	Tokens int64              `json:"tokens"`
}

// UsageUpdate 是上下文的占用：Used 是当前上下文的 token 数，ContextWindow 是窗口（未知时为 0）。
type UsageUpdate struct {
	Usage
}

// Usage 是上下文的占用。Segments 为空表示后端未提供分类明细。
type Usage struct {
	Used          int64            `json:"used"`
	ContextWindow int64            `json:"contextWindow"`      // 未知时为 0
	Reserved      int64            `json:"reserved,omitzero"`  // 自动压缩预留量，未知时为 0
	Segments      []ContextSegment `json:"segments,omitempty"` // 分类明细，总和与 Used 对齐
}

// CompactionStatus 是压缩的状态。
type CompactionStatus string

const (
	CompactionInProgress CompactionStatus = "in_progress"
	CompactionCompleted  CompactionStatus = "completed"
	CompactionFailed     CompactionStatus = "failed"
	CompactionCancelled  CompactionStatus = "cancelled"
)

// CompactionUpdate 报告压缩的进展；完成时带摘要，失败时带原因。
type CompactionUpdate struct {
	CompactionID string           `json:"compactionId"`
	Status       CompactionStatus `json:"status"`
	Summary      string           `json:"summary,omitempty"`
	Error        string           `json:"error,omitempty"`
}

// Notice 是一条系统通知。
type Notice struct {
	Severity string `json:"severity"` // info、warning 或 error
	Title    string `json:"title"`
}

// SessionInfoUpdate 报告会话的标题变了：第一次保存时有了标题，或者改了名。
type SessionInfoUpdate struct {
	Title string `json:"title"`
}

// ConfigOptionUpdate 是别处改了配置项之后的完整配置项。
type ConfigOptionUpdate struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

// RunStateUpdate 报告运行的开始、结束或两轮之间的交接。交接时携带上一轮的结果。
type RunStateUpdate struct {
	Version       uint64     `json:"version"`
	Running       bool       `json:"running"`
	Since         time.Time  `json:"since,omitzero"`
	RunID         uint64     `json:"runId,omitzero"`
	Kind          RunKind    `json:"kind,omitempty"`
	PreviousRunID uint64     `json:"previousRunId,omitzero"`
	StopReason    StopReason `json:"stopReason,omitempty"`
	Error         string     `json:"error,omitempty"`
	Invalidated   bool       `json:"invalidated,omitzero"`
}

// PromptQueueUpdate 报告待发消息的最新完整快照。
type PromptQueueUpdate struct {
	PromptQueue
}

// RequestRetryUpdate 报告一次模型请求失败、等待重试：这条消息已流出的内容作废。
type RequestRetryUpdate struct {
	MessageID string        `json:"messageId"`
	Attempt   int           `json:"attempt"`
	Max       int           `json:"max"`
	Delay     time.Duration `json:"delay"`
	Error     string        `json:"error"`
}

// PlanEntryStatus 是计划条目的状态。
type PlanEntryStatus string

const (
	PlanPending    PlanEntryStatus = "pending"
	PlanInProgress PlanEntryStatus = "in_progress"
	PlanCompleted  PlanEntryStatus = "completed"
)

// PlanEntry 是计划清单中的一条任务。
type PlanEntry struct {
	Content  string          `json:"content"`
	Priority string          `json:"priority,omitempty"`
	Status   PlanEntryStatus `json:"status"`
}

// PlanState 描述一个活跃计划，内容可以是条目清单或 Markdown 文本。
type PlanState struct {
	ID       string      `json:"id,omitempty"` // 旧式无标识计划为空串
	Title    string      `json:"title,omitempty"`
	Entries  []PlanEntry `json:"entries,omitempty"`
	Markdown string      `json:"markdown,omitempty"`
}

// PlanUpdate 报告计划的更新或移除。
type PlanUpdate struct {
	Plan    PlanState `json:"plan"`
	Removed bool      `json:"removed,omitzero"`
}

// AvailableCommandsUpdate 报告会话可用斜杠命令的最新完整列表。
type AvailableCommandsUpdate struct {
	Commands []Command `json:"commands,omitempty"`
}

// AgentStateUpdate 报告外部 Agent 的连接状态、错误、鉴权要求或订阅名称变化。
type AgentStateUpdate struct {
	AgentID      string               `json:"agentId"`
	Status       AgentStatus          `json:"status"`
	Error        string               `json:"error,omitempty"`
	Stderr       string               `json:"stderr,omitempty"`
	Subscription string               `json:"subscription,omitempty"`
	Capabilities *SessionCapabilities `json:"capabilities,omitempty"`
	Auth         *AuthChallenge       `json:"auth,omitempty"`
}

// SessionListUpdate 通知各连接同步会话列表。整组改名或解散时 SessionID 为空。
// Running 非空时表示该会话的运行态发生变化（true 开始运行，false 结束运行）。
type SessionListUpdate struct {
	SessionID string `json:"sessionId,omitempty"`
	Deleted   bool   `json:"deleted,omitzero"`
	Running   *bool  `json:"running,omitzero"`
}

// SideChatUpdate 报告会话旁白的清空、流式增量、定稿或运行态变化，并携带单调代次与序号水位。
type SideChatUpdate struct {
	Gen     uint64 `json:"gen,omitzero"`
	Seq     uint64 `json:"seq,omitzero"`
	Cleared bool   `json:"cleared,omitzero"`
	Update  Update `json:"update,omitempty"`
}

// SubagentUpdate 增量报告父会话名下子代理的状态变化、移除或待投递回报数。
// 客户端按 SessionID 原地合并 Items 并剔除 Removed。
type SubagentUpdate struct {
	Version        uint64            `json:"version,omitzero"`
	Items          []SubagentSummary `json:"items,omitempty"`
	Removed        []string          `json:"removed,omitempty"`
	PendingCount   int               `json:"pendingCount,omitzero"`
	AutoWakePaused bool              `json:"autoWakePaused,omitzero"`
}

// SubagentResultChunk 是子代理结束后自动投递回父会话的回执，用于历史持久化、回放与模型上下文交付。
type SubagentResultChunk struct {
	MessageID  string         `json:"messageId"`
	SessionID  string         `json:"sessionId"`
	Title      string         `json:"title"`
	Status     SubagentStatus `json:"status"`
	Requests   int            `json:"requests,omitzero"`
	DurationMS int64          `json:"durationMs,omitzero"`
	Content    string         `json:"content"`
	Seq        int64          `json:"seq,omitzero"`
	At         time.Time      `json:"at,omitzero"`
}

func (UserMessageChunk) Type() string        { return "user_message_chunk" }
func (AgentMessageChunk) Type() string       { return "agent_message_chunk" }
func (AgentThoughtChunk) Type() string       { return "agent_thought_chunk" }
func (ToolCall) Type() string                { return "tool_call" }
func (ToolCallUpdate) Type() string          { return "tool_call_update" }
func (UsageUpdate) Type() string             { return "usage_update" }
func (CompactionUpdate) Type() string        { return "compaction_update" }
func (Notice) Type() string                  { return "notice" }
func (SessionInfoUpdate) Type() string       { return "session_info_update" }
func (ConfigOptionUpdate) Type() string      { return "config_option_update" }
func (RunStateUpdate) Type() string          { return "run_state" }
func (PromptQueueUpdate) Type() string       { return "prompt_queue_update" }
func (RequestRetryUpdate) Type() string      { return "request_retry" }
func (PlanUpdate) Type() string              { return "plan_update" }
func (AvailableCommandsUpdate) Type() string { return "available_commands_update" }
func (AgentStateUpdate) Type() string        { return "agent_state_update" }
func (SessionListUpdate) Type() string       { return "session_list" }
func (SideChatUpdate) Type() string          { return "side_chat_update" }
func (SubagentUpdate) Type() string          { return "subagent_update" }
func (SubagentResultChunk) Type() string     { return "subagent_result_chunk" }
