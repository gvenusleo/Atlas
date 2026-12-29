package llm

import (
	"crypto/tls"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	anthshared "github.com/anthropics/anthropic-sdk-go/shared"
	"github.com/openai/openai-go/v3"
	openaisse "github.com/openai/openai-go/v3/packages/ssestream"

	"github.com/gvenusleo/atlas/internal/agent"
)

// overflowText 匹配兼容各家 API 的“上下文超限”错误文字：错误码因厂商而异，文字更通用。
var overflowText = regexp.MustCompile(`(?i)context[_ ]length|context window|maximum context|` +
	`(prompt|input) is too long|request_too_large`)

// quotaText 匹配账户余额或配额用尽错误，即使伴随 429 状态码也不应重试。
var quotaText = regexp.MustCompile(`(?i)insufficient[_ ]quota`)

// retryableText 匹配网关或流内错误帧将限流与上游暂态故障包装进消息的情形（如 429 Too Many Requests）。
var retryableText = regexp.MustCompile(
	`(?i)\b(429|502|503|504|529)\b|too[_ ]many[_ ]requests|rate[_ ]limit|overloaded`,
)

// failure 构造不含内容的失败消息。
func failure(
	model string, stop agent.StopReason, detail string, kind agent.ErrorKind,
) agent.AssistantMessage {
	return agent.AssistantMessage{
		Model: model, StopReason: stop, ErrorMessage: detail, ErrorKind: kind,
	}
}

// transportErrorKind 对非 API 错误（传输或解码失败）分类：证书校验失败属于配置问题不可重试，
// 其余连接中断或流截断通常可重试。
func transportErrorKind(err error) agent.ErrorKind {
	if _, bad := errors.AsType[*tls.CertificateVerificationError](err); bad {
		return ""
	}
	return agent.ErrorKindRetryable
}

// retryableStatus 判断 HTTP 状态码是否属于可重试的暂时性故障（含 Anthropic 的 529）。
func retryableStatus(code int) bool {
	return code == 408 || code == 409 || code == 429 || code == 529 || code >= 500
}

// errorKind 判断读取 OpenAI 流时的错误属于哪一类。API 错误看状态码，流内 error 帧解析结构化错误：
// 超出上下文窗口要先压缩；超时、冲突、限流与服务端故障可重试；配额用尽和其他客户端错误不重试。
func errorKind(err error) agent.ErrorKind {
	if se, ok := errors.AsType[*openaisse.StreamError](err); ok {
		return streamErrorKind(se)
	}
	api, ok := errors.AsType[*openai.Error](err)
	if !ok {
		return transportErrorKind(err)
	}
	switch {
	case isOverflow(api):
		return agent.ErrorKindContextOverflow
	case api.Code == "insufficient_quota" || api.Type == "insufficient_quota" ||
		quotaText.MatchString(api.Message):
		return ""
	case retryableStatus(api.StatusCode):
		return agent.ErrorKindRetryable
	}
	return ""
}

// streamErrorKind 对 OpenAI SSE 流中的 {"error": ...} 帧分类，避免把超限或配额错误误判为可重试。
func streamErrorKind(se *openaisse.StreamError) agent.ErrorKind {
	var envelope struct {
		Error *struct {
			Code    jsontext.Value `json:"code"`
			Type    string         `json:"type"`
			Message string         `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(se.Event.Data, &envelope); err != nil || envelope.Error == nil {
		if overflowText.MatchString(se.Message) {
			return agent.ErrorKindContextOverflow
		}
		if quotaText.MatchString(se.Message) {
			return ""
		}
		return agent.ErrorKindRetryable
	}
	e := envelope.Error
	var codeStr string
	var codeNum int
	if len(e.Code) > 0 {
		_ = json.Unmarshal(e.Code, &codeStr)
		_ = json.Unmarshal(e.Code, &codeNum)
	}
	if kind := eventErrorKind(codeStr, e.Type, e.Message); kind != "" {
		return kind
	}
	if codeStr == "insufficient_quota" || e.Type == "insufficient_quota" ||
		quotaText.MatchString(e.Message) {
		return ""
	}
	if retryableStatus(codeNum) {
		return agent.ErrorKindRetryable
	}
	return ""
}

// eventErrorKind 根据流内错误帧或 response.failed 的错误码、类型与消息分类：
// 先判上下文超限与配额用尽，再识别标准错误码、数字状态码字符串及代理网关限流文案。
func eventErrorKind(code, typ, msg string) agent.ErrorKind {
	combined := code + " " + typ + " " + msg
	switch {
	case code == "context_length_exceeded" || overflowText.MatchString(combined):
		return agent.ErrorKindContextOverflow
	case code == "insufficient_quota" || typ == "insufficient_quota" ||
		quotaText.MatchString(combined):
		return ""
	case codeKind(code) != "":
		return codeKind(code)
	case codeKind(typ) != "":
		return codeKind(typ)
	case retryableText.MatchString(combined):
		return agent.ErrorKindRetryable
	}
	if n, err := strconv.Atoi(strings.TrimSpace(code)); err == nil && retryableStatus(n) {
		return agent.ErrorKindRetryable
	}
	return ""
}

// isOverflow 报告 OpenAI API 错误是否是请求超出了上下文窗口：只看客户端错误，免得把限流误判进来。
func isOverflow(api *openai.Error) bool {
	if api.Code == "context_length_exceeded" {
		return true
	}
	switch api.StatusCode {
	case 400, 413, 422:
		return overflowText.MatchString(api.Code + " " + api.Message)
	}
	return false
}

// anthropicErrorKind 判断读取 Anthropic 流时的错误属于哪一类；流内 SSE error 事件会被 SDK
// 包装成带 200 状态码的 *anthropic.Error，因此必须同时检查 Error.Type()。
func anthropicErrorKind(err error) agent.ErrorKind {
	api, ok := errors.AsType[*anthropic.Error](err)
	if !ok {
		return transportErrorKind(err)
	}
	typ := api.Type()
	switch typ {
	case anthshared.ErrorTypeRateLimitError, anthshared.ErrorTypeTimeoutError,
		anthshared.ErrorTypeOverloadedError, anthshared.ErrorTypeAPIError:
		return agent.ErrorKindRetryable
	case anthshared.ErrorTypeBillingError, anthshared.ErrorTypeAuthenticationError,
		anthshared.ErrorTypePermissionError, anthshared.ErrorTypeNotFoundError:
		return ""
	}
	if isAnthropicOverflow(api, typ) {
		return agent.ErrorKindContextOverflow
	}
	if retryableStatus(api.StatusCode) {
		return agent.ErrorKindRetryable
	}
	return ""
}

// isAnthropicOverflow 判断 Anthropic API 错误是否由上下文长度超限引起。
func isAnthropicOverflow(api *anthropic.Error, typ anthshared.ErrorType) bool {
	if typ == anthshared.ErrorTypeInvalidRequestError ||
		api.StatusCode == 400 || api.StatusCode == 413 || api.StatusCode == 422 {
		return overflowText.MatchString(api.RawJSON() + " " + api.Error())
	}
	return false
}

// codeKind 判断事件流或失败响应里的错误码属于哪一类。
func codeKind(code string) agent.ErrorKind {
	switch code {
	case "server_error", "rate_limit_exceeded", "too_many_requests", "overloaded":
		return agent.ErrorKindRetryable
	case "context_length_exceeded":
		return agent.ErrorKindContextOverflow
	}
	return ""
}
