package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gvenusleo/atlas/internal/shellenv"
)

// gitTimeout 限制一次 git 读取或分支操作的总耗时。
const gitTimeout = 30 * time.Second

// findGitRoot 查找 cwd 所在的工作树。工作树和子模块的 .git 可以是文件。
// 没有 .git 时避免调用 git，防止 macOS 弹出开发工具安装提示。
func findGitRoot(cwd string) string {
	for cwd != "" {
		if _, err := os.Lstat(filepath.Join(cwd, ".git")); err == nil {
			return cwd
		}
		parent := filepath.Dir(cwd)
		if parent == cwd {
			break
		}
		cwd = parent
	}
	return ""
}

// gitCheckAge 是“工作目录是不是 git 工作树”的结论用多久就要重查，之后运行 git init 的也认得。
const gitCheckAge = 3 * time.Second

// repoCheck 是会话的工作目录是不是 git 工作树（或其下有没有子仓库）的结论，按工作目录缓存。
type repoCheck struct {
	cwd      string    // 结论对应的工作目录
	at       time.Time // 查的时刻
	ok       bool
	scanning bool // 正在后台查，只用于子仓库
}

// inRepo 报告会话的工作目录是不是 git 工作树，分支栏据此决定显不显示。
// 首次检查直接完成，过期刷新放到后台以免慢盘阻塞主线程。
func (a *App) inRepo(ch *chat) bool {
	r := &ch.repo
	if r.cwd != ch.cwd || !a.canPost() {
		*r = repoCheck{cwd: ch.cwd, at: time.Now(), ok: findGitRoot(ch.cwd) != ""}
		return r.ok
	}
	if r.scanning || time.Since(r.at) <= gitCheckAge {
		return r.ok
	}
	r.scanning = true
	cwd := ch.cwd
	go func() {
		ok := findGitRoot(cwd) != ""
		a.post(func() {
			if ch.cwd != cwd {
				return
			}
			changed := r.ok != ok
			*r = repoCheck{cwd: cwd, at: time.Now(), ok: ok}
			if changed {
				ch.bump()
			}
		})
	}()
	return r.ok
}

// hasRepos 报告更改面板有没有可看的仓库：工作目录在 git 工作树里，或其下有子仓库。
// 找子仓库要遍历目录，放到后台；结果回来之前沿用上次的结论。
func (a *App) hasRepos(ch *chat) bool {
	if a.inRepo(ch) {
		return true
	}
	r := &ch.subs
	ok := r.cwd == ch.cwd && r.ok
	if r.scanning || !a.canPost() || (r.cwd == ch.cwd && time.Since(r.at) <= gitCheckAge) {
		return ok
	}
	r.scanning = true
	cwd := ch.cwd
	go func() {
		found := len(scanRepos(cwd, true)) > 0
		a.post(func() {
			if ch.cwd != cwd {
				// 扫描期间切换了工作目录，清掉 scanning 标志并触发新目录重检。
				ch.subs = repoCheck{}
				ch.bump()
				return
			}
			prev := ch.subs.cwd == cwd && ch.subs.ok
			ch.subs = repoCheck{cwd: cwd, at: time.Now(), ok: found}
			if found != prev {
				ch.bump()
			}
		})
	}()
	return ok
}

// 找子仓库的范围：最多往下 repoDepth 层，最多读 repoScanMax 个目录，免得工作目录是家目录
// 这类大目录时遍历太久。
const (
	repoDepth   = 3
	repoScanMax = 1000
)

// findRepos 返回更改面板要看的仓库，路径相对 cwd、用 / 分隔：cwd 在 git 工作树里时只有 "."，
// 否则是它的子仓库。找到仓库后不再进入其内部；跳过隐藏目录、node_modules 与符号链接，
// 后者免得绕回上层。
func findRepos(cwd string) []string {
	return scanRepos(cwd, false)
}

func scanRepos(cwd string, stopAtFirst bool) []string {
	if findGitRoot(cwd) != "" {
		return []string{"."}
	}
	var repos []string
	level, scanned := []string{"."}, 0
	for range repoDepth {
		var next []string
		for _, dir := range level {
			if scanned >= repoScanMax {
				break
			}
			scanned++
			entries, _ := os.ReadDir(filepath.Join(cwd, dir))
			for _, e := range entries {
				name := e.Name()
				if !e.IsDir() || strings.HasPrefix(name, ".") || name == "node_modules" {
					continue
				}
				rel := path.Join(dir, name)
				if _, err := os.Lstat(filepath.Join(cwd, rel, ".git")); err == nil {
					repos = append(repos, rel)
					if stopAtFirst {
						return repos
					}
				} else {
					next = append(next, rel)
				}
			}
		}
		level = next
	}
	slices.Sort(repos)
	return repos
}

// gitOut 在 dir 运行 git 并返回标准输出。GIT_OPTIONAL_LOCKS=0 让 status 不去抢索引的锁，
// 免得与用户或 Agent 正在运行的 git 命令互相等待。
func gitOut(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(shellenv.Environ(), "GIT_OPTIONAL_LOCKS=0")
	return cmd.Output()
}

// gitError 把 git 的失败说成一句话：优先用它自己的说明。
func gitError(err error) string {
	if errors.Is(err, exec.ErrNotFound) {
		return "没有找到 git"
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if msg := strings.TrimSpace(string(exit.Stderr)); msg != "" {
			return msg
		}
	}
	return err.Error()
}

type branchKind uint8

const (
	localBranch branchKind = iota
	remoteBranch
	detachedHead
)

type branchOption struct {
	name string
	kind branchKind
}

// readCurrentBranch 先读取符号引用，以便在首次提交前也能取得当前分支名。
func readCurrentBranch(cwd string) (branchOption, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	if out, err := gitOut(ctx, cwd, "symbolic-ref", "-q", "HEAD"); err == nil {
		name := strings.TrimPrefix(strings.TrimSpace(string(out)), "refs/heads/")
		return branchOption{name: name, kind: localBranch}, nil
	}
	out, err := gitOut(ctx, cwd, "rev-parse", "--short", "HEAD")
	if err != nil {
		return branchOption{}, errors.New(gitError(err))
	}
	return branchOption{name: strings.TrimSpace(string(out)), kind: detachedHead}, nil
}

// branchMax 是本地与远程各最多枚举的分支数。
const branchMax = 200

// branchList 将当前检出包含在选项中，供按钮和菜单共用。
type branchList struct {
	options []branchOption
	current int // 当前项在 options 中的位置
}

func readBranches(cwd string) (branchList, error) {
	current, err := readCurrentBranch(cwd)
	if err != nil {
		return branchList{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	options := readBranchOptions(ctx, cwd, "refs/heads", localBranch)
	options = append(options, readBranchOptions(ctx, cwd, "refs/remotes", remoteBranch)...)
	index := slices.Index(options, current)
	if index < 0 {
		// 首次提交前、分离头指针或达到枚举上限时，需要补上当前项。
		options = append([]branchOption{current}, options...)
		index = 0
	}
	return branchList{options: options, current: index}, nil
}

// readBranchOptions 按最近提交排序，限制数量以控制大型仓库的读取成本。
func readBranchOptions(ctx context.Context, cwd, ns string, kind branchKind) []branchOption {
	out, err := gitOut(ctx, cwd, "for-each-ref", "--sort=-committerdate",
		"--count="+strconv.Itoa(branchMax), "--format=%(refname)", ns)
	if err != nil {
		return nil
	}
	var options []branchOption
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		name, ok := strings.CutPrefix(line, ns+"/")
		if !ok || strings.HasSuffix(name, "/HEAD") {
			continue
		}
		options = append(options, branchOption{name: name, kind: kind})
	}
	return options
}

// switchBranch 切换到分支 name。remote 表示远程分支（如 origin/main）：本地存在同名分支时
// 直接切换，否则建立跟踪分支。
func switchBranch(cwd, name string, remote bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	args := []string{"switch", name}
	if remote {
		branch := name
		if _, after, ok := strings.Cut(name, "/"); ok { // 去掉远程名
			branch = after
		}
		args = []string{"switch", "-c", branch, "--track", name}
		if hasBranch(ctx, cwd, branch) {
			args = []string{"switch", branch}
		}
	}
	if _, err := gitOut(ctx, cwd, args...); err != nil {
		return errors.New(gitError(err))
	}
	return nil
}

// hasBranch 检查本地分支 name 是否存在。
func hasBranch(ctx context.Context, cwd, name string) bool {
	_, err := gitOut(ctx, cwd, "rev-parse", "--verify", "-q", "refs/heads/"+name)
	return err == nil
}

// gitDir 返回解析符号链接后的 Git 目录；独立 worktree 使用各自的 Git 目录。
func gitDir(cwd string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	out, err := gitOut(ctx, cwd, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", errors.New(gitError(err))
	}
	return filepath.EvalSymlinks(strings.TrimSpace(string(out)))
}
