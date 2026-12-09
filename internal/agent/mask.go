package agent

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	maskPrefix              = "[已折叠工具输出"
	maskMinItemTokens       = 1000
	maskTTLMinSavings       = 12000
	maskWaterlineMinSavings = 25000
)

type maskCandidate struct {
	callID      string
	placeholder string
	savings     int64
}

// maybeMask 在前缀缓存已冷或上下文达到软水位时，成批折叠保留段之前的旧大工具结果。
// 当本轮随后仍需预压缩时跳过此次折叠，避免写入作废的 mask 记录并让摘要保留工具输出首尾细节。
func maybeMask(r *run, keepMessages int, canCompact bool) {
	window := r.Model.ContextWindow
	reserve, keep := limits(window)
	prefix := SummaryPrefixLen(r.Messages)
	cut := cutPoint(r.Messages, keep)
	if cut < 0 {
		return
	}
	end := min(cut, len(r.Messages)-keepMessages)
	if end <= prefix {
		return
	}
	cold, waterline := maskTriggerFlags(r)
	if !cold && !waterline {
		return
	}
	candidates, totalSavings := collectMaskCandidates(r.Messages, prefix, end)
	if len(candidates) == 0 {
		return
	}
	ttlMin, waterlineMin := maskSavingsThresholds(window)
	if !(cold && totalSavings >= ttlMin) && !(waterline && totalSavings >= waterlineMin) {
		return
	}
	masked := make([]MaskedTool, len(candidates))
	for i, c := range candidates {
		masked[i] = MaskedTool{ToolCallID: c.callID, Placeholder: c.placeholder}
	}
	if canCompact && window > 0 &&
		runTokens(r, applyMask(r.Messages, masked)) > window-reserve {
		return
	}
	r.add(SystemMessage{
		Type:      SystemMessageTypeMask,
		Masked:    masked,
		Timestamp: currentTime(r.Now),
	})
}

func currentTime(nowFn func() time.Time) time.Time {
	if nowFn != nil {
		return nowFn()
	}
	return time.Now()
}

func maskTriggerFlags(r *run) (cold, waterline bool) {
	window := r.Model.ContextWindow
	last, ok := lastValidAssistant(r.Messages)
	if ok {
		now := currentTime(r.Now)
		ttlCold := r.CacheTTL > 0 && !last.Timestamp.IsZero() &&
			now.Sub(last.Timestamp) >= r.CacheTTL
		modelSwitched := last.Model != "" && r.Model.Ref != "" && last.Model != r.Model.Ref
		cold = ttlCold || modelSwitched
	}
	if window > 0 {
		reserve, _ := limits(window)
		waterline = runTokens(r, r.Messages) > min(window*7/10, window-reserve)
	}
	return cold, waterline
}

func lastValidAssistant(messages []Message) (AssistantMessage, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		if m, ok := messages[i].(AssistantMessage); ok && !isHardStop(m.StopReason) {
			return m, true
		}
	}
	return AssistantMessage{}, false
}

func maskSavingsThresholds(window int64) (ttlMin, waterlineMin int64) {
	ttlMin, waterlineMin = maskTTLMinSavings, maskWaterlineMinSavings
	if window > 0 {
		ttlMin = min(ttlMin, max(int64(maskMinItemTokens), window/6))
		waterlineMin = min(waterlineMin, max(int64(maskMinItemTokens), window/5))
	}
	return ttlMin, waterlineMin
}

func collectMaskCandidates(
	messages []Message, prefix, end int,
) (candidates []maskCandidate, totalSavings int64) {
	// 第三方模型提供方可能复用 ToolCallID；跳过上下文内重复出现的 ID，避免误覆盖近期或图片结果。
	callCounts := make(map[string]int)
	for _, m := range messages[prefix:] {
		if tr, ok := m.(ToolResultMessage); ok {
			callCounts[tr.ToolCallID]++
		}
	}
	for i := prefix; i < end; i++ {
		tr, ok := messages[i].(ToolResultMessage)
		if !ok || isMaskedToolResult(tr) || hasImageContent(tr.Content) ||
			callCounts[tr.ToolCallID] != 1 {
			continue
		}
		tok := estimateMessage(tr)
		if tok < maskMinItemTokens {
			continue
		}
		placeholder := formatMaskPlaceholder(tr)
		savings := tok - estimateText(placeholder)
		if savings <= 0 {
			continue
		}
		candidates = append(candidates, maskCandidate{
			callID: tr.ToolCallID, placeholder: placeholder, savings: savings,
		})
		totalSavings += savings
	}
	return candidates, totalSavings
}

func hasImageContent(content []Content) bool {
	return slices.ContainsFunc(content, func(c Content) bool {
		_, ok := c.(ImageContent)
		return ok
	})
}

func isMaskedToolResult(tr ToolResultMessage) bool {
	if len(tr.Content) != 1 {
		return false
	}
	text, ok := tr.Content[0].(TextContent)
	return ok && strings.HasPrefix(text.Text, maskPrefix)
}

func formatMaskPlaceholder(tr ToolResultMessage) string {
	var textLen, lines int
	for _, block := range tr.Content {
		if b, ok := block.(TextContent); ok && b.Text != "" {
			textLen += len(b.Text)
			lines += strings.Count(b.Text, "\n") + 1
		}
	}
	return fmt.Sprintf(
		"%s（原长约 %s，%d 行）；需要原文时运行：atlas history tool %s]",
		maskPrefix, formatByteSize(textLen), lines, tr.ToolCallID,
	)
}

func formatByteSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KiB", float64(n)/1024)
}

// applyMask 将匹配的 ToolResultMessage 替换为短占位，并将此前助手用量标为过时。
func applyMask(messages []Message, items []MaskedTool) []Message {
	byID := make(map[string]string, len(items))
	for _, item := range items {
		byID[item.ToolCallID] = item.Placeholder
	}
	var out []Message
	for i, m := range messages {
		tr, ok := m.(ToolResultMessage)
		if !ok || hasImageContent(tr.Content) {
			continue
		}
		placeholder, masked := byID[tr.ToolCallID]
		if !masked {
			continue
		}
		if out == nil {
			out = slices.Clone(messages)
		}
		tr.Content = []Content{TextContent{Text: placeholder}}
		out[i] = tr
	}
	if out == nil {
		return messages
	}
	for i, m := range out {
		if am, ok := m.(AssistantMessage); ok && !am.usageStale {
			am.usageStale = true
			out[i] = am
		}
	}
	return out
}
