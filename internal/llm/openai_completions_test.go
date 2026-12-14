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

func TestCompletionsStreamsToolArgumentsReplaysReasoningAndToolImages(t *testing.T) {
	type wireMessage struct {
		Role             string `json:"role"`
		ReasoningContent string `json:"reasoning_content"`
		Content          any    `json:"content"`
		ToolCallID       string `json:"tool_call_id"`
		ToolCalls        []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	requests := make(chan []wireMessage, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []wireMessage `json:"messages"`
		}
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "请求内容无效", http.StatusBadRequest)
			return
		}
		select {
		case requests <- req.Messages:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range completionsFixture {
			fmt.Fprint(w, "data: "+chunk+"\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)

	stream := llm.OpenAICompletions(server.URL, "fixture", "a", true, 0, llm.Options{})
	user := agent.UserMessage{Content: []agent.Content{agent.TextContent{Text: "问题"}}}
	req := agent.StreamRequest{
		Model:         "p/a",
		Messages:      []agent.Message{user},
		ThinkingLevel: agent.ThinkingLow,
	}
	var deltas []string
	final := stream(t.Context(), req, func(d agent.Delta) {
		if d.Type == agent.DeltaTypeToolCall &&
			(d.ToolCall.ID != "call_1" || d.ToolCall.Name != "read") {
			t.Fatalf("工具参数关联到错误的调用：%+v", d)
		}
		deltas = append(deltas, d.Text)
	})
	if final.StopReason != agent.StopReasonToolUse ||
		!slices.Equal(deltas, []string{"思考", "正文", `{"path":`, `"a.go"}`}) {
		t.Fatalf("事件顺序或参数片段错误：%q，%s", deltas, final.ErrorMessage)
	}
	wantUsage := agent.Usage{
		InputTokens: 50, CacheReadTokens: 30, CacheWriteTokens: 20, OutputTokens: 15,
		TotalTokens: 115,
	}
	if final.Usage != wantUsage {
		t.Fatalf("用量归一化错误：得到 %+v，期望 %+v", final.Usage, wantUsage)
	}
	<-requests

	final.Model = req.Model
	result := agent.ToolResultMessage{
		ToolCallID: "call_1",
		ToolName:   "read",
		Content: []agent.Content{
			agent.TextContent{Text: "结果"},
			agent.ImageContent{MIMEType: "image/png", Data: "iVBORw0KGgo="},
		},
	}
	req.Messages = append(req.Messages, final, result)
	for _, model := range []string{"p/a", "p/b"} {
		req.Model = model
		resp := stream(t.Context(), req, func(agent.Delta) {})
		if resp.StopReason != agent.StopReasonToolUse {
			t.Fatalf("请求没有完成：%s", resp.ErrorMessage)
		}
		msgs := <-requests
		var sawReasoning, sawToolText, sawImageUser bool
		for _, m := range msgs {
			switch m.Role {
			case "assistant":
				sawReasoning = m.ReasoningContent == "思考"
				if len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Arguments != `{"path":"a.go"}` {
					t.Fatalf("%s 助手工具调用错误：%+v", model, m.ToolCalls)
				}
			case "tool":
				_, isStr := m.Content.(string)
				sawToolText = isStr && m.ToolCallID == "call_1"
			case "user":
				if parts, ok := m.Content.([]any); ok && len(parts) == 2 {
					sawImageUser = true
				}
			}
		}
		if sawReasoning != (model == "p/a") || !sawToolText || !sawImageUser {
			t.Fatalf("%s 回传结果异常：推理=%t，工具纯文本=%t，图片用户消息=%t",
				model, sawReasoning, sawToolText, sawImageUser)
		}
	}
}

var completionsFixture = []string{
	`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"a","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"思考"},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"a","choices":[{"index":0,"delta":{"content":"正文"},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"a","choices":[{"index":0,"delta":{"tool_calls":[{"index":1000000000,"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"path\":"}}]},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"a","choices":[{"index":0,"delta":{"tool_calls":[{"index":1000000000,"function":{"arguments":"\"a.go\"}"}}]},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"a","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
	`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"a","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":15,"total_tokens":115,"prompt_tokens_details":{"cached_tokens":30,"cache_write_tokens":20}}}`,
}
