package acpclient

import (
	"strings"

	"github.com/gvenusleo/atlas/internal/protocol"
)

// ListHistory 返回已缓冲的外部会话历史；before > 0 时仅返回序号小于 before 的记录，
// limit > 0 时只返回最近一页并给出该页最早序号，供界面按需向前翻页。
func (c *Client) ListHistory(
	remoteID string, before int64, limit int,
) (protocol.ListHistoryResponse, error) {
	s, err := c.lookupSession(remoteID)
	if err != nil {
		return protocol.ListHistoryResponse{}, err
	}
	entries := s.snapshotHistory(before)
	if len(entries) == 0 {
		return protocol.ListHistoryResponse{}, nil
	}
	compacted := compactHistoryEntries(entries)
	var oldest int64
	if limit > 0 && len(compacted) > limit {
		start := len(compacted) - limit
		start = alignUserMessageStart(compacted, start)
		compacted = compacted[start:]
		if start > 0 {
			oldest = compacted[0].seq
		}
	}
	updates := make([]protocol.Update, len(compacted))
	for i, e := range compacted {
		if u, ok := e.update.(protocol.UserMessageChunk); ok {
			u.Seq = e.seq
			updates[i] = u
			continue
		}
		updates[i] = e.update
	}
	return protocol.ListHistoryResponse{Updates: updates, Oldest: oldest}, nil
}

// ListUserMessages 从已缓冲的外部会话历史提取用户消息摘要，供会话大纲展示与定位。
func (c *Client) ListUserMessages(
	remoteID string, before int64,
) (protocol.ListUserMessagesResponse, error) {
	s, err := c.lookupSession(remoteID)
	if err != nil {
		return protocol.ListUserMessagesResponse{}, err
	}
	entries := s.snapshotHistory(before)
	if len(entries) == 0 {
		return protocol.ListUserMessagesResponse{}, nil
	}
	compacted := compactHistoryEntries(entries)
	var messages []protocol.UserMessageSummary
	lastUserMsg := ""
	for _, e := range compacted {
		switch u := e.update.(type) {
		case protocol.UserMessageChunk:
			if u.Skill != "" {
				continue
			}
			if len(messages) == 0 || lastUserMsg == "" || lastUserMsg != u.MessageID {
				messages = append(messages, protocol.UserMessageSummary{Seq: e.seq, At: u.At})
				lastUserMsg = u.MessageID
			}
			cur := &messages[len(messages)-1]
			if u.Content.Type == protocol.ContentImage {
				cur.Images = true
			} else if u.Content.Text != "" {
				if cur.Text != "" {
					cur.Text += "\n"
				}
				cur.Text += u.Content.Text
			}
		case protocol.AgentMessageChunk:
			if len(messages) > 0 && strings.TrimSpace(u.Content.Text) != "" {
				messages[len(messages)-1].Reply = u.Content.Text
			}
		}
	}
	return protocol.ListUserMessagesResponse{Messages: messages}, nil
}

func (s *session) snapshotHistory(before int64) []historyEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]historyEntry, 0, len(s.history))
	for _, entry := range s.history {
		if before <= 0 || entry.seq < before {
			out = append(out, entry)
		}
	}
	return out
}

// alignUserMessageStart 避免分页边界把同一条用户消息的多个内容块（如文字与图片）拆开。
func alignUserMessageStart(entries []historyEntry, start int) int {
	u, ok := entries[start].update.(protocol.UserMessageChunk)
	if !ok || u.MessageID == "" {
		return start
	}
	for start > 0 {
		prev, ok := entries[start-1].update.(protocol.UserMessageChunk)
		if !ok || prev.MessageID != u.MessageID {
			break
		}
		start--
	}
	return start
}

// compactHistoryEntries 线性合并相邻的同消息文本分片，避免重放或流式碎块在内存和主线程放大开销。
func compactHistoryEntries(entries []historyEntry) []historyEntry {
	if len(entries) <= 1 {
		return entries
	}
	out := make([]historyEntry, 0, len(entries))
	for i := 0; i < len(entries); {
		next, merged := mergeRun(entries, i)
		out = append(out, merged)
		i = next
	}
	return out
}

func mergeRun(entries []historyEntry, start int) (int, historyEntry) {
	first := entries[start]
	switch u := first.update.(type) {
	case protocol.AgentMessageChunk:
		return mergeAgentChunks(entries, start, u)
	case protocol.AgentThoughtChunk:
		return mergeThoughtChunks(entries, start, u)
	case protocol.UserMessageChunk:
		return mergeUserChunks(entries, start, u)
	}
	return start + 1, first
}

func mergeAgentChunks(
	entries []historyEntry, start int, u protocol.AgentMessageChunk,
) (int, historyEntry) {
	if u.Content.Type != protocol.ContentText {
		return start + 1, entries[start]
	}
	end := start + 1
	for end < len(entries) {
		n, ok := entries[end].update.(protocol.AgentMessageChunk)
		if !ok || n.MessageID != u.MessageID || n.Content.Type != protocol.ContentText {
			break
		}
		end++
	}
	if end == start+1 {
		return end, entries[start]
	}
	var b strings.Builder
	lastAt := u.At
	for j := start; j < end; j++ {
		cur := entries[j].update.(protocol.AgentMessageChunk)
		b.WriteString(cur.Content.Text)
		if !cur.At.IsZero() {
			lastAt = cur.At
		}
	}
	u.Content = protocol.Text(b.String())
	u.At = lastAt
	return end, historyEntry{seq: entries[end-1].seq, update: u}
}

func mergeThoughtChunks(
	entries []historyEntry, start int, u protocol.AgentThoughtChunk,
) (int, historyEntry) {
	if u.Content.Type != protocol.ContentText {
		return start + 1, entries[start]
	}
	end := start + 1
	for end < len(entries) {
		n, ok := entries[end].update.(protocol.AgentThoughtChunk)
		if !ok || n.MessageID != u.MessageID || n.Content.Type != protocol.ContentText {
			break
		}
		end++
	}
	if end == start+1 {
		return end, entries[start]
	}
	var b strings.Builder
	for j := start; j < end; j++ {
		b.WriteString(entries[j].update.(protocol.AgentThoughtChunk).Content.Text)
	}
	u.Content = protocol.Text(b.String())
	return end, historyEntry{seq: entries[end-1].seq, update: u}
}

func mergeUserChunks(
	entries []historyEntry, start int, u protocol.UserMessageChunk,
) (int, historyEntry) {
	if u.Skill != "" || u.Content.Type != protocol.ContentText {
		return start + 1, entries[start]
	}
	end := start + 1
	for end < len(entries) {
		n, ok := entries[end].update.(protocol.UserMessageChunk)
		if !ok || n.MessageID != u.MessageID || n.Skill != "" ||
			n.Content.Type != protocol.ContentText {
			break
		}
		end++
	}
	if end == start+1 {
		return end, entries[start]
	}
	var b strings.Builder
	for j := start; j < end; j++ {
		b.WriteString(entries[j].update.(protocol.UserMessageChunk).Content.Text)
	}
	u.Content = protocol.Text(b.String())
	return end, historyEntry{seq: entries[end-1].seq, update: u}
}
