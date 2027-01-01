package workspace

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

// 更改读取限制与预算。
const (
	ChangeLimit          = 2000
	DiffSoftBytes        = 1 << 20  // 1 MiB 以上默认按需加载，避免大生成物拖慢界面
	DiffMaxBytes         = 10 << 20 // 10 MiB 硬上限
	untrackedBudgetFiles = 200
	untrackedBudgetBytes = 20 << 20
	recentCommitLimit    = 15
	RefWorktree          = "WORKTREE"
	RefIndex             = "INDEX"
)

// ChangeScopeKind 是更改面板的比较范围种类。
type ChangeScopeKind uint8

const (
	ScopeUncommitted ChangeScopeKind = iota // HEAD ↔ 工作区（默认）
	ScopeStaged                             // HEAD ↔ 暂存区
	ScopeUnstaged                           // 暂存区 ↔ 工作区
	ScopeBranch                             // merge-base(基准分支, HEAD) ↔ 工作区
	ScopeCommit                             // commit^ ↔ commit
)

// ChangeScope 描述一次差异加载的比较范围。
type ChangeScope struct {
	Kind    ChangeScopeKind `json:"kind,omitzero"`
	BaseRef string          `json:"baseRef,omitempty"`
	Commit  string          `json:"commit,omitempty"`
	Short   string          `json:"short,omitempty"`
	Subject string          `json:"subject,omitempty"`
}

// ChangeKind 是一个文件在当前范围内的更改类型。
type ChangeKind int

const (
	ChangeModified ChangeKind = iota
	ChangeAdded
	ChangeDeleted
	ChangeRenamed
	ChangeConflict
)

// Letter 返回更改类型在文件列表中的单字符标记。
func (k ChangeKind) Letter() string {
	switch k {
	case ChangeModified:
		return "M"
	case ChangeAdded:
		return "A"
	case ChangeDeleted:
		return "D"
	case ChangeRenamed:
		return "R"
	case ChangeConflict:
		return "!"
	default:
		return "?"
	}
}

// CommitSummary 是近期提交选择器中的一条提交摘要。
type CommitSummary struct {
	Hash    string    `json:"hash"`
	Short   string    `json:"short"`
	Subject string    `json:"subject"`
	At      time.Time `json:"at,omitzero"`
}

// FileChange 是工作目录内一个文件在当前比较范围内的更改元信息。
type FileChange struct {
	Path           string     `json:"path"`
	Repo           string     `json:"repo"`
	Orig           string     `json:"orig,omitempty"`
	OrigRel        string     `json:"origRel,omitempty"`
	RepoPath       string     `json:"repoPath"`
	Kind           ChangeKind `json:"kind,omitzero"`
	Added          int        `json:"added,omitzero"`
	Removed        int        `json:"removed,omitzero"`
	OldRef         string     `json:"oldRef,omitempty"`
	NewRef         string     `json:"newRef,omitempty"`
	OldHash        string     `json:"oldHash,omitempty"`
	NewHash        string     `json:"newHash,omitempty"`
	OldMode        string     `json:"oldMode,omitempty"`
	NewMode        string     `json:"newMode,omitempty"`
	Staged         bool       `json:"staged,omitzero"`
	Unstaged       bool       `json:"unstaged,omitzero"`
	WorktreeExists bool       `json:"worktreeExists,omitzero"`
	Fingerprint    string     `json:"fingerprint,omitempty"`
}

// CanOpenFile 报告该更改对应的工作区普通文件是否可在文件面板打开。
func (c FileChange) CanOpenFile() bool {
	return c.WorktreeExists && c.Kind != ChangeDeleted &&
		c.NewMode != "160000" && c.NewMode != "120000"
}

// ChangeSet 是一次读取到的全部更改与范围元数据。
type ChangeSet struct {
	Files        []FileChange    `json:"files,omitempty"`
	Truncated    bool            `json:"truncated,omitzero"`
	NoRepo       bool            `json:"noRepo,omitzero"`
	Err          string          `json:"err,omitempty"`
	TotalAdded   int             `json:"totalAdded,omitzero"`
	TotalRemoved int             `json:"totalRemoved,omitzero"`
	MultiRepo    bool            `json:"multiRepo,omitzero"`
	HasStaged    bool            `json:"hasStaged,omitzero"`
	HasUnstaged  bool            `json:"hasUnstaged,omitzero"`
	DefaultBase  string          `json:"defaultBase,omitempty"`
	ResolvedBase string          `json:"resolvedBase,omitempty"`
	MergeBase    string          `json:"mergeBase,omitempty"`
	Commits      []CommitSummary `json:"commits,omitempty"`
}

// LoadChanges 按 scope 读出工作目录下仓库的更改；多子仓库汇总模式固定只读未提交更改。
func LoadChanges(ctx context.Context, cwd string, scope ChangeScope) ChangeSet {
	repos := FindRepos(cwd)
	if len(repos) == 0 {
		return ChangeSet{NoRepo: true, Err: "工作目录下没有 git 仓库"}
	}
	ctx, cancel := withGitTimeout(ctx)
	defer cancel()
	multi := len(repos) > 1 || repos[0] != "."
	if multi {
		scope = ChangeScope{Kind: ScopeUncommitted}
	}
	set := ChangeSet{MultiRepo: multi}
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
		mergeRepoResult(&set, repo, res, multi)
	}
	set.Err = strings.Join(errs, "\n")
	slices.SortFunc(set.Files, func(a, b FileChange) int { return strings.Compare(a.Path, b.Path) })
	if len(set.Files) > ChangeLimit {
		set.Files, set.Truncated = set.Files[:ChangeLimit], true
	}
	for _, f := range set.Files {
		set.TotalAdded += f.Added
		set.TotalRemoved += f.Removed
	}
	return set
}

func mergeRepoResult(set *ChangeSet, repo string, res repoChangesResult, multi bool) {
	if !multi {
		set.HasStaged, set.HasUnstaged = res.hasStaged, res.hasUnstaged
		set.DefaultBase, set.ResolvedBase = res.defaultBase, res.resolvedBase
		set.MergeBase, set.Commits = res.mergeBase, res.commits
	} else {
		set.HasStaged = set.HasStaged || res.hasStaged
		set.HasUnstaged = set.HasUnstaged || res.hasUnstaged
	}
	for i := range res.files {
		res.files[i].Repo = repo
		res.files[i].Path = path.Join(repo, res.files[i].Path)
		if res.files[i].OrigRel != "" {
			res.files[i].OrigRel = path.Join(repo, res.files[i].OrigRel)
		}
	}
	set.Files = append(set.Files, res.files...)
}

type repoChangesResult struct {
	files        []FileChange
	hasStaged    bool
	hasUnstaged  bool
	defaultBase  string
	resolvedBase string
	mergeBase    string
	commits      []CommitSummary
}

type repoLoadOut struct {
	repo string
	res  repoChangesResult
	err  error
}

func loadAllRepoChanges(
	ctx context.Context, cwd string, repos []string, scope ChangeScope, multi bool,
) []repoLoadOut {
	budget := &untrackedBudget{files: untrackedBudgetFiles, bytes: untrackedBudgetBytes}
	outs := make([]repoLoadOut, len(repos))
	if len(repos) == 1 {
		res, err := loadRepoChanges(
			ctx, filepath.Join(cwd, repos[0]), repos[0], scope, !multi, budget,
		)
		outs[0] = repoLoadOut{repo: repos[0], res: res, err: err}
		return outs
	}
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, repo := range repos {
		if ctx.Err() != nil {
			outs[i] = repoLoadOut{repo: repo, err: ctx.Err()}
			continue
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			res, err := loadRepoChanges(
				ctx, filepath.Join(cwd, repo), repo, scope, !multi, budget,
			)
			outs[i] = repoLoadOut{repo: repo, res: res, err: err}
		})
	}
	wg.Wait()
	return outs
}

func loadRepoChanges(
	ctx context.Context, dir, repo string, scope ChangeScope, single bool, budget *untrackedBudget,
) (repoChangesResult, error) {
	var res repoChangesResult
	prefixRaw, err := GitOut(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return res, errors.New(GitError(err))
	}
	prefix := strings.TrimRight(string(prefixRaw), "\r\n")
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
	switch scope.Kind {
	case ScopeUncommitted:
		res.files, err = loadUncommitted(ctx, dir, prefix, headID, statusFiles, budget)
	case ScopeStaged:
		res.files, err = loadStaged(ctx, dir, prefix, headID)
	case ScopeUnstaged:
		res.files, err = loadUnstaged(ctx, dir, prefix, statusFiles, budget)
	case ScopeBranch:
		res.resolvedBase, res.mergeBase, res.files, err = loadBranchChanges(
			ctx, dir, prefix, headID, scope.BaseRef, res.defaultBase, statusFiles, budget)
	case ScopeCommit:
		res.files, err = loadCommitChanges(ctx, dir, prefix, scope.Commit)
	default:
		return res, fmt.Errorf("不支持的更改范围：%d", scope.Kind)
	}
	if err != nil {
		return res, err
	}
	stampFingerprints(dir, repo, res.files)
	return res, nil
}

func loadUncommitted(
	ctx context.Context, dir, prefix, headID string, statusFiles []statusEntry,
	budget *untrackedBudget,
) ([]FileChange, error) {
	if headID == "" {
		files := make([]FileChange, 0, len(statusFiles))
		for _, s := range statusFiles {
			c := FileChange{
				Path: s.path, RepoPath: s.repoPath, Kind: ChangeAdded,
				NewRef: RefWorktree, Staged: s.staged, Unstaged: s.unstaged,
			}
			c.Added = budget.count(ctx, filepath.Join(dir, c.Path))
			files = append(files, c)
		}
		return files, nil
	}
	files, err := diffFiles(ctx, dir, prefix, headID, RefWorktree,
		[]string{"diff", headID, "--raw", "--numstat", "-z", "-M", "--", "."})
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]int, len(files))
	for i, f := range files {
		byPath[f.Path] = i
	}
	for _, s := range statusFiles {
		if idx, ok := byPath[s.path]; ok {
			files[idx].Staged = s.staged
			files[idx].Unstaged = s.unstaged
			if s.kind == ChangeConflict {
				files[idx].Kind = ChangeConflict
			}
			continue
		}
		if s.untracked {
			c := FileChange{
				Path: s.path, RepoPath: s.repoPath, Kind: ChangeAdded,
				NewRef: RefWorktree, Unstaged: true,
			}
			c.Added = budget.count(ctx, filepath.Join(dir, c.Path))
			files = append(files, c)
		} else if s.kind == ChangeConflict {
			c := FileChange{
				Path: s.path, Orig: s.orig, OrigRel: trimRepoPrefix(s.orig, prefix),
				RepoPath: s.repoPath, Kind: ChangeConflict,
				Staged: s.staged, Unstaged: s.unstaged,
			}
			if _, ok := GitRefSize(ctx, dir, headID, s.orig); ok {
				c.OldRef = headID
			}
			if _, err := os.Lstat(filepath.Join(dir, s.path)); err == nil {
				c.NewRef = RefWorktree
			}
			files = append(files, c)
		}
	}
	return files, nil
}

func loadStaged(ctx context.Context, dir, prefix, headID string) ([]FileChange, error) {
	args := []string{"diff", "--cached", "--raw", "--numstat", "-z", "-M"}
	if headID != "" {
		args = append(args, headID)
	}
	args = append(args, "--", ".")
	files, err := diffFiles(ctx, dir, prefix, headID, RefIndex, args)
	if err != nil {
		return nil, err
	}
	for i := range files {
		files[i].Staged = true
	}
	return files, nil
}

func loadUnstaged(
	ctx context.Context, dir, prefix string, statusFiles []statusEntry, budget *untrackedBudget,
) ([]FileChange, error) {
	files, err := diffFiles(ctx, dir, prefix, RefIndex, RefWorktree,
		[]string{"diff", "--raw", "--numstat", "-z", "-M", "--", "."})
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]int, len(files))
	for i := range files {
		files[i].Unstaged = true
		byPath[files[i].Path] = i
	}
	for _, s := range statusFiles {
		if idx, ok := byPath[s.path]; ok {
			if s.kind == ChangeConflict {
				files[idx].Kind = ChangeConflict
			}
			continue
		}
		if s.untracked {
			c := FileChange{
				Path: s.path, RepoPath: s.repoPath, Kind: ChangeAdded,
				NewRef: RefWorktree, Unstaged: true,
			}
			c.Added = budget.count(ctx, filepath.Join(dir, c.Path))
			files = append(files, c)
		}
	}
	return files, nil
}

func loadBranchChanges(
	ctx context.Context, dir, prefix, headID, requestedBase, defaultBase string,
	statusFiles []statusEntry, budget *untrackedBudget,
) (resolvedBase, mergeBase string, files []FileChange, err error) {
	if headID == "" {
		return "", "", nil, errors.New("当前仓库尚无提交，无法按分支对比")
	}
	resolvedBase = cmp.Or(requestedBase, defaultBase)
	if resolvedBase == "" {
		return "", "", nil, errors.New("未找到可对比的基准分支，请在范围菜单中手动选择")
	}
	baseHash, err := gitRev(ctx, dir, resolvedBase+"^{commit}")
	if err != nil {
		return resolvedBase, "", nil,
			fmt.Errorf("无法解析基准分支 %s：%s", resolvedBase, GitError(err))
	}
	mbOut, err := GitOut(ctx, dir, "merge-base", baseHash, "HEAD")
	if err != nil {
		return resolvedBase, "", nil,
			fmt.Errorf("无法计算与 %s 的共同祖先：%s", resolvedBase, GitError(err))
	}
	mergeBase = strings.TrimSpace(string(mbOut))
	files, err = diffFiles(ctx, dir, prefix, mergeBase, RefWorktree,
		[]string{"diff", mergeBase, "--raw", "--numstat", "-z", "-M", "--", "."})
	if err != nil {
		return resolvedBase, mergeBase, nil, err
	}
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[f.Path] = true
	}
	for _, s := range statusFiles {
		if !s.untracked || seen[s.path] {
			continue
		}
		c := FileChange{
			Path: s.path, RepoPath: s.repoPath, Kind: ChangeAdded,
			NewRef: RefWorktree, Unstaged: true,
		}
		c.Added = budget.count(ctx, filepath.Join(dir, s.path))
		files = append(files, c)
	}
	return resolvedBase, mergeBase, files, nil
}

func loadCommitChanges(ctx context.Context, dir, prefix, commit string) ([]FileChange, error) {
	if commit == "" {
		return nil, errors.New("未选择提交")
	}
	commitHash, err := gitRev(ctx, dir, commit+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("无法读取提交 %s：%s", commit, GitError(err))
	}
	parentHash, _ := gitRev(ctx, dir, commitHash+"^")
	if parentHash != "" {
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
	out, err := GitOut(ctx, dir, "rev-parse", "--verify", "-q", "--end-of-options", rev)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func readRepoHead(ctx context.Context, dir string) (string, error) {
	out, err := GitOut(ctx, dir, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
			return "", nil
		}
		return "", errors.New(GitError(err))
	}
	return strings.TrimSpace(string(out)), nil
}

func detectDefaultBase(ctx context.Context, dir string) string {
	current := ""
	if out, err := GitOut(ctx, dir, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		current = strings.TrimSpace(string(out))
	}
	var candidates []string
	if out, err := GitOut(ctx, dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil {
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
	if out, err := GitOut(ctx, dir,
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

func readRecentCommits(ctx context.Context, dir string, limit int) []CommitSummary {
	out, err := GitOut(ctx, dir, "log", "-n", strconv.Itoa(limit),
		"--format=%H%x00%h%x00%ct%x00%s%x00")
	if err != nil {
		return nil
	}
	fields := strings.Split(string(out), "\x00")
	var commits []CommitSummary
	for i := 0; i+3 < len(fields); i += 4 {
		hash := strings.TrimSpace(fields[i])
		if hash == "" {
			continue
		}
		sec, _ := strconv.ParseInt(fields[i+2], 10, 64)
		commits = append(commits, CommitSummary{
			Hash:    hash,
			Short:   fields[i+1],
			Subject: fields[i+3],
			At:      time.Unix(sec, 0),
		})
	}
	return commits
}

func diffFiles(
	ctx context.Context, dir, prefix, oldRef, newRef string, args []string,
) ([]FileChange, error) {
	out, err := GitOut(ctx, dir, args...)
	if err != nil {
		rawArgs := slices.DeleteFunc(slices.Clone(args), func(a string) bool {
			return a == "--numstat"
		})
		rawOut, rawErr := GitOut(ctx, dir, rawArgs...)
		if rawErr != nil {
			return nil, errors.New(GitError(rawErr))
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

func parseDiffRawFields(fields []string, prefix, oldRef, newRef string) ([]FileChange, []string) {
	var files []FileChange
	i := 0
	for i < len(fields) {
		meta := strings.TrimPrefix(fields[i], "\n")
		if meta == "" {
			i++
			continue
		}
		rest, ok := strings.CutPrefix(meta, ":")
		if !ok {
			break
		}
		parts := strings.Fields(rest)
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
) (FileChange, bool) {
	target := newPath
	if code == 'D' {
		target = origPath
	}
	rel := target
	if prefix != "" {
		var ok bool
		rel, ok = strings.CutPrefix(target, prefix)
		if !ok {
			return FileChange{}, false
		}
	}
	c := FileChange{
		Path:     rel,
		Orig:     origPath,
		RepoPath: target,
		OldRef:   oldRef,
		NewRef:   newRef,
		OldMode:  parts[0],
		NewMode:  parts[1],
		OldHash:  parts[2],
		NewHash:  parts[3],
	}
	switch code {
	case 'A', 'C':
		c.Kind, c.Orig, c.OldRef = ChangeAdded, "", ""
	case 'D':
		c.Kind, c.NewRef = ChangeDeleted, ""
	case 'R':
		c.Kind, c.OrigRel = ChangeRenamed, trimRepoPrefix(origPath, prefix)
	case 'U':
		c.Kind = ChangeConflict
	default:
		c.Kind = ChangeModified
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

func fillNumstatFields(files []FileChange, fields []string) {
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
		n := byRepoPath[files[i].RepoPath]
		files[i].Added, files[i].Removed = n[0], n[1]
	}
}

type statusEntry struct {
	path      string
	orig      string
	repoPath  string
	kind      ChangeKind
	staged    bool
	unstaged  bool
	untracked bool
}

func readRepoStatus(
	ctx context.Context, cwd, prefix string,
) (entries []statusEntry, hasStaged, hasUnstaged bool, err error) {
	status, err := GitOut(ctx, cwd, "status", "--porcelain=v1", "-z", "--untracked-files=all",
		"--", ".")
	if err != nil {
		return nil, false, false, errors.New(GitError(err))
	}
	entries, hasStaged, hasUnstaged = parseStatus(string(status), prefix)
	return entries, hasStaged, hasUnstaged, nil
}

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
		rel := name
		if prefix != "" {
			var ok bool
			rel, ok = strings.CutPrefix(name, prefix)
			if !ok {
				continue
			}
		}
		e := statusEntry{
			path:     rel,
			orig:     origName,
			repoPath: name,
		}
		switch {
		case xy == "??":
			e.kind = ChangeAdded
			e.untracked = true
			e.unstaged = true
			hasUnstaged = true
		case strings.Contains(xy, "U") || xy == "AA" || xy == "DD":
			e.kind = ChangeConflict
			e.unstaged = true
			hasUnstaged = true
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
				e.kind = ChangeRenamed
			case xy[0] == 'A' || xy[1] == 'A' || xy[0] == 'C':
				e.kind = ChangeAdded
			case xy[0] == 'D' || xy[1] == 'D':
				e.kind = ChangeDeleted
			}
		}
		if e.kind == ChangeAdded {
			e.orig = ""
		}
		entries = append(entries, e)
	}
	return entries, hasStaged, hasUnstaged
}

func stampFingerprints(dir, repo string, files []FileChange) {
	for i := range files {
		f := &files[i]
		f.Repo = repo
		var size, mtime int64
		if info, err := os.Lstat(filepath.Join(dir, f.Path)); err == nil {
			f.WorktreeExists = info.Mode().IsRegular()
			if f.NewRef == RefWorktree {
				size = info.Size()
				mtime = info.ModTime().UnixNano()
			}
		}
		f.Fingerprint = formatChangeFingerprint(*f, size, mtime)
	}
}

func formatChangeFingerprint(f FileChange, size, mtime int64) string {
	return fmt.Sprintf("%s|%d|%s|%s|%s|%s|%s|%s|%s|%s|%d|%d",
		f.Repo, f.Kind, f.OldRef, f.NewRef, f.Orig, f.RepoPath,
		f.OldHash, f.NewHash, f.OldMode, f.NewMode, size, mtime)
}

type untrackedBudget struct {
	mu    sync.Mutex
	files int
	bytes int64
}

func (b *untrackedBudget) count(ctx context.Context, p string) int {
	b.mu.Lock()
	if b.files <= 0 || b.bytes <= 0 {
		b.mu.Unlock()
		return 0
	}
	b.mu.Unlock()
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > DiffMaxBytes {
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
	return streamLineCount(ctx, p)
}

func streamLineCount(ctx context.Context, p string) int {
	f, err := os.Open(p)
	if err != nil {
		return 0
	}
	defer f.Close()
	r := io.LimitReader(f, DiffMaxBytes+1)
	buf := make([]byte, 32*1024)
	lines, total := 0, 0
	var lastByte byte
	for {
		if ctx != nil && ctx.Err() != nil {
			return 0
		}
		n, err := r.Read(buf)
		if n > 0 {
			if total+n > DiffMaxBytes {
				return 0
			}
			chunk := buf[:n]
			if bytes.IndexByte(chunk, 0) >= 0 {
				return 0
			}
			if total == 0 && !validUTF8Prefix(
				chunk[:min(len(chunk), 8192)], errors.Is(err, io.EOF),
			) {
				return 0
			}
			lines += bytes.Count(chunk, []byte{'\n'})
			lastByte = chunk[n-1]
			total += n
		}
		if errors.Is(err, io.EOF) {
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

// ShortMode 截取 3 位 Unix 权限位用于展示。
func ShortMode(mode string) string {
	if len(mode) > 3 {
		return mode[len(mode)-3:]
	}
	return mode
}
