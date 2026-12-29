package hub

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"uuid"

	"github.com/gvenusleo/atlas/internal/protocol"
)

type sessionMarks struct {
	Pinned     bool   `json:"pinned,omitzero"`
	Archived   bool   `json:"archived,omitzero"`
	Group      string `json:"group,omitempty"`
	Unread     bool   `json:"unread,omitzero"`
	Failed     bool   `json:"failed,omitzero"`
	ActivityID string `json:"activityId,omitempty"`
}

type sessionOrganization struct {
	mu      sync.RWMutex
	path    string
	marks   map[string]sessionMarks
	loadErr error
}

func loadSessionOrganization(dir string) *sessionOrganization {
	o := &sessionOrganization{marks: make(map[string]sessionMarks)}
	if dir == "" {
		o.loadErr = errors.New("无法确定会话整理信息目录")
		return o
	}
	o.path = filepath.Join(dir, "session-organization.json")
	data, err := os.ReadFile(o.path)
	if errors.Is(err, os.ErrNotExist) {
		return o
	}
	var marks map[string]sessionMarks
	if err == nil {
		err = json.Unmarshal(data, &marks)
	}
	if err != nil {
		// 保留损坏的文件，避免下一轮结束时用不完整的快照覆盖它。
		o.loadErr = fmt.Errorf("读取会话整理信息失败：%w", err)
		log.Print(o.loadErr)
	} else if marks != nil {
		o.marks = marks
	}
	return o
}

func (o *sessionOrganization) populate(infos []protocol.SessionInfo) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	for i := range infos {
		info := &infos[i]
		m := o.marks[info.SessionID]
		info.Pinned, info.Archived, info.Group = m.Pinned, m.Archived, m.Group
		info.Unread, info.Failed, info.ActivityID = m.Unread, m.Failed, m.ActivityID
	}
}

// 单次写入覆盖整个变更集，整组改名也只替换一次文件。调用方持有写锁。
func (o *sessionOrganization) saveLocked(next map[string]sessionMarks) error {
	if o.loadErr != nil {
		return o.loadErr
	}
	if err := saveSessionJSON(o.path, next); err != nil {
		return fmt.Errorf("保存会话整理信息失败：%w", err)
	}
	o.marks = next
	return nil
}

func (o *sessionOrganization) setLocked(id string, m sessionMarks) (bool, error) {
	if o.marks[id] == m {
		return false, o.loadErr
	}
	next := maps.Clone(o.marks)
	if m == (sessionMarks{}) {
		delete(next, id)
	} else {
		next[id] = m
	}
	return true, o.saveLocked(next)
}

func (o *sessionOrganization) renameGroupLocked(from, to string) (bool, error) {
	if from == to {
		return false, o.loadErr
	}
	if to != "" {
		for _, m := range o.marks {
			if m.Group == to {
				return false, errors.New("已存在同名组")
			}
		}
	}
	next := maps.Clone(o.marks)
	changed := false
	for id, m := range next {
		if m.Group == from {
			m.Group = to
			next[id] = m
			changed = true
		}
	}
	if !changed {
		return false, o.loadErr
	}
	return true, o.saveLocked(next)
}

func (c *conn) OrganizeSession(ctx context.Context, req protocol.OrganizeSessionRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if req.RenameGroupTo != nil {
		if req.SessionID != "" || req.Group == nil || strings.TrimSpace(*req.Group) == "" ||
			req.Pinned != nil || req.Archived != nil || req.ReadActivityID != "" {
			return errors.New("请指定要重命名的组和新组名")
		}
		return c.hub.SaveSessionOrganization(req)
	}
	if _, _, external := parseSessionID(req.SessionID); external {
		return c.hub.SaveSessionOrganization(req)
	}
	return c.builtin.OrganizeSession(ctx, req)
}

// SaveSessionOrganization 在锁外广播，重复请求和过期的已读确认不触发刷新。
func (h *Hub) SaveSessionOrganization(req protocol.OrganizeSessionRequest) error {
	h.organization.mu.Lock()
	changed, err := h.organizeLocked(req)
	h.organization.mu.Unlock()
	if err == nil && changed {
		h.broadcastSessionList(nil, req.SessionID, false)
	}
	return err
}

func (h *Hub) organizeLocked(req protocol.OrganizeSessionRequest) (bool, error) {
	o := h.organization
	if req.RenameGroupTo != nil {
		return o.renameGroupLocked(strings.TrimSpace(*req.Group), strings.TrimSpace(*req.RenameGroupTo))
	}
	if agentID, remoteID, external := parseSessionID(req.SessionID); external {
		if _, found := h.index.find(agentID, remoteID); !found {
			return false, protocol.ErrNotFound
		}
		if req.Archived != nil && *req.Archived {
			cli, err := h.client(agentID)
			if err != nil {
				return false, err
			}
			if cli.RunningSessions()[remoteID] {
				return false, protocol.ErrBusy
			}
		}
	}
	m := o.marks[req.SessionID]
	if req.Pinned != nil {
		m.Pinned = *req.Pinned
	}
	if req.Archived != nil {
		m.Archived = *req.Archived
	}
	if m.Archived {
		m.Pinned = false
	}
	if req.Group != nil {
		m.Group = strings.TrimSpace(*req.Group)
	}
	if req.ReadActivityID != "" && req.ReadActivityID == m.ActivityID {
		m.Unread = false
	}
	return o.setLocked(req.SessionID, m)
}

// RecordSessionRun 只处理主会话的启停和连续两轮的交接。运行通知由后端发送一次。
func (h *Hub) RecordSessionRun(id string, run protocol.RunStateUpdate) {
	o := h.organization
	o.mu.Lock()
	m := o.marks[id]
	if run.Running {
		m.Archived, m.Failed = false, false
	}
	if !run.Running || run.PreviousRunID != 0 {
		m.ActivityID = uuid.NewV7().String()
		m.Unread = true
		m.Failed = run.Error != "" || run.Invalidated
	}
	_, err := o.setLocked(id, m)
	o.mu.Unlock()
	if err != nil {
		log.Print(err)
	}
}

func (h *Hub) forgetSession(id string) error {
	o := h.organization
	o.mu.Lock()
	_, err := o.setLocked(id, sessionMarks{})
	o.mu.Unlock()
	return err
}
