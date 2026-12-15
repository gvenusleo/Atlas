package acpclient

import (
	"cmp"
	"slices"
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
	entries, oldest := s.snapshotHistoryPage(before, limit)
	if len(entries) == 0 {
		return protocol.ListHistoryResponse{}, nil
	}
	updates := make([]protocol.Update, len(entries))
	for i, e := range entries {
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
	entries, _ := s.snapshotHistoryPage(before, 0)
	if len(entries) == 0 {
		return protocol.ListUserMessagesResponse{}, nil
	}
	var messages []protocol.UserMessageSummary
	lastUserMsg := ""
	for _, e := range entries {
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

// snapshotHistoryPage 只读合成历史与在途流式缓冲的尾部窗口，不冲刷 pending 状态以免切碎流式消息。
func (s *session) snapshotHistoryPage(before int64, limit int) ([]historyEntry, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, hasPending := s.pendingEntryLocked()
	if hasPending && before > 0 && pending.seq >= before {
		hasPending = false
	}
	end := len(s.history)
	if before > 0 {
		end, _ = slices.BinarySearchFunc(s.history, before, func(e historyEntry, target int64) int {
			return cmp.Compare(e.seq, target)
		})
	}
	total := end
	if hasPending {
		total++
	}
	if total == 0 {
		return nil, 0
	}
	hist := s.history[:end]
	start := 0
	if limit > 0 {
		count := 1
		i := total - 1
		for i > 0 {
			cur := pageEntryAt(hist, pending, i)
			prev := pageEntryAt(hist, pending, i-1)
			if !sameTextRun(prev.update, cur.update) {
				if count >= limit {
					break
				}
				count++
			}
			i--
		}
		start = alignPageStart(hist, pending, i)
	}
	out := make([]historyEntry, 0, total-start)
	if start < end {
		out = append(out, hist[start:end]...)
	}
	if hasPending {
		out = append(out, pending)
	}
	var oldest int64
	if start > 0 && len(out) > 0 {
		oldest = out[0].seq
	}
	return coalesceSplitText(out), oldest
}

func pageEntryAt(hist []historyEntry, pending historyEntry, idx int) historyEntry {
	if idx < len(hist) {
		return hist[idx]
	}
	return pending
}

// alignPageStart 避免分页边界把同一条用户消息的多个内容块（如文字与图片）截断。
func alignPageStart(hist []historyEntry, pending historyEntry, start int) int {
	u, ok := pageEntryAt(hist, pending, start).update.(protocol.UserMessageChunk)
	if !ok || u.MessageID == "" {
		return start
	}
	for start > 0 {
		prev, ok := pageEntryAt(hist, pending, start-1).update.(protocol.UserMessageChunk)
		if !ok || prev.MessageID != u.MessageID {
			break
		}
		start--
	}
	return start
}

func sameTextRun(a, b protocol.Update) bool {
	switch ua := a.(type) {
	case protocol.AgentMessageChunk:
		ub, ok := b.(protocol.AgentMessageChunk)
		return ok && ua.MessageID == ub.MessageID &&
			ua.Content.Type == protocol.ContentText && ub.Content.Type == protocol.ContentText
	case protocol.AgentThoughtChunk:
		ub, ok := b.(protocol.AgentThoughtChunk)
		return ok && ua.MessageID == ub.MessageID &&
			ua.Content.Type == protocol.ContentText && ub.Content.Type == protocol.ContentText
	case protocol.UserMessageChunk:
		ub, ok := b.(protocol.UserMessageChunk)
		return ok && ua.MessageID == ub.MessageID && ua.Skill == "" && ub.Skill == "" &&
			ua.Content.Type == protocol.ContentText && ub.Content.Type == protocol.ContentText
	}
	return false
}

// coalesceSplitText 原地合并因流式过程中调用 OpenSession 冲刷缓冲而相邻分裂的同消息文本分片。
// 无分裂时零分配直接返回原切片。
func coalesceSplitText(entries []historyEntry) []historyEntry {
	hasSplit := false
	for i := 1; i < len(entries); i++ {
		if sameTextRun(entries[i-1].update, entries[i].update) {
			hasSplit = true
			break
		}
	}
	if !hasSplit {
		return entries
	}
	n := 0
	for i := 0; i < len(entries); {
		j := i + 1
		for j < len(entries) && sameTextRun(entries[i].update, entries[j].update) {
			j++
		}
		if j == i+1 {
			entries[n] = entries[i]
		} else {
			entries[n] = mergeTextRun(entries[i:j])
		}
		n++
		i = j
	}
	clear(entries[n:])
	return entries[:n]
}

func mergeTextRun(run []historyEntry) historyEntry {
	var b strings.Builder
	switch u := run[0].update.(type) {
	case protocol.AgentMessageChunk:
		lastAt := u.At
		for _, e := range run {
			cur := e.update.(protocol.AgentMessageChunk)
			b.WriteString(cur.Content.Text)
			if !cur.At.IsZero() {
				lastAt = cur.At
			}
		}
		u.Content = protocol.Text(b.String())
		u.At = lastAt
		return historyEntry{seq: run[len(run)-1].seq, update: u}
	case protocol.AgentThoughtChunk:
		for _, e := range run {
			b.WriteString(e.update.(protocol.AgentThoughtChunk).Content.Text)
		}
		u.Content = protocol.Text(b.String())
		return historyEntry{seq: run[len(run)-1].seq, update: u}
	case protocol.UserMessageChunk:
		for _, e := range run {
			b.WriteString(e.update.(protocol.UserMessageChunk).Content.Text)
		}
		u.Content = protocol.Text(b.String())
		return historyEntry{seq: run[len(run)-1].seq, update: u}
	}
	return run[0]
}
