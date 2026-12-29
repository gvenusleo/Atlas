package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/workspace"
)

const repositoryGroupPrefix = workspace.RepositoryGroupPrefix

// group 汇集同一仓库或普通目录的会话。cwd 是可用于组标题菜单的目录。
type group struct {
	key   string
	cwd   string
	main  string
	title string
	infos []protocol.SessionInfo
}

type sessionList struct {
	infos     []protocol.SessionInfo
	groups    []group
	realCwds  map[string]string
	uncertain bool // 无法确认部分工作目录的仓库归属
}

func readSessionList(
	service protocol.Service, recoveries map[string]worktreeRecovery,
) (sessionList, error) {
	ctx := context.Background()
	list, err := service.ListSessions(ctx, protocol.ListSessionsRequest{All: true})
	if err != nil {
		return sessionList{}, err
	}
	return groupSessions(ctx, list.Sessions, recoveries), nil
}

// groupSessions 保持会话的更新时间顺序。同名的组用上一级目录区分。
func groupSessions(
	ctx context.Context, infos []protocol.SessionInfo, recoveries map[string]worktreeRecovery,
) sessionList {
	sources := make([]workspace.ProjectSource, len(infos))
	for i, info := range infos {
		r := recoveries[info.SessionID]
		sources[i] = workspace.ProjectSource{
			Cwd: info.Cwd, Common: r.Common, Main: r.Main, Branch: r.Branch,
		}
	}
	projects, uncertain := workspace.ResolveSessionProjects(ctx, sources)
	list := sessionList{infos: infos, realCwds: make(map[string]string), uncertain: uncertain}
	index := make(map[string]int)
	for i, p := range projects {
		info := &list.infos[i]
		info.ProjectKey, info.ProjectName = p.Key, p.Name
		info.ProjectCwd, info.Branch = p.Cwd, p.Branch
		if p.RealCwd != "" {
			list.realCwds[info.Cwd] = p.RealCwd
		}
		j, ok := index[p.Key]
		if !ok {
			j = len(list.groups)
			index[p.Key] = j
			list.groups = append(list.groups, group{
				key: p.Key, cwd: p.Cwd, main: p.Main, title: p.Name,
			})
		}
		list.groups[j].infos = append(list.groups[j].infos, *info)
	}
	return list
}

func canClearGroupFold(list sessionList, key string) bool {
	return !list.uncertain || !strings.HasPrefix(key, repositoryGroupPrefix)
}

// migrateSessionGroups 优先保留已有仓库组，其次是旧主工作树组，再取最靠前的旧组。
func migrateSessionGroups(list sessionList, order, collapsed []string) ([]string, []string) {
	aliases := sessionGroupAliases(list.groups)
	mainDirs := make(map[string]string, len(list.groups))
	origins := make(map[string]string, len(list.groups))
	for _, g := range list.groups {
		mainDirs[g.key] = g.main
	}
	for _, path := range order {
		if strings.HasPrefix(path, repositoryGroupPrefix) {
			origins[path] = path
			continue
		}
		key := aliases[path]
		main := mainDirs[key]
		if origins[key] == "" && main != "" && (path == main || list.realCwds[path] == main) {
			origins[key] = path
		}
	}
	var migrated []string
	for _, path := range order {
		key := aliases[path]
		if key == "" {
			migrated = append(migrated, path)
			continue
		}
		if origins[key] == "" {
			origins[key] = path
		}
		if origins[key] == path {
			migrated = append(migrated, key)
		}
	}
	var folded []string
	for _, path := range collapsed {
		if key := aliases[path]; key == "" {
			folded = append(folded, path)
		} else if origins[key] == path && !slices.Contains(collapsed, key) {
			folded = append(folded, key)
		}
	}
	return migrated, folded
}

// 目录被复用时，已有组标识或同时属于多组的路径无法用来推定旧组的归属。
func sessionGroupAliases(groups []group) map[string]string {
	aliases := make(map[string]string)
	for _, g := range groups {
		aliases[g.key] = ""
	}
	add := func(path, key string) {
		if previous, ok := aliases[path]; !ok {
			aliases[path] = key
		} else if previous != key {
			aliases[path] = ""
		}
	}
	for _, g := range groups {
		if !strings.HasPrefix(g.key, repositoryGroupPrefix) {
			continue
		}
		if g.main != "" {
			add(g.main, g.key)
		}
		for _, info := range g.infos {
			add(info.Cwd, g.key)
		}
	}
	return aliases
}
