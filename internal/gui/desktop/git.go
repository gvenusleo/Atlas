package desktop

import (
	"context"
	"time"

	"github.com/gvenusleo/atlas/internal/workspace"
)

const (
	gitTimeout  = workspace.GitTimeout
	gitCheckAge = 3 * time.Second
)

type (
	branchKind   = workspace.BranchKind
	branchOption = workspace.BranchOption
	branchList   = workspace.BranchList
)

const (
	localBranch  = workspace.BranchLocal
	remoteBranch = workspace.BranchRemote
	detachedHead = workspace.BranchDetached
)

func findGitRoot(cwd string) string                   { return workspace.FindGitRoot(cwd) }
func findRepos(cwd string) []string                   { return workspace.FindRepos(cwd) }
func scanRepos(cwd string, stopAtFirst bool) []string { return workspace.ScanRepos(cwd, stopAtFirst) }
func gitOut(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return workspace.GitOut(ctx, dir, args...)
}
func gitError(err error) string { return workspace.GitError(err) }
func readCurrentBranch(cwd string) (branchOption, error) {
	return workspace.ReadCurrentBranch(context.Background(), cwd)
}
func readBranches(cwd string) (branchList, error) {
	return workspace.ReadBranches(context.Background(), cwd)
}
func switchBranch(cwd, name string, remote bool) error {
	return workspace.SwitchBranch(context.Background(), cwd, name, remote)
}
func hasBranch(ctx context.Context, cwd, name string) bool {
	return workspace.HasBranch(ctx, cwd, name)
}
func gitDir(cwd string) (string, error) {
	return workspace.GitDir(context.Background(), cwd)
}

// repoCheck 是会话的工作目录是不是 git 工作树（或其下有没有子仓库）的结论，按工作目录缓存。
type repoCheck struct {
	cwd      string
	at       time.Time
	ok       bool
	scanning bool
}

// inRepo 报告会话的工作目录是不是 git 工作树，分支栏据此决定显不显示。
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
