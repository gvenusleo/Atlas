package agent

import (
	"cmp"
	"encoding/json/v2"
	"slices"
	"strings"
	"unicode/utf8"
)

// UsageEstimate 保存四类上下文（系统提示词、技能、工具、消息）的未缩放 token 估算，
// 供会话层按消息增量累计，避免每次保存重扫全部历史与序列化工具定义。
type UsageEstimate struct {
	system   int64 // 系统提示词（含指令、环境与工具定义）
	skills   int64 // 技能（系统提示词中的技能目录 + 用户消息里显式展开的技能全文）
	tools    int64 // 工具（上下文中的工具调用与工具结果）
	messages int64 // 消息（用户消息、助手回复与压缩摘要）
}

// EstimateStatic 预先计算系统提示词、工具定义与静态技能目录的估算 token 数。
// SkillsPrompt 若已包含在 SystemPrompt 中，会从系统提示词中扣除并单独归入技能分类。
func EstimateStatic(systemPrompt, skillsPrompt string, tools []Tool) UsageEstimate {
	skillsStatic := estimateText(skillsPrompt)
	systemPromptOnly := estimateText(systemPrompt)
	if skillsPrompt != "" && strings.Contains(systemPrompt, skillsPrompt) {
		systemPromptOnly = max(0, systemPromptOnly-skillsStatic)
	}
	return UsageEstimate{
		system: systemPromptOnly + estimateToolDefs(tools),
		skills: skillsStatic,
	}
}

// UsageBreakdown 是当前上下文的占用总量、自动压缩预留量与四类明细。
// System + Skills + Tools + Messages 始终等于 Used。
type UsageBreakdown struct {
	Used     int64
	Reserved int64
	System   int64
	Skills   int64
	Tools    int64
	Messages int64
}

// Tokens 估算上下文的大小：最后一个摘要块之后最新一条带有效用量的助手响应的用量，
// 加上它之后各消息的估算；没有这样的响应时整体估算。
func Tokens(messages []Message) int64 {
	if i, ok := trustedUsageAnchor(messages, ""); ok {
		return messages[i].(AssistantMessage).Usage.TotalTokens + estimateMessages(messages[i+1:])
	}
	return estimateMessages(messages)
}

// runTokens 按当前轮的系统提示词、工具定义与目标模型估算上下文大小，与 Breakdown 保持同一口径。
func runTokens(r *run, messages []Message) int64 {
	if i, ok := trustedUsageAnchor(messages, r.Model.Ref); ok {
		return messages[i].(AssistantMessage).Usage.TotalTokens +
			estimateMessagesForModel(messages[i+1:], r.Model.Ref)
	}
	return estimateText(r.SystemPrompt) + estimateToolDefs(r.Tools) +
		estimateMessagesForModel(messages, r.Model.Ref)
}

// Add 将单条消息的估算 token 累加到四类明细中；跨模型不会回传的推理块不计入当前模型。
func (u *UsageEstimate) Add(m Message, modelRef string) {
	switch m := m.(type) {
	case SystemMessage:
		u.messages += estimateText(m.Content)
	case UserMessage:
		for _, block := range m.Content {
			if b, ok := block.(TextContent); ok && b.Skill != "" {
				u.skills += estimateText(b.Text)
				continue
			}
			u.messages += estimateBlock(block, true)
		}
	case AssistantMessage:
		sameModel := modelRef == "" || m.Model == "" || m.Model == modelRef
		for _, block := range m.Content {
			n := estimateBlock(block, sameModel)
			if _, ok := block.(ToolCall); ok {
				u.tools += n
			} else {
				u.messages += n
			}
		}
	case ToolResultMessage:
		u.tools += estimateContent(m.Content)
	}
}

// Breakdown 根据增量累计的四类原始估算与消息切片计算占用明细，并按实测锚点校准总量。
// 跨模型的历史助手用量与不会回传的推理块不再计入当前模型。
func (u UsageEstimate) Breakdown(
	window int64, modelRef string, messages []Message,
) UsageBreakdown {
	var reserved int64
	if window > 0 {
		reserved, _ = limits(window)
	}
	raw := [4]int64{u.system, u.skills, u.tools, u.messages}
	used := u.system + u.skills + u.tools + u.messages
	if anchor, ok := trustedUsageAnchor(messages, modelRef); ok {
		used = messages[anchor].(AssistantMessage).Usage.TotalTokens +
			estimateMessagesForModel(messages[anchor+1:], modelRef)
	}
	scaled := scaleSegments(used, raw)
	return UsageBreakdown{
		Used:     used,
		Reserved: reserved,
		System:   scaled[0],
		Skills:   scaled[1],
		Tools:    scaled[2],
		Messages: scaled[3],
	}
}

// trustedUsageAnchor 查找可信任的实测用量锚点下标：须位于压缩保留段之后、未过时、总量大于 0，
// 且当指定 modelRef 时与当前模型一致。
func trustedUsageAnchor(messages []Message, modelRef string) (int, bool) {
	trusted := 0
	if prefix := SummaryPrefixLen(messages); prefix > 0 {
		trusted = prefix + messages[prefix-1].(SystemMessage).Kept
	}
	for i := len(messages) - 1; i >= trusted; i-- {
		m, ok := messages[i].(AssistantMessage)
		if !ok || m.usageStale || m.Usage.TotalTokens <= 0 {
			continue
		}
		if modelRef != "" && m.Model != "" && m.Model != modelRef {
			continue
		}
		return i, true
	}
	return -1, false
}

// scaleSegments 用最大余数法把四类估算按占比缩放到目标总量，保证非负、零项保持零且总和严格等于 target。
func scaleSegments(target int64, raw [4]int64) [4]int64 {
	if target <= 0 {
		return [4]int64{}
	}
	total := raw[0] + raw[1] + raw[2] + raw[3]
	if total <= 0 {
		return [4]int64{0, 0, 0, target}
	}
	if target == total {
		return raw
	}
	type part struct {
		idx  int
		frac float64
	}
	var out [4]int64
	var sum int64
	parts := make([]part, 0, len(raw))
	for i, v := range raw {
		if v <= 0 {
			continue
		}
		exact := float64(v) * float64(target) / float64(total)
		floor := int64(exact)
		out[i] = floor
		sum += floor
		parts = append(parts, part{idx: i, frac: exact - float64(floor)})
	}
	rem := target - sum
	if rem > 0 && len(parts) > 0 {
		slices.SortStableFunc(parts, func(a, b part) int {
			return cmp.Compare(b.frac, a.frac)
		})
		for i := range int(min(rem, int64(len(parts)))) {
			out[parts[i].idx]++
		}
	}
	return out
}

func estimateToolDefs(tools []Tool) int64 {
	var n int64
	for _, t := range tools {
		n += estimateText(t.Name) + estimateText(t.Description)
		if len(t.Parameters) > 0 {
			if raw, err := json.Marshal(t.Parameters); err == nil {
				n += estimateText(string(raw))
			}
		}
	}
	return n
}

// estimateMessages 估算一组消息的大小。
func estimateMessages(messages []Message) int64 {
	return estimateMessagesForModel(messages, "")
}

func estimateMessagesForModel(messages []Message, modelRef string) int64 {
	var n int64
	for _, m := range messages {
		if am, ok := m.(AssistantMessage); ok {
			sameModel := modelRef == "" || am.Model == "" || am.Model == modelRef
			for _, block := range am.Content {
				n += estimateBlock(block, sameModel)
			}
			continue
		}
		n += estimateMessage(m)
	}
	return n
}

// estimateMessage 估算一条消息的大小。
func estimateMessage(m Message) int64 {
	switch m := m.(type) {
	case SystemMessage:
		return estimateText(m.Content)
	case UserMessage:
		return estimateContent(m.Content)
	case AssistantMessage:
		return estimateContent(m.Content)
	case ToolResultMessage:
		return estimateContent(m.Content)
	}
	return 0
}

// estimateContent 估算内容块的大小。
func estimateContent(content []Content) int64 {
	var n int64
	for _, block := range content {
		n += estimateBlock(block, true)
	}
	return n
}

func estimateBlock(block Content, includeThinking bool) int64 {
	switch b := block.(type) {
	case TextContent:
		return estimateText(b.Text)
	case ThinkingContent:
		if !includeThinking {
			return 0
		}
		if b.Thinking != "" {
			return estimateText(b.Thinking)
		}
		if b.Signature != "" {
			// 原始推理项常含 base64 加密载荷；仅无摘要文本时折半估算，避免重复计入或大幅高估。
			return estimateText(b.Signature) / 2
		}
	case ToolCall:
		return estimateText(b.Name) + estimateText(string(b.Arguments))
	case ImageContent:
		return imageTokens
	}
	return 0
}

// estimateText 估算文本的 token 数：ASCII 约四个字节一个，其余字符按一个字符一个计，偏保守。
func estimateText(s string) int64 {
	var ascii, other int64
	for _, r := range s {
		if r < utf8.RuneSelf {
			ascii++
		} else {
			other++
		}
	}
	return (ascii+3)/4 + other
}
