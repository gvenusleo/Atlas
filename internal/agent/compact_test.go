package agent

import (
	"context"
	"strings"
	"testing"
)

func userText(s string) UserMessage { return UserMessage{Content: []Content{TextContent{Text: s}}} }

func assistantText(s string) AssistantMessage {
	return AssistantMessage{StopReason: StopReasonStop, Content: []Content{TextContent{Text: s}}}
}

// 上下文由历史依次 Fold 得到：压缩记录换成摘要加它之前的最后 Kept 条，系统提示词快照、通知
// 以及失败或取消的助手消息不进上下文；Kept 超过已有条数时全部保留。
func TestFold(t *testing.T) {
	var messages []Message
	for _, m := range []Message{
		SystemMessage{Type: SystemMessageTypeSystemPrompt, Content: "系统提示词"},
		userText("u1"),
		assistantText("a1"),
		AssistantMessage{
			StopReason: StopReasonError,
			Content: []Content{
				TextContent{Text: "半截错误回复"},
				ToolCall{ID: "bad1", Name: "shell"},
			},
		},
		userText("u2"),
		assistantText("a2"),
		AssistantMessage{
			StopReason: StopReasonCanceled,
			Content: []Content{
				TextContent{Text: "半截取消回复"},
				ToolCall{ID: "bad2", Name: "read"},
			},
		},
		SystemMessage{Type: SystemMessageTypeNotice, Content: "通知"},
		SystemMessage{Type: SystemMessageTypeCompaction, Content: "摘要", Kept: 2},
		userText("u3"),
	} {
		messages = Fold(messages, m)
	}
	if len(messages) != 4 || !isCompaction(messages[0]) ||
		TextOf(messages[1].(UserMessage).Content) != "u2" {
		t.Errorf("上下文 = %v，期望 [摘要, u2, a2, u3]", messages)
	}
	all := SystemMessage{Type: SystemMessageTypeCompaction, Content: "摘要", Kept: 99}
	if got := Fold(messages, all); len(got) != 5 {
		t.Errorf("Kept 过大时上下文 = %d 条，期望摘要加已有的 4 条", len(got))
	}
}

// 压缩摘要不把失败或取消的半截回复及其未执行工具调用送给摘要模型。
func TestCompactSkipsFailedAssistantMessages(t *testing.T) {
	var summarySource string
	in := Input{
		Messages: []Message{
			userText("第一轮问题"),
			assistantText("第一轮回答"),
			AssistantMessage{
				StopReason: StopReasonError,
				Content: []Content{
					TextContent{Text: "半截错误正文"},
					ToolCall{ID: "err-call", Name: "shell", Arguments: []byte(`{"cmd":"rm"}`)},
				},
			},
			AssistantMessage{
				StopReason: StopReasonCanceled,
				Content: []Content{
					TextContent{Text: "半截取消正文"},
					ToolCall{ID: "cancel-call", Name: "edit"},
				},
			},
			userText("最近问题"),
		},
		Model: Model{
			ContextWindow: 1000,
			Stream: func(_ context.Context, req StreamRequest, _ func(Delta)) AssistantMessage {
				summarySource = TextOf(req.Messages[0].(UserMessage).Content)
				return assistantText("摘要内容")
			},
		},
	}
	added := Compact(t.Context(), in, nil)
	if len(added) != 1 || !isCompaction(added[0]) {
		t.Fatalf("压缩结果 = %+v，期望 1 条压缩记录", added)
	}
	for _, leaked := range []string{
		"半截错误正文", "err-call", "shell", "半截取消正文", "cancel-call", "edit",
	} {
		if strings.Contains(summarySource, leaked) {
			t.Errorf("摘要输入包含失败/取消内容 %q：\n%s", leaked, summarySource)
		}
	}
	if !strings.Contains(summarySource, "第一轮回答") {
		t.Errorf("摘要输入缺少有效助手回复：\n%s", summarySource)
	}
}
