package llm_test

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/llm"
)

func TestAnthropicStreamsThinkingToolUseAlternatesRolesAndNetUsage(t *testing.T) {
	type wireBlock struct {
		Type         string         `json:"type"`
		Text         string         `json:"text"`
		Thinking     string         `json:"thinking"`
		Signature    string         `json:"signature"`
		Data         string         `json:"data"`
		ID           string         `json:"id"`
		Name         string         `json:"name"`
		ToolUseID    string         `json:"tool_use_id"`
		IsError      bool           `json:"is_error"`
		CacheControl map[string]any `json:"cache_control"`
	}
	type wireRequest struct {
		Path      string `json:"-"`
		MaxTokens int64  `json:"max_tokens"`
		Thinking  struct {
			Type         string `json:"type"`
			BudgetTokens int64  `json:"budget_tokens"`
		} `json:"thinking"`
		System []wireBlock `json:"system"`
		Tools  []struct {
			Name         string         `json:"name"`
			CacheControl map[string]any `json:"cache_control"`
		} `json:"tools"`
		Messages []struct {
			Role    string      `json:"role"`
			Content []wireBlock `json:"content"`
		} `json:"messages"`
	}

	requests := make(chan wireRequest, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req wireRequest
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "请求内容无效", http.StatusBadRequest)
			return
		}
		req.Path = r.URL.Path
		select {
		case requests <- req:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range anthropicFixture {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data)
		}
	}))
	t.Cleanup(server.Close)

	// 传入带 /v1 尾缀的地址，验证不会拼成 /v1/v1/messages。
	stream := llm.AnthropicMessages(server.URL+"/v1", "fixture", "claude-test", true, 0, llm.Options{})
	user := agent.UserMessage{Content: []agent.Content{agent.TextContent{Text: "问题"}}}
	req := agent.StreamRequest{
		Model:         "p/a",
		SystemPrompt:  "系统指令",
		Tools:         []agent.Tool{{Name: "read", Description: "读文件"}},
		Messages:      []agent.Message{user},
		ThinkingLevel: agent.ThinkingLow,
	}
	var deltas []string
	final := stream(t.Context(), req, func(d agent.Delta) {
		if d.Type == agent.DeltaTypeToolCall &&
			(d.ToolCall.ID != "toolu_1" || d.ToolCall.Name != "read") {
			t.Fatalf("工具参数关联到错误的调用：%+v", d)
		}
		deltas = append(deltas, d.Text)
	})
	if final.StopReason != agent.StopReasonToolUse ||
		!slices.Equal(deltas, []string{"思考", "正文", `{"path":`, `"a.go"}`}) {
		t.Fatalf("事件顺序或参数片段错误：%q，%s", deltas, final.ErrorMessage)
	}
	// Anthropic 的 input_tokens 已是未命中缓存的净输入，不得扣减缓存项。
	wantUsage := agent.Usage{
		InputTokens: 100, CacheReadTokens: 400, CacheWriteTokens: 50, OutputTokens: 80,
		TotalTokens: 630,
	}
	if final.Usage != wantUsage {
		t.Fatalf("Anthropic 用量口径错误：得到 %+v，期望 %+v", final.Usage, wantUsage)
	}
	first := <-requests
	if first.Path != "/v1/messages" || first.Thinking.Type != "enabled" ||
		first.Thinking.BudgetTokens != 2048 || len(first.System) != 1 ||
		first.System[0].CacheControl["type"] != "ephemeral" ||
		len(first.Tools) != 1 || first.Tools[0].CacheControl["type"] != "ephemeral" {
		t.Fatalf("首轮请求参数错误：%+v", first)
	}

	final.Model = req.Model
	res1 := agent.ToolResultMessage{
		ToolCallID: "toolu_1",
		ToolName:   "read",
		IsError:    true,
		Content: []agent.Content{
			agent.TextContent{Text: "结果"},
			agent.ImageContent{MIMEType: "image/png", Data: "iVBORw0KGgo="},
		},
	}
	followUp := agent.UserMessage{Content: []agent.Content{agent.TextContent{Text: "继续"}}}
	req.Messages = append(req.Messages, final, res1, followUp)

	for _, model := range []string{"p/a", "p/b"} {
		req.Model = model
		resp := stream(t.Context(), req, func(agent.Delta) {})
		if resp.StopReason != agent.StopReasonToolUse {
			t.Fatalf("请求没有完成：%s", resp.ErrorMessage)
		}
		sent := <-requests
		if len(sent.Messages) != 3 ||
			sent.Messages[0].Role != "user" ||
			sent.Messages[1].Role != "assistant" ||
			sent.Messages[2].Role != "user" {
			t.Fatalf("%s 角色交替归组错误：%+v", model, sent.Messages)
		}
		var sawThinking, sawRedacted, sawToolUse bool
		for _, b := range sent.Messages[1].Content {
			switch b.Type {
			case "thinking":
				sawThinking = b.Thinking == "思考" && b.Signature == "sig_1"
			case "redacted_thinking":
				sawRedacted = b.Data == "opaque_data"
			case "tool_use":
				sawToolUse = b.ID == "toolu_1" && b.Name == "read"
			}
		}
		lastUser := sent.Messages[2].Content
		if len(lastUser) != 2 || lastUser[0].Type != "tool_result" || !lastUser[0].IsError ||
			lastUser[1].Type != "text" || lastUser[1].CacheControl["type"] != "ephemeral" {
			t.Fatalf("%s 合并后的末尾 user 消息错误：%+v", model, lastUser)
		}
		if sawThinking != (model == "p/a") || sawRedacted != (model == "p/a") || !sawToolUse {
			t.Fatalf("%s 回传块错误：thinking=%t，redacted=%t，tool_use=%t",
				model, sawThinking, sawRedacted, sawToolUse)
		}
	}
}

var anthropicFixture = []struct{ name, data string }{
	{"message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":100,"cache_creation_input_tokens":50,"cache_read_input_tokens":400,"output_tokens":1}}}`},
	{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"思考"}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_1"}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":0}`},
	{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"opaque_data"}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":1}`},
	{"content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"正文"}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":2}`},
	{"content_block_start", `{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_1","name":"read","input":{}}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"\"a.go\"}"}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":3}`},
	{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":80}}`},
	{"message_stop", `{"type":"message_stop"}`},
}
