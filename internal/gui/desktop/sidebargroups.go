package desktop

import (
	"cmp"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gvenusleo/atlas/internal/protocol"
	"github.com/gvenusleo/atlas/internal/shellenv"
)

const repositoryGroupPrefix = "git:"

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
	list := sessionList{infos: infos, realCwds: make(map[string]string)}
	commonDirs, repositories := list.readRepositories(ctx, recoveries)
	index := make(map[string]int)
	for _, info := range infos {
		record := recoveries[info.SessionID]
		common := cmp.Or(record.Common, commonDirs[info.Cwd])
		key, cwd, title := info.Cwd, info.Cwd, filepath.Base(info.Cwd)
		repo := repositories[common]
		if common != "" {
			key, cwd, title = repositoryGroupPrefix+common, repo.cwd, repo.title
		}
		i, ok := index[key]
		if !ok {
			i = len(list.groups)
			index[key] = i
			list.groups = append(list.groups, group{
				key: key, cwd: cwd, main: repo.main, title: title,
			})
		}
		list.groups[i].infos = append(list.groups[i].infos, info)
	}
	names := make(map[string]int, len(list.groups))
	for _, g := range list.groups {
		names[g.title]++
	}
	for i, g := range list.groups {
		if names[g.title] > 1 {
			path := cmp.Or(g.main, g.cwd, strings.TrimPrefix(g.key, repositoryGroupPrefix))
			list.groups[i].title = filepath.Base(filepath.Dir(path)) + "/" + g.title
		}
	}
	return list
}

type sessionRepository struct {
	main, cwd, title string
}

func (list *sessionList) readRepositories(
	ctx context.Context, recoveries map[string]worktreeRecovery,
) (map[string]string, map[string]sessionRepository) {
	commonDirs := make(map[string]string)
	repositories := make(map[string]sessionRepository)
	var env []string
	for _, info := range list.infos {
		if info.Cwd == "" || recoveries[info.SessionID].Common != "" {
			continue
		}
		if _, seen := commonDirs[info.Cwd]; seen {
			continue
		}
		if env == nil {
			env = sidebarGitEnvironment()
		}
		lookup, cancel := context.WithTimeout(ctx, worktreeReadTimeout)
		common, uncertain := readSessionCommonDir(lookup, info.Cwd, env)
		list.uncertain = list.uncertain || uncertain
		commonDirs[info.Cwd] = common
		if common != "" {
			list.realCwds[info.Cwd], _ = filepath.EvalSymlinks(info.Cwd)
			if repo := repositories[common]; repo.title == "" {
				repositories[common] = readSessionRepository(lookup, info.Cwd, common, env)
			}
		}
		cancel()
	}
	for _, info := range list.infos {
		record := recoveries[info.SessionID]
		if record.Common != "" && repositories[record.Common].title == "" {
			main := record.Main
			repo := sessionRepository{main: main, title: filepath.Base(cmp.Or(main, record.Common))}
			if !cwdMissing(main) {
				// 恢复记录可能比磁盘状态旧，先确认原目录仍属于原仓库。
				if env == nil {
					env = sidebarGitEnvironment()
				}
				lookup, cancel := context.WithTimeout(ctx, worktreeReadTimeout)
				actual, _ := readSessionCommonDir(lookup, main, env)
				if actual == record.Common {
					repo = readSessionRepository(lookup, main, actual, env)
				}
				cancel()
			}
			repositories[record.Common] = repo
		}
	}
	return commonDirs, repositories
}

func sidebarGitEnvironment() []string {
	env := slices.DeleteFunc(shellenv.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		// 这些变量可覆盖 Git 根据会话实际目录发现的仓库。
		switch strings.ToUpper(key) {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE",
			"GIT_PREFIX", "GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM",
			"GIT_CONFIG", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS":
			return true
		}
		return false
	})
	return append(env, "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
}

func sidebarGit(ctx context.Context, cwd string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", cwd}, args...)...)
	cmd.Env = env
	return cmd.Output()
}

func readSessionCommonDir(ctx context.Context, cwd string, env []string) (string, bool) {
	out, err := sidebarGit(ctx, cwd, env, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			// Git 用同一退出码报告普通目录、仓库错误和访问失败。
			if strings.HasPrefix(string(exit.Stderr), "fatal: not a git repository") {
				return "", false
			}
		}
		return "", true
	}
	common, err := filepath.EvalSymlinks(strings.TrimSuffix(string(out), "\n"))
	return common, err != nil
}

func readSessionRepository(ctx context.Context, cwd, common string, env []string) sessionRepository {
	repo := sessionRepository{title: filepath.Base(filepath.Dir(common))}
	out, err := sidebarGit(ctx, cwd, env, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return repo
	}
	entries := parseWorktrees(string(out))
	if len(entries) > 0 {
		repo.title = filepath.Base(entries[0].cwd)
		if !entries[0].bare {
			repo.main = entries[0].cwd
		}
	}
	for _, entry := range entries {
		if !entry.bare && !entry.missing {
			repo.cwd = entry.cwd
			break
		}
	}
	return repo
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
