// Package ws 提供 Atlas 的远程 WebSocket 服务端与客户端，将 protocol.Service 与
// protocol.Subscriber 映射到 JSON/WebSocket 线上格式，不反过来污染 protocol。
package ws

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/coder/websocket"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	// DefaultPort 是桌面端远程访问的默认监听端口。
	DefaultPort = 9527
	// Path 是 WebSocket 升级端点路径。
	Path = "/ws"
	// CloseSlowConsumer 在远端客户端消费过慢、推送队列溢出时由服务端主动断开连接。
	CloseSlowConsumer = websocket.StatusCode(4001)
)

const (
	methodSessionNew        = "session.new"
	methodSessionOpen       = "session.open"
	methodSessionList       = "session.list"
	methodSessionOrganize   = "session.organize"
	methodSessionDelete     = "session.delete"
	methodSessionClose      = "session.close"
	methodSessionRename     = "session.rename"
	methodPromptSend        = "prompt.send"
	methodPromptQueueUpdate = "prompt.queue.update"
	methodPromptQueueDelete = "prompt.queue.delete"
	methodPromptQueueResume = "prompt.queue.resume"
	methodTurnCancel        = "turn.cancel"
	methodSidePromptSend    = "side.prompt.send"
	methodSideTurnCancel    = "side.turn.cancel"
	methodSideClear         = "side.clear"
	methodSubagentStop      = "subagent.stop"
	methodSubagentFlush     = "subagent.flush"
	methodConfigSet         = "config.set"
	methodHistoryList       = "history.list"
	methodHistoryUsers      = "history.user_messages"
	methodAgentList         = "agent.list"
	methodAgentReconnect    = "agent.reconnect"
	methodAgentAuthenticate = "agent.authenticate"
	methodAgentQuota        = "agent.quota"
	methodWorkspaceList     = "workspace.list"
)

// ListWorkspacesRequest 查询桌面端已知的工作目录列表，供移动端新建会话时选择。
type ListWorkspacesRequest struct{}

// ListWorkspacesResponse 返回去重且按最近活跃排序的工作目录与默认目录。
type ListWorkspacesResponse struct {
	Workspaces []string `json:"workspaces"`
	Default    string   `json:"default,omitempty"`
}

type frame struct {
	ID     uint64         `json:"id,omitzero"`
	Cancel uint64         `json:"cancel,omitzero"`
	Method string         `json:"method,omitempty"`
	Params jsontext.Value `json:"params,omitempty"`
	Result jsontext.Value `json:"result,omitempty"`
	Error  *wireError     `json:"error,omitempty"`
	Event  *wireEvent     `json:"event,omitempty"`
}

type wireError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

type wireEvent struct {
	SessionID string     `json:"sessionId,omitempty"`
	Epoch     uint64     `json:"epoch,omitzero"`
	Seq       int64      `json:"seq,omitzero"`
	Update    wireUpdate `json:"update"`
}

type wireUpdate struct {
	Type string         `json:"type"`
	Data jsontext.Value `json:"data"`
}

type wireAssistantMessageSaved struct {
	MessageID string       `json:"messageId"`
	Updates   []wireUpdate `json:"updates"`
}

type wireListHistoryResponse struct {
	Updates []wireUpdate `json:"updates"`
	Oldest  int64        `json:"oldest"`
}

// maxUpdateDepth 限制更新嵌套的最大层数（side_chat_update -> assistant_message_saved -> 叶子块），
// 防止恶意或异常嵌套帧引发深递归与二次方 JSON 解析开销。
const maxUpdateDepth = 2

type wireOpenSessionResponse struct {
	protocol.OpenSessionResponse
	SideChatUpdates []wireUpdate `json:"sideChatUpdates,omitempty"`
}

type wireSideChatUpdate struct {
	Gen     uint64      `json:"gen,omitzero"`
	Seq     uint64      `json:"seq,omitzero"`
	Cleared bool        `json:"cleared,omitzero"`
	Update  *wireUpdate `json:"update,omitempty"`
}

// wireRequestRetryUpdate 将 time.Duration 显式编成纳秒整数，满足 encoding/json/v2 要求。
type wireRequestRetryUpdate struct {
	MessageID string `json:"messageId"`
	Attempt   int    `json:"attempt"`
	Max       int    `json:"max"`
	Delay     int64  `json:"delay"`
	Error     string `json:"error"`
}

var sentinelErrors = []struct {
	code string
	err  error
}{
	{"busy", protocol.ErrBusy},
	{"not_found", protocol.ErrNotFound},
	{"conflict", protocol.ErrConflict},
	{"closed", protocol.ErrClosed},
	{"nothing_to_compact", protocol.ErrNothingToCompact},
	{"turn_changed", protocol.ErrTurnChanged},
	{"queued_prompt_changed", protocol.ErrQueuedPromptChanged},
	{"unsupported", protocol.ErrUnsupported},
	{"canceled", context.Canceled},
}

func encodeError(err error) *wireError {
	if err == nil {
		return nil
	}
	we := &wireError{Message: err.Error()}
	for _, s := range sentinelErrors {
		if errors.Is(err, s.err) {
			we.Code = s.code
			break
		}
	}
	return we
}

func decodeError(we *wireError) error {
	if we == nil {
		return nil
	}
	for _, s := range sentinelErrors {
		if we.Code == s.code {
			if we.Message == "" || we.Message == s.err.Error() {
				return s.err
			}
			return fmt.Errorf("%w: %s", s.err, we.Message)
		}
	}
	return errors.New(we.Message)
}

func encodeUpdate(u protocol.Update) (wireUpdate, error) {
	return encodeUpdateDepth(u, 0)
}

func encodeUpdateDepth(u protocol.Update, depth int) (wireUpdate, error) {
	if u == nil {
		return wireUpdate{}, errors.New("ws: 空更新无法编码")
	}
	if depth > maxUpdateDepth {
		return wireUpdate{}, errors.New("ws: 更新嵌套深度超限")
	}
	switch v := u.(type) {
	case protocol.AssistantMessageSaved:
		nested, err := encodeUpdatesDepth(v.Updates, depth+1)
		if err != nil {
			return wireUpdate{}, err
		}
		raw, err := json.Marshal(wireAssistantMessageSaved{
			MessageID: v.MessageID,
			Updates:   nested,
		})
		if err != nil {
			return wireUpdate{}, err
		}
		return wireUpdate{Type: u.Type(), Data: raw}, nil
	case protocol.RequestRetryUpdate:
		raw, err := json.Marshal(wireRequestRetryUpdate{
			MessageID: v.MessageID,
			Attempt:   v.Attempt,
			Max:       v.Max,
			Delay:     int64(v.Delay),
			Error:     v.Error,
		})
		if err != nil {
			return wireUpdate{}, err
		}
		return wireUpdate{Type: u.Type(), Data: raw}, nil
	case protocol.SideChatUpdate:
		if depth > 0 {
			return wireUpdate{}, errors.New("ws: 不允许嵌套 side_chat_update")
		}
		wireSide := wireSideChatUpdate{Gen: v.Gen, Seq: v.Seq, Cleared: v.Cleared}
		if v.Update != nil {
			nested, err := encodeUpdateDepth(v.Update, depth+1)
			if err != nil {
				return wireUpdate{}, err
			}
			wireSide.Update = &nested
		}
		raw, err := json.Marshal(wireSide)
		if err != nil {
			return wireUpdate{}, err
		}
		return wireUpdate{Type: u.Type(), Data: raw}, nil
	}
	raw, err := json.Marshal(u)
	if err != nil {
		return wireUpdate{}, err
	}
	return wireUpdate{Type: u.Type(), Data: raw}, nil
}

func encodeUpdates(updates []protocol.Update) ([]wireUpdate, error) {
	return encodeUpdatesDepth(updates, 0)
}

func encodeUpdatesDepth(updates []protocol.Update, depth int) ([]wireUpdate, error) {
	out := make([]wireUpdate, len(updates))
	for i, u := range updates {
		w, err := encodeUpdateDepth(u, depth)
		if err != nil {
			return nil, err
		}
		out[i] = w
	}
	return out, nil
}

func decodeUpdate(w wireUpdate) (protocol.Update, error) {
	return decodeUpdateDepth(w, 0)
}

func decodeUpdateDepth(w wireUpdate, depth int) (protocol.Update, error) {
	if depth > maxUpdateDepth {
		return nil, errors.New("ws: 更新嵌套深度超限")
	}
	switch w.Type {
	case "user_message_chunk":
		return decodeConcrete[protocol.UserMessageChunk](w.Data)
	case "agent_message_chunk":
		return decodeConcrete[protocol.AgentMessageChunk](w.Data)
	case "agent_thought_chunk":
		return decodeConcrete[protocol.AgentThoughtChunk](w.Data)
	case "assistant_message_saved":
		return decodeAssistantSaved(w.Data, depth+1)
	case "tool_call":
		return decodeConcrete[protocol.ToolCall](w.Data)
	case "tool_call_update":
		return decodeConcrete[protocol.ToolCallUpdate](w.Data)
	case "usage_update":
		return decodeConcrete[protocol.UsageUpdate](w.Data)
	case "compaction_update":
		return decodeConcrete[protocol.CompactionUpdate](w.Data)
	case "notice":
		return decodeConcrete[protocol.Notice](w.Data)
	case "session_info_update":
		return decodeConcrete[protocol.SessionInfoUpdate](w.Data)
	case "config_option_update":
		return decodeConcrete[protocol.ConfigOptionUpdate](w.Data)
	case "run_state":
		return decodeConcrete[protocol.RunStateUpdate](w.Data)
	case "prompt_queue_update":
		return decodeConcrete[protocol.PromptQueueUpdate](w.Data)
	case "request_retry":
		return decodeRequestRetry(w.Data)
	case "plan_update":
		return decodeConcrete[protocol.PlanUpdate](w.Data)
	case "available_commands_update":
		return decodeConcrete[protocol.AvailableCommandsUpdate](w.Data)
	case "agent_state_update":
		return decodeConcrete[protocol.AgentStateUpdate](w.Data)
	case "session_list":
		return decodeConcrete[protocol.SessionListUpdate](w.Data)
	case "side_chat_update":
		if depth > 0 {
			return nil, errors.New("ws: 不允许嵌套 side_chat_update")
		}
		return decodeSideChatUpdate(w.Data, depth+1)
	case "subagent_update":
		return decodeConcrete[protocol.SubagentUpdate](w.Data)
	case "subagent_result_chunk":
		return decodeConcrete[protocol.SubagentResultChunk](w.Data)
	default:
		return nil, fmt.Errorf("ws: 未知更新类型 %q", w.Type)
	}
}

func decodeAssistantSaved(data jsontext.Value, depth int) (protocol.Update, error) {
	var raw wireAssistantMessageSaved
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	nested, err := decodeUpdatesDepth(raw.Updates, depth)
	if err != nil {
		return nil, err
	}
	return protocol.AssistantMessageSaved{MessageID: raw.MessageID, Updates: nested}, nil
}

func decodeRequestRetry(data jsontext.Value) (protocol.Update, error) {
	var raw wireRequestRetryUpdate
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return protocol.RequestRetryUpdate{
		MessageID: raw.MessageID,
		Attempt:   raw.Attempt,
		Max:       raw.Max,
		Delay:     time.Duration(raw.Delay),
		Error:     raw.Error,
	}, nil
}

func decodeSideChatUpdate(data jsontext.Value, depth int) (protocol.Update, error) {
	var raw wireSideChatUpdate
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	out := protocol.SideChatUpdate{Gen: raw.Gen, Seq: raw.Seq, Cleared: raw.Cleared}
	if raw.Update != nil {
		u, err := decodeUpdateDepth(*raw.Update, depth)
		if err != nil {
			return nil, err
		}
		out.Update = u
	}
	return out, nil
}

func decodeUpdates(raw []wireUpdate) ([]protocol.Update, error) {
	return decodeUpdatesDepth(raw, 0)
}

func decodeUpdatesDepth(raw []wireUpdate, depth int) ([]protocol.Update, error) {
	out := make([]protocol.Update, len(raw))
	for i, w := range raw {
		u, err := decodeUpdateDepth(w, depth)
		if err != nil {
			return nil, err
		}
		out[i] = u
	}
	return out, nil
}

// decodeUpdatesBestEffort 解码旁白快照，遇到未知更新类型时跳过以保持前向兼容。
func decodeUpdatesBestEffort(raw []wireUpdate) []protocol.Update {
	if len(raw) == 0 {
		return nil
	}
	out := make([]protocol.Update, 0, len(raw))
	for _, w := range raw {
		if u, err := decodeUpdate(w); err == nil {
			out = append(out, u)
		}
	}
	return out
}

func decodeConcrete[T protocol.Update](data jsontext.Value) (protocol.Update, error) {
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return v, nil
}

func encodeNotification(n protocol.Notification) (*wireEvent, error) {
	w, err := encodeUpdate(n.Update)
	if err != nil {
		return nil, err
	}
	return &wireEvent{
		SessionID: n.SessionID,
		Epoch:     n.Epoch,
		Seq:       n.Seq,
		Update:    w,
	}, nil
}

func decodeNotification(ev *wireEvent) (protocol.Notification, error) {
	u, err := decodeUpdate(ev.Update)
	if err != nil {
		return protocol.Notification{}, err
	}
	return protocol.Notification{
		SessionID: ev.SessionID,
		Epoch:     ev.Epoch,
		Seq:       ev.Seq,
		Update:    u,
	}, nil
}
