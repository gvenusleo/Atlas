package hub

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const indexFile = "acp-sessions.json"

type indexedSession struct {
	SessionID string    `json:"session_id"`
	AgentID   string    `json:"agent_id"`
	Cwd       string    `json:"cwd"`
	Title     string    `json:"title,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	CanReload bool      `json:"can_reload,omitzero"`
}

type indexDoc struct {
	Sessions []indexedSession    `json:"sessions,omitempty"`
	Hidden   map[string][]string `json:"hidden,omitempty"`
}

// sessionIndex 维护 ~/.atlas/acp-sessions.json，供应用启动时零延迟展示外部会话，
// 并为不支持 session/list 的外部 Agent 兜底记住历史会话，同时记录本地隐藏的远端会话。
type sessionIndex struct {
	path string

	mu     sync.Mutex
	items  []indexedSession
	hidden map[string]map[string]bool
}

func loadSessionIndex(dir string) *sessionIndex {
	idx := &sessionIndex{hidden: make(map[string]map[string]bool)}
	if dir == "" {
		return idx
	}
	idx.path = filepath.Join(dir, indexFile)
	data, err := os.ReadFile(idx.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("读取外部会话索引失败: %v", err)
		}
		return idx
	}
	var doc indexDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		log.Printf("解析外部会话索引失败，将忽略旧索引: %v", err)
		return idx
	}
	for _, it := range doc.Sessions {
		if validIndexEntry(it) {
			idx.items = append(idx.items, it)
		}
	}
	for agentID, ids := range doc.Hidden {
		if agentID == "" || strings.ContainsRune(agentID, ':') || len(ids) == 0 {
			continue
		}
		set := make(map[string]bool, len(ids))
		for _, id := range ids {
			if id != "" {
				set[id] = true
			}
		}
		if len(set) > 0 {
			idx.hidden[agentID] = set
		}
	}
	return idx
}

func validIndexEntry(it indexedSession) bool {
	return it.SessionID != "" && it.AgentID != "" && !strings.ContainsRune(it.AgentID, ':')
}

func (idx *sessionIndex) upsert(entry indexedSession, titleExplicit bool) bool {
	if !validIndexEntry(entry) {
		return false
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.unhideLocked(entry.AgentID, entry.SessionID)
	created := idx.upsertLocked(entry, titleExplicit)
	idx.saveLocked()
	return created
}

func (idx *sessionIndex) upsertLocked(entry indexedSession, titleExplicit bool) bool {
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = time.Now()
	}
	i := slices.IndexFunc(idx.items, func(it indexedSession) bool {
		return it.AgentID == entry.AgentID && it.SessionID == entry.SessionID
	})
	if i >= 0 {
		if entry.Title == "" && !titleExplicit {
			entry.Title = idx.items[i].Title
		}
		if entry.Cwd == "" {
			entry.Cwd = idx.items[i].Cwd
		}
		idx.items[i] = entry
		return false
	}
	idx.items = append(idx.items, entry)
	return true
}

// hiddenSet 返回指定外部 Agent 的隐藏会话集合快照，避免在循环里反复加锁。
func (idx *sessionIndex) hiddenSet(agentID string) map[string]bool {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return maps.Clone(idx.hidden[agentID])
}

// syncAgent 批量合并单个外部 Agent 的远端会话列表，仅在条目或隐藏集实际变化时落盘；
// 仅在全量且完整（未因分页截断）同步时清理已不存在的条目，并跳过本地隐藏的会话。
func (idx *sessionIndex) syncAgent(
	agentID, cwd string, complete bool, entries []indexedSession,
) {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	hidden := idx.hidden[agentID]
	changed := false
	if cwd == "" && complete {
		changed = idx.pruneAgentLocked(agentID, hidden, entries)
	}
	pos := make(map[string]int, len(idx.items))
	for i, it := range idx.items {
		if it.AgentID == agentID {
			pos[it.SessionID] = i
		}
	}
	for _, e := range entries {
		if !validIndexEntry(e) || hidden[e.SessionID] {
			continue
		}
		if i, ok := pos[e.SessionID]; ok {
			prev := idx.items[i]
			e.Title = cmp.Or(e.Title, prev.Title)
			e.Cwd = cmp.Or(e.Cwd, prev.Cwd)
			// 远端未提供更新时间时沿用已有非零时间，避免每次同步触发无意义落盘；旧条目为零时补齐一次。
			if e.UpdatedAt.IsZero() {
				if !prev.UpdatedAt.IsZero() {
					e.UpdatedAt = prev.UpdatedAt
				} else {
					e.UpdatedAt = time.Now()
				}
			}
			if prev.Title != e.Title || prev.Cwd != e.Cwd ||
				prev.CanReload != e.CanReload || !prev.UpdatedAt.Equal(e.UpdatedAt) {
				idx.items[i] = e
				changed = true
			}
			continue
		}
		if e.UpdatedAt.IsZero() {
			e.UpdatedAt = time.Now()
		}
		pos[e.SessionID] = len(idx.items)
		idx.items = append(idx.items, e)
		changed = true
	}
	if changed {
		idx.saveLocked()
	}
}

func (idx *sessionIndex) pruneAgentLocked(
	agentID string, hidden map[string]bool, entries []indexedSession,
) bool {
	present := make(map[string]bool, len(entries))
	for _, e := range entries {
		if validIndexEntry(e) {
			present[e.SessionID] = true
		}
	}
	changed := false
	before := len(idx.items)
	idx.items = slices.DeleteFunc(idx.items, func(it indexedSession) bool {
		return it.AgentID == agentID && (!present[it.SessionID] || hidden[it.SessionID])
	})
	if len(idx.items) != before {
		changed = true
	}
	for id := range hidden {
		if !present[id] {
			delete(hidden, id)
			changed = true
		}
	}
	if len(hidden) == 0 && idx.hidden[agentID] != nil {
		delete(idx.hidden, agentID)
	}
	return changed
}

func (idx *sessionIndex) hide(agentID, remoteID string) {
	if agentID == "" || remoteID == "" {
		return
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.items = slices.DeleteFunc(idx.items, func(it indexedSession) bool {
		return it.AgentID == agentID && it.SessionID == remoteID
	})
	if idx.hidden[agentID] == nil {
		idx.hidden[agentID] = make(map[string]bool)
	}
	idx.hidden[agentID][remoteID] = true
	idx.saveLocked()
}

func (idx *sessionIndex) unhide(agentID, remoteID string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.unhideLocked(agentID, remoteID) {
		idx.saveLocked()
	}
}

func (idx *sessionIndex) unhideLocked(agentID, remoteID string) bool {
	set := idx.hidden[agentID]
	if !set[remoteID] {
		return false
	}
	delete(set, remoteID)
	if len(set) == 0 {
		delete(idx.hidden, agentID)
	}
	return true
}

func (idx *sessionIndex) remove(agentID, remoteID string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	before := len(idx.items)
	idx.items = slices.DeleteFunc(idx.items, func(it indexedSession) bool {
		return it.AgentID == agentID && it.SessionID == remoteID
	})
	unhid := idx.unhideLocked(agentID, remoteID)
	if len(idx.items) != before || unhid {
		idx.saveLocked()
	}
}

func (idx *sessionIndex) find(agentID, remoteID string) (indexedSession, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	for _, it := range idx.items {
		if it.AgentID == agentID && it.SessionID == remoteID {
			return it, true
		}
	}
	return indexedSession{}, false
}

func (idx *sessionIndex) list() []indexedSession {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return slices.Clone(idx.items)
}

func (idx *sessionIndex) saveLocked() {
	if idx.path == "" {
		return
	}
	target := idx.path
	if realPath, err := filepath.EvalSymlinks(target); err == nil {
		target = realPath
	}
	doc := indexDoc{Sessions: idx.items}
	if len(idx.hidden) > 0 {
		doc.Hidden = make(map[string][]string, len(idx.hidden))
		for agentID, set := range idx.hidden {
			if len(set) == 0 {
				continue
			}
			ids := make([]string, 0, len(set))
			for id := range set {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			doc.Hidden[agentID] = ids
		}
	}
	data, err := json.Marshal(doc,
		json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		log.Printf("编码外部会话索引失败: %v", err)
		return
	}
	data = append(data, '\n')
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("创建外部会话索引目录失败: %v", err)
		return
	}
	tmp, err := os.CreateTemp(dir, ".acp-sessions-*")
	if err != nil {
		log.Printf("创建外部会话索引临时文件失败: %v", err)
		return
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		log.Printf("写入外部会话索引失败: %v", err)
		return
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		log.Printf("替换外部会话索引失败: %v", err)
	}
}
