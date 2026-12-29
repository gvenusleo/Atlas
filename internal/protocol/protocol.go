// Package protocol 是 Atlas 对客户端开放的接口与数据类型。桌面 GUI 在进程内直接调用；
// 以后的远程入口把它映射成线上的消息格式。
//
// 这个包只有数据，不依赖其他包。
package protocol

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
)

var (
	// ErrBusy 表示会话正在运行一轮或修改配置。
	ErrBusy = errors.New("会话正忙")
	// ErrNotFound 表示会话不存在，或者这个连接没有打开它（包括已卸载、已失效）。
	ErrNotFound = errors.New("会话不存在")
	// ErrConflict 表示写入时发现别的进程已写入该会话；会话在本进程内失效，需要重新打开。
	ErrConflict = errors.New("会话已在别处更新，请重新打开")
	// ErrClosed 表示 Atlas 正在关闭。
	ErrClosed = errors.New("Atlas 正在关闭")
	// ErrNothingToCompact 表示上下文里没有可压缩的内容。
	ErrNothingToCompact = errors.New("没有可压缩的内容")
	// ErrTurnChanged 表示提交所针对的运行已停止受理用户消息。
	ErrTurnChanged = errors.New("该轮已结束或正在收尾")
	// ErrQueuedPromptChanged 表示队列项已被发送、删除或修改。
	ErrQueuedPromptChanged = errors.New("待发消息已变更或正在发送")
	// ErrUnsupported 表示当前 Agent 不支持该操作。
	ErrUnsupported = errors.New("当前 Agent 不支持该操作")
)

// Service 是 Atlas 对一个客户端连接开放的接口。
type Service interface {
	// NewSession 新建会话。会话先只在内存里，保存第一条用户消息时才写库；工作目录此后不变。
	NewSession(ctx context.Context, req NewSessionRequest) (NewSessionResponse, error)
	// OpenSession 加载会话并订阅它的更新，不回放历史；历史用 ListHistory 分页读取。
	OpenSession(ctx context.Context, req OpenSessionRequest) (OpenSessionResponse, error)
	// ListSessions 按更新时间倒序列出已保存的会话。
	ListSessions(ctx context.Context, req ListSessionsRequest) (ListSessionsResponse, error)
	// OrganizeSession 更新交互会话的整理信息，不改变更新时间。
	OrganizeSession(ctx context.Context, req OrganizeSessionRequest) error
	// DeleteSession 删除空闲的会话；会话不存在时不报错。
	DeleteSession(ctx context.Context, req DeleteSessionRequest) error
	// CloseSession 取消当前连接对该会话的订阅，不影响正在进行的一轮。会话没有订阅者且
	// 空闲且队列为空时卸载。
	CloseSession(ctx context.Context, req CloseSessionRequest) error
	// RenameSession 修改标题；空标题表示清除。
	RenameSession(ctx context.Context, req RenameSessionRequest) error
	// SendPrompt 发送一条用户消息。受理成功即返回，这一轮在会话内异步运行；停止原因与
	// 出错信息通过 RunStateUpdate 送达。单独发送 /compact 压缩上下文。消息中由空白或
	// 消息边界分隔的 /技能名 会在原文后附上技能全文。
	SendPrompt(ctx context.Context, req SendPromptRequest) (SendPromptResponse, error)
	UpdateQueuedPrompt(ctx context.Context, req UpdateQueuedPromptRequest) error
	DeleteQueuedPrompt(ctx context.Context, req DeleteQueuedPromptRequest) error
	ResumePromptQueue(ctx context.Context, req ResumePromptQueueRequest) error
	// CancelTurn 取消指定的一轮。该轮已结束或没有正在运行的一轮时不报错。
	CancelTurn(ctx context.Context, req CancelTurnRequest) error
	// SendSidePrompt 在会话的只读旁白中发送一条用户消息，与主会话并行运行且不写库。
	SendSidePrompt(ctx context.Context, req SendSidePromptRequest) (SendSidePromptResponse, error)
	// CancelSideTurn 取消指定的一轮旁白运行；已结束或未运行时不报错。
	CancelSideTurn(ctx context.Context, req CancelSideTurnRequest) error
	// ClearSideChat 取消在途旁白并清空会话内存中的旁白历史与上下文快照。
	ClearSideChat(ctx context.Context, req ClearSideChatRequest) error
	// StopSubagent 停止指定子代理当前运行轮；SubagentID 为空时停止该会话名下全部运行中子代理。
	StopSubagent(ctx context.Context, req StopSubagentRequest) error
	// FlushSubagentResults 解除暂缓自动唤醒并立即交付待处理的子代理回报。
	FlushSubagentResults(ctx context.Context, req FlushSubagentResultsRequest) error
	// SetConfigOption 更换模型或思考深度，保存后返回完整的配置项。
	SetConfigOption(
		ctx context.Context, req SetConfigOptionRequest,
	) (SetConfigOptionResponse, error)
	// ListHistory 返回一页历史，以更新的形式给出。
	ListHistory(ctx context.Context, req ListHistoryRequest) (ListHistoryResponse, error)
	// ListUserMessages 返回全部用户消息的摘要，供会话大纲。
	ListUserMessages(
		ctx context.Context, req ListUserMessagesRequest,
	) (ListUserMessagesResponse, error)
	// ListAgents 返回内置 Atlas 与已启用的外部 Agent 列表及状态。
	ListAgents(ctx context.Context, req ListAgentsRequest) (ListAgentsResponse, error)
	// ReconnectAgent 重新连接指定的外部 Agent。
	ReconnectAgent(ctx context.Context, req ReconnectAgentRequest) error
	// AuthenticateAgent 对指定的外部 Agent 执行鉴权方法。
	AuthenticateAgent(ctx context.Context, req AuthenticateAgentRequest) error
	// ReloadAgents 重新加载 ~/.atlas/agents.json 并增量更新外部 Agent 连接。
	ReloadAgents(ctx context.Context, req ReloadAgentsRequest) error
	// TestAgent 用给定命令临时执行一次 ACP initialize 探测，用于设置表单测试连接。
	TestAgent(ctx context.Context, req TestAgentRequest) (TestAgentResponse, error)
	// GetAgentQuota 查询指定外部 Agent 的订阅剩余额度；不支持时返回 ErrUnsupported。
	GetAgentQuota(ctx context.Context, req GetAgentQuotaRequest) (GetAgentQuotaResponse, error)
}

// Subscriber 接收核心推送的更新，每个连接一个。核心在自己的 goroutine 里同步调用它，
// 实现必须很快返回，不得在里面调用 Service。
type Subscriber interface {
	Receive(n Notification)
}

// SessionOrganizer 由路由层提供。核心在会话内串行提交整理操作和轮次变化，
// 即使发起连接已经断开，仍能记录该轮的结果。
type SessionOrganizer interface {
	SaveSessionOrganization(OrganizeSessionRequest) error
	RecordSessionRun(string, RunStateUpdate)
}

// SessionSubscriber 供路由层为内置后端的连接附带共享的整理信息存储。
type SessionSubscriber struct {
	Subscriber
	Organizer SessionOrganizer
}

// ---- 会话 ----

// SessionType 是会话的种类，建会话时定下，之后不变，决定它在哪里列出。
type SessionType string

const (
	SessionInteractive SessionType = "interactive" // 用户自己发起、在其中来回对话的会话
	SessionScheduled   SessionType = "scheduled"   // 定时任务触发的会话
	SessionSubagent    SessionType = "subagent"    // 归属父会话的异步后台子代理会话
)

type NewSessionRequest struct {
	Cwd string `json:"cwd"` // 绝对路径
	// AgentID 指定会话归属的外部 Agent；空字符串表示内置 Atlas。
	AgentID string `json:"agentId,omitempty"`
	// Type 缺省是 SessionInteractive。OwnerID 是会话的属主：SessionScheduled 的会话必须带，
	// 是定时任务的标识；普通会话没有属主。
	Type     SessionType `json:"type,omitempty"`
	OwnerID  string      `json:"ownerId,omitempty"`
	Model    string      `json:"model,omitempty"`    // 优先选用的模型引用
	Thinking string      `json:"thinking,omitempty"` // 优先选用的思考深度
}

type NewSessionResponse struct {
	SessionID     string         `json:"sessionId"`
	ConfigOptions []ConfigOption `json:"configOptions"`
	State         SessionState   `json:"state"`
}

type OpenSessionRequest struct {
	SessionID string `json:"sessionId"`
}

type OpenSessionResponse struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
	State         SessionState   `json:"state"`
	LastSeq       int64          `json:"lastSeq,omitzero"`
}

// SessionState 是打开会话时它的当前状态，随响应给出，之后由更新推进。
type SessionState struct {
	Epoch        uint64              `json:"epoch,omitzero"`
	AgentID      string              `json:"agentId,omitempty"`
	AgentName    string              `json:"agentName,omitempty"`
	AgentStatus  AgentStatus         `json:"agentStatus,omitempty"`
	AgentError   string              `json:"agentError,omitempty"`
	AgentStderr  string              `json:"agentStderr,omitempty"`
	Auth         *AuthChallenge      `json:"auth,omitempty"`
	Capabilities SessionCapabilities `json:"capabilities"`
	Cwd          string              `json:"cwd"`
	Title        string              `json:"title,omitempty"`
	Commands     []Command           `json:"commands,omitempty"`
	Diagnostics  []string            `json:"diagnostics,omitempty"`
	Usage        Usage               `json:"usage"`
	Run          RunStateUpdate      `json:"run"`
	Queue        PromptQueue         `json:"queue"`
	Plans        []PlanState         `json:"plans,omitempty"`
	SideChat     SideChatState       `json:"sideChat,omitzero"`
	Subagents    SubagentState       `json:"subagents,omitzero"`
}

// SideChatState 是会话内存中的旁白快照、水位与当前运行态，随 OpenSession / NewSession 返回。
// Updates 包含接口切片，不直接经 JSON 序列化，由远程适配层在 wire 结构中显式编解码。
type SideChatState struct {
	Gen     uint64         `json:"gen,omitzero"`
	Seq     uint64         `json:"seq,omitzero"`
	Updates []Update       `json:"-"`
	Run     RunStateUpdate `json:"run,omitzero"`
}

type ListSessionsRequest struct {
	Cwd string `json:"cwd,omitempty"`
	// Type 缺省是 SessionInteractive，只列这一种；OwnerID 不为空时只列这个属主的会话。
	Type    SessionType `json:"type,omitempty"`
	OwnerID string      `json:"ownerId,omitempty"`
	Cursor  string      `json:"cursor,omitempty"`
	All     bool        `json:"all,omitzero"` // 一次读取完整快照，与 Cursor 互斥
}

type ListSessionsResponse struct {
	Sessions   []SessionInfo `json:"sessions"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

type SessionInfo struct {
	SessionID    string              `json:"sessionId"`
	AgentID      string              `json:"agentId,omitempty"`
	AgentName    string              `json:"agentName,omitempty"`
	Capabilities SessionCapabilities `json:"capabilities"`
	Cwd          string              `json:"cwd"`
	Title        string              `json:"title,omitempty"`
	UpdatedAt    time.Time           `json:"updatedAt"`
	Running      bool                `json:"running,omitzero"`
	Pinned       bool                `json:"pinned,omitzero"`
	Archived     bool                `json:"archived,omitzero"`
	Group        string              `json:"group,omitempty"`
	Unread       bool                `json:"unread,omitzero"`
	Failed       bool                `json:"failed,omitzero"`
	ActivityID   string              `json:"activityId,omitempty"`
	ProjectKey   string              `json:"projectKey,omitempty"`
	ProjectName  string              `json:"projectName,omitempty"`
	ProjectCwd   string              `json:"projectCwd,omitempty"`
	Branch       string              `json:"branch,omitempty"`
	// Type 与 OwnerID 见 NewSessionRequest。
	Type    SessionType `json:"type"`
	OwnerID string      `json:"ownerId,omitempty"`
}

// OrganizeSessionRequest 仅修改指定字段。Group 为空串时移出组，ReadActivityID
// 仅在匹配最近一轮结果时清除未读标记。整组改名时省略 SessionID，Group 指定原组名，
// RenameGroupTo 指定新组名，空串表示解散。
type OrganizeSessionRequest struct {
	SessionID      string  `json:"sessionId,omitempty"`
	Pinned         *bool   `json:"pinned,omitzero"`
	Archived       *bool   `json:"archived,omitzero"`
	Group          *string `json:"group,omitzero"`
	ReadActivityID string  `json:"readActivityId,omitempty"`
	RenameGroupTo  *string `json:"renameGroupTo,omitzero"`
}

type DeleteSessionRequest struct {
	SessionID string `json:"sessionId"`
	// LocalOnly 为真时仅从本地列表移除外部会话，不向远端发起删除请求。
	LocalOnly bool `json:"localOnly,omitzero"`
}

type CloseSessionRequest struct {
	SessionID string `json:"sessionId"`
}

type RenameSessionRequest struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
}

// ---- 一轮 ----

// PromptDelivery 指定运行中提交的消息何时发送。零值只允许在空闲时发送。
type PromptDelivery string

const (
	PromptInTurn   PromptDelivery = "in_turn"
	PromptNextTurn PromptDelivery = "next_turn"
)

type SendPromptRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
	Delivery  PromptDelivery `json:"delivery,omitempty"`
	RunID     uint64         `json:"runId,omitzero"`
}

type SendPromptResponse struct{}

// QueuedPrompt 保留提交时的原始内容，发送成功前一直可在队列中查看。
type QueuedPrompt struct {
	ID       uint64         `json:"id"`
	Version  uint64         `json:"version"`
	Delivery PromptDelivery `json:"delivery"`
	Prompt   []ContentBlock `json:"prompt"`
	Sending  bool           `json:"sending,omitzero"`
}

// PromptQueue 是一个会话的待发队列快照，按预计发送顺序排列。
type PromptQueue struct {
	Version uint64         `json:"version"`
	Items   []QueuedPrompt `json:"items,omitempty"`
	Paused  bool           `json:"paused,omitzero"`
	Error   string         `json:"error,omitempty"`
}

type UpdateQueuedPromptRequest struct {
	SessionID string         `json:"sessionId"`
	ID        uint64         `json:"id"`
	Version   uint64         `json:"version"`
	Prompt    []ContentBlock `json:"prompt"`
}

type DeleteQueuedPromptRequest struct {
	SessionID string `json:"sessionId"`
	ID        uint64 `json:"id"`
	Version   uint64 `json:"version"`
}

type ResumePromptQueueRequest struct {
	SessionID string `json:"sessionId"`
}

// RunKind 区分能接收本轮消息的对话和手动压缩。
type RunKind string

const (
	RunConversation RunKind = "conversation"
	RunCompaction   RunKind = "compaction"
)

// StopReason 是一轮结束的原因。模型调用失败不是结束原因，由 RunStateUpdate 的 Error 给出。
type StopReason string

const (
	StopEndTurn         StopReason = "end_turn"
	StopMaxTokens       StopReason = "max_tokens"
	StopMaxTurnRequests StopReason = "max_turn_requests"
	StopCancelled       StopReason = "cancelled"
)

type CancelTurnRequest struct {
	SessionID string `json:"sessionId"`
	RunID     uint64 `json:"runId,omitzero"` // 省略时取消当前运行
}

// ---- 旁白 ----

type SendSidePromptRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
}

type SendSidePromptResponse struct {
	Run RunStateUpdate `json:"run,omitzero"`
}

type CancelSideTurnRequest struct {
	SessionID string `json:"sessionId"`
	RunID     uint64 `json:"runId,omitzero"` // 省略时取消当前旁白运行
}

type ClearSideChatRequest struct {
	SessionID string `json:"sessionId"`
}

// ---- 子代理 ----

// SubagentStatus 描述子代理会话的当前运行状态。
type SubagentStatus string

const (
	SubagentRunning     SubagentStatus = "running"
	SubagentCompleted   SubagentStatus = "completed"
	SubagentMaxRequests SubagentStatus = "max_requests"
	SubagentError       SubagentStatus = "error"
	SubagentStopped     SubagentStatus = "stopped"
)

// SubagentSummary 是父会话内单个子代理的实时摘要。
type SubagentSummary struct {
	SessionID     string         `json:"sessionId"`
	Title         string         `json:"title"`
	Status        SubagentStatus `json:"status"`
	Requests      int            `json:"requests,omitzero"`
	CurrentAction string         `json:"currentAction,omitempty"`
	StartedAt     time.Time      `json:"startedAt,omitzero"`
	UpdatedAt     time.Time      `json:"updatedAt,omitzero"`
	DurationMS    int64          `json:"durationMs,omitzero"`
	Error         string         `json:"error,omitempty"`
}

// MaxSubagentItems 限制快照与客户端列表中保留的已结束子代理上限（运行中子代理始终完整保留）。
const MaxSubagentItems = 50

// SubagentState 是父会话名下全部子代理与待投递回报的快照。
type SubagentState struct {
	Version        uint64            `json:"version,omitzero"`
	Items          []SubagentSummary `json:"items,omitempty"`
	PendingCount   int               `json:"pendingCount,omitzero"`
	AutoWakePaused bool              `json:"autoWakePaused,omitzero"`
}

// sortSubagentSummaries 按规范顺序排列子代理：运行中优先，其次按更新时间与标识倒序。
func sortSubagentSummaries(items []SubagentSummary) {
	slices.SortFunc(items, func(a, b SubagentSummary) int {
		aRun := a.Status == SubagentRunning
		bRun := b.Status == SubagentRunning
		if aRun != bRun {
			if aRun {
				return -1
			}
			return 1
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.SessionID, a.SessionID)
	})
}

// CapSubagentSummaries 保留全部运行中子代理与至多 MaxSubagentItems 条最近结束的子代理。
func CapSubagentSummaries(items []SubagentSummary) []SubagentSummary {
	sortSubagentSummaries(items)
	finished := 0
	out := items[:0]
	for _, item := range items {
		if item.Status != SubagentRunning {
			if finished >= MaxSubagentItems {
				continue
			}
			finished++
		}
		out = append(out, item)
	}
	return slices.Clip(out)
}

// ApplySnapshot 用 OpenSession / NewSession 返回的整份快照覆盖状态，拒绝更旧版本。
func (s SubagentState) ApplySnapshot(snap SubagentState) (SubagentState, bool) {
	if snap.Version != 0 && s.Version != 0 && snap.Version < s.Version {
		return s, false
	}
	snap.Items = CapSubagentSummaries(slices.Clone(snap.Items))
	return snap, true
}

// Apply 将增量 SubagentUpdate 合并到当前状态；版本更旧或重复时返回 false。
func (s SubagentState) Apply(u SubagentUpdate) (SubagentState, bool) {
	if u.Version != 0 && s.Version != 0 && u.Version <= s.Version {
		return s, false
	}
	items := slices.Clone(s.Items)
	if len(u.Removed) > 0 {
		items = slices.DeleteFunc(items, func(it SubagentSummary) bool {
			return slices.Contains(u.Removed, it.SessionID)
		})
	}
	for _, upd := range u.Items {
		if i := slices.IndexFunc(items, func(it SubagentSummary) bool {
			return it.SessionID == upd.SessionID
		}); i >= 0 {
			items[i] = upd
		} else {
			items = append(items, upd)
		}
	}
	items = CapSubagentSummaries(items)
	return SubagentState{
		Version:        cmp.Or(u.Version, s.Version),
		Items:          items,
		PendingCount:   u.PendingCount,
		AutoWakePaused: u.AutoWakePaused,
	}, true
}

type StopSubagentRequest struct {
	SessionID  string `json:"sessionId"`
	SubagentID string `json:"subagentId,omitempty"` // 为空时停止当前会话名下全部运行中子代理
}

type FlushSubagentResultsRequest struct {
	SessionID string `json:"sessionId"`
}

// ---- 配置项 ----

// 配置项的 ID、分类与控件类型。
const (
	ConfigModel    = "model"
	ConfigThinking = "thinking"

	ConfigCategoryMode         = "mode"
	ConfigCategoryModel        = "model"
	ConfigCategoryThoughtLevel = "thought_level"
	ConfigCategorySpeed        = "speed"
	ConfigCategoryModelConfig  = "model_config"

	ConfigTypeSelect  = "select"
	ConfigTypeBoolean = "boolean"
)

// ConfigOption 是一个下拉或开关式的配置项。
type ConfigOption struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Description  string        `json:"description,omitempty"`
	Category     string        `json:"category,omitempty"`
	Type         string        `json:"type,omitempty"` // 空或 select 表示下拉，boolean 表示开关
	CurrentValue string        `json:"currentValue"`
	BoolValue    bool          `json:"boolValue,omitzero"`
	Options      []ConfigValue `json:"options,omitempty"`
}

type ConfigValue struct {
	Value       string        `json:"value"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Group       string        `json:"group,omitempty"`
	Images      bool          `json:"images,omitzero"`    // 模型接受图片输入
	Thinking    []ConfigValue `json:"thinking,omitempty"` // 模型支持的思考深度选项
}

type SetConfigOptionRequest struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value,omitempty"`
	BoolValue *bool  `json:"boolValue,omitempty"`
	Thinking  string `json:"thinking,omitempty"` // ConfigID 为 model 时可选附带的思考深度
}

type SetConfigOptionResponse struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

// Command 是可用的斜杠命令。Input 不为空时命令带参数：补全后接着输入，否则选了就执行。
type Command struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Input       *CommandInput `json:"input,omitempty"`
}

type CommandInput struct {
	Hint string `json:"hint"`
}

// ---- 历史与大纲 ----

type ListHistoryRequest struct {
	SessionID string `json:"sessionId"`
	Before    int64  `json:"before,omitzero"` // 这个序号之前的；0 表示最新的一页
	Limit     int    `json:"limit"`
}

type ListHistoryResponse struct {
	Updates []Update `json:"updates"`
	Oldest  int64    `json:"oldest"` // 这一页最早一条的序号；没有记录时为 0
}

type ListUserMessagesRequest struct {
	SessionID string `json:"sessionId"`
	Before    int64  `json:"before"`
}

type ListUserMessagesResponse struct {
	Messages []UserMessageSummary `json:"messages"`
}

// UserMessageSummary 是会话大纲里的一条用户消息。
type UserMessageSummary struct {
	Seq    int64     `json:"seq"`
	Text   string    `json:"text"`            // 输入的文字，不含图片与技能全文
	Reply  string    `json:"reply,omitempty"` // 该轮最后一条非空助手回复的文字
	Images bool      `json:"images,omitzero"` // 带了图片
	At     time.Time `json:"at"`
}

// ---- 内容 ----

// 内容块的种类。
const (
	ContentText  = "text"
	ContentImage = "image"
)

// ContentBlock 是一块内容：文字或图片。
type ContentBlock struct {
	Type     string `json:"type"` // ContentText 或 ContentImage
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"` // 图片的 base64
	MimeType string `json:"mimeType,omitempty"`
}

// Text 是一块文字。
func Text(s string) ContentBlock { return ContentBlock{Type: ContentText, Text: s} }

// Image 是一块 base64 编码的图片。
func Image(data, mimeType string) ContentBlock {
	return ContentBlock{Type: ContentImage, Data: data, MimeType: mimeType}
}
