package acpclient

import (
	"bytes"
	"context"
	stdjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"

	acp "github.com/coder/acp-go-sdk"
)

const (
	agentMethodQuotaStatus        = "quota/status"
	clientMethodQuotaStatusUpdate = "quota/status_update"
)

type acpInitResponse struct {
	acp.InitializeResponse
	QuotaCap bool
}

type acpQuotaStatus struct {
	Pools []acpQuotaPool `json:"pools"`
}

type acpQuotaPool struct {
	PoolID string          `json:"poolId"`
	Label  string          `json:"label"`
	State  string          `json:"state"`
	Meters []acpQuotaMeter `json:"meters"`
}

type acpQuotaMeter struct {
	MeterID     string   `json:"meterId"`
	Label       string   `json:"label"`
	UsedPercent *float64 `json:"usedPercent"`
	Used        *float64 `json:"used"`
	Limit       *float64 `json:"limit"`
	Remaining   *float64 `json:"remaining"`
	Unit        string   `json:"unit"`
	Window      string   `json:"window"`
	ResetsAt    string   `json:"resetsAt"`
	Status      string   `json:"status"`
}

// acpConn 基于 coder/acp-go-sdk 导出的 Connection 与 SendRequest 封装客户端连接，
// 在保持标准 ACP v1 类型与语义的同时补齐 SDK 尚未生成的 quota/status 与 quota/status_update 支持。
type acpConn struct {
	conn   *acp.Connection
	client *Client
}

func newACPConn(client *Client, peerInput io.Writer, peerOutput io.Reader) *acpConn {
	ac := &acpConn{client: client}
	ac.conn = acp.NewConnection(ac.handle, peerInput, peerOutput)
	return ac
}

func (c *acpConn) Done() <-chan struct{} {
	return c.conn.Done()
}

func (c *acpConn) handle(
	_ context.Context, method string, params stdjson.RawMessage,
) (any, *acp.RequestError) {
	switch method {
	case acp.ClientMethodSessionRequestPermission:
		var p acp.RequestPermissionRequest
		if reqErr := decodeACPParams(params, &p); reqErr != nil {
			return nil, reqErr
		}
		return acp.RequestPermissionResponse{
			Outcome: selectPermissionOption(p.Options),
		}, nil
	case acp.ClientMethodSessionUpdate:
		var p acp.SessionNotification
		if reqErr := decodeACPParams(params, &p); reqErr != nil {
			return nil, reqErr
		}
		c.client.handleSessionUpdate(string(p.SessionId), p.Update)
		return nil, nil
	case acp.ClientMethodAuthStatusUpdate:
		var p acp.UnstableAuthStatusUpdateNotification
		if reqErr := decodeACPParams(params, &p); reqErr != nil {
			return nil, reqErr
		}
		c.client.handleAuthStatusUpdate(c, p)
		return nil, nil
	case clientMethodQuotaStatusUpdate:
		var p acpQuotaStatus
		if reqErr := decodeACPParams(params, &p); reqErr != nil {
			return nil, reqErr
		}
		c.client.handleQuotaStatusUpdate(c, p)
		return nil, nil
	default:
		// 未声明的客户端能力（fs、terminal、elicitation 等）统一按规范返回 -32601。
		return nil, acp.NewMethodNotFound(method)
	}
}

func decodeACPParams[T any](params stdjson.RawMessage, dst *T) *acp.RequestError {
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return acp.NewInvalidParams(map[string]any{"error": "params must be a JSON object"})
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return acp.NewInvalidParams(map[string]any{"error": err.Error()})
	}
	if v, ok := any(dst).(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			return acp.NewInvalidParams(map[string]any{"error": err.Error()})
		}
	}
	return nil
}

func (c *acpConn) Initialize(
	ctx context.Context, params acp.InitializeRequest,
) (acpInitResponse, error) {
	raw, err := acp.SendRequest[stdjson.RawMessage](
		c.conn, ctx, acp.AgentMethodInitialize, params,
	)
	if err != nil {
		return acpInitResponse{}, err
	}
	var resp acp.InitializeResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return acpInitResponse{}, acp.NewInternalError(map[string]any{"error": err.Error()})
	}
	var probe struct {
		AgentCapabilities struct {
			Quota jsontext.Value `json:"quota"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(raw, &probe)
	quotaRaw := bytes.TrimSpace(probe.AgentCapabilities.Quota)
	hasQuota := len(quotaRaw) > 0 && jsontext.Value(quotaRaw).Kind() == '{'
	return acpInitResponse{
		InitializeResponse: resp,
		QuotaCap:           hasQuota,
	}, nil
}

func (c *acpConn) UnstableAuthStatus(
	ctx context.Context, params acp.UnstableAuthStatusRequest,
) (acp.UnstableAuthStatusResponse, error) {
	return acp.SendRequest[acp.UnstableAuthStatusResponse](
		c.conn, ctx, acp.AgentMethodAuthStatus, params,
	)
}

func (c *acpConn) Authenticate(
	ctx context.Context, params acp.AuthenticateRequest,
) (acp.AuthenticateResponse, error) {
	return acp.SendRequest[acp.AuthenticateResponse](
		c.conn, ctx, acp.AgentMethodAuthenticate, params,
	)
}

func (c *acpConn) QuotaStatus(ctx context.Context) (acpQuotaStatus, error) {
	raw, err := acp.SendRequest[stdjson.RawMessage](
		c.conn, ctx, agentMethodQuotaStatus, struct{}{},
	)
	if err != nil {
		return acpQuotaStatus{}, err
	}
	var status acpQuotaStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		return acpQuotaStatus{}, acp.NewInternalError(map[string]any{"error": err.Error()})
	}
	return status, nil
}

func (c *acpConn) NewSession(
	ctx context.Context, params acp.NewSessionRequest,
) (acp.NewSessionResponse, error) {
	return acp.SendRequest[acp.NewSessionResponse](
		c.conn, ctx, acp.AgentMethodSessionNew, params,
	)
}

func (c *acpConn) LoadSession(
	ctx context.Context, params acp.LoadSessionRequest,
) (acp.LoadSessionResponse, error) {
	return acp.SendRequest[acp.LoadSessionResponse](
		c.conn, ctx, acp.AgentMethodSessionLoad, params,
	)
}

func (c *acpConn) ResumeSession(
	ctx context.Context, params acp.ResumeSessionRequest,
) (acp.ResumeSessionResponse, error) {
	return acp.SendRequest[acp.ResumeSessionResponse](
		c.conn, ctx, acp.AgentMethodSessionResume, params,
	)
}

func (c *acpConn) ListSessions(
	ctx context.Context, params acp.ListSessionsRequest,
) (acp.ListSessionsResponse, error) {
	return acp.SendRequest[acp.ListSessionsResponse](
		c.conn, ctx, acp.AgentMethodSessionList, params,
	)
}

func (c *acpConn) CloseSession(
	ctx context.Context, params acp.CloseSessionRequest,
) (acp.CloseSessionResponse, error) {
	return acp.SendRequest[acp.CloseSessionResponse](
		c.conn, ctx, acp.AgentMethodSessionClose, params,
	)
}

func (c *acpConn) DeleteSession(
	ctx context.Context, params acp.DeleteSessionRequest,
) (acp.DeleteSessionResponse, error) {
	return acp.SendRequest[acp.DeleteSessionResponse](
		c.conn, ctx, acp.AgentMethodSessionDelete, params,
	)
}

func (c *acpConn) UnstableSetSessionTitle(
	ctx context.Context, params acp.UnstableSetSessionTitleRequest,
) (acp.UnstableSetSessionTitleResponse, error) {
	return acp.SendRequest[acp.UnstableSetSessionTitleResponse](
		c.conn, ctx, acp.AgentMethodSessionSetTitle, params,
	)
}

func (c *acpConn) SetSessionConfigOption(
	ctx context.Context, params acp.SetSessionConfigOptionRequest,
) (acp.SetSessionConfigOptionResponse, error) {
	return acp.SendRequest[acp.SetSessionConfigOptionResponse](
		c.conn, ctx, acp.AgentMethodSessionSetConfigOption, params,
	)
}

func (c *acpConn) SetSessionMode(
	ctx context.Context, params acp.SetSessionModeRequest,
) (acp.SetSessionModeResponse, error) {
	return acp.SendRequest[acp.SetSessionModeResponse](
		c.conn, ctx, acp.AgentMethodSessionSetMode, params,
	)
}

func (c *acpConn) Cancel(ctx context.Context, params acp.CancelNotification) error {
	return c.conn.SendNotification(ctx, acp.AgentMethodSessionCancel, params)
}

func (c *acpConn) Prompt(
	ctx context.Context, params acp.PromptRequest,
) (acp.PromptResponse, error) {
	resp, err := acp.SendRequest[acp.PromptResponse](
		c.conn, ctx, acp.AgentMethodSessionPrompt, params,
	)
	if err != nil && ctx.Err() != nil {
		_ = c.Cancel(context.Background(), acp.CancelNotification{SessionId: params.SessionId})
	}
	return resp, err
}
