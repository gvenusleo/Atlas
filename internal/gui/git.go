package gui

import (
	"bytes"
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
	"unicode/utf8"

	"github.com/gvenusleo/atlas/internal/shellenv"
)

// 更改面板读 git 的参数：changeLimit 是最多列出的文件数，免得仓库里一次改了成千上万个文件时
// 列太久；diffMaxBytes 是显示对比的单个文件大小上限；gitTimeout 限制一次读取的总耗时。
const (
	changeLimit  = 2000
	diffMaxBytes = 10 << 20
	gitTimeout   = 30 * time.Second
)

// changeKind 是一个文件相对 HEAD 的更改类型。
type changeKind int

const (
	changeModified changeKind = iota
	changeAdded               // 新增，包括还没跟踪的文件
	changeDeleted
	changeRenamed
	changeConflict // 合并冲突
)

// letter 是更改类型在文件树里的标记。
func (k changeKind) letter() string {
	return [...]string{"M", "A", "D", "R", "!"}[k]
}

// fileChange 是工作区里一个文件相对 HEAD 的更改。
type fileChange struct {
	path           string // 相对工作目录，用 / 分隔
	repoPath       string // 相对仓库根目录的当前路径
	repo           string // 所在仓库相对工作目录的路径；工作目录自己所在的仓库是 "."
	orig           string // 它在 HEAD 里相对仓库根的路径；新增的没有
	status         string // 暂存区与工作区的状态码
	untracked      bool
	kind           changeKind
	added, removed int    // 增删的行数，还没跟踪或不是文本的文件为 0
	head           string // 比较时的 HEAD，首次提交前为空
}

// changeSet 是一次读到的全部更改。
type changeSet struct {
	files     []fileChange
	truncated bool   // 超过 changeLimit，只列了一部分
	err       string // 读取失败的原因，多个仓库失败时每个一行
}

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
func (ch *chat) inRepo() bool {
	if ch.repo.cwd != ch.cwd || time.Since(ch.repo.at) > gitCheckAge {
		ch.repo = repoCheck{cwd: ch.cwd, at: time.Now(), ok: findGitRoot(ch.cwd) != ""}
	}
	return ch.repo.ok
}

// hasRepos 报告更改面板有没有可看的仓库：工作目录在 git 工作树里，或其下有子仓库。
// 找子仓库要遍历目录，放到后台；结果回来之前沿用上次的结论。
func (a *App) hasRepos(ch *chat) bool {
	if ch.inRepo() {
		return true
	}
	r := &ch.subs
	ok := r.cwd == ch.cwd && r.ok
	if r.scanning || (r.cwd == ch.cwd && time.Since(r.at) <= gitCheckAge) {
		return ok
	}
	r.scanning = true
	cwd := ch.cwd
	go func() {
		found := len(findRepos(cwd)) > 0
		a.win.Update(func() { ch.subs = repoCheck{cwd: cwd, at: time.Now(), ok: found} })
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
	return gitOutWithInput(ctx, dir, "", args...)
}

func gitOutWithInput(ctx context.Context, dir, input string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdin = strings.NewReader(input)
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

// loadChanges 读出工作目录下各仓库相对各自 HEAD 的全部更改：已暂存的、未暂存的与还没跟踪的。
// 一个仓库读取失败时记下原因，其余照常列出。
func loadChanges(cwd string) changeSet {
	repos := findRepos(cwd)
	if len(repos) == 0 {
		return changeSet{err: "工作目录下没有 git 仓库"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	var set changeSet
	var errs []string
	for _, repo := range repos {
		files, err := loadRepoChanges(ctx, filepath.Join(cwd, repo))
		if err != nil {
			if repo != "." {
				err = errors.New(repo + "：" + err.Error())
			}
			errs = append(errs, err.Error())
			continue
		}
		for i := range files {
			files[i].repo = repo
			files[i].path = path.Join(repo, files[i].path)
		}
		set.files = append(set.files, files...)
	}
	set.err = strings.Join(errs, "\n")
	slices.SortFunc(set.files, func(a, b fileChange) int { return strings.Compare(a.path, b.path) })
	if len(set.files) > changeLimit {
		set.files, set.truncated = set.files[:changeLimit], true
	}
	return set
}

// loadRepoChanges 读出 dir 下相对它所在仓库 HEAD 的更改，路径相对 dir。
func loadRepoChanges(ctx context.Context, dir string) ([]fileChange, error) {
	files, err := readRepoStatus(ctx, dir)
	if err != nil {
		return nil, err
	}
	headID, err := readRepoHead(ctx, dir)
	if err != nil {
		return nil, err
	}
	if headID == "" {
		return files, nil
	}
	for i := range files {
		files[i].head = headID
	}
	// 重命名在这里拆成删除与新增，路径才与状态里的一一对应；统计只是参考，读不到就没有。
	numstat, err := gitOut(ctx, dir, "diff", headID, "--numstat", "-z", "--no-renames",
		"--relative", "--", ".")
	if err == nil {
		fillCounts(files, string(numstat))
	}
	for i := range files {
		if files[i].kind == changeAdded && files[i].added == 0 && files[i].removed == 0 {
			files[i].added = untrackedLineCount(filepath.Join(dir, files[i].path))
		}
	}
	return files, nil
}

func readRepoHead(ctx context.Context, dir string) (string, error) {
	out, err := gitOut(ctx, dir, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
			return "", nil
		}
		return "", errors.New(gitError(err))
	}
	return strings.TrimSpace(string(out)), nil
}

func readRepoStatus(ctx context.Context, cwd string) ([]fileChange, error) {
	prefix, err := gitOut(ctx, cwd, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, errors.New(gitError(err))
	}
	status, err := gitOut(ctx, cwd, "status", "--porcelain=v1", "-z", "--untracked-files=all",
		"--", ".")
	if err != nil {
		return nil, errors.New(gitError(err))
	}
	return parseStatus(string(status), strings.TrimSuffix(string(prefix), "\n")), nil
}

// untrackedLineCount 统计未跟踪 UTF-8 文本文件的行数，便于文件树与对比统计一致。
func untrackedLineCount(p string) int {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() || info.Size() > diffMaxBytes {
		return 0
	}
	data, err := os.ReadFile(p)
	if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return 0
	}
	n := 0
	for range strings.Lines(string(data)) {
		n++
	}
	return n
}

// parseStatus 解析 git status --porcelain=v1 -z 的输出：每项是“XY 路径”，重命名后面还跟着
// 原路径。路径相对仓库根，prefix 是工作目录相对仓库根的路径，要去掉。
func parseStatus(out, prefix string) []fileChange {
	var files []fileChange
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		xy, name := f[:2], f[3:]
		c := fileChange{
			path: strings.TrimPrefix(name, prefix), repoPath: name, orig: name, status: xy,
		}
		switch {
		case xy == "??":
			c.kind, c.untracked = changeAdded, true
		case strings.Contains(xy, "U") || xy == "AA" || xy == "DD":
			c.kind = changeConflict
		case xy[0] == 'R' || xy[1] == 'R':
			c.kind = changeRenamed
		case xy[0] == 'A' || xy[1] == 'A' || xy[0] == 'C':
			c.kind = changeAdded
		case xy[0] == 'D' || xy[1] == 'D':
			c.kind = changeDeleted
		}
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			i++ // 原路径
			if c.kind == changeRenamed && i < len(fields) {
				c.orig = fields[i]
			}
		}
		if c.kind == changeAdded {
			c.orig = ""
		}
		files = append(files, c)
	}
	return files
}

// fillCounts 把 git diff --numstat -z 的增删行数填进 files。每项是“增<tab>删<tab>路径”，
// 不是文本的文件两个数都是 -。
func fillCounts(files []fileChange, numstat string) {
	byPath := make(map[string][2]int)
	for rec := range strings.SplitSeq(numstat, "\x00") {
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		added, err1 := strconv.Atoi(parts[0])
		removed, err2 := strconv.Atoi(parts[1])
		if err1 == nil && err2 == nil {
			byPath[parts[2]] = [2]int{added, removed}
		}
	}
	for i := range files {
		if files[i].kind == changeRenamed {
			continue // 拆成删除与新增后的数不是这次重命名的改动
		}
		n := byPath[files[i].path]
		files[i].added, files[i].removed = n[0], n[1]
	}
}

// readChange 读出一个更改前后的文本：前是 HEAD 里的，后是磁盘上的；新增的前为空，删除的后为空。
// 不能显示（图片、太大、不是 UTF-8 文本）时 note 是原因。
func readChange(cwd string, c fileChange) (before, after, note string, stat fileStat) {
	if isRaster(c.path) {
		return "", "", "图片，不显示更改", stat
	}
	if c.kind != changeAdded && c.head != "" {
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		out, err := gitOut(ctx, filepath.Join(cwd, c.repo), "show", c.head+":"+c.orig)
		switch {
		case err != nil:
			return "", "", "无法读取 HEAD 里的文件：" + gitError(err), stat
		case len(out) > diffMaxBytes:
			return "", "", "文件太大，不显示更改", stat
		case !utf8.Valid(out) || bytes.IndexByte(out, 0) >= 0:
			return "", "", "不是 UTF-8 文本，不显示更改", stat
		}
		before = string(out)
	}
	if c.kind != changeDeleted {
		content := readTab(filepath.Join(cwd, c.path))
		if content.note != "" {
			return "", "", content.note, stat
		}
		after, stat = content.text, content.stat
	}
	return before, after, "", stat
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
