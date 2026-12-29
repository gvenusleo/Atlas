package desktop

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const branchAge = 3 * time.Second

const branchSwitchWait = "分支正在切换，请稍后再试"

type branchState struct {
	dir     string
	list    branchList
	at      time.Time
	loading bool
	again   bool
}

type branchCreateForm struct {
	ch     *chat
	starts int
	name   *ui.Signal[string]
	err    *ui.Signal[string]
	busy   *ui.Signal[bool]
}

func newBranchCreateForm(ch *chat) *branchCreateForm {
	return &branchCreateForm{
		ch:     ch,
		starts: ch.starts,
		name:   ui.NewSignal(""),
		err:    ui.NewSignal(""),
		busy:   ui.NewSignal(false),
	}
}

func (a *App) refreshBranch(ch *chat, force bool) {
	if !a.chatActive(ch) {
		return
	}
	if a.wt.recoveries[ch.id].Root != "" || !a.inRepo(ch) {
		ch.branch = branchState{}
		ch.bump()
		return
	}
	b := &ch.branch
	if b.loading {
		b.again = b.again || force
		return
	}
	if !force && time.Since(b.at) < branchAge {
		return
	}
	b.loading = true
	cwd, starts := ch.cwd, ch.starts
	go func() {
		dir, err := gitDir(cwd)
		var list branchList
		if err == nil {
			list, err = readBranches(cwd)
		}
		a.post(func() {
			if ch.starts != starts || !a.chatActive(ch) {
				return
			}
			again := b.again
			if err != nil {
				*b = branchState{at: time.Now()}
				ch.bump()
				return
			}
			*b = branchState{dir: dir, list: list, at: time.Now()}
			ch.bump()
			a.watchHead(ch)
			if again {
				a.refreshBranch(ch, true)
			}
		})
	}()
}

func sameBranchWorktree(cwd, otherCwd string) bool {
	if cwd == "" || otherCwd == "" {
		return false
	}
	root := findGitRoot(resolveWorktreePath(cwd))
	otherRoot := findGitRoot(resolveWorktreePath(otherCwd))
	return insideWorktree(root, otherRoot) && insideWorktree(otherRoot, root)
}

func (a *App) branchSwitchPending(cwd, dir string) bool {
	if dir != "" {
		return a.wt.switching[dir] != ""
	}
	for _, switchingCwd := range a.wt.switching {
		if sameBranchWorktree(cwd, switchingCwd) {
			return true
		}
	}
	return false
}

func (a *App) branchHasWrites(cwd string) bool {
	root := findGitRoot(resolveWorktreePath(cwd))
	if root == "" {
		return false
	}
	for file := range a.fileWrites {
		if insideWorktree(root, file) {
			return true
		}
	}
	return false
}

func (a *App) branchBusySession(ch *chat) (string, bool) {
	busy := func(other *chat) bool {
		if !other.run.Running && !other.hasRunningSubagent() &&
			!other.hasPendingAutoWake() &&
			!other.side.Run.Running && !other.side.Sending &&
			len(other.submissions) == 0 && !other.resuming &&
			(other.job == nil || !other.inFlight()) {
			return false
		}
		if other == ch {
			return true
		}
		if other.branch.dir != "" && ch.branch.dir != "" {
			return other.branch.dir == ch.branch.dir
		}
		return sameBranchWorktree(ch.cwd, other.cwd)
	}
	if busy(ch) {
		return cmp.Or(ch.title, "当前会话"), true
	}
	for _, other := range a.chats {
		if busy(other) {
			return cmp.Or(other.title, "新会话"), true
		}
	}
	for _, other := range a.tasks.launched {
		if other.id == "" && busy(other) {
			name := "定时任务"
			if other.job != nil && other.job.task.Name != "" {
				name = other.job.task.Name
			}
			return name, true
		}
	}
	return "", false
}

func (a *App) chooseBranch(ch *chat, name string, remote bool) {
	if title, busy := a.branchBusySession(ch); busy {
		a.showToast("会话“" + title + "”进行中，不可切换分支")
		return
	}
	cwd, starts, dir := ch.cwd, ch.starts, ch.branch.dir
	if dir == "" || a.wt.switching[dir] != "" || a.worktreeBlocked(cwd) || a.branchHasWrites(cwd) {
		a.showToast("工作树暂不可切换分支")
		return
	}
	if a.wt.switching == nil {
		a.wt.switching = make(map[string]string)
	}
	a.wt.switching[dir] = cwd
	a.bumpBranch()
	go func() {
		err := switchBranch(cwd, name, remote)
		a.post(func() {
			delete(a.wt.switching, dir)
			a.bumpBranch()
			if ch.starts != starts {
				return
			}
			if err != nil {
				a.showToast("切换分支失败：" + err.Error())
				return
			}
			a.refreshBranch(ch, true)
			if ch.changes != nil && ch.panelOpen(changesPanel) {
				a.refreshChanges(ch)
			}
			a.branchChanged(ch)
		})
	}()
}

func (a *App) branchChanged(ch *chat) {
	for _, other := range a.chats {
		if other == ch || ch.branch.dir == "" || other.branch.dir != ch.branch.dir {
			continue
		}
		a.refreshBranch(other, true)
		if other.changes != nil && other.panelOpen(changesPanel) {
			a.refreshChanges(other)
		}
	}
}

func (a *App) createBranch(f *branchCreateForm) {
	if a.branchCreate != f || f.busy.Peek() {
		return
	}
	name := strings.TrimSpace(f.name.Peek())
	if name == "" || strings.ContainsAny(name, " \t\n\\") {
		f.err.Set("请输入合法的分支名称")
		return
	}
	ch := f.ch
	if title, busy := a.branchBusySession(ch); busy {
		f.err.Set("会话“" + title + "”进行中，不可切换分支")
		return
	}
	cwd, starts, dir := ch.cwd, ch.starts, ch.branch.dir
	if dir == "" || a.wt.switching[dir] != "" || a.worktreeBlocked(cwd) || a.branchHasWrites(cwd) {
		f.err.Set("工作树暂不可切换分支")
		return
	}
	if a.wt.switching == nil {
		a.wt.switching = make(map[string]string)
	}
	a.wt.switching[dir] = cwd
	f.busy.Set(true)
	f.err.Set("")
	a.bumpBranch()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		_, err := gitOut(ctx, cwd, "switch", "-c", name)
		a.post(func() {
			delete(a.wt.switching, dir)
			f.busy.Set(false)
			if err != nil {
				f.err.Set("创建分支失败：" + gitError(err))
				a.bumpBranch()
				return
			}
			if a.branchCreate == f {
				a.branchCreate = nil
			}
			a.bumpBranch()
			if ch.starts != starts {
				return
			}
			a.refreshBranch(ch, true)
			if ch.changes != nil && ch.panelOpen(changesPanel) {
				a.refreshChanges(ch)
			}
			a.branchChanged(ch)
			a.showToast("已切换到新分支 " + name)
		})
	}()
}
