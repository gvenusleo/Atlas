package workspace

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

const (
	// GitTimeout 限制单次 git 读取或分支操作的总耗时。
	GitTimeout = 30 * time.Second
	repoDepth  = 3
	repoScan   = 1000
	branchMax  = 200
)

// FindGitRoot 查找 cwd 所在的工作树根；无 .git 时不拉起 git 避免系统弹窗。
func FindGitRoot(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	if !filepath.IsAbs(cwd) {
		abs, err := filepath.Abs(cwd)
		if err != nil {
			return ""
		}
		cwd = abs
	}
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

// FindRepos 返回更改面板要查看的仓库相对路径（cwd 在工作树内时返回 ["."]）。
func FindRepos(cwd string) []string {
	return ScanRepos(cwd, false)
}

// ScanRepos 扫描 cwd 自身或其子目录（最多 repoDepth 层）中的 Git 仓库。
func ScanRepos(cwd string, stopAtFirst bool) []string {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	if FindGitRoot(cwd) != "" {
		return []string{"."}
	}
	var repos []string
	level, scanned := []string{"."}, 0
	for range repoDepth {
		var next []string
		for _, dir := range level {
			if scanned >= repoScan {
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

// GitOut 在 dir 运行 git 并返回标准输出；设置 GIT_OPTIONAL_LOCKS=0 避免抢索引锁。
func GitOut(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(shellenv.Environ(), "GIT_OPTIONAL_LOCKS=0")
	return cmd.Output()
}

// GitError 将 git 执行错误整理为可读的中文单句。
func GitError(err error) string {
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

// BranchKind 标识本地分支、远程分支或分离头指针。
type BranchKind uint8

const (
	BranchLocal BranchKind = iota
	BranchRemote
	BranchDetached
)

// BranchOption 是分支列表中的一项。
type BranchOption struct {
	Name string     `json:"name"`
	Kind BranchKind `json:"kind,omitzero"`
}

// BranchList 包含当前检出项与所有枚举到的分支。
type BranchList struct {
	Options []BranchOption `json:"options"`
	Current int            `json:"current,omitzero"`
}

// ReadCurrentBranch 读取当前分支或分离头指针短哈希。
func ReadCurrentBranch(ctx context.Context, cwd string) (BranchOption, error) {
	ctx, cancel := withGitTimeout(ctx)
	defer cancel()
	if out, err := GitOut(ctx, cwd, "symbolic-ref", "-q", "HEAD"); err == nil {
		name := strings.TrimPrefix(strings.TrimSpace(string(out)), "refs/heads/")
		return BranchOption{Name: name, Kind: BranchLocal}, nil
	}
	out, err := GitOut(ctx, cwd, "rev-parse", "--short", "HEAD")
	if err != nil {
		return BranchOption{}, errors.New(GitError(err))
	}
	return BranchOption{Name: strings.TrimSpace(string(out)), Kind: BranchDetached}, nil
}

// ReadBranches 按最近提交时间倒序枚举本地与远程分支。
func ReadBranches(ctx context.Context, cwd string) (BranchList, error) {
	ctx, cancel := withGitTimeout(ctx)
	defer cancel()
	current, err := ReadCurrentBranch(ctx, cwd)
	if err != nil {
		return BranchList{}, err
	}
	options := readBranchOptions(ctx, cwd, "refs/heads", BranchLocal)
	options = append(options, readBranchOptions(ctx, cwd, "refs/remotes", BranchRemote)...)
	index := slices.Index(options, current)
	if index < 0 {
		options = append([]BranchOption{current}, options...)
		index = 0
	}
	return BranchList{Options: options, Current: index}, nil
}

func readBranchOptions(ctx context.Context, cwd, ns string, kind BranchKind) []BranchOption {
	out, err := GitOut(ctx, cwd, "for-each-ref", "--sort=-committerdate",
		"--count="+strconv.Itoa(branchMax), "--format=%(refname)", ns)
	if err != nil {
		return nil
	}
	var options []BranchOption
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		name, ok := strings.CutPrefix(line, ns+"/")
		if !ok || strings.HasSuffix(name, "/HEAD") {
			continue
		}
		options = append(options, BranchOption{Name: name, Kind: kind})
	}
	return options
}

// SwitchBranch 切换到本地或远程分支。
func SwitchBranch(ctx context.Context, cwd, name string, remote bool) error {
	if name == "" || strings.HasPrefix(name, "-") {
		return errors.New("无效的分支名")
	}
	ctx, cancel := withGitTimeout(ctx)
	defer cancel()
	args := []string{"switch", "--end-of-options", name}
	if remote {
		branch := name
		if _, after, ok := strings.Cut(name, "/"); ok {
			branch = after
		}
		if branch == "" || strings.HasPrefix(branch, "-") {
			return errors.New("无效的分支名")
		}
		args = []string{"switch", "-c", branch, "--track", "--end-of-options", name}
		if HasBranch(ctx, cwd, branch) {
			args = []string{"switch", "--end-of-options", branch}
		}
	}
	if _, err := GitOut(ctx, cwd, args...); err != nil {
		return errors.New(GitError(err))
	}
	return nil
}

// HasBranch 检查本地分支是否存在。
func HasBranch(ctx context.Context, cwd, name string) bool {
	_, err := GitOut(ctx, cwd, "rev-parse", "--verify", "-q", "refs/heads/"+name)
	return err == nil
}

// GitDir 返回解析符号链接后的 Git 元数据目录。
func GitDir(ctx context.Context, cwd string) (string, error) {
	ctx, cancel := withGitTimeout(ctx)
	defer cancel()
	out, err := GitOut(ctx, cwd, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", errors.New(GitError(err))
	}
	return filepath.EvalSymlinks(strings.TrimSpace(string(out)))
}

func withGitTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, has := ctx.Deadline(); has {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, GitTimeout)
}
