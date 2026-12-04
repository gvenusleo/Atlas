package gui

import "time"

// 本文件管理会话工作目录所在工作树的分支状态；同一工作树的会话共享分支保护与刷新范围。

// branchAge 是分支状态的缓存时长。
const branchAge = 3 * time.Second

const branchSwitchWait = "分支正在切换，请稍后再试"

// branchState 是会话工作目录所在仓库的当前分支，以及可切换的分支。
type branchState struct {
	dir     string // 解析符号链接后的 Git 目录，独立 worktree 各不相同
	list    branchList
	at      time.Time // 上次读到分支的时刻
	loading bool      // 正在读
	again   bool      // 读取期间收到刷新请求，完成后再次读取
}

// refreshBranch 在后台重新读取分支；force 为假时使用未过期的缓存。
// 工作目录变更或会话被丢弃后，通过 chat.starts 丢弃在途结果。
func (a *App) refreshBranch(ch *chat, force bool) {
	if !a.chatActive(ch) {
		return
	}
	if a.wt.recoveries[ch.id].Root != "" || !ch.inRepo() {
		ch.branch = branchState{}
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
		a.win.Update(func() {
			if ch.starts != starts || !a.chatActive(ch) { // 会话已重建、丢弃或回收
				return
			}
			again := b.again
			if err != nil { // 不是仓库、没有 git：不显示，不报错
				*b = branchState{at: time.Now()}
				return
			}
			*b = branchState{dir: dir, list: list, at: time.Now()}
			a.watchHead(ch)
			if again {
				a.refreshBranch(ch, true)
			}
		})
	}()
}

// sameBranchWorktree 在 Git 目录尚未读出时，用最近的 .git 判断两个目录是否在同一工作树。
func sameBranchWorktree(cwd, otherCwd string) bool {
	if cwd == "" || otherCwd == "" {
		return false
	}
	root := findGitRoot(resolveWorktreePath(cwd))
	otherRoot := findGitRoot(resolveWorktreePath(otherCwd))
	return insideWorktree(root, otherRoot) && insideWorktree(otherRoot, root)
}

// branchSwitchPending 在启动新一轮前检查切换，定时任务此时可能还没有会话。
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

// branchBusy 也检查尚未收到核心运行状态的请求，避免启动新一轮与切换分支交叠。
func (a *App) branchBusy(ch *chat) bool {
	busy := func(other *chat) bool {
		if !other.run.Running && len(other.submissions) == 0 && !other.resuming &&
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
		return true
	}
	for _, other := range a.chats {
		if busy(other) {
			return true
		}
	}
	for _, other := range a.tasks.launched {
		if other.id == "" && busy(other) {
			return true
		}
	}
	return false
}

// chooseBranch 在后台切换分支，成功后刷新同一工作树的会话与更改面板。
func (a *App) chooseBranch(ch *chat, name string, remote bool) {
	if a.branchBusy(ch) {
		a.toast = "会话进行中，不可切换分支"
		return
	}
	cwd, starts, dir := ch.cwd, ch.starts, ch.branch.dir
	if dir == "" || a.wt.switching[dir] != "" || a.worktreeBlocked(cwd) {
		a.toast = "工作树暂不可切换分支"
		return
	}
	if a.wt.switching == nil {
		a.wt.switching = make(map[string]string)
	}
	a.wt.switching[dir] = cwd
	go func() {
		err := switchBranch(cwd, name, remote)
		a.win.Update(func() {
			delete(a.wt.switching, dir)
			if ch.starts != starts {
				return
			}
			if err != nil {
				a.toast = "切换分支失败：" + err.Error()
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

// branchChanged 重新读取同一工作树中其他会话的分支与更改。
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
