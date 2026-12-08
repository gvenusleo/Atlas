package agent

import (
	"context"
	"encoding/json/jsontext"
	"strings"
	"testing"
	"time"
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

// 增量摘要块按顺序追加在前缀，归并时合并为单块；工具结果折叠替换正文并使旧用量失效。
func TestFoldMaskAndIncrementalCompaction(t *testing.T) {
	ts := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	origTool := ToolResultMessage{
		ToolCallID: "call-1",
		ToolName:   "read",
		Content:    []Content{TextContent{Text: strings.Repeat("行\n", 100)}},
		Timestamp:  ts,
	}
	messages := []Message{
		userText("u1"),
		AssistantMessage{
			Model: "p/m", StopReason: StopReasonToolUse,
			Content:   []Content{ToolCall{ID: "call-1", Name: "read"}},
			Usage:     Usage{TotalTokens: 15000},
			Timestamp: ts,
		},
		origTool,
		AssistantMessage{
			Model: "p/m", StopReason: StopReasonStop,
			Content:   []Content{TextContent{Text: "读完了"}},
			Usage:     Usage{TotalTokens: 20000},
			Timestamp: ts,
		},
	}
	masked := Fold(messages, SystemMessage{
		Type:      SystemMessageTypeMask,
		Masked:    []MaskedTool{{ToolCallID: "call-1", Placeholder: maskPrefix + "：占位]"}},
		Timestamp: ts,
	})
	if got := TextOf(origTool.Content); !strings.HasPrefix(got, "行\n") {
		t.Fatal("Fold 不应原地修改不可变 ToolResultMessage")
	}
	if got := Tokens(masked); got >= 20000 {
		t.Fatalf("遮蔽后 Tokens = %d，应当弃用旧 Usage 并重算", got)
	}
	// 新到的助手响应带有最新用量，Tokens 应恢复信任新用量。
	masked = Fold(masked, AssistantMessage{
		Model: "p/m", StopReason: StopReasonStop,
		Content: []Content{TextContent{Text: "继续"}},
		Usage:   Usage{TotalTokens: 8000},
	})
	if got := Tokens(masked); got != 8000 {
		t.Fatalf("新回复后 Tokens = %d，期望 8000", got)
	}

	// 增量压缩追加在已有摘要块后，归并则收敛为单块。
	c1 := SystemMessage{
		Type: SystemMessageTypeCompaction, Content: "块1", Kept: 1, FromSeq: 2, ToSeq: 5,
	}
	ctx1 := Fold(masked, c1)
	if SummaryPrefixLen(ctx1) != 1 || len(ctx1) != 2 {
		t.Fatalf("首次压缩后 = %d 条（前缀 %d），期望 2 条（前缀 1）", len(ctx1), SummaryPrefixLen(ctx1))
	}
	ctx1 = Fold(ctx1, userText("u2"))
	c2 := SystemMessage{
		Type: SystemMessageTypeCompaction, Content: "块2", Kept: 1, FromSeq: 6, ToSeq: 8,
		Prior: []SummaryBlock{{Content: "块1", FromSeq: 2, ToSeq: 5}},
	}
	ctx2 := Fold(ctx1, c2)
	if SummaryPrefixLen(ctx2) != 2 || len(ctx2) != 3 {
		t.Fatalf("增量压缩后 = %d 条（前缀 %d），期望 3 条（前缀 2）", len(ctx2), SummaryPrefixLen(ctx2))
	}
	if ctx2[0].(SystemMessage).FromSeq != 2 || ctx2[1].(SystemMessage).ToSeq != 8 {
		t.Fatalf("增量块序号区间丢失：%+v %+v", ctx2[0], ctx2[1])
	}
}

// 批处理遮蔽在空闲超时、切换模型与软水位时按门槛触发。
func TestBatchMaskTriggers(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	makeHistory := func() []Message {
		msgs := []Message{userText("开始")}
		// 构造两段大工具输出（每段约 2100 token）加上尾部 5000 token 保留段。
		for i := range 2 {
			id := "c" + string(rune('1'+i))
			msgs = append(msgs,
				AssistantMessage{
					Model: "p/m1", StopReason: StopReasonToolUse,
					Content: []Content{ToolCall{
						ID: id, Name: "shell", Arguments: jsontext.Value(`{"command":"cat log"}`),
					}},
					Timestamp: base,
				},
				ToolResultMessage{
					ToolCallID: id, ToolName: "shell",
					Content:   []Content{TextContent{Text: strings.Repeat("a", 8400)}},
					Timestamp: base,
				},
			)
		}
		msgs = append(msgs, AssistantMessage{
			Model: "p/m1", StopReason: StopReasonStop,
			Content:   []Content{TextContent{Text: strings.Repeat("近", 5000)}},
			Usage:     Usage{TotalTokens: 9000},
			Timestamp: base,
		})
		return msgs
	}

	// 1. 缓存未过期且未到软水位时不触发。
	r := newRun(Input{
		Model:    Model{Ref: "p/m1", ContextWindow: 20000},
		Messages: makeHistory(),
		CacheTTL: 5 * time.Minute,
		Now:      func() time.Time { return base.Add(2 * time.Minute) },
	}, nil)
	maybeMask(r, 1, true)
	if len(r.added) != 0 {
		t.Fatalf("未超 TTL 且未到水位不应触发遮蔽，实际新增 %d 条", len(r.added))
	}

	// 2. 空闲超过 CacheTTL 时触发，且不触发摘要压缩。
	r.Now = func() time.Time { return base.Add(6 * time.Minute) }
	maybeMask(r, 1, true)
	if len(r.added) != 1 {
		t.Fatalf("超 TTL 后应当触发 1 次批量遮蔽，实际新增 %d 条", len(r.added))
	}
	ph := r.added[0].(SystemMessage).Masked[0].Placeholder
	if !strings.Contains(ph, "atlas history tool c1") {
		t.Fatalf("占位文本缺少回查指引：%s", ph)
	}

	// 3. 切换模型时视为缓存已冷并触发批量遮蔽。
	rSwitch := newRun(Input{
		Model:    Model{Ref: "p/m2", ContextWindow: 20000},
		Messages: makeHistory(),
		Now:      func() time.Time { return base.Add(10 * time.Second) },
	}, nil)
	maybeMask(rSwitch, 1, true)
	if len(rSwitch.added) != 1 {
		t.Fatalf("切换模型应当触发遮蔽，实际新增 %d 条", len(rSwitch.added))
	}

	// 4. 热缓存达到软水位时触发。
	msgs := makeHistory()
	last := msgs[len(msgs)-1].(AssistantMessage)
	last.Usage.TotalTokens = 15000 // > min(20000*0.7=14000, 15000)
	msgs[len(msgs)-1] = last
	rHot := newRun(Input{
		Model:    Model{Ref: "p/m1", ContextWindow: 20000},
		Messages: msgs,
		CacheTTL: 5 * time.Minute,
		Now:      func() time.Time { return base.Add(10 * time.Second) },
	}, nil)
	maybeMask(rHot, 1, true)
	if len(rHot.added) != 1 {
		t.Fatalf("达到软水位应当触发批量遮蔽，实际新增 %d 条", len(rHot.added))
	}

	// 5. 若折叠后仍超预压缩阈值且允许压缩，应跳过 mask 直接交给预压缩。
	overMsgs := makeHistory()
	overLast := overMsgs[len(overMsgs)-1].(AssistantMessage)
	overLast.Content = []Content{TextContent{Text: strings.Repeat("近", 16000)}}
	overMsgs[len(overMsgs)-1] = overLast
	rOver := newRun(Input{
		Model:    Model{Ref: "p/m2", ContextWindow: 20000},
		Messages: overMsgs,
		Now:      func() time.Time { return base.Add(10 * time.Second) },
	}, nil)
	maybeMask(rOver, 1, true)
	if len(rOver.added) != 0 {
		t.Fatalf("折叠后仍需预压缩时应跳过 mask，实际新增 %d 条", len(rOver.added))
	}
}

// 增量压缩达到块数上限后自动归并为单块，并保留完整历史区间。
func TestIncrementalCompactionConsolidatesAtLimit(t *testing.T) {
	var messages []Message
	for i := range maxSummaryBlocks {
		from := int64(i*5 + 1)
		messages = append(messages, SystemMessage{
			Type: SystemMessageTypeCompaction, Content: "块", FromSeq: from, ToSeq: from + 4,
		})
	}
	messages = append(messages, userText("旧任务"), assistantText("旧答"), userText("新任务"))
	in := Input{
		Messages: messages,
		Model: Model{
			ContextWindow: 200000,
			Stream: func(_ context.Context, req StreamRequest, _ func(Delta)) AssistantMessage {
				text := TextOf(req.Messages[0].(UserMessage).Content)
				if !strings.Contains(text, "[此前的摘要]") {
					t.Error("达到上限归并时应将先前摘要并入压缩请求")
				}
				return assistantText("归并后摘要")
			},
		},
		CompactionRange: func(start, end int) (int64, int64) {
			return int64(start + 25), int64(end + 25)
		},
	}
	added := Compact(t.Context(), in, nil)
	if len(added) != 1 {
		t.Fatalf("归并压缩产物数 = %d，期望 1", len(added))
	}
	cm := added[0].(SystemMessage)
	if len(cm.Prior) != 0 || cm.FromSeq != 1 || cm.ToSeq != int64(maxSummaryBlocks+2+25) {
		t.Fatalf("归并后块字段异常：%+v", cm)
	}
}

// 回归测试：单块 priorText 超限时缩减不得清空或失败；超限恢复合并多个旧摘要块；
// 失败/截断的 read 不标记旧读过期，图片工具结果不折叠，Compactable 识别待归并前缀。
func TestCompactionAndMaskRegressions(t *testing.T) {
	// 1. 单块 priorMsgs 超预算时应裁剪 priorText 而非返回空串。
	prior := []Message{SystemMessage{
		Type: SystemMessageTypeCompaction, Content: strings.Repeat("旧", 2000),
	}}
	newMsgs := []Message{userText("新问题"), assistantText("新答复")}
	priorText := strings.Join(transcript(prior, clipChars), "\n\n")
	conv := strings.Join(transcript(newMsgs, clipChars), "\n\n")
	if !shrinkSummaryInput(prior, newMsgs, incrementalSummaryInstructions, &priorText, &conv) {
		t.Fatal("单块 priorMsgs 超预算时 shrinkSummaryInput 应成功缩减")
	}
	if priorText == "" || len([]rune(priorText)) >= 2000 {
		t.Fatalf("priorText 未按预期缩减：len=%d", len([]rune(priorText)))
	}

	// 2. 多个摘要块超限恢复时，即使仍有非摘要消息可切分也必须一并归并为单块。
	msgs := []Message{
		SystemMessage{Type: SystemMessageTypeCompaction, Content: "块一", FromSeq: 1, ToSeq: 3},
		SystemMessage{Type: SystemMessageTypeCompaction, Content: "块二", FromSeq: 4, ToSeq: 6},
		userText("旧问题"),
		assistantText("旧答"),
	}
	chatCalls := 0
	var retryPrefix int
	Run(t.Context(), Input{
		Model: Model{
			Ref: "p/m", ContextWindow: 200000,
			Stream: func(_ context.Context, req StreamRequest, _ func(Delta)) AssistantMessage {
				if req.SystemPrompt == summarySystemPrompt {
					return assistantText("归并摘要")
				}
				chatCalls++
				if chatCalls == 1 {
					return AssistantMessage{
						StopReason: StopReasonError, ErrorKind: ErrorKindContextOverflow,
					}
				}
				retryPrefix = SummaryPrefixLen(req.Messages)
				return assistantText("恢复完成")
			},
		},
		Messages: msgs,
	}, userText("新问题"), nil)
	if chatCalls != 2 || retryPrefix != 1 {
		t.Fatalf("超限恢复后重试次数=%d 摘要块数=%d，期望 (2, 1)", chatCalls, retryPrefix)
	}

	// 3. 图片工具结果跳过遮蔽，仅折叠大文本结果。
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	maskMsgs := []Message{
		userText("检查"),
		AssistantMessage{
			Model: "p/m1", StopReason: StopReasonToolUse, Timestamp: base,
			Content: []Content{ToolCall{
				ID: "r1", Name: "read", Arguments: jsontext.Value(`{"path":"a.go"}`),
			}},
		},
		ToolResultMessage{
			ToolCallID: "r1", ToolName: "read", Timestamp: base,
			Content: []Content{TextContent{Text: strings.Repeat("a", 16000)}},
		},
		AssistantMessage{
			Model: "p/m1", StopReason: StopReasonToolUse, Timestamp: base,
			Content: []Content{ToolCall{ID: "img1", Name: "read"}},
		},
		ToolResultMessage{
			ToolCallID: "img1", ToolName: "read", Timestamp: base,
			Content: []Content{ImageContent{Data: "QQ==", MIMEType: "image/png"}},
		},
		AssistantMessage{
			Model: "p/m1", StopReason: StopReasonStop, Timestamp: base,
			Content: []Content{TextContent{Text: strings.Repeat("尾", 5000)}},
		},
	}
	rMask := newRun(Input{
		Model:    Model{Ref: "p/m2", ContextWindow: 20000},
		Messages: maskMsgs,
		Now:      func() time.Time { return base.Add(time.Minute) },
	}, nil)
	maybeMask(rMask, 1, true)
	if len(rMask.added) != 1 {
		t.Fatalf("应只折叠 r1，实际新增 %d 条记录", len(rMask.added))
	}
	masked := rMask.added[0].(SystemMessage).Masked
	if len(masked) != 1 || masked[0].ToolCallID != "r1" {
		t.Fatalf("图片结果被错误处理：%+v", masked)
	}

	// 4. 仅剩达到上限的摘要块前缀时 Compactable 应返回 true 以允许手动归并。
	var prefixOnly []Message
	for range maxSummaryBlocks {
		prefixOnly = append(prefixOnly, SystemMessage{
			Type: SystemMessageTypeCompaction, Content: "块",
		})
	}
	if !Compactable(prefixOnly, 200000) {
		t.Fatal("摘要块数量已达上限时 Compactable 应返回 true")
	}

	// 5. 第三方模型复用 ToolCallID 时，旧大文本与近期图片共享同 ID 不得误折叠。
	dupIDMsgs := []Message{
		userText("检查"),
		AssistantMessage{
			Model: "p/m1", StopReason: StopReasonToolUse, Timestamp: base,
			Content: []Content{ToolCall{ID: "call_0", Name: "shell"}},
		},
		ToolResultMessage{
			ToolCallID: "call_0", ToolName: "shell", Timestamp: base,
			Content: []Content{TextContent{Text: strings.Repeat("a", 16000)}},
		},
		AssistantMessage{
			Model: "p/m1", StopReason: StopReasonToolUse, Timestamp: base,
			Content: []Content{ToolCall{ID: "call_0", Name: "read"}},
		},
		ToolResultMessage{
			ToolCallID: "call_0", ToolName: "read", Timestamp: base,
			Content: []Content{ImageContent{Data: "QQ==", MIMEType: "image/png"}},
		},
		AssistantMessage{
			Model: "p/m1", StopReason: StopReasonStop, Timestamp: base,
			Content: []Content{TextContent{Text: strings.Repeat("尾", 5000)}},
		},
	}
	rDupID := newRun(Input{
		Model:    Model{Ref: "p/m2", ContextWindow: 20000},
		Messages: dupIDMsgs,
		Now:      func() time.Time { return base.Add(time.Minute) },
	}, nil)
	maybeMask(rDupID, 1, true)
	if len(rDupID.added) != 0 {
		t.Fatalf("重复 ToolCallID 不应被折叠，实际新增 %d 条记录", len(rDupID.added))
	}
	// applyMask 即使收到该 ID，也必须防御性保护图片结果不被覆盖。
	applied := applyMask(dupIDMsgs, []MaskedTool{{ToolCallID: "call_0", Placeholder: "[masked]"}})
	if !hasImageContent(applied[4].(ToolResultMessage).Content) {
		t.Fatal("applyMask 不得覆盖含图片的 ToolResultMessage")
	}
}
