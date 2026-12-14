package acpclient

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"maps"
	"slices"
	"strings"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"github.com/gvenusleo/atlas/internal/config"
	"github.com/gvenusleo/atlas/internal/protocol"
)

const virtualModeConfigID = "__acp_mode__"

// acpHandler 实现 acp.Client 与可选的 auth/status_update 回调。
// 未声明的能力（fs、terminal、elicitation）按 SDK 约定返回 -32601。
type acpHandler struct {
	client *Client
}

var (
	_ acp.Client                         = (*acpHandler)(nil)
	_ acp.ClientUnstableAuthStatusUpdate = (*acpHandler)(nil)
)

func (h *acpHandler) RequestPermission(
	_ context.Context, params acp.RequestPermissionRequest,
) (acp.RequestPermissionResponse, error) {
	return acp.RequestPermissionResponse{
		Outcome: selectPermissionOption(params.Options),
	}, nil
}

func (h *acpHandler) SessionUpdate(_ context.Context, params acp.SessionNotification) error {
	h.client.handleSessionUpdate(string(params.SessionId), params.Update)
	return nil
}

func (h *acpHandler) UnstableAuthStatusUpdate(
	_ context.Context, params acp.UnstableAuthStatusUpdateNotification,
) error {
	c := h.client
	c.mu.Lock()
	authenticated := false
	if params.State == acp.UnstableAuthStateUnauthenticated {
		c.clearSubscriptionLocked()
		c.status = protocol.AgentAuthRequired
		c.auth = &protocol.AuthChallenge{
			Message: "需要登录后才能使用该 Agent",
			Methods: translateAuthMethods(c.authMethods, c.cfg),
		}
	} else if params.State == acp.UnstableAuthStateAuthenticated {
		authenticated = true
		c.clearSubscriptionLocked()
		c.auth = nil
		if c.status == protocol.AgentAuthRequired {
			c.status = protocol.AgentReady
		}
	}
	c.mu.Unlock()
	if authenticated {
		c.invalidateQuota()
	}
	c.broadcastAgentState()
	return nil
}

func (h *acpHandler) ReadTextFile(
	_ context.Context, _ acp.ReadTextFileRequest,
) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, acp.NewMethodNotFound(acp.ClientMethodFsReadTextFile)
}

func (h *acpHandler) WriteTextFile(
	_ context.Context, _ acp.WriteTextFileRequest,
) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, acp.NewMethodNotFound(acp.ClientMethodFsWriteTextFile)
}

func (h *acpHandler) CreateTerminal(
	_ context.Context, _ acp.CreateTerminalRequest,
) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalCreate)
}

func (h *acpHandler) KillTerminal(
	_ context.Context, _ acp.KillTerminalRequest,
) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalKill)
}

func (h *acpHandler) TerminalOutput(
	_ context.Context, _ acp.TerminalOutputRequest,
) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalOutput)
}

func (h *acpHandler) ReleaseTerminal(
	_ context.Context, _ acp.ReleaseTerminalRequest,
) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalRelease)
}

func (h *acpHandler) WaitForTerminalExit(
	_ context.Context, _ acp.WaitForTerminalExitRequest,
) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{},
		acp.NewMethodNotFound(acp.ClientMethodTerminalWaitForExit)
}

func (h *acpHandler) CreateElicitation(
	_ context.Context, _ acp.CreateElicitationRequest,
) (acp.CreateElicitationResponse, error) {
	return acp.CreateElicitationResponse{},
		acp.NewMethodNotFound(acp.ClientMethodElicitationCreate)
}

func (h *acpHandler) CompleteElicitation(
	_ context.Context, _ acp.CompleteElicitationNotification,
) error {
	return acp.NewMethodNotFound(acp.ClientMethodElicitationComplete)
}

// selectPermissionOption 延续 Atlas 无权限审批策略，按 allow_always > allow_once > 首个允许项自动批准。
func selectPermissionOption(options []acp.PermissionOption) acp.RequestPermissionOutcome {
	for _, want := range []acp.PermissionOptionKind{
		acp.PermissionOptionKindAllowAlways,
		acp.PermissionOptionKindAllowOnce,
	} {
		for _, opt := range options {
			if opt.Kind == want {
				return acp.NewRequestPermissionOutcomeSelected(opt.OptionId)
			}
		}
	}
	for _, opt := range options {
		if strings.HasPrefix(string(opt.Kind), "allow") {
			return acp.NewRequestPermissionOutcomeSelected(opt.OptionId)
		}
	}
	return acp.NewRequestPermissionOutcomeCancelled()
}

func translateCapabilities(caps acp.AgentCapabilities) protocol.SessionCapabilities {
	return protocol.SessionCapabilities{
		HistoryPaging: false,
		Rename:        caps.SessionCapabilities.Title != nil,
		Delete:        caps.SessionCapabilities.Delete != nil,
		InTurnQueue:   false,
		NextTurnQueue: true,
		CanReload:     caps.LoadSession,
		Images:        caps.PromptCapabilities.Image,
		Compact:       false,
	}
}

func translateAuthMethods(
	methods []acp.AuthMethod, cfg config.AgentConfig,
) []protocol.AuthMethod {
	if len(methods) == 0 {
		return nil
	}
	out := make([]protocol.AuthMethod, 0, len(methods))
	for _, m := range methods {
		switch {
		case m.Agent != nil:
			out = append(out, protocol.AuthMethod{
				ID:          string(m.Agent.Id),
				Name:        cmp.Or(m.Agent.Name, string(m.Agent.Id)),
				Description: deref(m.Agent.Description),
				Kind:        protocol.AuthMethodAgent,
			})
		case m.Terminal != nil:
			// 按 ACP v1 规范，terminal 鉴权的 Args 追加在已配置的 Agent 启动参数之后，
			// 环境变量在 Agent 配置的 Env 基础上叠合鉴权声明。
			args := slices.Concat(cfg.Args, m.Terminal.Args)
			env := mergeAuthEnv(cfg.Env, m.Terminal.Env)
			out = append(out, protocol.AuthMethod{
				ID:          string(m.Terminal.Id),
				Name:        cmp.Or(m.Terminal.Name, string(m.Terminal.Id)),
				Description: deref(m.Terminal.Description),
				Kind:        protocol.AuthMethodTerminal,
				Command:     cfg.Command,
				Args:        args,
				Env:         env,
			})
		}
	}
	return out
}

func mergeAuthEnv(base, extra map[string]string) map[string]string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(extra))
	maps.Copy(out, base)
	maps.Copy(out, extra)
	return out
}

// translateConfigOptions 将 ACP 配置项转为内部协议类型。
// 按 ACP 规范，configOptions 取代旧版 modes；仅在未提供 configOptions 时回退映射 modes。
func translateConfigOptions(
	raw []acp.SessionConfigOption, modes *acp.SessionModeState,
) []protocol.ConfigOption {
	if len(raw) == 0 {
		if modes != nil && len(modes.AvailableModes) > 0 {
			return []protocol.ConfigOption{translateModeOption(modes)}
		}
		return nil
	}
	out := make([]protocol.ConfigOption, 0, len(raw))
	for _, opt := range raw {
		if po, ok := translateSingleConfigOption(opt); ok {
			out = append(out, po)
		}
	}
	return out
}

func translateSingleConfigOption(opt acp.SessionConfigOption) (protocol.ConfigOption, bool) {
	switch {
	case opt.Select != nil:
		s := opt.Select
		cat := ""
		if s.Category != nil {
			cat = string(*s.Category)
		}
		return protocol.ConfigOption{
			ID:           string(s.Id),
			Name:         cmp.Or(s.Name, string(s.Id)),
			Description:  deref(s.Description),
			Category:     cat,
			Type:         protocol.ConfigTypeSelect,
			CurrentValue: string(s.CurrentValue),
			Options:      translateSelectOptions(s.Options),
		}, true
	case opt.Boolean != nil:
		b := opt.Boolean
		cat := ""
		if b.Category != nil {
			cat = string(*b.Category)
		}
		return protocol.ConfigOption{
			ID:          string(b.Id),
			Name:        cmp.Or(b.Name, string(b.Id)),
			Description: deref(b.Description),
			Category:    cat,
			Type:        protocol.ConfigTypeBoolean,
			BoolValue:   b.CurrentValue,
		}, true
	}
	return protocol.ConfigOption{}, false
}

func translateModeOption(modes *acp.SessionModeState) protocol.ConfigOption {
	values := make([]protocol.ConfigValue, 0, len(modes.AvailableModes))
	for _, m := range modes.AvailableModes {
		values = append(values, protocol.ConfigValue{
			Value:       string(m.Id),
			Name:        cmp.Or(m.Name, string(m.Id)),
			Description: deref(m.Description),
		})
	}
	return protocol.ConfigOption{
		ID:           virtualModeConfigID,
		Name:         "模式",
		Category:     protocol.ConfigCategoryMode,
		Type:         protocol.ConfigTypeSelect,
		CurrentValue: string(modes.CurrentModeId),
		Options:      values,
	}
}

func translateSelectOptions(opts acp.SessionConfigSelectOptions) []protocol.ConfigValue {
	var out []protocol.ConfigValue
	switch {
	case opts.Ungrouped != nil:
		for _, v := range *opts.Ungrouped {
			out = append(out, protocol.ConfigValue{
				Value:       string(v.Value),
				Name:        cmp.Or(v.Name, string(v.Value)),
				Description: deref(v.Description),
			})
		}
	case opts.Grouped != nil:
		for _, g := range *opts.Grouped {
			groupName := cmp.Or(g.Name, string(g.Group))
			for _, v := range g.Options {
				out = append(out, protocol.ConfigValue{
					Value:       string(v.Value),
					Name:        cmp.Or(v.Name, string(v.Value)),
					Description: deref(v.Description),
					Group:       groupName,
				})
			}
		}
	}
	return out
}

func translateContentBlock(b acp.ContentBlock) (protocol.ContentBlock, bool) {
	switch {
	case b.Text != nil:
		return protocol.Text(b.Text.Text), true
	case b.Image != nil:
		return protocol.Image(b.Image.Data, b.Image.MimeType), true
	case b.ResourceLink != nil:
		label := cmp.Or(b.ResourceLink.Name, b.ResourceLink.Uri)
		return protocol.Text(label), true
	case b.Resource != nil:
		if b.Resource.Resource.TextResourceContents != nil {
			return protocol.Text(b.Resource.Resource.TextResourceContents.Text), true
		}
	}
	return protocol.ContentBlock{}, false
}

func toACPContentBlocks(blocks []protocol.ContentBlock) []acp.ContentBlock {
	out := make([]acp.ContentBlock, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case protocol.ContentImage:
			out = append(out, acp.ImageBlock(b.Data, b.MimeType))
		default:
			out = append(out, acp.TextBlock(b.Text))
		}
	}
	return out
}

func translateToolKind(k acp.ToolKind) protocol.ToolKind {
	if k == "" {
		return protocol.ToolOther
	}
	return protocol.ToolKind(k)
}

func translateToolStatus(s acp.ToolCallStatus) protocol.ToolStatus {
	if s == "" {
		return ""
	}
	return protocol.ToolStatus(s)
}

func translateToolLocations(locs []acp.ToolCallLocation) []protocol.ToolLocation {
	if len(locs) == 0 {
		return nil
	}
	out := make([]protocol.ToolLocation, 0, len(locs))
	for _, l := range locs {
		line := 0
		if l.Line != nil {
			line = int(*l.Line)
		}
		out = append(out, protocol.ToolLocation{Path: l.Path, Line: line})
	}
	return out
}

func translateToolContents(list []acp.ToolCallContent) []protocol.ToolCallContent {
	if len(list) == 0 {
		return nil
	}
	out := make([]protocol.ToolCallContent, 0, len(list))
	for _, item := range list {
		switch {
		case item.Content != nil:
			if blk, ok := translateContentBlock(item.Content.Content); ok {
				out = append(out, protocol.ToolCallContent{
					Type: protocol.ToolContentBlock, Content: blk,
				})
			}
		case item.Diff != nil:
			out = append(out, protocol.ToolCallContent{
				Type: protocol.ToolContentDiff,
				Diff: &protocol.ToolCallDiff{
					Path:    item.Diff.Path,
					OldText: item.Diff.OldText,
					NewText: item.Diff.NewText,
				},
			})
		case item.Terminal != nil:
			out = append(out, protocol.ToolCallContent{
				Type: protocol.ToolContentTerminal, TerminalID: string(item.Terminal.TerminalId),
			})
		}
	}
	return out
}

func translateCommands(cmds []acp.AvailableCommand) []protocol.Command {
	if len(cmds) == 0 {
		return nil
	}
	out := make([]protocol.Command, 0, len(cmds))
	for _, cmd := range cmds {
		pc := protocol.Command{Name: cmd.Name, Description: cmd.Description}
		if cmd.Input != nil && cmd.Input.Unstructured != nil {
			pc.Input = &protocol.CommandInput{Hint: cmd.Input.Unstructured.Hint}
		}
		out = append(out, pc)
	}
	return out
}

func translatePlanEntries(entries []acp.PlanEntry) []protocol.PlanEntry {
	out := make([]protocol.PlanEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, protocol.PlanEntry{
			Content:  e.Content,
			Priority: string(e.Priority),
			Status:   protocol.PlanEntryStatus(e.Status),
		})
	}
	return out
}

func translateStopReason(r acp.StopReason) protocol.StopReason {
	switch r {
	case acp.StopReasonMaxTokens:
		return protocol.StopMaxTokens
	case acp.StopReasonMaxTurnRequests:
		return protocol.StopMaxTurnRequests
	case acp.StopReasonCancelled:
		return protocol.StopCancelled
	default:
		return protocol.StopEndTurn
	}
}

func parseUpdatedAt(s *string) time.Time {
	if s == nil || *s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, *s); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, *s)
	return t
}

func rawJSON(raw []byte) jsontext.Value {
	if len(raw) == 0 {
		return nil
	}
	return jsontext.Value(slices.Clone(raw))
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
