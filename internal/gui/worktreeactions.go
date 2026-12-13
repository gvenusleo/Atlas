package gui

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
)

const worktreeWriteTimeout = 2 * time.Minute

// worktreeState 集中管理工作树选择、创建、移除、分支切换互斥与恢复记录。
type worktreeState struct {
	picker       *worktreePicker
	creating     bool
	switching    map[string]string // Git 目录对应正在切换分支的工作目录
	mutating     string
	mutatingCwds []string
	recoveries   map[string]worktreeRecovery
}

type worktreePicker struct {
	ch          *chat
	starts      int
	cwd         string
	open        *ui.Signal[bool]
	createOpen  *ui.Signal[bool]
	name        *ui.Signal[string]
	branch      *ui.Signal[string]
	createErr   *ui.Signal[string]
	list        *worktreeList
	confirmCwd  string
	confirmOpen *ui.Signal[bool]
	removal     *worktreeRemoval
	removalOpen *ui.Signal[bool]
}

func newWorktreePicker(ch *chat) *worktreePicker {
	return &worktreePicker{
		ch:          ch,
		starts:      ch.starts,
		cwd:         ch.cwd,
		open:        ui.NewSignal(false),
		createOpen:  ui.NewSignal(false),
		name:        ui.NewSignal(""),
		branch:      ui.NewSignal(""),
		createErr:   ui.NewSignal(""),
		confirmOpen: ui.NewSignal(false),
		removalOpen: ui.NewSignal(false),
	}
}

func (d *worktreePicker) isOpen() bool {
	return d != nil && d.open != nil && d.open.Peek()
}

func (d *worktreePicker) isCreateOpen() bool {
	return d != nil && d.createOpen != nil && d.createOpen.Peek()
}

func (a *App) closeWorktreePicker() {
	if a.wt.picker == nil {
		return
	}
	a.wt.picker = nil
	a.bumpWorktree()
}

func (a *App) openWorktrees(ch *chat) {
	if a.current != ch || a.showTasks {
		return
	}
	if d := a.wt.picker; d != nil && a.worktreePickerCurrent(d) && (d.isOpen() || d.list == nil) {
		a.closeWorktreePicker()
		return
	}
	d := newWorktreePicker(ch)
	a.wt.picker = d
	a.bumpWorktree()
	cwd := d.cwd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), worktreeReadTimeout)
		defer cancel()
		list, err := readWorktrees(ctx, cwd)
		a.win.Update(func() {
			if !a.worktreePickerCurrent(d) {
				return
			}
			if err != nil {
				a.showToast("读取工作树失败：" + err.Error())
			}
			// 先读完再展开，弹出时选项与位置均已确定。
			d.list = &list
			d.open.Set(err == nil || ch.fresh())
			a.bumpWorktree()
		})
	}()
}

func (a *App) worktreePickerCurrent(d *worktreePicker) bool {
	return a.wt.picker == d && a.current == d.ch && !a.showTasks &&
		d.ch.starts == d.starts && d.ch.cwd == d.cwd
}

func (a *App) useExistingWorktree(d *worktreePicker, entry worktreeEntry) {
	if !a.worktreePickerCurrent(d) || !d.isOpen() || a.worktreeBusy() {
		return
	}
	d.open.Set(false)
	common, fresh := d.list.common, d.ch.fresh()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), worktreeReadTimeout)
		defer cancel()
		err := checkWorktreeCwd(ctx, entry.cwd, entry.cwd, common)
		a.win.Update(func() {
			if !a.worktreePickerCurrent(d) || d.ch.fresh() != fresh {
				return
			}
			if err != nil {
				a.showToast("工作树已不可用：" + shortPath(entry.cwd))
				return
			}
			a.useWorktree(d, entry.cwd)
		})
	}()
}

func (a *App) useWorktree(d *worktreePicker, cwd string) {
	if !a.worktreePickerCurrent(d) || a.worktreeBlocked(cwd) || d.cwd == cwd {
		return
	}
	ch := d.ch
	if !ch.fresh() {
		a.newChatAt(cwd)
		return
	}
	if !a.canChangeDirectory(ch) {
		a.showToast("请先处理未保存的文件或等待当前操作完成")
		return
	}
	if len(ch.terms) > 0 {
		d.confirmCwd = cwd
		if d.confirmOpen != nil {
			d.confirmOpen.Set(true)
		}
		a.bumpWorktree()
		return
	}
	a.setCwd(ch, cwd)
}

func (a *App) createWorktree(d *worktreePicker) {
	if !a.worktreePickerCurrent(d) || !d.isCreateOpen() || a.worktreeBusy() || d.list.common == "" {
		return
	}
	ch := d.ch
	if ch.fresh() && !a.canChangeDirectory(ch) {
		d.createErr.Set("请先处理未保存的文件或等待当前操作完成")
		return
	}
	dir, err := a.prefs.worktreeDirectory()
	if err != nil {
		d.createErr.Set(err.Error())
		return
	}
	cwd, common, name, branch := d.cwd, d.list.common, d.name.Peek(), d.branch.Peek()
	fresh := ch.fresh()
	d.createErr.Set("")
	a.wt.creating = true
	a.bumpWorktree()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), worktreeWriteTimeout)
		defer cancel()
		target, err := createAtlasWorktree(ctx, cwd, dir, common, name, branch)
		a.win.Update(func() { a.finishWorktreeCreate(d, target, fresh, err) })
	}()
}

func (a *App) finishWorktreeCreate(d *worktreePicker, target string, fresh bool, err error) {
	a.wt.creating = false
	current := a.worktreePickerCurrent(d) && d.isCreateOpen()
	if err != nil {
		if current {
			if d.createErr != nil {
				d.createErr.Set(err.Error())
			}
		} else {
			a.showToast("新建工作树失败：" + err.Error())
		}
		a.bumpWorktree()
		return
	}
	if d.createOpen != nil {
		d.createOpen.Set(false)
	}
	a.bumpWorktree()
	a.showToast("已新建工作树：" + shortPath(target))
	if current && d.ch.fresh() == fresh {
		a.useWorktree(d, target)
	}
}

func (a *App) canChangeDirectory(ch *chat) bool {
	return !ch.choosing && a.wt.switching[ch.branch.dir] == "" &&
		ch.dirtyTabs() == 0 && !ch.savingTab() &&
		(a.fileCreate == nil || a.fileCreate.ch != ch || !a.fileCreate.creating) &&
		(a.fileRename == nil || a.fileRename.ch != ch || !a.fileRename.busy)
}
