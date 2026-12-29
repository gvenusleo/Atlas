package kit

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gvenusleo/atlas/internal/protocol"
)

const (
	ByProject = ""
	ByTime    = "time"
	ByAgent   = "agent"
	ByStatus  = "status"
	ByGroup   = "group"
	ByRecent  = "recent"

	Compact  = "compact"
	Detailed = "detailed"

	FilterRunning  = "running"
	FilterUnread   = "unread"
	FilterFailed   = "failed"
	FilterArchived = "archived"

	RepositoryGroupPrefix = "git:"
)

// SidebarView 的零值保留原来的项目视图。筛选只影响本次浏览。
type SidebarView struct {
	Mode           string `json:"mode,omitempty"`
	Density        string `json:"density,omitempty"`
	RecentProjects bool   `json:"recent_projects,omitzero"`
	Filter         string `json:"-"`
}

// SidebarModes 返回当前可选的分组模式：仅在存在多种 Agent（或当前已停留在按 Agent 视图）
// 时展示「按 Agent」，避免删空外部会话后当前模式变成无勾选项。
func SidebarModes(infos []protocol.SessionInfo, currentMode string) []string {
	modes := []string{ByProject, ByTime}
	if currentMode == ByAgent || hasMultipleAgents(infos) {
		modes = append(modes, ByAgent)
	}
	return append(modes, ByStatus, ByGroup, ByRecent)
}

func hasMultipleAgents(infos []protocol.SessionInfo) bool {
	first, seen := "", false
	for _, info := range infos {
		if info.Archived {
			continue
		}
		if !seen {
			first, seen = info.AgentID, true
		} else if info.AgentID != first {
			return true
		}
	}
	if seen {
		return false
	}
	// 全部会话均已归档时退回全量判断，使归档视图内仍可按 Agent 区分。
	for _, info := range infos {
		if info.AgentID != infos[0].AgentID {
			return true
		}
	}
	return false
}

func HasArchived(infos []protocol.SessionInfo) bool {
	for _, info := range infos {
		if info.Archived {
			return true
		}
	}
	return false
}

func (v SidebarView) ModeLabel() string {
	switch v.Mode {
	case ByTime:
		return "按时间"
	case ByAgent:
		return "按 Agent"
	case ByStatus:
		return "按状态"
	case ByGroup:
		return "自定义组"
	case ByRecent:
		return "最近更新"
	default:
		return "按项目"
	}
}

func SidebarFilters() []string {
	return []string{"", FilterRunning, FilterUnread, FilterFailed, FilterArchived}
}

func (v SidebarView) FilterLabel() string {
	switch v.Filter {
	case FilterRunning:
		return "运行中"
	case FilterUnread:
		return "未读"
	case FilterFailed:
		return "异常"
	case FilterArchived:
		return "已归档"
	default:
		return "全部会话"
	}
}

func (v SidebarView) matches(info protocol.SessionInfo) bool {
	if info.Archived != (v.Filter == FilterArchived) {
		return false
	}
	switch v.Filter {
	case FilterRunning:
		return info.Running
	case FilterUnread:
		return info.Unread
	case FilterFailed:
		return info.Failed
	}
	return true
}

func RunningCount(infos []protocol.SessionInfo) int {
	n := 0
	for _, info := range infos {
		if info.Running && !info.Archived {
			n++
		}
	}
	return n
}

func CustomGroups(infos []protocol.SessionInfo) []string {
	names := make(map[string]bool)
	for _, info := range infos {
		if info.Group != "" {
			names[info.Group] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

const GroupSessionLimit = 8

// SidebarPage 分批展开历史，避免平铺视图一次挂载全部会话。选中的旧会话仍然可见。
func SidebarPage(infos []protocol.SessionInfo, selectedID string, pages int) []protocol.SessionInfo {
	limit := min(len(infos), GroupSessionLimit+50*pages)
	visible := infos[:limit]
	if selectedID != "" {
		for _, info := range infos[limit:] {
			if info.SessionID == selectedID {
				return append(slices.Clone(visible), info)
			}
		}
	}
	return visible
}

// SidebarGroup 只有项目组可以将菜单操作作用于工作目录。
type SidebarGroup struct {
	Key, Title, Cwd, Custom string
	Project                 bool
	Infos                   []protocol.SessionInfo
	Running, Unread, Failed int
}

// Groups 保留快照的更新时间顺序，置顶会话只进入一个分区。手动项目顺序独立于筛选结果。
func (v SidebarView) Groups(
	infos []protocol.SessionInfo, order []string, now time.Time,
) []SidebarGroup {
	var groups []SidebarGroup
	index := make(map[string]int)
	var ranks map[string]int
	if v.Mode == ByProject && !v.RecentProjects {
		ranks = make(map[string]int, len(order))
		for i, key := range order {
			ranks[key] = i + 1
		}
	}
	for _, info := range infos {
		if !v.matches(info) {
			continue
		}
		group := v.group(info, now)
		i, ok := index[group.Key]
		if !ok {
			i = len(groups)
			index[group.Key] = i
			groups = append(groups, group)
		}
		g := &groups[i]
		g.Infos = append(g.Infos, info)
		if info.Running {
			g.Running++
		}
		if info.Failed {
			g.Failed++
		}
		if info.Unread {
			g.Unread++
		}
	}
	slices.SortStableFunc(groups, func(a, b SidebarGroup) int {
		return cmp.Compare(a.priority(ranks), b.priority(ranks))
	})
	return groups
}

func (g SidebarGroup) priority(ranks map[string]int) int {
	switch g.Key {
	case "pinned":
		return -1
	case "status:failed":
		return 1
	case "status:unread":
		return 2
	case "status:running":
		return 3
	case "status:other", "ungrouped":
		return 4
	}
	return ranks[g.Key]
}

func (v SidebarView) group(info protocol.SessionInfo, now time.Time) SidebarGroup {
	if info.Pinned && !info.Archived {
		return SidebarGroup{Key: "pinned", Title: "已置顶"}
	}
	switch v.Mode {
	case ByRecent:
		return SidebarGroup{Key: "recent"}
	case ByAgent:
		return SidebarGroup{Key: "agent:" + info.AgentID, Title: sidebarAgentName(info)}
	case ByGroup:
		if info.Group == "" {
			return SidebarGroup{Key: "ungrouped", Title: "未分组"}
		}
		return SidebarGroup{Key: "group:" + info.Group, Title: info.Group, Custom: info.Group}
	case ByTime:
		return dateGroup(info.UpdatedAt, now)
	case ByStatus:
		switch {
		case info.Running:
			return SidebarGroup{Key: "status:running", Title: "运行中"}
		case info.Failed:
			return SidebarGroup{Key: "status:failed", Title: "异常"}
		case info.Unread:
			return SidebarGroup{Key: "status:unread", Title: "未读"}
		default:
			return SidebarGroup{Key: "status:other", Title: "其他会话"}
		}
	}
	return SidebarGroup{
		Key:     cmp.Or(info.ProjectKey, info.Cwd),
		Title:   cmp.Or(info.ProjectName, DirShortName(info.Cwd)),
		Project: true,
		Cwd:     info.ProjectCwd,
	}
}

func dateGroup(at, now time.Time) SidebarGroup {
	// 按当地日历划分，夏令时切换当天并不总是 24 小时。
	year, month, day := now.Date()
	today := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(today):
		return SidebarGroup{Key: "date:today", Title: "今天"}
	case !at.Before(today.AddDate(0, 0, -1)):
		return SidebarGroup{Key: "date:yesterday", Title: "昨天"}
	case !at.Before(today.AddDate(0, 0, -6)):
		return SidebarGroup{Key: "date:week", Title: "过去 7 天"}
	case !at.Before(today.AddDate(0, 0, -29)):
		return SidebarGroup{Key: "date:month", Title: "过去 30 天"}
	default:
		return SidebarGroup{Key: "date:older", Title: "更早"}
	}
}

func sidebarAgentName(info protocol.SessionInfo) string {
	return cmp.Or(info.AgentName, info.AgentID, "Atlas")
}

func (v SidebarView) IsDetailed() bool {
	return v.Density == Detailed || v.Density == "" && v.Mode != ByProject
}

func (v SidebarView) Detail(info protocol.SessionInfo) string {
	if !v.IsDetailed() {
		return ""
	}
	var parts []string
	if v.Mode != ByProject || info.Pinned {
		parts = append(parts, cmp.Or(info.ProjectName, DirShortName(info.Cwd)))
	}
	if info.ProjectCwd != "" && info.ProjectCwd != info.Cwd {
		if dir := DirShortName(info.Cwd); dir != "" && !slices.Contains(parts, dir) {
			parts = append(parts, dir)
		}
	}
	if info.Branch != "" && !slices.Contains(parts, info.Branch) {
		parts = append(parts, info.Branch)
	}
	if (v.Mode != ByAgent || info.Pinned) && (info.AgentID != "" || len(parts) == 0) {
		parts = append(parts, sidebarAgentName(info))
	}
	return strings.Join(parts, " · ")
}
