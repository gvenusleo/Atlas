package hub

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log"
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

func (idx *sessionIndex) upsert(entry indexedSession, titleExplicit bool) {
	if !validIndexEntry(entry) {
		return
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.unhideLocked(entry.AgentID, entry.SessionID)
	idx.upsertLocked(entry, titleExplicit)
	idx.saveLocked()
}

func (idx *sessionIndex) upsertLocked(entry indexedSession, titleExplicit bool) {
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
		return
	}
	idx.items = append(idx.items, entry)
}

// syncAgent 批量合并单个外部 Agent 的远端会话列表并一次性落盘；
// 仅在全量且完整（未因分页截断）同步时清理已不存在的条目，并跳过本地隐藏的会话。
func (idx *sessionIndex) syncAgent(
	agentID, cwd string, complete bool, entries []indexedSession,
) {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	hidden := idx.hidden[agentID]
	if cwd == "" && complete {
		present := make(map[string]bool, len(entries))
		for _, e := range entries {
			if validIndexEntry(e) {
				present[e.SessionID] = true
			}
		}
		idx.items = slices.DeleteFunc(idx.items, func(it indexedSession) bool {
			return it.AgentID == agentID && (!present[it.SessionID] || hidden[it.SessionID])
		})
		for id := range hidden {
			if !present[id] {
				delete(hidden, id)
			}
		}
		if len(hidden) == 0 {
			delete(idx.hidden, agentID)
		}
	}
	for _, e := range entries {
		if validIndexEntry(e) && !hidden[e.SessionID] {
			idx.upsertLocked(e, e.Title != "")
		}
	}
	idx.saveLocked()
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

func (idx *sessionIndex) isHidden(agentID, remoteID string) bool {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return idx.hidden[agentID][remoteID]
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
