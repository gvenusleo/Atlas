package main

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gvenusleo/atlas/internal/agent"
	"github.com/gvenusleo/atlas/internal/store"
)

type pagedPayload struct {
	SessionID      string `json:"session_id"`
	Header         string `json:"header"`
	Body           string `json:"-"`
	Offset         int    `json:"offset"`
	ByteOffset     int    `json:"byte_offset,omitzero"`
	Limit          int    `json:"limit"`
	TotalLines     int    `json:"total_lines"`
	NextOffset     int    `json:"next_offset,omitzero"`
	NextByteOffset int    `json:"next_byte_offset,omitzero"`
	Truncated      bool   `json:"truncated,omitzero"`
	Content        string `json:"content"`
	NextCmd        string `json:"-"`
	ExtraNote      string `json:"-"`
}

func printListText(
	w io.Writer, sessionID string, page []historyItem, total, start, end, limit int,
	nextCmd string,
) {
	if total == 0 {
		fmt.Fprintf(w, "会话 %s 没有匹配的历史记录\n", shortSessionID(sessionID))
		return
	}
	if len(page) == 0 {
		fmt.Fprintf(w, "会话 %s 历史目录（共 %d 条，偏移 %d 超出范围）\n",
			shortSessionID(sessionID), total, start)
		return
	}
	fmt.Fprintf(w, "会话 %s 历史目录（共 %d 条，显示 %d..%d）：\n",
		shortSessionID(sessionID), total, start+1, end)
	for _, item := range page {
		ts := "--:--:--"
		if !item.Timestamp.IsZero() {
			ts = item.Timestamp.Local().Format("15:04:05")
		}
		meta := formatListMeta(item)
		if meta != "" {
			meta += "  "
		}
		fmt.Fprintf(w, "#%-4d %s  %-11s  %s%s\n",
			item.Seq, ts, listKindLabel(item.Kind), meta, item.Preview)
	}
	if end < total {
		fmt.Fprintf(w, "提示：还有 %d 条，继续查看请运行：%s --offset %d --limit %d\n",
			total-end, nextCmd, end, limit)
	}
	fmt.Fprintln(w, "提示：查看原文请运行 atlas history show <seq> 或 atlas history tool <call_id>")
}

func formatListMeta(item historyItem) string {
	switch item.Kind {
	case "assistant":
		if len(item.Calls) > 0 {
			return "[calls: " + strings.Join(item.Calls, ", ") + "]"
		}
	case "tool_result":
		var tags []string
		if item.IsError {
			tags = append(tags, "error")
		}
		if item.Images > 0 {
			tags = append(tags, fmt.Sprintf("图片×%d", item.Images))
		}
		tagStr := ""
		if len(tags) > 0 {
			tagStr = " [" + strings.Join(tags, ", ") + "]"
		}
		return fmt.Sprintf("%s%s (call_id=%s, %s, %d 行)",
			item.ToolName, tagStr, item.ToolCallID, formatBytes(item.Bytes), item.Lines)
	case "user":
		if item.Images > 0 {
			return fmt.Sprintf("[图片×%d]", item.Images)
		}
	case "subagent_notification":
		if sub := item.Subagent; sub != nil {
			var parts []string
			if sub.Title != "" {
				parts = append(parts, sub.Title)
			}
			parts = append(parts, fmt.Sprintf("id=%s, status=%s", sub.SessionID, sub.Status))
			if sub.Requests > 0 {
				parts = append(parts, fmt.Sprintf("%d 步", sub.Requests))
			}
			return "[" + strings.Join(parts, ", ") + "]"
		}
	}
	return ""
}

func listKindLabel(kind string) string {
	if kind == "subagent_notification" {
		return "subagent"
	}
	return kind
}

func printSearchMatch(w io.Writer, item historyItem, snippets []string) {
	meta := formatListMeta(item)
	if meta != "" {
		meta = " " + meta
	}
	fmt.Fprintf(w, "- #%d %s%s\n", item.Seq, item.Kind, meta)
	for _, snip := range snippets {
		fmt.Fprintf(w, "  %s\n", strings.ReplaceAll(snip, "\n", "\n  "))
	}
}

func writePagedBody(stdout, stderr io.Writer, jsonOut bool, p pagedPayload) int {
	var lines []string
	if p.Body != "" {
		lines = strings.Split(p.Body, "\n")
	}
	p.TotalLines = len(lines)
	start := min(p.Offset-1, len(lines))
	if p.ByteOffset > 0 {
		return writeBytePagedLine(stdout, stderr, jsonOut, p, lines, start)
	}
	end := start + min(p.Limit, len(lines)-start)
	var b strings.Builder
	actualEnd := start
	for i := start; i < end; i++ {
		line := lines[i]
		if i > start {
			if b.Len()+1+len(line) > maxOutputBytes {
				p.Truncated = true
				break
			}
			b.WriteByte('\n')
		} else if len(line) > maxOutputBytes {
			cut := utf8CutIndex(line, maxOutputBytes)
			b.WriteString(line[:cut])
			p.Truncated = true
			p.NextByteOffset = cut
			actualEnd = i + 1
			break
		}
		b.WriteString(line)
		actualEnd = i + 1
	}
	if actualEnd < len(lines) {
		p.Truncated = true
		p.NextOffset = actualEnd + 1
	}
	p.Content = b.String()
	if jsonOut {
		return writeJSONOut(stdout, stderr, p)
	}
	printPagedText(stdout, p, start, actualEnd)
	return 0
}

func writeBytePagedLine(
	stdout, stderr io.Writer, jsonOut bool, p pagedPayload, lines []string, start int,
) int {
	if start >= len(lines) {
		if jsonOut {
			return writeJSONOut(stdout, stderr, p)
		}
		fmt.Fprintf(stdout, "%s（共 %d 行，偏移 %d 超出范围）\n", p.Header, p.TotalLines, p.Offset)
		return 0
	}
	line := lines[start]
	bo := p.ByteOffset
	for bo < len(line) && !utf8.RuneStart(line[bo]) {
		bo++
	}
	if bo >= len(line) {
		if jsonOut {
			return writeJSONOut(stdout, stderr, p)
		}
		fmt.Fprintf(stdout, "%s（第 %d 行共 %d B，字节偏移 %d 超出范围）\n",
			p.Header, p.Offset, len(line), p.ByteOffset)
		return 0
	}
	rest := line[bo:]
	if len(rest) > maxOutputBytes {
		cut := utf8CutIndex(rest, maxOutputBytes)
		p.Content = rest[:cut]
		p.Truncated = true
		p.NextByteOffset = bo + cut
	} else {
		p.Content = rest
	}
	if start+1 < len(lines) {
		p.Truncated = true
		p.NextOffset = start + 2
	}
	if jsonOut {
		return writeJSONOut(stdout, stderr, p)
	}
	fmt.Fprintf(stdout, "%s（第 %d 行，字节 %d..%d / %d）：\n%s\n",
		p.Header, p.Offset, bo, bo+len(p.Content), len(line), p.Content)
	printPagedHints(stdout, p)
	return 0
}

func printPagedText(stdout io.Writer, p pagedPayload, start, actualEnd int) {
	switch {
	case p.TotalLines == 0:
		fmt.Fprintf(stdout, "%s（共 0 行）\n", p.Header)
	case start >= p.TotalLines:
		fmt.Fprintf(stdout, "%s（共 %d 行，偏移 %d 超出范围）\n", p.Header, p.TotalLines, p.Offset)
	default:
		fmt.Fprintf(stdout, "%s（共 %d 行，显示 %d..%d）：\n%s\n",
			p.Header, p.TotalLines, p.Offset, actualEnd, p.Content)
	}
	printPagedHints(stdout, p)
}

func printPagedHints(stdout io.Writer, p pagedPayload) {
	if p.NextByteOffset > 0 {
		fmt.Fprintf(stdout,
			"提示：单行超过 10 KiB，继续查看该行请运行：%s --offset %d --byte-offset %d --limit %d\n",
			p.NextCmd, p.Offset, p.NextByteOffset, p.Limit)
	} else if p.Truncated && p.NextOffset > 0 {
		fmt.Fprintf(stdout, "提示：输出已截断，继续查看请运行：%s --offset %d --limit %d\n",
			p.NextCmd, p.NextOffset, p.Limit)
	}
	if p.ExtraNote != "" {
		fmt.Fprintln(stdout, p.ExtraNote)
	}
}

func summarizeRecord(r store.Record, m agent.Message) historyItem {
	item := historyItem{Seq: r.Seq, Kind: r.Kind}
	switch v := m.(type) {
	case agent.SystemMessage:
		item.Timestamp = v.Timestamp
		switch v.Type {
		case agent.SystemMessageTypeMask:
			item.Preview = fmt.Sprintf("折叠 %d 个工具输出", len(v.Masked))
		case agent.SystemMessageTypeSubagent:
			if v.Subagent != nil {
				item.Subagent = new(*v.Subagent)
			}
			item.Preview = singleLine(v.Content, previewMaxRunes)
		default:
			item.Preview = singleLine(v.Content, previewMaxRunes)
		}
	case agent.UserMessage:
		item.Timestamp = v.Timestamp
		item.Images = countImages(v.Content)
		item.Preview = singleLine(agent.TextOf(v.Content), previewMaxRunes)
	case agent.AssistantMessage:
		item.Timestamp = v.Timestamp
		for _, c := range v.Content {
			if call, ok := c.(agent.ToolCall); ok {
				item.Calls = append(item.Calls, call.Name)
			}
		}
		item.Preview = singleLine(agent.TextOf(v.Content), previewMaxRunes)
	case agent.ToolResultMessage:
		item.Timestamp = v.Timestamp
		item.ToolName, item.ToolCallID, item.IsError = v.ToolName, v.ToolCallID, v.IsError
		item.Images = countImages(v.Content)
		text := formatContentBlocks(v.Content)
		item.Bytes, item.Lines = len(text), countLines(text)
		item.Preview = singleLine(text, previewMaxRunes)
	}
	return item
}

func formatFullRecord(r store.Record, m agent.Message) string {
	switch v := m.(type) {
	case agent.SystemMessage:
		switch v.Type {
		case agent.SystemMessageTypeMask:
			ids := make([]string, 0, len(v.Masked))
			for _, item := range v.Masked {
				ids = append(ids, item.ToolCallID)
			}
			return fmt.Sprintf("#%d [mask] 已折叠 %d 个工具输出：%s",
				r.Seq, len(v.Masked), strings.Join(ids, ", "))
		case agent.SystemMessageTypeSubagent:
			return formatFullSubagentRecord(r.Seq, v)
		}
		return fmt.Sprintf("#%d [%s]\n%s", r.Seq, r.Kind, v.Content)
	case agent.UserMessage:
		return fmt.Sprintf("#%d [user]\n%s", r.Seq, formatContentBlocks(v.Content))
	case agent.AssistantMessage:
		var parts []string
		for _, c := range v.Content {
			switch b := c.(type) {
			case agent.TextContent:
				if b.Text != "" {
					parts = append(parts, b.Text)
				}
			case agent.ToolCall:
				parts = append(parts, fmt.Sprintf("[call %s id=%s] %s",
					b.Name, b.ID, string(b.Arguments)))
			}
		}
		return fmt.Sprintf("#%d [assistant model=%s]\n%s",
			r.Seq, v.Model, strings.Join(parts, "\n"))
	case agent.ToolResultMessage:
		status := ""
		if v.IsError {
			status = " error"
		}
		return fmt.Sprintf("#%d [tool_result %s id=%s%s]\n%s",
			r.Seq, v.ToolName, v.ToolCallID, status, formatContentBlocks(v.Content))
	}
	return fmt.Sprintf("#%d [%s]", r.Seq, r.Kind)
}

func formatFullSubagentRecord(seq int64, v agent.SystemMessage) string {
	var parts []string
	if sub := v.Subagent; sub != nil {
		if sub.SessionID != "" {
			parts = append(parts, "id="+sub.SessionID)
		}
		if sub.Title != "" {
			parts = append(parts, "title="+sub.Title)
		}
		if sub.Status != "" {
			parts = append(parts, "status="+sub.Status)
		}
		if sub.Requests > 0 {
			parts = append(parts, fmt.Sprintf("requests=%d", sub.Requests))
		}
		if sub.DurationMS > 0 {
			d := (time.Duration(sub.DurationMS) * time.Millisecond).Round(time.Second)
			if d < time.Second {
				d = time.Second
			}
			parts = append(parts, "duration="+d.String())
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("#%d [subagent_notification]\n%s", seq, v.Content)
	}
	return fmt.Sprintf("#%d [subagent_notification %s]\n%s",
		seq, strings.Join(parts, " "), v.Content)
}

func messageSearchText(m agent.Message) string {
	switch v := m.(type) {
	case agent.SystemMessage:
		if v.Type == agent.SystemMessageTypeSubagent && v.Subagent != nil {
			return strings.Join([]string{
				v.Subagent.SessionID, v.Subagent.Title, v.Subagent.Status, v.Content,
			}, "\n")
		}
		return v.Content
	case agent.UserMessage:
		return formatContentBlocks(v.Content)
	case agent.AssistantMessage:
		var parts []string
		for _, c := range v.Content {
			switch b := c.(type) {
			case agent.TextContent:
				parts = append(parts, b.Text)
			case agent.ToolCall:
				parts = append(parts, fmt.Sprintf("%s %s", b.Name, string(b.Arguments)))
			}
		}
		return strings.Join(parts, "\n")
	case agent.ToolResultMessage:
		return formatContentBlocks(v.Content)
	}
	return ""
}

// findSnippets 定位命中行；三行上下文超长时改为围绕关键词位置开窗，保证摘要包含命中词。
func findSnippets(text, lowerQuery string) []string {
	lines := strings.Split(text, "\n")
	var out []string
	qRunes := len([]rune(lowerQuery))
	for i := 0; i < len(lines) && len(out) < snippetsPerMessage; i++ {
		lowerLine := strings.ToLower(lines[i])
		idx := strings.Index(lowerLine, lowerQuery)
		if idx < 0 {
			continue
		}
		start := max(0, i-1)
		end := min(len(lines), i+2)
		snip := strings.Join(lines[start:end], "\n")
		if utf8.RuneCountInString(snip) <= snippetMaxRunes {
			out = append(out, snip)
		} else {
			matchRune := utf8.RuneCountInString(lowerLine[:idx])
			out = append(out, windowAroundMatch(lines[i], matchRune, qRunes, snippetMaxRunes))
		}
		i = end - 1
	}
	return out
}

func windowAroundMatch(line string, matchRune, qRunes, maxRunes int) string {
	runes := []rune(line)
	if len(runes) <= maxRunes {
		return line
	}
	matchRune = min(matchRune, len(runes))
	before := max(0, (maxRunes-qRunes)/3)
	winStart := max(0, matchRune-before)
	winEnd := min(len(runes), winStart+maxRunes)
	if winEnd-winStart < maxRunes {
		winStart = max(0, winEnd-maxRunes)
	}
	var b strings.Builder
	if winStart > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[winStart:winEnd]))
	if winEnd < len(runes) {
		b.WriteString("…")
	}
	return b.String()
}

func formatContentBlocks(content []agent.Content) string {
	var parts []string
	for _, block := range content {
		switch b := block.(type) {
		case agent.TextContent:
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		case agent.ImageContent:
			parts = append(parts, fmt.Sprintf("[图片 %s]", cmp.Or(b.MIMEType, "image")))
		}
	}
	return strings.Join(parts, "\n")
}

func countImages(content []agent.Content) int {
	n := 0
	for _, block := range content {
		if _, ok := block.(agent.ImageContent); ok {
			n++
		}
	}
	return n
}

func parseSeqSpec(s string) (int64, int64, error) {
	if left, right, ok := strings.Cut(s, ".."); ok {
		from, err := strconv.ParseInt(left, 10, 64)
		if err != nil || from <= 0 {
			return 0, 0, fmt.Errorf("起始序号 %q 无效", left)
		}
		to, err := strconv.ParseInt(right, 10, 64)
		if err != nil || to < from {
			return 0, 0, fmt.Errorf("结束序号 %q 无效", right)
		}
		return from, to, nil
	}
	seq, err := strconv.ParseInt(s, 10, 64)
	if err != nil || seq <= 0 {
		return 0, 0, fmt.Errorf("序号 %q 无效", s)
	}
	return seq, seq, nil
}

func singleLine(s string, maxRunes int) string {
	return truncateRunes(strings.Join(strings.Fields(s), " "), maxRunes)
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func utf8CutIndex(s string, maxBytes int) int {
	if len(s) <= maxBytes {
		return len(s)
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return cut
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func formatBytes(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KiB", float64(n)/1024)
}

func shortSessionID(id string) string {
	runes := []rune(id)
	if len(runes) <= 12 {
		return id
	}
	return string(runes[:12]) + "…"
}

func writeJSONOut(stdout, stderr io.Writer, v any) int {
	data, err := json.Marshal(v, jsontext.WithIndent("  "))
	if err != nil {
		fmt.Fprintf(stderr, "序列化结果失败：%v\n", err)
		return 1
	}
	_, _ = stdout.Write(append(data, '\n'))
	return 0
}
