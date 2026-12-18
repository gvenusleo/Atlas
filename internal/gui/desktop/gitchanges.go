package desktop

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// 更改面板读 git 的限制与预算。
const (
	changeLimit          = 2000
	diffSoftBytes        = 1 << 20  // 1 MiB 以上默认按需加载，避免大生成物拖慢界面
	diffMaxBytes         = 10 << 20 // 10 MiB 硬上限
	untrackedBudgetFiles = 200
	untrackedBudgetBytes = 20 << 20
	recentCommitLimit    = 15
	refWorktree          = "WORKTREE"
	refIndex             = "INDEX"
)

// changeScopeKind 是更改面板的比较范围种类。
type changeScopeKind uint8

const (
	scopeUncommitted changeScopeKind = iota // HEAD ↔ 工作区（默认）
	scopeStaged                             // HEAD ↔ 暂存区
	scopeUnstaged                           // 暂存区 ↔ 工作区
	scopeBranch                             // merge-base(基准分支, HEAD) ↔ 工作区
	scopeCommit                             // commit^ ↔ commit
)

// changeScope 描述一次差异加载的比较范围。
type changeScope struct {
	kind    changeScopeKind
	baseRef string // scopeBranch 时指定的基准分支，空表示自动推导
	commit  string // scopeCommit 时的提交哈希
	short   string // scopeCommit 时的短哈希
	subject string // scopeCommit 时的提交首行
}

// changeKind 是一个文件在当前范围内的更改类型。
type changeKind int

const (
	changeModified changeKind = iota
	changeAdded               // 新增，包括未跟踪文件
	changeDeleted
	changeRenamed
	changeConflict // 合并冲突
)

// letter 是更改类型在文件列表里的单字符标记。
func (k changeKind) letter() string {
	return [...]string{"M", "A", "D", "R", "!"}[k]
}

// commitSummary 是近期提交选择器里的一条提交摘要。
type commitSummary struct {
	hash    string
	short   string
	subject string
	at      time.Time
}

// fileChange 是工作目录内一个文件在当前比较范围内的更改。
type fileChange struct {
	path           string // 相对工作目录，用 / 分隔
	repo           string // 所在仓库相对工作目录；自身所在仓库为 "."
	orig           string // 旧侧相对仓库根的路径；新增为空
	origRel        string // 旧侧相对工作目录的路径（用于展示重命名源路径）
	repoPath       string // 新侧相对仓库根的路径；删除时同 orig
	kind           changeKind
	added, removed int
	oldRef, newRef string // "" 为空，refWorktree 为磁盘，refIndex 为暂存区，其余为 commit hash
	oldHash        string
	newHash        string
	oldMode        string
	newMode        string
	staged         bool
	unstaged       bool
	worktreeExists bool   // 磁盘上存在可供文件面板打开的普通文件
	fingerprint    string // 用于无变化时跳过重复读盘和 git show
}

// changeSet 是一次读取到的全部更改与范围元数据。
type changeSet struct {
	files        []fileChange
	truncated    bool
	err          string
	totalAdded   int
	totalRemoved int
	multiRepo    bool
	hasStaged    bool
	hasUnstaged  bool
	defaultBase  string
	resolvedBase string
	mergeBase    string
	commits      []commitSummary
}

// loadChanges 按 scope 读出工作目录下仓库的更改；多子仓库汇总模式固定只读未提交更改。
func loadChanges(cwd string, scope changeScope) changeSet {
	repos := findRepos(cwd)
	if len(repos) == 0 {
		return changeSet{err: "工作目录下没有 git 仓库"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	multi := len(repos) > 1 || repos[0] != "."
	if multi {
		scope = changeScope{kind: scopeUncommitted}
	}
	var set changeSet
	set.multiRepo = multi
	outs := loadAllRepoChanges(ctx, cwd, repos, scope, multi)
	var errs []string
	for _, out := range outs {
		repo, res, err := out.repo, out.res, out.err
		if err != nil {
			if repo != "." {
				err = errors.New(repo + "：" + err.Error())
			}
			errs = append(errs, err.Error())
			continue
		}
		if !multi {
			set.hasStaged, set.hasUnstaged = res.hasStaged, res.hasUnstaged
			set.defaultBase, set.resolvedBase = res.defaultBase, res.resolvedBase
			set.mergeBase, set.commits = res.mergeBase, res.commits
		} else {
			set.hasStaged = set.hasStaged || res.hasStaged
			set.hasUnstaged = set.hasUnstaged || res.hasUnstaged
		}
		for i := range res.files {
			res.files[i].repo = repo
			res.files[i].path = path.Join(repo, res.files[i].path)
			if res.files[i].origRel != "" {
				res.files[i].origRel = path.Join(repo, res.files[i].origRel)
			}
		}
		set.files = append(set.files, res.files...)
	}
	set.err = strings.Join(errs, "\n")
	slices.SortFunc(set.files, func(a, b fileChange) int { return strings.Compare(a.path, b.path) })
	if len(set.files) > changeLimit {
		set.files, set.truncated = set.files[:changeLimit], true
	}
	for _, f := range set.files {
		set.totalAdded += f.added
		set.totalRemoved += f.removed
	}
	return set
}

type repoChangesResult struct {
	files        []fileChange
	hasStaged    bool
	hasUnstaged  bool
	defaultBase  string
	resolvedBase string
	mergeBase    string
	commits      []commitSummary
}

type repoLoadOut struct {
	repo string
	res  repoChangesResult
	err  error
}

func loadAllRepoChanges(
	ctx context.Context, cwd string, repos []string, scope changeScope, multi bool,
) []repoLoadOut {
	budget := &untrackedBudget{files: untrackedBudgetFiles, bytes: untrackedBudgetBytes}
	outs := make([]repoLoadOut, len(repos))
	if len(repos) == 1 {
		res, err := loadRepoChanges(ctx, filepath.Join(cwd, repos[0]), scope, !multi, budget)
		outs[0] = repoLoadOut{repo: repos[0], res: res, err: err}
		return outs
	}
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, repo := range repos {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			res, err := loadRepoChanges(ctx, filepath.Join(cwd, repo), scope, !multi, budget)
			outs[i] = repoLoadOut{repo: repo, res: res, err: err}
		})
	}
	wg.Wait()
	return outs
}

func loadRepoChanges(
	ctx context.Context, dir string, scope changeScope, single bool, budget *untrackedBudget,
) (repoChangesResult, error) {
	var res repoChangesResult
	prefixRaw, err := gitOut(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return res, errors.New(gitError(err))
	}
	prefix := strings.TrimSuffix(string(prefixRaw), "\n")
	var (
		headID                 string
		headErr                error
		statusFiles            []statusEntry
		hasStaged, hasUnstaged bool
		statusErr              error
		wg                     sync.WaitGroup
	)
	wg.Go(func() { headID, headErr = readRepoHead(ctx, dir) })
	wg.Go(func() {
		statusFiles, hasStaged, hasUnstaged, statusErr = readRepoStatus(ctx, dir, prefix)
	})
	wg.Wait()
	if headErr != nil {
		return res, headErr
	}
	if statusErr != nil {
		return res, statusErr
	}
	res.hasStaged, res.hasUnstaged = hasStaged, hasUnstaged
	if single && headID != "" {
		var metaWG sync.WaitGroup
		metaWG.Go(func() { res.commits = readRecentCommits(ctx, dir, recentCommitLimit) })
		metaWG.Go(func() { res.defaultBase = detectDefaultBase(ctx, dir) })
		metaWG.Wait()
	}
	switch scope.kind {
	case scopeUncommitted:
		res.files, err = loadUncommitted(ctx, dir, prefix, headID, statusFiles, budget)
	case scopeStaged:
		res.files, err = loadStaged(ctx, dir, prefix, headID)
	case scopeUnstaged:
		res.files, err = loadUnstaged(ctx, dir, prefix, statusFiles, budget)
	case scopeBranch:
		res.resolvedBase, res.mergeBase, res.files, err = loadBranchChanges(
			ctx, dir, prefix, headID, scope.baseRef, res.defaultBase, statusFiles, budget)
	case scopeCommit:
		res.files, err = loadCommitChanges(ctx, dir, prefix, scope.commit)
	}
	if err != nil {
		return res, err
	}
	stampFingerprints(dir, res.files)
	return res, nil
}

func loadUncommitted(
	ctx context.Context, dir, prefix, headID string, statusFiles []statusEntry,
	budget *untrackedBudget,
) ([]fileChange, error) {
	if headID == "" {
		files := make([]fileChange, 0, len(statusFiles))
		for _, s := range statusFiles {
			c := fileChange{
				path: s.path, repoPath: s.repoPath, kind: changeAdded,
				newRef: refWorktree, staged: s.staged, unstaged: s.unstaged,
			}
			c.added = budget.count(filepath.Join(dir, c.path))
			files = append(files, c)
		}
		return files, nil
	}
	files, err := diffFiles(ctx, dir, prefix, headID, refWorktree,
		[]string{"diff", headID, "--raw", "--numstat", "-z", "-M", "--", "."})
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]int, len(files))
	for i, f := range files {
		byPath[f.path] = i
	}
	for _, s := range statusFiles {
		if idx, ok := byPath[s.path]; ok {
			files[idx].staged = s.staged
			files[idx].unstaged = s.unstaged
			if s.kind == changeConflict {
				files[idx].kind = changeConflict
			}
			continue
		}
		if s.untracked {
			c := fileChange{
				path: s.path, repoPath: s.repoPath, kind: changeAdded,
				newRef: refWorktree, unstaged: true,
			}
			c.added = budget.count(filepath.Join(dir, c.path))
			files = append(files, c)
		} else if s.kind == changeConflict {
			c := fileChange{
				path: s.path, orig: s.orig, origRel: trimRepoPrefix(s.orig, prefix),
				repoPath: s.repoPath, kind: changeConflict,
				staged: s.staged, unstaged: s.unstaged,
			}
			if _, ok := gitRefSize(ctx, dir, headID, s.orig); ok {
				c.oldRef = headID
			}
			if _, err := os.Lstat(filepath.Join(dir, s.path)); err == nil {
				c.newRef = refWorktree
			}
			files = append(files, c)
		}
	}
	return files, nil
}

func loadStaged(ctx context.Context, dir, prefix, headID string) ([]fileChange, error) {
	args := []string{"diff", "--cached", "--raw", "--numstat", "-z", "-M"}
	if headID != "" {
		args = append(args, headID)
	}
	args = append(args, "--", ".")
	files, err := diffFiles(ctx, dir, prefix, headID, refIndex, args)
	if err != nil {
		return nil, err
	}
	for i := range files {
		files[i].staged = true
	}
	return files, nil
}

func loadUnstaged(
	ctx context.Context, dir, prefix string, statusFiles []statusEntry, budget *untrackedBudget,
) ([]fileChange, error) {
	files, err := diffFiles(ctx, dir, prefix, refIndex, refWorktree,
		[]string{"diff", "--raw", "--numstat", "-z", "-M", "--", "."})
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]int, len(files))
	for i := range files {
		files[i].unstaged = true
		byPath[files[i].path] = i
	}
	for _, s := range statusFiles {
		if idx, ok := byPath[s.path]; ok {
			if s.kind == changeConflict {
				files[idx].kind = changeConflict
			}
			continue
		}
		if s.untracked {
			c := fileChange{
				path: s.path, repoPath: s.repoPath, kind: changeAdded,
				newRef: refWorktree, unstaged: true,
			}
			c.added = budget.count(filepath.Join(dir, c.path))
			files = append(files, c)
		}
	}
	return files, nil
}

func loadBranchChanges(
	ctx context.Context, dir, prefix, headID, requestedBase, defaultBase string,
	statusFiles []statusEntry, budget *untrackedBudget,
) (resolvedBase, mergeBase string, files []fileChange, err error) {
	if headID == "" {
		return "", "", nil, errors.New("当前仓库尚无提交，无法按分支对比")
	}
	resolvedBase = cmp.Or(requestedBase, defaultBase)
	if resolvedBase == "" {
		return "", "", nil, errors.New("未找到可对比的基准分支，请在范围菜单中手动选择")
	}
	baseHash, err := gitRev(ctx, dir, resolvedBase+"^{commit}")
	if err != nil {
		return resolvedBase, "", nil, fmt.Errorf("无法解析基准分支 %s：%s", resolvedBase, gitError(err))
	}
	mbOut, err := gitOut(ctx, dir, "merge-base", baseHash, "HEAD")
	if err != nil {
		return resolvedBase, "", nil, fmt.Errorf("无法计算与 %s 的共同祖先：%s", resolvedBase, gitError(err))
	}
	mergeBase = strings.TrimSpace(string(mbOut))
	files, err = diffFiles(ctx, dir, prefix, mergeBase, refWorktree,
		[]string{"diff", mergeBase, "--raw", "--numstat", "-z", "-M", "--", "."})
	if err != nil {
		return resolvedBase, mergeBase, nil, err
	}
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[f.path] = true
	}
	// 直接复用已读取的 statusFiles 中的未跟踪文件，省去额外 git ls-files 子进程。
	for _, s := range statusFiles {
		if !s.untracked || seen[s.path] {
			continue
		}
		c := fileChange{
			path: s.path, repoPath: s.repoPath, kind: changeAdded,
			newRef: refWorktree, unstaged: true,
		}
		c.added = budget.count(filepath.Join(dir, s.path))
		files = append(files, c)
	}
	return resolvedBase, mergeBase, files, nil
}

func loadCommitChanges(ctx context.Context, dir, prefix, commit string) ([]fileChange, error) {
	if commit == "" {
		return nil, errors.New("未选择提交")
	}
	commitHash, err := gitRev(ctx, dir, commit+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("无法读取提交 %s：%s", commit, gitError(err))
	}
	parentHash, _ := gitRev(ctx, dir, commitHash+"^")
	if parentHash != "" {
		// 直接对比第一父提交与目标提交，普通提交与合并提交语义一致且不含次父提交重复项。
		return diffFiles(ctx, dir, prefix, parentHash, commitHash,
			[]string{"diff", parentHash, commitHash, "--raw", "--numstat", "-z", "-M", "--", "."})
	}
	return diffFiles(ctx, dir, prefix, "", commitHash,
		[]string{
			"diff-tree", "--no-commit-id", "--root", "-r", "-z", "-M", "--raw", "--numstat",
			commitHash, "--", ".",
		})
}

func gitRev(ctx context.Context, dir, rev string) (string, error) {
	out, err := gitOut(ctx, dir, "rev-parse", "--verify", "-q", "--end-of-options", rev)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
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

// detectDefaultBase 自动推导分支对比的基准分支：若当前不在默认主分支上则选默认分支，
// 否则优先选其上游追踪分支（如 origin/main），以便查看未推送提交。
func detectDefaultBase(ctx context.Context, dir string) string {
	current := ""
	if out, err := gitOut(ctx, dir, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		current = strings.TrimSpace(string(out))
	}
	var candidates []string
	if out, err := gitOut(ctx, dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil {
		remote := strings.TrimPrefix(strings.TrimSpace(string(out)), "refs/remotes/")
		if _, short, ok := strings.Cut(remote, "/"); ok && short != "" && short != current {
			candidates = append(candidates, short)
		}
		if remote != "" {
			candidates = append(candidates, remote)
		}
	}
	for _, name := range []string{"main", "master"} {
		if name != current {
			candidates = append(candidates, name)
		}
	}
	if out, err := gitOut(ctx, dir,
		"rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); err == nil {
		if up := strings.TrimSpace(string(out)); up != "" {
			candidates = append(candidates, up)
		}
	}
	candidates = append(candidates, "origin/main", "origin/master", "main", "master")
	seen := make(map[string]bool, len(candidates))
	for _, ref := range candidates {
		if ref == "" || ref == current || seen[ref] {
			continue
		}
		seen[ref] = true
		if _, err := gitRev(ctx, dir, ref+"^{commit}"); err == nil {
			return ref
		}
	}
	return ""
}

func readRecentCommits(ctx context.Context, dir string, limit int) []commitSummary {
	out, err := gitOut(ctx, dir, "log", "-n", strconv.Itoa(limit),
		"--format=%H%x00%h%x00%ct%x00%s%x00")
	if err != nil {
		return nil
	}
	fields := strings.Split(string(out), "\x00")
	var commits []commitSummary
	for i := 0; i+3 < len(fields); i += 4 {
		hash := strings.TrimSpace(fields[i])
		if hash == "" {
			continue
		}
		sec, _ := strconv.ParseInt(fields[i+2], 10, 64)
		commits = append(commits, commitSummary{
			hash:    hash,
			short:   fields[i+1],
			subject: fields[i+3],
			at:      time.Unix(sec, 0),
		})
	}
	return commits
}

// diffFiles 单次执行 --raw --numstat -z -M，按段边界切分避免特殊文件名跨段误解析；
// 若仅因 --numstat 读取工作区正文失败（如权限不足），自动降级为仅执行 --raw 以保留文件列表。
func diffFiles(
	ctx context.Context, dir, prefix, oldRef, newRef string, args []string,
) ([]fileChange, error) {
	out, err := gitOut(ctx, dir, args...)
	if err != nil {
		rawArgs := slices.DeleteFunc(slices.Clone(args), func(a string) bool {
			return a == "--numstat"
		})
		rawOut, rawErr := gitOut(ctx, dir, rawArgs...)
		if rawErr != nil {
			return nil, errors.New(gitError(rawErr))
		}
		rawFields := strings.Split(string(rawOut), "\x00")
		files, _ := parseDiffRawFields(rawFields, prefix, oldRef, newRef)
		return files, nil
	}
	fields := strings.Split(string(out), "\x00")
	files, rest := parseDiffRawFields(fields, prefix, oldRef, newRef)
	fillNumstatFields(files, rest)
	return files, nil
}

// parseDiffRawFields 解析前段 git diff --raw -z -M，遇到首个非 ':' 记录即停并返回剩余 numstat 段。
func parseDiffRawFields(fields []string, prefix, oldRef, newRef string) ([]fileChange, []string) {
	var files []fileChange
	i := 0
	for i < len(fields) {
		meta := strings.TrimPrefix(fields[i], "\n")
		if meta == "" {
			i++
			continue
		}
		if !strings.HasPrefix(meta, ":") {
			break
		}
		parts := strings.Fields(meta[1:])
		if len(parts) < 5 || i+1 >= len(fields) || parts[4] == "" {
			i++
			continue
		}
		code := parts[4][0]
		origPath, newPath := fields[i+1], fields[i+1]
		i += 2
		if code == 'R' || code == 'C' {
			if i >= len(fields) {
				break
			}
			newPath = fields[i]
			i++
		}
		if c, ok := makeRawChange(parts, code, origPath, newPath, prefix, oldRef, newRef); ok {
			files = append(files, c)
		}
	}
	return files, fields[i:]
}

func makeRawChange(
	parts []string, code byte, origPath, newPath, prefix, oldRef, newRef string,
) (fileChange, bool) {
	target := newPath
	if code == 'D' {
		target = origPath
	}
	if prefix != "" && !strings.HasPrefix(target, prefix) {
		return fileChange{}, false
	}
	c := fileChange{
		path:     strings.TrimPrefix(target, prefix),
		orig:     origPath,
		repoPath: target,
		oldRef:   oldRef,
		newRef:   newRef,
		oldMode:  parts[0],
		newMode:  parts[1],
		oldHash:  parts[2],
		newHash:  parts[3],
	}
	switch code {
	case 'A', 'C':
		c.kind, c.orig, c.oldRef = changeAdded, "", ""
	case 'D':
		c.kind, c.newRef = changeDeleted, ""
	case 'R':
		c.kind, c.origRel = changeRenamed, trimRepoPrefix(origPath, prefix)
	case 'U':
		c.kind = changeConflict
	default:
		c.kind = changeModified
	}
	return c, true
}

func trimRepoPrefix(repoPath, prefix string) string {
	if prefix == "" {
		return repoPath
	}
	if rel, ok := strings.CutPrefix(repoPath, prefix); ok {
		return rel
	}
	return repoPath
}

// fillNumstatFields 解析后段 git diff --numstat -z -M，支持普通路径与 NUL 分隔的重命名双路径。
func fillNumstatFields(files []fileChange, fields []string) {
	byRepoPath := make(map[string][2]int, len(files))
	for i := 0; i < len(fields); i++ {
		rec := strings.TrimPrefix(fields[i], "\n")
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		target := parts[2]
		if target == "" {
			// 重命名/复制：added\tremoved\t\0oldPath\0newPath\0
			if i+2 >= len(fields) {
				break
			}
			target = fields[i+2]
			i += 2
		}
		added, err1 := strconv.Atoi(parts[0])
		removed, err2 := strconv.Atoi(parts[1])
		if err1 == nil && err2 == nil {
			byRepoPath[target] = [2]int{added, removed}
		}
	}
	for i := range files {
		n := byRepoPath[files[i].repoPath]
		files[i].added, files[i].removed = n[0], n[1]
	}
}

type statusEntry struct {
	path      string
	orig      string
	repoPath  string
	kind      changeKind
	staged    bool
	unstaged  bool
	untracked bool
}

func readRepoStatus(
	ctx context.Context, cwd, prefix string,
) (entries []statusEntry, hasStaged, hasUnstaged bool, err error) {
	status, err := gitOut(ctx, cwd, "status", "--porcelain=v1", "-z", "--untracked-files=all",
		"--", ".")
	if err != nil {
		return nil, false, false, errors.New(gitError(err))
	}
	entries, hasStaged, hasUnstaged = parseStatus(string(status), prefix)
	return entries, hasStaged, hasUnstaged, nil
}

// parseStatus 解析 git status --porcelain=v1 -z，同时识别已暂存、未暂存、未跟踪与冲突。
func parseStatus(out, prefix string) (entries []statusEntry, hasStaged, hasUnstaged bool) {
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		xy, name := f[:2], f[3:]
		origName := name
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			i++
			if i < len(fields) {
				origName = fields[i]
			}
		}
		if prefix != "" && !strings.HasPrefix(name, prefix) {
			continue
		}
		e := statusEntry{
			path:     strings.TrimPrefix(name, prefix),
			orig:     origName,
			repoPath: name,
		}
		switch {
		case xy == "??":
			e.kind = changeAdded
			e.untracked = true
			e.unstaged = true
			hasUnstaged = true
		case strings.Contains(xy, "U") || xy == "AA" || xy == "DD":
			e.kind = changeConflict
		default:
			if xy[0] != ' ' {
				e.staged = true
				hasStaged = true
			}
			if xy[1] != ' ' {
				e.unstaged = true
				hasUnstaged = true
			}
			switch {
			case xy[0] == 'R' || xy[1] == 'R':
				e.kind = changeRenamed
			case xy[0] == 'A' || xy[1] == 'A' || xy[0] == 'C':
				e.kind = changeAdded
			case xy[0] == 'D' || xy[1] == 'D':
				e.kind = changeDeleted
			}
		}
		if e.kind == changeAdded {
			e.orig = ""
		}
		entries = append(entries, e)
	}
	return entries, hasStaged, hasUnstaged
}

// stampFingerprints 为每项变更生成稳定指纹并记录磁盘普通文件存在性，
// 供刷新跳读与主线程零 IO 判断能否在文件面板打开。
func stampFingerprints(dir string, files []fileChange) {
	for i := range files {
		f := &files[i]
		var size, mtime int64
		if info, err := os.Lstat(filepath.Join(dir, f.path)); err == nil {
			f.worktreeExists = info.Mode().IsRegular()
			if f.newRef == refWorktree {
				size = info.Size()
				mtime = info.ModTime().UnixNano()
			}
		}
		f.fingerprint = fmt.Sprintf("%d|%s|%s|%s|%s|%s|%s|%s|%s|%d|%d",
			f.kind, f.oldRef, f.newRef, f.orig, f.repoPath,
			f.oldHash, f.newHash, f.oldMode, f.newMode, size, mtime)
	}
}

// untrackedBudget 控制单次刷新统计未跟踪文本行数时的文件数与总字节预算（并发安全）。
type untrackedBudget struct {
	mu    sync.Mutex
	files int
	bytes int64
}

func (b *untrackedBudget) count(p string) int {
	b.mu.Lock()
	if b.files <= 0 || b.bytes <= 0 {
		b.mu.Unlock()
		return 0
	}
	b.mu.Unlock()
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > diffMaxBytes {
		return 0
	}
	b.mu.Lock()
	if b.files <= 0 || info.Size() > b.bytes {
		b.mu.Unlock()
		return 0
	}
	b.files--
	b.bytes -= info.Size()
	b.mu.Unlock()
	return streamLineCount(p)
}

// streamLineCount 用固定 32 KiB 缓冲区流式统计 UTF-8 文本行数，避免整文件读入内存。
func streamLineCount(p string) int {
	f, err := os.Open(p)
	if err != nil {
		return 0
	}
	defer f.Close()
	buf := make([]byte, 32*1024)
	lines, total := 0, 0
	var lastByte byte
	for {
		n, err := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if bytes.IndexByte(chunk, 0) >= 0 {
				return 0
			}
			if total == 0 && !validUTF8Prefix(chunk[:min(len(chunk), 8192)], err == io.EOF) {
				return 0
			}
			lines += bytes.Count(chunk, []byte{'\n'})
			lastByte = chunk[n-1]
			total += n
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0
		}
	}
	if total > 0 && lastByte != '\n' {
		lines++
	}
	return lines
}

// validUTF8Prefix 检查文本前缀是否为合法 UTF-8；未到文件尾时允许末尾被截断最多 3 字节。
func validUTF8Prefix(data []byte, eof bool) bool {
	if eof {
		return utf8.Valid(data)
	}
	end := len(data)
	for trim := 0; trim < 3 && end > 0; trim++ {
		if utf8.Valid(data[:end]) {
			return true
		}
		end--
	}
	return utf8.Valid(data[:end])
}
