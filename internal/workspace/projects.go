package workspace

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gvenusleo/atlas/internal/shellenv"
)

const RepositoryGroupPrefix = "git:"

// ProjectSource 的 Common、Main 和 Branch 仅在工作树有恢复记录时提供。
type ProjectSource struct {
	Cwd, Common, Main, Branch string
}

// SessionProject 中的 Main 和 RealCwd 用于迁移以工作目录为键的旧分组。
type SessionProject struct {
	Key, Name, Cwd, Branch string
	Main, RealCwd          string
}

type projectRepository struct {
	main, cwd, name string
	branches        map[string]string
}

type projectLookup struct {
	byCwd map[string]SessionProject
	repos map[string]projectRepository
	env   []string
}

// ResolveSessionProjects 按输入顺序返回项目，并报告是否有目录的仓库归属无法确定。
func ResolveSessionProjects(ctx context.Context, sources []ProjectSource) ([]SessionProject, bool) {
	lookup := projectLookup{
		byCwd: make(map[string]SessionProject),
		repos: make(map[string]projectRepository),
	}
	projects := make([]SessionProject, len(sources))
	uncertain := false
	for i, s := range sources {
		if s.Common != "" {
			continue
		}
		if _, seen := lookup.byCwd[s.Cwd]; !seen {
			p, failed := lookup.readProject(ctx, s.Cwd)
			uncertain = uncertain || failed
			lookup.byCwd[s.Cwd] = p
		}
		projects[i] = lookup.byCwd[s.Cwd]
	}
	for i, s := range sources {
		if s.Common == "" {
			continue
		}
		// 恢复记录可能比磁盘状态旧，只能用仍属于原仓库的目录新建会话。
		if _, ok := lookup.repos[s.Common]; !ok {
			if _, seen := lookup.byCwd[s.Main]; !seen {
				lookup.byCwd[s.Main], _ = lookup.readProject(ctx, s.Main)
			}
		}
		repo, ok := lookup.repos[s.Common]
		if !ok {
			repo.main, repo.name = s.Main, filepath.Base(cmp.Or(s.Main, s.Common))
			lookup.repos[s.Common] = repo
		}
		projects[i] = repo.project(s.Common, "", s.Branch)
	}
	disambiguateProjects(projects)
	return projects, uncertain
}

func (l *projectLookup) readProject(ctx context.Context, cwd string) (SessionProject, bool) {
	p := SessionProject{Key: cwd, Name: filepath.Base(cwd)}
	if cwd == "" || ctx.Err() != nil || !isProjectDir(cwd) {
		return p, cwd != ""
	}
	p.Cwd = cwd
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return p, true
	}
	if known, ok := l.byCwd[real]; ok {
		if known.RealCwd != "" {
			return known, false
		}
		return p, false // 普通目录保留符号链接本身的组标识。
	}
	if !hasGitAncestry(real) {
		return p, false
	}
	if l.env == nil {
		l.env = projectGitEnvironment()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	common, failed := readProjectCommonDir(ctx, cwd, l.env)
	if common == "" {
		return p, failed
	}
	repo, seen := l.repos[common]
	if !seen {
		repo = readProjectRepository(ctx, cwd, common, l.env)
		l.repos[common] = repo
	}
	p = repo.project(common, real, repo.branch(real))
	l.byCwd[real] = p
	return p, false
}

func (repo projectRepository) project(common, real, branch string) SessionProject {
	return SessionProject{
		Key: RepositoryGroupPrefix + common, Cwd: repo.cwd, Name: repo.name,
		Main: repo.main, RealCwd: real, Branch: branch,
	}
}

// 工作树可以嵌套，子目录取最近的工作树。
func (repo projectRepository) branch(cwd string) string {
	for {
		if branch, ok := repo.branches[cwd]; ok {
			return branch
		}
		parent := filepath.Dir(cwd)
		if parent == cwd {
			return ""
		}
		cwd = parent
	}
}

func disambiguateProjects(projects []SessionProject) {
	seen := make(map[string]bool)
	names := make(map[string]int)
	for _, p := range projects {
		if !seen[p.Key] {
			seen[p.Key] = true
			names[p.Name]++
		}
	}
	for i, p := range projects {
		if names[p.Name] > 1 {
			path := cmp.Or(p.Main, p.Cwd, strings.TrimPrefix(p.Key, RepositoryGroupPrefix))
			projects[i].Name = filepath.Base(filepath.Dir(path)) + "/" + p.Name
		}
	}
}

func projectGitEnvironment() []string {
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

func projectGit(ctx context.Context, cwd string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", cwd}, args...)...)
	cmd.Env = env
	return cmd.Output()
}

// hasGitAncestry 快速检查目录或其祖先是否存在 .git 或裸仓库标记，
// 避免为普通非仓库目录拉起登录 shell 与 git 子进程；遇到非 NotExist 错误保守交由 git 判定。
func hasGitAncestry(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || !errors.Is(err, os.ErrNotExist) {
			return true
		}
		if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
			if info, err := os.Stat(filepath.Join(dir, "objects")); err == nil && info.IsDir() {
				return true
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func readProjectCommonDir(ctx context.Context, cwd string, env []string) (string, bool) {
	out, err := projectGit(ctx, cwd, env, "rev-parse", "--path-format=absolute", "--git-common-dir")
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

func readProjectRepository(ctx context.Context, cwd, common string, env []string) projectRepository {
	repo := projectRepository{name: filepath.Base(filepath.Dir(common))}
	out, err := projectGit(ctx, cwd, env, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return repo
	}
	entries, err := ParseWorktrees(ctx, out)
	if err != nil {
		return repo
	}
	repo.branches = make(map[string]string, len(entries))
	for _, e := range entries {
		if e.Main {
			repo.name = filepath.Base(e.Cwd)
			if !e.Bare {
				repo.main = e.Cwd
			}
		}
		if !e.Bare && !e.Missing {
			repo.cwd = cmp.Or(repo.cwd, e.Cwd)
			repo.branches[e.Cwd] = cmp.Or(e.Branch, e.Head[:min(8, len(e.Head))])
		}
	}
	return repo
}
